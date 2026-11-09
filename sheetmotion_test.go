package main

import (
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 右键菜单和居中面板进场到一半的截图：SUKIMI_UI_ARTIFACTS=目录 go test -run SheetMotionVisual
// 看玻璃是不是跟着面板一起缩放、淡入（saveShot 会先等动画走完，这里不能用）。
func TestSheetMotionVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("只在导出界面截图时运行")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	if err := useDemoData(h.fake, demoDataDir); err != nil {
		t.Skip("没有演示素材：", err)
	}
	h.tt.SetSize(1280, 800)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1}) // 测试默认减少动画，这里要看动画
	h.connect()
	h.until("封面", func() bool { return len(h.a.visible) > 7 && h.a.visible[0].image != nil && h.a.visible[7].image != nil })
	shots := func(name string) {
		at := time.Duration(0)
		for _, ms := range []int{16, 40, 80, 600} {
			step := time.Duration(ms)*time.Millisecond - at
			h.tt.Advance(step)
			at += step
			f, err := os.Create(filepath.Join(dir, "motion-"+name+"-"+strconv.Itoa(ms)+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
	if err := h.tt.RightClick("葬送的上下文"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	shots("menu")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	h.click("葬送的上下文")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.image != nil && !h.a.detail.loading })
	h.tt.Advance(2 * time.Second)
	// 演示作品的简介短，没有「更多」，直接打开简介面板
	h.post(func() { h.a.detail.sheet = true })
	h.until("简介面板", func() bool { return h.a.detail.sheet })
	shots("desc")
}
