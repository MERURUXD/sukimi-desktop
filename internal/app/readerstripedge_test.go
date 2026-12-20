package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stripEdgeHarness opens Chapter 1 in strip mode with crossPages per chapter and one screen of preload, so later fetch failures hit the next-chapter request at the bottom.
func stripEdgeHarness(t *testing.T, autoNext bool) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, crossPages, 400, 600
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = "strip", preloadMin
	if !autoNext {
		h.a.cfg.ReaderAutoNext = "off"
	}
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	return h
}

// stripToEnd keeps scrolling to the bottom while page dimensions and the end block settle, until the real bottom is visible and the last page's aspect ratio is known.
func (h *harness) stripToEnd() {
	h.t.Helper()
	r := h.a.reader
	h.until("scroll to bottom", func() bool {
		r.list.ScrollToEnd()
		h.tt.Frame()
		s := r.list.state()
		return s.MaxY() > 0 && r.seesEnd() && r.lastVisible == len(r.pages)-1
	})
}

// In this forward read, show completion and the next chapter below the previous final page. The separator shares that row, preserving page indices.
func TestStripSeparatorBetweenChapters(t *testing.T) {
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("Chapter 2 appended", func() bool { return len(r.pages) >= 6 })
	r.list.ScrollTo(2, style.Start)
	h.until("completion notice below the final page of chapter 1", func() bool { return h.tt.HasText(zh.ReaderCrossFinished("第 1 话")) })
	r.list.ScrollTo(3, style.Start)
	h.until("chapter 2 page 1 in row 4", func() bool { return r.index == 3 && h.reading("第 2 话", 1) })
}

// If strip mode prepends an unread chapter and lands on its last page, name the next chapter without claiming the prepended chapter was finished.
func TestStripBackGlanceNotFinished(t *testing.T) {
	h := unreadHarness(t, "strip")
	r := h.a.reader
	h.tt.Key(0, ui.KeyUp)
	h.until("chapter 2 prepended and positioned at its last page", func() bool { return len(r.path) == 2 && h.reading("第 2 话", 3) })
	h.until("separator below the final page", func() bool {
		return h.tt.HasExactText("第 2 话") || h.tt.HasText(zh.ReaderCrossFinished("第 2 话"))
	})
	if h.tt.HasText(zh.ReaderCrossFinished("第 2 话")) {
		t.Fatal("Prepending chapter 2 and looking at its final page should not show a completion notice")
	}
}

// With auto-advance off, the bottom offers Continue reading and Back to Details. Continue reading appends and scrolls into the next chapter.
func TestStripTailHeldContinues(t *testing.T) {
	h := stripEdgeHarness(t, false)
	r := h.a.reader
	h.stripToEnd()
	h.until("Continue Reading at the end of the strip", func() bool {
		return h.tt.HasText(zh.ReaderCrossContinue("第 2 话")) && h.tt.HasText(zh.ReaderBackToDetail())
	})
	if len(r.path) != 1 {
		t.Fatal("The next chapter was appended despite continuous reading being disabled")
	}
	h.click(zh.ReaderCrossContinue("第 2 话"))
	h.until("reading continued in chapter 2", func() bool { return h.reading("第 2 话", 1) })
}

// Back to Details from a reader opened in Details returns to that detail screen.
func TestStripTailBackToDetail(t *testing.T) {
	h := stripEdgeHarness(t, false)
	h.stripToEnd()
	h.until("Back to Details at the end of the strip", func() bool { return h.tt.HasText(zh.ReaderBackToDetail()) })
	h.click(zh.ReaderBackToDetail())
	h.until("return to details", func() bool { return h.a.screen != screenReader && h.a.shownDetail() != nil })
}

// Failure to load the next chapter shows a reason and Retry at the end. A successful retry appends the chapter below.
func TestStripTailFailedRetries(t *testing.T) {
	h := stripEdgeHarness(t, true)
	r := h.a.reader
	h.fake.SetFailOperation("ChapterPages", true)
	h.stripToEnd()
	h.until("chapter 2 fetch failure at the end of the strip", func() bool { return h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) })
	requests := h.fake.Requests("ChapterPages")
	r.list.ScrollTo(len(r.pages)-3, style.Start)
	h.until("scroll up", func() bool { return r.lastVisible < len(r.pages)-1 })
	h.stripToEnd()
	if got := h.fake.Requests("ChapterPages"); got != requests {
		t.Fatalf("Every scroll retried the failed request: %d to %d", requests, got)
	}
	h.fake.SetFailOperation("ChapterPages", false)
	h.click(zh.CommonRetry())
	h.until("chapter 2 appended after retry", func() bool { return len(r.path) == 2 && !h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) })
}

// At the end of the last chapter, show completion without a Continue reading action.
func TestStripTailLastChapter(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	h.stripToEnd()
	h.until("chapter 3 completion notice at the end of the strip", func() bool { return h.tt.HasText(zh.ReaderCrossFinished("第 3 话")) })
	if h.tt.HasText(zh.ReaderCrossLoading()) || h.tt.HasText(zh.CommonRetry()) {
		t.Fatal("The end of the last chapter should not show loading or Retry")
	}
}

// At the top of a last page taller than the viewport, the page-turn key first scrolls down to reveal the end block. Only another press at the bottom opens completion.
func TestStripTurnAtTallLastPage(t *testing.T) {
	h := endHarness(t, "strip")
	r := h.a.reader
	h.until("top of the final page", func() bool {
		r.list.ScrollTo(len(r.pages)-1, style.Start)
		h.tt.Frame()
		return r.index == len(r.pages)-1 && r.lastVisible == len(r.pages)-1
	})
	h.until("chapter list check to finish", func() bool { return h.a.inflight.Load() == 0 })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("end block visible after scrolling to the bottom", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.settle()
	if r.end != nil {
		t.Fatal("Completion screen opened before the end of the final page was reached")
	}
	h.stripToEnd()
	h.tt.Key(0, ui.KeyPageDown)
	h.until("completion screen after another page turn at the bottom", func() bool { return r.end != nil })
}

// If any source's chapter list is unavailable, the end block offers Retry and reports uncertainty rather than claiming the work is finished.
func TestStripTailUnsure(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第10话")
	u.a.reader.list.ScrollToEnd()
	u.until("uncertain next chapter notice at the end", func() bool { return u.tt.HasText(zh.ReaderRouteUnsure()) && u.tt.HasText(zh.CommonRetry()) })
}

// Next chapter from above the end must surface uncertainty in the top bar when a source's chapter list is missing.
func TestStripNextChapterSaysUnsure(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第10话")
	r := u.a.reader
	u.tt.Frame()
	if r.lastVisible >= len(r.pages)-1 {
		t.Fatalf("The end block is already visible, so the case cannot be tested: page %d is visible", r.lastVisible+1)
	}
	// The offscreen end block is already built and includes the same warning; the top bar adds one more occurrence.
	said := func() (n int) {
		for _, s := range u.tt.Texts() {
			if strings.Contains(s, zh.ReaderRouteUnsure()) {
				n++
			}
		}
		return n
	}
	before := said()
	u.click(zh.ReaderNextChapter())
	u.until("uncertain next chapter notice in the top bar", func() bool { return said() > before })
}

// With auto-advance off, scrolling up within a tall last page while Continue reading loads cancels the request to enter the next chapter.
// The chapter still appends, but returning to the bottom does not restore the intent. Clicking from above the bottom first scrolls there.
func TestStripContinueDropsWhenLeavingBottom(t *testing.T) {
	for _, move := range []string{"stay", "leave", "back"} {
		t.Run(move, func(t *testing.T) {
			h := stripEdgeHarness(t, false)
			r := h.a.reader
			h.stripToEnd()
			h.until("Continue Reading at the end of the strip", func() bool { return h.tt.HasText(zh.ReaderCrossContinue("第 2 话")) })
			// Keep the button visible while the bottom bar's wake area is still offscreen.
			h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, -40)
			h.until("position above the bottom", func() bool { return !r.atBottom() })
			release := h.fake.Hold("ChapterPages")
			defer release()
			h.click(zh.ReaderCrossContinue("第 2 话"))
			h.until("chapter 2 loading", func() bool { return h.tt.HasText(zh.ReaderCrossLoading()) })
			if move != "stay" {
				h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, -120)
				h.until("a slight scroll upward while still on the last page", func() bool { return !r.atBottom() && r.lastVisible == len(r.pages)-1 })
			}
			if move == "back" {
				h.stripToEnd()
			}
			release()
			h.until("chapter 2 appended below", func() bool { return len(r.path) == 2 && len(r.fetching) == 0 })
			h.settle()
			if got, want := h.reading("第 2 话", 1), move == "stay"; got != want {
				t.Fatalf("%s: entered chapter 2 %v, now at %s page %d", move, got, r.here().chapter().name, r.pages[r.index].num+1)
			}
		})
	}
}

// With auto-advance off, explicit forward turns via keyboard or tap zones at the bottom of the strip must continue into the next chapter without duplicate requests.
func TestStripTailHeldKeyAndTapContinue(t *testing.T) {
	t.Run("keyboard", func(t *testing.T) {
		h := stripEdgeHarness(t, false)
		h.stripToEnd()
		h.until("Continue Reading at the end of the strip", func() bool {
			return h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
		})
		before := h.fake.Requests("ChapterPages")
		release := h.fake.Hold("ChapterPages")
		defer release()

		// First turn holds; second turn confirms continuation and starts fetching Chapter 2.
		h.tt.Key(0, ui.KeyPageDown)
		h.tt.Frame()
		if got := h.fake.Requests("ChapterPages"); got != before {
			t.Fatalf("First PageDown with auto-advance off should hold, got %d requests (was %d)", got, before)
		}
		h.tt.Key(0, ui.KeyPageDown)
		h.until("chapter 2 loading after confirming PageDown", func() bool {
			return h.tt.HasText(zh.ReaderCrossLoading()) && len(h.a.reader.fetching) == 1
		})
		// Pressing PageDown again while Chapter 2 is already fetching must not issue duplicate requests.
		h.tt.Key(0, ui.KeyPageDown)
		h.tt.Frame()
		release()
		h.until("entered chapter 2 page 1", func() bool { return h.reading("第 2 话", 1) })
		if got := h.fake.Requests("ChapterPages"); got != before+1 {
			t.Fatalf("Repeated PageDown while loading issued duplicate ChapterPages requests: got %d, want %d", got, before+1)
		}
	})

	t.Run("tap", func(t *testing.T) {
		h := stripEdgeHarness(t, false)
		r := h.a.reader
		h.stripToEnd()
		h.until("Continue Reading at the end of the strip", func() bool {
			return h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
		})
		// Tap in the bottom forward zone away from the centered edge controls and right scrollbar.
		pt := ui.Point{X: 40, Y: r.viewH * 0.8}
		if r.onEdgeControls(pt) {
			t.Fatalf("tap point %v unexpectedly overlaps edge controls", pt)
		}
		h.tt.ClickAt(pt)
		h.tt.Frame()
		h.tt.ClickAt(pt)
		h.until("entered chapter 2 page 1 via tap zone", func() bool { return h.reading("第 2 话", 1) })
	})

	t.Run("failure_falls_back_to_retry", func(t *testing.T) {
		h := stripEdgeHarness(t, false)
		h.stripToEnd()
		h.until("Continue Reading at the end of the strip", func() bool {
			return h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
		})
		h.fake.SetFailOperation("ChapterPages", true)
		h.tt.Key(0, ui.KeyPageDown)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyPageDown)
		h.until("failed end block with Retry after PageDown failure", func() bool {
			return h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) && h.tt.HasText(zh.CommonRetry())
		})
		h.fake.SetFailOperation("ChapterPages", false)
		h.stripToEnd()
		h.tt.Key(0, ui.KeyPageDown)
		h.tt.Frame()
		h.tt.Key(0, ui.KeyPageDown)
		h.until("entered chapter 2 after retrying via PageDown", func() bool { return h.reading("第 2 话", 1) })
	})
}

// At a multi-source conflict boundary in strip mode, the end block offers candidate selection and Back to Details, and both clicking the button and pressing PageDown open the route picker.
func TestStripTailRouteAsk(t *testing.T) {
	conflict := func(t *testing.T, autoNext bool) *unifiedHarness {
		t.Helper()
		parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
		parts = append(parts, numbered("第%d话", 28, 30)...)
		u := routeHarness(t, bamboo(numbered("第%d话", 1, 30)...), unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts})
		u.a.cfg.Reading = "strip"
		if !autoNext {
			u.a.cfg.ReaderAutoNext = "off"
		}
		u.readAt(0, "第27话")
		r := u.a.reader
		u.until("scroll to bottom of chapter 27", func() bool {
			r.list.ScrollToEnd()
			u.tt.Frame()
			s := r.list.state()
			return s.MaxY() > 0 && r.seesEnd() && r.lastVisible == len(r.pages)-1
		})
		return u
	}

	t.Run("button", func(t *testing.T) {
		u := conflict(t, true)
		r := u.a.reader
		if got := u.a.edgeAfter(len(r.pages) - 1).kind; got != edgeAsk {
			t.Fatalf("edgeAfter kind = %v, want edgeAsk (%v)", got, edgeAsk)
		}
		u.until("route ask button and back to details at strip end", func() bool {
			return u.tt.HasText(zh.ReaderRouteAskTitle()) && u.tt.HasText(zh.ReaderBackToDetail())
		})
		u.click(zh.ReaderRouteAskTitle())
		u.until("route ask dialog opened", func() bool {
			return u.a.reader.ask != nil && u.a.reader.ask.open && u.tt.HasText(zh.ReaderRouteAskConflict())
		})
		u.click("第28话 · 竹林书屋")
		u.until("entered chapter 28 page 1", func() bool { return u.reading(0, "第28话", 1) && u.a.reader.ask == nil })
	})

	t.Run("keyboard_with_autonext_off", func(t *testing.T) {
		u := conflict(t, false)
		u.until("route ask button at strip end", func() bool {
			return u.tt.HasText(zh.ReaderRouteAskTitle())
		})
		// Even with auto-advance off, pressing PageDown at an onAsk boundary skips invisible crossHeld and opens the picker directly.
		u.tt.Key(0, ui.KeyPageDown)
		u.until("route ask dialog opened by PageDown", func() bool {
			return u.a.reader.ask != nil && u.a.reader.ask.open && u.tt.HasText(zh.ReaderRouteAskConflict())
		})
		u.click("第28话 · 竹林书屋")
		u.until("entered chapter 28 page 1", func() bool { return u.reading(0, "第28话", 1) && u.a.reader.ask == nil })
	})
}
