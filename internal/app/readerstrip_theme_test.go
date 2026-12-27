package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// A theme change rebuilds the whole view, mounting the new strip before the old one is cleaned up.
// The strip must stay at the same place within the same page, keep its images, and leave progress alone.
func TestStripThemeSwitchKeepsPlace(t *testing.T) {
	h := stripHarness(t, 21, 400, 600)
	r := h.a.reader
	ch := apitest.ChapterID(2, 3)
	h.post(act(func() { h.a.show(7) }))
	h.until("page 8 loaded", func() bool { return r.index == 7 && r.pages[7].image != nil && h.a.inflight.Load() == 0 })
	// Stop partway into the page, so aligning it to the top again would be noticed.
	h.post(func() { r.list.state().ScrollTo(0, ui.Untrack(r.list.state().Y)+120) })
	for range 3 {
		h.tt.Frame()
	}
	h.post(act(func() { h.a.progress().Flush() }))
	h.until("progress written", func() bool { return h.fake.ChapterState(ch).LastPage == 7 && !h.a.progress().Pending() })

	place := func() (first, last int, y float32) {
		ui.Untrack(func() bool { first, last = r.list.Visible(); y = r.list.state().Y(); return true })
		return
	}
	first, last, y := place()
	if first != 7 {
		t.Fatalf("setup: first visible page = %d, want 7", first)
	}
	for _, dark := range []bool{true, false} {
		h.tt.SetDark(dark)
		for i := range 10 {
			h.tt.Frame()
			f, l, at := place()
			if r.index != 7 || f != first || l != last || at != y {
				t.Fatalf("dark=%v frame %d: index %d, rows %d-%d at %v; want 7, rows %d-%d at %v", dark, i, r.index, f, l, at, first, last, y)
			}
			if r.pages[7].image == nil {
				t.Fatalf("dark=%v frame %d: the visible page lost its image", dark, i)
			}
		}
		if h.a.progress().Pending() {
			t.Fatalf("dark=%v: the theme change queued a progress write", dark)
		}
	}
	if got := h.fake.ChapterState(ch).LastPage; got != 7 {
		t.Fatalf("progress = %d, want 7", got)
	}
	// Row jumps must reach the new list.
	h.tt.Key(0, ui.KeyPageDown)
	h.until("next page aligned to the top", func() bool { f, _, _ := place(); return r.index == 8 && f == 8 })
}

// Paged modes keep the page and zoom in the reader rather than in the view, so a theme change leaves them alone.
func TestPagedThemeSwitchKeepsPlace(t *testing.T) {
	for _, double := range []bool{false, true} {
		h := progressHarness(t, 2)
		h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 21, 400, 600
		h.a.cfg.Reading, h.a.cfg.ReaderDouble = "ltr", double
		h.read("第 3 话")
		r := h.a.reader
		h.post(act(func() { h.a.show(7) }))
		h.until("page loaded", func() bool { return r.pages[r.index].image != nil && h.a.inflight.Load() == 0 })
		if r.double() != double {
			t.Fatalf("double = %v, want %v", r.double(), double)
		}
		h.post(act(func() { r.zoomAt(r.viewW/2, r.viewH/2, 2) }))
		for range 3 {
			h.tt.Frame()
		}
		h.post(act(func() { h.a.progress().Flush() }))
		h.until("progress written", func() bool { return !h.a.progress().Pending() })
		index, spread, zoom, x, y := r.index, slices.Clone(r.spread()), r.zoom, r.panX, r.panY
		for _, dark := range []bool{true, false} {
			h.tt.SetDark(dark)
			for range 10 {
				h.tt.Frame()
			}
			if r.index != index || !slices.Equal(r.spread(), spread) || r.zoom != zoom || r.panX != x || r.panY != y {
				t.Fatalf("double=%v dark=%v: page %d %v zoom %v at %v,%v; want page %d %v zoom %v at %v,%v",
					double, dark, r.index, r.spread(), r.zoom, r.panX, r.panY, index, spread, zoom, x, y)
			}
			if r.pages[index].image == nil || h.a.progress().Pending() {
				t.Fatalf("double=%v dark=%v: image dropped or progress queued", double, dark)
			}
		}
	}
}
