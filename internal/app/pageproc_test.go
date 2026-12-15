package app

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// 白底中间一块黑：四周都是白边
func marginPNG(t *testing.T, w, h int, inner image.Rectangle) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{255, 255, 255, 255}
			if (image.Point{x, y}).In(inner) {
				c = color.RGBA{20, 20, 20, 255}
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

// grayMarginPNG 的留白是浅灰，裁边后仍能同白色阅读背景分开，看出实际画出的整页。
func grayMarginPNG(t *testing.T, w, h int, inner image.Rectangle) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{230, 230, 230, 255}
			if (image.Point{x, y}).In(inner) {
				c = color.RGBA{20, 20, 20, 255}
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

func TestCropFindsContent(t *testing.T) {
	data := marginPNG(t, 200, 300, image.Rect(30, 45, 170, 255))
	img, _, _ := image.Decode(bytes.NewReader(data))
	box, ok := contentBox(img)
	if !ok {
		t.Fatal("有白边却说不用裁")
	}
	// 内容 30–170 × 45–255，外留 0.6% 的边
	if box.Min.X < 27 || box.Min.X > 30 || box.Max.X < 170 || box.Max.X > 173 || box.Min.Y < 42 || box.Max.Y > 258 {
		t.Errorf("裁的范围不对：%v", box)
	}
	shown, err := processPage(data, pageLook{crop: true, bright: 100})
	if err != nil {
		t.Fatal(err)
	}
	if shown.w >= 200 || shown.h >= 300 || shown.orig != float32(200)/300 {
		t.Errorf("裁后尺寸 %d×%d、原图比例 %v 不对", shown.w, shown.h, shown.orig)
	}
}

func TestCropKeepsBlankAndTinyMargins(t *testing.T) {
	blank := marginPNG(t, 100, 100, image.Rectangle{})
	img, _, _ := image.Decode(bytes.NewReader(blank))
	if _, ok := contentBox(img); ok {
		t.Error("纯白页被裁了")
	}
	// 只剩一条内容：留下的不到一半，那个方向不裁
	thin := marginPNG(t, 100, 100, image.Rect(0, 48, 100, 52))
	img, _, _ = image.Decode(bytes.NewReader(thin))
	if box, ok := contentBox(img); ok && box.Dy() < 50 {
		t.Errorf("把留白页裁成了一条：%v", box)
	}
}

func TestFiltersFollowCSS(t *testing.T) {
	px := func(l pageLook, r, g, b byte) []byte {
		p := []byte{r, g, b, 255}
		applyFilters(p, l)
		return p[:3]
	}
	if got := px(pageLook{bright: 100, invert: true}, 10, 200, 255); !slices.Equal(got, []byte{245, 55, 0}) {
		t.Errorf("反色：%v", got)
	}
	if got := px(pageLook{bright: 50}, 200, 100, 0); !slices.Equal(got, []byte{100, 50, 0}) {
		t.Errorf("亮度 50%%：%v", got)
	}
	if got := px(pageLook{bright: 100, gray: true}, 255, 0, 0); got[0] != got[1] || got[1] != got[2] || got[0] != 54 {
		t.Errorf("灰度：%v", got)
	}
	if got := px(pageLook{bright: 100, warm: 60}, 128, 128, 128); !(got[0] > got[1] && got[1] > got[2]) {
		t.Errorf("暖色没往黄褐偏：%v", got)
	}
	if !(pageLook{bright: 100}).plain() || (pageLook{bright: 100, warm: 5}).plain() {
		t.Error("plain 判断不对")
	}
}

func TestInvertKeepsTranslucentColor(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+3] = 128 // 半透明黑
	}
	out, _ := lookImage(img, pageLook{bright: 100, invert: true}, 1)
	if got := out.NRGBAAt(0, 0); got != (color.NRGBA{255, 255, 255, 128}) {
		t.Errorf("半透明黑反色应是半透明白：%v", got)
	}
}

func TestUnsizedSpreadIsNotChapterEnd(t *testing.T) {
	r := &reader{cfg: &config{}, layout: layout{mode: "rtl", dir: "rtl", twoUp: true}}
	r.pages = spreadPages([]float32{0.7, 0, 0})
	r.index, r.lastVisible = 1, 1
	if r.atEnd() {
		t.Error("第 2 页尺寸未知，2-3 页的配对只是暂定，不该算读到底")
	}
	r.pages[1].orig, r.pages[2].orig = 0.7, 0.7
	if !r.atEnd() {
		t.Error("两页都是窄页，这一屏含末页，应算读到底")
	}
}

func spreadPages(chapters ...[]float32) []page {
	var ps []page
	for ch, aspects := range chapters {
		for n, a := range aspects {
			ps = append(ps, page{step: ch, num: n, total: len(aspects), orig: a})
		}
	}
	return ps
}

func TestSpreadsPairPages(t *testing.T) {
	ps := spreadPages([]float32{0.7, 0.7, 0.7, 1.5, 0.7, 0.7}, []float32{0.7, 0.7})
	got := chapterSpreads(ps, true, true, 2)
	want := [][]int{{0}, {1, 2}, {3}, {4, 5}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("首页单独、宽页独占：%v", got)
	}
	got = chapterSpreads(ps, true, false, 0)
	want = [][]int{{0, 1}, {2}, {3}, {4, 5}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("首页不单独：%v", got)
	}
	// 不跨话配对
	if s := spreadFrom(ps, true, false, 5); !slices.Equal(s, []int{5}) {
		t.Errorf("跨话配了对：%v", s)
	}
	if s := chapterSpreads(ps, true, true, 7); !slices.EqualFunc(s, [][]int{{6}, {7}}, slices.Equal) {
		t.Errorf("下一话：%v", s)
	}
}

func TestSpreadPinAndPrev(t *testing.T) {
	ps := spreadPages([]float32{0.7, 0.7, 0.7, 0.7, 0.7})
	// 从第 2 页落脚翻到的 [2 3] 和全局的 [1 2] [3 4] 错一位，钉住后照旧显示
	if s := pickSpread(ps, true, true, 2, []int{2, 3}); !slices.Equal(s, []int{2, 3}) {
		t.Errorf("钉子没生效：%v", s)
	}
	if s := pickSpread(ps, true, true, 2, nil); !slices.Equal(s, []int{1, 2}) {
		t.Errorf("没钉子时按全局：%v", s)
	}
	// 往前一屏只取比当前屏小的页
	if s := prevOf(ps, true, true, []int{2, 3}); !slices.Equal(s, []int{1}) {
		t.Errorf("往前一屏：%v", s)
	}
	if prevOf(ps, true, true, []int{0}) != nil {
		t.Error("第一页还有前一屏")
	}
	// 宽页混进钉子就不认
	ps[3].orig = 1.5
	if s := pickSpread(ps, true, true, 2, []int{2, 3}); !slices.Equal(s, []int{1, 2}) {
		t.Errorf("宽页钉子没作废：%v", s)
	}
}

func TestDoublePageTurnsBySpread(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading, h.a.cfg.ReaderDouble = "rtl", true
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.until("首页单独", func() bool { return h.tt.HasText("1 / 5") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 2-3 页", func() bool { return h.tt.HasText("2-3 / 5") })
	h.until("两页都载入", func() bool { return h.a.reader.pages[1].image != nil && h.a.reader.pages[2].image != nil })
	h.tt.Frame()
	// 右到左：页码大的在左边
	p2, _ := h.tt.Find(zh.ReaderPage(2))
	p3, _ := h.tt.Find(zh.ReaderPage(3))
	if p3.X >= p2.X {
		t.Errorf("右到左时第 3 页该在左边：%v %v", p2, p3)
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 4-5 页", func() bool { return h.tt.HasText("4-5 / 5") })
	// 图没载完时配对只是暂定，不算读到底
	h.until("末屏载入", func() bool { return h.a.reader.pages[3].image != nil && h.a.reader.pages[4].image != nil })
	if !h.a.reader.atEnd() {
		t.Error("末页在这一屏里却不算读到底")
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.until("往回一屏", func() bool { return h.tt.HasText("2-3 / 5") })
}

func TestFilterChangeReprocessesWithoutRefetch(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.until("窗口里的页都载完", func() bool {
		r := h.a.reader
		lo, hi := r.window()
		for i := max(0, lo); i <= min(hi, len(r.pages)-1); i++ {
			if r.pages[i].image == nil {
				return false
			}
		}
		return len(r.pages) == 6 && !r.pages[hi].loading
	})
	before, old := h.fake.ImageRequests(), h.a.reader.pages[0].image
	h.a.setFilters(100, 0, true, false)
	h.until("按灰度重做", func() bool {
		p := h.a.reader.pages[0]
		return p.image != old && p.image != nil && p.look.gray
	})
	if got := h.fake.ImageRequests(); got != before {
		t.Errorf("改滤镜又下载了 %d 张", got-before)
	}
	if !savedConfig(h).ReaderGray {
		t.Error("灰度没存下")
	}
}

func TestFilterChangeKeepsInFlightDownload(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	img := marginPNG(t, 120, 600, image.Rect(10, 150, 110, 450))
	gate := make(chan struct{})
	var mu sync.Mutex
	got := map[[2]int]int{}
	h.fake.PageImage = func(ch, n int) []byte {
		<-gate
		mu.Lock()
		got[[2]int{ch, n}]++
		mu.Unlock()
		return img
	}
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("第一页在下载", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].loading })
	h.a.setFilters(100, 0, true, false)
	close(gate)
	h.until("按灰度载出", func() bool { p := h.a.reader.pages[0]; return p.image != nil && p.look.gray })
	h.settle()
	mu.Lock()
	defer mu.Unlock()
	for k, n := range got {
		if n > 1 {
			t.Errorf("章节 %d 第 %d 页下载了 %d 次", k[0], k[1]+1, n)
		}
	}
}

// 从载完的页跳到没载完的页，载完时回到起点（顶上），不沿用上一页的偏移判断
func TestJumpToUnloadedPageStartsAtTop(t *testing.T) {
	r := &reader{cfg: &config{}, mode: "ltr", fit: "width", zoom: 1, viewW: 800, viewH: 600}
	r.pages = []page{{num: 0, total: 2, aspect: 0.5, width: 400}, {num: 1, total: 2}}
	a := &app{reader: r}
	r.settlePan()
	r.index = 1
	a.resetZoom()
	r.pages[1].aspect, r.pages[1].width = 0.4, 400 // 载完前没画过一帧
	r.settlePan()
	if want := (800/float32(0.4) - 600) / 2; r.panY != want {
		t.Errorf("该停在顶上（panY=%v），实际 %v", want, r.panY)
	}
}

func TestPartialDoubleSpreadStartsEveryLayoutAtTop(t *testing.T) {
	r := &reader{cfg: &config{ReaderOffset: "off"}, mode: "ltr", twoUp: true, fit: "width", zoom: 1, viewW: 1200, viewH: 700}
	r.pages = []page{{num: 0, total: 2}, {num: 1, total: 2}}
	r.settlePan()

	r.pages[0].aspect, r.pages[0].width = 0.5, 600
	r.settlePan()
	if want := float32(250); abs(r.panY-want) > 0.5 {
		t.Errorf("一页先用平均比例补位时该停在顶上（panY=%v），实际 %v", want, r.panY)
	}

	r.pages[1].aspect, r.pages[1].width = 0.4, 480
	r.settlePan()
	if want := (float32(1200)/0.9 - 700) / 2; abs(r.panY-want) > 0.5 {
		t.Errorf("两页比例齐全后该重新停在顶上（panY=%v），实际 %v", want, r.panY)
	}
}

func TestCropKeepsFittedPageInView(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	margins := marginPNG(t, 120, 600, image.Rect(10, 150, 110, 450))
	h.fake.PageImage = func(int, int) []byte { return margins }
	act(func() { h.a.cfg.Reading, h.a.cfg.ReaderFit = "ltr", "width" })()
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("第一页载入", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].image != nil })
	h.tt.Frame()
	r := h.a.reader
	_, tall := r.shownSize()
	r.panY = -(tall - r.viewH) / 2 // 看到底
	act(func() { h.a.setCrop(true) })()
	h.until("裁好", func() bool { return r.pages[0].look.crop && r.pages[0].aspect > 0.25 })
	h.tt.Frame()
	_, short := r.shownSize()
	if lim := (short - r.viewH) / 2; r.panY < -lim-0.5 || r.panY > lim+0.5 {
		t.Errorf("裁边后偏移 %v 超出范围 ±%v，页面跑出窗口", r.panY, lim)
	}
}

func TestDoublePageCropUsesSharedHeight(t *testing.T) {
	pages := []struct {
		w, h int
		ink  image.Rectangle
	}{
		{900, 1400, image.Rect(20, 220, 880, 1180)},
		{800, 1200, image.Rect(100, 80, 700, 1120)},
	}
	images := make([][]byte, len(pages))
	for i, p := range pages {
		images[i] = grayMarginPNG(t, p.w, p.h, p.ink)
	}
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 2, 6
	h.fake.PageImage = func(_, page int) []byte { return images[page%len(images)] }
	act(func() {
		h.a.cfg.Reading, h.a.cfg.ReaderFit, h.a.cfg.ReaderBg = "ltr", "width", "white"
		h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = true, "off"
	})()
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("两页先载入", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && len(r.pages) >= 2 &&
			r.pages[0].image != nil && r.pages[1].image != nil
	})
	assertSharedPageHeight(t, h, 0, 1, false)

	act(func() { h.a.setCrop(true) })()
	h.until("两页分别裁好", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && len(r.pages) >= 2 &&
			r.pages[0].image != nil && r.pages[0].look.crop &&
			r.pages[1].image != nil && r.pages[1].look.crop
	})
	assertSharedPageHeight(t, h, 0, 1, true)

	for _, fit := range []string{"screen", "width", "height", "original"} {
		act(func() { h.a.setFit(fit) })()
		h.until("换成"+fit, func() bool { return h.a.reader.fit == fit })
		assertSharedPageHeight(t, h, 0, 1, true)
	}
	act(func() { h.a.setFit("width") })()
	h.until("回到适应宽度", func() bool { return h.a.reader.fit == "width" })

	act(func() { h.a.setMode("rtl") })()
	h.until("从右往左", func() bool { return h.a.reader.mode == "rtl" })
	assertSharedPageHeight(t, h, 0, 1, true)

	h.widen(720)
	assertSharedPageHeight(t, h, 0, 1, true)

	act(func() { h.a.reader.zoomAt(h.a.reader.viewW/2, h.a.reader.viewH/2, 1.5) })()
	h.tt.Frame()
	assertEqualPageFrames(t, h, 0, 1)

	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 3-4 页", func() bool { return h.tt.HasText("3-4 / 6") })
	h.until("两页裁好", func() bool {
		r := h.a.reader
		return len(r.pages) >= 4 && r.pages[2].image != nil && r.pages[2].look.crop &&
			r.pages[3].image != nil && r.pages[3].look.crop
	})
	assertSharedPageHeight(t, h, 2, 3, true)

	cropped := [2]*ui.Bitmap{h.a.reader.pages[2].image, h.a.reader.pages[3].image}
	act(func() { h.a.setCrop(false) })()
	h.until("两页恢复整页", func() bool {
		r := h.a.reader
		return r.pages[2].image != nil && !r.pages[2].look.crop && r.pages[2].image != cropped[0] &&
			r.pages[3].image != nil && !r.pages[3].look.crop && r.pages[3].image != cropped[1]
	})
	assertSharedPageHeight(t, h, 2, 3, false)
}

func TestDoublePageCropSettlesAfterAsyncPage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 2, 3
	pages := map[int][]byte{
		0: grayMarginPNG(t, 900, 1400, image.Rect(20, 220, 880, 1180)),
		1: grayMarginPNG(t, 800, 1200, image.Rect(100, 80, 700, 1120)),
	}
	gate := make(chan struct{})
	var releaseOnce sync.Once
	releaseGate := func() { releaseOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)
	h.fake.PageImage = func(_, page int) []byte {
		if page == 1 {
			<-gate
		}
		return pages[page]
	}
	act(func() {
		h.a.cfg.Reading, h.a.cfg.ReaderFit, h.a.cfg.ReaderBg = "ltr", "width", "white"
		h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset, h.a.cfg.ReaderCrop = true, "off", true
	})()
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("第一页与第二页占位", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && len(r.pages) >= 2 &&
			r.pages[0].image != nil && r.pages[1].loading
	})
	h.tt.Frame()
	first, ok := h.a.reader.pageBounds(h.a.reader.key(h.a.reader.pages[0]))
	if !ok {
		t.Fatal("第一页没排好")
	}
	if got := pageVisualBounds(h, first).Dy(); got < int(first.H)-2 {
		t.Fatalf("第二页载入前，第一页只画了 %d 高，少于共享框 %v", got, first.H)
	}
	releaseGate()
	h.until("第二页裁好", func() bool {
		r := h.a.reader
		return len(r.pages) >= 2 && r.pages[1].image != nil && r.pages[1].look.crop
	})
	assertSharedPageHeight(t, h, 0, 1, true)
}

func assertSharedPageHeight(t *testing.T, h *harness, first, second int, crop bool) {
	t.Helper()
	h.tt.Frame()
	a, b := assertEqualPageFrames(t, h, first, second)
	r := h.a.reader
	for i, box := range []ui.Rect{a, b} {
		p := r.pages[first+i]
		if p.look.crop != crop {
			t.Fatalf("第 %d 页裁边状态 %v，应为 %v", first+i+1, p.look.crop, crop)
		}
		if abs(box.W/box.H-p.aspect) > 0.001 {
			t.Errorf("第 %d 页画框比例 %v，图片比例 %v", first+i+1, box.W/box.H, p.aspect)
		}
	}
	if !crop {
		return
	}
	if a.Y < -1 || b.Y < -1 || a.Y+a.H > r.viewH+1 || b.Y+b.H > r.viewH+1 {
		return
	}
	shot := h.tt.Image()
	bg := readerBackground(lightTheme, "white")
	rgb := color.RGBA{bg.R, bg.G, bg.B, 255}
	va, vb := pageVisualBoundsAt(shot, a, rgb), pageVisualBoundsAt(shot, b, rgb)
	if va.Empty() || vb.Empty() {
		t.Fatalf("截图里找不到两页：%v %v", va, vb)
	}
	if abs(float32(va.Min.Y-vb.Min.Y)) > 1 || abs(float32(va.Dy()-vb.Dy())) > 1 {
		t.Fatalf("实际画出的两页上下边界不同：%v %v", va, vb)
	}
	if va.Dy() < int(a.H)-2 || vb.Dy() < int(b.H)-2 {
		t.Fatalf("页图没有铺满等高画框：%v %v", va, vb)
	}
}

func pageVisualBounds(h *harness, box ui.Rect) image.Rectangle {
	h.t.Helper()
	bg := readerBackground(lightTheme, "white")
	return pageVisualBoundsAt(h.tt.Image(), box, color.RGBA{bg.R, bg.G, bg.B, 255})
}

func pageVisualBoundsAt(shot *image.RGBA, box ui.Rect, bg color.RGBA) image.Rectangle {
	out := image.Rectangle{Min: image.Pt(int(box.X+box.W), int(box.Y+box.H))}
	near := func(a, b uint8) bool {
		d := int(a) - int(b)
		return d >= -1 && d <= 1
	}
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		for x := int(box.X); x < int(box.X+box.W); x++ {
			c := color.NRGBAModel.Convert(shot.At(x, y)).(color.NRGBA)
			if !near(c.R, bg.R) || !near(c.G, bg.G) || !near(c.B, bg.B) {
				out = out.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return out
}

func assertEqualPageFrames(t *testing.T, h *harness, first, second int) (ui.Rect, ui.Rect) {
	t.Helper()
	r := h.a.reader
	a, ok1 := r.pageBounds(r.key(r.pages[first]))
	b, ok2 := r.pageBounds(r.key(r.pages[second]))
	if !ok1 || !ok2 {
		t.Fatalf("两页没排好：%v %v", a, b)
	}
	if abs(a.Y-b.Y) > 0.5 || abs(a.H-b.H) > 0.5 {
		t.Fatalf("双页上下边界不同：%+v %+v", a, b)
	}
	if abs(a.W-b.W) < 1 {
		t.Fatalf("两张不同比例的页画成了同宽，样本没有覆盖问题：%+v %+v", a, b)
	}
	return a, b
}

func TestDoublePinClearedOnChapterSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading, h.a.cfg.ReaderDouble = "ltr", true
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 2-3 页", func() bool { return h.tt.HasText("2-3 / 5") })
	h.tt.Key(0, ui.KeyBracketRight)
	h.until("换到第 2 话", func() bool { return h.a.reader.chapterIndex(h.a.reader.index) == 1 })
	if r := h.a.reader; r.pin != nil {
		t.Errorf("换话后还留着旧钉子 %v", r.pin)
	}
}

func TestDoubleLastSpreadMarksRead(t *testing.T) {
	h := progressHarness(t, 2)
	h.a.cfg.ReaderDouble = true
	h.fake.Pages = 3
	ch3 := apitest.ChapterID(2, 3)
	h.read("第 3 话")
	h.until("首页单独", func() bool { return h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 2-3 页", func() bool { return h.tt.HasText("2-3 / 3") })
	h.until("末页在这一屏里，标已读", func() bool { return h.fake.ChapterState(ch3).Read })
}

// 前面的页晚到尺寸让全局配对错开后，钉住的一屏照样按显示的那屏记进度
func TestPinnedSpreadTracksShownPages(t *testing.T) {
	h := progressHarness(t, 2)
	h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = true, "off"
	h.fake.Pages = 6
	ch3 := apitest.ChapterID(2, 3)
	h.read("第 3 话")
	h.until("第 1-2 页", func() bool { return h.tt.HasText("1-2 / 6") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 3-4 页", func() bool { return h.tt.HasText("3-4 / 6") })
	r := h.a.reader
	h.until("这一话都载完", func() bool {
		return !slices.ContainsFunc(r.pages, func(p page) bool { return r.stepOf(p) == r.cur && p.image == nil })
	})
	r.pages[slices.IndexFunc(r.pages, func(p page) bool { return r.stepOf(p) == r.cur })].orig = 2 // 第 1 页其实是跨页
	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 5-6 页", func() bool { return h.tt.HasText("5-6 / 6") })
	h.until("末页这一屏显示了，标已读", func() bool { return h.fake.ChapterState(ch3).Read })
}

func TestPageControlsThroughUI(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", "第 1 话 · 已读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("第 2 页", func() bool { return h.tt.HasText("2 / 5") })
	h.click(zh.ReaderSettings())
	h.until("面板", func() bool { return h.tt.HasText(zh.ReaderDoublePage()) })
	panelClick(h, zh.ReaderDoublePage())
	h.until("双页", func() bool { return h.a.reader.twoUp && h.tt.HasText("2-3 / 5") })
	panelTab(h, zh.ReaderTabPicture())
	panelClick(h, zh.ReaderWarmth()) // 滚进可见区
	slider, ok := h.tt.AccessByRole(ui.RoleSlider, zh.ReaderWarmth())
	if !ok {
		t.Fatal("找不到暖色滑条")
	}
	at := slider.Bounds.Center()
	before := h.a.cfg.ReaderWarm
	r := h.a.reader
	rev, looks := r.upscaleRev, r.lookRev
	h.tt.PressButton(at, 0, 1)
	at.X -= 30
	h.tt.MoveTo(at)
	if !r.previewing || r.warm == 0 || r.upscaleRev != rev || r.lookRev != looks || h.a.cfg.ReaderWarm != before {
		t.Fatalf("拖动暖色滑条应只预览 preview=%v warm=%v cfg=%d->%d rev=%d->%d", r.previewing, r.warm, before, h.a.cfg.ReaderWarm, rev, r.upscaleRev)
	}
	h.tt.ReleaseButton(at, 0)
	// 提交改的是 look，只提交一次；改观感不重置超分（见 relookReaderUpscale）
	if r.previewing || r.look.warm == 0 || r.lookRev != looks+1 || r.upscaleRev != rev {
		t.Fatal("松手应只提交一次")
	}
	h.tt.Frame()
	if h.a.cfg.ReaderWarm == 0 || !savedConfig(h).look(false).filtered() {
		t.Errorf("拖暖色滑条没改到：%d", h.a.cfg.ReaderWarm)
	}
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	act(h.a.leaveReader)()
	h.settle()
	h.openSettings(zh.SettingsTabRead())
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 900, false, 0)
	h.tt.Frame()
	// 面板里拖出的暖色在设置页的滑块旁原样显示
	if warm := strconv.Itoa(h.a.cfg.ReaderWarm) + "%"; !h.tt.HasText(warm) {
		t.Errorf("设置页没显示面板里设的暖色 %s", warm)
	}
	el, ok := h.tt.AccessByRole(ui.RoleSlider, zh.SettingsFilterBrightness())
	if !ok {
		t.Fatal("设置页亮度应是滑块")
	}
	h.tt.ClickAt(ui.Point{X: el.Bounds.X + el.Bounds.W/2, Y: el.Bounds.Y + el.Bounds.H/2})
	h.tt.Frame()
	if b := savedConfig(h).bright(); b >= 100 || b < 30 {
		t.Errorf("设置页亮度没存下：%d", b)
	}
}

// 超分结果直接以像素做成页面位图，尺寸与原图比例要与先编成 PNG 再走 processPage 的老路一样。
func TestProcessImageMatchesProcessPage(t *testing.T) {
	data := marginPNG(t, 200, 300, image.Rect(30, 45, 170, 255))
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, look := range []pageLook{{bright: 100}, {crop: true, bright: 100}, {bright: 70, warm: 20, gray: true}} {
		want, err := processPage(data, look)
		if err != nil {
			t.Fatal(err)
		}
		got := processImage(img, look)
		if got.bmp == nil || got.w != want.w || got.h != want.h || got.orig != want.orig {
			t.Errorf("%+v：像素直出 %d×%d %v，老路 %d×%d %v", look, got.w, got.h, got.orig, want.w, want.h, want.orig)
		}
	}
}

// lookBitmap 对全不透明的页直接把 NRGBA 字节当 RGBA 用：这依赖两者在 A=255 时逐字节相同，
// 即与 NewBitmap 原本的换算（draw.Src 画到 RGBA）结果一致。
func TestOpaqueNRGBAIsRGBA(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 256, 3))
	for x := range 256 {
		src.SetNRGBA(x, 0, color.NRGBA{uint8(x), uint8(255 - x), uint8(x * 7), 255})
		src.SetNRGBA(x, 1, color.NRGBA{uint8(x * 3), uint8(x), 0, 255})
		src.SetNRGBA(x, 2, color.NRGBA{255, uint8(x * 5), uint8(x), 255})
	}
	dst := image.NewRGBA(src.Rect)
	draw.Draw(dst, dst.Rect, src, image.Point{}, draw.Src)
	if !bytes.Equal(dst.Pix, src.Pix) {
		t.Fatal("全不透明时 NRGBA 换成 RGBA 改了字节")
	}
	src.Pix[3] = 254
	if src.Opaque() {
		t.Fatal("有一点透明就不能当 RGBA 用")
	}
}
