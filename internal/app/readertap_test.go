package app

import (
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
