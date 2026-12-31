package app

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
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

// pickReaderMode changes the reading mode in the settings panel and closes it.
func pickReaderMode(h *harness, from, to string) {
	h.t.Helper()
	h.click(zh.ReaderSettings())
	h.tt.Advance(time.Second)
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), from), to)
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.until("settings panel closed", func() bool { return h.a.reader.pop == popNone })
	h.tt.Advance(time.Second)
}

func TestModeAndDirectionInPanelSave(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	// Remember per-work settings in that work's metadata.
	saved := func(field, want string) func() bool {
		return func() bool { return h.fake.MangaMeta(2)["sukimi.reader."+field] == want }
	}
	h.click(zh.ReaderSettings())
	h.tt.Advance(time.Second)
	pickMenu(h, zh.SettingsPickerAria(zh.ReaderPageDirection(), zh.ReaderDirectionRTL()), zh.ReaderDirectionLTR())
	h.until("switch to left to right", func() bool { return h.a.reader.mode == "ltr" })
	h.until("reading direction saved", saved("dir", "ltr"))
	h.tt.Advance(time.Second)
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.ReaderPaged()), zh.ReaderStrip())
	h.until("switch to long strip", func() bool { return h.a.reader.mode == "strip" })
	h.until("long strip saved", saved("mode", "webtoon"))
	h.tt.Advance(time.Second)
	if h.tt.HasText(zh.SettingsPickerAria(zh.ReaderPageDirection(), zh.ReaderDirectionLTR())) {
		t.Error("Strip mode has no page direction to choose")
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.ReaderStrip()), zh.ReaderPaged())
	h.until("return to paged mode", func() bool { return h.a.reader.mode == "ltr" })
	h.until("Saved return to paged mode", saved("mode", "single"))
}

func TestPagedModeRemembersDirectionAcrossSessions(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	id := h.a.reader.d.m.id
	pickReaderMode(h, zh.ReaderPaged(), zh.ReaderStrip())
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
	pickReaderMode(h, zh.ReaderStrip(), zh.ReaderPaged())
	h.until("return to paged mode", func() bool { return h.a.reader.mode == "ltr" })
}

// Hovering holds only the edge under the pointer.
func TestReaderBarsStayWhileHovered(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("dock", func() bool { return h.tt.HasText(zh.ReaderSettings()) })
	idle := func() {
		h.tt.MoveTo(ui.Point{X: 500, Y: 400})
		h.tt.Advance(barIdle / 2)
	}
	for _, e := range []struct {
		y            float32
		hover        string
		shown, other string
	}{
		{h.a.reader.viewH - 20, "1 / 3", zh.ReaderSettings(), zh.ReaderBack()},
		{h.a.reader.viewH - 20, zh.ReaderSettings(), zh.ReaderSettings(), zh.ReaderBack()},
		{20, zh.ReaderBack(), zh.ReaderBack(), zh.ReaderSettings()},
		{20, zh.ChromeMinimize(), zh.ReaderBack(), zh.ReaderSettings()},
	} {
		h.tt.MoveTo(ui.Point{X: 500, Y: e.y})
		h.tt.Frame()
		r, ok := h.tt.Find(e.hover)
		if !ok {
			t.Fatalf("%s is not shown", e.hover)
		}
		h.tt.MoveTo(r.Center())
		h.tt.Advance(barIdle + time.Second)
		if !h.tt.HasText(e.shown) || h.tt.HasText(e.other) {
			t.Errorf("Hovering %s should hold only its own edge; visible text: %q", e.hover, h.tt.Texts())
		}
		idle()
		if !h.tt.HasText(e.shown) {
			t.Errorf("%s hid immediately after the pointer left %s", e.shown, e.hover)
		}
		h.tt.Advance(barIdle)
		if h.tt.HasText(e.shown) {
			t.Errorf("%s did not hide with the pointer over the page", e.shown)
		}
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
		if !h.tt.HasText(zh.ReaderJumpPage()) {
			t.Fatalf("The bar hid while dragging the slider to y=%v", y)
		}
	}
	h.tt.Release(ui.Point{X: x + 40, Y: 300})
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.ReaderJumpPage()) {
		t.Error("The bar hid immediately after releasing the slider")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.ReaderJumpPage()) {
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
	if !h.tt.HasText(zh.DetailAddPageBookmark()) {
		t.Error("The dock hid while the settings panel was open")
	}
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: 200, Y: 200})
	fire()
	if h.tt.HasText(zh.ReaderFitGroup()) {
		t.Error("Clicking outside did not close the settings panel")
	}
	if !h.at("第 1 话", "1 / 3") {
		t.Error("Clicking outside to close the panel turned the page")
	}
	h.tt.Advance(barIdle / 2)
	if !h.tt.HasText(zh.DetailAddPageBookmark()) {
		t.Error("The dock hid immediately after closing the panel")
	}
	h.tt.Advance(barIdle)
	if h.tt.HasText(zh.DetailAddPageBookmark()) {
		t.Error("The dock never hid after closing the panel")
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
	h.until("Page request settled", func() bool { return h.a.inflight.Load() == 0 })
	if n := h.fake.Requests("ChapterPages"); n > 1 {
		t.Fatalf("Unexpected ChapterPages request count: got %d, want 0 or 1", n)
	}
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

// A slow chapter jump (joinReplace) superseded by a newer jump must not overwrite the newer chapter or surface a stale error capsule.
func TestFetchChapterStaleJoinReplaceIgnored(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 8
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })
		r := h.a.reader
		h.until("chapter 1 loaded", func() bool { return h.at("第 1 话", "1 / 8") && len(r.fetching) == 0 })

		releaseCh2 := h.fake.Hold("ChapterPages")
		defer releaseCh2()
		h.a.goChapter(r.chapterStep(1))
		h.until("chapter 2 replace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(1)] == joinReplace && waiting == 1
		})

		// Allow chapter 3 to load while chapter 2 stays blocked.
		h.fake.Hold("ChapterPages")()
		h.a.goChapter(r.chapterStep(2))
		h.until("chapter 3 loaded", func() bool { return h.at("第 3 话", "1 / 8") && r.fetching[r.chapterStep(2)] == 0 })

		h.tt.Key(0, ui.KeyPageDown)
		h.tt.Key(0, ui.KeyPageDown)
		h.until("chapter 3 page 3", func() bool { return h.at("第 3 话", "3 / 8") })

		releaseCh2()
		h.until("stale chapter 2 finished", func() bool { return len(r.fetching) == 0 })
		h.tt.Frame()

		if !h.at("第 3 话", "3 / 8") {
			t.Fatalf("stale joinReplace overwrote reader position: chapter %d page %d", r.chapterIndex(r.index)+1, r.pages[r.index].num+1)
		}
		h.tt.Key(0, ui.KeyPageDown)
		h.until("forward turn works", func() bool { return h.at("第 3 话", "4 / 8") })
		h.tt.Key(0, ui.KeyPageUp)
		h.until("backward turn works", func() bool { return h.at("第 3 话", "3 / 8") })
	})

	t.Run("failure", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 8
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })
		r := h.a.reader
		h.until("chapter 1 loaded", func() bool { return h.at("第 1 话", "1 / 8") && len(r.fetching) == 0 })

		releaseCh2 := h.fake.Hold("ChapterPages")
		defer releaseCh2()
		h.a.goChapter(r.chapterStep(1))
		h.until("chapter 2 replace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(1)] == joinReplace && waiting == 1
		})

		h.fake.Hold("ChapterPages")()
		h.a.goChapter(r.chapterStep(2))
		h.until("chapter 3 loaded", func() bool { return h.at("第 3 话", "1 / 8") && r.fetching[r.chapterStep(2)] == 0 })

		h.fake.SetFailOperation("ChapterPages", true)
		releaseCh2()
		h.until("stale chapter 2 failure finished", func() bool { return len(r.fetching) == 0 })
		h.tt.Frame()

		if !h.at("第 3 话", "1 / 8") {
			t.Fatalf("stale joinReplace failure moved reader to chapter %d page %d", r.chapterIndex(r.index)+1, r.pages[r.index].num+1)
		}
		if h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) {
			t.Fatal("stale joinReplace failure displayed an error capsule")
		}
	})

	t.Run("upgrade", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 8
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })
		r := h.a.reader
		h.until("chapter 1 loaded", func() bool { return h.at("第 1 话", "1 / 8") && len(r.fetching) == 0 })

		// Start a background prefetch (joinAppend) for chapter 2 and hold it.
		releaseCh2 := h.fake.Hold("ChapterPages")
		defer releaseCh2()
		h.a.fetchChapter(r, r.chapterStep(1), joinAppend)
		h.until("chapter 2 append held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(1)] == joinAppend && waiting == 1
		})

		// Start a joinReplace for chapter 3 and hold it separately.
		releaseCh3 := h.fake.Hold("ChapterPages")
		defer releaseCh3()
		h.a.goChapter(r.chapterStep(2))
		h.until("chapter 3 replace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(2)] == joinReplace && waiting == 2
		})

		// Upgrade the in-flight chapter 2 prefetch to joinReplace; chapter 3 is now stale.
		h.a.goChapter(r.chapterStep(1))
		if r.fetching[r.chapterStep(1)] != joinReplace {
			t.Fatalf("chapter 2 was not upgraded to joinReplace: got %d", r.fetching[r.chapterStep(1)])
		}

		releaseCh3()
		h.until("stale chapter 3 finished", func() bool { return r.fetching[r.chapterStep(2)] == 0 })
		h.tt.Frame()
		if !h.at("第 1 话", "1 / 8") {
			t.Fatalf("stale chapter 3 overwrote chapter 1 before upgraded chapter 2 returned: chapter %d page %d", r.chapterIndex(r.index)+1, r.pages[r.index].num+1)
		}

		releaseCh2()
		h.until("upgraded chapter 2 applied", func() bool { return h.at("第 2 话", "1 / 8") && len(r.fetching) == 0 })
	})

	t.Run("clearsPendingJumpState", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 8
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })
		r := h.a.reader
		h.until("chapter 2 loaded", func() bool { return h.at("第 2 话", "1 / 8") && len(r.fetching) == 0 })

		ch1 := r.chapterStep(0)
		sp := rewind.Spot{Manga: ch1.d.m.id, Chapter: ch1.id, Name: ch1.chapter().name, Page: 3}
		r.rewindPending = &rewind.Entry{Origin: r.rewindSpot(), At: sp}
		landing := sp
		r.landing = &landing
		cont := sp
		r.continuing = &cont

		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()
		h.a.goChapter(ch1)
		h.until("chapter 1 replace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[ch1] == joinReplace && waiting == 1
		})

		// Re-selecting the current chapter supersedes the in-flight jump to chapter 1.
		h.a.goChapter(r.here())

		releaseCh1()
		h.until("stale chapter 1 finished", func() bool { return len(r.fetching) == 0 })
		h.tt.Frame()

		if r.rewindPending != nil {
			t.Fatalf("stale joinReplace left rewindPending set: %+v", r.rewindPending)
		}
		if r.landing != nil {
			t.Fatalf("stale joinReplace left landing set: %+v", r.landing)
		}
		if r.continuing != nil {
			t.Fatalf("stale joinReplace left continuing set: %+v", r.continuing)
		}

		// A later normal jump to chapter 1 must not consume the discarded look-back or landing state.
		h.a.goChapter(ch1)
		h.until("chapter 1 loaded normally", func() bool { return h.at("第 1 话", "1 / 8") && len(r.fetching) == 0 })
		if r.rewind != nil {
			t.Fatalf("subsequent normal jump activated stale look-back: %+v", r.rewind)
		}
		if r.landingOnly {
			t.Fatal("subsequent normal jump inherited stale landingOnly")
		}
	})

	for _, tc := range []struct {
		name   string
		cancel func(h *harness, r *reader)
	}{
		{
			name: "supersededByGoChapterBeforeReturnDoesNotResurrectIntent",
			cancel: func(h *harness, r *reader) {
				h.a.goChapter(r.here())
			},
		},
		{
			name: "supersededByRerouteBeforeReturnDoesNotResurrectIntent",
			cancel: func(h *harness, r *reader) {
				h.a.reroute(r.here(), rerouted{})
			},
		},
		{
			name: "supersededByOtherChapterBeforeReturnDoesNotResurrectIntent",
			cancel: func(h *harness, r *reader) {
				h.a.goChapter(r.chapterStep(2))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages = 3, 8
			h.a.cfg.Reading = "ltr"
			h.connect()
			h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
			h.until("reader", func() bool { return h.a.screen == screenReader })
			r := h.a.reader
			h.until("chapter 2 loaded", func() bool { return h.at("第 2 话", "1 / 8") && len(r.fetching) == 0 })

			ch1 := r.chapterStep(0)
			sp := rewind.Spot{Manga: ch1.d.m.id, Chapter: ch1.id, Name: ch1.chapter().name, Page: 3}
			r.rewindPending = &rewind.Entry{Origin: r.rewindSpot(), At: sp}
			landing := sp
			r.landing = &landing
			cont := sp
			r.continuing = &cont

			releaseCh1 := h.fake.Hold("ChapterPages")
			defer releaseCh1()
			h.a.goChapter(ch1)
			h.until("chapter 1 replace held", func() bool {
				waiting, _ := h.fake.Held("ChapterPages")
				return r.fetching[ch1] == joinReplace && waiting == 1
			})

			tc.cancel(h, r)
			if r.rewindPending != nil || r.landing != nil || r.continuing != nil {
				t.Fatalf("cancel should clear pending jump intents immediately: rewindPending=%+v landing=%+v continuing=%+v", r.rewindPending, r.landing, r.continuing)
			}

			// Re-initiate a normal jump to chapter 1 while the first request is still in flight.
			h.a.goChapter(ch1)
			releaseCh1()
			h.until("chapter 1 loaded normally", func() bool { return len(r.fetching) == 0 && r.here() == ch1 })
			h.tt.Frame()

			if !h.at("第 1 话", "1 / 8") || r.index != 0 {
				t.Fatalf("expected chapter 1 page 1/8 (index 0), got index=%d", r.index)
			}
			if r.landingOnly {
				t.Fatal("normal jump resurrected canceled landingOnly")
			}
			if r.rewind != nil {
				t.Fatalf("normal jump resurrected canceled look-back: %+v", r.rewind)
			}
		})
	}
}

func TestFetchChapterSupersededReplacePreservesNewIntentOnReuse(t *testing.T) {
	t.Run("startRewind", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 8
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })
		r := h.a.reader
		h.until("chapter 2 loaded", func() bool { return h.at("第 2 话", "1 / 8") && len(r.fetching) == 0 })

		ch1 := r.chapterStep(0)
		ch2 := r.here()
		oldLanding := rewind.Spot{Manga: ch1.d.m.id, Chapter: ch1.id, Name: ch1.chapter().name, Page: 3}
		r.landing = &oldLanding
		oldCont := oldLanding
		r.continuing = &oldCont

		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()
		h.a.goChapter(ch1)
		h.until("chapter 1 replace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[ch1] == joinReplace && waiting == 1
		})

		h.a.goChapter(r.here())
		// Immediately start a new look-back to the same chapter before the in-flight request returns.
		h.a.startRewind(ch1)
		releaseCh1()
		h.until("chapter 1 loaded with new rewind", func() bool { return len(r.fetching) == 0 && r.here() == ch1 })
		h.tt.Frame()

		if !h.at("第 1 话", "1 / 8") || r.index != 0 {
			t.Fatalf("expected chapter 1 page 1/8, got index=%d", r.index)
		}
		if r.landingOnly {
			t.Fatal("startRewind inherited canceled landingOnly")
		}
		if r.rewind == nil || r.rewind.Origin.Chapter != ch2.id {
			t.Fatalf("new startRewind intent was lost: rewind=%+v", r.rewind)
		}
	})

	t.Run("continueRewind", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 8
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })
		r := h.a.reader
		h.until("chapter 2 loaded", func() bool { return h.at("第 2 话", "1 / 8") && len(r.fetching) == 0 })

		ch1 := r.chapterStep(0)
		target := rewind.Spot{Manga: ch1.d.m.id, Chapter: ch1.id, Name: ch1.chapter().name, Page: 4}
		r.rewind = &rewind.Entry{Origin: r.rewindSpot(), At: target}
		oldLanding := rewind.Spot{Manga: ch1.d.m.id, Chapter: ch1.id, Name: ch1.chapter().name, Page: 2}
		r.landing = &oldLanding

		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()
		h.a.goChapter(ch1)
		h.until("chapter 1 replace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[ch1] == joinReplace && waiting == 1
		})

		h.a.goChapter(r.here())
		// Immediately continue the active look-back to the same chapter before the in-flight request returns.
		h.a.continueRewind()
		releaseCh1()
		h.until("chapter 1 loaded with continueRewind", func() bool { return len(r.fetching) == 0 && r.here() == ch1 })
		h.tt.Frame()

		if !h.at("第 1 话", "5 / 8") || r.index != 4 {
			t.Fatalf("expected continueRewind to land on page 5/8 (index 4), got index=%d", r.index)
		}
		if r.landingOnly {
			t.Fatal("continueRewind inherited canceled landingOnly")
		}
		if r.rewind == nil {
			t.Fatal("continueRewind should keep r.rewind active")
		}
	})

	t.Run("reroute", func(t *testing.T) {
		u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
		u.readAt(0, "第2话")
		r := u.a.reader
		u.until("chapter 2 settled", func() bool { return len(r.fetching) == 0 })

		ch1 := r.chapterStep(0)
		oldPath := r.rt.path.Restart(r.rt.unified(), ref(ch1))
		newPath := r.rt.path.Enter(r.rt.unified(), workch.Step{Ref: ref(ch1), Via: workch.User})

		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		origConn := u.a.conn
		u.a.conn = holdChapterPagesConn{
			Conn:    origConn,
			chapter: ch1.id,
			entered: entered,
			release: release,
		}
		defer func() {
			u.a.conn = origConn
		}()
		released := false
		releaseOnce := func() {
			if !released {
				released = true
				close(release)
			}
		}
		defer releaseOnce()

		act(func() {
			u.a.reroute(ch1, rerouted{path: oldPath, hint: routeHint{from: 11, via: workch.Fill}})
		})()
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for chapter 1 reroute fetch")
		}

		act(func() {
			u.a.reroute(r.here(), rerouted{})
		})()
		if _, ok := r.reroute[ch1]; ok {
			t.Fatal("reroute cancel should clear superseded r.reroute entry immediately")
		}

		// Immediately issue a new reroute to the same chapter before the in-flight request returns.
		act(func() {
			u.a.reroute(ch1, rerouted{path: newPath, hint: routeHint{from: 99, via: workch.User}})
		})()
		releaseOnce()
		u.until("chapter 1 loaded with new reroute", func() bool { return len(r.fetching) == 0 && r.here() == ch1 })
		u.tt.Frame()

		if r.hint.from != 99 || r.hint.via != workch.User {
			t.Fatalf("new reroute hint was lost: got %+v", r.hint)
		}
		if len(r.rt.path.Steps()) != len(newPath.Steps()) {
			t.Fatalf("new reroute path was lost: got %d steps, want %d", len(r.rt.path.Steps()), len(newPath.Steps()))
		}
	})
}

type holdChapterPagesConn struct {
	backend.Conn
	chapter int
	entered chan struct{}
	release chan struct{}
}

func (c holdChapterPagesConn) ChapterPages(ctx context.Context, chapterID int) ([]string, error) {
	if chapterID == c.chapter {
		select {
		case c.entered <- struct{}{}:
		default:
		}
		select {
		case <-c.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.Conn.ChapterPages(ctx, chapterID)
}

// Turning backward at chapter start requests the previous chapter (joinPrepend). If the user turns forward before it returns,
// the late response must be discarded without dragging the reader back, resetting zoom, or showing an error capsule.
func TestFetchChapterStaleJoinPrependIgnored(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 8
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })
		r := h.a.reader
		h.until("chapter 2 loaded", func() bool { return h.at("第 2 话", "1 / 8") && len(r.fetching) == 0 })

		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()
		h.tt.Key(0, ui.KeyPageUp)
		h.until("chapter 1 prepend held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(0)] == joinPrepend && waiting == 1
		})

		for range 3 {
			h.tt.Key(0, ui.KeyPageDown)
		}
		h.until("chapter 2 page 4", func() bool { return h.at("第 2 话", "4 / 8") })
		r.zoom = 2

		releaseCh1()
		h.until("stale chapter 1 prepend finished", func() bool { return len(r.fetching) == 0 })
		h.tt.Frame()

		if !h.at("第 2 话", "4 / 8") {
			t.Fatalf("stale joinPrepend dragged reader to chapter %d page %d", r.chapterIndex(r.index)+1, r.pages[r.index].num+1)
		}
		if r.zoom != 2 {
			t.Fatalf("stale joinPrepend reset zoom: got %v, want 2", r.zoom)
		}
		if r.half != 0 {
			t.Fatalf("stale joinPrepend changed half: got %d, want 0", r.half)
		}
		if h.tt.HasText(zh.ReaderCrossFailed("第 1 话")) {
			t.Fatal("stale joinPrepend displayed an unexpected error capsule")
		}
	})

	t.Run("failure", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, 8
		h.a.cfg.Reading = "ltr"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader })
		r := h.a.reader
		h.until("chapter 2 loaded", func() bool { return h.at("第 2 话", "1 / 8") && len(r.fetching) == 0 })

		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()
		h.tt.Key(0, ui.KeyPageUp)
		h.until("chapter 1 prepend held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(0)] == joinPrepend && waiting == 1
		})

		h.tt.Key(0, ui.KeyPageDown)
		h.until("chapter 2 page 2", func() bool { return h.at("第 2 话", "2 / 8") })

		h.fake.SetFailOperation("ChapterPages", true)
		releaseCh1()
		h.until("stale chapter 1 prepend failure finished", func() bool { return len(r.fetching) == 0 })
		h.tt.Frame()

		if !h.at("第 2 话", "2 / 8") {
			t.Fatalf("stale joinPrepend failure moved reader to chapter %d page %d", r.chapterIndex(r.index)+1, r.pages[r.index].num+1)
		}
		if h.tt.HasText(zh.ReaderCrossFailed("第 1 话")) {
			t.Fatal("stale joinPrepend failure displayed an error capsule")
		}
	})
}

// Turning back from page 2 to page 1 sets half=1 even on a non-split page; pressing PageUp again must still cross to the previous chapter.
func TestTurnBackFromSecondPageCrossesToPreviousChapter(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 8
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	r := h.a.reader
	h.until("chapter 2 loaded", func() bool { return h.at("第 2 话", "1 / 8") && len(r.fetching) == 0 })

	h.tt.Key(0, ui.KeyPageDown)
	h.until("chapter 2 page 2", func() bool { return h.at("第 2 话", "2 / 8") })

	h.tt.Key(0, ui.KeyPageUp)
	h.until("back to chapter 2 page 1", func() bool { return h.at("第 2 话", "1 / 8") })

	h.tt.Key(0, ui.KeyPageUp)
	h.until("crossed to chapter 1 last page", func() bool { return h.at("第 1 话", "8 / 8") && len(r.fetching) == 0 })
}

// Initiating a joinReplace chapter jump must immediately cancel any pending boundary turn (r.pushed / r.pulled)
// so an earlier in-flight adjacent-chapter response cannot hijack the reader or falsely mark the current chapter read.
func TestFetchChapterJoinReplaceCancelsBoundaryTurn(t *testing.T) {
	t.Run("forward_joinAppendGo_target_fails", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, crossPages
		h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMin
		ch1ID := apitest.ChapterID(2, 1)
		c1 := h.fake.ChapterState(ch1ID)
		c1.Read, c1.LastPage = false, 0
		h.fake.SetChapter(ch1ID, c1)
		h.connect()
		// Keep debounced page-arrival writes pending so only an actual chapter leave (Flush) can mark chapter 1 read during this test.
		h.a.progress().Delay = time.Hour
		h.openReader("虚构作品 2", "第 1 话")
		h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
		r := h.a.reader
		h.until("chapter 1 loaded", func() bool { return len(r.fetching) == 0 })

		// Hold ChapterPages before advancing past the last page so chapter 2 cannot finish prefetching early.
		releaseCh2 := h.fake.Hold("ChapterPages")
		defer releaseCh2()
		h.pageDown(crossPages)
		h.until("chapter 2 joinAppendGo held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(1)] == joinAppendGo && waiting == 1 && h.reading("第 1 话", crossPages)
		})

		// While chapter 2 is in flight, explicitly pick chapter 3 (joinReplace) and hold it separately.
		releaseCh3 := h.fake.Hold("ChapterPages")
		defer releaseCh3()
		act(func() { h.a.pickChapter(r.chapterStep(2)) })()
		h.until("chapter 3 joinReplace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(2)] == joinReplace && waiting == 2
		})

		// Chapter 2 returns first; it must downgrade to silent append without hijacking or marking chapter 1 read.
		releaseCh2()
		h.until("chapter 2 fetch completed", func() bool { return r.fetching[r.chapterStep(1)] == 0 })
		h.tt.Frame()
		if !h.reading("第 1 话", crossPages) {
			t.Fatalf("in-flight joinAppendGo hijacked reader while joinReplace was pending: got %s page %d", r.here().chapter().name, r.pages[r.index].num+1)
		}
		if h.fake.ChapterState(ch1ID).Read {
			t.Fatal("in-flight joinAppendGo falsely marked chapter 1 read while joinReplace was pending")
		}

		// Chapter 3 then fails; reader must stay on chapter 1's last page with chapter 3's failure capsule and chapter 1 still unread.
		h.fake.SetFailOperation("ChapterPages", true)
		releaseCh3()
		h.until("chapter 3 failure settled", func() bool { return len(r.fetching) == 0 && h.tt.HasText(zh.ReaderCrossFailed("第 3 话")) })
		h.tt.Frame()
		if !h.reading("第 1 话", crossPages) {
			t.Fatalf("after joinReplace failure, reader did not stay on chapter 1 last page: got %s page %d", r.here().chapter().name, r.pages[r.index].num+1)
		}
		if h.fake.ChapterState(ch1ID).Read {
			t.Fatal("chapter 1 was falsely marked read after joinReplace failure")
		}
	})

	t.Run("backward_joinPrepend_target_fails", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages = 3, crossPages
		h.a.cfg.Reading, h.a.cfg.ReaderPreload = "ltr", preloadMin
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 2 话", 1) })
		r := h.a.reader
		h.until("chapter 2 loaded", func() bool { return len(r.fetching) == 0 })

		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()
		h.tt.Key(0, ui.KeyPageUp)
		h.until("chapter 1 joinPrepend held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(0)] == joinPrepend && waiting == 1
		})

		// While chapter 1 prepend is in flight, explicitly pick chapter 3 (joinReplace) and hold it separately.
		releaseCh3 := h.fake.Hold("ChapterPages")
		defer releaseCh3()
		act(func() { h.a.pickChapter(r.chapterStep(2)) })()
		h.until("chapter 3 joinReplace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(2)] == joinReplace && waiting == 2
		})

		// Chapter 1 returns first; it must be discarded without hijacking the reader.
		releaseCh1()
		h.until("chapter 1 fetch completed", func() bool { return r.fetching[r.chapterStep(0)] == 0 })
		h.tt.Frame()
		if !h.reading("第 2 话", 1) {
			t.Fatalf("in-flight joinPrepend hijacked reader while joinReplace was pending: got %s page %d", r.here().chapter().name, r.pages[r.index].num+1)
		}
		if len(r.path) != 1 {
			t.Fatalf("discarded joinPrepend modified path: got len=%d, want 1", len(r.path))
		}

		// Chapter 3 then fails; reader must stay on chapter 2 page 1 with chapter 3's failure capsule.
		h.fake.SetFailOperation("ChapterPages", true)
		releaseCh3()
		h.until("chapter 3 failure settled", func() bool { return len(r.fetching) == 0 && h.tt.HasText(zh.ReaderCrossFailed("第 3 话")) })
		h.tt.Frame()
		if !h.reading("第 2 话", 1) {
			t.Fatalf("after joinReplace failure, reader did not stay on chapter 2 page 1: got %s page %d", r.here().chapter().name, r.pages[r.index].num+1)
		}
	})

	t.Run("upgrade_same_chapter", func(t *testing.T) {
		h := crossHarness(t)
		r := h.a.reader
		releaseCh2 := h.fake.Hold("ChapterPages")
		defer releaseCh2()
		h.pageDown(crossPages)
		h.until("chapter 2 joinAppendGo held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(1)] == joinAppendGo && waiting == 1 && h.reading("第 1 话", crossPages)
		})

		// Picking the same adjacent chapter upgrades its in-flight joinAppendGo to joinReplace.
		act(func() { h.a.pickChapter(r.chapterStep(1)) })()
		if r.fetching[r.chapterStep(1)] != joinReplace {
			t.Fatalf("chapter 2 was not upgraded to joinReplace: got %d", r.fetching[r.chapterStep(1)])
		}
		if r.pushed || r.pulled {
			t.Fatalf("upgrading to joinReplace left pushed=%v pulled=%v", r.pushed, r.pulled)
		}

		releaseCh2()
		h.until("upgraded chapter 2 landed", func() bool { return h.reading("第 2 话", 1) && len(r.fetching) == 0 })
		if r.cross.kind != crossJump {
			t.Fatalf("upgraded chapter 2 cross kind = %v, want crossJump", r.cross.kind)
		}
	})

	t.Run("strip_autoNext_off_downgrade_not_hijacked", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 4, 400, 150
		h.a.cfg.Reading, h.a.cfg.ReaderPreload, h.a.cfg.ReaderAutoNext = "strip", preloadMin, "off"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
		r := h.a.reader
		h.stripToEnd()

		releaseCh2 := h.fake.Hold("ChapterPages")
		defer releaseCh2()
		act(func() { h.a.stripGo(r.chapterStep(1)) })()
		h.until("chapter 2 stripGo held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(1)] == joinAppendGo && waiting == 1
		})

		releaseCh3 := h.fake.Hold("ChapterPages")
		defer releaseCh3()
		act(func() { h.a.pickChapter(r.chapterStep(2)) })()
		h.until("chapter 3 joinReplace held", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.fetching[r.chapterStep(2)] == joinReplace && waiting == 2
		})

		// Chapter 2 returns after r.pushed was cleared; it may append silently below but must not hijack the current chapter.
		releaseCh2()
		h.until("chapter 2 fetch completed", func() bool { return r.fetching[r.chapterStep(1)] == 0 })
		h.tt.Frame()
		if r.here() != r.chapterStep(0) {
			t.Fatalf("downgraded joinAppendGo hijacked reader in strip autoNext=off mode: here=%s", r.here().chapter().name)
		}

		h.fake.SetFailOperation("ChapterPages", true)
		releaseCh3()
		h.until("chapter 3 failure settled", func() bool { return len(r.fetching) == 0 })
		h.tt.Frame()
		if r.here() != r.chapterStep(0) {
			t.Fatalf("after chapter 3 failure, reader left chapter 1: here=%s", r.here().chapter().name)
		}
	})
}
