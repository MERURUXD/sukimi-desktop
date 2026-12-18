package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type fakeShell struct {
	hidden, quits int
	atLogin       bool
	sets          []bool
	setErr        error
}

func (f *fakeShell) install(a *app) {
	a.shell = shell{
		show:        func() {},
		hide:        func() { f.hidden++ },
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
