package main

import (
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
	if p.Preferences().ReduceTransparency {
		c := p.Theme().Surface
		at := func(r ui.Rect) ui.Rect { return ui.Rect{X: box.X + r.X, Y: box.Y + r.Y, W: r.W, H: r.H} }
		p.FillRadii(at(g.platter), [4]float32{g.platterR, g.platterR, g.platterR, g.platterR}, c)
		if g.drop.W > 0 && g.drop.H > 0 {
			p.FillRadii(at(g.drop), [4]float32{g.dropR, g.dropR, g.dropR, g.dropR}, c)
		}
		return
	}
	r := g.platterR
	if !p.Accelerated() && !glassShaderOnCPU {
		// 无 GPU 时与 navGlass 一致走 paintGlassCheap，两块分开画不粘连
		at := func(rc ui.Rect) ui.Rect { return ui.Rect{X: box.X + rc.X, Y: box.Y + rc.Y, W: rc.W, H: rc.H} }
		paintGlassCheap(p, at(g.platter), [4]float32{r, r, r, r}, g.hover, ui.Color{}, 1)
		if g.drop.W > 0 && g.drop.H > 0 {
			dr := g.dropR
			paintGlassCheap(p, at(g.drop), [4]float32{dr, dr, dr, dr}, g.hover, ui.Color{}, 1)
		}
		return
	}
	paintGlass(p, box, glassShape{
		platter: g.platter, radii: [4]float32{r, r, r, r},
		drop: g.drop, dropRadius: g.dropR, merge: g.merge,
	}, g.hover, ui.Color{}, 1)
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
