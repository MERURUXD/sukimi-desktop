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

// waitSignal waits for a test coordination signal with a bounded timeout so regressions never hang until go test times out.
func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// newReleaseGate creates a channel and idempotent closer registered with t.Cleanup so blocked fake dialogs always unblock on test failure.
func newReleaseGate(t *testing.T) (chan struct{}, func()) {
	t.Helper()
	ch := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(ch) }) }
	t.Cleanup(release)
	return ch, release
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
		runPosts(t, post, "pickOfflineDir", func() bool { return !a.offlinePicking && !a.offlineMoving && a.inflight.Load() == 0 })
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
		_, _ = a.saveDialog(saveKindImage)(mygo.SaveDialogOptions{})
		if gotOpen != nil || gotSave != nil {
			t.Fatalf("expected nil Parent when window unavailable; got open=%p save=%p", gotOpen, gotSave)
		}

		a.shell.dialogParent = func() *mygo.Window { return win }
		_, _ = a.openDialog()(mygo.OpenDialogOptions{Parent: explicit})
		_, _ = a.saveDialog(saveKindImage)(mygo.SaveDialogOptions{Parent: explicit})
		if gotOpen != explicit || gotSave != explicit {
			t.Fatalf("explicit Parent should be preserved; got open=%p save=%p", gotOpen, gotSave)
		}
	})
}

func TestFileDialogCreateDirectoriesAllSevenEntries(t *testing.T) {
	t.Run("coverActions_save_enables_create_directories", func(t *testing.T) {
		h := detailHarness(t, 3)
		h.until("manga detail cover", func() bool { return h.a.detail.m.image != nil })
		h.settle()

		var gotOpts mygo.SaveDialogOptions
		var called bool
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			called = true
			gotOpts = opts
			return "", nil
		}
		h.click(zh.DetailZoomCover())
		h.click(zh.DetailSaveImage())
		h.until("cover save drained", func() bool { return h.a.inflight.Load() == 0 })
		if !called || !gotOpts.CreateDirectories {
			t.Fatalf("coverActions.save called=%v CreateDirectories=%v, want true, true", called, gotOpts.CreateDirectories)
		}
	})

	t.Run("savePages_enables_create_directories", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		var gotOpts mygo.SaveDialogOptions
		var called bool
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			called = true
			gotOpts = opts
			return "", nil
		}
		act(func() { h.a.savePage() })()
		h.until("savePages drained", func() bool { return h.a.inflight.Load() == 0 })
		if !called || !gotOpts.CreateDirectories {
			t.Fatalf("savePages called=%v CreateDirectories=%v, want true, true", called, gotOpts.CreateDirectories)
		}
	})

	t.Run("backup_extension_storage_offline_create_directories", func(t *testing.T) {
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
		}

		var gotSaveOpts mygo.SaveDialogOptions
		var saveCalled bool
		a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			saveCalled = true
			gotSaveOpts = opts
			return "", nil
		}
		a.createBackup()
		runPosts(t, post, "createBackup", func() bool { return !a.backupView.creating && a.inflight.Load() == 0 })
		if !saveCalled || !gotSaveOpts.CreateDirectories {
			t.Fatalf("createBackup called=%v CreateDirectories=%v, want true, true", saveCalled, gotSaveOpts.CreateDirectories)
		}

		var gotOpenOpts mygo.OpenDialogOptions
		var openCalled bool
		a.shell.openFile = func(opts mygo.OpenDialogOptions) ([]string, error) {
			openCalled = true
			gotOpenOpts = opts
			return nil, nil
		}

		a.pickRestoreFile()
		runPosts(t, post, "pickRestoreFile", func() bool { return !a.backupView.checking && a.inflight.Load() == 0 })
		if !openCalled || gotOpenOpts.Directory || gotOpenOpts.CreateDirectories {
			t.Fatalf("pickRestoreFile called=%v Directory=%v CreateDirectories=%v, want true, false, false", openCalled, gotOpenOpts.Directory, gotOpenOpts.CreateDirectories)
		}

		openCalled = false
		gotOpenOpts = mygo.OpenDialogOptions{}
		a.pickExtensionFile()
		runPosts(t, post, "pickExtensionFile", func() bool { return a.browse.extAction == "" && a.inflight.Load() == 0 })
		if !openCalled || gotOpenOpts.Directory || gotOpenOpts.CreateDirectories {
			t.Fatalf("pickExtensionFile called=%v Directory=%v CreateDirectories=%v, want true, false, false", openCalled, gotOpenOpts.Directory, gotOpenOpts.CreateDirectories)
		}

		openCalled = false
		gotOpenOpts = mygo.OpenDialogOptions{}
		a.pickStorage(moveShiki, t.TempDir())
		runPosts(t, post, "pickStorage", func() bool { return !a.storage.checking && a.inflight.Load() == 0 })
		if !openCalled || !gotOpenOpts.Directory || !gotOpenOpts.CreateDirectories {
			t.Fatalf("pickStorage called=%v Directory=%v CreateDirectories=%v, want true, true, true", openCalled, gotOpenOpts.Directory, gotOpenOpts.CreateDirectories)
		}

		openCalled = false
		gotOpenOpts = mygo.OpenDialogOptions{}
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		runPosts(t, post, "pickOfflineDir", func() bool { return !a.offlinePicking && !a.offlineMoving && a.inflight.Load() == 0 })
		if !openCalled || !gotOpenOpts.Directory || !gotOpenOpts.CreateDirectories {
			t.Fatalf("pickOfflineDir called=%v Directory=%v CreateDirectories=%v, want true, true, true", openCalled, gotOpenOpts.Directory, gotOpenOpts.CreateDirectories)
		}
	})

	t.Run("direct_wrappers_and_coverActions_fallback", func(t *testing.T) {
		var gotOpen mygo.OpenDialogOptions
		var gotSave mygo.SaveDialogOptions
		a := &app{
			shell: shell{
				openFile: func(opts mygo.OpenDialogOptions) ([]string, error) {
					gotOpen = opts
					return nil, nil
				},
				saveCover: func(opts mygo.SaveDialogOptions) (string, error) {
					gotSave = opts
					return "", nil
				},
			},
		}

		_, _ = a.openDialog()(mygo.OpenDialogOptions{Directory: true})
		if !gotOpen.CreateDirectories {
			t.Fatal("openDialog(Directory: true) should set CreateDirectories=true")
		}

		_, _ = a.openDialog()(mygo.OpenDialogOptions{Directory: false})
		if gotOpen.CreateDirectories {
			t.Fatal("openDialog(Directory: false) should keep CreateDirectories=false")
		}

		_, _ = a.saveDialog(saveKindImage)(mygo.SaveDialogOptions{})
		if !gotSave.CreateDirectories {
			t.Fatal("saveDialog(saveKindImage) should set CreateDirectories=true")
		}

		_, _ = a.saveDialog(saveKindBackup)(mygo.SaveDialogOptions{})
		if !gotSave.CreateDirectories {
			t.Fatal("saveDialog(saveKindBackup) should set CreateDirectories=true")
		}

		var directCoverOpts mygo.SaveDialogOptions
		ca := coverActions{
			ctx:      context.Background(),
			later:    func(fn func() func()) { fn() },
			messages: zh,
			saveDialog: func(opts mygo.SaveDialogOptions) (string, error) {
				directCoverOpts = opts
				return "", nil
			},
		}
		ca.save("虚构作品", "/cover.png")
		if !directCoverOpts.CreateDirectories {
			t.Fatal("coverActions.save should set CreateDirectories=true in saveOpts")
		}
	})
}

func TestFileDialogReentryProtectionAndMultiPageSave(t *testing.T) {
	t.Run("coverSave_blocks_concurrent_reentry_and_reports_busy", func(t *testing.T) {
		h := detailHarness(t, 3)
		h.until("manga detail cover", func() bool { return h.a.detail.m.image != nil })
		h.settle()

		var active, maxActive, calls atomic.Int32
		entered := make(chan struct{}, 2)
		release, closeRelease := newReleaseGate(t)
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			calls.Add(1)
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			select {
			case entered <- struct{}{}:
			case <-release:
			}
			<-release
			active.Add(-1)
			return "", nil
		}

		h.click(zh.DetailZoomCover())
		h.click(zh.DetailSaveImage())
		waitSignal(t, entered, "first cover save dialog")
		// Second click while the first save dialog is open must be blocked and report the busy notice.
		h.click(zh.DetailSaveImage())
		h.until("cover busy notice", func() bool { return h.a.detail.coverNotice.text(zh) == zh.CommonFileDialogBusy() })
		closeRelease()
		h.until("cover saves drained", func() bool { return h.a.inflight.Load() == 0 })

		if calls.Load() != 1 || maxActive.Load() != 1 {
			t.Fatalf("calls=%d maxActive=%d, want 1 and 1", calls.Load(), maxActive.Load())
		}
	})

	t.Run("savePages_serial_multi_page_and_gate_scoped_to_dialog", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		keys := []pageKey{r.key(r.pages[0]), r.key(r.pages[1])}
		outDir := t.TempDir()

		var saveCalls atomic.Int32
		firstEntered := make(chan struct{}, 1)
		releaseFirst, closeFirst := newReleaseGate(t)
		h.a.shell.saveCover = func(opts mygo.SaveDialogOptions) (string, error) {
			n := saveCalls.Add(1)
			if n == 1 {
				select {
				case firstEntered <- struct{}{}:
				case <-releaseFirst:
				}
				<-releaseFirst
				return filepath.Join(outDir, "p1.png"), nil
			}
			return filepath.Join(outDir, "p2.png"), nil
		}

		var openCalls atomic.Int32
		h.a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
			openCalls.Add(1)
			return []string{"/selected"}, nil
		}

		act(func() { h.a.savePages(keys) })()
		waitSignal(t, firstEntered, "first savePages dialog")

		// While the first save dialog is actually open, a second savePages is blocked by r.savingPages
		// and an external openDialog returns errFileDialogBusy rather than pretending the user cancelled.
		act(func() { h.a.savePages(keys) })()
		paths, err := h.a.openDialog()(mygo.OpenDialogOptions{})
		if !errors.Is(err, errFileDialogBusy) || len(paths) != 0 {
			t.Fatalf("external openDialog during active dialog = (%v, %v), want (nil, errFileDialogBusy)", paths, err)
		}

		closeFirst()
		h.until("savePages finished", func() bool { return !r.savingPages && h.a.inflight.Load() == 0 })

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

	t.Run("busy_gate_surfaces_localized_error_across_callers", func(t *testing.T) {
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
		}
		// Hold the dialog gate to simulate another native dialog already in flight.
		if !a.fileDialogs.tryAcquire() {
			t.Fatal("failed to acquire dialog gate")
		}
		t.Cleanup(a.fileDialogs.release)

		a.createBackup()
		runPosts(t, post, "createBackup busy", func() bool { return !a.backupView.creating && a.inflight.Load() == 0 })
		if a.backupView.problem == nil || a.backupView.problem(zh) != zh.CommonFileDialogBusy() {
			t.Fatalf("createBackup busy problem = %v, want %q", a.backupView.problem, zh.CommonFileDialogBusy())
		}

		a.backupView.problem = nil
		a.pickRestoreFile()
		runPosts(t, post, "pickRestoreFile busy", func() bool { return !a.backupView.checking && a.inflight.Load() == 0 })
		if a.backupView.problem == nil || a.backupView.problem(zh) != zh.CommonFileDialogBusy() {
			t.Fatalf("pickRestoreFile busy problem = %v, want %q", a.backupView.problem, zh.CommonFileDialogBusy())
		}

		a.pickExtensionFile()
		runPosts(t, post, "pickExtensionFile busy", func() bool { return a.browse.extAction == "" && a.inflight.Load() == 0 })
		if a.browse.actionStatus == nil || a.browse.actionStatus(zh) != zh.CommonFileDialogBusy() {
			t.Fatalf("pickExtensionFile busy status = %v, want %q", a.browse.actionStatus, zh.CommonFileDialogBusy())
		}

		a.toasts = nil
		a.pickStorage(moveShiki, t.TempDir())
		runPosts(t, post, "pickStorage busy", func() bool { return !a.storage.checking && a.inflight.Load() == 0 })
		if len(a.toasts) != 1 || a.toasts[0].Title != zh.CommonFileDialogBusy() {
			t.Fatalf("pickStorage busy toasts = %+v, want %q", a.toasts, zh.CommonFileDialogBusy())
		}

		a.toasts = nil
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		runPosts(t, post, "pickOfflineDir busy", func() bool { return !a.offlinePicking && a.inflight.Load() == 0 })
		if len(a.toasts) != 1 || a.toasts[0].Title != zh.CommonFileDialogBusy() {
			t.Fatalf("pickOfflineDir busy toasts = %+v, want %q", a.toasts, zh.CommonFileDialogBusy())
		}
	})
}

func TestFileDialogStorageAndOfflineAsyncBusyState(t *testing.T) {
	t.Run("pickStorage_async_and_busy_before_dialog", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.useCacheRoot(storageTemp(t))
		h.connect()
		h.until("Home", func() bool { return h.a.screen == screenMain && h.tt.HasText("虚构作品 1") })
		h.a.cfg.Server = connect.LocalAddr
		h.a.dial = connect.NewDialer(storageTemp(t))

		var calls atomic.Int32
		entered := make(chan struct{}, 1)
		release, closeRelease := newReleaseGate(t)
		h.a.shell.openFile = func(opts mygo.OpenDialogOptions) ([]string, error) {
			calls.Add(1)
			select {
			case entered <- struct{}{}:
			case <-release:
			}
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
		waitSignal(t, entered, "storage directory picker")
		h.tt.Frame()
		if dir := os.Getenv("SUKIMI_DIALOG_SHOTS"); dir != "" {
			if f, err := os.Create(filepath.Join(dir, "after-storage-picker-linux.png")); err == nil {
				_ = png.Encode(f, h.tt.Image())
				_ = f.Close()
			}
		}

		// Re-entrant call while picker is open must be ignored.
		act(func() { h.a.pickStorage(moveShiki, h.a.dial.LocalDir()) })()
		closeRelease()
		h.until("storage checking cleared", func() bool { return !h.a.storage.checking && h.a.inflight.Load() == 0 })
		if calls.Load() != 1 {
			t.Fatalf("pickStorage raw dialog calls = %d, want 1", calls.Load())
		}
	})

	t.Run("pickOfflineDir_picking_keeps_store_and_does_not_block_quit", func(t *testing.T) {
		from := t.TempDir()
		post := make(chan func(), 8)
		initialOff := &offlineState{}
		entered := make(chan struct{}, 1)
		release, closeRelease := newReleaseGate(t)
		var calls atomic.Int32

		a := &app{
			offlineRoot: from,
			cfg:         &config{OfflineDir: from},
			off:         initialOff,
			post:        func(fn func()) { post <- fn },
		}
		a.shell.openFile = func(opts mygo.OpenDialogOptions) ([]string, error) {
			calls.Add(1)
			select {
			case entered <- struct{}{}:
			case <-release:
			}
			<-release
			return nil, nil
		}

		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		// Picking must guard re-entry without setting offlineMoving or detaching a.off.
		if !a.offlinePicking || a.offlineMoving || a.off != initialOff || a.activeOfflineRoot() != from {
			t.Fatalf("during picker: picking=%v moving=%v off=%p active=%q", a.offlinePicking, a.offlineMoving, a.off, a.activeOfflineRoot())
		}
		if a.quitPending() {
			t.Fatal("quitPending() must be false while only picking an offline directory")
		}
		waitSignal(t, entered, "offline directory picker")
		// Re-entrant call while picker is open must be ignored.
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		closeRelease()
		runPosts(t, post, "offline cancel", func() bool { return !a.offlinePicking && a.inflight.Load() == 0 })
		if calls.Load() != 1 {
			t.Fatalf("pickOfflineDir calls = %d, want 1", calls.Load())
		}
		if a.off != initialOff {
			t.Fatal("cancelling pickOfflineDir should keep the offline store intact")
		}

		// Dialog error in the same session surfaces as a failure toast.
		a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
			return nil, errors.New("synthetic dialog error")
		}
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		runPosts(t, post, "offline dialog error", func() bool { return !a.offlinePicking && a.inflight.Load() == 0 })
		if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
			t.Fatalf("expected error toast on dialog failure; got %+v", a.toasts)
		}

		// Dialog error after session change (a.gen incremented) must not leak a toast into the new session.
		a.toasts = nil
		errEntered := make(chan struct{}, 1)
		errRelease, closeErrRelease := newReleaseGate(t)
		a.shell.openFile = func(mygo.OpenDialogOptions) ([]string, error) {
			select {
			case errEntered <- struct{}{}:
			case <-errRelease:
			}
			<-errRelease
			return nil, errors.New("stale session error")
		}
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		waitSignal(t, errEntered, "stale session offline picker")
		a.gen++
		closeErrRelease()
		runPosts(t, post, "stale offline dialog error", func() bool { return !a.offlinePicking && a.inflight.Load() == 0 })
		if len(a.toasts) != 0 {
			t.Fatalf("stale session dialog error leaked toast: %+v", a.toasts)
		}
	})

	t.Run("pickOfflineDir_allows_quit_while_picking_and_skips_move_on_return", func(t *testing.T) {
		from, to := t.TempDir(), t.TempDir()
		post := make(chan func(), 8)
		entered := make(chan struct{}, 1)
		release, closeRelease := newReleaseGate(t)
		var hidden atomic.Bool

		a := &app{
			offlineRoot: from,
			cfg:         &config{OfflineDir: from},
			off:         &offlineState{},
			post:        func(fn func()) { post <- fn },
			shell: shell{
				hide: func() { hidden.Store(true) },
				openFile: func(mygo.OpenDialogOptions) ([]string, error) {
					select {
					case entered <- struct{}{}:
					case <-release:
					}
					<-release
					return []string{to}, nil
				},
			},
		}
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		waitSignal(t, entered, "offline picker before quit")

		// Quitting while the directory picker is open must succeed immediately (not stall in quitFlushing).
		if !a.readyToQuit() {
			t.Fatalf("readyToQuit() = false while picking offline dir (quitting=%v)", a.quitting)
		}
		if hidden.Load() {
			t.Fatal("readyToQuit() should not hide window and stall in quitFlushing when only picking")
		}

		// If the picker later returns a directory after quit started, do not launch a migration.
		closeRelease()
		runPosts(t, post, "offline picker post after quit", func() bool { return !a.offlinePicking && a.inflight.Load() == 0 })
		if a.offlineMoving || a.offlineRoot != from {
			t.Fatalf("picker return after quit started move: moving=%v root=%q", a.offlineMoving, a.offlineRoot)
		}
	})

	t.Run("pickOfflineDir_rechecks_active_jobs_after_selection", func(t *testing.T) {
		from, to := t.TempDir(), t.TempDir()
		post := make(chan func(), 8)
		entered := make(chan struct{}, 1)
		release, closeRelease := newReleaseGate(t)
		off := &offlineState{}

		a := &app{
			offlineRoot: from,
			cfg:         &config{OfflineDir: from},
			off:         off,
			post:        func(fn func()) { post <- fn },
			shell: shell{
				openFile: func(mygo.OpenDialogOptions) ([]string, error) {
					select {
					case entered <- struct{}{}:
					case <-release:
					}
					<-release
					return []string{to}, nil
				},
			},
		}
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		waitSignal(t, entered, "offline picker before job starts")

		// An offline save job starts while the directory picker is open.
		off.jobs = append(off.jobs, offlineJob{})
		closeRelease()
		runPosts(t, post, "offline picker recheck jobs", func() bool { return !a.offlinePicking && a.inflight.Load() == 0 })
		if a.offlineMoving || a.offlineRoot != from || a.off != off {
			t.Fatalf("move should be blocked when offline jobs became active: moving=%v root=%q off=%p", a.offlineMoving, a.offlineRoot, a.off)
		}
		if len(a.toasts) != 1 || a.toasts[0].Type != toastError {
			t.Fatalf("expected error toast when offline save became active during picker; got %+v", a.toasts)
		}
	})

	t.Run("pickOfflineDir_ignores_selection_after_session_change", func(t *testing.T) {
		from, to := t.TempDir(), t.TempDir()
		post := make(chan func(), 8)
		entered := make(chan struct{}, 1)
		release, closeRelease := newReleaseGate(t)
		off := &offlineState{}

		a := &app{
			offlineRoot: from,
			cfg:         &config{OfflineDir: from},
			off:         off,
			post:        func(fn func()) { post <- fn },
			shell: shell{
				openFile: func(mygo.OpenDialogOptions) ([]string, error) {
					select {
					case entered <- struct{}{}:
					case <-release:
					}
					<-release
					return []string{to}, nil
				},
			},
		}
		if err := a.pickOfflineDir(); err != nil {
			t.Fatal(err)
		}
		waitSignal(t, entered, "offline picker before session change")

		// Session resets while the directory picker is open (e.g. token expiry, sign-out, server switch).
		a.gen++
		closeRelease()
		runPosts(t, post, "offline picker post after session change", func() bool { return !a.offlinePicking && a.inflight.Load() == 0 })
		if a.offlineMoving || a.cfg.OfflineDir != from || a.offlineRoot != from || a.off != off {
			t.Fatalf("stale session selection should not start move: moving=%v cfg=%q root=%q off=%p", a.offlineMoving, a.cfg.OfflineDir, a.offlineRoot, a.off)
		}
		if len(a.toasts) != 0 {
			t.Fatalf("stale session selection leaked toast: %+v", a.toasts)
		}
	})
}

func TestFileDialogMacOSDefaultSaveDir(t *testing.T) {
	home := t.TempDir()
	downloads := filepath.Join(home, "Downloads")
	if err := os.Mkdir(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	imageDir := t.TempDir()
	backupDir := t.TempDir()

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
	a.fileDialogs.homeDir = func() (string, error) { return home, nil }

	setForTest(t, &macUI, true)

	// 1. Bare image filename resolves to ~/Downloads when it exists.
	nextReturn = filepath.Join(imageDir, "cover.png")
	if _, err := a.saveDialog(saveKindImage)(mygo.SaveDialogOptions{DefaultPath: "封面-测试.png"}); err != nil {
		t.Fatal(err)
	}
	wantDownloads := filepath.Join(downloads, "封面-测试.png")
	if seen[0] != wantDownloads {
		t.Fatalf("first macOS bare DefaultPath = %q, want %q", seen[0], wantDownloads)
	}
	if dir := filepath.Dir(seen[0]); dir == "." || dir == "/" {
		t.Fatalf("macOS DefaultPath dir must not be %q", dir)
	}

	// 2. Backup export has its own last-dir slot and is NOT polluted by the previous image save.
	nextReturn = filepath.Join(backupDir, "backup.tachibk")
	if _, err := a.saveDialog(saveKindBackup)(mygo.SaveDialogOptions{DefaultPath: "sukimi_2026-12-20.tachibk"}); err != nil {
		t.Fatal(err)
	}
	wantBackupDownloads := filepath.Join(downloads, "sukimi_2026-12-20.tachibk")
	if seen[1] != wantBackupDownloads {
		t.Fatalf("first backup macOS DefaultPath = %q, want %q (must not reuse image dir)", seen[1], wantBackupDownloads)
	}

	// 3. Subsequent image save remembers imageDir, and subsequent backup save remembers backupDir.
	nextReturn = ""
	if _, err := a.saveDialog(saveKindImage)(mygo.SaveDialogOptions{DefaultPath: "page-1.png"}); err != nil {
		t.Fatal(err)
	}
	if seen[2] != filepath.Join(imageDir, "page-1.png") {
		t.Fatalf("second image macOS DefaultPath = %q, want %q", seen[2], filepath.Join(imageDir, "page-1.png"))
	}
	if _, err := a.saveDialog(saveKindBackup)(mygo.SaveDialogOptions{DefaultPath: "sukimi_2026-12-21.tachibk"}); err != nil {
		t.Fatal(err)
	}
	if seen[3] != filepath.Join(backupDir, "sukimi_2026-12-21.tachibk") {
		t.Fatalf("second backup macOS DefaultPath = %q, want %q", seen[3], filepath.Join(backupDir, "sukimi_2026-12-21.tachibk"))
	}

	// 4. Explicit directory path is preserved as-is.
	explicitPath := filepath.Join(home, "explicit.png")
	if _, err := a.saveDialog(saveKindImage)(mygo.SaveDialogOptions{DefaultPath: explicitPath}); err != nil {
		t.Fatal(err)
	}
	if seen[4] != explicitPath {
		t.Fatalf("explicit DefaultPath = %q, want %q", seen[4], explicitPath)
	}

	// 5. If remembered dir and ~/Downloads no longer exist, fall back to home dir.
	if err := os.RemoveAll(imageDir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(downloads); err != nil {
		t.Fatal(err)
	}
	if _, err := a.saveDialog(saveKindImage)(mygo.SaveDialogOptions{DefaultPath: "page-2.png"}); err != nil {
		t.Fatal(err)
	}
	wantHome := filepath.Join(home, "page-2.png")
	if seen[5] != wantHome {
		t.Fatalf("fallback macOS DefaultPath = %q, want %q", seen[5], wantHome)
	}

	// 6. Non-macOS platforms leave bare filename unchanged.
	macUI = false
	if _, err := a.saveDialog(saveKindImage)(mygo.SaveDialogOptions{DefaultPath: "page-3.png"}); err != nil {
		t.Fatal(err)
	}
	if seen[6] != "page-3.png" {
		t.Fatalf("non-macOS DefaultPath = %q, want %q", seen[6], "page-3.png")
	}
}
