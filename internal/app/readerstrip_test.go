package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// stripHarness opens the unread third chapter of fictional title 2 with w×h page images and waits for the visible images to load.
func stripHarness(t *testing.T, pages, w, h int) *harness {
	t.Helper()
	hs := progressHarness(t, 2)
	hs.fake.Pages, hs.fake.PageWidth, hs.fake.PageHeight = pages, w, h
	hs.a.cfg.Reading = "strip"
	hs.read("第 3 话")
	r := hs.a.reader
	hs.until("first screen of images loaded", func() bool {
		_, last := r.list.Visible()
		for i := 0; i <= last && i < len(r.pages); i++ {
			if r.pages[i].aspect == 0 {
				return false
			}
		}
		return last >= 0
	})
	return hs
}

// A short chapter can fit without scrolling. First layout already exposes its last page, so mark it read on close.
func TestStripShortChapterShownWholeMarksRead(t *testing.T) {
	h := stripHarness(t, 2, 400, 100)
	r := h.a.reader
	h.until("both pages visible", func() bool { return r.lastVisible == 1 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed", func() bool { return h.a.screen != screenReader })
	h.until("mark as read", func() bool { return h.fake.ChapterState(apitest.ChapterID(2, 3)).Read })
}

// When the viewport grows without scrolling, newly exposed pages also count as seen.
func TestStripTallerWindowUpdatesLastVisible(t *testing.T) {
	h := stripHarness(t, 6, 400, 300)
	r := h.a.reader
	h.tt.Resize(float32(testerW), 560)
	h.until("visible range in the short window", func() bool { _, last := r.list.Visible(); return last >= 0 && r.lastVisible == last })
	before := r.lastVisible
	h.tt.Resize(float32(testerW), 900)
	h.until("one more page becomes visible after increasing the height", func() bool { _, last := r.list.Visible(); return last > before && r.lastVisible == last })
}

// Jump to an already fully visible page by aligning it to the viewport top, not just changing the page number.
func TestStripJumpAlignsVisiblePageToTop(t *testing.T) {
	h := stripHarness(t, 12, 400, 100)
	r := h.a.reader
	h.until("page 2 visible", func() bool { return r.lastVisible >= 1 })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("page 2 aligned to the top edge", func() bool {
		first, _ := r.list.Visible()
		return r.index == 1 && first == 1 && r.list.state().Y() > 0
	})
}

// Prepending a chapter shifts indices. Retrying the failed page must still request that exact page.
func TestStripRetryAfterPrependReloadsFailedPage(t *testing.T) {
	h := progressHarness(t, 2)
	h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 400, 100
	h.fake.SetBadPages(map[int]bool{0: true})
	h.a.cfg.Reading = "strip"
	h.read(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	r := h.a.reader
	h.until("Chapter 2 page 1 fails to load", func() bool { return h.tt.HasText(zh.ReaderPageLoadFailed()) })
	h.fake.SetBadPages(nil)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Chapter 1 prepended", func() bool { return r.chapterIndex(0) == 0 && r.pages[0].image != nil })
	failed := pageKey{apitest.ChapterID(2, 2), 0}
	if i := r.find(failed); i < 0 || r.pages[i].err == nil {
		t.Fatalf("Chapter 2 page 1 should still show the error state: %d", i)
	}
	// The error placeholder uses an unknown aspect ratio and is tall. Align it to the top to place Retry above the bottom bar.
	h.post(act(func() { r.list.ScrollTo(r.find(failed), style.Start) }))
	h.until("error page aligned to the top edge", func() bool { first, _ := r.list.Visible(); return first == r.find(failed) })
	h.click(zh.ReaderRetry())
	h.until("visible after retry", func() bool { i := r.find(failed); return i >= 0 && r.pages[i].image != nil })
}

// At the bottom of a strip with multiple short pages visible, the first forward turn must open completion immediately
// without bumping r.index, and turning backward must land on the preceding page rather than the already-top page.
func TestStripBottomShortPagesForwardTurn(t *testing.T) {
	h := stripHarness(t, 6, 400, 150)
	r := h.a.reader
	// Pages landing after the scroll would grow the list and push the end out of view.
	h.until("pages and chapter list to load", func() bool { return h.a.inflight.Load() == 0 })
	h.stripToEnd()
	if !r.seesEnd() || r.index >= len(r.pages)-1 {
		t.Fatalf("expected bottom with multiple short pages visible: seesEnd=%v index=%d last=%d", r.seesEnd(), r.index, len(r.pages)-1)
	}
	orig := r.index

	triggers := []struct {
		name string
		fire func()
		back func()
	}{
		{
			name: "KeyDown",
			fire: func() { h.tt.Key(0, ui.KeyDown) },
			back: func() { h.tt.Key(0, ui.KeyUp) },
		},
		{
			name: "KeyPageDown",
			fire: func() { h.tt.Key(0, ui.KeyPageDown) },
			back: func() { h.tt.Key(0, ui.KeyPageUp) },
		},
		{
			name: "KeySpace",
			fire: func() { h.tt.Key(0, ui.KeySpace) },
			back: func() { h.tt.Key(ui.Shift, ui.KeySpace) },
		},
		{
			name: "ForwardTapZone",
			fire: func() { h.tt.ClickAt(ui.Point{X: 80, Y: r.viewH * 0.85}) },
			back: func() { h.tt.Key(0, ui.KeyUp) },
		},
	}

	for _, tc := range triggers {
		tc.fire()
		h.tt.Frame()
		if r.end == nil {
			t.Fatalf("%s: expected completion screen on first forward turn, got end=nil index=%d (orig=%d)", tc.name, r.index, orig)
		}
		if r.index != orig {
			t.Fatalf("%s: expected r.index to remain %d, got %d", tc.name, orig, r.index)
		}
		// Exiting completion returns to orig without losing position.
		tc.back()
		h.tt.Frame()
		if r.end != nil || r.index != orig {
			t.Fatalf("%s: after exiting completion expected end=nil index=%d, got end=%v index=%d", tc.name, orig, r.end != nil, r.index)
		}
		// A subsequent backward turn must move to orig-1, not stay on orig.
		if tc.name == "ForwardTapZone" {
			h.tt.ClickAt(ui.Point{X: 80, Y: r.viewH * 0.15})
		} else {
			tc.back()
		}
		h.until(tc.name+" backward turn moves to previous page", func() bool { return r.index == orig-1 })
		h.stripToEnd()
		if r.index != orig {
			t.Fatalf("%s: after returning to bottom expected index=%d, got %d", tc.name, orig, r.index)
		}
	}
}

// With auto-advance off and multiple short pages visible at the bottom of a non-last chapter,
// the first forward turn holds at the chapter boundary and the second continues into the next chapter.
func TestStripBottomShortPagesHeldContinues(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 6, 400, 150
	h.a.cfg.Reading, h.a.cfg.ReaderPreload, h.a.cfg.ReaderAutoNext = "strip", preloadMin, "off"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	r := h.a.reader
	h.stripToEnd()
	if !r.seesEnd() || r.index >= len(r.pages)-1 {
		t.Fatalf("expected bottom with multiple short pages visible: seesEnd=%v index=%d last=%d", r.seesEnd(), r.index, len(r.pages)-1)
	}
	orig := r.index

	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if r.cross.kind != crossHeld || r.index != orig || len(r.path) != 1 {
		t.Fatalf("expected crossHeld at index=%d with 1 chapter, got cross=%v index=%d path=%d", orig, r.cross.kind, r.index, len(r.path))
	}

	h.tt.Key(0, ui.KeyDown)
	h.until("continued into chapter 2", func() bool { return len(r.path) == 2 && h.reading("第 2 话", 1) })
}

// When the next short chapter is already appended and auto-advance is off, reaching the bottom while r.index is still
// in the previous chapter must hold at the chapter boundary instead of jumping straight to pastEnd.
func TestStripBottomShortPagesAppendedNextHeld(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 2, 400, 100
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	r := h.a.reader
	h.until("chapter 2 appended and all pages shaped", func() bool {
		if len(r.path) < 2 || len(r.pages) < 4 {
			return false
		}
		for _, p := range r.pages {
			if p.aspect == 0 {
				return false
			}
		}
		return true
	})
	// Keep r.index in chapter 1 while chapter 2's end is already visible at the bottom.
	h.a.cfg.ReaderAutoNext = "off"
	h.until("bottom visible while r.index still in chapter 1", func() bool {
		r.list.ScrollToEnd()
		h.tt.Frame()
		return r.seesEnd() && r.pages[r.index].step != r.pages[len(r.pages)-1].step
	})
	fromStep := r.here()
	nextStep := r.path[r.pages[r.index].step+1]
	pathLen := len(r.path)

	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if r.cross.kind != crossHeld || r.cross.from != fromStep || r.cross.to != nextStep {
		t.Fatalf("expected crossHeld from %v to %v, got kind=%v from=%v to=%v", fromStep, nextStep, r.cross.kind, r.cross.from, r.cross.to)
	}
	if r.end != nil || len(r.path) != pathLen {
		t.Fatalf("expected to stay held without calling pastEnd, got end=%v path=%d (want %d)", r.end != nil, len(r.path), pathLen)
	}

	// Second forward turn overrides the hold and continues smoothly.
	h.tt.Key(0, ui.KeyDown)
	h.until("smooth continuation after hold", func() bool {
		return r.cross.kind != crossHeld && (r.end != nil || len(r.path) > pathLen || r.here() != fromStep)
	})
}
