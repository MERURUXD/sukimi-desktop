package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type fakeShell struct {
	shown, hidden, menuBarHidden, quits int
	atLogin                             bool
	sets                                []bool
	setErr                              error
}

func (f *fakeShell) install(a *app) {
	a.shell = shell{
		show:        func() { f.shown++ },
		hide:        func() { f.hidden++ },
		hideMenuBar: func() { f.menuBarHidden++ },
		quit:        func() { f.quits++ },
		openAtLogin: func() bool { return f.atLogin },
		setOpenAtLogin: func(on bool) error {
			f.sets = append(f.sets, on)
			if f.setErr != nil {
				return f.setErr
			}
			f.atLogin = on
			return nil
		},
	}
}

func turnedPage(t *testing.T, onClose string) (*harness, *fakeShell) {
	t.Helper()
	h := progressHarness(t, 6)
	progressDelay = time.Hour
	t.Cleanup(func() { progressDelay = 30 * time.Millisecond })
	h.a.cfg.OnClose = onClose
	f := &fakeShell{}
	f.install(h.a)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.tt.Key(0, ui.KeyPageDown)
	if !h.a.writesPending() {
		t.Fatal("turning the page did not queue a progress write")
	}
	return h, f
}

func setQuitWait(t *testing.T, d time.Duration) {
	old := quitWait
	quitWait = d
	t.Cleanup(func() { quitWait = old })
}

func TestCloseToTrayHidesAndWritesProgress(t *testing.T) {
	h, f := turnedPage(t, "tray")
	if h.a.allowClose() {
		t.Fatal("minimizing to the tray closed the window")
	}
	if f.hidden != 1 || f.quits != 0 {
		t.Errorf("window hidden %d times, app quit %d times", f.hidden, f.quits)
	}
	h.until("immediate write on window close", func() bool { return h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") })
	if f.quits != 0 {
		t.Error("app exited after minimizing to the tray")
	}
}

func TestCloseQuitsWhenNothingPending(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.OnClose = "quit"
	f := &fakeShell{}
	f.install(h.a)
	if !h.a.allowClose() {
		t.Error("window close was blocked with no pending writes")
	}
	if f.hidden != 0 || f.quits != 0 {
		t.Errorf("window hidden %d times, app quit explicitly %d times; the window close should handle exit", f.hidden, f.quits)
	}
}

func TestClosePromptShowsWindow(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.OnClose = ""
	f := &fakeShell{}
	f.install(h.a)

	if h.a.allowClose() {
		t.Fatal("window closed before asking the user")
	}
	if h.a.closeAsk == nil || h.a.closeAsk.pick != "tray" || !h.a.closeAsk.open {
		t.Fatalf("unexpected closeAsk state after first close: %+v", h.a.closeAsk)
	}
	if f.shown != 1 || f.hidden != 0 || f.quits != 0 {
		t.Fatalf("after first close: shown=%d hidden=%d quits=%d", f.shown, f.hidden, f.quits)
	}

	// Repeated close requests while the prompt is open should refocus the window without resetting the user's pick.
	h.a.closeAsk.pick = "quit"
	if h.a.allowClose() {
		t.Fatal("window closed on repeated close request while prompt was open")
	}
	if h.a.closeAsk == nil || h.a.closeAsk.pick != "quit" || !h.a.closeAsk.open {
		t.Fatalf("unexpected closeAsk state after repeated close: %+v", h.a.closeAsk)
	}
	if f.shown != 2 || f.hidden != 0 || f.quits != 0 {
		t.Fatalf("after repeated close: shown=%d hidden=%d quits=%d", f.shown, f.hidden, f.quits)
	}

	// Saved preferences must not invoke shell.show.
	h.a.closeAsk = nil
	f.shown, f.hidden, f.quits = 0, 0, 0
	h.a.cfg.OnClose = "tray"
	if h.a.allowClose() {
		t.Fatal("tray preference allowed window close")
	}
	if f.shown != 0 || f.hidden != 1 {
		t.Fatalf("tray close: shown=%d hidden=%d", f.shown, f.hidden)
	}

	f.shown, f.hidden, f.quits = 0, 0, 0
	h.a.cfg.OnClose = "quit"
	if !h.a.allowClose() {
		t.Fatal("quit preference blocked window close with nothing pending")
	}
	if f.shown != 0 {
		t.Fatalf("quit close unexpectedly called show %d times", f.shown)
	}

	// Nil shell.show callback should be handled safely.
	h2 := newHarness(t, "NONE", nil, "")
	h2.a.cfg.OnClose = ""
	h2.a.shell.show = nil
	if h2.a.allowClose() {
		t.Fatal("window closed with nil show callback")
	}
	if h2.a.closeAsk == nil || h2.a.closeAsk.pick != "tray" || !h2.a.closeAsk.open {
		t.Fatalf("unexpected closeAsk state with nil show callback: %+v", h2.a.closeAsk)
	}
}

func TestQuitWaitsForWriteInFlight(t *testing.T) {
	setQuitWait(t, time.Hour) // Only write completion may trigger exit.
	h, f := turnedPage(t, "quit")
	h.fake.SetWriteDelay(300 * time.Millisecond)
	if h.a.allowClose() {
		t.Fatal("window closed with a progress write in flight")
	}
	h.until("quit after the write", func() bool { return f.quits > 0 })
	if !h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") {
		t.Error("app exited without saving reading progress")
	}
	if !h.a.readyToQuit() || !h.a.allowClose() {
		t.Error("window close was not allowed once writes finished and the app quit")
	}
	if f.quits != 1 {
		t.Errorf("quit called %d times", f.quits)
	}
}

func TestQuitGivesUpAfterTimeout(t *testing.T) {
	heavyTest(t)
	setQuitWait(t, 20*time.Millisecond)
	h, f := turnedPage(t, "quit")
	h.fake.SetWriteDelay(100 * time.Millisecond)
	if h.a.readyToQuit() {
		t.Fatal("quit was allowed with a progress write still in flight")
	}
	h.until("quit after waiting", func() bool { return f.quits > 0 })
	if h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") {
		t.Error("app waited for the write to finish instead of honoring the quit timeout")
	}
	h.until("write result", func() bool { return h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") })
	if f.quits != 1 {
		t.Errorf("quit called %d times", f.quits)
	}
}

func TestLateTimeoutDoesNotQuitAgain(t *testing.T) {
	heavyTest(t)
	setQuitWait(t, 30*time.Millisecond)
	h, f := turnedPage(t, "quit")
	if h.a.allowClose() {
		t.Fatal("window closed with a progress write in flight")
	}
	h.until("quit after the write", func() bool { return f.quits > 0 })
	time.Sleep(2 * quitWait)
	h.drain("timer expires", func() bool { return true })
	if f.quits != 1 {
		t.Errorf("quit called %d times", f.quits)
	}
}

func TestFailedWriteDoesNotHoldQuit(t *testing.T) {
	setQuitWait(t, time.Hour)
	h, f := turnedPage(t, "quit")
	h.fake.SetFailWrites(true)
	if h.a.allowClose() {
		t.Fatal("window closed with a progress write in flight")
	}
	h.until("quit despite write failure", func() bool { return f.quits > 0 })
}

func TestOpenAtLoginSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	f := &fakeShell{}
	f.install(h.a)
	h.a.start()
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabGeneral())
	clickSwitch := func() { h.clickSettingControl(zh.SettingsStartAtLogin()) }
	clickSwitch()
	if !slices.Equal(f.sets, []bool{true}) || !h.a.atLogin {
		t.Fatalf("after enabling the switch: saved %v, displayed %v", f.sets, h.a.atLogin)
	}
	f.setErr = errors.New("没有权限")
	clickSwitch()
	if !slices.Equal(f.sets, []bool{true, false}) {
		t.Errorf("after disabling the switch: saved %v", f.sets)
	}
	h.until("setting failure notice", func() bool { return h.shownText(zh.SettingsStartAtLoginFailed("")) != "" })
	if !h.a.atLogin {
		t.Error("switch showed off although the setting change failed")
	}
	f.setErr = nil
	h.tt.SetLocale("en")
	m := locales.In("en")
	problem := m.SettingsStartAtLoginFailed("没有权限")
	if !h.tt.HasText(problem) || h.tt.HasText(zh.SettingsStartAtLoginFailed("")) {
		t.Fatalf("open-at-login error did not update after the locale change: %q", h.tt.Texts())
	}
	h.clickSettingControl(m.SettingsStartAtLogin())
	if h.a.atLogin || h.tt.HasText(problem) {
		t.Errorf("after disabling again: displayed %v, notice still visible %v", h.a.atLogin, h.tt.HasText(problem))
	}
}

func TestQuitFlushingBlocksWakeupAndHidesOnClose(t *testing.T) {
	setQuitWait(t, time.Hour) // Only write completion may trigger exit.
	h, f := turnedPage(t, "quit")
	h.fake.SetWriteDelay(300 * time.Millisecond)

	// Open the macOS menu-bar popover before starting quit so readyToQuit must dismiss it.
	h.a.mbOpened()
	if !h.a.mbOpen || f.menuBarHidden != 0 {
		t.Fatalf("before quit: mbOpen=%v menuBarHidden=%d", h.a.mbOpen, f.menuBarHidden)
	}

	if h.a.readyToQuit() {
		t.Fatal("quit was allowed with a progress write in flight")
	}
	if h.a.quitting != quitFlushing {
		t.Fatalf("quitting = %v, want quitFlushing", h.a.quitting)
	}
	if f.hidden != 1 || f.menuBarHidden != 1 || f.shown != 0 || !h.a.windowAway || h.a.mbOpen {
		t.Fatalf("after entering quitFlushing: hidden=%d menuBarHidden=%d shown=%d windowAway=%v mbOpen=%v", f.hidden, f.menuBarHidden, f.shown, h.a.windowAway, h.a.mbOpen)
	}

	// Wake-up entry points must not show the window, mutate navigation/pendingLink, or clear windowAway.
	h.a.openLink(deepLink{kind: deepSettings, back: sectionHome})
	h.a.noticeClicked(noticeChapters + "-6")
	h.a.noticeClicked("other-notice")
	h.a.openSettingsCommand()
	h.a.backToWindow()
	h.a.mbOpened()

	if f.shown != 0 {
		t.Errorf("wake-up callbacks showed the window %d times during quitFlushing", f.shown)
	}
	if !h.a.windowAway {
		t.Error("backToWindow cleared windowAway during quitFlushing")
	}
	if h.a.reader == nil || h.a.reader.pop != popNone {
		t.Errorf("openSettingsCommand or openLink changed reader state during quitFlushing: reader=%v", h.a.reader)
	}
	if h.a.section == sectionSettings || h.a.section == sectionUpdate {
		t.Errorf("wake-up callbacks changed section to %q during quitFlushing", h.a.section)
	}
	if h.a.mbOpen {
		t.Error("mbOpened marked menu bar popover open during quitFlushing")
	}

	// Disconnected openLink must not queue pendingLink or show the window during quitFlushing.
	savedConn := h.a.conn
	h.a.conn = nil
	h.a.openLink(deepLink{kind: deepLibrary, back: sectionHome})
	h.a.conn = savedConn
	if h.a.pendingLink != nil {
		t.Errorf("openLink queued pendingLink=%+v during quitFlushing", h.a.pendingLink)
	}
	if f.shown != 0 {
		t.Errorf("disconnected openLink showed the window %d times during quitFlushing", f.shown)
	}

	// Repeated close or quit requests during quitFlushing must defensively hide the window and menu-bar popover and return false.
	if h.a.allowClose() {
		t.Fatal("allowClose returned true during quitFlushing")
	}
	if f.hidden != 2 || f.menuBarHidden != 2 {
		t.Errorf("allowClose during quitFlushing: hidden=%d menuBarHidden=%d, want 2, 2", f.hidden, f.menuBarHidden)
	}
	if h.a.readyToQuit() {
		t.Fatal("readyToQuit returned true during quitFlushing")
	}
	if f.hidden != 3 || f.menuBarHidden != 3 {
		t.Errorf("readyToQuit during quitFlushing: hidden=%d menuBarHidden=%d, want 3, 3", f.hidden, f.menuBarHidden)
	}

	// Nil shell.hide and shell.hideMenuBar during quitFlushing must not panic.
	savedHide, savedHideMenuBar := h.a.shell.hide, h.a.shell.hideMenuBar
	h.a.shell.hide, h.a.shell.hideMenuBar = nil, nil
	if h.a.allowClose() {
		t.Fatal("allowClose with nil hide returned true during quitFlushing")
	}
	h.a.shell.hide, h.a.shell.hideMenuBar = savedHide, savedHideMenuBar

	// Once the in-flight write finishes, shutdown completes and allowClose permits closing without hiding again.
	h.until("quit after the write", func() bool { return f.quits > 0 })
	if f.quits != 1 {
		t.Errorf("quit called %d times, want 1", f.quits)
	}
	hiddenBeforeDone, menuBarHiddenBeforeDone := f.hidden, f.menuBarHidden
	if !h.a.allowClose() {
		t.Error("allowClose returned false after quitDone")
	}
	if f.hidden != hiddenBeforeDone || f.menuBarHidden != menuBarHiddenBeforeDone {
		t.Errorf("allowClose after quitDone called hide: hidden=%d (want %d) menuBarHidden=%d (want %d)", f.hidden, hiddenBeforeDone, f.menuBarHidden, menuBarHiddenBeforeDone)
	}
}

func startSessionSSE(t *testing.T, sessionCtx context.Context) (*httptest.Server, <-chan struct{}) {
	t.Helper()
	connected := make(chan struct{})
	handlerDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		close(connected)
		<-r.Context().Done()
	}))
	req, err := http.NewRequestWithContext(sessionCtx, http.MethodGet, srv.URL+"/events", nil)
	if err != nil {
		srv.Close()
		t.Fatalf("new SSE request: %v", err)
	}
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		resp, err := srv.Client().Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		buf := make([]byte, 1)
		for {
			if _, err := resp.Body.Read(buf); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		select {
		case <-clientDone:
		case <-time.After(2 * time.Second):
		}
	})
	select {
	case <-connected:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE connection")
	}
	return srv, handlerDone
}

func TestReadyToQuitCancelsSessionAndUnblocksServerShutdown(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	f := &fakeShell{}
	f.install(h.a)

	sessionCtx := h.a.sessionCtx
	srv, handlerDone := startSessionSSE(t, sessionCtx)

	if !h.a.readyToQuit() {
		t.Fatal("readyToQuit() = false with nothing pending")
	}
	if err := sessionCtx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("sessionCtx.Err() after readyToQuit() = %v, want context.Canceled", err)
	}
	select {
	case <-handlerDone:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("SSE handler did not exit after readyToQuit()")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := srv.Config.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("server Shutdown after readyToQuit() failed in %v: %v", time.Since(start), err)
	}
}

func TestFinishQuitCancelsSessionAfterFlush(t *testing.T) {
	setQuitWait(t, time.Hour) // Only write completion may trigger finishQuit.
	h, f := turnedPage(t, "quit")
	h.fake.SetWriteDelay(40 * time.Millisecond)

	sessionCtx := h.a.sessionCtx
	srv, handlerDone := startSessionSSE(t, sessionCtx)

	if h.a.readyToQuit() {
		t.Fatal("readyToQuit() = true while a progress write is still pending")
	}
	if err := sessionCtx.Err(); err != nil {
		t.Fatalf("sessionCtx canceled prematurely during quitFlushing: %v", err)
	}

	h.until("quit after write flush", func() bool { return f.quits == 1 })
	if !h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") {
		t.Fatal("pending progress write did not complete before finishQuit")
	}
	if err := sessionCtx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("sessionCtx.Err() after finishQuit() = %v, want context.Canceled", err)
	}
	select {
	case <-handlerDone:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("SSE handler did not exit after finishQuit()")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := srv.Config.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("server Shutdown after finishQuit() failed in %v: %v", time.Since(start), err)
	}
}

// Quitting right after a batch change must not cut its request off.
func TestQuitWaitsForLibraryAndWorkWrites(t *testing.T) {
	setQuitWait(t, time.Hour) // Only write completion may trigger finishQuit.
	open := func(t *testing.T) (*harness, *fakeShell) {
		h := newHarness(t, "NONE", nil, "")
		f := &fakeShell{}
		f.install(h.a)
		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && !h.a.libraryStale })
		return h, f
	}
	t.Run("library", func(t *testing.T) {
		h, f := open(t)
		h.fake.SetWriteDelay(40 * time.Millisecond)
		act(func() { h.a.markLibrary([]int{1, 2, 3}, true) })()
		if h.a.readyToQuit() {
			t.Fatal("quit without waiting for the library write")
		}
		h.until("quit after the write", func() bool { return f.quits == 1 })
		if !h.fake.ChapterState(apitest.ChapterID(3, 1)).Read {
			t.Fatal("the write did not reach the server before quitting")
		}
	})
	t.Run("work", func(t *testing.T) {
		h, f := open(t)
		works := newMemWorks(h.a.conn)
		works.gate = make(chan struct{})
		h.a.conn = works
		act(func() { h.a.openDetailFrom(h.a.mangaByID(1), sectionLib) })()
		h.until("work membership", func() bool {
			d := h.a.detail
			return d != nil && !d.loading && d.work != nil && d.work.checked && !d.work.loading
		})
		act(func() { h.a.linkWorkCandidate(h.a.detail, h.a.mangaByID(2), true) })()
		if h.a.readyToQuit() {
			t.Fatal("quit without waiting for the link")
		}
		close(works.gate)
		h.until("quit after the link", func() bool { return f.quits == 1 })
		if _, n := works.only(); n != 1 {
			t.Fatal("the link was dropped by quitting")
		}
	})
}

func TestShutdownAfterRunCancelsSessionBeforeStopLocal(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// Switch sessions once so shutdownAfterRun must cancel the latest session, not the initial one.
	h.a.resetSession()

	sessionCtx := h.a.sessionCtx
	srv, handlerDone := startSessionSSE(t, sessionCtx)

	// Simulate an exit path that bypassed readyToQuit/finishQuit.
	shutdownAfterRun(h.a, nil)

	if err := sessionCtx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("sessionCtx.Err() after shutdownAfterRun() = %v, want context.Canceled", err)
	}
	select {
	case <-handlerDone:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("SSE handler did not exit after shutdownAfterRun()")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := srv.Config.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("server Shutdown after shutdownAfterRun() failed in %v: %v", time.Since(start), err)
	}
}

func TestStopSessionIdempotentAndConcurrentSafe(t *testing.T) {
	// Nil receiver and uninitialized app with nil stop must not panic.
	var nilApp *app
	nilApp.stopSession()
	(&app{}).stopSession()
	shutdownAfterRun(nil, nil)

	a := newApp(&config{}, nil, func(fn func()) { fn() })
	sessionCtx := a.sessionCtx

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.stopSession()
		}()
	}
	wg.Wait()

	if err := sessionCtx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("sessionCtx.Err() after concurrent stopSession() = %v, want context.Canceled", err)
	}
	// Calling again after already stopped must remain a safe no-op.
	a.stopSession()
}
