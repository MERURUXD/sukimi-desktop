package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

var swipeAt = ui.Point{X: 500, Y: 400}

// fingers moves two fingers by (dx, dy) in n steps, one 16 ms tester frame apart, without lifting.
// Use macOS-style phases: a zero-displacement ScrollBegan on touch-down, then ScrollMoved for each move.
func (h *harness) fingers(dx, dy float32, n int) {
	if !h.touching {
		h.touching = true
		h.tt.SendScroll(swipeAt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	}
	for range n {
		h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: dx / float32(n), DY: dy / float32(n), Precise: true, Phase: ui.ScrollMoved})
	}
}

// lift simulates fingers leaving the surface with ScrollEnded.
func (h *harness) lift() { h.end(ui.ScrollEnded) }

func (h *harness) end(phase ui.ScrollPhase) {
	h.touching = false
	h.tt.SendScroll(swipeAt, ui.ScrollEvent{Precise: true, Phase: phase})
}

// unphased sends n precise scroll deltas totaling (dx, dy), as from a device with no phase or release events.
func (h *harness) unphased(dx, dy float32, n int) {
	for range n {
		h.tt.Wheel(swipeAt, dx/float32(n), dy/float32(n), true, 0)
	}
}

// momentum sends n unphased inertia events directly to the reader after release and reports whether it consumed every event.
func (h *harness) momentum(dx, dy float32, n int) bool {
	took := true
	for range n {
		act(func() {
			took = h.a.pagedScroll(ui.ScrollEvent{X: swipeAt.X, Y: swipeAt.Y, DX: dx, DY: dy, Precise: true, Momentum: true}, testerNow(h.tt)) && took
		})()
		h.tt.Frame()
	}
	return took
}

func swipeReader(t *testing.T, mode string) (*harness, *reader) {
	t.Helper()
	h := readerHarness(t, mode, 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1}) // Enable motion explicitly; the test harness defaults to reduced motion.
	r := h.a.reader
	h.until("first two page images", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil })
	return h, r
}

func TestSwipeFollowsFingersThenTurns(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	// Moving left drags the content left to reveal the next page on the right.
	h.fingers(400, 0, 10)
	if r.index != 0 {
		t.Fatalf("Page turned before the fingers lifted: %d", r.index)
	}
	off, _ := r.shift(testerNow(h.tt), false)
	if off >= -300 {
		t.Errorf("Current page did not follow the fingers: %v", off)
	}
	if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || ss[1].k != 1 || ss[1].sp[0] != 1 {
		t.Fatalf("Next page did not appear on the right: %+v", ss)
	}
	h.lift()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatal("Releasing after moving more than halfway did not turn the page")
	}
	// The incoming page should finish sliding from the position reached during the drag.
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off <= 0 {
		t.Errorf("Slide did not continue after the page turned: %v %v", off, moving)
	}
	h.tt.Advance(swipeSettle)
	if off, moving := r.shift(testerNow(h.tt), false); moving || off != 0 {
		t.Errorf("Pages did not return to their resting position after the transition: %v %v", off, moving)
	}
}

func TestSwipeFollowsReadingDirection(t *testing.T) {
	h, r := swipeReader(t, "rtl")
	// In right-to-left mode, the next page lies to the left, so dragging right reveals it.
	h.fingers(400, 0, 10)
	h.lift()
	if r.index != 0 {
		t.Fatalf("Swiping left should not turn to the next page: %d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(-400, 0, 10)
	h.lift()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatal("Swiping right in right-to-left mode did not turn to the next page")
	}
}

func TestShortSwipeSpringsBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 15) // Move a short distance slowly.
	h.tt.Advance(100 * time.Millisecond)
	h.lift()
	if r.index != 0 {
		t.Fatalf("Swipe turned the page despite insufficient travel: %d", r.index)
	}
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off >= 0 {
		t.Errorf("Page did not spring back: %v %v", off, moving)
	}
	h.tt.Advance(swipeSettle)
	if off, _ := r.shift(testerNow(h.tt), false); off != 0 {
		t.Errorf("Page did not return to its resting position after springing back: %v", off)
	}
}

func TestFlickTurnsAndBackFlickCancels(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2) // Make a quick flick.
	h.lift()
	if r.index != 1 {
		t.Fatalf("Quick flick did not turn the page: %d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(250, 0, 10)
	h.fingers(-60, 0, 2) // Flick backward after moving forward.
	h.lift()
	if r.index != 1 {
		t.Errorf("Flicking back still turned the page: %d", r.index)
	}
}

// One gesture turns one page. Momentum after release does not turn another; the next gesture still works.
func TestSwipeMomentumNeverTurns(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.lift()
	if !h.momentum(40, 0, 30) {
		t.Fatal("Momentum was not consumed and would propagate as a swipe-back gesture")
	}
	h.tt.Frame()
	if !h.at("第 1 话", "2 / 3") {
		t.Fatalf("A single gesture with momentum should turn exactly one page: %d", r.index)
	}
	h.fingers(500, 0, 10)
	h.lift()
	if !h.at("第 1 话", "3 / 3") {
		t.Error("New gesture did not turn the page")
	}
}

// A phased gesture stays held when the fingers rest without sending events. Only release settles the turn.
func TestSwipeHoldsWhileFingersRest(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.tt.Advance(2 * time.Second)
	if r.index != 0 || !r.swipe.following() {
		t.Fatalf("Resting fingers on the trackpad were treated as a release: page %d, tracking=%v", r.index, r.swipe.following())
	}
	if off, _ := r.shift(testerNow(h.tt), false); off >= -300 {
		t.Errorf("Page did not stay at the finger position after the fingers stopped moving: %v", off)
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("Lifting the fingers after holding still did not turn the page: %d", r.index)
	}
}

// Velocity is sampled at release: a flick followed by a pause springs back if the drag did not travel far enough.
func TestFlickThenRestDoesNotTurn(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.tt.Advance(300 * time.Millisecond)
	h.lift()
	if r.index != 0 {
		t.Errorf("Flicking, stopping, and then lifting still turned the page: %d", r.index)
	}
}

// Cancel a gesture as the platform would when it takes over. Even a long drag must spring back without turning.
func TestCanceledSwipeSpringsBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.end(ui.ScrollCanceled)
	if r.index != 0 || r.swipe.down {
		t.Fatalf("Canceled gesture turned the page or kept tracking the fingers: page %d", r.index)
	}
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off >= 0 {
		t.Errorf("Page did not spring back after cancellation: %v %v", off, moving)
	}
}

// Windows precision touchpads can send displacement in ScrollBegan. Include that initial delta.
func TestSwipeBeganCarriesFirstMove(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 300, Precise: true, Phase: ui.ScrollBegan})
	h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 100, Precise: true, Phase: ui.ScrollMoved})
	if off, _ := r.shift(testerNow(h.tt), false); off > -390 {
		t.Errorf("Displacement in ScrollBegan was not included: %v", off)
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("Releasing did not turn the page: %d", r.index)
	}
}

// If a gesture began elsewhere and only ScrollMoved arrives, follow the fingers and still turn on release.
func TestSwipeWithoutBegan(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	for range 10 {
		h.tt.SendScroll(swipeAt, ui.ScrollEvent{DX: 50, Precise: true, Phase: ui.ScrollMoved})
	}
	if !r.swipe.following() {
		t.Fatal("Movement without ScrollBegan did not follow the fingers")
	}
	h.lift()
	if r.index != 1 {
		t.Errorf("Releasing did not turn the page: %d", r.index)
	}
}

// Devices without phases do not send a release event, so infer release after a quiet interval.
func TestUnphasedSwipeReleasesWhenQuiet(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.unphased(500, 0, 10)
	if r.index != 0 || !r.swipe.following() {
		t.Fatalf("Movement without phase events did not follow the fingers: page %d", r.index)
	}
	h.tt.Advance(swipeQuiet + 50*time.Millisecond)
	if r.index != 1 {
		t.Errorf("Inactivity was not treated as release after the fingers stopped moving: %d", r.index)
	}
}

func TestSwipeTakesSidewaysScroll(t *testing.T) {
	h, _ := swipeReader(t, "ltr")
	if !h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DX: 20, Precise: true}, testerNow(h.tt)) {
		t.Error("Horizontal swipe was not consumed and would trigger the app's swipe-back gesture")
	}
}

func TestZoomedSwipeOnlyPans(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.tt.Pinch(swipeAt, 2)
	h.tt.Frame()
	y := r.panY
	h.fingers(0, 3000, 20)
	h.lift()
	if r.index != 0 || r.panY == y {
		t.Errorf("Swipe while zoomed should only pan: page %d, offset %v→%v", r.index, y, r.panY)
	}
	h.fingers(600, 0, 10) // The page fits horizontally; the swipe can neither pan horizontally nor turn.
	h.lift()
	if r.index != 0 {
		t.Errorf("Swiping to the edge while zoomed turned the page: %d", r.index)
	}
}

// Pan overflowing content first. A single gesture cannot turn after reaching the edge; a new gesture at the edge can.
func TestOverflowPansBeforeTurning(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() {
		h.a.setFit("width")
		h.a.setSwipeVertical(true)
	})()
	h.tt.Frame()
	if !r.overflows() {
		t.Fatal("Page did not overflow the window in fit-width mode")
	}
	h.fingers(0, 5000, 40)
	h.lift()
	if r.index != 0 {
		t.Fatalf("Reaching the edge in the same gesture turned the page: %d", r.index)
	}
	h.momentum(0, 60, 30)
	if r.index != 0 {
		t.Fatalf("Momentum hitting the edge turned the page: %d", r.index)
	}
	h.fingers(0, 500, 10)
	h.lift()
	if r.index != 1 {
		t.Errorf("New gesture at the edge did not turn the page: %d", r.index)
	}
}

func TestVerticalSwipeTurnsOnlyWhenOn(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	if h.a.cfg.swipeVertical() {
		t.Fatal("Vertical swipe page turns should be disabled by default")
	}
	if h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DY: 30, Precise: true}, testerNow(h.tt)) {
		t.Error("Vertical swipe should not be consumed when the setting is off")
	}
	h.lift()
	h.fingers(0, 500, 10)
	h.lift()
	if r.index != 0 {
		t.Fatalf("Vertical swipe turned the page with the setting off: %d", r.index)
	}
	act(func() { h.a.setSwipeVertical(true) })()
	if !h.a.cfg.ReaderSwipeY {
		t.Fatal("Toggle was not persisted in settings")
	}
	h.fingers(0, 500, 10)
	if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || !r.swipe.shownVertical() {
		t.Fatalf("Vertical swipe did not reveal the next page below: %+v", ss)
	}
	h.lift()
	if r.index != 1 {
		t.Fatalf("Scrolling down did not turn to the next page: %d", r.index)
	}
	h.tt.Advance(swipeSettle)
	h.fingers(0, -500, 10)
	h.lift()
	if r.index != 0 {
		t.Errorf("Scrolling up did not return to the previous page: %d", r.index)
	}
}

func TestPinchTakesOverSwipe(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.tt.Pinch(swipeAt, 1.5)
	h.fingers(100, 0, 5)
	h.lift()
	if r.index != 0 {
		t.Errorf("Release after a pinch still turned the page: %d", r.index)
	}
}

func TestSwipeWithReducedMotion(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.a.reduceMotion = true
	h.fingers(500, 0, 10)
	if off, _ := r.shift(testerNow(h.tt), true); off != 0 {
		t.Errorf("Page followed the fingers despite reduced motion: %v", off)
	}
	h.lift()
	if r.index != 1 || !r.swipe.at.IsZero() {
		t.Errorf("Reduced motion should turn the page immediately, with no transition: page %d", r.index)
	}
}

// At a chapter's last page, drag resistance increases if no next spread is appended. Release uses the same next-chapter rules as a page-turn key.
func TestSwipePastChapterEnd(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() { h.a.show(2) })()
	h.until("last page of the current chapter", func() bool { return h.at("第 1 话", "3 / 3") })
	h.fingers(500, 0, 10)
	if _, ok := r.neighbor(-500, false); !ok {
		if off, _ := r.shift(testerNow(h.tt), false); off <= -400 {
			t.Errorf("Drag resistance did not increase when there was no next spread: %v", off)
		}
	}
	h.lift()
	h.until("swipe into the next chapter", func() bool { return h.at("第 2 话", "1 / 3") })
}

func TestSwipeTurnsWholeSpread(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() { h.a.setDouble(true) })()
	h.until("third page image", func() bool { return r.pages[2].image != nil })
	first := r.spread()
	h.fingers(500, 0, 10)
	h.lift()
	if got := r.spread(); got[0] != first[len(first)-1]+1 {
		t.Errorf("One gesture in two-page view should turn one spread: %v → %v", first, got)
	}
}

// Dragging back from the very first page meets increasing resistance and springs back on release.
func TestSwipeBandsAtFirstPage(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(-600, 0, 10)
	if _, ok := r.neighbor(600, false); ok {
		t.Fatal("There should not be a spread before the first page")
	}
	if off, _ := r.shift(testerNow(h.tt), false); off <= 0 || off >= 300 {
		t.Errorf("Drag resistance did not increase: %v", off)
	}
	h.lift()
	if r.index != 0 {
		t.Errorf("Swiping back on the first page changed pages: %d", r.index)
	}
	h.tt.Advance(swipeSettle)
	if off, _ := r.shift(testerNow(h.tt), false); off != 0 {
		t.Errorf("Page did not spring back to its resting position: %v", off)
	}
}

// An unphased swipe infers release after inactivity but uses velocity at the last move, so a quick flick still turns.
func TestUnphasedFlickReleasesWhenQuiet(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.unphased(60, 0, 2)
	h.tt.Advance(swipeQuiet + 50*time.Millisecond)
	if r.index != 1 {
		t.Errorf("Quick flick without a release event did not turn the page: %d", r.index)
	}
}

// A gesture started during a slide must use only its own movement to decide on a turn, not displacement left by the previous animation.
func TestCaughtSlideDoesNotTurnBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.lift()
	if r.index != 1 {
		t.Fatalf("Quick flick did not turn the page: %d", r.index)
	}
	h.fingers(12, 0, 6) // Nudge forward slowly while the previous slide is still running.
	h.lift()
	if r.index != 1 {
		t.Errorf("A small movement after catching the transition turned the page back: %d", r.index)
	}
}

func TestModifierZoomTakesOverSwipe(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(500, 0, 10)
	h.tt.Wheel(swipeAt, 0, -1, false, zoomMods())
	z := r.zoom
	h.fingers(100, 0, 5)
	h.lift()
	if r.index != 0 || z <= 1 || r.zoom != z {
		t.Errorf("Releasing after modifier-key zoom still turned the page: page %d, zoom %v→%v", r.index, z, r.zoom)
	}
}

func TestYieldSwipeResetsAxisForOrthogonalPan(t *testing.T) {
	t.Run("horizontal swipe yielded by pinch allows bidirectional vertical pan", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		h.fingers(120, 0, 6)
		if !r.swipe.following() || r.swipe.axis != axisX {
			t.Fatalf("Expected horizontal swipe following: kind=%v axis=%v", r.swipe.kind, r.swipe.axis)
		}
		h.tt.Pinch(swipeAt, 3)
		h.tt.Frame()
		if r.swipe.kind != swipePan || r.swipe.axis != axisFree {
			t.Fatalf("yieldSwipe did not transition to free pan: kind=%v axis=%v", r.swipe.kind, r.swipe.axis)
		}
		if r.zoom < 2.5 {
			t.Fatalf("Expected pinch zoom to enlarge page: zoom=%v", r.zoom)
		}

		// Orthogonal drag (positive DY) must immediately pan vertically.
		y0 := r.panY
		h.fingers(0, 120, 4)
		y1 := r.panY
		if y1 >= y0 {
			t.Fatalf("Positive orthogonal vertical drag after horizontal yield did not pan: panY %v→%v", y0, y1)
		}

		// Reverse orthogonal drag (negative DY) must immediately pan back.
		h.fingers(0, -180, 6)
		y2 := r.panY
		if y2 <= y1 {
			t.Fatalf("Negative orthogonal vertical drag after horizontal yield did not pan: panY %v→%v", y1, y2)
		}

		// Original axis (horizontal) panning must still work.
		x0 := r.panX
		h.fingers(100, 0, 4)
		if r.panX == x0 {
			t.Fatalf("Horizontal drag after yield did not pan: panX %v→%v", x0, r.panX)
		}

		h.lift()
		if r.index != 0 {
			t.Fatalf("Lifting after yielded swipe turned the page: %d", r.index)
		}
	})

	t.Run("horizontal swipe yielded by modifier wheel allows orthogonal vertical pan", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		h.fingers(120, 0, 6)
		if !r.swipe.following() || r.swipe.axis != axisX {
			t.Fatalf("Expected horizontal swipe following: kind=%v axis=%v", r.swipe.kind, r.swipe.axis)
		}
		for range 5 {
			h.tt.Wheel(swipeAt, 0, -1, false, zoomMods())
		}
		h.tt.Frame()
		if r.swipe.kind != swipePan || r.swipe.axis != axisFree {
			t.Fatalf("Modifier-wheel yieldSwipe did not transition to free pan: kind=%v axis=%v", r.swipe.kind, r.swipe.axis)
		}

		y0 := r.panY
		h.fingers(0, 120, 4)
		y1 := r.panY
		if y1 >= y0 {
			t.Fatalf("Positive vertical drag after modifier-wheel yield did not pan: panY %v→%v", y0, y1)
		}
		h.fingers(0, -180, 6)
		if r.panY <= y1 {
			t.Fatalf("Negative vertical drag after modifier-wheel yield did not pan: panY %v→%v", y1, r.panY)
		}

		h.lift()
		if r.index != 0 {
			t.Fatalf("Lifting after modifier-wheel yielded swipe turned the page: %d", r.index)
		}
	})

	t.Run("vertical swipe yielded by pinch allows bidirectional horizontal pan", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		act(func() { h.a.setSwipeVertical(true) })()
		h.fingers(0, 120, 6)
		if !r.swipe.following() || r.swipe.axis != axisY {
			t.Fatalf("Expected vertical swipe following: kind=%v axis=%v", r.swipe.kind, r.swipe.axis)
		}
		h.tt.Pinch(swipeAt, 3)
		h.tt.Frame()
		if r.swipe.kind != swipePan || r.swipe.axis != axisFree {
			t.Fatalf("yieldSwipe did not transition vertical swipe to free pan: kind=%v axis=%v", r.swipe.kind, r.swipe.axis)
		}

		// Orthogonal drag (positive DX) must immediately pan horizontally.
		x0 := r.panX
		h.fingers(120, 0, 4)
		x1 := r.panX
		if x1 >= x0 {
			t.Fatalf("Positive orthogonal horizontal drag after vertical yield did not pan: panX %v→%v", x0, x1)
		}

		// Reverse orthogonal drag (negative DX) must immediately pan back.
		h.fingers(-180, 0, 6)
		x2 := r.panX
		if x2 <= x1 {
			t.Fatalf("Negative orthogonal horizontal drag after vertical yield did not pan: panX %v→%v", x1, x2)
		}

		// Original axis (vertical) panning must still work.
		y0 := r.panY
		h.fingers(0, 100, 4)
		if r.panY == y0 {
			t.Fatalf("Vertical drag after yield did not pan: panY %v→%v", y0, r.panY)
		}

		h.lift()
		if r.index != 0 {
			t.Fatalf("Lifting after yielded vertical swipe turned the page: %d", r.index)
		}
	})

	t.Run("zooming back to base zoom after yield does not revert to swipePage", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		h.fingers(120, 0, 6)
		h.tt.Pinch(swipeAt, 2)
		h.tt.Pinch(swipeAt, 0.5)
		h.tt.Frame()
		if r.zoom != 1 {
			t.Fatalf("Expected zoom to return to 1, got %v", r.zoom)
		}
		if r.swipe.kind != swipePan || r.swipe.axis != axisFree {
			t.Fatalf("Expected gesture to remain free swipePan at base zoom: kind=%v axis=%v", r.swipe.kind, r.swipe.axis)
		}
		h.fingers(400, 0, 8)
		h.lift()
		if r.index != 0 {
			t.Fatalf("Dragging after zooming back to 1 in the same gesture turned the page: %d", r.index)
		}
	})

	t.Run("non-overflowing orthogonal axis stays clamped after yield", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		act(func() { h.a.setSwipeVertical(true) })()
		h.fingers(0, 120, 6)
		// Slight zoom: vertically overflows, horizontally still fits in viewport.
		h.tt.Pinch(swipeAt, 1.2)
		h.tt.Frame()
		w, _ := r.shownSize()
		if w > r.viewW+0.5 {
			t.Fatalf("Expected page width to fit viewport at 1.2x: shownW=%v viewW=%v", w, r.viewW)
		}
		h.fingers(120, 0, 4)
		if r.panX != 0 {
			t.Fatalf("Non-overflowing horizontal axis was not clamped to 0: panX=%v", r.panX)
		}
		h.lift()
		if r.index != 0 {
			t.Fatalf("Lifting after clamped orthogonal drag turned the page: %d", r.index)
		}
	})
}

// On chained flicks, finishing the previous slide when a new turn starts keeps the offset within one spread and avoids exposing a blank screen.
func TestChainedFlicksStayWithinOneScreen(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.lift()
	h.fingers(60, 0, 2)
	h.lift()
	if r.index != 2 {
		t.Fatalf("Two consecutive flicks should turn one page each: %d", r.index)
	}
	stride := r.stride(false)
	for range 20 {
		if off, _ := r.shift(testerNow(h.tt), false); off > stride || off < -stride {
			t.Fatalf("Offset exceeded one spread: %v", off)
		}
		h.tt.Frame()
	}
}

// With auto-advance off at the last two-page spread, a forward swipe springs back without carrying the spread to the opposite side.
func TestSwipeAtLastSpreadSpringsBack(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() {
		h.a.setAutoNext(false)
		h.a.setDouble(true)
	})()
	h.until("third page image", func() bool { return r.pages[2].image != nil })
	act(func() { h.a.show(1) })()
	h.tt.Frame()
	last := r.current().id
	h.fingers(500, 0, 10)
	h.lift()
	if r.current().id != last {
		t.Fatalf("Swiping forward from the last spread changed spreads: %v → %v", last, r.current().id)
	}
	if off, _ := r.shift(testerNow(h.tt), false); off > 0 {
		t.Errorf("Swipe slid to the other side as if it had turned a page, despite no spread change: %v", off)
	}
}

// Turning backward into a loaded chapter retains the outgoing spread during the slide, even with auto-advance off.
func TestBackwardChapterTurnKeepsOutgoingScreen(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	r := h.a.reader
	h.until("chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Chapter 1 prepended", func() bool { return h.at("第 1 话", "3 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("return to Chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })
	act(func() { h.a.setAutoNext(false) })()
	was := r.current().id
	h.fingers(-60, 0, 2)
	h.lift()
	if !h.at("第 1 话", "3 / 3") {
		t.Fatal("Backward flick did not turn into the previous chapter")
	}
	ss := r.screens(testerNow(h.tt), false)
	if len(ss) != 2 || ss[1].id != was {
		t.Errorf("Outgoing spread was not retained during the transition: %+v", ss)
	}
}

// After a viewport shrink mid-slide, the offset is relative to the new spread stride and stays within one spread.
func TestSlideFollowsViewportResize(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(60, 0, 2)
	h.lift()
	h.tt.Resize(float32(testerW)/2, 800)
	h.tt.Frame()
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off > r.stride(false) {
		t.Errorf("Offset exceeded one spread after the window shrank: %v (spread width %v)", off, r.stride(false))
	}
}

func TestSwipeCompletion(t *testing.T) {
	for _, mode := range []string{"ltr", "rtl"} {
		t.Run(mode, func(t *testing.T) {
			h := readerHarness(t, mode, 2, "第 3 话")
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			r := h.a.reader
			h.pageDown(2)
			h.until("verified last spread", func() bool { return r.seesEnd() && h.a.endState(r.here()) == endKnown })
			dx := float32(r.nextSide(false)) * r.stride(false) * 0.6
			h.fingers(dx, 0, 10)
			if r.end != nil || !h.tt.HasText(zh.ReaderEndSeries()) {
				t.Error("missing completion preview before lift")
			}
			h.end(ui.ScrollCanceled)
			h.tt.Advance(swipeSettle)
			if r.end != nil || h.tt.HasText(zh.ReaderEndSeries()) {
				t.Fatal("canceled preview persisted")
			}
			h.fingers(dx, 0, 10)
			h.lift()
			if r.end == nil || len(r.screens(testerNow(h.tt), false)) != 2 {
				t.Error("missing outgoing spread on lift")
			}
			h.tt.Advance(swipeSettle)
			h.fingers(-dx, 0, 10)
			h.tt.Advance(swipeQuiet * 2)
			if r.end == nil {
				t.Fatal("left completion before lift")
			}
			h.end(ui.ScrollCanceled)
			h.tt.Advance(swipeSettle)
			if r.end == nil {
				t.Fatal("canceled return left completion")
			}
			h.fingers(-dx, 0, 10)
			h.lift()
			if r.end != nil || !r.seesEnd() || !h.tt.HasText(zh.ReaderEndSeries()) {
				t.Fatal("missing outgoing completion on return")
			}
			h.tt.Advance(swipeSettle)
			if h.tt.HasText(zh.ReaderEndSeries()) || !r.seesEnd() {
				t.Fatal("did not settle on last spread")
			}
		})
	}
}

func TestSwipeCompletionVertical(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	r := h.a.reader
	h.pageDown(3)
	h.until("completion", func() bool { return r.end != nil })
	h.fingers(0, -500, 10)
	h.lift()
	if r.end == nil {
		t.Fatal("vertical turns disabled")
	}
	act(func() { h.a.setSwipeVertical(true) })()
	h.fingers(0, -24, 3)
	h.tt.Advance(swipeQuiet)
	h.lift()
	if r.end == nil {
		t.Fatal("short drag left completion")
	}
	h.a.reduceMotion = true
	h.fingers(0, -500, 10)
	if r.end == nil {
		t.Fatal("reduced motion committed before lift")
	}
	h.lift()
	if r.end != nil || !r.seesEnd() || h.tt.HasText(zh.ReaderEndSeries()) {
		t.Fatal("reduced motion did not return immediately on lift")
	}
	if !h.momentum(0, -500, 4) || !r.seesEnd() {
		t.Fatal("momentum turned another page")
	}
}

func TestUnphasedVerticalSwipeFollowsAndTurnsOnceWhenOn(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	act(func() { h.a.setSwipeVertical(true) })()
	h.unphased(0, 300, 10)
	if r.index != 0 {
		t.Fatalf("Unphased vertical swipe turned before quiet release: %d", r.index)
	}
	if off, moving := r.shift(testerNow(h.tt), false); !moving || off >= 0 || !r.swipe.shownVertical() {
		t.Fatalf("Unphased vertical swipe did not follow fingers vertically: off=%v moving=%v vertical=%v", off, moving, r.swipe.shownVertical())
	}
	if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || !r.swipe.shownVertical() {
		t.Fatalf("Unphased vertical swipe did not reveal the next page below: %+v", ss)
	}
	h.tt.Advance(swipeQuiet)
	h.tt.Frame()
	if r.index != 1 {
		t.Fatalf("Unphased vertical swipe should turn exactly one page after quiet release, got %d", r.index)
	}
}

func TestHighResWheelTurnsWhenVerticalSwipeOff(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	if h.a.cfg.swipeVertical() {
		t.Fatal("Vertical swipe page turns should be disabled by default")
	}
	// Below threshold: two 30 DIP ticks accumulate without turning or consuming.
	for range 2 {
		if h.a.pagedScroll(ui.ScrollEvent{X: swipeAt.X, Y: swipeAt.Y, DY: 30, Precise: true}, testerNow(h.tt)) {
			t.Fatal("Sub-threshold unphased vertical event should not be consumed")
		}
		h.tt.Frame()
	}
	if r.index != 0 {
		t.Fatalf("Sub-threshold wheel ticks turned the page early: %d", r.index)
	}
	// Third 30 DIP tick crosses the threshold, consumes the event, and turns forward one page.
	if !h.a.pagedScroll(ui.ScrollEvent{X: swipeAt.X, Y: swipeAt.Y, DY: 30, Precise: true}, testerNow(h.tt)) {
		t.Fatal("Threshold-crossing high-res vertical wheel event was not consumed")
	}
	h.tt.Frame()
	if r.index != 1 {
		t.Fatalf("Accumulated high-res wheel ticks did not turn forward: %d", r.index)
	}
	// Slow notch-by-notch scrolling (300ms apart, > swipeQuiet and < wheelQuiet) still turns back to page 0.
	for i := range 3 {
		if i > 0 {
			h.tt.Advance(300 * time.Millisecond)
		}
		h.tt.Wheel(swipeAt, 0, -30, true, 0)
	}
	if r.index != 0 {
		t.Fatalf("Slow upward high-res wheel ticks did not turn back: %d", r.index)
	}
	// Pause longer than wheelQuiet clears partial accumulation.
	h.tt.Wheel(swipeAt, 0, 60, true, 0)
	h.tt.Advance(wheelQuiet + 20*time.Millisecond)
	h.tt.Wheel(swipeAt, 0, 60, true, 0)
	if r.index != 0 {
		t.Fatalf("Stale partial wheel accumulation carried across quiet pause: %d", r.index)
	}
	// Reversing direction clears partial accumulation in the old direction.
	h.tt.Wheel(swipeAt, 0, -60, true, 0)
	h.tt.Wheel(swipeAt, 0, 60, true, 0)
	if r.index != 0 {
		t.Fatalf("Partial wheel accumulation carried across direction reversal: %d", r.index)
	}
	// Completing the threshold in the new direction turns forward.
	h.tt.Wheel(swipeAt, 0, 30, true, 0)
	if r.index != 1 {
		t.Fatalf("High-res wheel did not turn after reaching threshold: %d", r.index)
	}
	// A single large burst turns at most one page and leaves no residual carry-over.
	h.tt.Wheel(swipeAt, 0, 400, true, 0)
	if r.index != 2 {
		t.Fatalf("Large single wheel burst should turn exactly one page, got %d", r.index)
	}
	h.tt.Wheel(swipeAt, 0, 10, true, 0)
	if r.index != 2 {
		t.Fatalf("Residual burst delta turned an extra page: %d", r.index)
	}
}

func TestHighResWheelZoomAndOverflowPan(t *testing.T) {
	t.Run("zoomed state and modifier zoom", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		// Partial wheel accumulation is cleared when modifier zoom takes over.
		h.tt.Wheel(swipeAt, 0, 60, true, 0)
		h.tt.Wheel(swipeAt, 0, -30, true, zoomMods())
		if r.zoom <= 1 {
			t.Fatalf("Modifier high-res wheel did not zoom in: %v", r.zoom)
		}
		if r.index != 0 {
			t.Fatalf("Modifier high-res wheel turned the page: %d", r.index)
		}
		// While zoomed, high-res vertical wheel pans smoothly without turning.
		h.tt.Pinch(swipeAt, 2)
		h.tt.Frame()
		y := r.panY
		for range 10 {
			h.tt.Wheel(swipeAt, 0, 30, true, 0)
		}
		if r.index != 0 || r.panY == y {
			t.Fatalf("High-res wheel while zoomed should pan without turning: page %d, panY %v→%v", r.index, y, r.panY)
		}
		// Zoom back out to 1 and verify no stale wheel accumulation remains.
		act(func() { h.a.resetZoom() })()
		h.tt.Frame()
		h.tt.Wheel(swipeAt, 0, 30, true, 0)
		if r.index != 0 {
			t.Fatalf("Partial wheel accumulation survived zoom reset: %d", r.index)
		}
	})

	t.Run("high-res wheel during zoom glide settles glide before panning", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		h.tt.ClickAt(swipeAt)
		h.tt.ClickAt(swipeAt)
		h.tt.Advance(zoomGlideTime / 4)
		now := testerNow(h.tt)
		before, moving := r.shownPose(now)
		if !moving || before.zoom <= 1 {
			t.Fatalf("Expected active zoom-in glide, got pose=%+v moving=%v", before, moving)
		}
		h.a.pagedScroll(ui.ScrollEvent{X: swipeAt.X, Y: swipeAt.Y, DY: 30, Precise: true}, now)
		if _, stillMoving := r.shownPose(now); stillMoving {
			t.Fatal("High-res wheel did not settle active zoom glide")
		}
		if !near(r.zoom, before.zoom) {
			t.Fatalf("High-res wheel did not settle at displayed zoom: got=%v want=%v", r.zoom, before.zoom)
		}
		if r.index != 0 {
			t.Fatalf("High-res wheel during zoom-in glide turned the page: %d", r.index)
		}
	})

	t.Run("overflowing spread pans to edge then turns", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		act(func() { h.a.setFit("width") })()
		h.tt.Frame()
		if !r.overflows() {
			t.Fatal("Page did not overflow the window in fit-width mode")
		}
		startY := r.panY
		moved := false
		for range 200 {
			before := r.panY
			if !r.canPan(0, 30) {
				break
			}
			h.tt.Wheel(swipeAt, 0, 30, true, 0)
			if r.panY != before {
				moved = true
			}
		}
		if !moved || r.panY == startY || r.index != 0 {
			t.Fatalf("Overflowing spread did not pan to edge first: moved=%v panY=%v→%v page=%d", moved, startY, r.panY, r.index)
		}
		// At the edge, sub-threshold ticks stay on page 0, then crossing the threshold turns.
		h.tt.Wheel(swipeAt, 0, 30, true, 0)
		h.tt.Wheel(swipeAt, 0, 30, true, 0)
		if r.index != 0 {
			t.Fatalf("Sub-threshold ticks at overflow edge turned early: %d", r.index)
		}
		h.tt.Wheel(swipeAt, 0, 30, true, 0)
		if r.index != 1 {
			t.Fatalf("High-res wheel at overflow edge did not turn page: %d", r.index)
		}
	})
}

func TestHighResWheelCompletionAndStaleSwipe(t *testing.T) {
	t.Run("completion screen returns to last spread on upward scroll", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, "第 3 话")
		r := h.a.reader
		h.pageDown(3)
		h.until("completion", func() bool { return r.end != nil })
		// Scrolling down on the completion screen stays on the completion screen.
		for range 4 {
			h.tt.Wheel(swipeAt, 0, 30, true, 0)
		}
		if r.end == nil {
			t.Fatal("Downward high-res wheel left completion screen")
		}
		// Upward ticks below threshold stay on the completion screen.
		h.tt.Wheel(swipeAt, 0, -30, true, 0)
		h.tt.Wheel(swipeAt, 0, -30, true, 0)
		if r.end == nil {
			t.Fatal("Sub-threshold upward wheel left completion screen early")
		}
		// Crossing the threshold returns to the last spread.
		h.tt.Wheel(swipeAt, 0, -30, true, 0)
		if r.end != nil || !r.seesEnd() {
			t.Fatalf("Accumulated upward high-res wheel did not leave completion screen: end=%v seesEnd=%v", r.end != nil, r.seesEnd())
		}
	})

	t.Run("stale unphased horizontal swipe does not block vertical high-res wheel", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		h.unphased(4, 0, 1)
		h.tt.Advance(swipeQuiet + 20*time.Millisecond)
		for range 3 {
			h.tt.Wheel(swipeAt, 0, 30, true, 0)
		}
		if r.index != 1 {
			t.Fatalf("Vertical high-res wheel was blocked by stale unphased swipe: %d", r.index)
		}
	})
}

// With auto-advance off and the next chapter prefetched, the first forward swipe at the chapter end resists without
// previewing and enters crossHeld; once held, a second forward swipe previews the next chapter's first screen 1:1
// and settles smoothly into it on release. Backward swipes and unprefetched ends stay unaffected.
func TestSwipeCrossHeldPreviewsNextChapter(t *testing.T) {
	t.Run("prefetched next chapter previews once held", func(t *testing.T) {
		h, r := swipeReader(t, "ltr")
		act(func() {
			h.a.setAutoNext(false)
			h.a.show(2)
		})()
		h.until("last page with next chapter prefetched", func() bool {
			return h.at("第 1 话", "3 / 3") && len(r.path) > 1 && len(r.pages) > 3 && r.pages[3].image != nil
		})
		h.tt.Advance(swipeSettle)

		// First forward swipe (not yet held): no neighbor preview and rubber-band resistance applies.
		h.fingers(400, 0, 10)
		if _, ok := r.neighbor(-400, false); ok {
			t.Fatal("First forward swipe before crossHeld should not preview the next chapter")
		}
		if off, _ := r.shift(testerNow(h.tt), false); off <= -350 {
			t.Errorf("First forward swipe before crossHeld did not resist: %v", off)
		}
		if ss := r.screens(testerNow(h.tt), false); len(ss) != 1 {
			t.Fatalf("First forward swipe before crossHeld rendered a neighbor screen: %+v", ss)
		}
		h.lift()
		h.tt.Advance(swipeSettle)
		if !h.at("第 1 话", "3 / 3") || r.cross.kind != crossHeld {
			t.Fatalf("First forward swipe did not hold on chapter 1 last page: index=%d cross=%v", r.index, r.cross.kind)
		}

		// Backward swipe while held is unaffected and previews page 2 of chapter 1.
		h.fingers(-300, 0, 10)
		if n, ok := r.neighbor(300, false); !ok || n.sp[0] != 1 {
			t.Fatalf("Backward swipe while held did not preview previous page: ok=%v screen=%+v", ok, n)
		}
		h.end(ui.ScrollCanceled)
		h.tt.Advance(swipeSettle)

		// Second forward swipe while held: previews chapter 2 page 1 with 1:1 tracking (no resistance).
		h.fingers(400, 0, 10)
		n, ok := r.neighbor(-400, false)
		if !ok || len(n.sp) == 0 || r.pages[n.sp[0]].step != 1 || r.pages[n.sp[0]].num != 0 {
			t.Fatalf("Forward swipe while crossHeld did not preview chapter 2 page 1: ok=%v screen=%+v", ok, n)
		}
		if off, _ := r.shift(testerNow(h.tt), false); !near(off, -400) {
			t.Errorf("Forward swipe while crossHeld resisted instead of tracking 1:1: got %v want -400", off)
		}
		if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || ss[1].k != 1 || r.pages[ss[1].sp[0]].step != 1 {
			t.Fatalf("Forward swipe while crossHeld did not render two screens with chapter 2: %+v", ss)
		}
		if _, ok := r.edgeHintNow(); ok {
			t.Error("Edge hint should not appear when the prefetched next chapter is previewed")
		}

		// Releasing settles smoothly onto chapter 2 page 1 with chapter 1 last page retained as outgoing screen.
		was := r.current().id
		h.lift()
		if !h.at("第 2 话", "1 / 3") {
			t.Fatalf("Releasing forward swipe while crossHeld did not enter chapter 2 page 1: index=%d", r.index)
		}
		if off, moving := r.shift(testerNow(h.tt), false); !moving || off <= 0 {
			t.Errorf("Slide did not continue from preview position into chapter 2: off=%v moving=%v", off, moving)
		}
		if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || ss[1].id != was {
			t.Errorf("Outgoing chapter 1 screen was not retained during settle: %+v", ss)
		}
		h.tt.Advance(swipeSettle)

		// Backward swipe from chapter 2 page 1 still previews and returns to chapter 1 last page.
		h.fingers(-400, 0, 10)
		if ss := r.screens(testerNow(h.tt), false); len(ss) != 2 || ss[1].id != was {
			t.Fatalf("Backward swipe from chapter 2 did not preview chapter 1 last page: %+v", ss)
		}
		h.lift()
		if !h.at("第 1 话", "3 / 3") {
			t.Fatalf("Backward swipe from chapter 2 did not return to chapter 1 last page: index=%d", r.index)
		}
	})

	t.Run("unprefetched next chapter still resists when held", func(t *testing.T) {
		h, r := lastPageWithoutNext(t, "ltr")
		act(func() { h.a.setAutoNext(false) })()
		h.fingers(r.stride(false)*0.5, 0, 5)
		h.lift()
		h.tt.Advance(swipeSettle)
		if r.cross.kind != crossHeld {
			t.Fatalf("First swipe did not enter crossHeld: %v", r.cross.kind)
		}
		h.fingers(400, 0, 10)
		if _, ok := r.neighbor(-400, false); ok {
			t.Fatal("Unprefetched next chapter should not report a neighbor screen while held")
		}
		if off, _ := r.shift(testerNow(h.tt), false); off <= -350 {
			t.Errorf("Unprefetched next chapter should still resist while held: %v", off)
		}
		h.end(ui.ScrollCanceled)
	})
}
