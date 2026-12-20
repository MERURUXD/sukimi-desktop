package app

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func readerHarness(t *testing.T, mode string, manga int, row string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = mode
	h.connect()
	h.openReader("虚构作品 "+string(rune('0'+manga)), row)
	h.until("reader", func() bool { return h.a.screen == screenReader })
	return h
}

func (h *harness) at(chapter, counter string) bool {
	return h.tt.HasText("虚构作品 2 · "+chapter) && h.tt.HasText(counter)
}

// chapterIndex is the source-order index in its own Details list of the chapter containing page i.
func (r *reader) chapterIndex(i int) int {
	s := r.stepOf(r.pages[i])
	return s.d.indexOf(s.id)
}

// chapterStep is the ith chapter in source order for the opened manga.
func (r *reader) chapterStep(i int) step { return step{r.d, r.d.chapters[i].id} }

func TestRightToLeftTurnsWithLeftKeyAndLeftSide(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	fire := holdClicks(h)
	h.tt.Key(0, ui.KeyLeft)
	h.until("Next page with Left Arrow", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.Key(0, ui.KeyRight)
	h.until("Previous page with Right Arrow", func() bool { return h.at("第 1 话", "1 / 3") })
	h.tt.ClickAt(ui.Point{X: 100, Y: 400})
	fire()
	h.until("Next page by clicking the left side", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	fire()
	h.until("Previous page by clicking the right side", func() bool { return h.at("第 1 话", "1 / 3") })
}

func TestLeftToRightTurnsWithRightKey(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	fire := holdClicks(h)
	h.tt.Key(0, ui.KeyRight)
	h.until("Next page with Right Arrow", func() bool { return h.at("第 1 话", "2 / 3") })
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	fire()
	h.until("Next page by clicking the right side", func() bool { return h.at("第 1 话", "3 / 3") })
}

func TestPagedTurnsIntoNextAndPreviousChapter(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("Next chapter after turning past the last page", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Previous chapter's last page after turning back", func() bool { return h.at("第 1 话", "3 / 3") })
}

func TestPagedPrependsPreviousChapter(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.until("chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Last page of chapter 1 prepended", func() bool { return h.at("第 1 话", "3 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("Return to chapter 2 by turning forward", func() bool { return h.at("第 2 话", "1 / 3") })
}

// Finishing the last chapter of a completed, fully read work shows whole-work completion and leaves the reader on the final page.
func TestLastChapterOpensFinish(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("completion screen", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) && h.reading("第 3 话", 3) })
}

func TestJumpChapterButtons(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.click(zh.ReaderNextChapter())
	h.until("Jump to chapter 3", func() bool { return h.at("第 3 话", "1 / 3") })
	h.click(zh.ReaderNextChapter())
	h.tt.Frame()
	if !h.at("第 3 话", "1 / 3") || len(h.a.reader.fetching) != 0 {
		t.Error("Clicking Next Chapter on the final chapter still changed chapters")
	}
	h.click(zh.ReaderPreviousChapter())
	h.until("Jump back to chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })
}

func TestNextChapterButtonSidesFollowDirection(t *testing.T) {
	for _, c := range []struct {
		mode     string
		nextLeft bool
	}{{"rtl", true}, {"ltr", false}} {
		h := readerHarness(t, c.mode, 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("bottom bar", func() bool { return h.tt.HasText(zh.ReaderNextChapter()) })
		next, _ := h.tt.Find(zh.ReaderNextChapter())
		prev, _ := h.tt.Find(zh.ReaderPreviousChapter())
		if (next.X < prev.X) != c.nextLeft {
			t.Errorf("%s: Next Chapter at x=%v, Previous Chapter at x=%v", c.mode, next.X, prev.X)
		}
		first, _ := h.tt.Find(zh.ReaderJumpToPage(1))
		last, _ := h.tt.Find(zh.ReaderJumpToPage(3))
		if (first.X > last.X) != c.nextLeft {
			t.Errorf("%s: segment 1 at x=%v, segment 3 at x=%v", c.mode, first.X, last.X)
		}
	}
}

func TestManyPagesUseSlider(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, segMax+1
	h.a.cfg.Reading = "rtl"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("slider", func() bool { return h.tt.HasText(zh.ReaderJumpPage()) })
	if h.tt.HasText(zh.ReaderJumpToPage(1)) {
		t.Error("Segmented progress was rendered for a chapter with many pages")
	}
	s, _ := h.tt.Find(zh.ReaderJumpPage())
	h.tt.ClickAt(ui.Point{X: s.X + 2, Y: s.Y + s.H/2}) // In right-to-left layout, the leftmost position is the last page.
	h.until("Jump to the last page", func() bool { return h.tt.HasText("61 / 61") })
}

func TestProgressSegmentJumpsToPage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("segments", func() bool { return h.tt.HasText(zh.ReaderJumpToPage(3)) })
	h.click(zh.ReaderJumpToPage(3))
	h.until("Jump to page 3", func() bool { return h.at("第 1 话", "3 / 3") })
	h.click(zh.ReaderJumpToPage(1))
	h.until("Jump back to page 1", func() bool { return h.at("第 1 话", "1 / 3") })
}

func TestStripRunsIntoNextChapter(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("Chapter 2 appended", func() bool { return len(r.pages) >= 6 })
	r.list.ScrollToEnd()
	h.until("Following chapter reached by scrolling to the end", func() bool { return r.chapterIndex(r.index) >= 1 && r.mode == "strip" })
	if !strings.Contains(strings.Join(h.tt.Texts(), " "), "虚构作品 2 · 第 ") {
		t.Errorf("No title in the top bar: %q", h.tt.Texts())
	}
	h.until("Chapter 3 also appended", func() bool { return len(r.pages) == 9 })
}

func TestStripWidthZooms(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.tt.Pinch(ui.Point{X: 500, Y: 400}, 1.5)
	h.tt.Frame()
	if r.stripWidth != stripDefault*1.5 {
		t.Errorf("Pinch did not widen the strip: %v", r.stripWidth)
	}
	// Tester's Wheel cannot carry the held Ctrl modifier, so invoke the handler with a Ctrl-wheel event.
	h.a.stripScroll(ui.ScrollEvent{Mods: ui.Ctrl, DY: 1})
	if r.stripWidth != stripDefault*1.5-10 {
		t.Errorf("Ctrl+scroll down did not narrow the strip: %v", r.stripWidth)
	}
	for range 100 {
		h.a.stripScroll(ui.ScrollEvent{Mods: ui.Ctrl, DY: -1})
	}
	if r.stripWidth != stripMax {
		t.Errorf("Strip width exceeded its maximum: %v", r.stripWidth)
	}
}

func TestPagedZoomDragAndReset(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("first page image", func() bool { return r.pages[0].image != nil })
	h.tt.Pinch(ui.Point{X: 500, Y: 400}, 1.5)
	h.tt.Frame()
	if r.zoom != 1.5 {
		t.Fatalf("Pinch did not zoom in: %v", r.zoom)
	}
	h.a.pagedScroll(ui.ScrollEvent{Mods: ui.Ctrl, DY: -1, X: 500, Y: 400}, time.Time{})
	if r.zoom != 1.5*1.25 {
		t.Fatalf("Ctrl+scroll up did not zoom in: %v", r.zoom)
	}
	for range 100 {
		h.a.pagedScroll(ui.ScrollEvent{Mods: ui.Ctrl, DY: 1, X: 500, Y: 400}, time.Time{})
	}
	if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
		t.Errorf("Zooming out should stop at full-page view: zoom %v offsets %v,%v", r.zoom, r.panX, r.panY)
	}
	h.tt.Pinch(ui.Point{X: 500, Y: 400}, 2)
	h.tt.Frame()
	// Fixture pages are portrait and can pan vertically when zoomed past the viewport height.
	before := r.panY
	h.tt.Press(ui.Point{X: 500, Y: 400}, 0)
	h.tt.MoveTo(ui.Point{X: 500, Y: 350})
	h.tt.Release(ui.Point{X: 500, Y: 350})
	h.tt.Frame()
	if r.panY == before {
		t.Error("Could not pan after zooming in")
	}
	if h.at("第 1 话", "1 / 3") == false {
		t.Error("Panning turned the page")
	}
	h.tt.Key(0, ui.KeyPageDown)
	h.until("page turn", func() bool { return h.at("第 1 话", "2 / 3") })
	if r.zoom != 1 || r.panY != 0 {
		t.Errorf("Turning the page did not restore full-page view: zoom %v offset %v", r.zoom, r.panY)
	}
}

func TestWheelTurnsPages(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 1, false, 0)
	h.until("Next page with scroll down", func() bool { return h.at("第 1 话", "2 / 3") })
}

func TestModeAndDirectionButtonsSave(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	// Remember per-work settings in that work's metadata.
	saved := func(field, want string) func() bool {
		return func() bool { return h.fake.MangaMeta(2)["sukimi.reader."+field] == want }
	}
	h.click(zh.ReaderDirectionRTL())
	h.until("switch to left to right", func() bool { return h.a.reader.mode == "ltr" && h.tt.HasText(zh.ReaderDirectionLTR()) })
	h.until("reading direction saved", saved("dir", "ltr"))
	h.click(zh.ReaderStrip())
	h.until("switch to long strip", func() bool { return h.a.reader.mode == "strip" })
	h.until("long strip saved", saved("mode", "webtoon"))
	h.click(zh.ReaderDirectionLTR())
	h.tt.Frame()
	if h.a.reader.mode != "strip" {
		t.Errorf("Pressing a direction button in strip mode changed it to %q", h.a.reader.mode)
	}
	h.click(zh.ReaderPaged())
	h.until("return to paged mode", func() bool { return h.a.reader.mode == "ltr" })
	h.until("Saved return to paged mode", saved("mode", "single"))
}

func TestPagedButtonRemembersDirectionAcrossSessions(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	id := h.a.reader.d.m.id
	h.click(zh.ReaderStrip())
	h.until("switch to long strip", func() bool { return h.a.reader.mode == "strip" })
	h.until("Layout saved for this title", func() bool { return h.fake.MangaMeta(id)["sukimi.reader.mode"] == "webtoon" })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	if got := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json")); got.Reading != "ltr" {
		t.Errorf("Saving a per-title layout should not change the global default: %q", got.Reading)
	}
	h.settle()
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader reopened", func() bool { return h.a.screen == screenReader })
	if h.a.reader.mode != "strip" {
		t.Fatalf("Reopened in a mode other than strip: %q", h.a.reader.mode)
	}
	h.click(zh.ReaderPaged())
	h.until("return to paged mode", func() bool { return h.a.reader.mode == "ltr" })
}

func TestReaderBarsStayWhileHovered(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("bottom bar", func() bool { return h.tt.HasText(zh.ReaderPreload(3)) })
	for _, label := range []string{zh.ReaderPreload(3), zh.ReaderSettings(), zh.ChromeMinimize()} {
		r, _ := h.tt.Find(label)
		h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		h.tt.Advance(barIdle + time.Second)
		if !h.tt.HasText(zh.ReaderBack()) {
			t.Errorf("The bar hid while the pointer was over %s", label)
		}
	}
	h.tt.MoveTo(ui.Point{X: 500, Y: 400})
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Error("The bar hid immediately after pointer exit")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("The bar did not hide with the pointer over the image")
	}
}

// Dragging the page slider out of the bottom bar breaks hover; keep the bar visible until release.
func TestReaderBarStaysWhileSeeking(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Pages = segMax + 20
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("page jump slider", func() bool { return h.tt.HasText(zh.ReaderJumpPage()) })
	s, _ := h.tt.Find(zh.ReaderJumpPage())
	x := s.X + s.W/2
	h.tt.Press(ui.Point{X: x, Y: s.Y + s.H/2}, 0)
	for _, y := range []float32{400, 300} {
		h.tt.MoveTo(ui.Point{X: x + 40, Y: y})
		h.tt.Advance(barIdle + time.Second)
		if !h.tt.HasText(zh.ReaderBack()) {
			t.Fatalf("The bar hid while dragging the slider to y=%v", y)
		}
	}
	h.tt.Release(ui.Point{X: x + 40, Y: 300})
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Error("The bar hid immediately after releasing the slider")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("The bar never hid after releasing the slider")
	}
}

func TestChapterMenuResumesHalfReadChapter(t *testing.T) {
	h := progressHarness(t, 1)
	h.fake.Pages = 5
	h.read(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderChapters())
	current := "第 1 话 · " + zh.ReaderCurrentReading()
	resume := "第 2 话 · " + zh.ReaderStatusAtPage(3)
	unread := "第 3 话 · " + zh.ReaderStatusUnread()
	h.until("chapter picker", func() bool { return h.tt.HasText(resume) })
	if !h.tt.HasText(current) || !h.tt.HasText(unread) {
		t.Errorf("Unexpected menu items: %q", h.tt.Texts())
	}
	c3, found3 := h.tt.Find(unread)
	c1, found1 := h.tt.Find(current)
	if !found3 || !found1 || c3.Y > c1.Y {
		t.Error("The newest chapter was not at the top")
	}
	h.click(resume)
	h.until("Reading resumed on the last page read", func() bool { return h.tt.HasText("虚构作品 1 · 第 2 话") && h.tt.HasText("3 / 5") })
	if h.a.reader.pop != popNone || h.tt.HasText(unread) {
		t.Error("The menu stayed open after switching chapters")
	}
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if c := h.fake.ChapterState(apitest.ChapterID(1, 2)); c.LastPage != 2 {
		t.Errorf("Switching from the menu changed chapter 2's progress to page %d", c.LastPage+1)
	}
}

func TestReaderPopoversCloseFirst(t *testing.T) {
	heavyTest(t)
	current := "第 1 话 · " + zh.ReaderCurrentReading()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderChapters())
	h.until("chapter picker", func() bool { return h.tt.HasText(current) })
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.screen != screenReader || h.tt.HasText(current) {
		t.Fatalf("Esc did not close the menu first: screen %v, text %q", h.a.screen, h.tt.Texts())
	}
	h.click(zh.ReaderChapters())
	h.until("chapter picker", func() bool { return h.tt.HasText(current) })
	h.click(zh.ReaderSettings())
	h.until("settings panel", func() bool { return h.tt.HasText(zh.ReaderFitGroup()) && !h.tt.HasText(current) })
	h.tt.Advance(barIdle + time.Second)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Error("The top bar hid while the settings panel was open")
	}
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	fire()
	if h.tt.HasText(zh.ReaderFitGroup()) {
		t.Error("Clicking outside did not close the settings panel")
	}
	if !h.at("第 1 话", "1 / 3") {
		t.Error("Clicking outside to close the panel turned the page")
	}
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderBack()) {
		t.Error("The bar hid immediately after closing the panel")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderBack()) {
		t.Error("The bar never hid after closing the panel")
	}
}

func TestSettingsPanelAdjustsStripWidth(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderSettings())
	h.until("settings panel", func() bool { return h.tt.HasText(zh.ReaderStripWidth()) && h.tt.HasText(zh.ReaderWidthPercent(50)) })
	el, _ := h.tt.AccessByRole(ui.RoleSlider, zh.ReaderStripWidth())
	slider := el.Bounds
	h.tt.ClickAt(ui.Point{X: slider.X + 1, Y: slider.Y + slider.H/2})
	h.tt.Frame()
	if h.a.reader.stripWidth != stripMin || !h.tt.HasText(zh.ReaderWidthPercent(20)) {
		t.Errorf("The slider did not reach the narrowest width: %v; %q", h.a.reader.stripWidth, h.tt.Texts())
	}
	if h.a.reader.index != 0 {
		t.Error("Adjusting the slider turned the page")
	}
}

func TestStripScrollsWithWheel(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("first page image", func() bool { return r.pages[0].image != nil })
	// Advance time to complete smooth wheel scrolling.
	for range 3 {
		h.tt.Wheel(ui.Point{X: 500, Y: 400}, 0, 300, false, 0)
		h.tt.Advance(500 * time.Millisecond)
	}
	h.until("Current page changed after scrolling", func() bool { return r.index > 0 })
}

func TestStaleChapterResultIsDropped(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	r := h.a.reader
	h.click(zh.ReaderPreviousChapter())
	h.until("Chapter 1 selected", func() bool { return h.at("第 1 话", "1 / 3") && len(r.fetching) == 0 })
	// Simulate a chapter 3 prefetch arriving late after switching back to chapter 1.
	r.path, r.pages = r.path[:1], r.pages[:3]
	h.a.fetchChapter(r, r.chapterStep(2), joinAppend)
	h.until("Late result processed", func() bool { return len(r.fetching) == 0 })
	for i := 1; i < len(r.pages); i++ {
		if d := r.chapterIndex(i) - r.chapterIndex(i-1); d != 0 && d != 1 {
			t.Fatalf("Appended chapters are not consecutive: at page %d, chapter %d jumps to chapter %d", i, r.chapterIndex(i-1)+1, r.chapterIndex(i)+1)
		}
	}
}

// The completion screen follows the final page. Turning backward restores that page.
func TestFinishTurnsBackToLastPage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	for range 3 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("completion screen", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Return to the last page by turning back", func() bool { return !h.tt.HasText(zh.ReaderEndSeries()) && h.at("第 3 话", "3 / 3") })
}

func TestStripLoadsAheadWithinTallPage(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 1, 10, 400, 8000
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.until("first page image", func() bool { return r.pages[0].image != nil })
	ahead := preloadDefault + 1
	if r.pages[ahead].loading || r.pages[ahead].image != nil {
		t.Fatalf("Page %d was loaded before scrolling", ahead+1)
	}
	for range 100 {
		if _, last := r.list.Visible(); last >= 1 {
			break
		}
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 300)
		h.tt.Frame()
	}
	h.until("one more page preloaded", func() bool { return r.pages[ahead].loading || r.pages[ahead].image != nil })
	if r.index != 0 {
		t.Errorf("Page 1 was still visible, but current page became %d", r.index+1)
	}
}

// A tooltip on the hovered trigger must not replace its open overlay (a MyGO constraint).
func TestChapterMenuStaysWhilePointerRests(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 300})
	h.tt.Advance(time.Second)
	h.click(zh.ReaderChapters())
	h.tt.Advance(2 * time.Second)
	item, ok := h.tt.Find("第 2 话 · " + zh.ReaderStatusRead())
	if !ok || h.a.reader.pop != popChapters {
		t.Fatalf("Chapter menu was not open: %q", h.tt.Texts())
	}
	img := h.tt.Image()
	in, out := img.RGBAAt(int(item.X+item.W/2), int(item.Y+item.H/2)), img.RGBAAt(500, 500)
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	if d(in.R, out.R)+d(in.G, out.G)+d(in.B, out.B) < 9 {
		t.Errorf("Chapter menu was laid out but not painted: menu pixel %v, background %v", in, out)
	}
}

// Keep pages near the reader window only; discard both bitmaps and original bytes farther away.
func TestReaderWindowReleasesImagesOutsideWindow(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page", func() bool { r := h.a.reader; return len(r.pages) > 0 && r.pages[0].image != nil })
	r := h.a.reader
	lo, hi := r.window()
	held := 0
	for i, p := range r.pages {
		if p.image != nil {
			held++
		}
		if (i < lo || i > hi) && (p.image != nil || len(p.data) > 0) {
			t.Fatalf("Page %d outside the read-ahead window retained a bitmap or original image bytes", i)
		}
	}
	if held == 0 || held > hi-lo+1 {
		t.Fatalf("Retained %d page bitmaps in window %d..%d", held, lo, hi)
	}
}

// Open a chapter, then close Details with Escape before the page list returns. The late response must not open the reader.
func TestClosingDetailCancelsChapterOpen(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	g := gateOps(t, h)
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.connect()
	g.arm("ChapterPages")
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.Key(0, ui.KeyEscape)
	h.until("manga details closed", func() bool { return h.a.detail == nil })
	g.release("ChapterPages")
	h.until("Page request returned", func() bool { return h.fake.Requests("ChapterPages") == 1 })
	if err := h.drainWithin("unexpected reader open", func() bool { return h.a.screen == screenReader }, 50*time.Millisecond); err == nil {
		t.Fatal("The late page list opened the reader after the details were closed")
	}
	if h.a.screen != screenMain || h.a.section != sectionLib {
		t.Fatalf("UI is not in the Library: screen=%d section=%q", h.a.screen, h.a.section)
	}
}

// Request the next chapter from the last page, then turn back while waiting. The response may append pages, but must not drag the reader forward.
func TestTurnBackCancelsPendingJumpToNextChapter(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 8
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.until("Chapter 1 loaded", func() bool { return h.at("第 1 话", "1 / 8") && len(r.fetching) == 0 })
	release := h.fake.Hold("ChapterPages")
	defer release()
	for range 7 {
		h.tt.Key(0, ui.KeyPageDown)
	}
	h.until("last page reached", func() bool { return h.at("第 1 话", "8 / 8") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("Waiting for chapter 2", func() bool { return r.fetching[r.chapterStep(1)] == joinAppendGo })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Return to page 7", func() bool { return h.at("第 1 话", "7 / 8") })
	release()
	h.until("Chapter 2 appended", func() bool { return len(r.fetching) == 0 && r.chapterIndex(len(r.pages)-1) == 1 })
	h.tt.Frame()
	if !h.at("第 1 话", "7 / 8") {
		t.Fatalf("After turning back, the late chapter 2 page list navigated to chapter %d page %d", r.chapterIndex(r.index)+1, r.pages[r.index].num+1)
	}
}

// pageGate blocks fake-server page image requests mid-flight. A blocked value of -1 means all chapters; otherwise it selects one.
// Release the gate before teardown so the server can stop. started counts image requests that reached it.
type pageGate struct {
	blocked atomic.Int64
	started atomic.Int32
}

func gatePages(t *testing.T, h *harness) *pageGate {
	g, open := &pageGate{}, make(chan struct{})
	g.blocked.Store(-1)
	h.fake.PageImage = func(ch, n int) []byte {
		if b := g.blocked.Load(); b < 0 || int64(ch) == b {
			g.started.Add(1)
			<-open
		}
		return nil // Generate the fixture normally after release.
	}
	t.Cleanup(func() { close(open) })
	return g
}

// Closing the reader must cancel in-flight page fetches rather than continuing to download and decode unused pages.
func TestClosingReaderCancelsPageLoads(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 12
	g := gatePages(t, h)
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.until("Page image downloads in flight", func() bool { return g.started.Load() >= 4 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to details", func() bool { return h.a.screen == screenMain })
	h.until("No downloads left after closing the reader", func() bool { return h.a.inflight.Load() == 0 })
}

// Switching chapters cancels in-flight image requests for the previous one; their results would be discarded after consuming bandwidth and decoding time.
func TestSwitchingChapterCancelsOldPageLoads(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 12
	g := gatePages(t, h)
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && len(h.a.reader.pages) > 0 })
	r := h.a.reader
	g.blocked.Store(int64(r.path[0].id))
	h.until("Page image downloads in flight", func() bool { return g.started.Load() >= 4 })
	h.click(zh.ReaderPreviousChapter())
	h.until("Chapter 1 selected", func() bool { return h.at("第 1 话", "1 / 12") && len(r.fetching) == 0 })
	h.until("Chapter 1 pages loaded and chapter 2 downloads canceled", func() bool {
		return r.pages[0].image != nil && h.a.inflight.Load() == 0
	})
	if r.pages[0].err != nil {
		t.Fatalf("First page of chapter 1 reported an error: %q", r.pages[0].err(zh))
	}
}

func TestReaderKeyboardZoomAndPan(t *testing.T) {
	t.Run("paged zoom, pan, edge turn, and reduceMotion", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })

		// Ctrl+= and Ctrl+Shift+= (Ctrl++) zoom in by 1.25x each.
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		if r.zoom != 1.25 {
			t.Fatalf("Ctrl+= zoom = %v, want 1.25", r.zoom)
		}
		h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyEqual)
		if r.zoom != 1.25*1.25 {
			t.Fatalf("Ctrl+Shift+= zoom = %v, want %v", r.zoom, 1.25*1.25)
		}
		// Ctrl+- zooms out by 0.8x.
		h.tt.Key(ui.Ctrl, ui.KeyMinus)
		if got := r.zoom; got < 1.24 || got > 1.26 {
			t.Fatalf("Ctrl+- zoom = %v, want ~1.25", got)
		}

		// Zoom further so both X and Y can pan on the portrait fixture page.
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		if r.zoom <= 2 {
			t.Fatalf("expected zoom > 2 after zooming in, got %v", r.zoom)
		}
		h.settle()

		// Vertical arrow keys pan Y without turning the page.
		startY := r.panY
		h.tt.Key(0, ui.KeyDown)
		if r.panY >= startY || r.index != 0 {
			t.Fatalf("KeyDown when zoomed did not pan down: panY %v -> %v, index=%d", startY, r.panY, r.index)
		}
		downY := r.panY
		h.tt.Key(0, ui.KeyUp)
		if r.panY <= downY || r.index != 0 {
			t.Fatalf("KeyUp when zoomed did not pan up: panY %v -> %v, index=%d", downY, r.panY, r.index)
		}

		// Horizontal arrow keys pan X first, then turn the page once reaching the edge.
		startX := r.panX
		h.tt.Key(0, ui.KeyRight)
		if r.panX >= startX || r.index != 0 {
			t.Fatalf("KeyRight when zoomed did not pan right: panX %v -> %v, index=%d", startX, r.panX, r.index)
		}
		for range 20 {
			if r.index != 0 {
				break
			}
			h.tt.Key(0, ui.KeyRight)
		}
		if r.index != 1 {
			t.Fatalf("KeyRight at right pan edge did not turn to page 2; index=%d", r.index)
		}

		// PageDown / Space still turn pages directly even when zoomed.
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		if r.zoom <= 1 {
			t.Fatalf("expected zoomed page before PageDown, got %v", r.zoom)
		}
		h.tt.Key(0, ui.KeyPageDown)
		if r.index != 2 {
			t.Fatalf("PageDown while zoomed did not turn directly to page 3; index=%d", r.index)
		}

		// Ctrl+0 resets zoom to 1 and restores homePan() (even in width-fit mode where homePan has non-zero Y).
		h.a.setFit("width")
		h.tt.Frame()
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		h.tt.Key(0, ui.KeyDown)
		h.tt.Key(ui.Ctrl, ui.Key0)
		homeX, homeY := r.homeOf(r.shownSize())
		if r.zoom != 1 || r.panX != homeX || r.panY != homeY {
			t.Fatalf("Ctrl+0 did not reset zoom and homePan: zoom=%v pan=(%v,%v) want home=(%v,%v)", r.zoom, r.panX, r.panY, homeX, homeY)
		}

		// Reduce motion skips zoom glide transition.
		h.a.reduceMotion = true
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		if _, moving := r.shownPose(testerNow(h.tt)); moving {
			t.Fatal("keyboard zoom started a glide animation despite reduceMotion")
		}
	})

	t.Run("macOS zoomMods accepts both Cmd and Ctrl", func(t *testing.T) {
		setForTest(t, &macUI, true)
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		h.tt.Key(ui.Super, ui.KeyEqual)
		if r.zoom != 1.25 {
			t.Fatalf("Cmd+= zoom = %v, want 1.25", r.zoom)
		}
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		if r.zoom != 1.25*1.25 {
			t.Fatalf("Ctrl+= on macOS zoom = %v, want %v", r.zoom, 1.25*1.25)
		}
		h.tt.Key(ui.Super, ui.Key0)
		if r.zoom != 1 {
			t.Fatalf("Cmd+0 zoom = %v, want 1", r.zoom)
		}
	})

	t.Run("strip mode width adjust and reset", func(t *testing.T) {
		h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.tt.Key(ui.Ctrl, ui.KeyEqual)
		if r.stripWidth != stripDefault+10 {
			t.Fatalf("Ctrl+= stripWidth = %v, want %v", r.stripWidth, stripDefault+10)
		}
		h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyEqual)
		if r.stripWidth != stripDefault+20 {
			t.Fatalf("Ctrl+Shift+= stripWidth = %v, want %v", r.stripWidth, stripDefault+20)
		}
		h.tt.Key(ui.Ctrl, ui.KeyMinus)
		if r.stripWidth != stripDefault+10 {
			t.Fatalf("Ctrl+- stripWidth = %v, want %v", r.stripWidth, stripDefault+10)
		}
		for range 20 {
			h.tt.Key(ui.Ctrl, ui.KeyMinus)
		}
		if r.stripWidth != stripMin {
			t.Fatalf("Ctrl+- did not clamp to stripMin (%v): got %v", stripMin, r.stripWidth)
		}
		for range 20 {
			h.tt.Key(ui.Ctrl, ui.KeyEqual)
		}
		if r.stripWidth != stripMax {
			t.Fatalf("Ctrl+= did not clamp to stripMax (%v): got %v", stripMax, r.stripWidth)
		}
		h.tt.Key(ui.Ctrl, ui.Key0)
		if r.stripWidth != stripDefault {
			t.Fatalf("Ctrl+0 stripWidth = %v, want %v", r.stripWidth, stripDefault)
		}
	})
}
