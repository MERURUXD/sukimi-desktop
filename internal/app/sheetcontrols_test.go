package app

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A sheet is the one glass layer: at rest its title bar buttons draw nothing but their icon,
// and hovering gives them a fill.
func TestSheetTitleButtonsAreBareUntilHovered(t *testing.T) {
	heavyTest(t)
	h := tagsHarness(t, nil)
	h.click("虚构作品 2")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.DetailEditTags())
	h.until("panel", func() bool { return h.tt.HasText(zh.LibraryMyTags()) })
	h.tt.Advance(time.Second)

	close, ok := h.tt.Find(zh.LibraryCloseSheet())
	if !ok {
		t.Fatal("tag sheet has no close button")
	}
	// A point on the button's face clear of the icon, against the bare panel beside it.
	face := ui.Point{X: close.X + 3, Y: close.Y + close.H/2}
	panel := ui.Point{X: close.X - 4, Y: close.Y + close.H/2}
	gap := func() int {
		img := h.tt.Image() // The harness renders at scale 1.
		a := img.RGBAAt(int(face.X), int(face.Y))
		b := img.RGBAAt(int(panel.X), int(panel.Y))
		d := 0
		for _, v := range [3]int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
			d = max(d, v, -v)
		}
		return d
	}
	if d := gap(); d > 3 {
		t.Errorf("close button at rest differs from the panel by %d, want a bare icon", d)
	}
	h.tt.MoveTo(close.Center())
	h.tt.Advance(time.Second)
	if d := gap(); d <= 3 {
		t.Errorf("hovered close button differs from the panel by %d, want a visible fill", d)
	}

	// Tags save as they change, so closing is the only way out the sheet needs.
	if h.tt.HasText(zh.CommonDone()) {
		t.Error("tag sheet still ends with a Done button")
	}
}

// The lines that say there is more to scroll must go when a change of content leaves nothing more.
func TestScrollEdgeClearsWhenContentShrinks(t *testing.T) {
	tall := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		scrollEdge(ui.ScrollView().Style(style.Width(100), style.Height(100))).Children(func() {
			ui.Show(tall.Get, func() { ui.Box().Style(style.Height(300), style.NoShrink(true)) })
		})
	}, 100, 100)
	defer tt.Close()
	bottom := func() color.Color {
		tt.Frame()
		tt.Frame()
		img := tt.Image()
		return img.At(img.Bounds().Dx()/2, img.Bounds().Dy()-1)
	}
	with := bottom()
	tall.Set(false)
	without := bottom()
	above := func() color.Color { img := tt.Image(); return img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2) }()
	if with == above || without != above {
		t.Fatalf("Bottom line with more to scroll %v, after the content shrank %v, background %v", with, without, above)
	}
}
