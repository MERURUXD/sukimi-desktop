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

func TestWheelZoomModsAndMomentum(t *testing.T) {
	cases := []struct {
		name      string
		mac       bool
		wantMod   ui.Modifiers
		otherMod  ui.Modifiers
		extraMods []ui.Modifiers
	}{
		{
			name:      "macOS",
			mac:       true,
			wantMod:   ui.Super,
			otherMod:  ui.Ctrl,
			extraMods: []ui.Modifiers{ui.Super | ui.Shift, ui.Super | ui.Alt},
		},
		{
			name:      "non-macOS",
			mac:       false,
			wantMod:   ui.Ctrl,
			otherMod:  ui.Super,
			extraMods: []ui.Modifiers{ui.Ctrl | ui.Shift, ui.Ctrl | ui.Alt},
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
			if got := zoomMods(); got != tc.wantMod {
				t.Fatalf("zoomMods() = %v, want %v", got, tc.wantMod)
			}

			r := h.a.reader
			// Exact modifier zooms in paged mode.
			if !h.a.pagedScroll(ui.ScrollEvent{Mods: tc.wantMod, DY: -1, X: 500, Y: 400}, time.Time{}) {
				t.Fatal("pagedScroll did not consume exact zoom modifier event")
			}
			if r.zoom != 1.25 {
				t.Fatalf("pagedScroll zoom = %v, want 1.25", r.zoom)
			}

			// Opposite platform modifier and extra modifier combinations must not zoom.
			for _, mods := range append([]ui.Modifiers{tc.otherMod}, tc.extraMods...) {
				r.zoom = 1
				h.a.pagedScroll(ui.ScrollEvent{Mods: mods, DY: -1, X: 500, Y: 400}, time.Time{})
				if r.zoom != 1 {
					t.Errorf("pagedScroll with mods %v changed zoom to %v, want 1", mods, r.zoom)
				}
			}

			// Momentum scroll with zoom modifier held must be consumed without zooming or turning pages.
			for _, dy := range []float32{-1, 1} {
				r.zoom = 1
				indexBefore := r.index
				if !h.a.pagedScroll(ui.ScrollEvent{Mods: tc.wantMod, DY: dy, X: 500, Y: 400, Momentum: true}, time.Time{}) {
					t.Errorf("pagedScroll did not consume momentum event (DY=%v) with zoom modifier", dy)
				}
				if r.zoom != 1 || r.index != indexBefore {
					t.Errorf("pagedScroll momentum (DY=%v) changed state: zoom=%v index=%d (want zoom=1 index=%d)", dy, r.zoom, r.index, indexBefore)
				}
			}

			// Strip mode: exact modifier adjusts stripWidth.
			r.stripWidth = stripDefault
			if !h.a.stripScroll(ui.ScrollEvent{Mods: tc.wantMod, DY: -1}) {
				t.Fatal("stripScroll did not consume exact zoom modifier event")
			}
			if r.stripWidth != stripDefault+10 {
				t.Fatalf("stripScroll stripWidth = %v, want %v", r.stripWidth, stripDefault+10)
			}

			// Strip mode: opposite modifier and extra modifiers must be ignored (return false) without changing stripWidth.
			for _, mods := range append([]ui.Modifiers{tc.otherMod}, tc.extraMods...) {
				r.stripWidth = stripDefault
				if h.a.stripScroll(ui.ScrollEvent{Mods: mods, DY: -1}) {
					t.Errorf("stripScroll unexpectedly consumed mods %v", mods)
				}
				if r.stripWidth != stripDefault {
					t.Errorf("stripScroll with mods %v changed stripWidth to %v, want %v", mods, r.stripWidth, stripDefault)
				}
			}

			// Strip mode: momentum scroll with zoom modifier held must be consumed without changing stripWidth.
			r.stripWidth = stripDefault
			if !h.a.stripScroll(ui.ScrollEvent{Mods: tc.wantMod, DY: -1, Momentum: true}) {
				t.Error("stripScroll did not consume momentum event with zoom modifier")
			}
			if r.stripWidth != stripDefault {
				t.Errorf("stripScroll momentum changed stripWidth to %v, want %v", r.stripWidth, stripDefault)
			}
		})
	}
}
