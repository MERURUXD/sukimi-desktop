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
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/egoist/mygo/ui"
)

var (
	splitLeft  = color.RGBA{220, 40, 40, 255}
	splitRight = color.RGBA{40, 40, 220, 255}
)

// twoTonePNG creates a wide spread with red on the left and blue on the right so the displayed half is identifiable by color.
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

// wideAt makes the specified zero-based pages in each chapter wide spreads with red on the left and blue on the right.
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

// shownColor samples the center of an image on screen.
func shownColor(t *testing.T, h *harness, label string) color.RGBA {
	t.Helper()
	h.tt.Frame()
	el, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("Missing %s; UI text: %q", label, h.tt.Texts())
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
			h.until("reader", func() bool { return h.a.screen == screenReader })
			h.until("wide page loaded", func() bool { return h.a.reader.pages[1].image != nil })
			first, second := splitRight, splitLeft // Read the right half first in right-to-left mode.
			if dir == "ltr" {
				first, second = second, first
			}
			h.tt.Key(0, ui.KeyPageDown)
			h.until("First half of page 2", func() bool { return h.tt.HasText("2 / 3") })
			if got := shownColor(t, h, zh.ReaderPageFirstHalf(2)); !halfColorIs(got, first) {
				t.Errorf("first half should be %v; got %v", first, got)
			}
			h.tt.Key(0, ui.KeyPageDown)
			if got := shownColor(t, h, zh.ReaderPageSecondHalf(2)); !halfColorIs(got, second) {
				t.Errorf("second half should be %v; got %v", second, got)
			}
			h.tt.Key(0, ui.KeyPageDown)
			h.until("page 3", func() bool { return h.tt.HasText("3 / 3") })
			h.tt.Key(0, ui.KeyPageUp)
			h.until("second half after paging back", func() bool { return h.tt.HasText("2 / 3") })
			if _, ok := h.tt.Find(zh.ReaderPageSecondHalf(2)); !ok {
				t.Errorf("paging back into a wide page should stop on its second half; visible text: %q", h.tt.Texts())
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
	h.until("page 1", func() bool { return h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("first half of the last page", func() bool { _, ok := h.tt.Find(zh.ReaderPageFirstHalf(3)); return ok })
	h.settle()
	if h.fake.ChapterState(ch3).Read || h.a.reader.atEnd() {
		t.Fatal("the last page was marked read after seeing only its first half")
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("last page to be marked read on its second half", func() bool { return h.fake.ChapterState(ch3).Read })
	h.tt.Key(0, ui.KeyPageDown) // At the end, open the completion screen while the page remains on its second half.
	h.until("completion screen", func() bool { return h.a.reader.end != nil })
	if r := h.a.reader; r.half != 1 || r.index != len(r.pages)-1 {
		t.Errorf("entering completion should leave the reader on the second half of the last page; page %d, half %d", r.index+1, r.half+1)
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.until("back to the second half of the last page", func() bool { _, ok := h.tt.Find(zh.ReaderPageSecondHalf(3)); return ok && h.a.reader.end == nil })
}

func TestSplitOnlyWhereItFits(t *testing.T) {
	r := &reader{cfg: &config{ReaderSplit: true}, layout: layout{mode: "rtl", dir: "rtl"}, pages: []page{{orig: 1.6}, {orig: 0.7}, {}}}
	if !r.splits(0) || r.splits(1) || r.splits(2) {
		t.Error("single-page mode should split only known wide pages")
	}
	r.twoUp = true
	if r.splits(0) {
		t.Error("two-page mode should not split wide pages because they already take a whole screen")
	}
	r.twoUp, r.mode = false, "strip"
	if r.splits(0) {
		t.Error("seamless strip mode should not split pages")
	}
	r.gap = true
	if !r.splits(0) {
		t.Error("strip mode with gaps should split wide pages")
	}
}

func TestSplitStripStacksHalves(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 0)
	h.a.cfg.Reading, h.a.cfg.PagedDir, h.a.cfg.ReaderSplit, h.a.cfg.ReaderGap = "strip", "ltr", true, true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("wide page loaded", func() bool { return h.a.screen == screenReader && h.a.reader.pages[0].image != nil })
	h.tt.Frame()
	a, ok1 := h.tt.Find(zh.ReaderPageFirstHalf(1))
	b, ok2 := h.tt.Find(zh.ReaderPageSecondHalf(1))
	if !ok1 || !ok2 || b.Y <= a.Y {
		t.Fatalf("the two halves should stack vertically: %v %v", a, b)
	}
	if got := shownColor(t, h, zh.ReaderPageFirstHalf(1)); !halfColorIs(got, splitLeft) {
		t.Errorf("left-to-right strip mode should also show the left half first: %v", got)
	}
}

func TestSplitHalfFollowsChapterSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 0, 2)
	h.a.cfg.Reading, h.a.cfg.ReaderSplit = "ltr", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first half of the first page", func() bool { _, ok := h.tt.Find(zh.ReaderPageFirstHalf(1)); return ok })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("second half of the first page", func() bool { _, ok := h.tt.Find(zh.ReaderPageSecondHalf(1)); return ok })
	h.tt.Key(0, ui.KeyBracketRight)
	h.until("first half at the start of the next chapter", func() bool {
		_, ok := h.tt.Find(zh.ReaderPageFirstHalf(1))
		return ok && h.tt.HasText("第 2 话")
	})
	h.tt.Key(0, ui.KeyPageUp)
	h.until("second half of the previous chapter's last page when paging back", func() bool {
		_, ok := h.tt.Find(zh.ReaderPageSecondHalf(3))
		return ok && h.tt.HasText("第 1 话")
	})
}

// When flipping back into a wide page that has not finished loading, first record the second half and stay there once the page is recognized as wide.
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
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.a.show(2)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("page 2", func() bool { return h.tt.HasText("2 / 3") })
	close(gate)
	h.until("second half after loading", func() bool { _, ok := h.tt.Find(zh.ReaderPageSecondHalf(2)); return ok })
}

// In long-strip mode, releasing an offscreen split-page image must not change row height or move later pages.
func TestSplitStripRowKeepsHeightWhenReleased(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 0)
	h.a.cfg.Reading, h.a.cfg.ReaderSplit, h.a.cfg.ReaderGap = "strip", true, true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("load", func() bool {
		r := h.a.reader
		return h.a.screen == screenReader && r.pages[0].image != nil && r.pages[1].image != nil
	})
	h.tt.Frame()
	before, ok := h.tt.Find(zh.ReaderPage(2))
	if !ok {
		t.Fatalf("could not find page 2; visible text: %q", h.tt.Texts())
	}
	h.a.reader.pages[0].image = nil
	h.tt.Frame()
	if after, _ := h.tt.Find(zh.ReaderPage(2)); after.Y != before.Y {
		t.Errorf("releasing the page 1 image moved page 2 from %v to %v", before.Y, after.Y)
	}
}

func TestSplitShots(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	wideAt(t, h, 1)
	h.a.cfg.Reading, h.a.cfg.ReaderSplit = "rtl", true
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("wide page loaded", func() bool { return h.a.screen == screenReader && h.a.reader.pages[1].image != nil })
	h.tt.Key(0, ui.KeyPageDown)
	saveShot(t, h, "split-paged.png")
	h.a.setGap(true)
	act(func() { h.a.setMode("strip") })()
	h.a.show(1)
	saveShot(t, h, "split-strip.png")
}

func TestReaderPanelScopeHintAndSplitCopy(t *testing.T) {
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
	h.until("scope hint in the reader settings panel", func() bool { return h.tt.HasText(zh.ReaderScopeWorkHint("虚构作品 2")) })
	if h.tt.HasText(zh.ReaderSeamlessHint()) {
		t.Fatal("seamless strip mode should not show a hint when crop and split are disabled")
	}
	act(func() { h.a.setSplit(true) })()
	h.tt.Frame()
	panelTab(h, zh.ReaderTabPicture())
	if !h.tt.HasText(zh.ReaderSeamlessHint()) {
		t.Fatal("split pages should show a hint in seamless strip mode")
	}
}

// A timeline jump landing read-only on a split last page keeps the chapter
// unread on its first half; turning to the second half is reading on, so it
// marks the chapter read.
func TestSplitTimelineLandingReadOnSecondHalf(t *testing.T) {
	h := progressHarness(t, 2)
	wideAt(t, h, 2)
	h.a.cfg.ReaderSplit = true
	ch3 := apitest.ChapterID(2, 3)
	done := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: ch3, Page: 2, HasPage: true}, "", func() { done = true })
	})()
	h.until("landed on the first half of the last page", func() bool {
		_, ok := h.tt.Find(zh.ReaderPageFirstHalf(3))
		return done && ok
	})
	h.settle()
	if st := h.fake.ChapterState(ch3); st.Read || !h.a.reader.landingOnly {
		t.Fatalf("the landing wrote progress: %+v, landingOnly=%v", st, h.a.reader.landingOnly)
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("second half of the last page", func() bool { _, ok := h.tt.Find(zh.ReaderPageSecondHalf(3)); return ok })
	h.until("last page marked read on its second half", func() bool { return h.fake.ChapterState(ch3).Read })
}
