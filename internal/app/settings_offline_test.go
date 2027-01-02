package app

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/egoist/mygo"
)

// If the move succeeds but the manifest at the destination cannot be opened, switch to the new path and report that it moved but could not be opened.
// Do not report a failed move or silently keep using the now-empty old location.
func TestOfflineMoveReportsOpenFailure(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	dir := filepath.Join(from, "offline")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "marker"), []byte(from), 0o644); err != nil {
		t.Fatal(err)
	}
	openOffline = func(offline.Location, backend.Account, string) (*offline.Store, error) {
		return nil, offline.ErrNoLocation
	}
	t.Cleanup(func() { openOffline = offline.Location.Open })

	post := make(chan func(), 1)
	// Use a connected session whose account owns the offline store. No requests have been sent, and the fake address is not reachable.
	a := &app{
		offlineRoot: from,
		cfg:         &config{Server: "https://offline.example", OfflineDir: from},
		conn:        suwayomi.NewSession("https://offline.example", backend.AuthNone, &backend.MemoryTokens{}, nil),
		account:     suwayomiAccount("https://offline.example"),
		off:         &offlineState{},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	// Wait for the picker to return and start the actual migration on the UI thread.
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	if a.off != nil || a.activeOfflineRoot() != "" {
		t.Error("the local copy should be detached during migration; connecting must not reopen it at the old location")
	}
	runPosts(t, post, "离线目录迁移结果", func() bool { return len(a.toasts) > 0 })

	if a.offlineRoot != to || a.cfg.OfflineDir != to || a.offlineMoving {
		t.Errorf("the location should change to the new directory after moving: %q, %q, %v", a.offlineRoot, a.cfg.OfflineDir, a.offlineMoving)
	}
	if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
		t.Fatalf("want one failure notice; got %+v", a.toasts)
	}
	got := a.toasts[0].Title
	if !strings.HasPrefix(got, "本机下载已移到新位置，但无法打开。") || strings.Contains(got, "移动失败") {
		t.Errorf("notice should say the copy could not be opened at the new location: %q", got)
	}
	if a.off != nil {
		t.Error("if the new location cannot be opened, treat it as having no local copy so Save Locally does not use a nil store")
	}

	// Move back as prompted. Since it opens successfully this time, reattach the offline store without a reconnect.
	openOffline = offline.Location.Open
	a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) { return []string{from}, nil }
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "改回原位置后接回本机副本", func() bool { return a.off != nil && a.off.store != nil })
}

// If a cross-volume move completes but config saving fails, the next launch looks for the old path, so preserve the old directory.
// Otherwise offline copies and unsent progress are unavailable on the next launch.
func TestOfflineMoveKeepsOldDirWhenConfigNotSaved(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	cleaned := make(chan struct{}, 1)
	moveOfflineRoot = func(string, string) (func() (func() error, error), string, error) {
		return func() (func() error, error) {
			return func() error { cleaned <- struct{}{}; return nil }, nil
		}, "", nil
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })
	// Use a file as the config directory to force saving to fail.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 1)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), OfflineDir: from},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "离线目录迁移结果", func() bool { return !a.offlineMoving })
	if len(a.toasts) == 0 {
		t.Error("failure to save config should be reported")
	}
	select {
	case <-cleaned:
		t.Fatal("old offline directory was removed even though config was not saved")
	case <-time.After(300 * time.Millisecond):
	}
}

// simulateCrossVolumeMove copies from/offline to to/offline like MoveRootOwned's cross-volume fallback,
// writes a per-migration ownership token into to/offline, and returns a two-step confirm callback.
func simulateCrossVolumeMove(t *testing.T, cleaned chan<- struct{}) func(string, string) (func() (func() error, error), string, error) {
	t.Helper()
	return func(from, to string) (func() (func() error, error), string, error) {
		src := filepath.Join(from, "offline")
		if _, err := os.Stat(src); os.IsNotExist(err) {
			return func() (func() error, error) {
				return func() error {
					cleaned <- struct{}{}
					return nil
				}, nil
			}, "", nil
		}
		dst := filepath.Join(to, "offline")
		if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
			return nil, "", err
		}
		token, err := offline.MarkCopyOwner(to)
		if err != nil {
			return nil, "", err
		}
		return func() (func() error, error) {
			if err := offline.ClearCopyOwner(to, token); err != nil {
				return nil, err
			}
			return func() error {
				cleaned <- struct{}{}
				return os.RemoveAll(src)
			}, nil
		}, token, nil
	}
}

// If a cross-volume move completes but config saving fails, roll back in-memory paths to the original directory,
// remove the orphaned copy at the destination, and reopen at the original location so new progress is not lost on restart
// and retrying the move later does not fail with ErrMoveTargetOccupied.
func TestOfflineMoveCrossVolumeConfigNotSavedRollsBackAndRecovers(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 71, Page: 4, At: 100}, true); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	moveOfflineRoot = simulateCrossVolumeMove(t, cleaned)
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	// Use a file as the config directory to force saving to fail.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 4)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "跨卷迁移保存失败后回滚并重开原位置", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
	})

	if len(a.toasts) == 0 {
		t.Error("failure to save config should be reported")
	}
	select {
	case <-cleaned:
		t.Fatal("old offline directory cleanup must not run when config was not saved")
	default:
	}
	if a.offlineRoot != from || a.cfg.OfflineDir != "" {
		t.Fatalf("location after unsaved cross-volume move: root %q, config %q; want root %q, config %q", a.offlineRoot, a.cfg.OfflineDir, from, "")
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); err != nil {
		t.Fatalf("original offline directory should be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(to, "offline")); !os.IsNotExist(err) {
		t.Fatalf("orphaned copy at destination should be removed, stat err = %v", err)
	}

	// Write new reading progress in the current session; it must land in from and survive a restart reading on-disk config.
	if err := a.off.store.Record(offline.Progress{Chapter: 71, Page: 9, Read: true, At: 200}, true); err != nil {
		t.Fatal(err)
	}
	restarted, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	got := restarted.Pending()
	if len(got) != 1 || got[0].Page != 9 || !got[0].Read {
		t.Fatalf("after restart opening from, got pending progress %+v; want page=9 read=true", got)
	}

	// Once config is writable again, retrying MoveRoot(from, to) must succeed instead of failing with ErrMoveTargetOccupied.
	cleanup, err := offline.MoveRoot(from, to)
	if err != nil {
		t.Fatalf("retrying MoveRoot(from, to) failed: %v", err)
	}
	if cleanup != nil {
		if err := cleanup(); err != nil {
			t.Fatalf("cleanup after retry MoveRoot failed: %v", err)
		}
	}
}

// When from/offline does not exist before a cross-volume move, an unsaved config change must roll back to from
// without deleting pre-existing data at to/offline.
func TestOfflineMoveCrossVolumeConfigNotSavedMissingSourceKeepsTargetData(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	existing := filepath.Join(to, "offline", "marker")
	if err := os.Mkdir(filepath.Dir(existing), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	moveOfflineRoot = simulateCrossVolumeMove(t, cleaned)
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 4)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json")},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "离线目录迁移结果", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0
	})

	if a.offlineRoot != from || a.cfg.OfflineDir != "" {
		t.Fatalf("location after unsaved move with missing source: root %q, config %q; want root %q, config %q", a.offlineRoot, a.cfg.OfflineDir, from, "")
	}
	data, err := os.ReadFile(existing)
	if err != nil || string(data) != "keep" {
		t.Fatalf("pre-existing target data should not be removed: data=%q err=%v", data, err)
	}
	select {
	case <-cleaned:
		t.Fatal("cleanup must not run when config was not saved")
	default:
	}
}

// If to/offline is replaced by another directory after the cross-volume copy is published and before config saving fails,
// rollback must keep from/offline and its reading progress, must NEVER call removeOfflineDir on the replacement directory,
// and retrying MoveRoot(from, to) must return ErrMoveTargetOccupied.
func TestOfflineMoveCrossVolumeConfigNotSavedReplacedTargetPreserved(t *testing.T) {
	for _, tc := range []struct {
		name               string
		writeMismatchedTok bool
	}{
		{name: "missing_marker"},
		{name: "mismatched_marker", writeMismatchedTok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			addr := "https://offline.example"
			acct := suwayomiAccount(addr)
			st, err := offline.Open(from, acct, addr)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
				t.Fatal(err)
			}
			if err := st.Record(offline.Progress{Chapter: 71, Page: 4, At: 100}, true); err != nil {
				t.Fatal(err)
			}

			cleaned := make(chan struct{}, 1)
			baseMove := simulateCrossVolumeMove(t, cleaned)
			publishedCopy := filepath.Join(t.TempDir(), "published-copy")
			replacementMarker := filepath.Join(to, "offline", "replacement-marker.txt")
			moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
				confirm, token, err := baseMove(srcRoot, dstRoot)
				if err != nil {
					return nil, "", err
				}
				// Simulate an external replacement right after publish and before the migration callback runs.
				dst := filepath.Join(dstRoot, "offline")
				if err := os.Rename(dst, publishedCopy); err != nil {
					return nil, "", err
				}
				if err := os.Mkdir(dst, 0o755); err != nil {
					return nil, "", err
				}
				if err := os.WriteFile(replacementMarker, []byte("foreign-user-data"), 0o644); err != nil {
					return nil, "", err
				}
				if tc.writeMismatchedTok {
					if _, err := offline.MarkCopyOwner(dstRoot); err != nil {
						return nil, "", err
					}
				}
				return confirm, token, nil
			}
			t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

			var removeErr error
			removeOfflineCopy = func(root, tok string) error {
				removeErr = offline.RemoveOwnedCopy(root, tok)
				return removeErr
			}
			t.Cleanup(func() { removeOfflineCopy = offline.RemoveOwnedCopy })

			blocker := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(blocker, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			post := make(chan func(), 4)
			a := &app{
				offlineRoot: from,
				cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr},
				off:         &offlineState{store: st},
				post:        func(apply func()) { post <- apply },
				shell: shell{
					openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
				},
			}
			if err := a.pickOfflineDir(); err != nil {
				t.Fatal(err)
			}
			runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
			runPosts(t, post, "目标被替换后回滚并重开原位置", func() bool {
				return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
			})

			if removeErr == nil {
				t.Fatal("removeOfflineCopy must refuse removal when target ownership does not match")
			}
			if a.offlineRoot != from || a.cfg.OfflineDir != "" {
				t.Fatalf("location after rollback: root %q, config %q; want root %q, config %q", a.offlineRoot, a.cfg.OfflineDir, from, "")
			}
			data, err := os.ReadFile(replacementMarker)
			if err != nil || string(data) != "foreign-user-data" {
				t.Fatalf("replacement-marker.txt must be preserved: data=%q err=%v", data, err)
			}
			if got := a.off.store.Pending(); len(got) != 1 || got[0].Page != 4 {
				t.Fatalf("original reading progress should be preserved at from; got %+v", got)
			}
			if err := a.off.store.Record(offline.Progress{Chapter: 71, Page: 8, At: 200}, true); err != nil {
				t.Fatal(err)
			}
			reopened, err := offline.Open(from, acct, addr)
			if err != nil {
				t.Fatal(err)
			}
			if got := reopened.Pending(); len(got) != 1 || got[0].Page != 8 {
				t.Fatalf("new progress after rollback should persist in from; got %+v", got)
			}
			if _, err := offline.MoveRoot(from, to); !errors.Is(err, offline.ErrMoveTargetOccupied) {
				t.Fatalf("retrying MoveRoot(from, to) with replacement target = %v; want ErrMoveTargetOccupied", err)
			}
			select {
			case <-cleaned:
				t.Fatal("old offline directory cleanup must not run when config was not saved")
			default:
			}
		})
	}
}

// If ownership of to/offline cannot be proven (empty owner token), rollback must preserve to/offline without calling
// removeOfflineDir, keep from/offline usable, and leave subsequent retries returning ErrMoveTargetOccupied.
func TestOfflineMoveCrossVolumeConfigNotSavedUnknownOwnershipPreservesTarget(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
		src, dst := filepath.Join(srcRoot, "offline"), filepath.Join(dstRoot, "offline")
		if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
			return nil, "", err
		}
		// Return no ownership token so the caller cannot prove ownership of dst.
		return func() (func() error, error) {
			return func() error {
				cleaned <- struct{}{}
				return os.RemoveAll(src)
			}, nil
		}, "", nil
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	var removeCalls atomic.Int32
	removeOfflineCopy = func(root, tok string) error {
		removeCalls.Add(1)
		return offline.RemoveOwnedCopy(root, tok)
	}
	t.Cleanup(func() { removeOfflineCopy = offline.RemoveOwnedCopy })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 4)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "归属未知时回滚并保留目标目录", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
	})

	if removeCalls.Load() != 0 {
		t.Fatalf("removeOfflineCopy must not be called when ownership is unknown; calls=%d", removeCalls.Load())
	}
	if a.offlineRoot != from || a.cfg.OfflineDir != "" {
		t.Fatalf("location after rollback: root %q, config %q; want root %q, config %q", a.offlineRoot, a.cfg.OfflineDir, from, "")
	}
	if _, err := os.Stat(filepath.Join(to, "offline")); err != nil {
		t.Fatalf("target directory with unknown ownership must be preserved: %v", err)
	}
	if _, err := offline.MoveRoot(from, to); !errors.Is(err, offline.ErrMoveTargetOccupied) {
		t.Fatalf("retrying MoveRoot(from, to) with preserved target = %v; want ErrMoveTargetOccupied", err)
	}
	select {
	case <-cleaned:
		t.Fatal("old offline directory cleanup must not run when config was not saved")
	default:
	}
}

// On a successful cross-volume move where config saves cleanly, cleanup removes both the old source directory
// and the temporary ownership marker at the destination.
func TestOfflineMoveCrossVolumeConfigSavedClearsOwnerMarker(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	var issuedToken string
	baseMove := simulateCrossVolumeMove(t, cleaned)
	moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
		confirm, tok, err := baseMove(srcRoot, dstRoot)
		issuedToken = tok
		return confirm, tok, err
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	post := make(chan func(), 4)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(t.TempDir(), "config.json"), Server: addr},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "跨卷迁移保存成功后重开新位置并完成旧目录清理", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
	})
	select {
	case <-cleaned:
	default:
		t.Fatal("expected source cleanup to run after successful config save")
	}
	if issuedToken == "" {
		t.Fatal("expected non-empty ownership token from cross-volume move")
	}
	if _, srcErr := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(srcErr) {
		t.Fatalf("expected source directory to be removed after successful save, stat err = %v", srcErr)
	}
	if verifyErr := offline.VerifyCopyOwner(to, issuedToken); verifyErr == nil {
		t.Fatal("expected destination ownership marker to be cleared after successful save")
	}
}

// If cleaning up the orphaned destination copy fails (e.g. permission error or file lock), keep memory and mounted store
// pointing to from, release offlineMoving/inflight, and finish any deferred quit without reverting to to.
func TestOfflineMoveCrossVolumeConfigNotSavedCleanupFailureDegradesSafely(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	moveOfflineRoot = simulateCrossVolumeMove(t, cleaned)
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	removeErr := errors.New("permission denied")
	removeOfflineCopy = func(string, string) error { return removeErr }
	t.Cleanup(func() { removeOfflineCopy = offline.RemoveOwnedCopy })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 4)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr, OfflineDir: from},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "清理失败后回滚并重开原位置", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
	})

	if a.offlineRoot != from || a.cfg.OfflineDir != from {
		t.Fatalf("after cleanup failure, location should remain at from: root %q, config %q", a.offlineRoot, a.cfg.OfflineDir)
	}
	// Recording new progress should still persist to from even though cleaning to/offline failed.
	if err := a.off.store.Record(offline.Progress{Chapter: 71, Page: 6, At: 150}, true); err != nil {
		t.Fatal(err)
	}
	reopened, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Pending(); len(got) != 1 || got[0].Page != 6 {
		t.Fatalf("expected progress to land in from after cleanup failure; got %+v", got)
	}
	if !a.readyToQuit() {
		t.Fatal("subsequent quit should not be blocked after cleanup failure completes")
	}
	select {
	case <-cleaned:
		t.Fatal("old offline directory cleanup must not run when config was not saved")
	default:
	}
}

// While cleaning up the orphaned destination copy after a failed config save, offlineMoving and inflight must gate
// concurrent directory changes and defer app quit until cleanup completes.
func TestOfflineMoveCrossVolumeConfigNotSavedCleanupGatesConcurrencyAndQuit(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	moveOfflineRoot = simulateCrossVolumeMove(t, cleaned)
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	removeStarted := make(chan string, 1)
	releaseRemove := make(chan struct{})
	removeOfflineCopy = func(root, tok string) error {
		removeStarted <- filepath.Join(root, "offline")
		<-releaseRemove
		return offline.RemoveOwnedCopy(root, tok)
	}
	t.Cleanup(func() { removeOfflineCopy = offline.RemoveOwnedCopy })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 4)
	pickerCalls := 0
	quitCalled := false
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr, OfflineDir: from},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) {
				pickerCalls++
				return []string{to}, nil
			},
			quit: func() { quitCalled = true },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })

	// Advance until the move callback posts and starts async destination cleanup.
	var removedPath string
	for removedPath == "" {
		select {
		case apply := <-post:
			apply()
		case removedPath = <-removeStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for destination cleanup to start")
		}
	}
	if removedPath != filepath.Join(to, "offline") {
		t.Fatalf("unexpected cleanup target %q; want %q", removedPath, filepath.Join(to, "offline"))
	}
	// During background removal: paths are rolled back, offline store at from is already reopened and readable,
	// while offlineCleaning and inflight still gate concurrent moves and quit.
	if a.offlineRoot != from || a.cfg.OfflineDir != from {
		t.Fatalf("paths should be rolled back before cleanup finishes: root %q, config %q", a.offlineRoot, a.cfg.OfflineDir)
	}
	runPosts(t, post, "后台删除目标副本期间原位置离线内容立即可用", func() bool {
		return !a.offlineMoving && a.offlineCleaning && a.off != nil && a.off.store != nil
	})
	if a.activeOfflineRoot() != from || a.inflight.Load() != 1 {
		t.Fatalf("expected background cleanup to keep from active while holding inflight: active=%q inflight=%d", a.activeOfflineRoot(), a.inflight.Load())
	}
	if err := a.off.store.Record(offline.Progress{Chapter: 71, Page: 3, At: 120}, true); err != nil {
		t.Fatalf("recording progress while background target deletion is blocked failed: %v", err)
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatalf("gated pickOfflineDir returned unexpected error: %v", err)
	}
	if pickerCalls != 1 {
		t.Fatalf("concurrent pickOfflineDir should be ignored during cleanup; pickerCalls=%d", pickerCalls)
	}
	if a.readyToQuit() {
		t.Fatal("quit should be deferred while destination cleanup is in progress")
	}
	if quitCalled {
		t.Fatal("shell.quit must not run before destination cleanup finishes")
	}

	close(releaseRemove)
	runPosts(t, post, "清理完成后释放门控并退出", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && quitCalled
	})
	if _, err := os.Stat(filepath.Join(to, "offline")); !os.IsNotExist(err) {
		t.Fatalf("destination copy should be removed after cleanup completes, stat err = %v", err)
	}
	// After cleanup finishes, retrying MoveRoot(from, to) must succeed.
	retryCleanup, err := offline.MoveRoot(from, to)
	if err != nil {
		t.Fatalf("retrying MoveRoot(from, to) after cleanup failed: %v", err)
	}
	if retryCleanup != nil {
		if err := retryCleanup(); err != nil {
			t.Fatalf("cleanup after retry MoveRoot failed: %v", err)
		}
	}
}

// Even if to/offline is swapped out for a foreign directory right as discardCopiedOfflineRoot begins removal,
// handle-based ownership verification inside offline.RemoveOwnedCopy must preserve the foreign marker,
// keep from/offline and reading progress intact, and leave retrying MoveRoot returning ErrMoveTargetOccupied.
func TestOfflineMoveCrossVolumeConfigNotSavedTOCTOUSwapPreservesForeignMarker(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 71, Page: 4, At: 100}, true); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	moveOfflineRoot = simulateCrossVolumeMove(t, cleaned)
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	aside := filepath.Join(t.TempDir(), "swapped-copy")
	foreignMarker := filepath.Join(to, "offline", "replacement-marker.txt")
	var removeErr error
	removeOfflineCopy = func(root, tok string) error {
		dst := filepath.Join(root, "offline")
		if err := os.Rename(dst, aside); err != nil {
			return err
		}
		if err := os.Mkdir(dst, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(foreignMarker, []byte("foreign-toctou-data"), 0o644); err != nil {
			return err
		}
		removeErr = offline.RemoveOwnedCopy(root, tok)
		return removeErr
	}
	t.Cleanup(func() { removeOfflineCopy = offline.RemoveOwnedCopy })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 4)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "TOCTOU 替换后回滚并重开原位置", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
	})

	if removeErr == nil {
		t.Fatal("RemoveOwnedCopy must return an error after TOCTOU swap")
	}
	data, err := os.ReadFile(foreignMarker)
	if err != nil || string(data) != "foreign-toctou-data" {
		t.Fatalf("foreign replacement marker must be preserved after TOCTOU swap: data=%q err=%v", data, err)
	}
	if a.offlineRoot != from || a.cfg.OfflineDir != "" {
		t.Fatalf("location after rollback: root %q, config %q; want root %q, config %q", a.offlineRoot, a.cfg.OfflineDir, from, "")
	}
	if got := a.off.store.Pending(); len(got) != 1 || got[0].Page != 4 {
		t.Fatalf("original reading progress should be preserved at from; got %+v", got)
	}
	if _, err := offline.MoveRoot(from, to); !errors.Is(err, offline.ErrMoveTargetOccupied) {
		t.Fatalf("retrying MoveRoot(from, to) = %v; want ErrMoveTargetOccupied", err)
	}
	select {
	case <-cleaned:
		t.Fatal("old offline directory cleanup must not run when config was not saved")
	default:
	}
}

// On a cross-volume move where config saves cleanly, if to/offline is missing or replaced before cleanup() runs,
// cleanup() must abort without deleting from/offline, and the app must roll back memory, saved config, and mounted store to from.
func TestOfflineMoveCrossVolumeConfigSavedCleanupDestinationInvalidRollsBack(t *testing.T) {
	for _, tc := range []struct {
		name        string
		replaceDest bool
	}{
		{name: "missing_destination", replaceDest: false},
		{name: "replaced_destination", replaceDest: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			addr := "https://offline.example"
			acct := suwayomiAccount(addr)
			st, err := offline.Open(from, acct, addr)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
				t.Fatal(err)
			}
			if err := st.Record(offline.Progress{Chapter: 71, Page: 4, At: 100}, true); err != nil {
				t.Fatal(err)
			}

			cleaned := make(chan struct{}, 1)
			baseMove := simulateCrossVolumeMove(t, cleaned)
			aside := filepath.Join(t.TempDir(), "moved-aside")
			foreignMarker := filepath.Join(to, "offline", "replacement-marker.txt")
			moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
				confirm, tok, err := baseMove(srcRoot, dstRoot)
				if err != nil {
					return nil, "", err
				}
				return func() (func() error, error) {
					dst := filepath.Join(dstRoot, "offline")
					if err := os.Rename(dst, aside); err != nil {
						return nil, err
					}
					if tc.replaceDest {
						if err := os.Mkdir(dst, 0o755); err != nil {
							return nil, err
						}
						if err := os.WriteFile(foreignMarker, []byte("foreign-saved-path"), 0o644); err != nil {
							return nil, err
						}
					}
					return confirm()
				}, tok, nil
			}
			t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

			cfgPath := filepath.Join(t.TempDir(), "config.json")
			post := make(chan func(), 4)
			a := &app{
				offlineRoot: from,
				cfg:         &config{path: cfgPath, Server: addr, OfflineDir: from},
				off:         &offlineState{store: st},
				post:        func(apply func()) { post <- apply },
				shell: shell{
					openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
				},
			}
			if err := a.pickOfflineDir(); err != nil {
				t.Fatal(err)
			}
			runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
			runPosts(t, post, "目标失效后回滚到原位置并重开", func() bool {
				return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
			})

			select {
			case <-cleaned:
				t.Fatal("old offline directory removal must not run when destination verification failed")
			default:
			}

			if a.offlineRoot != from || a.cfg.OfflineDir != from {
				t.Fatalf("location after invalid-destination cleanup rollback: root %q, config %q; want %q", a.offlineRoot, a.cfg.OfflineDir, from)
			}
			savedCfg := loadConfig(filepath.Dir(cfgPath))
			if savedCfg.OfflineDir != from {
				t.Fatalf("on-disk config OfflineDir = %q; want %q", savedCfg.OfflineDir, from)
			}
			if len(a.toasts) == 0 {
				t.Error("expected user-facing error notice when destination became invalid during cleanup")
			}
			if got := a.off.store.Pending(); len(got) != 1 || got[0].Page != 4 {
				t.Fatalf("original reading progress should be preserved at from; got %+v", got)
			}
			if err := a.off.store.Record(offline.Progress{Chapter: 71, Page: 11, Read: true, At: 250}, true); err != nil {
				t.Fatal(err)
			}
			reopened, err := offline.Open(from, acct, addr)
			if err != nil {
				t.Fatal(err)
			}
			if got := reopened.Pending(); len(got) != 1 || got[0].Page != 11 || !got[0].Read {
				t.Fatalf("new progress after rollback should persist in from; got %+v", got)
			}
			if tc.replaceDest {
				data, err := os.ReadFile(foreignMarker)
				if err != nil || string(data) != "foreign-saved-path" {
					t.Fatalf("foreign replacement marker must remain untouched: data=%q err=%v", data, err)
				}
			}
		})
	}
}

// After a cross-volume move saves config and clears the destination's ownership marker,
// the new location must reopen and become readable immediately even while deleting the
// old directory in the background is blocked; background deletion still blocks starting
// another move and defers app quit until it finishes.
func TestOfflineMoveCrossVolumeNewLocationReadableWhileOldDirRemovalBlocked(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("offline-page-0")); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(10); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	baseMove := simulateCrossVolumeMove(t, cleaned)
	removeOldStarted := make(chan struct{}, 1)
	releaseRemoveOld := make(chan struct{})
	moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
		confirm, tok, err := baseMove(srcRoot, dstRoot)
		if err != nil {
			return nil, "", err
		}
		return func() (func() error, error) {
			removeOld, err := confirm()
			if err != nil || removeOld == nil {
				return removeOld, err
			}
			return func() error {
				removeOldStarted <- struct{}{}
				<-releaseRemoveOld
				return removeOld()
			}, nil
		}, tok, nil
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	post := make(chan func(), 8)
	pickerCalls := 0
	quitCalled := false
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: cfgPath, Server: addr, OfflineDir: from},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) {
				pickerCalls++
				return []string{to}, nil
			},
			quit: func() { quitCalled = true },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })

	// Advance until background deletion of from/offline has started and is blocked.
	started := false
	for !started {
		select {
		case apply := <-post:
			apply()
		case <-removeOldStarted:
			started = true
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for background removal of old directory to start")
		}
	}

	// While old directory deletion is blocked, the store at to must already reopen and serve offline pages.
	runPosts(t, post, "旧目录删除阻塞期间新位置离线内容已可读", func() bool {
		return !a.offlineMoving && a.offlineCleaning && a.off != nil && a.off.store != nil
	})
	if a.offlineRoot != to || a.activeOfflineRoot() != to {
		t.Fatalf("expected active offline root at to (%q); got root=%q active=%q", to, a.offlineRoot, a.activeOfflineRoot())
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); err != nil {
		t.Fatalf("from/offline should still be present while removal is blocked: %v", err)
	}
	pageData, err := a.off.store.Page(71, 0)
	if err != nil || string(pageData) != "offline-page-0" {
		t.Fatalf("reading offline page from new location while old dir removal is blocked: data=%q err=%v", pageData, err)
	}

	// Background deletion must still block starting another move and defer app quit.
	if err := a.pickOfflineDir(); err != nil {
		t.Fatalf("gated pickOfflineDir returned unexpected error: %v", err)
	}
	if pickerCalls != 1 {
		t.Fatalf("concurrent pickOfflineDir should be ignored during background cleanup; pickerCalls=%d", pickerCalls)
	}
	if a.readyToQuit() {
		t.Fatal("quit should be deferred while old directory removal is still running")
	}
	if quitCalled {
		t.Fatal("shell.quit must not run before old directory removal finishes")
	}

	close(releaseRemoveOld)
	runPosts(t, post, "旧目录删除完成后释放门控并退出", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && quitCalled
	})
	if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
		t.Fatalf("old offline directory should be removed after background deletion finishes, stat err = %v", err)
	}
}

// When finishCrossVolumeMove rolls back because the destination became invalid and saving
// the rolled-back configuration fails again, the user must receive an explicit localized notice
// (in addition to the localized ErrMoveOwnerMismatch move failure) while from remains open.
func TestOfflineMoveCrossVolumeRollbackConfigSaveFailureNotifiesUser(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}

	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.json")
	blocker := filepath.Join(t.TempDir(), "blocker-file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	baseMove := simulateCrossVolumeMove(t, cleaned)
	aside := filepath.Join(t.TempDir(), "moved-aside")

	post := make(chan func(), 8)
	var a *app
	moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
		confirm, tok, err := baseMove(srcRoot, dstRoot)
		if err != nil {
			return nil, "", err
		}
		return func() (func() error, error) {
			// Replace to/offline with a directory carrying a mismatched owner token so confirm() returns ErrMoveOwnerMismatch.
			dst := filepath.Join(dstRoot, "offline")
			if err := os.Rename(dst, aside); err != nil {
				return nil, err
			}
			if err := os.Mkdir(dst, 0o755); err != nil {
				return nil, err
			}
			if _, err := offline.MarkCopyOwner(dstRoot); err != nil {
				return nil, err
			}
			// Force the subsequent rollback saveConfig() to fail by pointing cfg.path under a regular file.
			a.post(func() { a.cfg.path = filepath.Join(blocker, "config.json") })
			return confirm()
		}, tok, nil
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	a = &app{
		offlineRoot: from,
		cfg:         &config{path: cfgPath, Server: addr, OfflineDir: from},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			locale:   func() string { return "zh-Hans" },
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "回滚写盘失败后提示用户并重开原位置", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
	})

	if a.offlineRoot != from || a.cfg.OfflineDir != from {
		t.Fatalf("in-memory location should roll back to from: root=%q config=%q", a.offlineRoot, a.cfg.OfflineDir)
	}
	zh := a.messages()
	wantMoveFail := zh.SettingsOfflineMoveFailed(zh.OfflineStoreMoveOwnerMismatch())
	wantRollbackSaveFail := zh.SettingsOfflineMoveRollbackSaveFailed()
	var sawMoveFail, sawRollbackSaveFail bool
	for _, toast := range a.toasts {
		if toast.Title == wantMoveFail {
			sawMoveFail = true
		}
		if toast.Title == wantRollbackSaveFail {
			sawRollbackSaveFail = true
		}
	}
	if !sawMoveFail {
		t.Errorf("expected localized move failure toast %q; got %+v", wantMoveFail, a.toasts)
	}
	if !sawRollbackSaveFail {
		t.Errorf("expected localized rollback config save failure toast %q; got %+v", wantRollbackSaveFail, a.toasts)
	}
}

// If a move on the same volume completes but config saving fails, the next launch opens the old path.
// Put the directory back there, or offline copies and unsent progress would seem to have vanished.
func TestOfflineMoveReturnsWhenConfigNotSaved(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	st, err := offline.Open(from, suwayomiAccount(addr), addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 71, Page: 4, At: 100}, true); err != nil {
		t.Fatal(err)
	}
	// Use a file as the config directory to force saving to fail.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 1)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "接回本机副本", func() bool { return a.off != nil && a.off.store != nil })

	if a.offlineRoot != from || a.cfg.OfflineDir != "" || a.offlineMoving {
		t.Errorf("location after an unsaved move: root %q, config %q, moving %v; want the original location", a.offlineRoot, a.cfg.OfflineDir, a.offlineMoving)
	}
	if len(a.toasts) == 0 {
		t.Error("failure to save config should be reported")
	}
	// The next launch still reads the old location from the config on disk.
	next, err := offline.Open(from, suwayomiAccount(addr), addr)
	if err != nil {
		t.Fatal(err)
	}
	if got := next.Pending(); len(got) != 1 || got[0].Page != 4 {
		t.Fatalf("unsent progress at the location used by the next launch: %v", got)
	}
}

// Without an offline directory yet, nothing is moved. An unsaved change must not take data that was already at the chosen location.
func TestUnsavedOfflineDirChangeLeavesExistingData(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	existing := filepath.Join(to, "offline", "marker")
	if err := os.Mkdir(filepath.Dir(existing), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// Use a file as the config directory to force saving to fail.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 1)
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json")},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
	runPosts(t, post, "离线目录迁移结果", func() bool { return !a.offlineMoving })
	if _, err := os.Stat(existing); err != nil {
		t.Errorf("data already at the chosen location was moved: %v", err)
	}
	if a.offlineRoot != from || a.cfg.OfflineDir != "" {
		t.Errorf("location after an unsaved change: root %q, config %q; want the original location", a.offlineRoot, a.cfg.OfflineDir)
	}
}

// runPosts executes callbacks posted to the UI thread in order until done.
func runPosts(t *testing.T, post chan func(), what string, done func() bool) {
	t.Helper()
	for !done() {
		select {
		case apply := <-post:
			apply()
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

type countDetails struct {
	backend.Conn
	n *atomic.Int32
}

func (c countDetails) MangaDetail(context.Context, int, bool) (backend.MangaDetail, error) {
	c.n.Add(1)
	return backend.MangaDetail{}, errors.New("测试里不取详情")
}

// A sign-in started mid-move sees an empty path and cannot open the offline store. If it returns after migration, reopen the store at its new location.
// Do not discard the reattached store and leave it closed. Send pending progress after reopening it.
func TestLoginOverlappingOfflineMoveReopensStore(t *testing.T) {
	root := t.TempDir()
	acct := suwayomiAccount("https://offline.example")
	st, err := offline.Open(root, acct, "https://offline.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "虚构作品", Chapters: []offline.Chapter{{ID: 71, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 71, Page: 3, At: 100}, true); err != nil {
		t.Fatal(err)
	}
	details := &atomic.Int32{}
	post := make(chan func(), 1)
	a := &app{
		offlineRoot: root,
		cfg:         &config{Server: "https://offline.example", OfflineDir: root},
		conn:        countDetails{suwayomi.NewSession("https://offline.example", backend.AuthNone, &backend.MemoryTokens{}, nil), details},
		post:        func(apply func()) { post <- apply },
	}
	a.offlineMoving = true
	stale := a.activeOfflineRoot()
	a.offlineMoving = false // The migration finishes before sign-in returns.
	a.useAccount(acct, nil, stale, nil)
	runPosts(t, post, "登录后按新位置重开本机副本", func() bool { return a.off != nil && a.off.store != nil && details.Load() > 0 })
	if got := a.off.store.Owner(); got != acct {
		t.Errorf("the reopened copy belongs to %+v; want the account that just signed in", got)
	}
}

// If the offline store cannot open, show a notice once and keep the reason for Settings instead of only logging it. Clear it after a successful retry.
func TestOfflineOpenFailureIsReported(t *testing.T) {
	root := t.TempDir()
	openOffline = func(offline.Location, backend.Account, string) (*offline.Store, error) {
		return nil, offline.ErrNoLocation
	}
	t.Cleanup(func() { openOffline = offline.Location.Open })

	post := make(chan func(), 1)
	srv := httptest.NewServer(apitest.New("NONE"))
	t.Cleanup(srv.Close)
	acct := suwayomiAccount(srv.URL)
	a := &app{
		offlineRoot: root,
		cfg:         &config{Server: srv.URL, OfflineDir: root, Account: &acct},
		conn:        suwayomi.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil),
		post:        func(apply func()) { post <- apply },
	}
	_, st, err := openAccount(context.Background(), a.conn, acct.Instance, srv.URL, a.offlineLocation(), nil)
	a.useAccount(acct, st, root, err)
	if a.off != nil || !errors.Is(a.offlineOpenErr, offline.ErrNoLocation) {
		t.Fatalf("open failure should record its cause: off=%v err=%v", a.off, a.offlineOpenErr)
	}
	if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
		t.Fatalf("want one failure notice; got %+v", a.toasts)
	}

	openOffline = offline.Location.Open
	a.reopenOffline(a.cfg.lastAccount(), false)
	runPosts(t, post, "重试打开离线副本", func() bool { return a.off != nil })
	if a.offlineOpenErr != nil {
		t.Errorf("a successful open should clear the failure cause: %v", a.offlineOpenErr)
	}
}

func TestOfflineMoveBlocksManagedDirectoriesAndSymlinkedRoots(t *testing.T) {
	base := storageTemp(t)
	from := filepath.Join(base, "offline-root")
	cfgDir := filepath.Join(base, "config")
	cacheDir := filepath.Join(base, "cache")
	realLocal := filepath.Join(base, "real-local")
	for _, d := range []string{from, cfgDir, cacheDir, realLocal} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkLocal := filepath.Join(base, "link-local")
	if err := os.Symlink(realLocal, linkLocal); err != nil {
		t.Skip(err)
	}

	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 9, Title: "虚构作品", Chapters: []offline.Chapter{{ID: 91, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 4096)
	for i := range payload {
		payload[i] = byte(i%251 + 1)
	}
	w, err := st.Begin(9, 91)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(payload); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(100); err != nil {
		t.Fatal(err)
	}

	post := make(chan func(), 8)
	a := &app{
		offlineRoot: from,
		cacheRoot:   cacheDir,
		dial:        connect.NewDialer(linkLocal),
		cfg:         &config{path: filepath.Join(cfgDir, "config.json"), Server: addr, OfflineDir: from},
		account:     acct,
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
	}
	if err := a.cfg.save(); err != nil {
		t.Fatal(err)
	}

	blockedTargets := []struct {
		name string
		path string
	}{
		{name: "bookmark-media", path: bookmarkmedia.Root(cfgDir)},
		{name: "bookmark-media nested", path: filepath.Join(bookmarkmedia.Root(cfgDir), "nested")},
		{name: "bookmark-spreads", path: bookmarkMateRoot(cfgDir)},
		{name: "covers", path: filepath.Join(cacheDir, "covers")},
		{name: "pages", path: filepath.Join(cacheDir, "pages", "sub")},
		{name: "upscale-cache", path: filepath.Join(cacheDir, "upscale-cache")},
		{name: "upscale-plugins", path: filepath.Join(cacheDir, "upscale-plugins")},
		{name: "snap", path: snapDir(cacheDir)},
		{name: "snap nested", path: filepath.Join(snapDir(cacheDir), "nested")},
		{name: "widgets", path: filepath.Join(cfgDir, widgetsnap.DirName)},
		{name: "widgets nested", path: filepath.Join(cfgDir, widgetsnap.DirName, "nested")},
		{name: "symlinked local", path: realLocal},
		{name: "symlinked local nested", path: filepath.Join(realLocal, "uncreated")},
	}

	wantConflict := zh.SettingsOfflineMoveFailed(zh.SettingsStorageConflict())
	wantFileBlocked := zh.SettingsOfflineMoveFailed(offlineErrorText(zh, offline.ErrMoveTargetBlocked))
	if wantConflict == wantFileBlocked {
		t.Fatalf("managed directory conflict notice must differ from file-named-offline notice: %q", wantConflict)
	}
	for _, tc := range blockedTargets {
		t.Run(tc.name, func(t *testing.T) {
			a.toasts = nil
			a.startOfflineMove(tc.path)
			runPosts(t, post, "等待拦截离线目录迁移", func() bool {
				return !a.offlineMoving && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
			})
			if a.offlineRoot != from || a.cfg.OfflineDir != from {
				t.Fatalf("offline path changed on blocked move: root=%q cfg=%q", a.offlineRoot, a.cfg.OfflineDir)
			}
			if len(a.toasts) == 0 || a.toasts[0].Title != wantConflict {
				t.Fatalf("toasts = %+v; want %q", a.toasts, wantConflict)
			}
			if _, err := os.Stat(filepath.Join(tc.path, "offline")); !os.IsNotExist(err) {
				t.Fatalf("blocked target should not receive offline dir: stat err = %v", err)
			}
			if _, err := os.Stat(filepath.Join(tc.path, ".offline-moving")); !os.IsNotExist(err) {
				t.Fatalf("blocked target should not receive .offline-moving: stat err = %v", err)
			}
			if _, err := os.Stat(filepath.Join(from, "offline")); err != nil {
				t.Fatalf("source offline dir should remain intact: %v", err)
			}
			if bmUsage := storageUsage(bookmarkmedia.Root(cfgDir)); bmUsage != 0 {
				t.Fatalf("bookmark-media should not double-count offline data: got %d bytes", bmUsage)
			}
		})
	}

	// Self-move must continue to report ErrMoveIntoSelf instead of ErrMoveTargetBlocked.
	a.toasts = nil
	selfTarget := filepath.Join(from, "offline", "nested")
	a.startOfflineMove(selfTarget)
	runPosts(t, post, "等待自迁入校验结果", func() bool {
		return !a.offlineMoving && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
	})
	wantSelf := zh.SettingsOfflineMoveFailed(offlineErrorText(zh, offline.ErrMoveIntoSelf))
	if len(a.toasts) == 0 || a.toasts[0].Title != wantSelf {
		t.Fatalf("self-move toasts = %+v; want %q", a.toasts, wantSelf)
	}

	// Empty cache/bookmark/local roots must not construct relative paths that block valid moves.
	validTarget := filepath.Join(base, "valid-target")
	if err := os.MkdirAll(validTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	minimal := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(cfgDir, "minimal.json"), Server: addr, OfflineDir: from},
		account:     acct,
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
	}
	minimal.startOfflineMove(validTarget)
	runPosts(t, post, "空托管根目录时允许迁移到合法外部目录", func() bool {
		return !minimal.offlineMoving && minimal.inflight.Load() == 0 && minimal.offlineRoot == validTarget && minimal.off != nil && minimal.off.store != nil
	})
	if len(minimal.toasts) != 0 {
		t.Fatalf("unexpected error toast on valid move: %+v", minimal.toasts)
	}
	if _, err := os.Stat(filepath.Join(validTarget, "offline")); err != nil {
		t.Fatalf("valid target should contain moved offline dir: %v", err)
	}
}

func TestOfflineMoveWaitsForInFlightSync(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()
	cfgDir := t.TempDir()
	addr := "https://offline.example"
	owner := suwayomiAccount(addr)

	st, err := offline.Open(from, owner, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{
		ID:       1,
		Title:    "虚构作品",
		Chapters: []offline.Chapter{{ID: 1001, Order: 1, Name: "第 1 话"}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 1001, Page: 5, Read: true, At: 200}, true); err != nil {
		t.Fatal(err)
	}

	moveStarted := make(chan struct{}, 1)
	origMove := moveOfflineRoot
	moveOfflineRoot = func(src, dst string) (func() (func() error, error), string, error) {
		select {
		case moveStarted <- struct{}{}:
		default:
		}
		return origMove(src, dst)
	}
	t.Cleanup(func() { moveOfflineRoot = origMove })

	saveStarted := make(chan struct{})
	releaseSave := make(chan struct{})
	var saveOnce atomic.Bool
	conn := &stubSyncConn{
		details: map[int]backend.MangaDetail{
			1: {
				Chapters: []backend.Chapter{{ID: 1001, Pages: 10, LastPage: 0, Read: false}},
			},
		},
		onSave: func(p backend.Progress) {
			if saveOnce.CompareAndSwap(false, true) {
				close(saveStarted)
				<-releaseSave
			}
		},
	}

	h := newSyncAppHarness(t, owner, st, conn)
	h.do(func() {
		h.a.offlineRoot = from
		h.a.cfg = &config{path: filepath.Join(cfgDir, "config.json"), Server: addr, OfflineDir: from}
		if err := h.a.cfg.save(); err != nil {
			t.Fatal(err)
		}
		h.a.syncOffline()
	})

	select {
	case <-saveStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SaveProgress to start")
	}

	// Trigger offline directory move while SaveProgress is still in flight.
	// Also verify syncOffline and a second startOfflineMove are ignored while moving.
	h.do(func() {
		h.a.startOfflineMove(to)
		h.a.startOfflineMove(to)
		h.a.syncOffline()
		if h.a.offlineSyncAgain {
			t.Error("syncOffline should not set offlineSyncAgain while offlineMoving is true")
		}
	})

	select {
	case <-moveStarted:
		close(releaseSave)
		t.Fatal("moveOfflineRoot started before in-flight syncOffline finished")
	case <-time.After(150 * time.Millisecond):
	}
	close(releaseSave)

	// Wait until move, reopen, and any follow-up sync settle completely.
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		var done bool
		h.do(func() {
			done = !h.a.offlineMoving && !h.a.offlineCleaning && !h.a.offlineSyncing && !h.a.offlineSyncAgain &&
				h.a.inflight.Load() == 0 && h.a.offlineRoot == to && h.a.off != nil && h.a.off.store != nil
		})
		if done {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for move and sync to settle (moving=%v syncing=%v inflight=%d)",
				h.a.offlineMoving, h.a.offlineSyncing, h.a.inflight.Load())
		case <-time.After(5 * time.Millisecond):
		}
	}

	if got := len(conn.savedProgress()); got != 1 {
		t.Errorf("SaveProgress calls = %d; want 1", got)
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
		t.Errorf("old offline directory should not be recreated after move: stat err = %v", err)
	}
	reopened, err := offline.Open(to, owner, addr)
	if err != nil {
		t.Fatalf("reopen moved store: %v", err)
	}
	if pending := reopened.PendingByManga(); len(pending) != 0 {
		t.Errorf("moved store pending queue = %+v; want empty", pending)
	}
}

func TestOfflineMoveBlockedWhileSyncing(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()
	cfgDir := t.TempDir()

	var dialogCalls atomic.Int32
	dialogStarted := make(chan struct{}, 1)
	releaseDialog := make(chan struct{})
	post := make(chan func(), 8)

	a := &app{
		offlineRoot:    from,
		offlineSyncing: true,
		cfg:            &config{path: filepath.Join(cfgDir, "config.json"), OfflineDir: from},
		post:           func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) {
				dialogCalls.Add(1)
				select {
				case dialogStarted <- struct{}{}:
				default:
				}
				<-releaseDialog
				return []string{to}, nil
			},
		},
	}

	// 1. UI button must be disabled while offlineSyncing is true.
	tt := newTester(a.offlineSettings)
	_ = tt.Click(zh.SettingsOfflineChange())
	if got := dialogCalls.Load(); got != 0 {
		t.Fatalf("change button opened folder picker while offlineSyncing=true (calls=%d)", got)
	}

	// 2. Pre-dialog pickOfflineDir gate must return early while offlineSyncing is true.
	if err := a.pickOfflineDir(); err != nil {
		t.Fatalf("pickOfflineDir returned unexpected error: %v", err)
	}
	if a.offlinePicking || dialogCalls.Load() != 0 {
		t.Fatalf("pickOfflineDir should not start picker while offlineSyncing=true (picking=%v calls=%d)", a.offlinePicking, dialogCalls.Load())
	}

	// 3. Post-dialog pickOfflineDir gate: syncOffline starts while the folder dialog is open.
	a.offlineSyncing = false
	if err := a.pickOfflineDir(); err != nil {
		t.Fatalf("pickOfflineDir returned unexpected error: %v", err)
	}
	select {
	case <-dialogStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for folder dialog to open")
	}

	a.offlineSyncing = true
	close(releaseDialog)
	runPosts(t, post, "等待目录选择器返回并被同步态拦截", func() bool {
		return !a.offlinePicking && a.inflight.Load() == 0
	})
	if a.offlineMoving || a.offlineRoot != from {
		t.Fatalf("move should not start when offlineSyncing became true during dialog (moving=%v root=%q)", a.offlineMoving, a.offlineRoot)
	}
}

type lateReturnSyncConn struct {
	*stubSyncConn
	saveStarted chan struct{}
	releaseSave chan struct{}
	once        atomic.Bool
}

func (c *lateReturnSyncConn) SaveProgress(ctx context.Context, p backend.Progress) (backend.Unread, error) {
	if c.once.CompareAndSwap(false, true) {
		close(c.saveStarted)
		<-c.releaseSave
		// Return success even if ctx was cancelled while in flight, simulating a response
		// arriving right as resetSession ran so syncOffline still calls st.Settle(p).
		c.stubSyncConn.mu.Lock()
		c.stubSyncConn.saved = append(c.stubSyncConn.saved, p)
		c.stubSyncConn.mu.Unlock()
		return backend.Unread{Manga: p.Chapter / 1000}, nil
	}
	return c.stubSyncConn.SaveProgress(ctx, p)
}

func TestOfflineMoveDrainsStaleSyncAcrossSessionReset(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()
	cfgDir := t.TempDir()
	addr := "https://offline.example"
	owner := suwayomiAccount(addr)

	st, err := offline.Open(from, owner, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{
		ID:       1,
		Title:    "虚构作品",
		Chapters: []offline.Chapter{{ID: 1001, Order: 1, Name: "第 1 话"}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 1001, Page: 5, Read: true, At: 200}, true); err != nil {
		t.Fatal(err)
	}

	moveStarted := make(chan struct{}, 1)
	origMove := moveOfflineRoot
	moveOfflineRoot = func(src, dst string) (func() (func() error, error), string, error) {
		select {
		case moveStarted <- struct{}{}:
		default:
		}
		return origMove(src, dst)
	}
	t.Cleanup(func() { moveOfflineRoot = origMove })

	saveStarted := make(chan struct{})
	releaseSave := make(chan struct{})
	conn := &lateReturnSyncConn{
		stubSyncConn: &stubSyncConn{
			details: map[int]backend.MangaDetail{
				1: {
					Chapters: []backend.Chapter{{ID: 1001, Pages: 10, LastPage: 0, Read: false}},
				},
			},
		},
		saveStarted: saveStarted,
		releaseSave: releaseSave,
	}

	h := newSyncAppHarness(t, owner, st, conn)
	h.do(func() {
		h.a.offlineRoot = from
		h.a.cfg = &config{path: filepath.Join(cfgDir, "config.json"), Server: addr, OfflineDir: from}
		if err := h.a.cfg.save(); err != nil {
			t.Fatal(err)
		}
		h.a.syncOffline()
	})

	select {
	case <-saveStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for session 1 SaveProgress to start")
	}

	// resetSession clears a.offlineSyncing, but the old goroutine is still active on the old store.
	h.do(func() {
		h.a.resetSession()
		if h.a.offlineSyncing {
			t.Error("resetSession should clear offlineSyncing")
		}
		h.a.startOfflineMove(to)
	})

	select {
	case <-moveStarted:
		close(releaseSave)
		t.Fatal("moveOfflineRoot started before stale pre-reset syncOffline finished")
	case <-time.After(150 * time.Millisecond):
	}
	close(releaseSave)

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		var done bool
		h.do(func() {
			done = !h.a.offlineMoving && !h.a.offlineCleaning && h.a.inflight.Load() == 0 && h.a.offlineRoot == to
		})
		if done {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for move after session reset (moving=%v inflight=%d)",
				h.a.offlineMoving, h.a.inflight.Load())
		case <-time.After(5 * time.Millisecond):
		}
	}

	if got := len(conn.savedProgress()); got != 1 {
		t.Errorf("SaveProgress calls = %d; want 1", got)
	}
	if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
		t.Errorf("old offline directory should not be recreated by stale sync: stat err = %v", err)
	}
	reopened, err := offline.Open(to, owner, addr)
	if err != nil {
		t.Fatalf("reopen moved store: %v", err)
	}
	if pending := reopened.PendingByManga(); len(pending) != 0 {
		t.Errorf("moved store pending queue = %+v; want empty", pending)
	}
}

func TestOfflineMoveUnblocksWhenSyncCancelledBySessionReset(t *testing.T) {
	from := t.TempDir()
	to := t.TempDir()
	cfgDir := t.TempDir()
	addr := "https://offline.example"
	owner := suwayomiAccount(addr)

	st, err := offline.Open(from, owner, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{
		ID:       1,
		Title:    "虚构作品",
		Chapters: []offline.Chapter{{ID: 1001, Order: 1, Name: "第 1 话"}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 1001, Page: 5, Read: true, At: 200}, true); err != nil {
		t.Fatal(err)
	}

	saveStarted := make(chan struct{})
	var saveOnce atomic.Bool
	conn := &stubSyncConn{
		details: map[int]backend.MangaDetail{
			1: {
				Chapters: []backend.Chapter{{ID: 1001, Pages: 10, LastPage: 0, Read: false}},
			},
		},
		onSaveCtx: func(ctx context.Context, p backend.Progress) {
			if saveOnce.CompareAndSwap(false, true) {
				close(saveStarted)
			}
			<-ctx.Done()
		},
	}

	h := newSyncAppHarness(t, owner, st, conn)
	h.do(func() {
		h.a.offlineRoot = from
		h.a.cfg = &config{path: filepath.Join(cfgDir, "config.json"), Server: addr, OfflineDir: from}
		if err := h.a.cfg.save(); err != nil {
			t.Fatal(err)
		}
		h.a.syncOffline()
	})

	select {
	case <-saveStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SaveProgress to block")
	}

	// Start the move while SaveProgress is blocked on a slow network, then sign out (resetSession + clear conn).
	h.do(func() {
		h.a.startOfflineMove(to)
		h.a.conn = nil
		h.a.resetSession()
	})

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		var done bool
		h.do(func() {
			done = !h.a.offlineMoving && !h.a.offlineCleaning && h.a.inflight.Load() == 0 && h.a.offlineRoot == to
		})
		if done {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for move to unblock after session cancel (moving=%v inflight=%d)",
				h.a.offlineMoving, h.a.inflight.Load())
		case <-time.After(5 * time.Millisecond):
		}
	}

	if _, err := os.Stat(filepath.Join(from, "offline")); !os.IsNotExist(err) {
		t.Errorf("old offline directory should not exist after move: stat err = %v", err)
	}
	reopened, err := offline.Open(to, owner, addr)
	if err != nil {
		t.Fatalf("reopen moved store: %v", err)
	}
	// Because SaveProgress was cancelled before completing, the pending item should remain preserved in the moved store.
	if pending := reopened.PendingByManga(); len(pending[1]) != 1 {
		t.Errorf("moved store pending queue = %+v; want 1 preserved item after cancelled sync", pending)
	}
}

// When returnOfflineRoot falls back to a cross-volume copy (confirm != nil), confirm() must keep
// offlineMoving/offlineDirLocked/quitBlocked active without reopening the store prematurely, and
// removeOld() must keep offlineCleaning/inflight/offlineDirLocked/quitBlocked active so concurrent
// moves to the original target are blocked and deferred quit waits until cleanup finishes.
func TestReturnOfflineRootCrossVolumeConfirmAndCleanupGateQuit(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("rollback-page-0")); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(10); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	baseCrossMove := simulateCrossVolumeMove(t, cleaned)
	confirmStarted := make(chan struct{}, 1)
	releaseConfirm := make(chan struct{})
	removeStarted := make(chan struct{}, 1)
	releaseRemove := make(chan struct{})
	confirmClosed := false
	removeClosed := false
	t.Cleanup(func() {
		if !confirmClosed {
			close(releaseConfirm)
		}
		if !removeClosed {
			close(releaseRemove)
		}
	})

	var moveCalls atomic.Int32
	var rollbackToken string
	moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
		if moveCalls.Add(1) == 1 {
			// First move (from -> to): simulate same-volume rename succeeding so saveConfig() failure triggers returnOfflineRoot.
			if err := os.Rename(filepath.Join(srcRoot, "offline"), filepath.Join(dstRoot, "offline")); err != nil {
				return nil, "", err
			}
			return nil, "", nil
		}
		// Rollback move (to -> from): simulate cross-volume copy fallback returning two-phase confirm/removeOld.
		confirm, tok, err := baseCrossMove(srcRoot, dstRoot)
		if err != nil {
			return nil, "", err
		}
		rollbackToken = tok
		return func() (func() error, error) {
			confirmStarted <- struct{}{}
			<-releaseConfirm
			removeOld, err := confirm()
			if err != nil || removeOld == nil {
				return removeOld, err
			}
			return func() error {
				removeStarted <- struct{}{}
				<-releaseRemove
				return removeOld()
			}, nil
		}, tok, nil
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 16)
	var pickerCalls atomic.Int32
	quitCalled := false
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr, OfflineDir: from},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) {
				pickerCalls.Add(1)
				return []string{to}, nil
			},
			quit: func() { quitCalled = true },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })

	// Advance until returnOfflineRoot enters phase 1 (confirm) and blocks there.
	for started := false; !started; {
		select {
		case apply := <-post:
			apply()
		case <-confirmStarted:
			started = true
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for returnOfflineRoot confirm() to start")
		}
	}

	// Phase 1 assertions: offlineMoving, offlineDirLocked, quitBlocked, inflight must stay active and store must not reopen yet.
	if !a.offlineMoving {
		t.Fatal("expected offlineMoving == true while returnOfflineRoot confirm() is blocked")
	}
	if !a.offlineDirLocked() {
		t.Fatal("expected offlineDirLocked() == true while returnOfflineRoot confirm() is blocked")
	}
	if !a.quitBlocked() {
		t.Fatal("expected quitBlocked() == true while returnOfflineRoot confirm() is blocked")
	}
	if a.inflight.Load() <= 0 {
		t.Fatalf("expected inflight > 0 while returnOfflineRoot confirm() is blocked; got %d", a.inflight.Load())
	}
	if a.off != nil || a.downloadJournal.reopening != nil {
		t.Fatalf("store must not reopen before confirm() clears ownership marker: off=%v reopening=%v", a.off, a.downloadJournal.reopening)
	}
	if err := offline.VerifyCopyOwner(from, rollbackToken); err != nil {
		t.Fatalf("expected ownership marker to still exist at from before confirm() finishes: %v", err)
	}

	// Release confirm() and advance until phase 2 (removeOld) blocks.
	confirmClosed = true
	close(releaseConfirm)
	for started := false; !started; {
		select {
		case apply := <-post:
			apply()
		case <-removeStarted:
			started = true
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for returnOfflineRoot removeOld() to start")
		}
	}

	// Phase 2 assertions: store at from reopens immediately while offlineCleaning + inflight keep move and quit gated.
	runPosts(t, post, "清理阻塞期间原位置离线存储已重开", func() bool {
		return !a.offlineMoving && a.offlineCleaning && a.off != nil && a.off.store != nil
	})
	if !a.offlineDirLocked() {
		t.Fatal("expected offlineDirLocked() == true while returnOfflineRoot removeOld() is blocked")
	}
	if !a.quitBlocked() {
		t.Fatal("expected quitBlocked() == true while returnOfflineRoot removeOld() is blocked")
	}
	if a.inflight.Load() <= 0 {
		t.Fatalf("expected inflight > 0 while returnOfflineRoot removeOld() is blocked; got %d", a.inflight.Load())
	}
	if err := offline.VerifyCopyOwner(from, rollbackToken); err == nil {
		t.Fatal("expected ownership marker at from to be cleared once confirm() succeeded")
	}
	pageData, err := a.off.store.Page(71, 0)
	if err != nil || string(pageData) != "rollback-page-0" {
		t.Fatalf("reading offline page at from during background cleanup: data=%q err=%v", pageData, err)
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatalf("gated pickOfflineDir returned unexpected error: %v", err)
	}
	if pickerCalls.Load() != 1 {
		t.Fatalf("concurrent pickOfflineDir should be blocked during returnOfflineRoot cleanup; pickerCalls=%d", pickerCalls.Load())
	}
	if a.readyToQuit() {
		t.Fatal("quit should be deferred while returnOfflineRoot removeOld() is running")
	}
	if quitCalled || a.quitting == quitDone {
		t.Fatalf("quit must not finish while returnOfflineRoot cleanup is blocked: quitCalled=%v quitting=%v", quitCalled, a.quitting)
	}

	// Release removeOld() and verify cleanup finishes, gates release, and deferred quit completes via settleQuit().
	removeClosed = true
	close(releaseRemove)
	runPosts(t, post, "清理完成后释放门控并完成挂起退出", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && quitCalled && a.quitting == quitDone
	})
	if _, err := os.Stat(filepath.Join(to, "offline")); !os.IsNotExist(err) {
		t.Fatalf("old copy at to/offline should be removed after cleanup finishes, stat err = %v", err)
	}
}

// While returnOfflineRoot's background removeOld() is blocked, a second move back to `to` must be blocked;
// once cleanup completes, storage view is refreshed and a subsequent move to `to` preserves all offline data.
func TestReturnOfflineRootCrossVolumeCleanupRefreshesStorageAndAllowsSafeRetryMove(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(7, 71)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add([]byte("retry-safe-page-0")); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(10); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	baseCrossMove := simulateCrossVolumeMove(t, cleaned)
	removeStarted := make(chan struct{}, 1)
	releaseRemove := make(chan struct{})
	removeClosed := false
	t.Cleanup(func() {
		if !removeClosed {
			close(releaseRemove)
		}
	})

	var moveCalls atomic.Int32
	moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
		switch moveCalls.Add(1) {
		case 1:
			// Initial same-volume move from -> to.
			if err := os.Rename(filepath.Join(srcRoot, "offline"), filepath.Join(dstRoot, "offline")); err != nil {
				return nil, "", err
			}
			return nil, "", nil
		case 2:
			// Rollback move to -> from falls back to cross-volume copy with blocked removeOld().
			confirm, tok, err := baseCrossMove(srcRoot, dstRoot)
			if err != nil {
				return nil, "", err
			}
			return func() (func() error, error) {
				removeOld, err := confirm()
				if err != nil || removeOld == nil {
					return removeOld, err
				}
				return func() error {
					removeStarted <- struct{}{}
					<-releaseRemove
					return removeOld()
				}, nil
			}, tok, nil
		default:
			// Subsequent retry move from -> to once config is writable again.
			return offline.MoveRootOwned(srcRoot, dstRoot)
		}
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	writableCfgPath := filepath.Join(t.TempDir(), "config.json")
	post := make(chan func(), 32)
	var pickerCalls atomic.Int32
	a := &app{
		section:     sectionSettings,
		settingsTab: "storage",
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr, OfflineDir: from},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) {
				pickerCalls.Add(1)
				return []string{to}, nil
			},
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })

	for started := false; !started; {
		select {
		case apply := <-post:
			apply()
		case <-removeStarted:
			started = true
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for returnOfflineRoot removeOld() to start")
		}
	}
	runPosts(t, post, "清理阻塞期间原位置可用且保持锁定", func() bool {
		return !a.offlineMoving && a.offlineCleaning && a.off != nil && a.off.store != nil
	})
	scanBeforeCleanupDone := a.storage.scan

	// Concurrent move to `to` must be blocked while removeOld() is still deleting to/offline.
	if err := a.pickOfflineDir(); err != nil {
		t.Fatalf("gated pickOfflineDir returned unexpected error: %v", err)
	}
	if pickerCalls.Load() != 1 {
		t.Fatalf("concurrent pickOfflineDir should be blocked while cleanup is active; pickerCalls=%d", pickerCalls.Load())
	}

	removeClosed = true
	close(releaseRemove)
	runPosts(t, post, "清理完成并刷新存储视图", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.storage.scan > scanBeforeCleanupDone
	})
	// Wait for any background storage scan to settle before starting the retry move.
	runPosts(t, post, "等待存储扫描结束", func() bool {
		return !a.storage.scanning && a.inflight.Load() == 0
	})

	// Make config writable and retry moving from -> to; data must arrive intact at to/offline.
	a.cfg.path = writableCfgPath
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "二次迁移至原目标目录完成", func() bool {
		return pickerCalls.Load() == 2 && !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.offlineRoot == to && a.off != nil && a.off.store != nil
	})
	pageData, err := a.off.store.Page(71, 0)
	if err != nil || string(pageData) != "retry-safe-page-0" {
		t.Fatalf("offline data should remain intact after retry move to %q: data=%q err=%v", to, pageData, err)
	}
}

// When returnOfflineRoot's confirm() fails (ErrMoveOwnerMismatch, os.ErrNotExist, or another error),
// removeOld() must never run so the unique offline copy is never deleted. For ownership mismatch or
// missing destination at `from`, fall back to `to` and reopen there; for other errors, keep `from`
// while preserving `to/offline`.
func TestReturnOfflineRootCrossVolumeConfirmFailurePreservesTarget(t *testing.T) {
	for _, tc := range []struct {
		name           string
		confirmErr     error
		wantRootTarget bool
	}{
		{name: "owner_mismatch", confirmErr: offline.ErrMoveOwnerMismatch, wantRootTarget: true},
		{name: "not_exist", confirmErr: os.ErrNotExist, wantRootTarget: true},
		{name: "generic_io_error", confirmErr: errors.New("disk io error"), wantRootTarget: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			addr := "https://offline.example"
			acct := suwayomiAccount(addr)
			st, err := offline.Open(from, acct, addr)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
				t.Fatal(err)
			}
			if err := st.Record(offline.Progress{Chapter: 71, Page: 5, At: 100}, true); err != nil {
				t.Fatal(err)
			}

			var moveCalls atomic.Int32
			var removeOldCalls atomic.Int32
			moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
				if moveCalls.Add(1) == 1 {
					if err := os.Rename(filepath.Join(srcRoot, "offline"), filepath.Join(dstRoot, "offline")); err != nil {
						return nil, "", err
					}
					return nil, "", nil
				}
				// Rollback copy from to -> from; for non-fallback error keep from/offline copy intact so it can reopen.
				if !tc.wantRootTarget {
					if err := os.CopyFS(filepath.Join(dstRoot, "offline"), os.DirFS(filepath.Join(srcRoot, "offline"))); err != nil {
						return nil, "", err
					}
				}
				return func() (func() error, error) {
					return func() error {
						removeOldCalls.Add(1)
						return os.RemoveAll(filepath.Join(srcRoot, "offline"))
					}, tc.confirmErr
				}, "tok", nil
			}
			t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

			blocker := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(blocker, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			post := make(chan func(), 16)
			a := &app{
				offlineRoot: from,
				cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr, OfflineDir: from},
				off:         &offlineState{store: st},
				post:        func(apply func()) { post <- apply },
				shell: shell{
					openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
				},
			}
			if err := a.pickOfflineDir(); err != nil {
				t.Fatal(err)
			}
			runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
			runPosts(t, post, "确认失败后完成恢复并重开存储", func() bool {
				return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
			})

			if removeOldCalls.Load() != 0 {
				t.Fatalf("removeOld must not run when confirm() returns %v; calls=%d", tc.confirmErr, removeOldCalls.Load())
			}
			if _, err := os.Stat(filepath.Join(to, "offline")); err != nil {
				t.Fatalf("to/offline must be preserved when confirm() fails: %v", err)
			}
			wantRoot := from
			if tc.wantRootTarget {
				wantRoot = to
			}
			if a.offlineRoot != wantRoot || a.cfg.OfflineDir != wantRoot {
				t.Fatalf("after confirm error %v: root=%q cfg=%q; want %q", tc.confirmErr, a.offlineRoot, a.cfg.OfflineDir, wantRoot)
			}
			if got := a.off.store.Pending(); len(got) != 1 || got[0].Page != 5 {
				t.Fatalf("reopened store should preserve offline progress; got %+v", got)
			}
			if !a.readyToQuit() {
				t.Fatal("quit should not remain blocked after confirm() error recovery finishes")
			}
		})
	}
}

// When returnOfflineRoot's removeOld() fails, the error is logged without losing the authoritative
// copy at `from`, offlineCleaning and inflight are released, and deferred quit completes cleanly.
func TestReturnOfflineRootCrossVolumeRemoveOldFailureDegradesSafely(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	addr := "https://offline.example"
	acct := suwayomiAccount(addr)
	st, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: 71, Page: 6, At: 150}, true); err != nil {
		t.Fatal(err)
	}

	cleaned := make(chan struct{}, 1)
	baseCrossMove := simulateCrossVolumeMove(t, cleaned)
	removeStarted := make(chan struct{}, 1)
	releaseRemove := make(chan struct{})
	removeClosed := false
	t.Cleanup(func() {
		if !removeClosed {
			close(releaseRemove)
		}
	})

	var moveCalls atomic.Int32
	moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
		if moveCalls.Add(1) == 1 {
			if err := os.Rename(filepath.Join(srcRoot, "offline"), filepath.Join(dstRoot, "offline")); err != nil {
				return nil, "", err
			}
			return nil, "", nil
		}
		confirm, tok, err := baseCrossMove(srcRoot, dstRoot)
		if err != nil {
			return nil, "", err
		}
		return func() (func() error, error) {
			if _, err := confirm(); err != nil {
				return nil, err
			}
			return func() error {
				removeStarted <- struct{}{}
				<-releaseRemove
				return errors.New("permission denied")
			}, nil
		}, tok, nil
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	post := make(chan func(), 16)
	quitCalled := false
	a := &app{
		offlineRoot: from,
		cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr, OfflineDir: from},
		off:         &offlineState{store: st},
		post:        func(apply func()) { post <- apply },
		shell: shell{
			openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{to}, nil },
			quit:     func() { quitCalled = true },
		},
	}
	if err := a.pickOfflineDir(); err != nil {
		t.Fatal(err)
	}
	runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })

	for started := false; !started; {
		select {
		case apply := <-post:
			apply()
		case <-removeStarted:
			started = true
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for returnOfflineRoot removeOld() to start")
		}
	}
	runPosts(t, post, "清理失败前原位置已重开", func() bool {
		return !a.offlineMoving && a.offlineCleaning && a.off != nil && a.off.store != nil
	})
	if a.readyToQuit() {
		t.Fatal("quit should be deferred while removeOld() is still running")
	}

	removeClosed = true
	close(releaseRemove)
	runPosts(t, post, "清理失败后释放门控并完成退出", func() bool {
		return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && quitCalled && a.quitting == quitDone
	})
	if a.offlineRoot != from || a.cfg.OfflineDir != from {
		t.Fatalf("authoritative location must remain at from after removeOld failure: root=%q cfg=%q", a.offlineRoot, a.cfg.OfflineDir)
	}
	reopened, err := offline.Open(from, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Pending(); len(got) != 1 || got[0].Page != 6 {
		t.Fatalf("authoritative copy at from must preserve progress after removeOld failure; got %+v", got)
	}
}

// When an unsaved same-volume move triggers returnOfflineRoot, rollback falls back to a cross-volume
// copy, confirm() reports an invalid return target (ErrMoveOwnerMismatch or os.ErrNotExist), and the
// second saveConfig() also fails:
//   - The complete offline copy (including sentinel files) must remain intact at `to` without cleanup.
//   - The user must receive a localized, actionable error notice explicitly naming `to` and never a
//     false migration-success notice.
//   - Move/cleanup and quit gates must release cleanly, and normal settings recovery (persisting the
//     retained path and moving back once config is writable) must succeed.
func TestReturnOfflineRootCrossVolumeConfirmFailureSecondSaveFailed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		locale     string
		confirmErr error
	}{
		{name: "owner_mismatch_zh", locale: "zh-Hans", confirmErr: offline.ErrMoveOwnerMismatch},
		{name: "not_exist_en", locale: "en", confirmErr: os.ErrNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			addr := "https://offline.example"
			acct := suwayomiAccount(addr)
			st, err := offline.Open(from, acct, addr)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.PutManga(offline.Manga{ID: 7, Title: "雨巷", Chapters: []offline.Chapter{{ID: 71, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
				t.Fatal(err)
			}
			w, err := st.Begin(7, 71)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Add([]byte("sentinel-page-0")); err != nil {
				t.Fatal(err)
			}
			if err := w.Commit(10); err != nil {
				t.Fatal(err)
			}
			if err := st.Record(offline.Progress{Chapter: 71, Page: 8, At: 200}, true); err != nil {
				t.Fatal(err)
			}
			const sentinelContent = "complete-offline-copy-sentinel"
			if err := os.WriteFile(filepath.Join(from, "offline", "sentinel.txt"), []byte(sentinelContent), 0o644); err != nil {
				t.Fatal(err)
			}

			var moveCalls atomic.Int32
			var removeOldCalls atomic.Int32
			moveOfflineRoot = func(srcRoot, dstRoot string) (func() (func() error, error), string, error) {
				switch moveCalls.Add(1) {
				case 1:
					// Initial same-volume move from -> to succeeds; saveConfig() failure then triggers returnOfflineRoot.
					if err := os.Rename(filepath.Join(srcRoot, "offline"), filepath.Join(dstRoot, "offline")); err != nil {
						return nil, "", err
					}
					return nil, "", nil
				case 2:
					// Rollback to -> from falls back to copy mode, and confirm() reports invalid return destination.
					return func() (func() error, error) {
						return func() error {
							removeOldCalls.Add(1)
							return os.RemoveAll(filepath.Join(srcRoot, "offline"))
						}, tc.confirmErr
					}, "rollback-token", nil
				default:
					// Normal recovery move after config becomes writable again.
					return offline.MoveRootOwned(srcRoot, dstRoot)
				}
			}
			t.Cleanup(func() { moveOfflineRoot = offline.MoveRootOwned })

			// Force both the initial saveConfig() and the rollback-fallback saveConfig() to fail.
			blocker := filepath.Join(t.TempDir(), "blocker-file")
			if err := os.WriteFile(blocker, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			post := make(chan func(), 16)
			pickTarget := to
			a := &app{
				offlineRoot: from,
				cfg:         &config{path: filepath.Join(blocker, "config.json"), Server: addr, OfflineDir: from},
				off:         &offlineState{store: st},
				post:        func(apply func()) { post <- apply },
				shell: shell{
					locale:   func() string { return tc.locale },
					openFile: func(mygo.OpenDialogOptions) ([]string, error) { return []string{pickTarget}, nil },
				},
			}
			if err := a.pickOfflineDir(); err != nil {
				t.Fatal(err)
			}
			runPosts(t, post, "开始离线目录迁移", func() bool { return a.offlineMoving })
			runPosts(t, post, "双次保存失败后保留有效目标并释放门控", func() bool {
				return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.off != nil && a.off.store != nil
			})

			// 1. Complete copy and sentinel file must remain intact at `to` and never be cleaned up.
			if removeOldCalls.Load() != 0 {
				t.Fatalf("removeOld must not run when confirm() returns %v; calls=%d", tc.confirmErr, removeOldCalls.Load())
			}
			gotSentinel, err := os.ReadFile(filepath.Join(to, "offline", "sentinel.txt"))
			if err != nil || string(gotSentinel) != sentinelContent {
				t.Fatalf("sentinel file at %q = %q (err=%v); want %q", to, gotSentinel, err, sentinelContent)
			}
			if a.offlineRoot != to || a.cfg.OfflineDir != to {
				t.Fatalf("runtime location after keeping target: root=%q cfg=%q; want %q", a.offlineRoot, a.cfg.OfflineDir, to)
			}
			if pageData, err := a.off.store.Page(71, 0); err != nil || string(pageData) != "sentinel-page-0" {
				t.Fatalf("reopened store at %q page data = %q (err=%v); want sentinel-page-0", to, pageData, err)
			}
			if got := a.off.store.Pending(); len(got) != 1 || got[0].Page != 8 {
				t.Fatalf("reopened store at %q pending = %+v; want page 8", to, got)
			}

			// 2. Actionable localized error toast must name the retained path `to` and must not claim success.
			m := a.messages()
			wantNotice := m.SettingsOfflineMoveReturnSaveFailed(to)
			if !strings.Contains(wantNotice, to) {
				t.Fatalf("localized recovery notice %q does not include retained path %q", wantNotice, to)
			}
			sawRecoveryNotice := false
			for _, toast := range a.toasts {
				if toast.Type == toastDone {
					t.Errorf("unexpected success toast after double save failure: %+v", toast)
				}
				if toast.Type == toastError && toast.Title == wantNotice {
					sawRecoveryNotice = true
				}
			}
			if !sawRecoveryNotice {
				t.Fatalf("expected localized recovery error toast %q; got %+v", wantNotice, a.toasts)
			}

			// 3. State and quit gates must be released.
			if a.offlineDirLocked() {
				t.Fatal("expected offlineDirLocked() == false after recovery completes")
			}
			if a.quitBlocked() {
				t.Fatal("expected quitBlocked() == false after recovery completes")
			}

			// 4. Normal settings recovery once config becomes writable: saving persists `to`, and
			//    picking `from` restores the original path via the standard flow.
			writableCfgPath := filepath.Join(t.TempDir(), "config.json")
			a.cfg.path = writableCfgPath
			if !a.saveConfig() {
				t.Fatal("expected saveConfig() to succeed once config path is writable")
			}
			if savedCfg := loadConfig(filepath.Dir(writableCfgPath)); savedCfg.OfflineDir != to {
				t.Fatalf("persisted OfflineDir after retry save = %q; want %q", savedCfg.OfflineDir, to)
			}

			pickTarget = from
			a.toasts = nil
			if err := a.pickOfflineDir(); err != nil {
				t.Fatalf("normal pickOfflineDir recovery returned error: %v", err)
			}
			runPosts(t, post, "恢复原路径设置完成", func() bool {
				return !a.offlineMoving && !a.offlineCleaning && a.inflight.Load() == 0 && a.offlineRoot == from && a.off != nil && a.off.store != nil
			})
			if len(a.toasts) != 0 {
				t.Fatalf("unexpected error toasts during normal recovery move: %+v", a.toasts)
			}
			if savedCfg := loadConfig(filepath.Dir(writableCfgPath)); savedCfg.OfflineDir != from {
				t.Fatalf("persisted OfflineDir after restoring original path = %q; want %q", savedCfg.OfflineDir, from)
			}
			gotRestoredSentinel, err := os.ReadFile(filepath.Join(from, "offline", "sentinel.txt"))
			if err != nil || string(gotRestoredSentinel) != sentinelContent {
				t.Fatalf("sentinel file after restoring %q = %q (err=%v); want %q", from, gotRestoredSentinel, err, sentinelContent)
			}
			if got := a.off.store.Pending(); len(got) != 1 || got[0].Page != 8 {
				t.Fatalf("pending progress after restoring %q = %+v; want page 8", from, got)
			}
			if !a.readyToQuit() {
				t.Fatal("expected readyToQuit() == true after recovery completes")
			}
		})
	}
}
