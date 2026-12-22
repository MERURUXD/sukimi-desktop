package app

import (
	"math"
	"testing"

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
