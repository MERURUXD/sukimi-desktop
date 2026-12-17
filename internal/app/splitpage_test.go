package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

var (
	splitLeft  = color.RGBA{220, 40, 40, 255}
	splitRight = color.RGBA{40, 40, 220, 255}
)

// twoTonePNG 是一张左红右蓝的跨页大图，看颜色就知道显示的是哪一半
func twoTonePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 100))
	for y := range 100 {
		for x := range 160 {
			c := splitLeft
			if x >= 80 {
				c = splitRight
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// wideAt 让每话这几页（从 0 数）是左红右蓝的跨页大图
func wideAt(t *testing.T, h *harness, ns ...int) {
	wide := twoTonePNG(t)
	tall := marginPNG(t, 60, 90, image.Rect(0, 0, 0, 0))
	h.fake.PageImage = func(_, page int) []byte {
		if slices.Contains(ns, page) {
			return wide
		}
		return tall
	}
}

// shownColor 取界面上某张图中间的颜色
func shownColor(t *testing.T, h *harness, label string) color.RGBA {
	t.Helper()
	h.tt.Frame()
	el, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("找不到「%s」；界面文字 %q", label, h.tt.Texts())
	}
	r, g, b, _ := h.tt.Image().At(int(el.X+el.W/2), int(el.Y+el.H/2)).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}
}

func halfColorIs(a, b color.RGBA) bool {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return d(a.R, b.R) < 40 && d(a.G, b.G) < 40 && d(a.B, b.B) < 40
}

func TestSplitWidePageFollowsReadingOrder(t *testing.T) {
	heavyTest(t)
	for _, dir := range []string{"rtl", "ltr"} {
		t.Run(dir, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages = 3, 3
			wideAt(t, h, 1)
			h.a.cfg.Reading, h.a.cfg.ReaderSplit = dir, true
			h.connect()
			h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			h.until("阅读器", func() bool { return h.a.screen == screenReader })
			h.until("宽页载入", func() bool { return h.a.reader.pages[1].image != nil })
			first, second := splitRight, splitLeft // 右到左先读右半
			if dir == "ltr" {
				first, second = second, first
			}
			h.tt.Key(0, ui.KeyPageDown)
			h.until("第 2 页前半", func() bool { return h.tt.HasText("2 / 3") })
			if got := shownColor(t, h, zh.ReaderPageFirstHalf(2)); !halfColorIs(got, first) {
				t.Errorf("前半该是 %v，显示的是 %v", first, got)
			}
			h.tt.Key(0, ui.KeyPageDown)
			if got := shownColor(t, h, zh.ReaderPageSecondHalf(2)); !halfColorIs(got, second) {
				t.Errorf("后半该是 %v，显示的是 %v", second, got)
			}
			h.tt.Key(0, ui.KeyPageDown)
			h.until("第 3 页", func() bool { return h.tt.HasText("3 / 3") })
			h.tt.Key(0, ui.KeyPageUp)
			h.until("往回翻停在后半", func() bool { return h.tt.HasText("2 / 3") })
			if _, ok := h.tt.Find(zh.ReaderPageSecondHalf(2)); !ok {
				t.Errorf("往回翻进宽页该停在后半；界面文字 %q", h.tt.Texts())
			}
		})
	}
}

func TestSplitLastPageReadOnSecondHalf(t *testing.T) {
	h := progressHarness(t, 2)
	wideAt(t, h, 2)
	h.a.cfg.ReaderSplit = true
	ch3 := apitest.ChapterID(2, 3)
	h.read("第 3 话")
	h.until("第 1 页", func() bool { return h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("末页前半", func() bool { _, ok := h.tt.Find(zh.ReaderPageFirstHalf(3)); return ok })
	h.settle()
	if h.fake.ChapterState(ch3).Read || h.a.reader.atEnd() {
		t.Fatal("末页才看了前半就标了已读")
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("末页后半标已读", func() bool { return h.fake.ChapterState(ch3).Read })
	h.tt.Key(0, ui.KeyPageDown) // 到头进完成界面，页还停在后半
	h.until("完成界面", func() bool { return h.a.reader.end != nil })
	if r := h.a.reader; r.half != 1 || r.index != len(r.pages)-1 {
		t.Errorf("进完成界面时页该停在末页后半：第 %d 页第 %d 半", r.index+1, r.half+1)
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.until("往回翻回到末页后半", func() bool { _, ok := h.tt.Find(zh.ReaderPageSecondHalf(3)); return ok && h.a.reader.end == nil })
}

func TestSplitOnlyWhereItFits(t *testing.T) {
	r := &reader{cfg: &config{ReaderSplit: true}, layout: layout{mode: "rtl", dir: "rtl"}, pages: []page{{orig: 1.6}, {orig: 0.7}, {}}}
	if !r.splits(0) || r.splits(1) || r.splits(2) {
		t.Error("单页时只拆已知的宽页")
	}
	r.twoUp = true
	if r.splits(0) {
		t.Error("双页时宽页本来就独占一屏，不拆")
	}
	r.twoUp, r.mode = false, "strip"
	if r.splits(0) {
		t.Error("无缝长条不拆")
	}
	r.gap = true
	if !r.splits(0) {
		t.Error("留缝的长条要拆")
	}
}

func TestSplitStripStacksHalves(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 0)
	h.a.cfg.Reading, h.a.cfg.PagedDir, h.a.cfg.ReaderSplit, h.a.cfg.ReaderGap = "strip", "ltr", true, true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("宽页载入", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].image != nil })
	h.tt.Frame()
	a, ok1 := h.tt.Find(zh.ReaderPageFirstHalf(1))
	b, ok2 := h.tt.Find(zh.ReaderPageSecondHalf(1))
	if !ok1 || !ok2 || b.Y <= a.Y {
		t.Fatalf("两半该上下排：%v %v", a, b)
	}
	if got := shownColor(t, h, zh.ReaderPageFirstHalf(1)); !halfColorIs(got, splitLeft) {
		t.Errorf("左到右时长条也先读左半：%v", got)
	}
}

func TestSplitHalfFollowsChapterSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 0, 2)
	h.a.cfg.Reading, h.a.cfg.ReaderSplit = "ltr", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("首页前半", func() bool { _, ok := h.tt.Find(zh.ReaderPageFirstHalf(1)); return ok })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("首页后半", func() bool { _, ok := h.tt.Find(zh.ReaderPageSecondHalf(1)); return ok })
	h.tt.Key(0, ui.KeyBracketRight)
	h.until("下一话从前半看起", func() bool {
		_, ok := h.tt.Find(zh.ReaderPageFirstHalf(1))
		return ok && h.tt.HasText("第 2 话")
	})
	h.tt.Key(0, ui.KeyPageUp)
	h.until("往回翻进上一话末页的后半", func() bool {
		_, ok := h.tt.Find(zh.ReaderPageSecondHalf(3))
		return ok && h.tt.HasText("第 1 话")
	})
}

// 往回翻进还没载完的宽页：先记成后一半，载完判定是宽页就停在后一半
func TestSplitBackIntoUnloadedWidePage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wide, tall := twoTonePNG(t), marginPNG(t, 60, 90, image.Rect(0, 0, 0, 0))
	gate := make(chan struct{})
	h.fake.PageImage = func(_, page int) []byte {
		if page == 1 {
			<-gate
			return wide
		}
		return tall
	}
	defer func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	}()
	h.a.cfg.Reading, h.a.cfg.ReaderSplit = "ltr", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.a.show(2)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("第 2 页", func() bool { return h.tt.HasText("2 / 3") })
	close(gate)
	h.until("载完停在后半", func() bool { _, ok := h.tt.Find(zh.ReaderPageSecondHalf(2)); return ok })
}

// 长条里拆开的宽页滑出窗口释放了图，行高不变，后面的页不跟着挪
func TestSplitStripRowKeepsHeightWhenReleased(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 0)
	h.a.cfg.Reading, h.a.cfg.ReaderSplit, h.a.cfg.ReaderGap = "strip", true, true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("载入", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r.pages[0].image != nil && r.pages[1].image != nil
	})
	h.tt.Frame()
	before, ok := h.tt.Find(zh.ReaderPage(2))
	if !ok {
		t.Fatalf("找不到第 2 页；界面文字 %q", h.tt.Texts())
	}
	h.a.reader.pages[0].image = nil
	h.tt.Frame()
	if after, _ := h.tt.Find(zh.ReaderPage(2)); after.Y != before.Y {
		t.Errorf("释放第 1 页的图后第 2 页从 %v 挪到了 %v", before.Y, after.Y)
	}
}

func TestSplitShots(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 1)
	h.a.cfg.Reading, h.a.cfg.ReaderSplit = "rtl", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("宽页载入", func() bool { return h.a.screen == screenReader && h.a.reader.pages[1].image != nil })
	h.tt.Key(0, ui.KeyPageDown)
	saveShot(t, h, "split-paged.png")
	h.a.setGap(true)
	act(func() { h.a.setMode("strip") })()
	h.a.show(1)
	saveShot(t, h, "split-strip.png")
}

func TestReaderPanelPerDeviceHintAndSplitCopy(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 2, 2
	act(func() { h.a.cfg.Reading = "strip" })()
	act(func() { h.a.cfg.ReaderGap = false })()
	act(func() { h.a.cfg.ReaderCrop = false })()
	act(func() { h.a.cfg.ReaderSplit = false })()
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader opens", func() bool { return h.a.screen == screenReader })
	h.click(zh.ReaderSettings())
	h.until("layout hint in the reader settings panel", func() bool { return h.tt.HasText(zh.ReaderRememberLayoutHint()) })
	if h.tt.HasText(zh.ReaderSeamlessHint()) {
		t.Fatal("seamless strip mode should not show a hint when crop and split are disabled")
	}
	act(func() {
		act(func() { h.a.cfg.ReaderPerDevice = true })()
		act(func() { h.a.cfg.ReaderSplit = true })()
	})()
	h.tt.Frame()
	if !h.tt.HasText(zh.ReaderRememberLayoutPerDeviceHint()) || h.tt.HasText(zh.ReaderRememberLayoutHint()) {
		t.Fatalf("per-device layout still shows the shared-device hint: %q", h.tt.Texts())
	}
	panelTab(h, zh.ReaderTabPicture())
	if !h.tt.HasText(zh.ReaderSeamlessHint()) {
		t.Fatal("split pages should show a hint in seamless strip mode")
	}
}
