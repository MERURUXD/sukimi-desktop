package app

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// sheetHarness opens Updates on one cell for each count of chapters, newest first, all of today.
func sheetHarness(t *testing.T, counts ...int) *harness {
	t.Helper()
	h := updatesHarness(t, len(counts))
	// Cells that open for the first time, as on a first visit.
	h.setUpdates()
	clear(h.a.updates.open)
	h.setUpdates(sheetUpdates(h, counts...)...)
	return h
}

func sheetUpdates(h *harness, counts ...int) (rows []update) {
	now := testerNow(h.tt)
	at := max(now.Unix()-600, localDayStart(now, time.Local).Unix()+180)
	for i, n := range counts {
		for k := n; k > 0; k-- {
			id := 900000 + i*1000 + k
			if k <= 5 {
				id = apitest.ChapterID(i+1, k)
			}
			rows = append(rows, update{id: id, manga: i + 1, name: sheetChapter(k), title: sheetTitle(i + 1), source: "虚构来源", fetched: at - int64(i)})
		}
	}
	return rows
}

func sheetTitle(manga int) string { return "虚构作品 " + strconv.Itoa(manga) }

func sheetChapter(k int) string { return "第 " + strconv.Itoa(k) + " 话" }

func sheetLabel(manga, k int) string {
	return zh.UpdatesNestedLabel(sheetTitle(manga), sheetChapter(k), zh.UpdatesUnread())
}

func (h *harness) sheet(manga int) *feedSheet {
	return h.a.updates.sheetOf(h.a.updateSlot(localDay(testerNow(h.tt)), manga))
}

func (h *harness) rectOf(label string) ui.Rect {
	h.t.Helper()
	r, ok := h.tt.Find(label)
	if !ok {
		h.t.Fatalf("%q does not show; visible text: %q", label, h.tt.Texts())
	}
	return r
}

// frames advances the clock as a window draws.
func (h *harness) frames(n int) {
	for range n {
		h.tt.Advance(time.Second / 60)
	}
}

// An open sheet covers the cells below, moves none of them, and takes the clicks over them.
func TestFeedSheetCoversCellsBelow(t *testing.T) {
	for name, motion := range map[string]bool{"motion": true, "reduced motion": false} {
		t.Run(name, func(t *testing.T) {
			h := sheetHarness(t, 3, 1, 1)
			if motion {
				h.motionOn()
			}
			two, three := h.rectOf(sheetTitle(2)), h.rectOf(sheetTitle(3))
			h.click(sheetTitle(1))
			h.settle()
			if a, b := h.rectOf(sheetTitle(2)), h.rectOf(sheetTitle(3)); a != two || b != three {
				t.Errorf("Opening a sheet moved the cells below from %v and %v to %v and %v", two, three, a, b)
			}
			h.click(sheetLabel(1, 1))
			h.until("the chapter of the sheet open", func() bool { return h.a.screen == screenReader && h.tt.HasText(sheetTitle(1)+" · "+sheetChapter(1)) })
		})
	}
}

func TestFeedSheetOneAtATime(t *testing.T) {
	h := sheetHarness(t, 2, 2, 2)
	h.click(sheetTitle(3))
	h.settle()
	h.click(sheetTitle(1))
	h.settle()
	if !h.sheet(1).open.Peek() || h.sheet(3).open.Peek() || h.sheet(3).pose.Peek() != 0 {
		t.Errorf("open: first %v, third %v at %v; want only the first", h.sheet(1).open.Peek(), h.sheet(3).open.Peek(), h.sheet(3).pose.Peek())
	}
}

// A second click on the way turns the sheet back from where it is.
func TestFeedSheetTurnsBackHalfway(t *testing.T) {
	h := sheetHarness(t, 3, 1)
	h.motionOn()
	h.settle()
	s := h.sheet(1)
	h.click(sheetTitle(1))
	h.frames(4)
	at := s.pose.Peek()
	if at <= 0.05 || at >= 0.95 {
		t.Fatalf("After 4 frames the sheet should be on its way, not at %v", at)
	}
	h.click(sheetTitle(1))
	if d := s.pose.Peek() - at; d < -0.25 || d > 0.25 {
		t.Errorf("The sheet jumped from %v to %v as it turned back", at, s.pose.Peek())
	}
	low := s.pose.Peek()
	for range 60 {
		h.frames(1)
		low = min(low, s.pose.Peek())
	}
	if s.pose.Peek() != 0 || low < 0 {
		t.Errorf("The sheet should shut without passing 0: at %v, lowest %v", s.pose.Peek(), low)
	}
	if _, ok := h.tt.Find(sheetLabel(1, 1)); ok {
		t.Error("A shut sheet should not list its chapters")
	}
}

func TestFeedSheetReducedMotionJumps(t *testing.T) {
	h := sheetHarness(t, 3, 1)
	h.click(sheetTitle(1))
	h.frames(2)
	if s := h.sheet(1); s.pose.Peek() != 1 {
		t.Errorf("With reduced motion the sheet should be open at once, not at %v", s.pose.Peek())
	}
}

func TestFeedSheetEscapeReturnsFocus(t *testing.T) {
	h := sheetHarness(t, 2, 1)
	h.click(sheetTitle(1))
	h.settle()
	if err := h.tt.Focus(sheetLabel(1, 1)); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	s := h.sheet(1)
	if s.open.Peek() || h.a.section != sectionUpdate {
		t.Fatalf("Esc should shut the sheet and stay on Updates: open %v, section %v", s.open.Peek(), h.a.section)
	}
	if !s.head.Focused() {
		t.Error("The focus should go from the sheet to its card")
	}
}

func TestFeedSheetOutsidePress(t *testing.T) {
	h := sheetHarness(t, 2, 1)
	h.click(sheetTitle(1))
	h.settle()
	r := h.rectOf(sheetLabel(1, 1))
	// A menu of one of its rows is no press outside, nor is the press that closes the menu.
	if err := h.tt.RightClick(sheetLabel(1, 1)); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.sheet(1).open.Peek() {
		t.Fatal("The menu of a chapter shut its sheet")
	}
	h.tt.CloseMenu()
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	h.sheet(1).open.Set(true)
	h.settle()
	h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: 690})
	h.settle()
	if h.sheet(1).open.Peek() {
		t.Error("A press outside should shut the sheet")
	}
}

// A sheet that would end below the window takes the page along, also at its very end.
func TestFeedSheetScrollsIntoView(t *testing.T) {
	h := sheetHarness(t, 2, 2, 2, 2, 5)
	h.motionOn()
	h.tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 5000)
	h.settle()
	h.click(sheetTitle(5))
	h.settle()
	h.settle()
	s := h.sheet(5)
	view := h.a.updates.sheets.view.Bounds()
	if got := s.body.Bounds(); got.Y+got.H > view.Y+view.H-sheetBelow+3 {
		t.Errorf("The sheet ends at %v, below %v of the window", got.Y+got.H, view.Y+view.H-sheetBelow)
	}
	if got := s.head.Bounds().Y; got < view.Y {
		t.Errorf("The title of the sheet went out of sight, to %v", got)
	}
}

// A scroll of the user takes the page from the sheet, however little it goes back.
func TestFeedSheetScrollGivesWayToUser(t *testing.T) {
	h := sheetHarness(t, 1, 1, 5, 1, 1, 1, 1, 1)
	h.motionOn()
	h.settle()
	state := h.a.updates.list.state()
	y := func() float32 { return ui.Untrack(state.Y) }
	h.click(sheetTitle(3))
	last := y()
	for range 60 {
		last = y()
		h.frames(1)
		if y()-last > 8 {
			break
		}
	}
	step := y() - last
	if step <= 8 {
		t.Fatalf("The page should come along with the sheet, not by %v", step)
	}
	was := y()
	h.tt.Scroll(ui.Point{X: 600, Y: 60}, 0, -step/2)
	h.frames(30)
	if y() >= was {
		t.Errorf("The page went on from %v to %v after the user scrolled back by %v", was, y(), step/2)
	}
}

// The last cell of the page gets its second chapters from a refresh, which leaves the rows of the list as they were.
func TestFeedSheetScrollsIntoViewAfterRefresh(t *testing.T) {
	h := sheetHarness(t, 1, 1, 1, 1, 1)
	h.settle()
	h.setUpdates(sheetUpdates(h, 1, 1, 1, 1, 5)...)
	h.tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 5000)
	h.settle()
	h.click(sheetTitle(5))
	h.settle()
	h.settle()
	view := h.a.updates.sheets.view.Bounds()
	if got := h.sheet(5).body.Bounds(); got.Y+got.H > view.Y+view.H-sheetBelow+3 {
		t.Errorf("The sheet ends at %v, below %v of the window", got.Y+got.H, view.Y+view.H-sheetBelow)
	}
}

func TestFeedSheetLongListScrolls(t *testing.T) {
	h := sheetHarness(t, 24, 1)
	h.click(sheetTitle(1))
	h.settle()
	s := h.sheet(1)
	if got := s.body.Bounds().H; math.Abs(float64(got-sheetRowsH-sheetPad)) > 0.1 {
		t.Errorf("24 chapters open to %v, want the cap of %v", got, sheetRowsH+sheetPad)
	}
	page := ui.Untrack(h.a.updates.list.state().Y)
	r := h.rectOf(sheetLabel(1, 22))
	h.tt.Scroll(r.Center(), 0, 5000)
	h.settle()
	if ui.Untrack(s.scroll.Y) == 0 || ui.Untrack(h.a.updates.list.state().Y) != page {
		t.Errorf("The wheel should scroll the chapters, not the page: %v, page %v to %v", ui.Untrack(s.scroll.Y), page, ui.Untrack(h.a.updates.list.state().Y))
	}
	if last := h.rectOf(sheetLabel(1, 1)); last.Y+last.H > s.body.Bounds().Y+s.body.Bounds().H {
		t.Errorf("The last chapter should come into view, not %v", last)
	}
}

func TestFeedSheetBadge(t *testing.T) {
	h := sheetHarness(t, 3, 1)
	if !h.tt.HasExactText(zh.UpdatesCountBadge(3)) || h.tt.HasExactText(zh.UpdatesCountBadge(1)) {
		t.Errorf("Only a cover of several chapters should carry their count; visible text: %q", h.tt.Texts())
	}
}

// The sheet stays as it was while a chapter of it is read, and the chapter's dot goes.
func TestFeedSheetStaysThroughReading(t *testing.T) {
	h := sheetHarness(t, 3, 1)
	h.click(sheetTitle(1))
	h.settle()
	h.click(sheetLabel(1, 2))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to Updates", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.UpdatesCheck()) })
	rows := sheetUpdates(h, 3, 1)
	rows[1].read = true
	h.setUpdates(rows...)
	h.settle()
	if s := h.sheet(1); !s.open.Peek() || s.pose.Peek() != 1 {
		t.Errorf("The sheet should still be open: %v at %v", s.open.Peek(), s.pose.Peek())
	}
	h.rectOf(zh.UpdatesNestedLabel(sheetTitle(1), sheetChapter(2), zh.UpdatesRead()))
	h.rectOf(sheetLabel(1, 1))
}

// Tabbing through head, cover, and chapters keeps the sheet open; tabbing past the last chapter
// closes the sheet without stealing focus back to the sheet header.
func TestFeedSheetTabPastEndShutsWithoutStealingFocus(t *testing.T) {
	h := sheetHarness(t, 2, 1, 1)
	h.click(sheetTitle(1))
	h.settle()
	s := h.sheet(1)
	if !s.open.Peek() {
		t.Fatal("sheet 1 did not open")
	}
	if err := h.tt.Focus(sheetTitle(1)); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !s.head.Focused() {
		t.Fatal("expected focus on sheet 1 header")
	}

	// Tab through internal controls (cover button, chapters, and their trailing actions).
	// The sheet must remain open while focus is still inside it, and close once focus leaves to the next card.
	sawCover := false
	sawChapter := false
	leftSheet := false
	for range 20 {
		h.tt.Key(0, ui.KeyTab)
		h.settle()
		if h.tt.Focused(zh.FeedDetailsFor(sheetTitle(1))) {
			sawCover = true
		}
		if h.tt.Focused(sheetLabel(1, 2)) || h.tt.Focused(sheetLabel(1, 1)) {
			sawChapter = true
		}
		if h.tt.Focused(sheetTitle(2)) || h.tt.Focused(zh.FeedDetailsFor(sheetTitle(2))) {
			leftSheet = true
			break
		}
		if !s.open.Peek() {
			t.Fatalf("sheet closed prematurely while tabbing inside it (sawCover=%v sawChapter=%v)", sawCover, sawChapter)
		}
	}
	if !sawCover || !sawChapter {
		t.Fatalf("expected Tab to visit cover and chapter rows before leaving sheet (sawCover=%v sawChapter=%v)", sawCover, sawChapter)
	}
	if !leftSheet {
		t.Fatal("Tab did not advance focus to the next card below the open sheet")
	}
	if s.open.Peek() || s.pose.Peek() != 0 {
		t.Errorf("sheet should shut when Tab leaves it: open=%v pose=%v", s.open.Peek(), s.pose.Peek())
	}
	if s.head.Focused() {
		t.Error("closing on Tab blur must not steal focus back to the sheet header")
	}
}

// Pressing Shift+Tab from an open sheet's header shuts the sheet without stealing focus back.
func TestFeedSheetShiftTabFromHeadShutsWithoutStealingFocus(t *testing.T) {
	h := sheetHarness(t, 1, 2, 1)
	h.click(sheetTitle(2))
	h.settle()
	s := h.sheet(2)
	if !s.open.Peek() {
		t.Fatal("sheet 2 did not open")
	}
	if err := h.tt.Focus(sheetTitle(2)); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !s.head.Focused() {
		t.Fatal("expected focus on sheet 2 header")
	}

	h.tt.Key(ui.Shift, ui.KeyTab)
	h.settle()
	if s.open.Peek() || s.pose.Peek() != 0 {
		t.Errorf("sheet should shut when Shift+Tab leaves its header: open=%v pose=%v", s.open.Peek(), s.pose.Peek())
	}
	if s.head.Focused() {
		t.Error("closing on Shift+Tab blur must not steal focus back to the sheet header")
	}
}

// Opening a context menu, manga details, or reader moves focus out of the sheet
// without triggering blur auto-close.
func TestFeedSheetBlurGuardsKeepSheetOpen(t *testing.T) {
	t.Run("context menu", func(t *testing.T) {
		h := sheetHarness(t, 2, 1)
		h.click(sheetTitle(1))
		h.settle()
		if err := h.tt.Focus(sheetTitle(1)); err != nil {
			t.Fatal(err)
		}
		h.settle()
		h.tt.Key(ui.Shift, ui.KeyF10)
		h.settle()
		if h.a.menu == nil {
			t.Fatal("expected context menu to open")
		}
		if !h.sheet(1).open.Peek() {
			t.Error("opening context menu should not auto-close the sheet")
		}
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
		if h.a.menu != nil {
			t.Error("Escape should close context menu")
		}
		if !h.sheet(1).open.Peek() {
			t.Error("closing context menu with Escape should keep the sheet open")
		}
	})

	t.Run("open detail from cover", func(t *testing.T) {
		h := sheetHarness(t, 2, 1)
		h.click(sheetTitle(1))
		h.settle()
		if err := h.tt.Focus(zh.FeedDetailsFor(sheetTitle(1))); err != nil {
			t.Fatal(err)
		}
		h.settle()
		h.tt.Key(0, ui.KeyEnter)
		h.until("detail page", func() bool { return h.a.shownDetail() != nil })
		if !h.sheet(1).open.Peek() {
			t.Error("opening manga details from cover should not auto-close the sheet")
		}
	})

	t.Run("open reader from chapter", func(t *testing.T) {
		h := sheetHarness(t, 2, 1)
		h.click(sheetTitle(1))
		h.settle()
		if err := h.tt.Focus(sheetLabel(1, 1)); err != nil {
			t.Fatal(err)
		}
		h.settle()
		h.tt.Key(0, ui.KeyEnter)
		h.until("reader", func() bool { return h.a.screen == screenReader })
		if !h.sheet(1).open.Peek() {
			t.Error("opening reader from chapter should not auto-close the sheet")
		}
	})
}
