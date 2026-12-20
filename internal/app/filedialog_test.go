package app

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/egoist/mygo"
)

type stubExtUploadConn struct {
	backend.Conn
}

func (stubExtUploadConn) UploadExtension(context.Context, []byte) (string, string, error) {
	return "fiction.ext", "1.0.0", nil
}

func TestFileDialogParentInjectionAllSevenEntries(t *testing.T) {
	win := &mygo.Window{}

	t.Run("coverActions_save_injects_parent", func(t *testing.T) {
		h := detailHarness(t, 3)
		h.until("manga detail cover", func() bool { return h.a.detail.m.image != nil })
		h.settle()

		var gotParent *mygo.Window
		h.a.shell.dialogParent = func() *mygo.Window { return win }
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			gotParent = opts.Parent
			return "", nil
		}
		h.click(zh.DetailZoomCover())
		h.click(zh.DetailSaveImage())
		h.until("cover save drained", func() bool { return h.a.inflight.Load() == 0 })
		if gotParent != win {
			t.Fatalf("coverActions.save Parent = %p, want %p", gotParent, win)
		}
	})

	t.Run("savePages_injects_parent", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		var gotParent *mygo.Window
		h.a.shell.dialogParent = func() *mygo.Window { return win }
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			gotParent = opts.Parent
			return "", nil
		}
		act(func() { h.a.savePage() })()
		h.until("savePages drained", func() bool { return h.a.inflight.Load() == 0 })
		if gotParent != win {
			t.Fatalf("savePages Parent = %p, want %p", gotParent, win)
		}
	})

	t.Run("backup_extension_storage_offline_inject_parent", func(t *testing.T) {
		post := make(chan func(), 16)
		a := &app{
			cfg:         &config{OfflineDir: t.TempDir()},
			offlineRoot: t.TempDir(),
			dial:        connect.NewDialer(t.TempDir()),
			sessionCtx:  context.Background(),
			post:        func(fn func()) { post <- fn },
			backupView:  &backupView{},
			browse:      &browse{},
			conn:        stubExtUploadConn{},
			shell: shell{
				dialogParent: func() *mygo.Window { return win },
			},
		}

		var gotSaveParent *mygo.Window
		a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			gotSaveParent = opts.Parent
			return "", nil
		}
		a.createBackup()
		runPosts(t, post, "createBackup", func() bool { return !a.backupView.creating && a.inflight.Load() == 0 })
		if gotSaveParent != win {
			t.Fatalf("createBackup Parent = %p, want %p", gotSaveParent, win)
		}

		var gotOpenParent *mygo.Window
		a.shell.openFile = func(opts mygo.OpenDialogOptions) ([]string, error) {
			gotOpenParent = opts.Parent
			return nil, nil
		}

		a.pickRestoreFile()
		runPosts(t, post, "pickRestoreFile", func() bool { return !a.backupView.checking && a.inflight.Load() == 0 })
		if gotOpenParent != win {
			t.Fatalf("pickRestoreFile Parent = %p, want %p", gotOpenParent, win)
		}

		gotOpenParent = nil
		a.pickExtensionFile()
		runPosts(t, post, "pickExtensionFile", func() bool { return a.browse.extAction == "" && a.inflight.Load() == 0 })
		if gotOpenParent != win {
			t.Fatalf("pickExtensionFile Parent = %p, want %p", gotOpenParent, win)
		}

		gotOpenParent = nil
		a.pickStorage(moveShiki, t.TempDir())
		runPosts(t, post, "pickStorage", func() bool { return !a.storage.checking && a.inflight.Load() == 0 })
		if gotOpenParent != win {
			t.Fatalf("pickStorage Parent = %p, want %p", gotOpenParent, win)
		}

		gotOpenParent = nil
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		runPosts(t, post, "pickOfflineDir", func() bool { return !a.offlineMoving && a.inflight.Load() == 0 })
		if gotOpenParent != win {
			t.Fatalf("pickOfflineDir Parent = %p, want %p", gotOpenParent, win)
		}
	})

	t.Run("nil_parent_when_window_unavailable_and_explicit_parent_preserved", func(t *testing.T) {
		explicit := &mygo.Window{}
		var gotOpen, gotSave *mygo.Window
		a := &app{
			shell: shell{
				dialogParent: func() *mygo.Window { return nil },
				openFile: func(opts mygo.OpenDialogOptions) ([]string, error) {
					gotOpen = opts.Parent
					return nil, nil
				},
				saveCover: func(opts mygo.SaveDialogOptions) (string, error) {
					gotSave = opts.Parent
					return "", nil
				},
			},
		}
		_, _ = a.openDialog()(mygo.OpenDialogOptions{})
		_, _ = a.saveDialog()(mygo.SaveDialogOptions{})
		if gotOpen != nil || gotSave != nil {
			t.Fatalf("expected nil Parent when window unavailable; got open=%p save=%p", gotOpen, gotSave)
		}

		a.shell.dialogParent = func() *mygo.Window { return win }
		_, _ = a.openDialog()(mygo.OpenDialogOptions{Parent: explicit})
		_, _ = a.saveDialog()(mygo.SaveDialogOptions{Parent: explicit})
		if gotOpen != explicit || gotSave != explicit {
			t.Fatalf("explicit Parent should be preserved; got open=%p save=%p", gotOpen, gotSave)
		}
	})
}

func TestFileDialogReentryProtectionAndMultiPageSave(t *testing.T) {
	t.Run("coverSave_blocks_concurrent_reentry", func(t *testing.T) {
		h := detailHarness(t, 3)
		h.until("manga detail cover", func() bool { return h.a.detail.m.image != nil })
		h.settle()

		var active, maxActive, calls atomic.Int32
		entered := make(chan struct{}, 2)
		release := make(chan struct{})
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			calls.Add(1)
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			entered <- struct{}{}
			<-release
			active.Add(-1)
			return "", nil
		}

		h.click(zh.DetailZoomCover())
		h.click(zh.DetailSaveImage())
		<-entered
		// Second click while the first save dialog is open must be ignored by the gate.
		h.click(zh.DetailSaveImage())
		select {
		case <-entered:
			t.Fatal("second cover save dialog opened while first was still in flight")
		case <-time.After(80 * time.Millisecond):
		}
		close(release)
		h.until("cover saves drained", func() bool { return h.a.inflight.Load() == 0 })

		if calls.Load() != 1 || maxActive.Load() != 1 {
			t.Fatalf("calls=%d maxActive=%d, want 1 and 1", calls.Load(), maxActive.Load())
		}
	})

	t.Run("savePages_serial_multi_page_and_blocks_external", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		keys := []pageKey{r.key(r.pages[0]), r.key(r.pages[1])}
		outDir := t.TempDir()

		var saveCalls atomic.Int32
		firstEntered := make(chan struct{}, 1)
		releaseFirst := make(chan struct{})
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			n := saveCalls.Add(1)
			if n == 1 {
				firstEntered <- struct{}{}
				<-releaseFirst
				return filepath.Join(outDir, "p1.png"), nil
			}
			return filepath.Join(outDir, "p2.png"), nil
		}

		var openCalls atomic.Int32
		h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
			openCalls.Add(1)
			return []string{"/should/not/happen"}, nil
		}

		act(func() { h.a.savePages(keys) })()
		<-firstEntered

		// While savePages is active, both a second savePages and an external openDialog must be blocked.
		act(func() { h.a.savePages(keys) })()
		paths, err := h.a.openDialog()(mygo.OpenDialogOptions{})
		if err != nil || len(paths) != 0 {
			t.Fatalf("external openDialog during savePages = (%v, %v), want (nil, nil)", paths, err)
		}

		close(releaseFirst)
		h.until("savePages finished", func() bool { return h.a.inflight.Load() == 0 })

		if saveCalls.Load() != 2 {
			t.Fatalf("multi-page savePages opened %d dialogs, want 2", saveCalls.Load())
		}
		if openCalls.Load() != 0 {
			t.Fatalf("blocked openDialog invoked raw callback %d times, want 0", openCalls.Load())
		}

		// After savePages finishes, the gate is released and new dialogs work again.
		paths, err = h.a.openDialog()(mygo.OpenDialogOptions{})
		if err != nil || len(paths) != 1 || openCalls.Load() != 1 {
			t.Fatalf("openDialog after savePages = (%v, %v, calls=%d), want 1 call", paths, err, openCalls.Load())
		}
	})
}

func TestFileDialogStorageAndOfflineAsyncBusyState(t *testing.T) {
	t.Run("pickStorage_async_and_busy_before_dialog", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.a.cacheRoot = storageTemp(t)
		h.connect()
		h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
		h.a.cfg.Server = connect.LocalAddr
		h.a.dial = connect.NewDialer(storageTemp(t))

		var calls atomic.Int32
		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		h.a.shell.openFile = func(opts mygo.OpenDialogOptions) ([]string, error) {
			calls.Add(1)
			entered <- struct{}{}
			<-release
			return nil, nil
		}

		h.openSettings(zh.SettingsTabStorage())
		h.until("Statistics", func() bool { return h.a.storage.usage != nil && h.tt.HasText(zh.SettingsLocalShikiData()) })
		h.click(zh.SettingsLocalShikiData())
		h.until("embedded data", func() bool { return h.tt.HasText(zh.SettingsStorageMove()) })

		h.click(zh.SettingsStorageMove())
		// Immediately after clicking, pickStorage must have returned and set busy state before dialog finishes.
		if !h.a.storage.checking {
			t.Fatal("a.storage.checking should be true while directory picker is open")
		}
		<-entered
		h.tt.Frame()
		if dir := os.Getenv("SUKIMI_DIALOG_SHOTS"); dir != "" {
			if f, err := os.Create(filepath.Join(dir, "after-storage-picker-linux.png")); err == nil {
				_ = png.Encode(f, h.tt.Image())
				_ = f.Close()
			}
		}

		// Re-entrant call while picker is open must be ignored.
		act(func() { h.a.pickStorage(moveShiki, h.a.dial.LocalDir()) })()
		close(release)
		h.until("storage checking cleared", func() bool { return !h.a.storage.checking && h.a.inflight.Load() == 0 })
		if calls.Load() != 1 {
			t.Fatalf("pickStorage raw dialog calls = %d, want 1", calls.Load())
		}
	})

	t.Run("pickOfflineDir_async_busy_and_restore_on_cancel_or_error", func(t *testing.T) {
		from := t.TempDir()
		post := make(chan func(), 8)
		initialOff := &offlineState{}
		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		var calls atomic.Int32

		a := &app{
			offlineRoot: from,
			cfg:         &config{OfflineDir: from},
			off:         initialOff,
			post:        func(fn func()) { post <- fn },
		}
		a.shell.openFile = func(opts mygo.OpenDialogOptions) ([]string, error) {
			calls.Add(1)
			entered <- struct{}{}
			<-release
			return nil, nil
		}

		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		if !a.offlineMoving || a.off != nil || a.activeOfflineRoot() != "" {
			t.Fatalf("pickOfflineDir should enter busy state and detach offline store immediately: moving=%v off=%v active=%q", a.offlineMoving, a.off, a.activeOfflineRoot())
		}
		<-entered
		// Re-entrant call while picker is open must be ignored.
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		close(release)
		runPosts(t, post, "offline cancel", func() bool { return !a.offlineMoving && a.inflight.Load() == 0 })
		if calls.Load() != 1 {
			t.Fatalf("pickOfflineDir calls = %d, want 1", calls.Load())
		}
		if a.off != initialOff {
			t.Fatal("cancelling pickOfflineDir should restore the detached offline store")
		}

		// Dialog error should surface as a failure toast and restore state.
		a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
			return nil, errors.New("synthetic dialog error")
		}
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		runPosts(t, post, "offline dialog error", func() bool { return !a.offlineMoving && a.inflight.Load() == 0 })
		if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
			t.Fatalf("expected error toast on dialog failure; got %+v", a.toasts)
		}
		if a.off != initialOff {
			t.Fatal("dialog error in pickOfflineDir should restore the detached offline store")
		}
	})
}

func TestFileDialogMacOSDefaultSaveDir(t *testing.T) {
	home := t.TempDir()
	downloads := filepath.Join(home, "Downloads")
	if err := os.Mkdir(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	customDir := t.TempDir()

	var mu sync.Mutex
	var seen []string
	var nextReturn string

	a := &app{
		shell: shell{
			saveCover: func(opts mygo.SaveDialogOptions) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				seen = append(seen, opts.DefaultPath)
				return nextReturn, nil
			},
		},
	}
	a.fileDialogs.goos = "darwin"
	a.fileDialogs.homeDir = func() (string, error) { return home, nil }

	// 1. Bare filename resolves to ~/Downloads when it exists.
	nextReturn = filepath.Join(customDir, "cover.png")
	if _, err := a.saveDialog()(mygo.SaveDialogOptions{DefaultPath: "封面-测试.png"}); err != nil {
		t.Fatal(err)
	}
	wantDownloads := filepath.Join(downloads, "封面-测试.png")
	if seen[0] != wantDownloads {
		t.Fatalf("first macOS bare DefaultPath = %q, want %q", seen[0], wantDownloads)
	}
	if dir := filepath.Dir(seen[0]); dir == "." || dir == "/" {
		t.Fatalf("macOS DefaultPath dir must not be %q", dir)
	}

	// 2. Subsequent bare filename remembers the last successful save directory.
	nextReturn = ""
	if _, err := a.saveDialog()(mygo.SaveDialogOptions{DefaultPath: "sukimi_2026-12-20.tachibk"}); err != nil {
		t.Fatal(err)
	}
	wantRemembered := filepath.Join(customDir, "sukimi_2026-12-20.tachibk")
	if seen[1] != wantRemembered {
		t.Fatalf("second macOS bare DefaultPath = %q, want %q", seen[1], wantRemembered)
	}

	// 3. Explicit directory path is preserved as-is.
	explicitPath := filepath.Join(home, "explicit.png")
	if _, err := a.saveDialog()(mygo.SaveDialogOptions{DefaultPath: explicitPath}); err != nil {
		t.Fatal(err)
	}
	if seen[2] != explicitPath {
		t.Fatalf("explicit DefaultPath = %q, want %q", seen[2], explicitPath)
	}

	// 4. If remembered dir and ~/Downloads no longer exist, fall back to home dir.
	if err := os.RemoveAll(customDir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(downloads); err != nil {
		t.Fatal(err)
	}
	if _, err := a.saveDialog()(mygo.SaveDialogOptions{DefaultPath: "page-1.png"}); err != nil {
		t.Fatal(err)
	}
	wantHome := filepath.Join(home, "page-1.png")
	if seen[3] != wantHome {
		t.Fatalf("fallback macOS DefaultPath = %q, want %q", seen[3], wantHome)
	}

	// 5. Non-darwin platforms leave bare filename unchanged.
	a.fileDialogs.goos = "windows"
	if _, err := a.saveDialog()(mygo.SaveDialogOptions{DefaultPath: "page-2.png"}); err != nil {
		t.Fatal(err)
	}
	if seen[4] != "page-2.png" {
		t.Fatalf("windows DefaultPath = %q, want %q", seen[4], "page-2.png")
	}
}
