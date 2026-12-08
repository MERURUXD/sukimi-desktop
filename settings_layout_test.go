package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 设置内容列不限宽、随窗口铺满：控件右缘贴内容区右边；行名、组标题与页面大标题左缘对齐；
// 窄窗口里控件不越出内容区。规则见 design/settings.md。
func TestSettingsColumnWidthAndAlignment(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "read")
	h.until("阅读设置", func() bool { return h.tt.HasText(zh.SettingsPreload()) })
	for _, w := range []int{1800, 860} {
		h.tt.Resize(float32(w), float32(1000))
		h.tt.Frame()
		name, ok := h.tt.Find(zh.SettingsPreload())
		if !ok {
			t.Fatalf("没有预加载页数；界面文字 %q", h.tt.Texts())
		}
		head, _ := h.tt.Find(zh.CommonSectionGroup(zh.SettingsImposition()))
		for what, x := range map[string]float32{"行名": name.X, "组标题": head.X} {
			if d := x - pageLeft; d < -1 || d > 1 {
				t.Errorf("宽 %d：%s左缘 x = %v，没和大标题（%v）对齐", w, what, x, float32(pageLeft))
			}
		}
		r, ok := h.tt.Find(zh.ReaderIncreasePreload())
		if !ok {
			t.Fatalf("没有预加载页数的步进器；界面文字 %q", h.tt.Texts())
		}
		right := r.X + r.W
		limit := float32(w - shelfRight)
		if right > limit+1 {
			t.Errorf("宽 %d：控件右缘 x = %v，越出内容区（%v）", w, right, limit)
		}
		if w > 1200 && right < limit-settingsRowPadX-1 {
			t.Errorf("宽 %d：控件右缘 x = %v，没有铺到内容区右边（%v）", w, right, limit)
		}
	}
}

// 暗色下开着的开关，滑块要和底色分得开（mygo 的滑块写死白色，暗色强调色近白）。
func TestToggleKnobContrastsInDark(t *testing.T) {
	on := true
	tt := newTester(func() {
		c := ui.Current()
		c.SetTheme(darkTheme)
		ui.Column().Style(s.Padding(20)).Children(func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			toggle(func() bool { return on }, func(v bool) { on = v }).Label("开关")
		})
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
