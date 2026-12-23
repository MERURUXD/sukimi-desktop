package app

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// holdClicks blocks turns awaiting double-click disambiguation and returns a release function. Releasing a canceled turn must have no effect.
func holdClicks(h *harness) (fire func()) {
	var held []func()
	h.a.afterClick = func(fn func()) { held = append(held, fn) }
	return func() {
		fns := held
		held = nil
		for _, fn := range fns {
			act(fn)()
		}
		h.tt.Frame()
	}
}

func TestDoubleClickZoomsWithoutTurning(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("first page image", func() bool { return r.pages[0].image != nil })
	fire := holdClicks(h)
	// Double-clicking zooms from either turn zone or the middle.
	for _, x := range []float32{900, 500, 100} {
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		fire()
		if r.zoom != clickZoom || r.index != 0 {
			t.Fatalf("Double-click at x=%v: zoom %v, page %d", x, r.zoom, r.index)
		}
		// The clicked side stays anchored on zoom, shifting the image in the other direction.
		if x == 900 && r.panX > 0 || x == 100 && r.panX < 0 {
			t.Errorf("Zoom was not centered on the click: x=%v offset %v", x, r.panX)
		}
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		fire()
		if r.zoom != clickZoom || r.index != 0 {
			t.Fatalf("Single click while zoomed turned the page or reset zoom: zoom %v, page %d", r.zoom, r.index)
		}
		h.tt.Advance(time.Second)
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		h.tt.ClickAt(ui.Point{X: x, Y: 400})
		fire()
		if r.zoom != 1 || r.panX != 0 || r.panY != 0 || r.index != 0 {
			t.Fatalf("Second double-click did not reset the view: zoom %v, offset %v,%v, page %d", r.zoom, r.panX, r.panY, r.index)
		}
		h.tt.Advance(time.Second)
	}
}

func TestSingleClickWaitsForDoubleClick(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	fire := holdClicks(h)
	for want := 1; want <= 2; want++ {
		h.tt.ClickAt(ui.Point{X: 900, Y: 400})
		h.tt.Frame()
		if r.index != want-1 {
			t.Fatal("Single click turned the page before the double-click interval elapsed")
		}
		fire()
		if r.index != want || r.zoom != 1 {
			t.Fatalf("Expected page %d after the interval; got page %d at zoom %v", want+1, r.index, r.zoom)
		}
		h.tt.Advance(time.Second) // After the double-click interval, the next click starts a new single click.
	}
}

func TestPendingClickDropped(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	h.tt.Key(0, ui.KeyPageDown)
	fire()
	if r.index != 1 {
		t.Fatalf("The pending click turned an additional page after keyboard navigation: %d", r.index)
	}
	// Dragging does not count as clicking.
	h.tt.Press(ui.Point{X: 900, Y: 400}, 0)
	h.tt.MoveTo(ui.Point{X: 850, Y: 400})
	h.tt.Release(ui.Point{X: 850, Y: 400})
	fire()
	if r.index != 1 {
		t.Errorf("Dragging turned the page: %d", r.index)
	}
	// Pinch to zoom while the turn is pending.
	h.tt.Advance(time.Second)
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	h.tt.Pinch(ui.Point{X: 500, Y: 400}, 1.5)
	fire()
	if r.index != 1 || r.zoom != 1.5 {
		t.Errorf("Single click still turned the page while zoomed: page %d, zoom %v", r.index, r.zoom)
	}
}

// The middle 「重试」 button still retries and must not turn the page.
func TestRetryClickDoesNotTurn(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetBadPages(map[int]bool{0: true})
	h.connect()
	h.openReader("虚构作品 1", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("failure notice", func() bool { return h.tt.HasText(zh.ReaderPageLoadFailed()) })
	fire := holdClicks(h)
	h.fake.SetBadPages(nil)
	h.click(zh.ReaderRetry())
	fire()
	h.until("visible after retry", func() bool { return h.a.reader.pages[0].image != nil })
	if h.a.reader.index != 0 || h.a.reader.zoom != 1 {
		t.Errorf("After clicking Retry: page %d, zoom %v", h.a.reader.index, h.a.reader.zoom)
	}
}

// With fit-to-width, the page may be taller than the window and pointer down starts a drag. Clicking a side must still turn the page.
func TestClickTurnsWhenPageOverflows(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("first page image", func() bool { return r.pages[0].image != nil })
	act(func() { h.a.setFit("width") })()
	h.tt.Frame()
	if !r.overflows() {
		t.Fatal("Page did not overflow the window in fit-width mode")
	}
	fire := holdClicks(h)
	h.tt.ClickAt(ui.Point{X: 900, Y: 400})
	fire()
	if r.index != 1 {
		t.Errorf("Clicking the right side did not turn the page: %d", r.index)
	}
}

func TestDoubleClickZoomGlides(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("first page image", func() bool { return r.pages[0].image != nil })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.tt.Advance(zoomGlideTime / 4)
	if p, moving := r.shownPose(testerNow(h.tt)); !moving || p.zoom <= 1 || p.zoom >= clickZoom {
		t.Errorf("Unexpected zoom midway through the transition: %v %v", p.zoom, moving)
	}
	h.tt.Advance(zoomGlideTime)
	if p, moving := r.shownPose(testerNow(h.tt)); moving || p.zoom != clickZoom {
		t.Errorf("Zoom transition did not settle at the target: %v %v", p.zoom, moving)
	}
}

func TestZoomGlideInterruptSettlesDisplayedPose(t *testing.T) {
	near := func(got, want float32) bool {
		return math.Abs(float64(got-want)) < 1e-2
	}

	t.Run("drag during zoom-in glide", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.Advance(zoomGlideTime / 4)

		h.tt.Press(ui.Point{X: 500, Y: 400}, 0)
		// Press alone must not settle the glide so consecutive double-clicks still work.
		before, moving := r.shownPose(testerNow(h.tt))
		if !moving || before.zoom <= 1 || before.zoom >= clickZoom {
			t.Fatalf("expected active zoom-in glide after press, got pose=%+v moving=%v", before, moving)
		}

		h.tt.MoveTo(ui.Point{X: 500, Y: 401})
		h.tt.Release(ui.Point{X: 500, Y: 401})

		after, stillMoving := r.shownPose(testerNow(h.tt))
		if stillMoving {
			t.Errorf("glide remained active after drag interruption")
		}
		if !near(r.zoom, before.zoom) || !near(after.zoom, before.zoom) {
			t.Errorf("drag jumped zoom: before=%v got state=%v shown=%v", before.zoom, r.zoom, after.zoom)
		}
		if !near(r.panX, before.x) || !near(r.panY, before.y+1) {
			t.Errorf("drag did not pan smoothly from displayed pose: before=(%v,%v) got=(%v,%v)", before.x, before.y, r.panX, r.panY)
		}
	})

	t.Run("pinch during zoom-in glide and reverse does not resurrect glide", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.Advance(zoomGlideTime / 4)

		before, moving := r.shownPose(testerNow(h.tt))
		if !moving {
			t.Fatalf("expected active zoom-in glide, got pose=%+v", before)
		}

		const scale float32 = 1.05
		h.tt.Pinch(ui.Point{X: 500, Y: 400}, scale)
		wantZoom := before.zoom * scale
		cy := 400 - r.viewH/2
		wantPanY := cy - (cy-before.y)*wantZoom/before.zoom
		if !near(r.zoom, wantZoom) || !near(r.panY, wantPanY) {
			t.Errorf("pinch anchored on stale target instead of shown pose: got zoom=%v panY=%v, want zoom=%v panY=%v", r.zoom, r.panY, wantZoom, wantPanY)
		}
		if _, stillMoving := r.shownPose(testerNow(h.tt)); stillMoving || !r.glide.at.IsZero() {
			t.Errorf("glide was not cleared on pinch: moving=%v glide=%+v", stillMoving, r.glide)
		}

		// Reverse pinch back to the interrupted zoom must not resurrect the old glide.
		h.tt.Pinch(ui.Point{X: 500, Y: 400}, 1/scale)
		after, stillMoving := r.shownPose(testerNow(h.tt))
		if stillMoving || !near(after.zoom, before.zoom) {
			t.Errorf("reverse pinch resurrected glide or drifted: pose=%+v moving=%v wantZoom=%v", after, stillMoving, before.zoom)
		}
	})

	t.Run("non-precise wheel during zoom-out glide pans instead of turning page", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		// Zoom in and let the glide settle.
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Advance(zoomGlideTime + time.Second)
		if r.zoom != clickZoom {
			t.Fatalf("expected settled zoom %v, got %v", clickZoom, r.zoom)
		}

		// Start zoom-out glide and interrupt at t=50ms while visually still zoomed in.
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Advance(zoomGlideTime / 4)

		before, moving := r.shownPose(testerNow(h.tt))
		if !moving || before.zoom <= 1 {
			t.Fatalf("expected active zoom-out glide with zoom > 1, got pose=%+v moving=%v", before, moving)
		}

		h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DY: 10}, testerNow(h.tt))
		if r.index != 0 {
			t.Errorf("wheel during zoom-out glide turned page to index=%d instead of panning", r.index)
		}
		if !near(r.zoom, before.zoom) {
			t.Errorf("wheel during zoom-out glide did not settle displayed zoom: got=%v want=%v", r.zoom, before.zoom)
		}
		if r.panY >= before.y {
			t.Errorf("wheel DY=+10 did not pan zoomed page downward: before.y=%v got panY=%v", before.y, r.panY)
		}
		if _, stillMoving := r.shownPose(testerNow(h.tt)); stillMoving {
			t.Errorf("glide remained active after scroll interruption")
		}
	})

	t.Run("drag during zoom-out glide starts from displayed pose", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Advance(zoomGlideTime + time.Second)

		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Advance(zoomGlideTime / 4)

		h.tt.Press(ui.Point{X: 500, Y: 400}, 0)
		before, moving := r.shownPose(testerNow(h.tt))
		if !moving || before.zoom <= 1 {
			t.Fatalf("expected active zoom-out glide with zoom > 1 after press, got pose=%+v moving=%v", before, moving)
		}

		h.tt.MoveTo(ui.Point{X: 500, Y: 420})
		h.tt.Release(ui.Point{X: 500, Y: 420})

		if !near(r.zoom, before.zoom) {
			t.Errorf("drag during zoom-out glide did not settle zoom: got=%v want=%v", r.zoom, before.zoom)
		}
		if !near(r.panY, before.y+20) {
			t.Errorf("drag during zoom-out glide did not pan: before.y=%v got panY=%v", before.y, r.panY)
		}
	})

	t.Run("consecutive double-click during glide toggles direction and reduceMotion stays instant", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		// Double-click to zoom in, then immediately double-click again mid-glide to reverse back to 1.
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Advance(zoomGlideTime / 4)
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		if r.zoom != 1 {
			t.Errorf("second double-click during zoom-in glide did not reverse target to 1: got zoom=%v", r.zoom)
		}

		// With reduceMotion=true, double-click zoom and reset remain immediate with no glide.
		h.tt.Advance(zoomGlideTime + time.Second)
		setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
		h.tt.Frame()
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		if p, moving := r.shownPose(testerNow(h.tt)); moving || p.zoom != clickZoom {
			t.Errorf("reduceMotion zoom-in did not apply immediately: pose=%+v moving=%v", p, moving)
		}
		h.tt.Advance(time.Second)
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		if p, moving := r.shownPose(testerNow(h.tt)); moving || p.zoom != 1 {
			t.Errorf("reduceMotion zoom-out did not apply immediately: pose=%+v moving=%v", p, moving)
		}
	})

	t.Run("zero-delta and ignored scroll events do not interrupt zoom glide", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Advance(zoomGlideTime / 4)

		now := testerNow(h.tt)
		if p, moving := r.shownPose(now); !moving || p.zoom <= 1 || p.zoom >= clickZoom {
			t.Fatalf("expected active zoom-in glide, got pose=%+v moving=%v", p, moving)
		}

		// Zero-delta trackpad phase events (e.g. macOS ScrollBegan/ScrollEnded on light touch)
		// and ignored modifier-zoom events must not settle or clear the active glide.
		ignored := []struct {
			name string
			ev   ui.ScrollEvent
		}{
			{"precise ScrollBegan zero-delta", ui.ScrollEvent{X: 500, Y: 400, Precise: true, Phase: ui.ScrollBegan}},
			{"precise ScrollMoved zero-delta", ui.ScrollEvent{X: 500, Y: 400, Precise: true, Phase: ui.ScrollMoved}},
			{"precise ScrollEnded zero-delta", ui.ScrollEvent{X: 500, Y: 400, Precise: true, Phase: ui.ScrollEnded}},
			{"non-precise zero-delta", ui.ScrollEvent{X: 500, Y: 400}},
			{"modifier zoom momentum", ui.ScrollEvent{X: 500, Y: 400, DY: 10, Mods: ui.Ctrl, Momentum: true}},
			{"modifier zoom extra mod", ui.ScrollEvent{X: 500, Y: 400, DY: 10, Mods: ui.Ctrl | ui.Alt}},
			{"modifier zoom zero DY", ui.ScrollEvent{X: 500, Y: 400, DX: 10, Mods: ui.Ctrl}},
		}
		for _, tc := range ignored {
			h.a.pagedScroll(tc.ev, now)
			p, moving := r.shownPose(now)
			if !moving || r.zoom != clickZoom {
				t.Fatalf("%s interrupted glide: r.zoom=%v shown=%+v moving=%v", tc.name, r.zoom, p, moving)
			}
		}

		// Let the glide finish normally to clickZoom.
		h.tt.Advance(zoomGlideTime)
		if p, moving := r.shownPose(testerNow(h.tt)); moving || p.zoom != clickZoom {
			t.Errorf("glide did not finish at clickZoom after ignored scroll events: pose=%+v moving=%v", p, moving)
		}
	})

	t.Run("modifier wheel zoom during glide settles displayed pose", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Advance(zoomGlideTime / 4)

		now := testerNow(h.tt)
		before, moving := r.shownPose(now)
		if !moving {
			t.Fatalf("expected active zoom-in glide, got pose=%+v", before)
		}

		h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DY: -10, Mods: ui.Ctrl}, now)
		wantZoom := before.zoom * 1.25
		if !near(r.zoom, wantZoom) {
			t.Errorf("modifier wheel zoom did not settle displayed pose: got=%v want=%v", r.zoom, wantZoom)
		}
		if _, stillMoving := r.shownPose(now); stillMoving {
			t.Errorf("glide remained active after modifier wheel zoom")
		}
	})
}

func TestZoomGlideSettleSnapsEndpoints(t *testing.T) {
	t.Run("late zoom-out glide interrupted by wheel snaps to 1 and turns page", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		// Double-click to zoom in and wait for glide completion.
		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.Advance(zoomGlideTime + time.Second)
		if r.zoom != clickZoom {
			t.Fatalf("expected settled zoom %v, got %v", clickZoom, r.zoom)
		}

		// Double-click to reset, then interrupt near the tail of the zoom-out glide (~120ms).
		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.Advance(120 * time.Millisecond)

		now := testerNow(h.tt)
		before, moving := r.shownPose(now)
		if !moving || before.zoom <= 1 || before.zoom >= 1.05 {
			t.Fatalf("expected late zoom-out glide pose in (1, 1.05), got pose=%+v moving=%v", before, moving)
		}

		h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DY: 10}, now)
		if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
			t.Errorf("late zoom-out wheel did not snap to base pose: zoom=%v pan=(%v,%v)", r.zoom, r.panX, r.panY)
		}
		if _, stillMoving := r.shownPose(now); stillMoving {
			t.Errorf("glide remained active after late zoom-out wheel")
		}
		if r.index != 1 {
			t.Errorf("first wheel during late zoom-out glide did not turn to page 1: got index=%d", r.index)
		}
		if turn := h.a.tapTurn(900, 400); turn == 0 {
			t.Errorf("tapTurn disabled after late zoom-out wheel interruption")
		}

		// Subsequent wheel turns the next page normally.
		h.tt.Advance(time.Second)
		h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DY: 10}, testerNow(h.tt))
		if r.index != 2 {
			t.Errorf("subsequent wheel did not turn to page 2: got index=%d", r.index)
		}
	})

	t.Run("late zoom-out glide interrupted by drag snaps to 1", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.Advance(zoomGlideTime + time.Second)

		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.ClickAt(ui.Point{X: 500, Y: 600})
		h.tt.Advance(120 * time.Millisecond)

		h.tt.Press(ui.Point{X: 500, Y: 400}, 0)
		before, moving := r.shownPose(testerNow(h.tt))
		if !moving || before.zoom <= 1 || before.zoom >= 1.05 {
			t.Fatalf("expected late zoom-out glide pose in (1, 1.05), got pose=%+v moving=%v", before, moving)
		}

		h.tt.MoveTo(ui.Point{X: 500, Y: 420})
		h.tt.Release(ui.Point{X: 500, Y: 420})

		if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
			t.Errorf("late zoom-out drag did not snap to base pose: zoom=%v pan=(%v,%v)", r.zoom, r.panX, r.panY)
		}
		if turn := h.a.tapTurn(900, 400); turn == 0 {
			t.Errorf("tapTurn disabled after late zoom-out drag interruption")
		}
		h.a.pagedScroll(ui.ScrollEvent{X: 500, Y: 400, DY: 10}, testerNow(h.tt))
		if r.index != 1 {
			t.Errorf("wheel after late zoom-out drag did not turn to page 1: got index=%d", r.index)
		}
	})

	t.Run("settleGlide snaps near g.from and g.to endpoints", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Frame()

		// Start zoom-in glide and interrupt immediately (within snap threshold of g.from).
		start := testerNow(h.tt)
		h.a.toggleZoom(500, 600, start)
		early := start.Add(2 * time.Millisecond)
		pEarly, moving := r.shownPose(early)
		if !moving || pEarly.zoom <= 1 || pEarly.zoom >= 1.05 {
			t.Fatalf("expected early zoom-in pose in (1, 1.05), got pose=%+v moving=%v", pEarly, moving)
		}
		r.settleGlide(early)
		if r.zoom != 1 || r.panX != 0 || r.panY != 0 {
			t.Errorf("early zoom-in settle did not snap to g.from (1,0,0): zoom=%v pan=(%v,%v)", r.zoom, r.panX, r.panY)
		}

		// Start zoom-in glide again and interrupt near g.to (within snap threshold of clickZoom).
		h.a.toggleZoom(500, 600, start)
		wantTo := r.glide.to
		late := start.Add(160 * time.Millisecond)
		pLate, moving := r.shownPose(late)
		if !moving || pLate.zoom >= clickZoom || clickZoom-pLate.zoom >= 0.05 {
			t.Fatalf("expected late zoom-in pose within 0.05 of clickZoom, got pose=%+v moving=%v", pLate, moving)
		}
		r.settleGlide(late)
		if r.zoom != wantTo.zoom || r.panX != wantTo.x || r.panY != wantTo.y {
			t.Errorf("late zoom-in settle did not snap to g.to %+v: got zoom=%v pan=(%v,%v)", wantTo, r.zoom, r.panX, r.panY)
		}
	})

	t.Run("fit=width late zoom-out glide preserves g.to pan", func(t *testing.T) {
		h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		r := h.a.reader
		h.until("first page image", func() bool { return r.pages[0].image != nil })
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		act(func() { h.a.setFit("width") })()
		h.tt.Frame()
		if !r.overflows() || r.panY == 0 {
			t.Fatalf("expected overflowing fit=width page with non-zero home pan, got overflows=%v pan=(%v,%v)", r.overflows(), r.panX, r.panY)
		}

		// Double-click to zoom in and wait for glide completion.
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.Advance(zoomGlideTime + time.Second)
		if r.zoom != clickZoom {
			t.Fatalf("expected settled zoom %v, got %v", clickZoom, r.zoom)
		}

		// Double-click to reset to 1x; g.to keeps a non-zero panY because fit=width overflows.
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		h.tt.ClickAt(ui.Point{X: 500, Y: 400})
		wantTo := r.glide.to
		if wantTo.zoom != 1 || wantTo.y == 0 {
			t.Fatalf("expected reset glide target at zoom=1 with non-zero panY, got %+v", wantTo)
		}

		// Interrupt near the tail of the zoom-out glide (~140ms) and verify settleGlide snaps to g.to without zeroing pan.
		h.tt.Advance(140 * time.Millisecond)
		now := testerNow(h.tt)
		before, moving := r.shownPose(now)
		if !moving || before.zoom <= 1 || before.zoom >= 1+zoomGlideSnap {
			t.Fatalf("expected late zoom-out glide pose in (1, %v), got pose=%+v moving=%v", 1+zoomGlideSnap, before, moving)
		}

		r.settleGlide(now)
		if got := r.pose(); got != wantTo {
			t.Errorf("fit=width late zoom-out settle did not preserve g.to %+v: got %+v", wantTo, got)
		}
		if _, stillMoving := r.shownPose(now); stillMoving {
			t.Errorf("glide remained active after fit=width late zoom-out settle")
		}
	})
}
