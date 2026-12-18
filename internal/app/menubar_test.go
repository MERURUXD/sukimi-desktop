package app

import (
	"bytes"
	"image/png"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

// menuBarTester creates a second Tester for the menu-bar panel; both windows read the same app, as in production.
func menuBarTester(h *harness) (*ui.Tester, *int) {
	closed := new(int)
	tt := ui.NewTesterWith(func() { h.a.menuBarView(func() { *closed++ }) }, mbW, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
		Now:         h.fake.Now,
	})
	h.t.Cleanup(tt.Close)
	return tt, closed
}

func barUntil(h *harness, bar *ui.Tester, what string, cond func() bool) {
	h.t.Helper()
	h.until(what, func() bool {
		bar.Frame()
		return cond()
	})
}

func TestMenuBarContinuesReadingWithoutHome(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	bar, closed := menuBarTester(h)
	act(h.a.mbOpened)()
	barUntil(h, bar, "panel shows recent reading and downloads", func() bool {
		return bar.HasText("虚构作品 1") && bar.HasText(zh.MenuBarDownloading(5))
	})
	if !bar.HasText(serverHost(zh, h.a.server)) {
		t.Errorf("Status row does not show the server: %q", bar.Texts())
	}
	if err := bar.Click("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	if *closed != 1 {
		t.Errorf("Clicking the title did not close the panel: %d", *closed)
	}
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
}

func TestMenuBarRowsRouteThroughLinks(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	bar, closed := menuBarTester(h)
	act(h.a.mbOpened)()
	barUntil(h, bar, "download row", func() bool { return bar.HasText(zh.MenuBarDownloading(5)) })
	if err := bar.Click(zh.MenuBarDownloading(5)); err != nil {
		t.Fatal(err)
	}
	h.until("Downloads page", func() bool { return h.a.section == sectionDownload })
	if err := bar.Click(zh.NavSettings()); err != nil {
		t.Fatal(err)
	}
	h.until("Settings page", func() bool { return h.a.section == sectionSettings })
	if *closed != 2 {
		t.Errorf("Each entry should close the panel when clicked: %d", *closed)
	}
}

func TestMenuBarSignedOut(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	bar, closed := menuBarTester(h)
	act(h.a.mbOpened)()
	barUntil(h, bar, "signed-out state", func() bool { return bar.HasText(zh.MenuBarSignedOut()) && bar.HasText(zh.MenuBarNoReads()) })
	if bar.HasText(zh.UpdatesCheck()) {
		t.Error("Checking for updates should be unavailable while disconnected")
	}
	if err := bar.Click(zh.NavSettings()); err != nil {
		t.Fatal(err)
	}
	if *closed != 1 || h.a.pendingLink == nil || h.a.pendingLink.kind != deepSettings {
		t.Fatalf("Opening settings should queue until the main view is available: closed=%d pending=%+v", *closed, h.a.pendingLink)
	}
	h.connect()
	h.until("settings opened after connecting", func() bool { return h.a.screen == screenMain && h.a.section == sectionSettings })
}

// A window closed to the background slows queue polling. An open panel is visible to the user, so use the active interval.
func TestDownloadsPollFastWhileMenuBarOpen(t *testing.T) {
	a := &app{windowAway: true, section: sectionHome}
	q := &downloads{loaded: true, queue: []download{{chapter: 1, state: backend.DownloadQueued}}}
	if !a.downloadsSlow(q) {
		t.Fatal("Polling should slow down while the window is in the background")
	}
	a.mbOpen = true
	if a.downloadsSlow(q) {
		t.Error("Use the active polling interval when the menu panel is open and downloads are queued")
	}
}

func TestMenuBarIconDotFollowsDownloader(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	var got []bool
	h.a.shell.menuBarBusy = func(busy bool) { got = append(got, busy) }
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	act(func() { h.a.openDownloads() })()
	h.until("in-progress download indicator", func() bool { return slices.Equal(got, []bool{true}) })
	act(func() { h.a.downloads.running = false })()
	h.until("dot removed after stopping the downloader", func() bool { return slices.Equal(got, []bool{true, false}) })
}

func TestMenuBarIconSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	var shown []bool
	h.a.shell.showMenuBar = func(v bool) { shown = append(shown, v) }
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabGeneral())
	h.clickSettingControl(zh.SettingsMenuBarIcon())
	if !slices.Equal(shown, []bool{false}) || h.a.cfg.MenuBarIcon != "off" {
		t.Fatalf("After turning off the switch: setting %v, config %q", shown, h.a.cfg.MenuBarIcon)
	}
	// When the user Command-drags it back and the system reports visibility, update the saved setting without reapplying the same state.
	act(func() { h.a.setMenuBarIcon(true) })()
	act(func() { h.a.setMenuBarIcon(true) })()
	if !slices.Equal(shown, []bool{false, true}) || !h.a.cfg.menuBarIcon() {
		t.Errorf("After reporting visibility: setting %v, config %q", shown, h.a.cfg.MenuBarIcon)
	}
}

func TestMenuBarBusyIconKeepsTemplateSize(t *testing.T) {
	src, err := png.DecodeConfig(bytes.NewReader(menuBarIcon(false)))
	if err != nil {
		t.Fatal(err)
	}
	busy, err := png.DecodeConfig(bytes.NewReader(menuBarIcon(true)))
	if err != nil {
		t.Fatal(err)
	}
	if busy.Width != src.Width || busy.Height != src.Height || bytes.Equal(menuBarIcon(true), menuBarIcon(false)) {
		t.Errorf("Download-in-progress icon is %dx%d, original is %dx%d", busy.Width, busy.Height, src.Width, src.Height)
	}
}

func TestShortcutsListRecentReads(t *testing.T) {
	h := homeHarness(t)
	var got []shortcut
	h.a.shell.setShortcuts = func(e []shortcut) { got = e }
	h.connect()
	h.until("recent reads in the Dock menu", func() bool { return len(got) > 0 && got[0].label == "虚构作品 1" })
	var labels []string
	for _, e := range got {
		labels = append(labels, e.label)
	}
	if n := len(labels); n < 4 || !slices.Equal(labels[n-4:], []string{"", zh.NavUpdates(), zh.NavDownloads(), zh.NavSettings()}) {
		t.Errorf("Dock menu: %q", labels)
	}
	act(func() { h.a.openLink(got[0].link) })()
	h.until("reader", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
}
