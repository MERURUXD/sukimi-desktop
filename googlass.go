package main

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// 不用 mygo 的 glass.Group：它会按最小块（水滴）算材质且每块仅支持单圆角。
// 改用与 navGlass 相同的 glassShader 绘制融合形状，仅剩面板时与 navGlass 像素一致。
// 宿主元素盒子需正好包住两块及粘连外扩余量（见 gooBounds），platter/drop 相对该盒子定位。
type gooGlass struct {
	platter, drop   ui.Rect
	platterR, dropR float32
	merge           float32 // 粘连平滑半径
	hover           float32 // 原按钮悬停度，使刚点开时水滴延续按钮的高亮边
	rev             int     // 关联 glassRev，确保调参后触发材质重绘
}

func (g gooGlass) PaintMaterial(p *ui.Painter, box ui.Rect, _ [4]float32) {
	if box.W <= 0 || box.H <= 0 || g.platter.W <= 0 || g.platter.H <= 0 {
		return
	}
	// 除着色器外的画法都不会粘连，面板和水滴分开画
	apart := func(paint func(r ui.Rect, radii [4]float32)) {
		at := func(r ui.Rect) ui.Rect { return ui.Rect{X: box.X + r.X, Y: box.Y + r.Y, W: r.W, H: r.H} }
		paint(at(g.platter), [4]float32{g.platterR, g.platterR, g.platterR, g.platterR})
		if g.drop.W > 0 && g.drop.H > 0 {
			paint(at(g.drop), [4]float32{g.dropR, g.dropR, g.dropR, g.dropR})
		}
	}
	style := glassStyleNow
	switch {
	case style == glassSolid || p.Preferences().ReduceTransparency:
		apart(func(r ui.Rect, radii [4]float32) { paintSolid(p, r, radii, false, ui.Color{}) })
	case style == glassMygo:
		// mygo 的玻璃没有粘连，两块叠着画会看出玻璃叠玻璃：水滴只画面板外的部分
		at := func(r ui.Rect) ui.Rect { return ui.Rect{X: box.X + r.X, Y: box.Y + r.Y, W: r.W, H: r.H} }
		pl, pr := at(g.platter), g.platterR
		glass.Glass{}.PaintMaterial(p, pl, [4]float32{pr, pr, pr, pr})
		if g.drop.W > 0 && g.drop.H > 0 {
			d, dr := at(g.drop), g.dropR
			var outside ui.Path
			roundRectPath(&outside, d, dr)
			roundRectPath(&outside, pl, pr)
			outside.FillRule(ui.EvenOdd)
			p.ClipPath(&outside, func() { glass.Glass{}.PaintMaterial(p, d, [4]float32{dr, dr, dr, dr}) })
		}
	case !p.Accelerated() && !glassShaderOnCPU:
		l := glassLookFor(p.Theme().Dark, style)
		apart(func(r ui.Rect, radii [4]float32) { paintGlassCheap(p, r, radii, l, g.hover, ui.Color{}) })
	default:
		r := g.platterR
		paintGlass(p, box, glassShape{
			platter: g.platter, radii: [4]float32{r, r, r, r},
			drop: g.drop, dropRadius: g.dropR, merge: g.merge,
		}, glassLookFor(p.Theme().Dark, style), g.hover, ui.Color{})
	}
}

// 追加一条圆角矩形子路径，圆角用三次贝塞尔近似四分之一圆。
func roundRectPath(path *ui.Path, r ui.Rect, rad float32) {
	rad = min(rad, r.W/2, r.H/2)
	k := rad * (1 - 0.5523)
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	path.MoveTo(x0+rad, y0).LineTo(x1-rad, y0).CubeTo(x1-k, y0, x1, y0+k, x1, y0+rad).
		LineTo(x1, y1-rad).CubeTo(x1, y1-k, x1-k, y1, x1-rad, y1).
		LineTo(x0+rad, y1).CubeTo(x0+k, y1, x0, y1-k, x0, y1-rad).
		LineTo(x0, y0+rad).CubeTo(x0, y0+k, x0+k, y0, x0+rad, y0).Close()
}

// 返回包住两块的局部包围盒，额外预留 smin 外鼓余量（merge/4）与外侧暗线（glassPad）。
func gooBounds(a, b ui.Rect, merge float32) ui.Rect {
	pad := float32(glassPad)
	if b.W > 0 && b.H > 0 {
		x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
		x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
		a = ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		pad += merge / 4
	}
	return ui.Rect{X: a.X - pad, Y: a.Y - pad, W: a.W + 2*pad, H: a.H + 2*pad}
}
