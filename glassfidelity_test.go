package main

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 正式角色（Surface / Ambient）的折射须与原版材质一样清楚：基础模糊、折射边宽与位移只跟用户调参走，
// 角色预设只加主体柔化与反射。基础模糊抬到 4.5–7 DIP 时折射带只剩一片雾，下面两项都会挂。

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

func renderFidelity(t *testing.T, dark bool, back func(), m ui.Material, pts []image.Point) []float32 {
	t.Helper()
	sampleGlassPoints(t, pts...)
	img := renderGlass(dark, back, m, fidelityBox)
	out := make([]float32, len(pts))
	for i, pt := range pts {
		out[i] = grayOf(pixelAt(img, pt.X, pt.Y)) * 255
	}
	return out
}

func TestGlassRolesRefractLikeOriginal(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	// 玻璃内 20 DIP 处一条竖线：向内弯的折射把它的像挤到外缘 2 DIP 附近，原位那份则被主体柔化。
	pts := fidelityRow(0, 12)
	// image 返回外缘 [1, 8) DIP 里折射像的位置与相对 [8, 12) 底色的深浅差（深色主题里是亮线）。
	image := func(row []float32, dark bool) (at int, contrast float32) {
		var base float32
		for _, v := range row[8:] {
			base += v / 4
		}
		for i := 1; i < 8; i++ {
			d := base - row[i]
			if dark {
				d = row[i] - base
			}
			if d > contrast {
				at, contrast = i, d
			}
		}
		return
	}
	for _, dark := range []bool{false, true} {
		bg, ink := style.RGB(220, 220, 220), style.RGB(30, 30, 30)
		if dark {
			bg, ink = style.RGB(70, 70, 70), style.RGB(235, 235, 235)
		}
		back := func() {
			flatBack(bg)()
			ui.Box().Style(style.Position(style.Absolute), style.Left(fidelityBox.X+20), style.Top(0), style.Background(ink)).Style(style.Width(2), style.Height(300))
		}
		oAt, oC := image(renderFidelity(t, dark, back, liquid{optics: &glassOpticsParams{}}, pts), dark)
		if oC < 8 {
			t.Fatalf("dark=%v 原版材质的外缘没有折射像（差 %.0f 级），场景失效", dark, oC)
		}
		for _, role := range []glassRole{glassRoleSurface, glassRoleAmbient} {
			at, c := image(renderFidelity(t, dark, back, liquid{role: role}, pts), dark)
			if at < oAt-1 || at > oAt+1 || c < 0.75*oC {
				t.Errorf("dark=%v role=%d 折射像在 %d DIP、差 %.0f 级；原版在 %d DIP、差 %.0f 级", dark, role, at, c, oAt, oC)
			}
		}
	}
}

func TestGlassRoleBodyBlurNoGhostGrid(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	grid := func() {
		flatBack(style.RGB(250, 250, 250))()
		for i := range 34 {
			ui.Box().Style(style.Position(style.Absolute), style.Left(float32(i*12)), style.Top(0), style.Background(style.RGB(20, 20, 20))).Style(style.Width(1), style.Height(300))
		}
	}
	// 主体深处两个网格周期：完整的高斯模糊下起伏不到 1 级，取样点稀了会按网格周期透出几级残影。
	pts := fidelityRow(60, 84)
	for _, dark := range []bool{false, true} {
		for _, role := range []glassRole{glassRoleSurface, glassRoleAmbient} {
			row := renderFidelity(t, dark, grid, liquid{role: role}, pts)
			lo, hi := row[0], row[0]
			for _, v := range row {
				lo, hi = min(lo, v), max(hi, v)
			}
			if hi-lo > 2 {
				t.Errorf("dark=%v role=%d 主体透出网格残影：起伏 %.0f 级", dark, role, hi-lo)
			}
		}
	}
}

// 主体取样点按主体模糊与基础模糊之比给，点距不超过基础模糊的两倍（封顶 64 点）。
func TestBodyGaussTapsSpacing(t *testing.T) {
	for _, dark := range []bool{false, true} {
		look := glassLookFor(dark, glassLiquid)
		for _, role := range []glassRole{glassRoleSurface, glassRoleAmbient} {
			res := resolveOptics(glassRoleOptics(role, dark, true), 220, look, look.rimFor(220), false)
			if res.blur != look.Blur || res.rim != look.rimFor(220) {
				t.Errorf("dark=%v role=%d 改了用户调参的折射：blur %.1f/%.1f rim %.1f/%.1f", dark, role, res.blur, look.Blur, res.rim, look.rimFor(220))
			}
			sigma := res.refract[2]
			spacing := 2.2 * sigma * float32(math.Sqrt(math.Pi/float64(res.bodyTaps)))
			if res.bodyTaps < 64 && spacing > 2*res.blur+0.01 {
				t.Errorf("dark=%v role=%d 主体 %.1f DIP 只取 %.0f 点，点距 %.1f 超过基础模糊两倍", dark, role, sigma, res.bodyTaps, spacing)
			}
		}
	}
	if n := bodyGaussTaps(20, 0.5); n != 64 {
		t.Errorf("点数应封顶 64，实际 %.0f", n)
	}
}
