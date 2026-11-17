package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 设 SUKIMI_MORPH_ARTIFACTS 可导出中间帧截图。
func TestFilterPanelGrowsFromButton(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	// 封面有悬停效果，截图比对前将指针移至顶部空白处
	idle := func() { h.tt.Move(600, 40); h.tt.Advance(time.Second) }
	idle()
	dir := os.Getenv("SUKIMI_MORPH_ARTIFACTS")
	frames := map[string]*image.RGBA{}
	shot := func(name string) {
		t.Helper()
		img := h.tt.Image()
		frames[name] = img
		if dir == "" {
			return
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%02d-%s.png", len(frames), name)))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	// 玻璃着色器在 CPU 上逐像素解释执行耗时较高，平时只截取断言所需帧
	needed := map[string]bool{"open-16ms": true, "open-48ms": true}
	steps := func(name string, at ...int) {
		t.Helper()
		done := 0
		for _, n := range at {
			h.tt.Advance(time.Duration(n-done) * 16 * time.Millisecond)
			done = n
			if s := fmt.Sprintf("%s-%dms", name, n*16); dir != "" || needed[s] {
				shot(s)
			}
		}
	}
	shot("closed")
	// 采样按钮内图标旁像素，校验开合首尾不跳变
	btn, ok := h.tt.Find("筛选")
	if !ok {
		t.Fatal("找不到筛选按钮")
	}
	bx, by := int(btn.X+btn.W/2-btn.W*0.35), int(btn.Y+btn.H/2)
	near := func(a, b *image.RGBA) bool {
		p, q := a.RGBAAt(bx, by), b.RGBAAt(bx, by)
		d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
		return d(p.R, q.R) <= 12 && d(p.G, q.G) <= 12 && d(p.B, q.B) <= 12
	}
	h.click("筛选")
	steps("open", 1, 2, 3, 4, 6, 8, 10, 13, 16, 20, 25)
	h.tt.Advance(time.Second)
	shot("opened")

	panel, ok := h.tt.Find("筛选书库")
	if !ok {
		t.Fatalf("找不到筛选面板；界面文字 %q", h.tt.Texts())
	}
	// 采样离按钮最远的左下角，校验面板从按钮长出而非直接铺满
	x, y := int(panel.X+30), int(panel.Y+panel.H-30)
	if !near(frames["open-16ms"], frames["closed"]) {
		t.Errorf("刚点开那帧按钮就变了样：%v → %v", frames["closed"].RGBAAt(bx, by), frames["open-16ms"].RGBAAt(bx, by))
	}
	if frames["open-48ms"].RGBAAt(x, y) != frames["closed"].RGBAAt(x, y) {
		t.Error("刚点开面板就盖到了离按钮最远的角，没有从按钮里长出来")
	}
	if frames["opened"].RGBAAt(x, y) == frames["closed"].RGBAAt(x, y) {
		t.Error("面板长好后没盖住左下角")
	}

	h.click("已追平")
	if h.a.filterDraft.read != 3 {
		t.Fatalf("长好的面板里点不到条件：草稿 %+v", h.a.filterDraft)
	}
	idle()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.filterOpen {
		t.Fatal("Esc 没关面板")
	}
	steps("close", 1, 3, 6, 9, 12, 15, 18, 22, 25, 28, 31)
	h.tt.Advance(time.Second)
	shot("closed-again")
	if h.tt.HasText("阅读进度") {
		t.Error("面板缩回按钮后还在")
	}
	if frames["closed-again"].RGBAAt(x, y) != frames["closed"].RGBAAt(x, y) {
		t.Error("面板缩回按钮后书库没恢复原样")
	}
	if !near(frames["closed-again"], frames["closed"]) {
		t.Error("面板缩回后按钮没恢复原样")
	}

	h.click("筛选")
	h.tt.Advance(time.Second)
	idle()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(160 * time.Millisecond)
	h.click("筛选")
	if !h.a.filterOpen {
		t.Fatal("关到一半点按钮没重新打开")
	}
	h.tt.Advance(time.Second)
	shot("reopened")
	if frames["reopened"].RGBAAt(x, y) == frames["closed"].RGBAAt(x, y) {
		t.Error("关到一半重新打开后面板没长好")
	}
	h.click("已追平")
	if h.a.filterDraft.read != 3 {
		t.Errorf("重新打开的面板里点不到条件：草稿 %+v", h.a.filterDraft)
	}
}
