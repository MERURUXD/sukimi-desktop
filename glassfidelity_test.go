package main

import (
	"image"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 玻璃着色分折射与反射两段：反射关掉时与原版液态玻璃逐像素一致，打开时只在光晕所及处改像素，
// 折射的采样、位移、模糊与色散不受影响（含反射外扩捕获框之后）。

var fidelityBox = ui.Rect{X: 60, Y: 40, W: 220, H: 200}

// fidelityRow 是玻璃竖直居中、从左缘 x0 到 x1 DIP 的一行取样点，避开圆角。
func fidelityRow(x0, x1 int) []image.Point {
	y := int(fidelityBox.Y + fidelityBox.H/2)
	pts := make([]image.Point, 0, x1-x0)
	for x := x0; x < x1; x++ {
		pts = append(pts, image.Pt(int(fidelityBox.X)+x, y))
	}
	return pts
}

// lineGrid 是高对比竖线网格，穿过玻璃内外：折射带把线弯折、挤压，任何采样或模糊的改动都会在像素上显出来。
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
		got := renderRow(t, dark, lineGrid(dark), liquid{ambient: true}, pts)
		for _, pt := range pts {
			if a, b := pixelAt(want, pt.X, pt.Y), pixelAt(got, pt.X, pt.Y); a != b {
				t.Errorf("dark=%v 关闭反射的侧栏在 %v 与原版不同：原版 %v 侧栏 %v", dark, pt, a, b)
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

		// 只留导光亮边：外扩捕获框照旧，光晕只在外沿几 DIP 内，其余折射带与主体须与原版逐像素一致。
		rimOnly := glassReflectPreset(dark)
		rimOnly.Strength, rimOnly.InnerBloomStrength = 0, 0
		if resolveReflect(rimOnly, fidelityBox.W, false).captureMargin <= 0 {
			t.Fatal("只开亮边时也应外扩捕获框，否则测不到外扩对折射的影响")
		}
		reach := int(3.5*rimOnly.RimGlowWidth) + 1
		img := renderRow(t, dark, lineGrid(dark), liquid{reflect: &rimOnly}, pts)
		for _, pt := range pts[reach:] {
			if a, b := pixelAt(orig, pt.X, pt.Y), pixelAt(img, pt.X, pt.Y); a != b {
				t.Errorf("dark=%v 开亮边后 %v 的折射变了：原版 %v 现 %v", dark, pt, a, b)
			}
		}

		// 完整反射：光晕带以内（深于 Band）不改像素。
		full := glassReflectPreset(dark)
		band := int(resolveReflect(full, fidelityBox.W, false).geom[2]) + 1
		img = renderRow(t, dark, lineGrid(dark), liquid{reflect: &full}, pts)
		changed := 0
		for i, pt := range pts {
			a, b := pixelAt(orig, pt.X, pt.Y), pixelAt(img, pt.X, pt.Y)
			if i >= band && a != b {
				t.Errorf("dark=%v 光晕带外 %v 被反射改了：原版 %v 现 %v", dark, pt, a, b)
			}
			if i < band && a != b {
				changed++
			}
		}
		if changed == 0 {
			t.Errorf("dark=%v 高对比背景下反射没有在光晕带里留下任何变化", dark)
		}
	}
}

func TestGlassReflectSettingOnlyTouchesSidebar(t *testing.T) {
	setForTest(t, &glassEnvReflectNow, true)
	for _, dark := range []bool{false, true} {
		if !activeGlassReflect(nil, true, dark).On {
			t.Errorf("dark=%v 设置开着时侧栏应叠加反射", dark)
		}
		if activeGlassReflect(nil, false, dark).On {
			t.Errorf("dark=%v 侧栏以外的玻璃不应叠加反射", dark)
		}
		if r := resolveReflect(glassReflectPreset(dark), sideW, true); r != (resolvedReflect{}) {
			t.Errorf("dark=%v 磨砂玻璃不应叠加反射：%+v", dark, r)
		}
	}
	setGlassEnvReflect(false)
	for _, dark := range []bool{false, true} {
		if r := resolveReflect(activeGlassReflect(nil, true, dark), sideW, false); r != (resolvedReflect{}) {
			t.Errorf("dark=%v 设置关掉后侧栏仍有反射参数：%+v", dark, r)
		}
	}
}
