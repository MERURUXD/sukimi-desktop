package app

import (
	"image"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Glass shading separates refraction and reflection. With reflection off, the original glass is unchanged pixel for pixel; enabling reflection changes only the spill region.
// Refraction sampling, displacement, blur, and dispersion remain unchanged even when reflection expands the capture bounds.

var fidelityBox = ui.Rect{X: 60, Y: 40, W: 220, H: 200}

// fidelityRow samples from x0 to x1 DIP on the glass's vertical centerline, away from rounded corners.
func fidelityRow(x0, x1 int) []image.Point {
	y := int(fidelityBox.Y + fidelityBox.H/2)
	pts := make([]image.Point, 0, x1-x0)
	for x := x0; x < x1; x++ {
		pts = append(pts, image.Pt(int(fidelityBox.X)+x, y))
	}
	return pts
}

// lineGrid draws high-contrast vertical lines through the glass. Bent and squeezed lines expose changes to sampling or blur.
func lineGrid(dark bool) func() {
	bg, ink := style.RGB(236, 232, 226), style.RGB(24, 28, 40)
	if dark {
		bg, ink = style.RGB(40, 42, 48), style.RGB(240, 236, 228)
	}
	return func() {
		flatBack(bg)()
		for i := range 34 {
			col := ink
			if i%3 == 1 {
				col = style.RGB(220, 60, 70)
			}
			ui.Box().Style(style.Position(style.Absolute), style.Left(float32(i*11+3)), style.Top(0), style.Background(col)).Style(style.Width(2), style.Height(300))
		}
	}
}

func renderRow(t *testing.T, dark bool, back func(), m ui.Material, pts []image.Point) *image.RGBA {
	t.Helper()
	sampleGlassPoints(t, pts...)
	return renderGlass(dark, back, m, fidelityBox)
}

func TestGlassReflectOffIsOriginal(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	setForTest(t, &glassEnvReflectNow, false)
	pts := fidelityRow(0, 110)
	for _, dark := range []bool{false, true} {
		want := renderRow(t, dark, lineGrid(dark), liquid{}, pts)
		got := renderRow(t, dark, lineGrid(dark), liquid{role: glassAmbient}, pts)
		for _, pt := range pts {
			if a, b := pixelAt(want, pt.X, pt.Y), pixelAt(got, pt.X, pt.Y); a != b {
				t.Errorf("dark=%v: sidebar with reflection disabled differs from baseline at %v: baseline %v, sidebar %v", dark, pt, a, b)
			}
		}
	}
}

func TestGlassReflectLeavesRefractionAlone(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	pts := fidelityRow(0, 110)
	for _, dark := range []bool{false, true} {
		orig := renderRow(t, dark, lineGrid(dark), liquid{}, pts)

		// Even after expanding capture bounds, pixels beyond the spill band must match the original.
		full := glassReflectPreset(dark)
		if resolveReflect(full, fidelityBox.W, false).captureMargin <= 0 {
			t.Fatal("Enabling reflection should expand the capture bounds so its effect on refraction can be measured")
		}
		band := int(resolveReflect(full, fidelityBox.W, false).geom[2]) + 1
		img := renderRow(t, dark, lineGrid(dark), liquid{reflect: &full}, pts)
		changed := 0
		for i, pt := range pts {
			a, b := pixelAt(orig, pt.X, pt.Y), pixelAt(img, pt.X, pt.Y)
			if i >= band && a != b {
				t.Errorf("dark=%v: reflection changed a pixel outside the overflow band at %v: baseline %v, now %v", dark, pt, a, b)
			}
			if i < band && a != b {
				changed++
			}
		}
		if changed == 0 {
			t.Errorf("dark=%v: reflection did not change any pixels in the overflow band on a high-contrast background", dark)
		}
	}
}

func TestGlassReflectSettingOnlyTouchesSidebar(t *testing.T) {
	setForTest(t, &glassEnvReflectNow, true)
	for _, dark := range []bool{false, true} {
		if !activeGlassReflect(nil, true, dark).On {
			t.Errorf("dark=%v: sidebar should have a reflection overlay when enabled", dark)
		}
		if activeGlassReflect(nil, false, dark).On {
			t.Errorf("dark=%v: glass outside the sidebar should not have a reflection overlay", dark)
		}
		if r := resolveReflect(glassReflectPreset(dark), sideW, true); r != (resolvedReflect{}) {
			t.Errorf("dark=%v: frosted glass should not have a reflection overlay: %+v", dark, r)
		}
	}
	setGlassEnvReflect(false)
	for _, dark := range []bool{false, true} {
		if r := resolveReflect(activeGlassReflect(nil, true, dark), sideW, false); r != (resolvedReflect{}) {
			t.Errorf("dark=%v: sidebar still has reflection parameters after disabling the setting: %+v", dark, r)
		}
	}
}
