package app

import (
	"errors"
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

// stripOfflineHarness saves Chapter 1 (and optionally Chapter 2) locally, opens Chapter 1 in strip mode, and disconnects.
func stripOfflineHarness(t *testing.T, autoNext, cacheNext bool) *harness {
	t.Helper()
	h, _ := offlineHarness(t, func(h *harness) {
		h.a.cfg.Reading, h.a.cfg.ReaderPreload = "strip", preloadMin
		if !autoNext {
			h.a.cfg.ReaderAutoNext = "off"
		}
		h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = crossPages, 400, 600
	})
	h.saveToThisComputer(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()), apitest.ChapterID(2, 1))
	if cacheNext {
		h.saveToThisComputer(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()), apitest.ChapterID(2, 2))
	}
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	act(func() { h.a.conn = nil })()
	return h
}

// Offline in strip mode with auto-advance on and an uncached next chapter, the end block is edgeHeld.
// A forward turn (keyboard or tap zone) must trigger stripGo and surface edgeFailed, and retrying from
// edgeFailed or after turning backward and returning to the bottom must also invoke stripGo.
func TestStripOfflineHeldAutoNextForwardTurn(t *testing.T) {
	h := stripOfflineHarness(t, true, false)
	r := h.a.reader
	h.stripToEnd()

	last := len(r.pages) - 1
	next, ok := r.after(r.path[len(r.path)-1])
	if !ok {
		t.Fatal("expected a next chapter after chapter 1")
	}
	h.until("offline uncached end block shows edgeHeld", func() bool {
		return h.a.edgeAfter(last).kind == edgeHeld && h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
	})
	if len(r.path) != 1 {
		t.Fatalf("expected only chapter 1 in path, got %d", len(r.path))
	}

	// First forward PageDown must trigger stripGo and enter edgeFailed instead of silently staying at edgeHeld.
	h.tt.Key(0, ui.KeyPageDown)
	h.until("offline failure feedback after PageDown", func() bool {
		return r.miss.to == next && h.a.edgeAfter(last).kind == edgeFailed &&
			h.tt.HasText(zh.ReaderCrossFailed("第 2 话")) && h.tt.HasText(zh.CommonRetry())
	})

	// Pressing PageDown again at the bottom in edgeFailed retries stripGo.
	h.stripToEnd()
	sentinel := errors.New("sentinel-retry")
	act(func() { r.miss.err = sentinel })()
	h.tt.Key(0, ui.KeyPageDown)
	h.until("PageDown in edgeFailed retries stripGo", func() bool {
		return r.miss.to == next && r.miss.err != nil && !errors.Is(r.miss.err, sentinel) &&
			h.a.edgeAfter(last).kind == edgeFailed
	})

	// Turning backward with PageUp, returning to the bottom, and turning forward again also retries stripGo.
	h.tt.Key(0, ui.KeyPageUp)
	h.until("left bottom after PageUp", func() bool { return !r.seesEnd() })
	h.stripToEnd()
	act(func() { r.miss.err = sentinel })()
	h.tt.Key(0, ui.KeyPageDown)
	h.until("PageDown after PageUp and returning to bottom retries stripGo", func() bool {
		return r.miss.to == next && r.miss.err != nil && !errors.Is(r.miss.err, sentinel) &&
			h.a.edgeAfter(last).kind == edgeFailed
	})

	// Forward tap zone at the bottom also triggers stripGo.
	h.stripToEnd()
	pt := ui.Point{X: 40, Y: r.viewH * 0.8}
	if r.onEdgeControls(pt) {
		t.Fatalf("tap point %v unexpectedly overlaps edge controls", pt)
	}
	act(func() { r.miss.err = sentinel })()
	h.tt.ClickAt(pt)
	h.until("forward tap zone retries stripGo", func() bool {
		return r.miss.to == next && r.miss.err != nil && !errors.Is(r.miss.err, sentinel) &&
			h.a.edgeAfter(last).kind == edgeFailed
	})
}

// Offline in strip mode with auto-advance on and the next chapter cached locally,
// reaching the bottom must still auto-append the cached next chapter without holding.
func TestStripOfflineCachedAutoNextAppends(t *testing.T) {
	h := stripOfflineHarness(t, true, true)
	r := h.a.reader
	ch2 := apitest.ChapterID(2, 2)
	h.stripToEnd()
	h.until("cached chapter 2 auto-appended while offline", func() bool {
		return len(r.path) == 2 && r.path[1].id == ch2
	})
}

// With auto-advance off while offline and the next chapter uncached, the first forward turn still holds
// in crossHeld and only the second forward turn invokes stripGo and enters edgeFailed.
func TestStripOfflineAutoNextOffHoldsThenFails(t *testing.T) {
	h := stripOfflineHarness(t, false, false)
	r := h.a.reader
	h.stripToEnd()

	last := len(r.pages) - 1
	next, ok := r.after(r.path[len(r.path)-1])
	if !ok {
		t.Fatal("expected a next chapter after chapter 1")
	}
	h.until("offline end block shows edgeHeld", func() bool {
		return h.a.edgeAfter(last).kind == edgeHeld && h.tt.HasText(zh.ReaderCrossContinue("第 2 话"))
	})

	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Frame()
	if r.cross.kind != crossHeld || r.miss.to != (step{}) {
		t.Fatalf("first PageDown with autoNext off should hold in crossHeld without failing, got cross=%v miss=%v", r.cross.kind, r.miss.to)
	}

	h.tt.Key(0, ui.KeyPageDown)
	h.until("second PageDown invokes stripGo and enters edgeFailed", func() bool {
		return r.cross.kind == crossNone && r.miss.to == next && h.a.edgeAfter(last).kind == edgeFailed &&
			h.tt.HasText(zh.ReaderCrossFailed("第 2 话"))
	})
}

// In strip mode with auto-advance off, reaching a multi-source conflict (onAsk) must render interactive
// Continue and Back to Details buttons registered as edge controls, open the candidate panel when clicking
// Continue without triggering a stray page turn, and open the candidate panel directly on the first PageDown
// without writing an invisible crossHeld state (including after dismissing, turning back with PageUp, and returning).
func TestStripOnAskAutoNextOffEdgeActionsAndPageDown(t *testing.T) {
	parts := append(numbered("第 %d 话", 1, 26), "第 27 话 上", "第 27 话 下")
	parts = append(parts, numbered("第 %d 话", 28, 30)...)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 30)...), paper(parts...))
	u.a.cfg.Reading = "strip"
	u.a.cfg.ReaderAutoNext = "off"
	u.readAt(0, "第27话")
	r := u.a.reader

	scrollToBottom := func() {
		t.Helper()
		u.until("scroll to bottom", func() bool {
			r.list.ScrollToEnd()
			u.tt.Frame()
			s := r.list.state()
			return s.MaxY() > 0 && r.seesEnd() && r.lastVisible == len(r.pages)-1
		})
	}
	scrollToBottom()

	last := len(r.pages) - 1
	if got := u.a.edgeAfter(last).kind; got != edgeDone {
		t.Fatalf("expected edgeDone at onAsk boundary, got %v", got)
	}
	u.until("end block shows Continue and Back to Details buttons", func() bool {
		return len(r.edgeEls) > 0 &&
			u.tt.HasText(zh.ReaderCrossContinueAny()) &&
			u.tt.HasText(zh.ReaderBackToDetail())
	})

	btnRect, ok := u.tt.Find(zh.ReaderCrossContinueAny())
	if !ok {
		t.Fatalf("expected %q button in strip end block", zh.ReaderCrossContinueAny())
	}
	btnCenter := ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2}
	if !r.onEdgeControls(btnCenter) {
		t.Fatalf("Continue button center %v should be registered in r.edgeControls", btnCenter)
	}

	// Clicking Continue opens the candidate panel without changing page index.
	beforeIdx := r.index
	u.tt.ClickAt(btnCenter)
	u.until("candidate panel opened via Continue button", func() bool {
		return r.ask != nil && u.tt.HasText(zh.ReaderRouteAskConflict())
	})
	if r.index != beforeIdx {
		t.Fatalf("clicking Continue should not trigger a stray page turn: index %d -> %d", beforeIdx, r.index)
	}
	if r.cross.kind == crossHeld {
		t.Fatalf("expected no crossHeld after clicking Continue, got %v", r.cross.kind)
	}

	// Dismiss the candidate panel with Escape.
	u.tt.Key(0, ui.KeyEscape)
	u.until("candidate panel closed", func() bool { return r.ask == nil })

	// Pressing PageDown directly at the bottom must open the candidate panel on the first press without writing crossHeld.
	u.tt.Key(0, ui.KeyPageDown)
	u.until("candidate panel opened directly on first PageDown", func() bool {
		return r.ask != nil && u.tt.HasText(zh.ReaderRouteAskConflict())
	})
	if r.cross.kind == crossHeld {
		t.Fatalf("first PageDown on strip onAsk should not write invisible crossHeld, got %v", r.cross.kind)
	}

	// Dismiss, press PageUp to go back, scroll back to the bottom, and press PageDown again: panel must reopen reliably.
	u.tt.Key(0, ui.KeyEscape)
	u.until("candidate panel closed before PageUp", func() bool { return r.ask == nil })

	// Focus is back on the Continue button inside the list. PageUp must still turn a page like Up, not scroll the list by a viewport.
	u.tt.Key(0, ui.KeyPageUp)
	u.until("PageUp moves off the bottom", func() bool { return !r.seesEnd() || r.index < last })
	paged := r.list.state().Y()
	scrollToBottom()
	u.tt.Key(0, ui.KeyUp)
	u.until("Up moves off the bottom", func() bool { return !r.seesEnd() || r.index < last })
	if turned := r.list.state().Y(); paged != turned {
		t.Fatalf("PageUp with focus in the list scrolled to %v, want the page turn's %v", paged, turned)
	}

	scrollToBottom()
	u.tt.Key(0, ui.KeyPageDown)
	u.until("candidate panel reopens reliably after PageUp and returning to bottom", func() bool {
		return r.ask != nil && u.tt.HasText(zh.ReaderRouteAskConflict())
	})
	if r.cross.kind == crossHeld {
		t.Fatalf("repeated PageDown on strip onAsk should not write crossHeld, got %v", r.cross.kind)
	}

	// With focus still in the list, PageUp must also leave the completion screen above it.
	u.tt.Key(0, ui.KeyEscape)
	u.until("candidate panel closed before completion", func() bool { return r.ask == nil })
	act(func() { u.a.finish(r.path[len(r.path)-1]) })()
	u.until("completion screen", func() bool { return r.end != nil })
	u.tt.Key(0, ui.KeyPageUp)
	u.until("PageUp leaves the completion screen", func() bool { return r.end == nil })
}

// Online in strip mode with auto-advance on, if the background next-chapter prefetch failed,
// turning forward at the bottom must clear the failure, retry with joinAppendGo, and land on chapter 2 page 1.
func TestStripOnlineAutoNextPastEndRetriesFailedPrefetch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, crossPages, 400, 600
	h.a.cfg.Reading, h.a.cfg.ReaderPreload, h.a.cfg.ReaderAutoNext = "strip", preloadMin, "on"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	r := h.a.reader
	next, ok := r.after(r.path[0])
	if !ok {
		t.Fatal("expected a next chapter after chapter 1")
	}

	h.fake.SetFailOperation("ChapterPages", true)
	h.stripToEnd()
	last := len(r.pages) - 1
	h.until("chapter 2 background prefetch failed", func() bool {
		return r.miss.to == next && h.a.edgeAfter(last).kind == edgeFailed &&
			h.tt.HasText(zh.ReaderCrossFailed("第 2 话"))
	})

	// The retry panel increases the scroll range when it replaces the
	// loading indicator. Start the key press at the end of this layout.
	h.stripToEnd()
	h.fake.SetFailOperation("ChapterPages", false)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("PageDown retries chapter 2 and lands on page 1", func() bool {
		return r.miss.to == (step{}) && len(r.path) == 2 && r.path[1] == next && h.reading("第 2 话", 1)
	})
}

// Online in strip mode with auto-advance on, if the background next-chapter prefetch (joinAppend) is still in flight,
// turning forward at the bottom must upgrade it to joinAppendGo and land on chapter 2 page 1 once it completes.
func TestStripOnlineAutoNextPastEndUpgradesInflightPrefetch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, crossPages, 400, 600
	h.a.cfg.Reading, h.a.cfg.ReaderPreload, h.a.cfg.ReaderAutoNext = "strip", preloadMin, "on"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	r := h.a.reader
	next, ok := r.after(r.path[0])
	if !ok {
		t.Fatal("expected a next chapter after chapter 1")
	}

	release := h.fake.Hold("ChapterPages")
	defer release()
	h.stripToEnd()
	h.until("chapter 2 prefetch in flight as joinAppend", func() bool {
		return r.fetching[next] == joinAppend
	})

	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Frame()
	if got := r.fetching[next]; got != joinAppendGo {
		t.Fatalf("expected in-flight chapter 2 fetch to upgrade to joinAppendGo (%d), got %d", joinAppendGo, got)
	}

	release()
	h.until("chapter 2 appended and entered on page 1", func() bool {
		return len(r.path) == 2 && r.path[1] == next && h.reading("第 2 话", 1)
	})
}

// Online in strip mode with auto-advance on, if an in-flight prefetch is upgraded to joinAppendGo by PageDown
// and the reader then turns backward off the bottom before the response arrives, it must downgrade to a silent append.
func TestStripOnlineAutoNextPastEndUpgradeDowngradesOffEnd(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, crossPages, 400, 600
	h.a.cfg.Reading, h.a.cfg.ReaderPreload, h.a.cfg.ReaderAutoNext = "strip", preloadMin, "on"
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
	r := h.a.reader
	next, ok := r.after(r.path[0])
	if !ok {
		t.Fatal("expected a next chapter after chapter 1")
	}

	release := h.fake.Hold("ChapterPages")
	defer release()
	h.stripToEnd()
	h.until("chapter 2 prefetch in flight as joinAppend", func() bool {
		return r.fetching[next] == joinAppend
	})

	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Frame()
	if got := r.fetching[next]; got != joinAppendGo {
		t.Fatalf("expected in-flight chapter 2 fetch to upgrade to joinAppendGo (%d), got %d", joinAppendGo, got)
	}

	h.tt.Key(0, ui.KeyPageUp)
	h.until("left bottom before response arrives", func() bool { return !r.seesEnd() })
	beforeIdx := r.index

	release()
	h.until("chapter 2 silently appended without hijacking viewport", func() bool {
		_, busy := r.fetching[next]
		return len(r.path) == 2 && r.path[1] == next && !busy
	})
	if r.index != beforeIdx || r.here() != r.path[0] {
		t.Fatalf("expected viewport to stay on chapter 1 index %d after leaving bottom, got index=%d chapter=%v", beforeIdx, r.index, r.here())
	}
}
