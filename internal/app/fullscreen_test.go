package app

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestFullScreenNativeSyncAndOwnership(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	full := false
	h.a.shell.fullScreen = func() bool { return full }
	h.a.shell.setFullScreen = func(v bool) { full = v }
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	onMac(h)

	nativeEnter := func() {
		full = true
		touch()
	}
	nativeLeave := func() {
		full = false
		act(h.a.onLeaveFullScreen)()
	}

	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.click(zh.ReaderSettings())
	h.until("reader settings panel", func() bool { return h.tt.HasText(zh.ReaderFullScreen()) })

	// Native fullscreen enter must sync the reader panel button to "Exit full screen".
	nativeEnter()
	h.tt.Frame()
	if !h.tt.HasText(zh.ReaderExitFullScreen()) {
		t.Fatalf("Reader panel button did not switch to %q after native fullscreen enter", zh.ReaderExitFullScreen())
	}

	// Dismiss settings panel, then exit reader: native fullscreen must remain active.
	act(func() { h.a.reader.pop = popNone })()
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	if !full {
		t.Fatal("Exiting the reader left fullscreen that was entered natively")
	}

	// Re-enter reader while natively fullscreen, leave via F, enter via F, then leave natively and re-enter natively.
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader reopened", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if full {
		t.Fatal("F did not exit native fullscreen")
	}
	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if !full {
		t.Fatal("F did not enter fullscreen")
	}
	nativeLeave()
	h.tt.Frame()
	nativeEnter()
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details after native cycle", func() bool { return h.a.screen == screenMain })
	if !full {
		t.Fatal("Stale reader fullscreen ownership exited a later native fullscreen session")
	}
}

func TestFullScreenHidesWindowsChrome(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	full := false
	h.a.shell.fullScreen = func() bool { return full }
	h.a.shell.setFullScreen = func(v bool) { full = v }
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	chromeLabels := []string{zh.ChromeMinimize(), zh.ChromeMaximize(), zh.ChromeClose()}
	for _, label := range chromeLabels {
		if !h.tt.HasText(label) {
			t.Fatalf("Expected window control %q before fullscreen", label)
		}
	}

	// Entering fullscreen on Windows hides custom window control buttons.
	full = true
	touch()
	h.tt.Frame()
	for _, label := range chromeLabels {
		if h.tt.HasText(label) {
			t.Errorf("Window control %q was still visible in fullscreen", label)
		}
	}

	// Open the reader while fullscreen: neither loading chrome nor toolbar should draw window buttons.
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.tt.Frame()
	for _, label := range chromeLabels {
		if h.tt.HasText(label) {
			t.Errorf("Reader toolbar drew %q in fullscreen", label)
		}
	}

	// Leaving fullscreen restores custom window controls immediately.
	full = false
	touch()
	h.tt.Frame()
	for _, label := range chromeLabels {
		if !h.tt.HasText(label) {
			t.Errorf("Window control %q did not return after leaving fullscreen", label)
		}
	}
}

func TestFullScreenFloatIslandReclaimsCapsRoom(t *testing.T) {
	if macUI {
		t.Skip("Windows custom window controls inset test")
	}
	const winW = float32(1100)
	full := false
	a := &app{
		cfg:          &config{},
		nsfwRevealed: true,
		shell: shell{
			fullScreen: func() bool { return full },
		},
	}

	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.floatIsland("static-island", true, func() {
				ui.Box().Label("static-fill").Style(style.Width(winW), style.Shrink(1), style.MinWidth(0), style.Height(barBtn))
			})
			a.floatIslandLive("live-island", func() bool { return true }, func() {
				ui.Box().Label("live-fill").Style(style.Width(winW), style.Shrink(1), style.MinWidth(0), style.Height(barBtn))
			})
		})
	}, winW, 720)
	defer tt.Close()
	setPrefs(tt, ui.Preferences{ReduceMotion: true})
	tt.Frame()

	wantNormalRight := winW - capsRoom() - (barPad - 1)
	wantFullRight := winW - 14 - (barPad - 1)
	check := func(phase string, want float32) {
		t.Helper()
		for _, label := range []string{"static-fill", "live-fill"} {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("%s: could not find %q", phase, label)
			}
			got := r.X + r.W
			if math.Abs(float64(got-want)) > 2 {
				t.Errorf("%s: %s right edge = %.1f, want %.1f (±2)", phase, label, got, want)
			}
		}
	}

	check("windowed", wantNormalRight)

	full = true
	touch()
	tt.Frame()
	check("fullscreen", wantFullRight)

	full = false
	touch()
	tt.Frame()
	check("restored", wantNormalRight)
}

func TestQuitLeavesReaderFullScreen(t *testing.T) {
	t.Run("immediate quit", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 3
		h.a.cfg.Reading = "ltr"
		full := false
		var calls []bool
		h.a.shell.fullScreen = func() bool { return full }
		h.a.shell.setFullScreen = func(v bool) {
			full = v
			calls = append(calls, v)
		}
		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })

		h.tt.Key(0, ui.KeyF)
		h.tt.Frame()
		if !full || !h.a.readerEnteredFull {
			t.Fatalf("after F: full=%v readerEnteredFull=%v, want true/true", full, h.a.readerEnteredFull)
		}

		if !h.a.readyToQuit() {
			t.Fatal("readyToQuit() did not allow immediate quit when nothing was pending")
		}
		if full {
			t.Fatal("readyToQuit() left reader fullscreen active on immediate quit")
		}
		if h.a.readerEnteredFull {
			t.Fatal("readyToQuit() did not clear readerEnteredFull on immediate quit")
		}
		if !slices.Equal(calls, []bool{true, false}) {
			t.Fatalf("setFullScreen calls = %v, want [true false]", calls)
		}
	})

	t.Run("quitFlushing with pending write", func(t *testing.T) {
		setQuitWait(t, time.Hour)
		h, f := turnedPage(t, "quit")
		h.fake.SetWriteDelay(200 * time.Millisecond)
		full := false
		var events []string
		h.a.shell.fullScreen = func() bool { return full }
		h.a.shell.setFullScreen = func(v bool) {
			full = v
			if v {
				events = append(events, "setFullScreen:true")
			} else {
				events = append(events, "setFullScreen:false")
			}
		}
		origHide := h.a.shell.hide
		h.a.shell.hide = func() {
			events = append(events, "hide")
			origHide()
		}

		h.tt.Key(0, ui.KeyF)
		h.tt.Frame()
		if !full || !h.a.readerEnteredFull {
			t.Fatalf("after F: full=%v readerEnteredFull=%v, want true/true", full, h.a.readerEnteredFull)
		}

		if h.a.readyToQuit() {
			t.Fatal("readyToQuit() allowed immediate quit with a pending write")
		}
		if h.a.quitting != quitFlushing {
			t.Fatalf("quitting = %v, want quitFlushing", h.a.quitting)
		}
		if full {
			t.Fatal("readyToQuit() left reader fullscreen active when entering quitFlushing")
		}
		if h.a.readerEnteredFull {
			t.Fatal("readyToQuit() did not clear readerEnteredFull when entering quitFlushing")
		}
		if !slices.Equal(events, []string{"setFullScreen:true", "setFullScreen:false", "hide"}) {
			t.Fatalf("quitFlushing event order = %v, want [setFullScreen:true setFullScreen:false hide]", events)
		}
		h.until("quit after write", func() bool { return f.quits > 0 })
	})
}

func TestQuitPreservesMacNativeFullScreen(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	full := false
	setCalls := 0
	h.a.shell.fullScreen = func() bool { return full }
	h.a.shell.setFullScreen = func(v bool) {
		full = v
		setCalls++
	}
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	onMac(h)

	// Simulate native macOS green-button fullscreen (readerEnteredFull stays false).
	full = true
	touch()
	h.tt.Frame()

	if !h.a.readyToQuit() {
		t.Fatal("readyToQuit() did not allow immediate quit when nothing was pending")
	}
	if !full || setCalls != 0 {
		t.Fatalf("readyToQuit() exited native macOS fullscreen: full=%v setCalls=%d", full, setCalls)
	}
}

func TestTrayCloseLeavesReaderFullScreenOffMac(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	h.a.cfg.OnClose = "tray"
	full := false
	var events []string
	h.a.shell.fullScreen = func() bool { return full }
	h.a.shell.setFullScreen = func(v bool) {
		full = v
		if v {
			events = append(events, "setFullScreen:true")
		} else {
			events = append(events, "setFullScreen:false")
		}
	}
	h.a.shell.hide = func() {
		events = append(events, "hide")
	}
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })

	h.tt.Key(0, ui.KeyF)
	h.tt.Frame()
	if !full || !h.a.readerEnteredFull {
		t.Fatalf("after F: full=%v readerEnteredFull=%v, want true/true", full, h.a.readerEnteredFull)
	}

	if h.a.allowClose() {
		t.Fatal("allowClose() closed the window instead of hiding to tray")
	}
	if full {
		t.Fatal("allowClose() hid to tray while still in reader fullscreen")
	}
	if h.a.readerEnteredFull {
		t.Fatal("allowClose() did not clear readerEnteredFull before hiding to tray")
	}
	if !slices.Equal(events, []string{"setFullScreen:true", "setFullScreen:false", "hide"}) {
		t.Fatalf("tray hide event order = %v, want [setFullScreen:true setFullScreen:false hide]", events)
	}
}

func TestF11ExitsFullScreenAcrossScreensOffMac(t *testing.T) {
	chromeLabels := []string{zh.ChromeMinimize(), zh.ChromeMaximize(), zh.ChromeClose()}
	assertChromeHidden := func(t *testing.T, h *harness, screenName string) {
		t.Helper()
		for _, label := range chromeLabels {
			if h.tt.HasText(label) {
				t.Fatalf("%s: window control %q was still visible in fullscreen", screenName, label)
			}
		}
		if h.tt.DragRegionAt(ui.Point{X: 300, Y: 10}) {
			t.Fatalf("%s: dragStrip was still active in fullscreen", screenName)
		}
	}
	assertChromeVisible := func(t *testing.T, h *harness, screenName string) {
		t.Helper()
		for _, label := range chromeLabels {
			if !h.tt.HasText(label) {
				t.Fatalf("%s: window control %q did not return after F11", screenName, label)
			}
		}
		if !h.tt.DragRegionAt(ui.Point{X: 300, Y: 10}) {
			t.Fatalf("%s: dragStrip did not return after F11", screenName)
		}
	}

	t.Run("screenLogin", func(t *testing.T) {
		h := newHarness(t, "UI_LOGIN", nil, "")
		full := false
		setCalls := 0
		h.a.shell.fullScreen = func() bool { return full }
		h.a.shell.setFullScreen = func(v bool) {
			full = v
			setCalls++
		}
		h.connect()
		h.until("sign-in screen", func() bool { return h.a.screen == screenLogin })
		full = true
		h.a.readerEnteredFull = true
		touch()
		h.tt.Frame()
		assertChromeHidden(t, h, "screenLogin")

		h.tt.Key(0, ui.KeyF11)
		h.tt.Frame()
		if full || h.a.readerEnteredFull || setCalls != 1 {
			t.Fatalf("after F11 on screenLogin: full=%v readerEnteredFull=%v setCalls=%d", full, h.a.readerEnteredFull, setCalls)
		}
		assertChromeVisible(t, h, "screenLogin")

		// Pressing F11 while already windowed must be a no-op.
		h.tt.Key(0, ui.KeyF11)
		h.tt.Frame()
		if full || setCalls != 1 {
			t.Fatalf("second F11 on windowed screenLogin changed state: full=%v setCalls=%d", full, setCalls)
		}
	})

	t.Run("screenOffline", func(t *testing.T) {
		h, id := offlineHarness(t)
		h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
		full := false
		setCalls := 0
		h.a.shell.fullScreen = func() bool { return full }
		h.a.shell.setFullScreen = func(v bool) {
			full = v
			setCalls++
		}

		h.down.Store(true)
		act(func() { h.a.connect() })()
		h.until("offline shelf", func() bool { return h.a.screen == screenOffline && h.tt.HasText(zh.OfflineShelfTitle()) })
		full = true
		h.a.readerEnteredFull = true
		touch()
		h.tt.Frame()
		assertChromeHidden(t, h, "screenOffline")

		h.tt.Key(0, ui.KeyF11)
		h.tt.Frame()
		if full || h.a.readerEnteredFull || setCalls != 1 {
			t.Fatalf("after F11 on screenOffline: full=%v readerEnteredFull=%v setCalls=%d", full, h.a.readerEnteredFull, setCalls)
		}
		assertChromeVisible(t, h, "screenOffline")
	})

	t.Run("screenMain", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		full := false
		setCalls := 0
		h.a.shell.fullScreen = func() bool { return full }
		h.a.shell.setFullScreen = func(v bool) {
			full = v
			setCalls++
		}
		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
		full = true
		h.a.readerEnteredFull = true
		touch()
		h.tt.Frame()
		assertChromeHidden(t, h, "screenMain")

		h.tt.Key(0, ui.KeyF11)
		h.tt.Frame()
		if full || h.a.readerEnteredFull || setCalls != 1 {
			t.Fatalf("after F11 on screenMain: full=%v readerEnteredFull=%v setCalls=%d", full, h.a.readerEnteredFull, setCalls)
		}
		assertChromeVisible(t, h, "screenMain")
	})

	t.Run("macOS ignores F11", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		full := true
		setCalls := 0
		h.a.shell.fullScreen = func() bool { return full }
		h.a.shell.setFullScreen = func(v bool) {
			full = v
			setCalls++
		}
		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
		onMac(h)

		h.tt.Key(0, ui.KeyF11)
		h.tt.Frame()
		if !full || setCalls != 0 {
			t.Fatalf("F11 unexpectedly exited fullscreen on macOS: full=%v setCalls=%d", full, setCalls)
		}
	})
}

type fakeStartupFullScreenWindow struct {
	fullScreen bool
	events     []string
}

func (f *fakeStartupFullScreenWindow) IsFullScreen() bool { return f.fullScreen }

func (f *fakeStartupFullScreenWindow) SetFullScreen(v bool) {
	f.fullScreen = v
	if v {
		f.events = append(f.events, "setFullScreen:true")
	} else {
		f.events = append(f.events, "setFullScreen:false")
	}
}

func (f *fakeStartupFullScreenWindow) Show() {
	f.events = append(f.events, "show")
}

func TestSanitizeWindowsStartupFullScreen(t *testing.T) {
	t.Run("normal launch exits residual fullscreen and shows window", func(t *testing.T) {
		w := &fakeStartupFullScreenWindow{fullScreen: true}
		if !sanitizeWindowsStartupFullScreen(w, false) {
			t.Fatal("expected sanitizeWindowsStartupFullScreen to recover fullscreen window")
		}
		if w.fullScreen {
			t.Fatal("window remained fullscreen after sanitization")
		}
		if !slices.Equal(w.events, []string{"setFullScreen:false", "show"}) {
			t.Fatalf("events = %v, want [setFullScreen:false show]", w.events)
		}
	})

	t.Run("openedAtLogin exits residual fullscreen without showing window", func(t *testing.T) {
		w := &fakeStartupFullScreenWindow{fullScreen: true}
		if !sanitizeWindowsStartupFullScreen(w, true) {
			t.Fatal("expected sanitizeWindowsStartupFullScreen to recover fullscreen window")
		}
		if w.fullScreen {
			t.Fatal("window remained fullscreen after sanitization")
		}
		if !slices.Equal(w.events, []string{"setFullScreen:false"}) {
			t.Fatalf("events = %v, want [setFullScreen:false]", w.events)
		}
	})

	t.Run("windowed launch is a no-op", func(t *testing.T) {
		w := &fakeStartupFullScreenWindow{fullScreen: false}
		if sanitizeWindowsStartupFullScreen(w, false) {
			t.Fatal("expected no-op for windowed launch")
		}
		if len(w.events) != 0 {
			t.Fatalf("unexpected events for windowed launch: %v", w.events)
		}
	})

	t.Run("nil window does not panic", func(t *testing.T) {
		if sanitizeWindowsStartupFullScreen(nil, false) {
			t.Fatal("expected false for nil window")
		}
	})
}
