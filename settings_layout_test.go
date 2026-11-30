package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 宽窗口里设置内容铺满：控件贴着内容右边，不全挤在左边一条里。
func TestSettingsContentFillsWideWindow(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.SetSize(1800, 1000)
	openSettingsTab(h, "read")
	h.until("阅读设置", func() bool { return h.tt.HasText(zh.SettingsPreload()) })
	r, ok := h.tt.Find(zh.ReaderIncreasePreload())
	if !ok {
		t.Fatalf("没有预加载页数的步进器；界面文字 %q", h.tt.Texts())
	}
	if right := r.X + r.W; right < 1800-shelfRight-40 {
		t.Fatalf("宽窗口里设置控件没靠到右边：右缘 x = %v", right)
	}
}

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
