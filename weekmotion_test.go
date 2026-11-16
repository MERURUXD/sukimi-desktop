package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/egoist/mygo/ui"
)

// 将作品 3 设为纯红封面并移出近期阅读，使其仅出现在今日更新格中以便像素追踪
func weekMotionHarness(t *testing.T, reduce bool) (*harness, string) {
	t.Helper()
	h := homeHarness(t)
	pinReads(h, map[int]int{1: 0, 2: 0, 3: 20})
	h.tt.SetSize(1280, 2400)
	h.tt.SetPreferences(ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	red, gray := solidPNG(color.RGBA{255, 0, 0, 255}), solidPNG(color.RGBA{90, 90, 90, 255})
	h.fake.CoverImage = func(n int) []byte {
		if n == 3 {
			return red
		}
		return gray
	}
	h.connect()
	d := today().Name
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText("这一周分组") && h.tt.HasText("阅读统计分组")
	})
	cell := h.cellLabel(d + " 更新：")
	h.until("红封面", func() bool { _, ok := h.redBox(); return ok })
	return h, cell[:len(cell)-len("点开看全部")]
}

func solidPNG(c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 30, 40))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func (h *harness) redBox() (ui.Rect, bool) {
	top, _ := h.tt.Find("这一周分组")
	bottom, _ := h.tt.Find("阅读统计分组")
	img := h.tt.Image()
	s := float32(img.Bounds().Dx()) / 1280
	x0, y0, x1, y1 := 1<<30, 1<<30, -1, -1
	for y := int(top.Y * s); y < int(bottom.Y*s) && y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			p := img.RGBAAt(x, y)
			if p.R > 220 && p.G < 40 && p.B < 40 {
				x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
			}
		}
	}
	if x1 < 0 {
		return ui.Rect{}, false
	}
	return ui.Rect{X: float32(x0) / s, Y: float32(y0) / s, W: float32(x1-x0+1) / s, H: float32(y1-y0+1) / s}, true
}

func (h *harness) redShown() float64 {
	r, ok := h.redBox()
	if !ok {
		return 0
	}
	img := h.tt.Image()
	s := float32(img.Bounds().Dx()) / 1280
	red, all := 0, 0
	for y := int(r.Y * s); y < int((r.Y+r.H)*s); y++ {
		for x := int(r.X * s); x < int((r.X+r.W)*s); x++ {
			all++
			if p := img.RGBAAt(x, y); p.R > 220 && p.G < 40 && p.B < 40 {
				red++
			}
		}
	}
	return float64(red) / float64(max(all, 1))
}

func (h *harness) statsY() float32 {
	h.t.Helper()
	r, ok := h.tt.Find("阅读统计分组")
	if !ok {
		h.t.Fatalf("阅读统计不在列表里；界面文字 %q", h.tt.Texts())
	}
	return r.Y
}

func midShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		return
	}
	os.MkdirAll(dir, 0755)
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, h.tt.Image())
}

func between(v, a, b float32) bool { return v > min(a, b)+1 && v < max(a, b)-1 }

func near(a, b ui.Rect) bool {
	d := func(x, y float32) bool { return x-y < 2 && y-x < 2 }
	return d(a.X, b.X) && d(a.Y, b.Y) && d(a.W, b.W) && d(a.H, b.H)
}

func (h *harness) trayCover() ui.Rect {
	h.t.Helper()
	tile, ok := h.tt.Find("虚构作品 3，第 2 话")
	if !ok {
		h.t.Fatalf("托盘里没有虚构作品 3；界面文字 %q", h.tt.Texts())
	}
	return ui.Rect{X: tile.X, Y: tile.Y, W: tile.W, H: tile.W * 4 / 3}
}

func TestWeekTrayCoverFliesAndModulesFollow(t *testing.T) {
	h, cell := weekMotionHarness(t, false)
	stack, _ := h.redBox()
	closedY := h.statsY()
	h.click(cell + "点开看全部")
	h.tt.Advance(100 * time.Millisecond)
	mid, _ := h.redBox()
	midY := h.statsY()
	midShot(t, h, "week-open-100ms.png")
	h.tt.Advance(50 * time.Millisecond)
	midShot(t, h, "week-open-150ms.png")
	h.tt.Advance(time.Second)
	end, _ := h.redBox()
	openY := h.statsY()
	if want := h.trayCover(); !near(end, want) {
		t.Errorf("封面停在 %v，托盘那一格在 %v", end, want)
	}
	if openY <= closedY+50 {
		t.Fatalf("托盘没把下面的模块推开：%v → %v", closedY, openY)
	}
	if !between(mid.Y, stack.Y, end.Y) || !between(mid.W, stack.W, end.W) {
		t.Errorf("飞到一半的封面 %v 不在叠放 %v 和托盘 %v 之间", mid, stack, end)
	}
	if !between(midY, closedY, openY) {
		t.Errorf("下面的模块中途在 %v，没在 %v 和 %v 之间：跳过去了", midY, closedY, openY)
	}
	if h.tt.FramePending() {
		t.Error("动画停下后还在要帧")
	}
}

func TestWeekTrayCoverScrollsWithContent(t *testing.T) {
	at := func(scroll float32) (red ui.Rect, head float32) {
		h, cell := weekMotionHarness(t, false)
		h.tt.SetSize(1280, 1000)
		h.tt.Advance(time.Second)
		h.click(cell + "点开看全部")
		h.tt.Move(1270, 990) // 避开封面格子，防止悬停抬起 3 DIP 影响像素坐标
		h.tt.Advance(80 * time.Millisecond)
		if scroll != 0 {
			h.tt.Wheel(1270, 990, 0, scroll)
		}
		h.tt.Advance(60 * time.Millisecond)
		red, ok := h.redBox()
		if !ok {
			t.Fatal("中途找不到红封面")
		}
		r, _ := h.tt.Find("这一周分组")
		return red, r.Y
	}
	still, stillY := at(0)
	moved, movedY := at(120)
	scrolled := stillY - movedY
	if scrolled < 60 {
		t.Fatalf("没滚动起来：%v", scrolled)
	}
	// 旧 Match+Fly 实现中内容滚 84px 时封面仅挪 6px；FLIP 跟随内容误差仅几像素
	if d := still.Y - moved.Y - scrolled; d > 5 || d < -5 {
		t.Errorf("内容滚了 %v，封面只挪了 %v：飞的封面没跟着内容走", scrolled, still.Y-moved.Y)
	}
}

func TestWeekTrayCloseLeavesLayoutFirst(t *testing.T) {
	h, cell := weekMotionHarness(t, false)
	d := today().Name
	stack, _ := h.redBox()
	closedY := h.statsY()
	h.click(cell + "点开看全部")
	h.tt.Advance(time.Second)
	openY := h.statsY()
	h.click("收起")
	if h.tt.HasText(d+" · 更新") || !h.tt.HasText(cell+"点开看全部") {
		t.Errorf("收起那一帧托盘还在排版里；界面文字 %q", h.tt.Texts())
	}
	if y := h.statsY(); y != openY {
		t.Errorf("收起那一帧下面的模块就跳到了 %v（展开时 %v）", y, openY)
	}
	h.tt.Advance(100 * time.Millisecond)
	if y := h.statsY(); !between(y, openY, closedY) {
		t.Errorf("收起途中下面的模块在 %v，没在 %v 和 %v 之间", y, openY, closedY)
	}
	midShot(t, h, "week-close-100ms.png")
	// 飞回时须压过下方行叠放封面；旋转外框四角有空隙，故阈值取 0.85
	if f := h.redShown(); f < 0.85 {
		t.Errorf("飞回的红封面只露出 %.0f%%：被下面一行盖住了", f*100)
	}
	h.tt.Advance(time.Second)
	if y := h.statsY(); y != closedY {
		t.Errorf("收起后下面的模块停在 %v，原来在 %v", y, closedY)
	}
	if r, _ := h.redBox(); !near(r, stack) {
		t.Errorf("封面没飞回叠放：%v，原来 %v", r, stack)
	}
	if h.tt.FramePending() {
		t.Error("收起停下后还在要帧")
	}
}

func TestWeekTrayReturnsThirdCoverWithOverflowBadge(t *testing.T) {
	for _, via := range []string{"叉号", "原格子"} {
		t.Run(via, func(t *testing.T) {
			h := homeHarness(t)
			h.a.cfg.setNSFWBlur(false)
			h.fake.Mangas = 4
			for id := 1; id <= 4; id++ {
				h.fake.SetChapter(apitest.ChapterID(id, 2), apitest.Chapter{Order: 2, Name: "第 2 话"})
			}
			pinReads(h, map[int]int{2: 20})
			h.tt.SetSize(1280, 1300)
			h.tt.SetPreferences(ui.Preferences{TextScale: 1})
			red, gray := solidPNG(color.RGBA{255, 0, 0, 255}), solidPNG(color.RGBA{90, 90, 90, 255})
			h.fake.CoverImage = func(id int) []byte {
				if id == 2 {
					return red
				}
				return gray
			}
			h.connect()
			h.until("四部更新和封面", func() bool { return h.weekLoaded() && h.weekCovered() && h.tt.HasText("+1") })
			h.tt.Move(1279, 1299)
			h.tt.Advance(time.Second)
			stack, ok := h.redBox()
			if !ok {
				t.Fatal("叠放里没有第三张封面")
			}
			cell := strings.TrimSuffix(h.cellLabel(today().Name+" 更新："), "点开看全部")
			h.click(cell + "点开看全部")
			h.tt.Advance(time.Second)
			button := "收起"
			if via == "原格子" {
				button = cell + "已展开"
			}
			open, ok := h.redBox()
			if !ok || open.Y < stack.Y+100 {
				t.Fatalf("第三张封面没有进入托盘：叠放 %v、展开 %v", stack, open)
			}
			h.click(button)
			for _, elapsed := range []time.Duration{0, 16 * time.Millisecond, 16 * time.Millisecond} {
				h.tt.Advance(elapsed)
				if r, ok := h.redBox(); !ok || r.Y < stack.Y+60 {
					t.Fatalf("第三张封面在收起起步时闪回原位：%v（叠放 %v，托盘 %v）", r, stack, open)
				}
			}
			h.tt.Move(1279, 1299)
			h.tt.Advance(time.Second)
			cellBox, _ := h.tt.Find(cell + "点开看全部")
			if r, ok := h.redBox(); !ok || r.X < cellBox.X || r.X+r.W > cellBox.X+cellBox.W || r.Y < cellBox.Y || r.Y+r.H > cellBox.Y+cellBox.H {
				t.Fatalf("第三张封面没有飞回原格子：封面 %v，格子 %v", r, cellBox)
			}
		})
	}
}

func TestWeekTrayReduceMotionIsInstant(t *testing.T) {
	h, cell := weekMotionHarness(t, true)
	d := today().Name
	stack, _ := h.redBox()
	closedY := h.statsY()
	h.click(cell + "点开看全部")
	r, _ := h.redBox()
	openY := h.statsY()
	if !h.tt.HasText(d+" · 更新") || !near(r, h.trayCover()) || openY <= closedY+50 || h.tt.FramePending() {
		t.Fatalf("减少动画时展开没一帧到位：封面 %v、托盘那格 %v、下面的模块 %v → %v、还要帧 %v", r, h.trayCover(), closedY, openY, h.tt.FramePending())
	}
	h.tt.Advance(time.Second)
	if y := h.statsY(); y != openY {
		t.Errorf("减少动画时下面的模块后来又挪了：%v → %v", openY, y)
	}
	h.click("收起")
	if r, _ := h.redBox(); h.tt.HasText(d+" · 更新") || !near(r, stack) || h.statsY() != closedY || h.tt.FramePending() {
		t.Errorf("减少动画时收起没一帧到位：封面 %v（叠放 %v）、下面的模块 %v（原来 %v）", r, stack, h.statsY(), closedY)
	}
}
