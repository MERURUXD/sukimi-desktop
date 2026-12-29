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

// A form panel covers more of what lies behind it, and no other glass changes with the cover's strength.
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
			setForTest(t, &formVeil, 0)
			panel := spread(renderGlass(dark, halvesBack, liquid{role: glassPanel}, box))
			if panel <= 0.02 {
				t.Fatalf("material %v dark %v: nothing shows through the panel to cover (%.3f)", material, dark, panel)
			}
			form := liquid{role: glassPanel, form: true}
			if got := spread(renderGlass(dark, halvesBack, form, box)); got != panel {
				t.Errorf("material %v dark %v: without a cover a form panel shows %.3f, a panel %.3f", material, dark, got, panel)
			}
			formVeil = 0.8
			if got := spread(renderGlass(dark, halvesBack, form, box)); got > panel*0.35 {
				t.Errorf("material %v dark %v: %.3f still shows through the cover, %.3f without it", material, dark, got, panel)
			}
			if got := spread(renderGlass(dark, halvesBack, liquid{role: glassPanel}, box)); got != panel {
				t.Errorf("material %v dark %v: the cover changed an ordinary panel: %.3f, was %.3f", material, dark, got, panel)
			}
		}
	}
}

// Without the shader, a panel and a popup morph covering it take the cover at the same strength.
func TestFormGlassCoverWithoutShader(t *testing.T) {
	box := ui.Rect{X: 40, Y: 40, W: 320, H: 220}
	setForTest(t, &formVeil, 0.5)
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
			if is < was*0.4 || is > was*0.6 {
				t.Errorf("%s dark %v: a half cover leaves %.3f of %.3f", name, dark, is, was)
			}
		}
	}
}
