package app

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/egoist/mygo"
)

type fakeStorageStartHost struct {
	mu           sync.Mutex
	locale       string
	win          *fakeStorageStartWindow
	beforeQuit   map[int]func(*mygo.QuitEvent)
	secondInst   map[int]func([]string, string)
	activate     map[int]func(bool)
	nextID       int
	events       []string
	openedPaths  []string
	quitCalls    int
	updates      chan func()
	onMessage    func(opts mygo.MessageOptions) (mygo.MessageResult, error)
	messageCalls int
}

type fakeStorageStartWindow struct {
	host      *fakeStorageStartHost
	minimized bool
	onClose   map[int]func(*mygo.CloseEvent)
	nextID    int
	destroyed int
}

func newFakeStorageStartHost() *fakeStorageStartHost {
	return &fakeStorageStartHost{
		locale:     "zh-Hans",
		beforeQuit: make(map[int]func(*mygo.QuitEvent)),
		secondInst: make(map[int]func([]string, string)),
		activate:   make(map[int]func(bool)),
		updates:    make(chan func(), 8),
	}
}

func (h *fakeStorageStartHost) record(ev string) {
	h.mu.Lock()
	h.events = append(h.events, ev)
	h.mu.Unlock()
}

func (h *fakeStorageStartHost) snapshotEvents() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.events...)
}

func (h *fakeStorageStartHost) Locale() string { return h.locale }

func (h *fakeStorageStartHost) NewWindow(opts mygo.WindowOptions) storageStartWindow {
	h.mu.Lock()
	w := &fakeStorageStartWindow{
		host:    h,
		onClose: make(map[int]func(*mygo.CloseEvent)),
	}
	h.win = w
	h.events = append(h.events, "newWindow")
	h.mu.Unlock()
	return w
}

func (h *fakeStorageStartHost) OnBeforeQuit(fn func(*mygo.QuitEvent)) func() {
	h.mu.Lock()
	id := h.nextID
	h.nextID++
	h.beforeQuit[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.beforeQuit, id)
		h.mu.Unlock()
	}
}

func (h *fakeStorageStartHost) OnSecondInstance(fn func([]string, string)) func() {
	h.mu.Lock()
	id := h.nextID
	h.nextID++
	h.secondInst[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.secondInst, id)
		h.mu.Unlock()
	}
}

func (h *fakeStorageStartHost) OnActivate(fn func(bool)) func() {
	h.mu.Lock()
	id := h.nextID
	h.nextID++
	h.activate[id] = fn
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.activate, id)
		h.mu.Unlock()
	}
}

func (h *fakeStorageStartHost) OpenPath(path string) error {
	h.mu.Lock()
	h.openedPaths = append(h.openedPaths, path)
	h.events = append(h.events, "openPath:"+path)
	h.mu.Unlock()
	return nil
}

func (h *fakeStorageStartHost) Quit() {
	h.mu.Lock()
	h.quitCalls++
	h.events = append(h.events, "quit")
	h.mu.Unlock()
}

func (h *fakeStorageStartHost) fireSecondInstance() {
	h.mu.Lock()
	fns := make([]func([]string, string), 0, len(h.secondInst))
	for _, fn := range h.secondInst {
		fns = append(fns, fn)
	}
	h.mu.Unlock()
	for _, fn := range fns {
		fn(nil, "")
	}
}

func (h *fakeStorageStartHost) fireActivate(hasVisible bool) {
	h.mu.Lock()
	fns := make([]func(bool), 0, len(h.activate))
	for _, fn := range h.activate {
		fns = append(fns, fn)
	}
	h.mu.Unlock()
	for _, fn := range fns {
		fn(hasVisible)
	}
}

func (h *fakeStorageStartHost) fireBeforeQuit() bool {
	h.mu.Lock()
	fns := make([]func(*mygo.QuitEvent), 0, len(h.beforeQuit))
	for _, fn := range h.beforeQuit {
		fns = append(fns, fn)
	}
	h.mu.Unlock()
	e := &mygo.QuitEvent{}
	for _, fn := range fns {
		fn(e)
	}
	return e.DefaultPrevented()
}

func (h *fakeStorageStartHost) fireClose() bool {
	h.mu.Lock()
	w := h.win
	if w == nil {
		h.mu.Unlock()
		return false
	}
	fns := make([]func(*mygo.CloseEvent), 0, len(w.onClose))
	for _, fn := range w.onClose {
		fns = append(fns, fn)
	}
	h.mu.Unlock()
	e := &mygo.CloseEvent{}
	for _, fn := range fns {
		fn(e)
	}
	return e.DefaultPrevented()
}

func (h *fakeStorageStartHost) listenerCounts() (closeN, quitN, secondN, activateN int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.win != nil {
		closeN = len(h.win.onClose)
	}
	return closeN, len(h.beforeQuit), len(h.secondInst), len(h.activate)
}

func (h *fakeStorageStartHost) runNextUpdate(t *testing.T) {
	t.Helper()
	select {
	case fn := <-h.updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for win.Update")
	}
}

func (w *fakeStorageStartWindow) IsMinimized() bool {
	w.host.mu.Lock()
	defer w.host.mu.Unlock()
	return w.minimized
}

func (w *fakeStorageStartWindow) Restore() {
	w.host.mu.Lock()
	w.minimized = false
	w.host.events = append(w.host.events, "restore")
	w.host.mu.Unlock()
}

func (w *fakeStorageStartWindow) Show() {
	w.host.record("show")
}

func (w *fakeStorageStartWindow) Focus() {
	w.host.record("focus")
}

func (w *fakeStorageStartWindow) Update(fn func()) {
	w.host.updates <- fn
}

func (w *fakeStorageStartWindow) Destroy() {
	w.host.mu.Lock()
	w.destroyed++
	w.host.events = append(w.host.events, "destroy")
	w.host.mu.Unlock()
}

func (w *fakeStorageStartWindow) OnClose(fn func(*mygo.CloseEvent)) func() {
	w.host.mu.Lock()
	id := w.nextID
	w.nextID++
	w.onClose[id] = fn
	w.host.mu.Unlock()
	return func() {
		w.host.mu.Lock()
		delete(w.onClose, id)
		w.host.mu.Unlock()
	}
}

func (w *fakeStorageStartWindow) Message(opts mygo.MessageOptions) (mygo.MessageResult, error) {
	w.host.mu.Lock()
	w.host.messageCalls++
	w.host.events = append(w.host.events, "message:"+opts.Message)
	cb := w.host.onMessage
	w.host.mu.Unlock()
	if cb != nil {
		return cb(opts)
	}
	return mygo.MessageResult{}, nil
}

func newTestStoragePlanConfig(t *testing.T, action storageAction) (*config, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := loadConfig(dir)
	cfg.StoragePlan = &storagePlan{
		Action: action,
		From:   filepath.Join(dir, "old-shiki"),
		To:     filepath.Join(dir, "new-volume", "Shiki"),
	}
	return cfg, dir
}

func TestPrepareStorageNoPlanLaunchesDirectly(t *testing.T) {
	host := newFakeStorageStartHost()
	cfg := loadConfig(t.TempDir())
	launched := 0
	prepareStorageWithHost(cfg, t.TempDir(), func() { launched++ }, host, func(context.Context, string) error {
		t.Fatal("apply should not be called when StoragePlan is nil")
		return nil
	})
	if launched != 1 {
		t.Fatalf("launched = %d, want 1", launched)
	}
	if host.win != nil {
		t.Fatal("window should not be created when StoragePlan is nil")
	}
}

func TestPrepareStorageActivationAndUnsubscribeBeforeLaunch(t *testing.T) {
	host := newFakeStorageStartHost()
	cfg, dir := newTestStoragePlanConfig(t, changeImages)
	started := make(chan struct{})
	release := make(chan struct{})

	var listenersAtLaunch [4]int
	launched := 0
	prepareStorageWithHost(cfg, dir, func() {
		launched++
		c, q, s, a := host.listenerCounts()
		listenersAtLaunch = [4]int{c, q, s, a}
		host.record("launch")
	}, host, func(ctx context.Context, _ string) error {
		close(started)
		<-release
		return nil
	})

	<-started

	// Minimized window: OnSecondInstance should Restore -> Show -> Focus.
	host.mu.Lock()
	host.win.minimized = true
	host.mu.Unlock()
	host.fireSecondInstance()

	// Non-minimized window: OnActivate should only Show -> Focus (no Restore).
	host.fireActivate(true)

	close(release)
	host.runNextUpdate(t)

	if launched != 1 {
		t.Fatalf("launched = %d, want 1", launched)
	}
	if listenersAtLaunch != [4]int{0, 0, 0, 0} {
		t.Fatalf("listeners still active at launch (close, quit, second, activate) = %v, want all 0", listenersAtLaunch)
	}

	// Non-moveShiki success should not show a dialog or call extra present().
	want := []string{
		"newWindow",
		"restore", "show", "focus",
		"show", "focus",
		"launch",
		"destroy",
	}
	if got := host.snapshotEvents(); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}

	// Firing activation after launch must not reach the destroyed migration window.
	before := len(host.snapshotEvents())
	host.fireSecondInstance()
	host.fireActivate(false)
	if after := len(host.snapshotEvents()); after != before {
		t.Fatalf("post-launch activation triggered %d extra events: %v", after-before, host.snapshotEvents()[before:])
	}
}

func TestPrepareStoragePresentsBeforeDialogAndOpenOld(t *testing.T) {
	t.Run("moveShiki_done_open_old", func(t *testing.T) {
		host := newFakeStorageStartHost()
		cfg, dir := newTestStoragePlanConfig(t, moveShiki)
		host.onMessage = func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
			return mygo.MessageResult{Button: 1}, nil
		}

		release := make(chan struct{})
		launched := 0
		prepareStorageWithHost(cfg, dir, func() {
			launched++
			host.record("launch")
		}, host, func(ctx context.Context, _ string) error {
			<-release
			return nil
		})

		host.mu.Lock()
		host.win.minimized = true
		host.mu.Unlock()
		close(release)
		host.runNextUpdate(t)

		if launched != 1 {
			t.Fatalf("launched = %d, want 1", launched)
		}
		if host.messageCalls != 1 {
			t.Fatalf("messageCalls = %d, want 1", host.messageCalls)
		}
		got := host.snapshotEvents()
		restoreIdx := slices.Index(got, "restore")
		showIdx := slices.Index(got, "show")
		focusIdx := slices.Index(got, "focus")
		msgIdx := slices.IndexFunc(got, func(ev string) bool { return len(ev) >= 8 && ev[:8] == "message:" })
		openIdx := slices.Index(got, "openPath:"+cfg.StoragePlan.From)
		launchIdx := slices.Index(got, "launch")
		destroyIdx := slices.Index(got, "destroy")
		if !(restoreIdx > 0 && showIdx > restoreIdx && focusIdx > showIdx && msgIdx > focusIdx && openIdx > msgIdx && launchIdx > openIdx && destroyIdx > launchIdx) {
			t.Fatalf("unexpected event order: %v", got)
		}
		if c, q, s, a := host.listenerCounts(); c+q+s+a != 0 {
			t.Fatalf("listeners leaked after finish: close=%d quit=%d second=%d activate=%d", c, q, s, a)
		}
	})

	t.Run("error_presents_before_dialog", func(t *testing.T) {
		host := newFakeStorageStartHost()
		cfg, dir := newTestStoragePlanConfig(t, moveShiki)
		release := make(chan struct{})
		launched := 0
		prepareStorageWithHost(cfg, dir, func() {
			launched++
			host.record("launch")
		}, host, func(ctx context.Context, _ string) error {
			<-release
			return storage.ErrNoSpace
		})

		host.mu.Lock()
		host.win.minimized = true
		host.mu.Unlock()
		close(release)
		host.runNextUpdate(t)

		if launched != 1 {
			t.Fatalf("launched = %d, want 1", launched)
		}
		got := host.snapshotEvents()
		restoreIdx := slices.Index(got, "restore")
		showIdx := slices.Index(got, "show")
		focusIdx := slices.Index(got, "focus")
		msgIdx := slices.IndexFunc(got, func(ev string) bool { return len(ev) >= 8 && ev[:8] == "message:" })
		if !(restoreIdx > 0 && showIdx > restoreIdx && focusIdx > showIdx && msgIdx > focusIdx) {
			t.Fatalf("expected restore->show->focus before error message, got %v", got)
		}
	})

	t.Run("context_canceled_skips_dialog_and_launches", func(t *testing.T) {
		host := newFakeStorageStartHost()
		cfg, dir := newTestStoragePlanConfig(t, moveShiki)
		launched := 0
		prepareStorageWithHost(cfg, dir, func() {
			launched++
			host.record("launch")
		}, host, func(ctx context.Context, _ string) error {
			return context.Canceled
		})

		host.runNextUpdate(t)

		if launched != 1 {
			t.Fatalf("launched = %d, want 1", launched)
		}
		if host.messageCalls != 0 {
			t.Fatalf("messageCalls = %d, want 0 for context.Canceled", host.messageCalls)
		}
		want := []string{"newWindow", "launch", "destroy"}
		if got := host.snapshotEvents(); !slices.Equal(got, want) {
			t.Fatalf("events = %v, want %v", got, want)
		}
	})
}

func TestPrepareStorageCloseOrQuitDuringMigrationCancelsAndExits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trigger func(*fakeStorageStartHost) bool
	}{
		{name: "on_close", trigger: (*fakeStorageStartHost).fireClose},
		{name: "on_before_quit", trigger: (*fakeStorageStartHost).fireBeforeQuit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeStorageStartHost()
			cfg, dir := newTestStoragePlanConfig(t, moveShiki)
			started := make(chan struct{})
			canceled := make(chan struct{})
			launched := 0

			prepareStorageWithHost(cfg, dir, func() {
				launched++
				host.record("launch")
			}, host, func(ctx context.Context, _ string) error {
				close(started)
				<-ctx.Done()
				close(canceled)
				return ctx.Err()
			})

			<-started
			if prevented := tc.trigger(host); !prevented {
				t.Fatalf("%s during migration: PreventDefault = false, want true", tc.name)
			}
			select {
			case <-canceled:
			case <-time.After(3 * time.Second):
				t.Fatal("migration context was not canceled")
			}

			host.runNextUpdate(t)

			if launched != 0 {
				t.Fatalf("launched = %d, want 0", launched)
			}
			if host.messageCalls != 0 {
				t.Fatalf("messageCalls = %d, want 0", host.messageCalls)
			}
			if host.quitCalls != 1 {
				t.Fatalf("quitCalls = %d, want 1", host.quitCalls)
			}
			if c, q, s, a := host.listenerCounts(); c+q+s+a != 0 {
				t.Fatalf("listeners leaked after quit: close=%d quit=%d second=%d activate=%d", c, q, s, a)
			}
			want := []string{"newWindow", "destroy", "quit"}
			if got := host.snapshotEvents(); !slices.Equal(got, want) {
				t.Fatalf("events = %v, want %v", got, want)
			}
		})
	}
}

func TestPrepareStorageCloseOrQuitDuringResultDialogAllowsExitWithoutLaunch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trigger func(*fakeStorageStartHost) bool
		button  int
	}{
		{name: "on_close", trigger: (*fakeStorageStartHost).fireClose},
		{name: "on_before_quit", trigger: (*fakeStorageStartHost).fireBeforeQuit},
		{
			name: "prepare_quit_sequence_skips_open_old",
			trigger: func(h *fakeStorageStartHost) bool {
				return h.fireBeforeQuit() || h.fireClose()
			},
			button: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeStorageStartHost()
			cfg, dir := newTestStoragePlanConfig(t, moveShiki)
			var preventedDuringDialog bool
			host.onMessage = func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
				preventedDuringDialog = tc.trigger(host)
				return mygo.MessageResult{Button: tc.button}, nil
			}

			launched := 0
			prepareStorageWithHost(cfg, dir, func() {
				launched++
				host.record("launch")
			}, host, func(ctx context.Context, _ string) error {
				return nil
			})

			host.runNextUpdate(t)

			if preventedDuringDialog {
				t.Fatalf("%s during result dialog: PreventDefault = true, want false", tc.name)
			}
			if launched != 0 {
				t.Fatalf("launched = %d, want 0 after quit during dialog", launched)
			}
			if len(host.openedPaths) != 0 {
				t.Fatalf("openedPaths = %v, want empty when quitting during dialog", host.openedPaths)
			}
			if host.quitCalls != 1 {
				t.Fatalf("quitCalls = %d, want 1", host.quitCalls)
			}
			if c, q, s, a := host.listenerCounts(); c+q+s+a != 0 {
				t.Fatalf("listeners leaked after dialog quit: close=%d quit=%d second=%d activate=%d", c, q, s, a)
			}
		})
	}

	t.Run("activation_during_result_dialog_presents_window", func(t *testing.T) {
		host := newFakeStorageStartHost()
		cfg, dir := newTestStoragePlanConfig(t, moveShiki)
		host.onMessage = func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
			host.mu.Lock()
			host.win.minimized = true
			host.mu.Unlock()
			host.fireSecondInstance()
			host.fireActivate(true)
			return mygo.MessageResult{Button: 0}, nil
		}

		launched := 0
		prepareStorageWithHost(cfg, dir, func() {
			launched++
			host.record("launch")
		}, host, func(ctx context.Context, _ string) error {
			return nil
		})

		host.runNextUpdate(t)

		if launched != 1 {
			t.Fatalf("launched = %d, want 1", launched)
		}
		got := host.snapshotEvents()
		msgIdx := slices.IndexFunc(got, func(ev string) bool { return len(ev) >= 8 && ev[:8] == "message:" })
		launchIdx := slices.Index(got, "launch")
		duringDialog := got[msgIdx+1 : launchIdx]
		wantDuring := []string{"restore", "show", "focus", "show", "focus"}
		if !slices.Equal(duringDialog, wantDuring) {
			t.Fatalf("events during dialog = %v, want %v (all: %v)", duringDialog, wantDuring, got)
		}
		if c, q, s, a := host.listenerCounts(); c+q+s+a != 0 {
			t.Fatalf("listeners leaked after finish: close=%d quit=%d second=%d activate=%d", c, q, s, a)
		}
	})
}
