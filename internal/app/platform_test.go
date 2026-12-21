package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// UI tests default to custom window controls, tray behavior, and Ctrl shortcuts on every host. Enable the macOS layout in its specific tests.
func init() { macUI = false }

// lights describes the space taken by macOS traffic lights.
var lights = ui.TitleBar{Height: 68, Left: 87, Bottom: 41}

// onMac enables macOS layout conventions with traffic lights in the upper-left corner.
func onMac(h *harness) {
	setForTest(h.t, &macUI, true)
	h.tt.SetTitleBar(lights)
	// In 1.0, window controls read macUI at construction. After toggling it, touch to remove the custom pill.
	touch()
	h.tt.Frame()
}

func clearOfLights(t *testing.T, h *harness, label string) {
	t.Helper()
	r, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("could not find %q", label)
	}
	if r.X < lights.Left && r.Y < lights.Bottom {
		t.Errorf("%q at %+v overlaps the traffic lights", label, r)
	}
}

func TestMacChromeKeepsClearOfTrafficLights(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	onMac(h)
	for _, label := range []string{zh.ChromeMinimize(), zh.ChromeMaximize(), zh.ChromeClose()} {
		if h.tt.HasText(label) {
			t.Errorf("Custom %q was still drawn with traffic lights present", label)
		}
	}
	clearOfLights(t, h, zh.NavSearchAll())
	// Production menu actions are dispatched through act; calling them directly does not switch sections.
	act(h.a.openSettingsCommand)()
	h.tt.Frame()
	if h.a.section != sectionSettings {
		t.Fatalf("Settings… did not open the settings page: %q", h.a.section)
	}
	clearOfLights(t, h, zh.SettingsActionBack())
}

func TestMacReaderKeepsClearOfTrafficLights(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	onMac(h)
	clearOfLights(t, h, zh.ReaderBack())
	if h.tt.HasText(zh.ChromeClose()) {
		t.Error("The reader still drew a custom close button")
	}
	act(h.a.openSettingsCommand)()
	if h.a.screen != screenReader || h.a.reader.pop != popSettings {
		t.Errorf("Settings… in the reader should open reading settings: screen=%v pop=%v", h.a.screen, h.a.reader.pop)
	}

	// Command+wheel zoom.
	r := h.a.reader
	h.a.pagedScroll(ui.ScrollEvent{Mods: ui.Super, DY: -1, X: 500, Y: 400}, time.Time{})
	if r.zoom != 1.25 {
		t.Errorf("Command+scroll did not zoom in: %v", r.zoom)
	}
}

func TestMacWording(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	onMac(h)
	h.a.cfg.OnClose = ""
	if h.a.allowClose() {
		t.Fatal("Closing should prompt if no choice has been made yet")
	}
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText(zh.CloseMinimizeToTrayMac()) || h.tt.HasText(zh.CloseMinimizeToTray()) {
		t.Error("The close prompt did not use menu bar wording")
	}
}

// Issue #167: the first Component Lab sidebar row yields to traffic lights, and the title returns when fullscreen hides them.
func TestMacLabKeepsClearOfTrafficLights(t *testing.T) {
	setForTest(t, &macUI, true)
	lab := newLabState(func(fn func()) { act(fn)() })
	t.Cleanup(func() {
		lab.host.stop()
		setKitPrefsOverride(kitPrefsOverride{})
		setGlassReflectLab(nil)
	})
	lab.page = ""
	tt := ui.NewTester(lab.view, 1100, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.SetTitleBar(lights)
	tt.Frame()
	tt.Frame()
	toggle := func() ui.Rect {
		for _, label := range []string{zh.ThemeSwitchDark(), zh.ThemeSwitchLight()} {
			if r, ok := tt.Find(label); ok {
				return r
			}
		}
		t.Fatalf("Theme toggle not found: %q", tt.Texts())
		return ui.Rect{}
	}
	if r, ok := tt.Find("Sukimi Kit"); ok && r.X < lights.Left && r.Y < lights.Bottom {
		t.Errorf("The title at %+v overlaps the traffic lights", r)
	}
	// As in the main app, the control shares the traffic-lights row, offset by the glass's one-point transparent border.
	want := float32(trafficLights.Y + 7)
	if r := toggle(); max(r.Y+r.H/2-want, want-r.Y-r.H/2) > 1 {
		t.Errorf("Theme toggle midpoint was %v, want approximately %v", r.Y+r.H/2, want)
	}

	tt.SetTitleBar(ui.TitleBar{})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Sukimi Kit") {
		t.Errorf("The title did not return in full screen: %q", tt.Texts())
	}
}

func TestMacSettingsCommandBlockedOnReaderEndScreen(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	onMac(h)
	h.pageDown(len(h.a.reader.pages))
	h.until("completion screen", func() bool { return h.a.reader.end != nil })

	act(h.a.openSettingsCommand)()
	h.tt.Frame()
	if h.a.reader.pop != popNone {
		t.Fatalf("Settings… on the reader end screen should not open popSettings: pop=%v", h.a.reader.pop)
	}
	if !h.a.readerKeysFree(h.a.reader) {
		t.Fatal("readerKeysFree became false after Settings… on the reader end screen")
	}

	// Returning to the last page via PageUp must stay responsive and not reveal a hidden settings panel.
	h.tt.Key(0, ui.KeyPageUp)
	h.until("back to the last page", func() bool { return h.a.reader != nil && h.a.reader.end == nil })
	if h.a.reader.pop != popNone {
		t.Fatalf("Hidden settings popover appeared after leaving end screen: pop=%v", h.a.reader.pop)
	}

	// Entering the end screen again and pressing Escape must still exit the reader.
	h.pageDown(1)
	h.until("completion screen again", func() bool { return h.a.reader != nil && h.a.reader.end != nil })
	act(h.a.openSettingsCommand)()
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed from end screen", func() bool { return h.a.screen != screenReader })
}

func TestMacSettingsCommandBlockedInReaderLoadingAndCandidateModal(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	onMac(h)
	r := h.a.reader

	// 1. Pages not loaded yet (len(r.pages) == 0).
	savedPages := r.pages
	r.pages = nil
	act(h.a.openSettingsCommand)()
	if r.pop != popNone {
		t.Errorf("Settings… while reader pages are empty should be ignored: pop=%v", r.pop)
	}
	r.pages = savedPages

	// 2. Multi-source candidate modal (r.ask != nil).
	r.ask = &routeAsk{open: true}
	act(h.a.openSettingsCommand)()
	if r.pop != popNone {
		t.Errorf("Settings… while candidate sheet is open should be ignored: pop=%v", r.pop)
	}
	r.ask = nil

	// 3. Active reader transition (a.motion != nil).
	h.a.motion = &readerMotion{}
	act(h.a.openSettingsCommand)()
	if r.pop != popNone {
		t.Errorf("Settings… during reader motion should be ignored: pop=%v", r.pop)
	}
	h.a.motion = nil

	// 4. Active native file dialog (a.fileDialogs.busy()).
	if !h.a.fileDialogs.tryAcquire() {
		t.Fatal("failed to acquire file dialog gate")
	}
	act(h.a.openSettingsCommand)()
	if r.pop != popNone {
		t.Errorf("Settings… while native file dialog is busy should be ignored: pop=%v", r.pop)
	}
	h.a.fileDialogs.release()

	// Normal active reading state still opens reader settings.
	act(h.a.openSettingsCommand)()
	if r.pop != popSettings {
		t.Errorf("Settings… in normal reading state should open popSettings: pop=%v", r.pop)
	}
}

func TestMacSettingsCommandAndOpenLinkBlockedByCloseAskAndDetailModal(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	onMac(h)
	h.a.goTo(sectionLib)
	h.tt.Frame()

	shown := 0
	h.a.shell.show = func() { shown++ }

	// 1. Open closeAsk prompt; both Settings… and openLink must keep section unchanged and preserve closeAsk,
	// while openLink still brings the window forward.
	h.a.cfg.OnClose = ""
	if h.a.allowClose() {
		t.Fatal("Closing should prompt if no choice has been made yet")
	}
	h.tt.Frame()
	h.tt.Frame()

	act(h.a.openSettingsCommand)()
	h.tt.Frame()
	if h.a.section != sectionLib {
		t.Fatalf("Settings… bypassed closeAsk and switched section to %q", h.a.section)
	}
	if h.a.closeAsk == nil {
		t.Fatal("closeAsk was unexpectedly cleared")
	}

	act(func() { h.a.openLink(deepLink{kind: deepSettings, back: sectionHome}) })()
	h.tt.Frame()
	if shown == 0 {
		t.Error("openLink should still bring the window forward while a modal is active")
	}
	if h.a.section != sectionLib {
		t.Fatalf("openLink bypassed closeAsk and switched section to %q", h.a.section)
	}
	if h.a.closeAsk == nil {
		t.Fatal("closeAsk was unexpectedly cleared by openLink")
	}

	// Dismiss closeAsk.
	act(func() { h.a.closeAsk.open = false })()
	h.tt.Frame()
	h.tt.Frame()
	if h.a.closeAsk != nil {
		t.Fatal("closeAsk did not close")
	}

	// 2. Open work detail and open a detail modal (d.sheet = true).
	h.click("虚构作品 1")
	h.until("detail", func() bool { return h.a.shownDetail() != nil })
	d := h.a.shownDetail()
	act(func() { d.sheet = true })()
	h.tt.Frame()
	h.tt.Frame()

	act(h.a.openSettingsCommand)()
	h.tt.Frame()
	if h.a.section != sectionLib || h.a.shownDetail() == nil || !d.sheet {
		t.Fatalf("Settings… bypassed detail modal: section=%q detail=%v sheet=%v", h.a.section, h.a.shownDetail() != nil, d.sheet)
	}

	act(func() { h.a.openLink(deepLink{kind: deepSettings, back: sectionHome}) })()
	h.tt.Frame()
	if h.a.section != sectionLib || h.a.shownDetail() == nil || !d.sheet {
		t.Fatalf("openLink bypassed detail modal: section=%q detail=%v sheet=%v", h.a.section, h.a.shownDetail() != nil, d.sheet)
	}

	// Closing the detail modal restores normal Settings… navigation.
	act(func() { d.sheet = false })()
	h.tt.Frame()
	h.tt.Frame()

	// Focusing a regular text input must not block Settings… (modal tracking is independent of Touch Bar barBlockers).
	h.a.closeDetail()
	h.tt.Frame()
	if h.a.shelfSearch.Valid() {
		h.a.shelfSearch.Focus()
		h.tt.Frame()
	}

	// An active native file dialog blocks both Settings… and openLink.
	if !h.a.fileDialogs.tryAcquire() {
		t.Fatal("failed to acquire file dialog gate")
	}
	act(h.a.openSettingsCommand)()
	h.tt.Frame()
	if h.a.section != sectionLib {
		t.Fatalf("Settings… bypassed native file dialog and switched section to %q", h.a.section)
	}
	act(func() { h.a.openLink(deepLink{kind: deepSettings, back: sectionHome}) })()
	h.tt.Frame()
	if h.a.section != sectionLib {
		t.Fatalf("openLink bypassed native file dialog and switched section to %q", h.a.section)
	}
	h.a.fileDialogs.release()

	act(h.a.openSettingsCommand)()
	h.tt.Frame()
	if h.a.section != sectionSettings {
		t.Fatalf("Settings… did not recover after closing modal and file dialog: section=%q", h.a.section)
	}
}

func TestWheelZoomModsAndMomentum(t *testing.T) {
	cases := []struct {
		name      string
		mac       bool
		wantMask  ui.Modifiers
		zoomMods  []ui.Modifiers
		otherMods []ui.Modifiers
		extraMods []ui.Modifiers
	}{
		{
			name:     "macOS",
			mac:      true,
			wantMask: ui.Super | ui.Ctrl,
			zoomMods: []ui.Modifiers{ui.Super, ui.Ctrl},
			extraMods: []ui.Modifiers{
				ui.Super | ui.Shift,
				ui.Super | ui.Alt,
				ui.Ctrl | ui.Shift,
				ui.Ctrl | ui.Alt,
				ui.Super | ui.Ctrl,
			},
		},
		{
			name:      "non-macOS",
			mac:       false,
			wantMask:  ui.Ctrl,
			zoomMods:  []ui.Modifiers{ui.Ctrl},
			otherMods: []ui.Modifiers{ui.Super},
			extraMods: []ui.Modifiers{ui.Ctrl | ui.Shift, ui.Ctrl | ui.Alt, ui.Ctrl | ui.Super},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			if tc.mac {
				onMac(h)
			} else {
				setForTest(t, &macUI, false)
			}
			if got := zoomMods(); got != tc.wantMask {
				t.Fatalf("zoomMods() = %v, want %v", got, tc.wantMask)
			}

			r := h.a.reader
			// Each exact platform zoom modifier zooms in paged mode and consumes momentum without zooming or turning pages.
			for _, mod := range tc.zoomMods {
				r.zoom = 1
				if !h.a.pagedScroll(ui.ScrollEvent{Mods: mod, DY: -1, X: 500, Y: 400}, time.Time{}) {
					t.Fatalf("pagedScroll did not consume exact zoom modifier %v", mod)
				}
				if r.zoom != 1.25 {
					t.Fatalf("pagedScroll with %v zoom = %v, want 1.25", mod, r.zoom)
				}

				for _, dy := range []float32{-1, 1} {
					r.zoom = 1
					indexBefore := r.index
					if !h.a.pagedScroll(ui.ScrollEvent{Mods: mod, DY: dy, X: 500, Y: 400, Momentum: true}, time.Time{}) {
						t.Errorf("pagedScroll did not consume momentum event (mod=%v DY=%v)", mod, dy)
					}
					if r.zoom != 1 || r.index != indexBefore {
						t.Errorf("pagedScroll momentum (mod=%v DY=%v) changed state: zoom=%v index=%d (want zoom=1 index=%d)", mod, dy, r.zoom, r.index, indexBefore)
					}
				}
			}

			// Zoom modifier combined with extra modifiers must be consumed without zooming or turning pages.
			for _, mods := range tc.extraMods {
				for _, dy := range []float32{-1, 1} {
					r.zoom = 1
					indexBefore := r.index
					if !h.a.pagedScroll(ui.ScrollEvent{Mods: mods, DY: dy, X: 500, Y: 400}, time.Time{}) {
						t.Errorf("pagedScroll did not consume extra-modifier event (mods=%v DY=%v)", mods, dy)
					}
					if r.zoom != 1 || r.index != indexBefore {
						t.Errorf("pagedScroll with extra mods %v (DY=%v) changed state: zoom=%v index=%d (want zoom=1 index=%d)", mods, dy, r.zoom, r.index, indexBefore)
					}
				}
			}

			// Non-zoom platform modifier must not zoom.
			for _, mods := range tc.otherMods {
				r.zoom = 1
				h.a.pagedScroll(ui.ScrollEvent{Mods: mods, DY: -1, X: 500, Y: 400}, time.Time{})
				if r.zoom != 1 {
					t.Errorf("pagedScroll with non-zoom mods %v changed zoom to %v, want 1", mods, r.zoom)
				}
			}

			// Strip mode: each exact platform zoom modifier adjusts stripWidth and consumes momentum without changing stripWidth.
			for _, mod := range tc.zoomMods {
				r.stripWidth = stripDefault
				if !h.a.stripScroll(ui.ScrollEvent{Mods: mod, DY: -1}) {
					t.Fatalf("stripScroll did not consume exact zoom modifier %v", mod)
				}
				if r.stripWidth != stripDefault+10 {
					t.Fatalf("stripScroll with %v stripWidth = %v, want %v", mod, r.stripWidth, stripDefault+10)
				}

				r.stripWidth = stripDefault
				if !h.a.stripScroll(ui.ScrollEvent{Mods: mod, DY: -1, Momentum: true}) {
					t.Errorf("stripScroll did not consume momentum event with zoom modifier %v", mod)
				}
				if r.stripWidth != stripDefault {
					t.Errorf("stripScroll momentum (mod=%v) changed stripWidth to %v, want %v", mod, r.stripWidth, stripDefault)
				}
			}

			// Strip mode: zoom modifier combined with extra modifiers must be consumed without changing stripWidth.
			for _, mods := range tc.extraMods {
				r.stripWidth = stripDefault
				if !h.a.stripScroll(ui.ScrollEvent{Mods: mods, DY: -1}) {
					t.Errorf("stripScroll did not consume extra-modifier event %v", mods)
				}
				if r.stripWidth != stripDefault {
					t.Errorf("stripScroll with extra mods %v changed stripWidth to %v, want %v", mods, r.stripWidth, stripDefault)
				}
			}

			// Strip mode: non-zoom platform modifier must be ignored (return false) without changing stripWidth.
			for _, mods := range tc.otherMods {
				r.stripWidth = stripDefault
				if h.a.stripScroll(ui.ScrollEvent{Mods: mods, DY: -1}) {
					t.Errorf("stripScroll unexpectedly consumed non-zoom mods %v", mods)
				}
				if r.stripWidth != stripDefault {
					t.Errorf("stripScroll with non-zoom mods %v changed stripWidth to %v, want %v", mods, r.stripWidth, stripDefault)
				}
			}
		})
	}
}
