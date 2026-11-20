package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 暗色下开着的开关，滑块要和底色分得开（mygo 的滑块写死白色，暗色强调色近白）。
func TestToggleKnobContrastsInDark(t *testing.T) {
	on := true
	tt := newTester(func(c *ui.Context) {
		c.SetTheme(darkTheme)
		ui.Column(c).Padding(20).Children(func() { toggle(c.Key("sw"), &on).Label("开关") })
	})
	tt.Frame()
	r, ok := tt.Find("开关")
	if !ok {
		t.Fatal("没有开关")
	}
	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 1000
	at := func(x, y float32) int {
		cr, cg, cb, _ := img.At(int(x*sx), int(y*sx)).RGBA()
		return int(cr>>8+cg>>8+cb>>8) / 3
	}
	knob := at(r.X+r.W-r.H/2, r.Y+r.H/2)
	track := at(r.X+r.H/2, r.Y+r.H/2)
	if d := track - knob; d < 128 {
		t.Fatalf("开着的开关滑块和底色太近：底 %d，滑块 %d", track, knob)
	}
}
