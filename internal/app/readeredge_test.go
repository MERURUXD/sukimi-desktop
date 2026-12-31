package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// lastPageWithoutNext rests on the first chapter's last page as if the next chapter had not been prefetched.
func lastPageWithoutNext(t *testing.T, mode string) (*harness, *reader) {
	t.Helper()
	h, r := swipeReader(t, mode)
	act(func() { h.a.show(2) })()
	h.until("next chapter prefetched", func() bool { return len(r.path) > 1 && len(r.fetching) == 0 })
	act(func() { r.path, r.pages = r.path[:1], r.pages[:3] })()
	h.tt.Advance(swipeSettle)
	if r.index != 2 || !r.seesEnd() {
		t.Fatalf("not resting on the last page: %d", r.index)
	}
	return h, r
}

// edgeNames counts the chapter's name, which other parts of the page can show too.
func (h *harness) edgeNames(name string) (n int) {
	for _, s := range h.tt.Texts() {
		if s == name {
			n++
		}
	}
	return n
}

func (h *harness) wantEdge(when string, armed bool, texts ...string) {
	h.t.Helper()
	e, ok := h.a.reader.edgeHintNow()
	if !ok || h.a.reader.edgeArmed(e) != armed {
		h.t.Fatalf("%s: hint %v armed %v, want armed %v", when, ok, h.a.reader.edgeArmed(e), armed)
	}
	for _, s := range texts {
		if !h.tt.HasText(s) {
			h.t.Fatalf("%s: %q is not shown: %q", when, s, h.tt.Texts())
		}
	}
}

func TestEdgeHintNamesNextChapter(t *testing.T) {
	for mode, dir := range map[string]float32{"ltr": 1, "rtl": -1} {
		t.Run(mode, func(t *testing.T) {
			h, r := lastPageWithoutNext(t, mode)
			before := h.edgeNames("第 2 话")
			h.fingers(100*dir, 0, 5)
			h.wantEdge(mode+" partway", false, "第 2 话")
			if h.edgeNames("第 2 话") <= before {
				t.Fatal("the hint is not shown")
			}
			h.fingers(r.stride(false)*swipeCommit*dir, 0, 5)
			h.wantEdge(mode+" far enough", true)
			h.fingers(-150*dir, 0, 5)
			h.wantEdge(mode+" returned", false)
			h.tt.Advance(swipeSample * 2)
			h.lift()
			h.tt.Advance(time.Second)
			if h.edgeNames("第 2 话") > before || r.here().id != r.path[0].id {
				t.Errorf("%s: the hint stayed or the chapter changed after returning", mode)
			}
		})
	}
}

// With auto-advance off the first swipe only offers to continue, so the hint must not promise more. The second one goes on.
func TestEdgeHintWithoutAutoNext(t *testing.T) {
	h, r := lastPageWithoutNext(t, "ltr")
	act(func() { h.a.cfg.ReaderAutoNext, r.cfg.ReaderAutoNext = "off", "off" })()
	h.fingers(r.stride(false)*0.5, 0, 5)
	h.wantEdge("first swipe", false, "第 2 话")
	h.lift()
	h.tt.Advance(time.Second)
	if r.cross.kind != crossHeld {
		t.Fatalf("the swipe did not offer to continue: %v", r.cross.kind)
	}
	h.fingers(r.stride(false)*0.5, 0, 5)
	h.wantEdge("second swipe", true)
	h.end(ui.ScrollCanceled)
}

func TestEdgeHintAtFirstPage(t *testing.T) {
	h, r := swipeReader(t, "ltr")
	h.fingers(-r.stride(false)*0.5, 0, 5)
	h.wantEdge("before the first chapter", false, zh.ReaderFirstChapter())
	h.lift()
	h.tt.Advance(time.Second)
	if h.tt.HasText(zh.ReaderFirstChapter()) {
		t.Error("the hint stayed after letting go")
	}
	h.fingers(100, 0, 5)
	if _, ok := r.edgeHintNow(); ok {
		t.Error("a hint covers the neighboring page")
	}
	h.lift()
}

func TestEdgeHintNamesPreviousChapter(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 2 话")
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	r := h.a.reader
	h.until("page image", func() bool { return r.pages[r.index].image != nil })
	act(func() { h.a.show(0) })()
	h.fingers(-r.stride(false)*0.5, 0, 5)
	h.wantEdge("before this chapter", true, "第 1 话")
	h.end(ui.ScrollCanceled)
}

func TestEdgeHintVertical(t *testing.T) {
	h, r := lastPageWithoutNext(t, "ltr")
	act(func() { h.a.setSwipeVertical(true) })()
	h.fingers(0, r.stride(true)*0.6, 5)
	if e, ok := r.edgeHintNow(); !ok || !e.vertical || e.side != -1 {
		t.Fatalf("no hint below the last page: %+v", e)
	}
	h.wantEdge("below the last page", true, "第 2 话")
	h.end(ui.ScrollCanceled)
	h.tt.Advance(time.Second)
}

// SUKIMI_EDGE_VIDEO names a directory to record a swipe past the first page and past the last one. It needs ffmpeg.
func TestEdgeHintVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_EDGE_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_EDGE_VIDEO to record the chapter edge hint")
	}
	useGlassStyle(t, glassRegular)
	fullGlass(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	work := "虚构作品 2"
	if useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")) == nil {
		work = "超时空打工姬！"
	}
	h.a.cfg.Reading = "ltr"
	h.tt.Resize(900, 640)
	h.connect()
	h.openReader(work, "第 1 话")
	h.until("page image", func() bool {
		r := h.a.reader
		return r != nil && len(r.pages) > 0 && r.pages[r.index].image != nil
	})
	r := h.a.reader
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	act(func() { r.resume.kind = resumeNone; h.a.show(0) })()
	h.tt.Advance(4 * time.Second)
	frames, n := t.TempDir(), 0
	shoot := func(count int, dx float32) {
		for range count {
			if dx != 0 {
				h.fingers(dx, 0, 2) // Two 16 ms steps for each video frame.
			} else {
				h.tt.Frame()
				h.tt.Frame()
			}
			writePNG(t, filepath.Join(frames, fmt.Sprintf("%04d.png", n)), h.tt.Image())
			n++
		}
	}
	shoot(6, 0)
	shoot(14, -26)
	shoot(8, 0)
	h.end(ui.ScrollCanceled)
	shoot(16, 0)
	last := len(r.pages) - 1
	for i, p := range r.pages {
		if p.step != r.pages[0].step {
			last = i - 1
			break
		}
	}
	act(func() { h.a.show(last) })()
	h.until("last page image", func() bool { return r.pages[last].image != nil && len(r.path) > 1 })
	act(func() { r.path, r.pages = r.path[:1], r.pages[:last+1] })()
	h.tt.Advance(4 * time.Second)
	shoot(6, 0)
	shoot(14, 26)
	shoot(10, 0)
	h.lift()
	h.until("next chapter", func() bool { return r.here().id != r.path[0].id })
	shoot(30, 0)
	out, err := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "31.25", "-i", filepath.Join(frames, "%04d.png"),
		"-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, "chapter-edge.mp4")).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}

func TestTurnBoundaryPastStartPreservesZoom(t *testing.T) {
	for mode, key := range map[string]ui.Key{"ltr": ui.KeyLeft, "rtl": ui.KeyRight} {
		t.Run(mode, func(t *testing.T) {
			h := readerHarness(t, mode, 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			r := h.a.reader
			h.until("page image", func() bool { return len(r.pages) > 0 && r.pages[0].image != nil })
			act(func() {
				r.zoom, r.panX, r.panY = 2, 0, 175
			})()
			h.tt.Frame()
			wantZoom, wantPanX, wantPanY := r.zoom, r.panX, r.panY
			if wantZoom != 2 || wantPanY == 0 {
				t.Fatalf("%s: zoom/pan setup failed: zoom=%v pan=(%v,%v)", mode, wantZoom, wantPanX, wantPanY)
			}

			h.tt.Key(0, key)
			h.tt.Frame()

			if r.index != 0 {
				t.Fatalf("%s: expected to stay at index=0, got %d", mode, r.index)
			}
			if r.zoom != wantZoom || r.panX != wantPanX || r.panY != wantPanY {
				t.Fatalf("%s: boundary turn past start reset zoom/pan: got zoom=%v pan=(%v,%v), want zoom=%v pan=(%v,%v)",
					mode, r.zoom, r.panX, r.panY, wantZoom, wantPanX, wantPanY)
			}
		})
	}
}

func TestTurnBoundaryPagedHeldPreservesZoomAndResumes(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	act(func() { h.a.cfg.ReaderAutoNext, r.cfg.ReaderAutoNext = "off", "off" })()
	act(func() { h.a.show(2) })()
	h.until("last page image and next chapter prefetched", func() bool {
		return r.index == 2 && r.pages[2].image != nil && len(r.path) > 1 && len(r.fetching) == 0
	})
	act(func() {
		r.zoom, r.panX, r.panY = 2, 0, 175
	})()
	h.tt.Frame()
	wantZoom, wantPanX, wantPanY := r.zoom, r.panX, r.panY
	if wantZoom != 2 || wantPanY == 0 {
		t.Fatalf("zoom/pan setup failed: zoom=%v pan=(%v,%v)", wantZoom, wantPanX, wantPanY)
	}

	// Forward turn at chapter end with autoNext=off and next chapter prefetched must hold and preserve zoom/pan.
	h.tt.Key(0, ui.KeyRight)
	h.tt.Frame()
	if r.index != 2 || r.cross.kind != crossHeld {
		t.Fatalf("expected crossHeld at index=2, got index=%d cross=%v", r.index, r.cross.kind)
	}
	if r.zoom != wantZoom || r.panX != wantPanX || r.panY != wantPanY {
		t.Fatalf("held boundary turn reset zoom/pan: got zoom=%v pan=(%v,%v), want zoom=%v pan=(%v,%v)",
			r.zoom, r.panX, r.panY, wantZoom, wantPanX, wantPanY)
	}

	// Turning backward clears crossHeld via dropWait and moves to the previous page.
	h.tt.Key(0, ui.KeyLeft)
	h.until("returned to previous page", func() bool { return r.index == 1 })
	if r.cross.kind != crossNone {
		t.Fatalf("expected backward turn to clear crossHeld, got %v", r.cross.kind)
	}

	// Return to the last page, hold once, then turn forward again to cross into chapter 2.
	h.tt.Key(0, ui.KeyRight)
	h.until("back on last page", func() bool { return r.index == 2 })
	h.tt.Key(0, ui.KeyRight)
	h.tt.Frame()
	if r.index != 2 || r.cross.kind != crossHeld {
		t.Fatalf("expected crossHeld again at index=2, got index=%d cross=%v", r.index, r.cross.kind)
	}
	h.tt.Key(0, ui.KeyRight)
	h.until("crossed into chapter 2", func() bool { return h.at("第 2 话", "1 / 3") })
}

func TestTurnBoundaryPastStartTriggersJoinPrepend(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
	r := h.a.reader
	h.until("chapter 2 page 1 loaded", func() bool {
		return h.at("第 2 话", "1 / 3") && len(r.pages) > 0 && r.pages[0].image != nil && len(r.fetching) == 0
	})
	act(func() {
		r.zoom, r.panX, r.panY = 2, 0, 175
	})()
	h.tt.Frame()
	wantZoom, wantPanX, wantPanY := r.zoom, r.panX, r.panY
	if wantZoom != 2 || wantPanY == 0 {
		t.Fatalf("zoom/pan setup failed: zoom=%v pan=(%v,%v)", wantZoom, wantPanX, wantPanY)
	}

	releaseCh1 := h.fake.Hold("ChapterPages")
	defer releaseCh1()

	h.tt.Key(0, ui.KeyLeft)
	h.until("chapter 1 prepend requested", func() bool {
		waiting, _ := h.fake.Held("ChapterPages")
		return r.pulled && r.fetching[r.chapterStep(0)] == joinPrepend && waiting == 1
	})
	if r.zoom != wantZoom || r.panX != wantPanX || r.panY != wantPanY {
		t.Fatalf("joinPrepend trigger reset zoom/pan before load completed: got zoom=%v pan=(%v,%v), want zoom=%v pan=(%v,%v)",
			r.zoom, r.panX, r.panY, wantZoom, wantPanX, wantPanY)
	}

	releaseCh1()
	h.until("prepended chapter 1 landed on last page", func() bool {
		return len(r.fetching) == 0 && h.at("第 1 话", "3 / 3")
	})
}

func TestTurnBoundaryStripHeld(t *testing.T) {
	t.Run("at_end", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 2, 400, 100
		h.a.cfg.Reading = "strip"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
		r := h.a.reader
		h.until("chapter 2 appended and shaped", func() bool {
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
		act(func() { h.a.cfg.ReaderAutoNext, r.cfg.ReaderAutoNext = "off", "off" })()
		h.until("bottom visible while r.index still in chapter 1", func() bool {
			r.list.ScrollToEnd()
			h.tt.Frame()
			return r.seesEnd() && r.pages[r.index].step != r.pages[len(r.pages)-1].step
		})
		beforeY := r.list.state().Y()

		h.tt.Key(0, ui.KeyDown)
		h.tt.Frame()
		if r.cross.kind != crossHeld {
			t.Fatalf("expected crossHeld at strip bottom, got %v", r.cross.kind)
		}
		if gotY := r.list.state().Y(); gotY != beforeY {
			t.Fatalf("strip held at bottom changed scroll Y: got %v, want %v", gotY, beforeY)
		}
	})

	t.Run("not_at_end", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 900
		h.a.cfg.Reading = "strip"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 1 话", 1) })
		r := h.a.reader
		act(func() { h.a.show(2) })()
		h.until("chapter 2 appended while on chapter 1 last page", func() bool {
			return r.index == 2 && len(r.path) >= 2 && len(r.pages) >= 6 && len(r.fetching) == 0
		})
		act(func() { h.a.cfg.ReaderAutoNext, r.cfg.ReaderAutoNext = "off", "off" })()
		if r.seesEnd() {
			t.Fatal("expected strip not to be at the bottom when chapter 2 is appended below")
		}

		// Scroll partway down chapter 1's last page; when not at the end, held turn still scrolls to page start.
		startY := r.list.state().Y()
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 120)
		h.tt.Frame()
		h.tt.Frame()
		if r.list.state().Y() <= startY {
			t.Fatalf("expected strip to scroll past startY=%v, got %v", startY, r.list.state().Y())
		}

		h.tt.Key(0, ui.KeyDown)
		h.tt.Frame()
		if r.cross.kind != crossHeld {
			t.Fatalf("expected crossHeld when not at strip bottom, got %v", r.cross.kind)
		}
		if gotY := r.list.state().Y(); gotY != startY {
			t.Fatalf("strip held before bottom should keep ScrollTo(index, Start) behavior: got Y=%v, want %v", gotY, startY)
		}
	})
}

func TestTurnBoundaryStripPastStart(t *testing.T) {
	t.Run("scrolls_to_top", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 900
		h.a.cfg.Reading = "strip"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && h.reading("第 1 话", 1) && len(r.pages) > 0 && r.pages[0].image != nil
		})
		r := h.a.reader

		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 400)
		h.tt.Frame()
		h.tt.Frame()
		beforeY := r.list.state().Y()
		if beforeY <= 0 || r.index != 0 {
			t.Fatalf("expected strip scrolled partway down page 0, got index=%d Y=%v", r.index, beforeY)
		}

		h.tt.Key(0, ui.KeyUp)
		h.tt.Frame()
		if r.index != 0 {
			t.Fatalf("expected to stay on index=0, got %d", r.index)
		}
		if gotY := r.list.state().Y(); gotY != 0 {
			t.Fatalf("strip turn backward mid-first-page should scroll back to top: got Y=%v, want 0 (before=%v)", gotY, beforeY)
		}
	})

	t.Run("at_top_noop", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 900
		h.a.cfg.Reading = "strip"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
		h.until("reader", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && h.reading("第 1 话", 1) && len(r.pages) > 0 && r.pages[0].image != nil && len(r.fetching) == 0
		})
		r := h.a.reader
		if gotY := r.list.state().Y(); gotY != 0 {
			t.Fatalf("expected strip initially at top, got Y=%v", gotY)
		}

		h.tt.Key(0, ui.KeyUp)
		h.tt.Frame()
		if r.index != 0 {
			t.Fatalf("expected to stay on index=0, got %d", r.index)
		}
		if gotY := r.list.state().Y(); gotY != 0 {
			t.Fatalf("strip turn backward at top changed scroll Y: got %v, want 0", gotY)
		}
		if r.pulled || len(r.fetching) != 0 {
			t.Fatalf("strip turn backward at first chapter top should be a no-op: pulled=%v fetching=%v", r.pulled, r.fetching)
		}
	})

	t.Run("with_prev_chapter_join_prepend", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 900
		h.a.cfg.Reading = "strip"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("chapter 2 page 1 loaded", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && h.reading("第 2 话", 1) && len(r.pages) > 0 && r.pages[0].image != nil && len(r.fetching) == 0
		})
		r := h.a.reader

		// Scroll partway down chapter 2's tall first page; first Up scrolls back to page 1 top without prepending yet.
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 400)
		h.tt.Frame()
		h.tt.Frame()
		if r.list.state().Y() <= 0 || r.index != 0 {
			t.Fatalf("expected strip scrolled partway down chapter 2 page 0, got index=%d Y=%v", r.index, r.list.state().Y())
		}

		h.tt.Key(0, ui.KeyUp)
		h.tt.Frame()
		if r.index != 0 || r.list.state().Y() != 0 {
			t.Fatalf("first Up mid-page should scroll to top of chapter 2 page 0: got index=%d Y=%v", r.index, r.list.state().Y())
		}
		if r.pulled || len(r.fetching) != 0 {
			t.Fatalf("first Up mid-page should not trigger joinPrepend before reaching top: pulled=%v fetching=%v", r.pulled, r.fetching)
		}

		// Pressing Up at the top triggers joinPrepend for chapter 1.
		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()

		h.tt.Key(0, ui.KeyUp)
		h.until("chapter 1 prepend requested", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.pulled && r.fetching[r.chapterStep(0)] == joinPrepend && waiting == 1
		})
		if gotY := r.list.state().Y(); gotY != 0 {
			t.Fatalf("scroll jumped while waiting for joinPrepend: got Y=%v, want 0", gotY)
		}

		releaseCh1()
		h.until("prepended chapter 1 landed on last page and settled", func() bool {
			return len(r.fetching) == 0 && len(r.path) >= 2 && h.reading("第 1 话", 3) && r.index == 2 && r.pages[2].image != nil
		})
		landedY := r.list.state().Y()
		if landedY <= 0 {
			t.Fatalf("expected prepended chapter 1 last page to be positioned below page 0, got Y=%v", landedY)
		}
		// Advance extra frames to confirm layout settling does not jump away from chapter 1's last page.
		h.tt.Frame()
		h.tt.Frame()
		if !h.reading("第 1 话", 3) || r.index != 2 {
			t.Fatalf("prepended chapter jumped away from chapter 1 page 3: index=%d", r.index)
		}
		if gotY := r.list.state().Y(); gotY != landedY {
			t.Fatalf("prepended chapter scroll Y jumped after settling: got %v, want %v", gotY, landedY)
		}
	})

	t.Run("with_prev_chapter_join_prepend_canceled_by_scroll_down", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 900
		h.a.cfg.Reading = "strip"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("chapter 2 page 1 loaded", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && h.reading("第 2 话", 1) && len(r.pages) > 0 && r.pages[0].image != nil && len(r.fetching) == 0
		})
		r := h.a.reader
		ch1, ch2 := r.chapterStep(0), r.path[0]
		if r.index != 0 || r.list.state().Y() != 0 || !r.atTop() {
			t.Fatalf("expected strip at chapter 2 page 0 top, got index=%d Y=%v atTop=%v", r.index, r.list.state().Y(), r.atTop())
		}

		// Hold ChapterPages and trigger joinPrepend at the top of chapter 2.
		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()

		h.tt.Key(0, ui.KeyUp)
		h.until("chapter 1 prepend requested", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.pulled && r.fetching[ch1] == joinPrepend && waiting == 1
		})

		// Scroll down within the tall first page: leaving the top must invalidate r.pulled immediately.
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 400)
		h.tt.Frame()
		h.tt.Frame()
		scrolledY := r.list.state().Y()
		if r.index != 0 || scrolledY <= 0.5 || r.atTop() {
			t.Fatalf("expected strip scrolled down within chapter 2 page 0, got index=%d Y=%v atTop=%v", r.index, scrolledY, r.atTop())
		}
		if r.pulled || r.stillPulled() {
			t.Fatalf("scrolling away from strip top did not invalidate pulled: pulled=%v stillPulled=%v", r.pulled, r.stillPulled())
		}

		// Releasing the stale response must not prepend chapter 1 or hijack the viewport.
		releaseCh1()
		h.until("stale chapter 1 prepend finished", func() bool {
			return r.fetching[ch1] == 0
		})
		h.tt.Frame()
		h.tt.Frame()
		if r.path[0] != ch2 || slices.Contains(r.path, ch1) || !h.reading("第 2 话", 1) || r.index != 0 {
			t.Fatalf("stale joinPrepend hijacked strip reader: path=%v index=%d page=%s", r.path, r.index, r.here().chapter().name)
		}
		if gotY := r.list.state().Y(); gotY != scrolledY {
			t.Fatalf("stale joinPrepend lost scroll offset: got Y=%v, want %v", gotY, scrolledY)
		}
		if r.cross.kind == crossLoading {
			t.Fatalf("stale joinPrepend left crossLoading capsule active")
		}

		// Returning to the top must not revive the invalidated request.
		h.tt.Key(0, ui.KeyUp)
		h.tt.Frame()
		h.tt.Frame()
		if r.index != 0 || !r.atTop() {
			t.Fatalf("Up mid-page should scroll back to chapter 2 page 0 top: got index=%d Y=%v atTop=%v", r.index, r.list.state().Y(), r.atTop())
		}
		if r.pulled || r.fetching[ch1] != 0 || r.path[0] != ch2 || slices.Contains(r.path, ch1) {
			t.Fatalf("returning to top revived stale joinPrepend: pulled=%v fetching=%v path=%v", r.pulled, r.fetching, r.path)
		}

		// Triggering backward turn again at the top still prepends chapter 1 and lands on its last page.
		h.tt.Key(0, ui.KeyUp)
		h.until("fresh chapter 1 prepend landed on last page", func() bool {
			return r.fetching[ch1] == 0 && r.path[0] == ch1 && h.reading("第 1 话", 3) && r.index == 2 && r.pages[2].image != nil
		})
	})

	t.Run("with_prev_chapter_join_prepend_return_to_top_does_not_revive", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 900
		h.a.cfg.Reading = "strip"
		h.connect()
		h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 2 话", zh.DetailRead()))
		h.until("chapter 2 page 1 loaded", func() bool {
			r := h.a.reader
			return h.a.screen == screenReader && h.reading("第 2 话", 1) && len(r.pages) > 0 && r.pages[0].image != nil && len(r.fetching) == 0
		})
		r := h.a.reader
		ch1, ch2 := r.chapterStep(0), r.path[0]

		releaseCh1 := h.fake.Hold("ChapterPages")
		defer releaseCh1()

		h.tt.Key(0, ui.KeyUp)
		h.until("chapter 1 prepend requested", func() bool {
			waiting, _ := h.fake.Held("ChapterPages")
			return r.pulled && r.fetching[ch1] == joinPrepend && waiting == 1
		})

		// Leave the top, then return to the top before the in-flight response arrives.
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 400)
		h.tt.Frame()
		h.tt.Frame()
		if r.pulled || r.atTop() {
			t.Fatalf("expected scroll down to leave top and clear pulled: pulled=%v Y=%v", r.pulled, r.list.state().Y())
		}
		h.tt.Key(0, ui.KeyUp)
		h.tt.Frame()
		h.tt.Frame()
		if !r.atTop() || r.pulled {
			t.Fatalf("expected return to top without reviving pulled: atTop=%v pulled=%v Y=%v", r.atTop(), r.pulled, r.list.state().Y())
		}

		// Releasing the stale in-flight response while back at the top must still be discarded.
		releaseCh1()
		h.until("stale chapter 1 prepend finished", func() bool {
			return r.fetching[ch1] == 0
		})
		h.tt.Frame()
		h.tt.Frame()
		if r.path[0] != ch2 || slices.Contains(r.path, ch1) || !h.reading("第 2 话", 1) || r.index != 0 {
			t.Fatalf("returning to top revived in-flight joinPrepend: path=%v index=%d page=%s", r.path, r.index, r.here().chapter().name)
		}
	})
}
