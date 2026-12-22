package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// Draw a black block surrounded by white margins.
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

// grayMarginPNG uses light gray margins so the actual drawn page is distinguishable against the white reader background after cropping.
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
		t.Fatal("Crop did not detect the white margins")
	}
	// The content spans 30–170 by 45–255 with 0.6 percent margin left around it.
	if box.Min.X < 27 || box.Min.X > 30 || box.Max.X < 170 || box.Max.X > 173 || box.Min.Y < 42 || box.Max.Y > 258 {
		t.Errorf("Incorrect crop bounds: %v", box)
	}
	shown, err := processPage(data, pageLook{crop: true, bright: 100})
	if err != nil {
		t.Fatal(err)
	}
	if shown.w >= 200 || shown.h >= 300 || shown.orig != float32(200)/300 {
		t.Errorf("Incorrect cropped size %dx%d or original aspect ratio %v", shown.w, shown.h, shown.orig)
	}
}

func TestCropKeepsBlankAndTinyMargins(t *testing.T) {
	blank := marginPNG(t, 100, 100, image.Rectangle{})
	img, _, _ := image.Decode(bytes.NewReader(blank))
	if _, ok := contentBox(img); ok {
		t.Error("A completely white page was cropped")
	}
	// Only a strip of content remains. If trimming would leave less than half, do not crop on that axis.
	thin := marginPNG(t, 100, 100, image.Rect(0, 48, 100, 52))
	img, _, _ = image.Decode(bytes.NewReader(thin))
	if box, ok := contentBox(img); ok && box.Dy() < 50 {
		t.Errorf("Page with white space was cropped to a strip: %v", box)
	}
}

func TestFiltersFollowCSS(t *testing.T) {
	px := func(l pageLook, r, g, b byte) []byte {
		p := []byte{r, g, b, 255}
		applyFilters(p, l)
		return p[:3]
	}
	if got := px(pageLook{bright: 100, invert: true}, 10, 200, 255); !slices.Equal(got, []byte{245, 55, 0}) {
		t.Errorf("Inverted color: %v", got)
	}
	if got := px(pageLook{bright: 50}, 200, 100, 0); !slices.Equal(got, []byte{100, 50, 0}) {
		t.Errorf("50%% brightness: %v", got)
	}
	if got := px(pageLook{bright: 100, gray: true}, 255, 0, 0); got[0] != got[1] || got[1] != got[2] || got[0] != 54 {
		t.Errorf("Grayscale: %v", got)
	}
	if got := px(pageLook{bright: 100, warm: 60}, 128, 128, 128); !(got[0] > got[1] && got[1] > got[2]) {
		t.Errorf("Warm filter did not shift toward sepia: %v", got)
	}
	if !(pageLook{bright: 100}).plain() || (pageLook{bright: 100, warm: 5}).plain() {
		t.Error("Incorrect plain filter detection")
	}
}

func TestInvertKeepsTranslucentColor(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i+3] = 128 // Semitransparent black.
	}
	out, _ := lookImage(img, pageLook{bright: 100, invert: true}, 1)
	if got := out.NRGBAAt(0, 0); got != (color.NRGBA{255, 255, 255, 128}) {
		t.Errorf("Inverting translucent black should produce translucent white: %v", got)
	}
}

func TestUnsizedSpreadIsNotChapterEnd(t *testing.T) {
	r := &reader{cfg: &config{}, layout: layout{mode: "rtl", dir: "rtl", twoUp: true}}
	r.pages = spreadPages([]float32{0.7, 0, 0})
	r.index, r.lastVisible = 1, 1
	if r.atEnd() {
		t.Error("Page 2 is unsized, so pairing pages 2 and 3 is provisional and should not count as reaching the end")
	}
	r.pages[1].orig, r.pages[2].orig = 0.7, 0.7
	if !r.atEnd() {
		t.Error("Both pages are narrow and this spread contains the last page, so it should count as reaching the end")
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
		t.Errorf("First page should stand alone and each wide page should use its own spread: %v", got)
	}
	got = chapterSpreads(ps, true, false, 0)
	want = [][]int{{0, 1}, {2}, {3}, {4, 5}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("First page did not stand alone: %v", got)
	}
	// Do not pair across chapters.
	if s := spreadFrom(ps, true, false, 5); !slices.Equal(s, []int{5}) {
		t.Errorf("Paired pages across a chapter boundary: %v", s)
	}
	if s := chapterSpreads(ps, true, true, 7); !slices.EqualFunc(s, [][]int{{6}, {7}}, slices.Equal) {
		t.Errorf("Next chapter: %v", s)
	}
}

func TestSpreadPinAndPrev(t *testing.T) {
	ps := spreadPages([]float32{0.7, 0.7, 0.7, 0.7, 0.7})
	// A turn from page 2 yields [2 3], offset from the global pairs [1 2] and [3 4]. Keep the displayed pair when pinned.
	if s := pickSpread(ps, true, true, 2, []int{2, 3}); !slices.Equal(s, []int{2, 3}) {
		t.Errorf("Spread pin was not applied: %v", s)
	}
	if s := pickSpread(ps, true, true, 2, nil); !slices.Equal(s, []int{1, 2}) {
		t.Errorf("A spread without a pin should use the global settings: %v", s)
	}
	// The preceding spread may use only page numbers lower than those in the current spread.
	if s := prevOf(ps, true, true, []int{2, 3}); !slices.Equal(s, []int{1}) {
		t.Errorf("Previous spread: %v", s)
	}
	if prevOf(ps, true, true, []int{0}) != nil {
		t.Error("There should be no previous spread on the first page")
	}
	// Reject a pinned pair that includes a wide page.
	ps[3].orig = 1.5
	if s := pickSpread(ps, true, true, 2, []int{2, 3}); !slices.Equal(s, []int{1, 2}) {
		t.Errorf("Pin on a wide page was not invalidated: %v", s)
	}
}

func TestDoublePageTurnsBySpread(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading, h.a.cfg.ReaderDouble = "rtl", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.until("first page on its own", func() bool { return h.tt.HasText("1 / 5") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("pages 2 and 3", func() bool { return h.tt.HasText("2-3 / 5") })
	h.until("both pages loaded", func() bool { return h.a.reader.pages[1].image != nil && h.a.reader.pages[2].image != nil })
	h.tt.Frame()
	// For right-to-left reading, the higher page number is on the left.
	p2, _ := h.tt.Find(zh.ReaderPage(2))
	p3, _ := h.tt.Find(zh.ReaderPage(3))
	if p3.X >= p2.X {
		t.Errorf("Page 3 should be on the left in right-to-left mode: %v %v", p2, p3)
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("pages 4 and 5", func() bool { return h.tt.HasText("4-5 / 5") })
	// Pairing remains tentative until the images load; do not count it as reaching the end.
	h.until("last screen loaded", func() bool { return h.a.reader.pages[3].image != nil && h.a.reader.pages[4].image != nil })
	if !h.a.reader.atEnd() {
		t.Error("The spread includes the final page but was not counted as reaching the end")
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.until("one screen back", func() bool { return h.tt.HasText("2-3 / 5") })
}

func TestFilterChangeReprocessesWithoutRefetch(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("all visible pages loaded", func() bool {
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
	h.until("reprocess using grayscale", func() bool {
		p := h.a.reader.pages[0]
		return p.image != old && p.image != nil && p.look.gray
	})
	if got := h.fake.ImageRequests(); got != before {
		t.Errorf("Changing the filter downloaded %d more images", got-before)
	}
	if h.a.readerOverrides()["gray"] != prefOn || savedConfig(h).ReaderGray {
		t.Error("Grayscale should be kept for this work only")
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
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page downloading", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].loading })
	h.a.setFilters(100, 0, true, false)
	close(gate)
	h.until("grayscale result loaded", func() bool { p := h.a.reader.pages[0]; return p.image != nil && p.look.gray })
	h.settle()
	mu.Lock()
	defer mu.Unlock()
	for k, n := range got {
		if n > 1 {
			t.Errorf("Chapter %d page %d was downloaded %d times", k[0], k[1]+1, n)
		}
	}
}

// After jumping from a loaded page to an unloaded one, start at the top once it loads; do not reuse the former page's offset.
func TestJumpToUnloadedPageStartsAtTop(t *testing.T) {
	r := &reader{cfg: &config{}, mode: "ltr", fit: "width", zoom: 1, viewW: 800, viewH: 600}
	r.pages = []page{{num: 0, total: 2, aspect: 0.5, width: 400}, {num: 1, total: 2}}
	a := &app{reader: r}
	r.settlePan()
	r.index = 1
	a.resetZoom()
	r.pages[1].aspect, r.pages[1].width = 0.4, 400 // No frame was drawn before loading completed.
	r.settlePan()
	if want := (800/float32(0.4) - 600) / 2; r.panY != want {
		t.Errorf("Expected the page to start at the top (panY=%v); got %v", want, r.panY)
	}
}

func TestPartialDoubleSpreadStartsEveryLayoutAtTop(t *testing.T) {
	r := &reader{cfg: &config{ReaderOffset: "off"}, mode: "ltr", twoUp: true, fit: "width", zoom: 1, viewW: 1200, viewH: 700}
	r.pages = []page{{num: 0, total: 2}, {num: 1, total: 2}}
	r.settlePan()

	r.pages[0].aspect, r.pages[0].width = 0.5, 600
	r.settlePan()
	if want := float32(250); abs(r.panY-want) > 0.5 {
		t.Errorf("With one page using the average aspect ratio as a placeholder, expected to be at the top (panY=%v); got %v", want, r.panY)
	}

	r.pages[1].aspect, r.pages[1].width = 0.4, 480
	r.settlePan()
	if want := (float32(1200)/0.9 - 700) / 2; abs(r.panY-want) > 0.5 {
		t.Errorf("After both aspect ratios become known, expected the spread to return to the top (panY=%v); got %v", want, r.panY)
	}
}

func TestCropKeepsFittedPageInView(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	margins := marginPNG(t, 120, 600, image.Rect(10, 150, 110, 450))
	h.fake.PageImage = func(int, int) []byte { return margins }
	act(func() { h.a.cfg.Reading, h.a.cfg.ReaderFit = "ltr", "width" })()
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page loaded", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].image != nil })
	h.tt.Frame()
	r := h.a.reader
	_, tall := r.shownSize()
	r.panY = -(tall - r.viewH) / 2 // At the bottom.
	act(func() { h.a.setCrop(true) })()
	h.until("crop completed", func() bool { return r.pages[0].look.crop && r.pages[0].aspect > 0.25 })
	h.tt.Frame()
	_, short := r.shownSize()
	if lim := (short - r.viewH) / 2; r.panY < -lim-0.5 || r.panY > lim+0.5 {
		t.Errorf("After cropping edges, offset %v exceeds the range of plus or minus %v and pushes the page out of the window", r.panY, lim)
	}
}

func TestDoublePageCropUsesSharedHeight(t *testing.T) {
	heavyTest(t)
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
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("both pages loaded first", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && len(r.pages) >= 2 &&
			r.pages[0].image != nil && r.pages[1].image != nil
	})
	assertSharedPageHeight(t, h, 0, 1, false)

	act(func() { h.a.setCrop(true) })()
	h.until("both pages cropped separately", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && len(r.pages) >= 2 &&
			r.pages[0].image != nil && r.pages[0].look.crop &&
			r.pages[1].image != nil && r.pages[1].look.crop
	})
	assertSharedPageHeight(t, h, 0, 1, true)

	for _, fit := range []string{"screen", "width", "height", "original"} {
		act(func() { h.a.setFit(fit) })()
		h.until("switch to"+fit, func() bool { return h.a.reader.fit == fit })
		assertSharedPageHeight(t, h, 0, 1, true)
	}
	act(func() { h.a.setFit("width") })()
	h.until("fit-to-width restored", func() bool { return h.a.reader.fit == "width" })

	act(func() { h.a.setMode("rtl") })()
	h.until("right to left", func() bool { return h.a.reader.mode == "rtl" })
	assertSharedPageHeight(t, h, 0, 1, true)

	h.widen(720)
	assertSharedPageHeight(t, h, 0, 1, true)

	act(func() { h.a.reader.zoomAt(h.a.reader.viewW/2, h.a.reader.viewH/2, 1.5) })()
	h.tt.Frame()
	assertEqualPageFrames(t, h, 0, 1)

	h.tt.Key(0, ui.KeyPageDown)
	h.until("pages 3 and 4", func() bool { return h.tt.HasText("3-4 / 6") })
	h.until("both pages cropped", func() bool {
		r := h.a.reader
		return len(r.pages) >= 4 && r.pages[2].image != nil && r.pages[2].look.crop &&
			r.pages[3].image != nil && r.pages[3].look.crop
	})
	assertSharedPageHeight(t, h, 2, 3, true)

	cropped := [2]*ui.Bitmap{h.a.reader.pages[2].image, h.a.reader.pages[3].image}
	act(func() { h.a.setCrop(false) })()
	h.until("both full pages restored", func() bool {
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
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page and second-page placeholder", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && len(r.pages) >= 2 &&
			r.pages[0].image != nil && r.pages[1].loading
	})
	h.tt.Frame()
	first, ok := h.a.reader.pageBounds(h.a.reader.key(h.a.reader.pages[0]))
	if !ok {
		t.Fatal("First page was not laid out")
	}
	if got := pageVisualBounds(h, first).Dy(); got < int(first.H)-2 {
		t.Fatalf("Before the second page loaded, the first page rendered at height %d, below shared frame height %v", got, first.H)
	}
	releaseGate()
	h.until("second page cropped", func() bool {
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
			t.Fatalf("Page %d crop state %v, want %v", first+i+1, p.look.crop, crop)
		}
		if abs(box.W/box.H-p.aspect) > 0.001 {
			t.Errorf("Page %d frame aspect ratio %v, image aspect ratio %v", first+i+1, box.W/box.H, p.aspect)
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
		t.Fatalf("Could not find both pages in the screenshot: %v %v", va, vb)
	}
	if abs(float32(va.Min.Y-vb.Min.Y)) > 1 || abs(float32(va.Dy()-vb.Dy())) > 1 {
		t.Fatalf("Rendered pages have different top or bottom edges: %v %v", va, vb)
	}
	if va.Dy() < int(a.H)-2 || vb.Dy() < int(b.H)-2 {
		t.Fatalf("Page images did not fill their equal-height frames: %v %v", va, vb)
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
		t.Fatalf("Both pages were not laid out correctly: %v %v", a, b)
	}
	if abs(a.Y-b.Y) > 0.5 || abs(a.H-b.H) > 0.5 {
		t.Fatalf("Two-page spread has mismatched top or bottom edges: %+v %+v", a, b)
	}
	if abs(a.W-b.W) < 1 {
		t.Fatalf("Images with different aspect ratios rendered at the same width; the sample did not cover the issue: %+v %+v", a, b)
	}
	return a, b
}

func TestDoublePinClearedOnChapterSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading, h.a.cfg.ReaderDouble = "ltr", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("pages 2 and 3", func() bool { return h.tt.HasText("2-3 / 5") })
	h.tt.Key(0, ui.KeyBracketRight)
	h.until("chapter 2 opened", func() bool { return h.a.reader.chapterIndex(h.a.reader.index) == 1 })
	if r := h.a.reader; !slices.Equal(r.pin, []int{0}) {
		t.Errorf("Expected new chapter spread [0] to replace old pin after switching chapters: %v", r.pin)
	}
}

func TestDoubleLastSpreadMarksRead(t *testing.T) {
	h := progressHarness(t, 2)
	h.a.cfg.ReaderDouble = true
	h.fake.Pages = 3
	ch3 := apitest.ChapterID(2, 3)
	h.read("第 3 话")
	h.until("first page on its own", func() bool { return h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("pages 2 and 3", func() bool { return h.tt.HasText("2-3 / 3") })
	h.until("last spread displayed and chapter marked read", func() bool { return h.fake.ChapterState(ch3).Read })
}

// If late dimensions for preceding pages shift global pairing, record progress for the pinned spread that is actually shown.
func TestPinnedSpreadTracksShownPages(t *testing.T) {
	h := progressHarness(t, 2)
	h.a.cfg.ReaderDouble, h.a.cfg.ReaderOffset = true, "off"
	h.fake.Pages = 6
	ch3 := apitest.ChapterID(2, 3)
	h.read("第 3 话")
	h.until("pages 1 and 2", func() bool { return h.tt.HasText("1-2 / 6") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("pages 3 and 4", func() bool { return h.tt.HasText("3-4 / 6") })
	r := h.a.reader
	h.until("all pages in this chapter loaded", func() bool {
		return !slices.ContainsFunc(r.pages, func(p page) bool { return r.stepOf(p) == r.cur && p.image == nil })
	})
	r.pages[slices.IndexFunc(r.pages, func(p page) bool { return r.stepOf(p) == r.cur })].orig = 2 // Page 1 is a spread.
	h.tt.Key(0, ui.KeyPageDown)
	h.until("pages 5 and 6", func() bool { return h.tt.HasText("5-6 / 6") })
	h.until("last spread displayed and chapter marked read", func() bool { return h.fake.ChapterState(ch3).Read })
}

func TestPageControlsThroughUI(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("page 2", func() bool { return h.tt.HasText("2 / 5") })
	h.click(zh.ReaderSettings())
	h.until("panel", func() bool { return h.tt.HasText(zh.ReaderDoublePage()) })
	h.click(zh.ReaderScopeGlobal()) // These controls are checked against the global config.
	h.tt.Frame()
	panelClick(h, zh.ReaderDoublePage())
	h.until("two-page display", func() bool { return h.a.reader.twoUp && h.tt.HasText("2-3 / 5") })
	panelTab(h, zh.ReaderTabPicture())
	panelClick(h, zh.ReaderWarmth()) // Scroll it into view.
	slider, ok := h.tt.AccessByRole(ui.RoleSlider, zh.ReaderWarmth())
	if !ok {
		t.Fatal("Could not find the warmth slider")
	}
	at := slider.Bounds.Center()
	before := h.a.cfg.ReaderWarm
	r := h.a.reader
	rev, looks := r.upscaleRev, r.lookRev
	h.tt.PressButton(at, 0, 1)
	at.X -= 30
	h.tt.MoveTo(at)
	if !r.previewing || r.warm == 0 || r.upscaleRev != rev || r.lookRev != looks || h.a.cfg.ReaderWarm != before {
		t.Fatalf("Dragging the warmth slider should only preview: preview=%v warm=%v cfg=%d->%d rev=%d->%d", r.previewing, r.warm, before, h.a.cfg.ReaderWarm, rev, r.upscaleRev)
	}
	h.tt.ReleaseButton(at, 0)
	// Commit look only once. An appearance change must not reset upscaling (see relookReaderUpscale).
	if r.previewing || r.look.warm == 0 || r.lookRev != looks+1 || r.upscaleRev != rev {
		t.Fatal("Releasing the slider should commit once")
	}
	h.tt.Frame()
	if h.a.cfg.ReaderWarm == 0 || !savedConfig(h).look(false).filtered() {
		t.Errorf("Dragging the warmth slider did not change the value: %d", h.a.cfg.ReaderWarm)
	}
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	act(h.a.leaveReader)()
	h.settle()
	h.openSettings(zh.SettingsTabRead())
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 900, false, 0)
	h.tt.Frame()
	// The warm tint selected by dragging in the panel is displayed unchanged beside the Settings slider.
	if warm := strconv.Itoa(h.a.cfg.ReaderWarm) + "%"; !h.tt.HasText(warm) {
		t.Errorf("Settings did not show the warmth value set in the reader panel: %s", warm)
	}
	el, ok := h.tt.AccessByRole(ui.RoleSlider, zh.SettingsFilterBrightness())
	if !ok {
		t.Fatal("Brightness in Settings should use a slider")
	}
	h.tt.ClickAt(ui.Point{X: el.Bounds.X + el.Bounds.W/2, Y: el.Bounds.Y + el.Bounds.H/2})
	h.tt.Frame()
	if b := savedConfig(h).bright(); b >= 100 || b < 30 {
		t.Errorf("Brightness from Settings was not saved: %d", b)
	}
}

// Building the upscaled page bitmap directly from pixels must preserve the dimensions and scale of the old PNG round-trip through processPage.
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
			t.Errorf("%+v: direct pixel path %dx%d %v, legacy path %dx%d %v", look, got.w, got.h, got.orig, want.w, want.h, want.orig)
		}
	}
}
