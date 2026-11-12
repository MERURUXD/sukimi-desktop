package main

import (
	"github.com/egoist/mygo/ui"
)

// gooGlass 是弹出面板变形时的玻璃：面板那块和带图标的水滴粘成一整块，靠近时边缘平滑地融在一起，
// 像 FlClash（prism_ui）那样。mygo 的 glass.Group 也能粘，但它按最小的一块（水滴）算材质、
// 每块只能一个圆角；这里跟 navGlass 用同一个着色器（liquidglass.go 的 glassShader）画合起来的形状，
// 只剩面板一块时跟 navGlass 画得一样。
//
// 元素的盒子要正好包住两块（加上粘连鼓出来的余量和 glassPad），两块的位置相对这个盒子。
type gooGlass struct {
	platter, drop   ui.Rect
	platterR, dropR float32
	merge           float32 // 两块相距多远以内粘在一起
	// hover 是水滴所从出的玻璃按钮被悬停的程度：刚点开那一刻水滴还得是按钮悬停时的样子
	hover float32
	rev   int // glassRev：参数改了，材质跟着变，元素才会重画
}

func (g gooGlass) PaintMaterial(p *ui.Painter, box ui.Rect, _ [4]float32) {
	if box.W <= 0 || box.H <= 0 || g.platter.W <= 0 || g.platter.H <= 0 {
		return
	}
	if p.Preferences().ReduceTransparency {
		// 系统要求减少透明：换成不透明的面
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
		// 没有 GPU 时面板是 paintGlassCheap 画的；这里两块各画各的，不粘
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

// gooBounds 是包住两块的盒子（相对它们所在的坐标），多留出粘连鼓出来的地方和外侧暗线。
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
