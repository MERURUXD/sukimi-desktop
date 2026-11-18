package main

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 变形收尾时会从 gooGlass 切回 navGlass；只剩面板一块时两者必须像素一致，防止切换跳变。
func TestGooGlassMatchesPanelGlass(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	stripes := []ui.Color{ui.RGB(230, 60, 60), ui.RGB(30, 30, 30), ui.RGB(60, 120, 230), ui.RGB(250, 250, 250)}
	panel := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	render := func(dark, goo bool) *image.RGBA {
		tt := ui.NewTesterWith(func(c *ui.Context) {
			th := c.Theme()
			ui.Box(c).Size(400, 300).Background(th.Background).Children(func() {
				// 高反差条纹以验证透镜折射与模糊
				ui.Row(c).Absolute().Left(0).Top(0).Size(400, 300).Children(func() {
					for i := range 20 {
						ui.Box(c).Size(20, 300).Background(stripes[i%len(stripes)])
					}
				})
				at := func() ui.Element {
					return ui.Box(c).Absolute().Left(panel.X).Top(panel.Y).Size(panel.W, panel.H).Radius(24)
				}
				if !goo {
					navGlass(at())
					return
				}
				at().Material(gooGlass{platter: ui.Rect{W: panel.W, H: panel.H}, platterR: 24})
			})
		}, 400, 300, ui.TesterOptions{Dark: dark})
		return tt.Image()
	}
	points := map[string]image.Point{
		"中间": {200, 140},
		"透镜": {60, 140},
		"亮边": {50, 140},
		"圆角": {62, 52},
		"上边": {200, 41},
		"外面": {200, 250},
	}
	for s, style := range glassStyleNames {
		setGlassStyle(s)
		for _, dark := range []bool{false, true} {
			want, got := render(dark, false), render(dark, true)
			k := want.Bounds().Dx() / 400
			for name, p := range points {
				a, b := want.RGBAAt(p.X*k, p.Y*k), got.RGBAAt(p.X*k, p.Y*k)
				if colorGap(a, b) > 3 {
					t.Errorf("%s，深色 %v，%s：面板玻璃 %v，粘连玻璃 %v", style, dark, name, a, b)
				}
			}
		}
	}
}

// 标准玻璃不粘连：水滴压在面板上的部分只该有一层玻璃，伸出面板的部分照常画。
func TestMygoDropOnlyOutsidePanel(t *testing.T) {
	setGlassStyle(glassMygo)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	platter := ui.Rect{X: 20, Y: 60, W: 300, H: 200}
	drop := ui.Rect{X: 120, Y: 30, W: 100, H: 60} // 上半截伸出面板
	render := func(withDrop bool) *image.RGBA {
		g := gooGlass{platter: platter, platterR: 24}
		if withDrop {
			g.drop, g.dropR = drop, 30
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			ui.Box(c).Size(400, 300).Background(ui.RGB(239, 239, 239)).Children(func() {
				ui.Box(c).Absolute().Left(0).Top(0).Size(400, 300).Material(g)
			})
		}, 400, 300, ui.TesterOptions{})
		return tt.Image()
	}
	plain, both := render(false), render(true)
	k := plain.Bounds().Dx() / 400
	at := func(img *image.RGBA, x, y int) color.RGBA { return img.RGBAAt(x*k, y*k) }
	if a, b := at(plain, 170, 75), at(both, 170, 75); colorGap(a, b) > 2 {
		t.Errorf("重叠处叠了第二层玻璃：只有面板 %v，加上水滴 %v", a, b)
	}
	if a, b := at(plain, 170, 45), at(both, 170, 45); colorGap(a, b) < 4 {
		t.Errorf("伸出面板的水滴没画出来：%v 与 %v", a, b)
	}
}
