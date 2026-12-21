package app

import (
	"testing"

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

func TestWindowsDesktopShortcutsAndGuards(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	full := false
	h.a.shell.fullScreen = func() bool { return full }
	h.a.shell.setFullScreen = func(v bool) { full = v }

	// On connect screen, Ctrl+, must do nothing.
	h.tt.Frame()
	h.tt.Key(ui.Ctrl, ui.KeyComma)
	h.tt.Frame()
	if h.a.screen != screenConnect {
		t.Fatalf("Ctrl+, on connect screen changed screen to %v", h.a.screen)
	}

	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	// F11 in main UI toggles window fullscreen and hides custom window buttons.
	h.tt.Key(0, ui.KeyF11)
	h.tt.Frame()
	if !full {
		t.Fatal("F11 did not enter fullscreen on Windows")
	}
	if h.tt.HasText(zh.ChromeClose()) {
		t.Error("Custom close button remained visible after F11 fullscreen")
	}

	// Opening and exiting the reader preserves F11 window fullscreen.
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })

	// Ctrl+, in reader opens reader settings panel.
	h.tt.Key(ui.Ctrl, ui.KeyComma)
	h.tt.Frame()
	if h.a.reader.pop != popSettings {
		t.Fatalf("Ctrl+, in reader did not open settings panel: pop=%v", h.a.reader.pop)
	}

	// Dismiss panel and exit reader; F11 fullscreen must remain active.
	act(func() { h.a.reader.pop = popNone })()
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	if !full {
		t.Fatal("Exiting the reader cleared F11 window fullscreen")
	}

	// F11 again exits fullscreen.
	h.tt.Key(0, ui.KeyF11)
	h.tt.Frame()
	if full {
		t.Fatal("Second F11 did not exit fullscreen")
	}

	// Close prompt modal guards both F11 and Ctrl+,.
	act(func() { h.a.closeAsk = &closeAsk{open: true, pick: "tray"} })()
	h.tt.Frame()
	h.tt.Key(0, ui.KeyF11)
	h.tt.Key(ui.Ctrl, ui.KeyComma)
	h.tt.Frame()
	if full || h.a.section == sectionSettings {
		t.Fatalf("Close prompt did not block shortcuts: full=%v section=%q", full, h.a.section)
	}
	act(func() { h.a.closeAsk = nil })()
	h.tt.Frame()

	// Context menu guards both F11 and Ctrl+,.
	act(func() { h.a.menu = &popMenu{label: "test"} })()
	h.tt.Frame()
	h.tt.Key(0, ui.KeyF11)
	h.tt.Key(ui.Ctrl, ui.KeyComma)
	h.tt.Frame()
	if full || h.a.section == sectionSettings {
		t.Fatalf("Open menu did not block shortcuts: full=%v section=%q", full, h.a.section)
	}
	act(func() { h.a.menu = nil })()
	h.tt.Frame()

	// Ctrl+, in main UI opens settings.
	h.tt.Key(ui.Ctrl, ui.KeyComma)
	h.tt.Frame()
	if h.a.section != sectionSettings {
		t.Fatalf("Ctrl+, in main UI did not open settings: section=%q", h.a.section)
	}

	// On macOS, F11 and Ctrl+, must not trigger the Windows shortcut handlers.
	act(func() { h.a.goTo(sectionLib) })()
	onMac(h)
	h.tt.Key(0, ui.KeyF11)
	h.tt.Key(ui.Ctrl, ui.KeyComma)
	h.tt.Frame()
	if full || h.a.section == sectionSettings {
		t.Fatalf("macOS should not trigger Windows F11/Ctrl+, shortcuts: full=%v section=%q", full, h.a.section)
	}
}
