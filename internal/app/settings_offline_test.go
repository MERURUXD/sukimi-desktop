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
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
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
	openOffline = func(string, backend.Account, string) (*offline.Store, error) { return nil, offline.ErrNoLocation }
	t.Cleanup(func() { openOffline = offline.Open })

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
	if !strings.HasPrefix(got, "离线副本已移到新位置，但无法打开：") || strings.Contains(got, "移动失败") {
		t.Errorf("notice should say the copy could not be opened at the new location: %q", got)
	}
	if a.off != nil {
		t.Error("if the new location cannot be opened, treat it as having no local copy so Save Locally does not use a nil store")
	}

	// Move back as prompted. Since it opens successfully this time, reattach the offline store without a reconnect.
	openOffline = offline.Open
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
	moveOfflineRoot = func(string, string) (func() error, error) {
		return func() error { cleaned <- struct{}{}; return nil }, nil
	}
	t.Cleanup(func() { moveOfflineRoot = offline.MoveRoot })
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
	openOffline = func(string, backend.Account, string) (*offline.Store, error) { return nil, offline.ErrNoLocation }
	t.Cleanup(func() { openOffline = offline.Open })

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
	_, st, err := openAccount(context.Background(), a.conn, acct.Instance, srv.URL, root, nil)
	a.useAccount(acct, st, root, err)
	if a.off != nil || !errors.Is(a.offlineOpenErr, offline.ErrNoLocation) {
		t.Fatalf("open failure should record its cause: off=%v err=%v", a.off, a.offlineOpenErr)
	}
	if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
		t.Fatalf("want one failure notice; got %+v", a.toasts)
	}

	openOffline = offline.Open
	a.reopenOffline(a.cfg.lastAccount(), false)
	runPosts(t, post, "重试打开离线副本", func() bool { return a.off != nil })
	if a.offlineOpenErr != nil {
		t.Errorf("a successful open should clear the failure cause: %v", a.offlineOpenErr)
	}
}
