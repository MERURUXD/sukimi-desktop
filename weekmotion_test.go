package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// weekMotionHarness 是开着动画的宽窗口首页：虚构作品 3 的封面是纯红，只出现在今天的更新那一格（它的阅读挪到 20 天前），
// 好在截图里认出它飞到了哪；窗口够高，下面的阅读统计一直在列表里排着。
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

// redBox 是这一周模块里纯红那张封面现在画在哪（只看这一周标题到阅读统计标题之间）。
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

func (h *harness) statsY() float32 {
	h.t.Helper()
	r, ok := h.tt.Find("阅读统计分组")
	if !ok {
		h.t.Fatalf("阅读统计不在列表里；界面文字 %q", h.tt.Texts())
	}
	return r.Y
}

// midShot 存一张中途帧到 SUKIMI_UI_ARTIFACTS（不先等动画停）。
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

// trayCover 是托盘里虚构作品 3 那格的封面该在的地方：格子上面 3:4 的那块。
func (h *harness) trayCover() ui.Rect {
	h.t.Helper()
	tile, ok := h.tt.Find("虚构作品 3，第 2 话")
	if !ok {
		h.t.Fatalf("托盘里没有虚构作品 3；界面文字 %q", h.tt.Texts())
	}
	return ui.Rect{X: tile.X, Y: tile.Y, W: tile.W, H: tile.W * 4 / 3}
}

// 展开：叠放的封面飞进托盘那一格，下面的模块弹到新位置；中途两者都在起止之间，停下后不再要帧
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

// 飞到一半滚动窗口：封面跟着内容一起走，不在后面追着晃（实机反馈过）。同样点开两次，一次中途滚一下，
// 再过一帧两次的红封面上下差的正好是内容滚过的距离
func TestWeekTrayCoverScrollsWithContent(t *testing.T) {
	at := func(scroll float32) (red ui.Rect, head float32) {
		h, cell := weekMotionHarness(t, false)
		h.tt.SetSize(1280, 1000)
		h.tt.Advance(time.Second)
		h.click(cell + "点开看全部")
		h.tt.Move(1270, 990) // 指针别停在格子上：悬停的封面会抬起 3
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
	// 旧的按窗口坐标追目标时，内容滚了 84 封面只挪 6；跟着内容走的差几像素以内
	if d := still.Y - moved.Y - scrolled; d > 5 || d < -5 {
		t.Errorf("内容滚了 %v，封面只挪了 %v：飞的封面没跟着内容走", scrolled, still.Y-moved.Y)
	}
}

// 收起：托盘那一帧就脱离排版（文字没了、格子回到「点开看全部」），下面的模块再弹回去，封面飞回叠放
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

// 托盘开着、封面整个露在窗口里，点进详情再返回：首页停在原处，托盘那格还在原来的位置（实机反馈过被拉到下面）
func TestWeekTrayDetailBackKeepsScroll(t *testing.T) {
	h, _ := weekMotionHarness(t, false)
	h.tt.SetSize(1280, 900)
	h.tt.Advance(time.Second)
	d := today().Name
	h.click(h.cellLabel(d + " 最近阅读："))
	h.tt.Advance(time.Second)
	head, _ := h.tt.Find(d + " · 最近阅读")
	h.tt.Wheel(700, 500, 0, head.Y-120)
	h.tt.Advance(time.Second)
	tile := ""
	for _, s := range h.tt.Texts() {
		if len(s) > len("虚构作品") && s[:len("虚构作品")] == "虚构作品" && bytes.ContainsRune([]byte(s), '，') {
			tile = s
			break
		}
	}
	if tile == "" {
		t.Fatalf("托盘里找不到格子；界面文字 %q", h.tt.Texts())
	}
	before, _ := h.tt.Find(tile)
	if before.Y < 0 || before.Y+before.H > 900 {
		t.Fatalf("格子 %v 没整个露在窗口里", before)
	}
	h.tt.Move(1, 899)
	h.click(tile)
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.tt.Advance(time.Second)
	h.click("返回首页")
	h.until("回到首页", func() bool { return h.a.detail == nil && h.tt.HasText(tile) })
	for _, step := range []time.Duration{0, 100 * time.Millisecond, time.Second} {
		h.tt.Advance(step)
		if after, ok := h.tt.Find(tile); !ok || after.Y != before.Y {
			t.Fatalf("返回后 %v 那格从 %v 挪到了 %v（找到 %v）", step, before.Y, after.Y, ok)
		}
	}
}

// 减少动画：点开、收起都在一帧里到位，不飞、不弹、不要后面的帧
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
