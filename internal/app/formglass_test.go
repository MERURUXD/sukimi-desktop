package app

import (
	"image"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// halvesBack is black on the left and white on the right, so what shows through the panel on each side is easy to compare.
func halvesBack() {
	flatBack(style.RGB(0, 0, 0))()
	ui.Box().Style(style.Position(style.Absolute), style.Left(200), style.Top(0), style.Width(200), style.Height(300), style.Background(style.RGB(255, 255, 255)))
}

// A form panel covers more than half of what an ordinary panel lets through, and still shows some of it.
func TestFormGlassCoversWhatIsBehindIt(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	left, right := image.Pt(110, 140), image.Pt(290, 140)
	sampleGlassPoints(t, left, right)
	box := ui.Rect{X: 40, Y: 40, W: 320, H: 220}
	spread := func(img *image.RGBA) float32 {
		return grayOf(pixelAt(img, right.X, right.Y)) - grayOf(pixelAt(img, left.X, left.Y))
	}
	for _, material := range []glassStyle{glassRegular, glassFrost} {
		useGlassStyle(t, material)
		for _, dark := range []bool{false, true} {
			panel := spread(renderGlass(dark, halvesBack, liquid{role: glassPanel}, box))
			if panel <= 0.02 {
				t.Fatalf("material %v dark %v: nothing shows through the panel to cover (%.3f)", material, dark, panel)
			}
			got := spread(renderGlass(dark, halvesBack, liquid{role: glassPanel, form: true}, box))
			if got < panel*0.35 || got > panel*0.55 {
				t.Errorf("material %v dark %v: a form panel shows %.3f of the panel's %.3f", material, dark, got, panel)
			}
		}
	}
}

// Without the shader, a panel and a popup morph covering it take the same cover.
func TestFormGlassCoverWithoutShader(t *testing.T) {
	box := ui.Rect{X: 40, Y: 40, W: 320, H: 220}
	for _, dark := range []bool{false, true} {
		morph := morphSurface{role: glassPanel, form: true, Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: 24, StyleMix: 1, Alpha: 1}
		plain := morph
		plain.form = false
		at := func(img *image.RGBA) float32 {
			return grayOf(pixelAt(img, 290, 140)) - grayOf(pixelAt(img, 110, 140))
		}
		for name, pair := range map[string][2]ui.Material{
			"panel": {liquid{role: glassPanel}, liquid{role: glassPanel, form: true}},
			"morph": {plain, morph},
		} {
			was, is := at(renderGlass(dark, halvesBack, pair[0], box)), at(renderGlass(dark, halvesBack, pair[1], box))
			if is < was*0.35 || is > was*0.55 {
				t.Errorf("%s dark %v: the cover leaves %.3f of %.3f", name, dark, is, was)
			}
		}
	}
}
