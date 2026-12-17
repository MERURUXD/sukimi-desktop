package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 截取进场中间帧：SUKIMI_UI_ARTIFACTS=目录 go test ./internal/app -run SheetMotionVisual
// 不能用会等待动画结束的 saveShot。
func TestSheetMotionVisual(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	if err := useDemoData(h.fake, demoDataDir); err != nil {
		t.Skip("Demo assets are unavailable:", err)
	}
	h.tt.Resize(float32(1280), float32(800))
	setPrefs(h.tt, ui.Preferences{TextScale: 1}) // 测试默认减少动画，这里要看动画
	h.connect()
	h.until("cover", func() bool { return len(h.a.visible) > 7 && h.a.visible[0].image != nil && h.a.visible[7].image != nil })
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
	h.until("manga details", func() bool { return h.a.detail != nil && h.a.detail.m.image != nil && !h.a.detail.loading })
	h.tt.Advance(2 * time.Second)
	// 演示作品的简介短，没有「更多」，直接打开简介面板
	h.post(func() { h.a.detail.sheet = true })
	h.until("summary panel", func() bool { return h.a.detail.sheet })
	shots("desc")
}
