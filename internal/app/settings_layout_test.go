package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Settings column has no maximum width and fills the window: controls align to the content's right edge.
// Row names, group headings, and page title align at left, with controls staying within content at narrow widths. See design/settings.md.
func TestSettingsColumnWidthAndAlignment(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "read")
	h.until("reader settings", func() bool { return h.tt.HasText(zh.SettingsPreload()) })
	for _, w := range []int{1800, 860} {
		h.tt.Resize(float32(w), float32(1000))
		h.tt.Frame()
		name, ok := h.tt.Find(zh.SettingsPreload())
		if !ok {
			t.Fatalf("Preload Pages setting is missing; visible text: %q", h.tt.Texts())
		}
		head, _ := h.tt.Find(zh.CommonSectionGroup(zh.SettingsImposition()))
		for what, x := range map[string]float32{"行名": name.X, "组标题": head.X} {
			if d := x - pageLeft; d < -1 || d > 1 {
				t.Errorf("Width %d: %s left edge x=%v does not align with the heading (%v)", w, what, x, float32(pageLeft))
			}
		}
		r, ok := h.tt.Find(zh.ReaderIncreasePreload())
		if !ok {
			t.Fatalf("Preload Pages stepper is missing; visible text: %q", h.tt.Texts())
		}
		right := r.X + r.W
		limit := float32(w - shelfRight)
		if right > limit+1 {
			t.Errorf("Width %d: control right edge x=%v extends beyond the content area (%v)", w, right, limit)
		}
		if w > 1200 && right < limit-settingsRowPadX-1 {
			t.Errorf("Width %d: control right edge x=%v does not reach the right edge of the content area (%v)", w, right, limit)
		}
	}
}

// An enabled switch must have a distinct thumb in dark mode: MyGO fixes it to white, and the dark-theme accent is nearly white.
func TestToggleKnobContrastsInDark(t *testing.T) {
	on := true
	tt := newTester(func() {
		c := ui.Current()
		c.SetTheme(darkTheme)
		ui.Column().Style(s.Padding(20)).Children(func() {
			toggle(func() bool { return on }, func(v bool) { on = v }).Label("开关")
		})
	})
	tt.Frame()
	r, ok := tt.Find("开关")
	if !ok {
		t.Fatal("Switch is missing")
	}
	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 1000
	at := func(x, y float32) int {
		cr, cg, cb, _ := img.At(int(x*sx), int(y*sx)).RGBA()
		return int(cr>>8+cg>>8+cb>>8) / 3
	}
	knob := at(r.X+r.W-r.H/2, r.Y+r.H/2)
	track := at(r.X+r.H/2, r.Y+r.H/2)
	if d := track - knob; d < 128 {
		t.Fatalf("Enabled switch knob is too close in brightness to its background: background %d, knob %d", track, knob)
	}
}
