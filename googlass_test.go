package main

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 变形中途会在面板玻璃（navGlass）和自写的粘连玻璃（gooGlass）之间切换，开好时也换回 navGlass；
// 只剩面板一块时两者得画得一样，不然切换那一下会跳。浅色、深色都比：中间、透镜那圈、亮边、圆角、阴影。
func TestGooGlassMatchesPanelGlass(t *testing.T) {
	stripes := []ui.Color{ui.RGB(230, 60, 60), ui.RGB(30, 30, 30), ui.RGB(60, 120, 230), ui.RGB(250, 250, 250)}
	panel := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	render := func(dark, goo bool) *image.RGBA {
		tt := ui.NewTester(func(c *ui.Context) {
			th := c.Theme()
			ui.Box(c).Size(400, 300).Background(th.Background).Children(func() {
				// 花的底，透镜和模糊的差别才看得出来
				ui.Row(c).Absolute().Left(0).Top(0).Size(400, 300).Children(func() {
					for i := range 20 {
						ui.Box(c).Size(20, 300).Background(stripes[i%len(stripes)])
					}
				})
				at := func() ui.Element {
					return ui.Box(c).Absolute().Left(panel.X).Top(panel.Y).Size(panel.W, panel.H).Radius(24)
				}
				if !goo {
					navGlass(at(), th, true)
					return
				}
				glassShadow(at(), th)
				at().Material(gooGlass{platter: ui.Rect{W: panel.W, H: panel.H}, platterR: 24, edge: glassEdge(th)})
			})
		}, 400, 300)
		tt.SetDark(dark)
		tt.Frame()
		return tt.Image()
	}
	points := map[string]image.Point{
		"中间":   {200, 140},
		"透镜":   {60, 140},
		"亮边":   {50, 140},
		"圆角":   {62, 52},
		"上边":   {200, 41},
		"下面阴影": {200, 250},
	}
	for _, dark := range []bool{false, true} {
		want, got := render(dark, false), render(dark, true)
		k := want.Bounds().Dx() / 400
		for name, p := range points {
			a, b := want.RGBAAt(p.X*k, p.Y*k), got.RGBAAt(p.X*k, p.Y*k)
			d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
			if d(a.R, b.R) > 3 || d(a.G, b.G) > 3 || d(a.B, b.B) > 3 {
				t.Errorf("深色 %v，%s：面板玻璃 %v，粘连玻璃 %v", dark, name, a, b)
			}
		}
	}
}
