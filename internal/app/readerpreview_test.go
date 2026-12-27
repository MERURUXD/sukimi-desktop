package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// previewReader opens a chapter of the given length with the dock shown and the page bytes loaded around page index at.
func previewReader(t *testing.T, mode string, pages, at int, cache string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, pages
	h.a.cfg.Reading, h.a.cacheRoot = mode, cache
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	previewGo(h, at)
	return h
}

// previewGo turns to page index at and waits until its preload window is loaded, so later image requests are the preview's.
func previewGo(h *harness, at int) {
	h.t.Helper()
	r := h.a.reader
	act(func() { h.a.show(at) })()
	h.until("the preload window", func() bool {
		lo, hi := r.window()
		for i := max(0, lo); i <= min(hi, len(r.pages)-1); i++ {
			if r.pages[i].data == nil || r.pages[i].loading {
				return false
			}
		}
		return true
	})
	revealDock(h)
}

// progressRect spans the whole progress.
func progressRect(h *harness) ui.Rect {
	h.t.Helper()
	r := h.a.reader
	if n := len(r.pages); n <= segMax {
		a, ok := h.tt.Find(zh.ReaderJumpToPage(1))
		b, ok2 := h.tt.Find(zh.ReaderJumpToPage(n))
		if !ok || !ok2 {
			h.t.Fatalf("No progress segments; visible text: %q", h.tt.Texts())
		}
		x := min(a.X, b.X)
		return ui.Rect{X: x, Y: a.Y, W: max(a.X+a.W, b.X+b.W) - x, H: a.H}
	}
	el, ok := h.tt.AccessByRole(ui.RoleSlider, zh.ReaderJumpPage())
	if !ok {
		h.t.Fatal("No progress slider")
	}
	return el.Bounds
}

func pointAtPage(h *harness, n int) ui.Point {
	h.t.Helper()
	r := h.a.reader
	b := progressRect(h)
	return ui.Point{X: b.X + progressX(n, b.W, len(r.pages), r.mode == "rtl"), Y: b.Y + b.H/2}
}

func previewThumb(h *harness, n int) *ui.Bitmap {
	return h.a.reader.preview.thumbs[h.a.reader.thumbKeyOf(n, h.a.previewScale())]
}

// The preview must show the page a click there would open: with segments and with the long-chapter slider, in both directions.
func TestReaderPreviewMatchesClick(t *testing.T) {
	heavyTest(t)
	for _, c := range []struct {
		mode  string
		pages int
	}{{"ltr", 20}, {"rtl", 20}, {"ltr", segMax + 20}, {"rtl", segMax + 20}} {
		h := previewReader(t, c.mode, c.pages, 0, "")
		r := h.a.reader
		b := progressRect(h)
		for _, f := range []float32{0.02, 0.22, 0.52, 0.77, 0.98} { // Off the gaps between segments, where a click does nothing.
			at := ui.Point{X: b.X + f*b.W, Y: b.Y + b.H/2}
			h.tt.MoveTo(at)
			h.tt.Frame()
			k := r.previewPage()
			if k < 0 {
				t.Fatalf("%s %d: no preview at %v", c.mode, c.pages, f)
			}
			h.tt.ClickAt(at)
			h.tt.Frame()
			if r.index != k {
				t.Errorf("%s %d: at %v the preview showed page %d but the click opened page %d", c.mode, c.pages, f, k+1, r.index+1)
			}
		}
	}
}

// Pointing at the progress shows pages already here and never downloads one, nor turns the page.
func TestReaderPreviewNeverFetches(t *testing.T) {
	heavyTest(t)
	h := previewReader(t, "ltr", 20, 2, "")
	r := h.a.reader
	before := h.fake.ImageRequests()

	h.tt.MoveTo(pointAtPage(h, 3))
	h.until("the thumbnail of a loaded page", func() bool { return previewThumb(h, 3) != nil })

	// The next page's thumbnail must be on its way before the first frame, or the preview would collapse and grow back.
	h.tt.MoveTo(pointAtPage(h, 4))
	if !r.preview.busy {
		t.Error("The next thumbnail did not start with the pointer move")
	}
	h.until("the next thumbnail", func() bool { return previewThumb(h, 4) != nil })

	h.tt.MoveTo(pointAtPage(h, 15))
	h.tt.Frame()
	h.until("the attempt for a missing page", func() bool { return !r.preview.busy })
	h.tt.Advance(300 * time.Millisecond)
	if r.previewPage() != 15 || previewThumb(h, 15) != nil {
		t.Errorf("A page that is not here should preview as its number: page %d, thumbnail %v", r.previewPage()+1, previewThumb(h, 15) != nil)
	}
	if n := h.fake.ImageRequests() - before; n != 0 {
		t.Errorf("Pointing at the progress requested %d images", n)
	}
	if r.index != 2 {
		t.Errorf("Pointing at the progress turned to page %d", r.index+1)
	}

	// Leaving the progress, or opening a panel over it, ends the preview.
	h.tt.MoveTo(ui.Point{X: 430, Y: 200})
	h.tt.Frame()
	if r.previewPage() >= 0 {
		t.Error("The preview stayed after the pointer left the progress")
	}
	h.tt.MoveTo(pointAtPage(h, 3))
	h.tt.Frame()
	act(func() { r.pop = popSettings })()
	h.tt.Frame()
	if r.previewPage() >= 0 {
		t.Error("The preview stayed beside the settings panel")
	}
}

// Moving the window to a display with another scale while a thumbnail decodes must still end with a thumbnail at the new scale.
func TestReaderPreviewFollowsScaleWhileDecoding(t *testing.T) {
	heavyTest(t)
	h := previewReader(t, "ltr", 20, 2, "")
	r := h.a.reader
	h.tt.MoveTo(pointAtPage(h, 3))
	if !r.preview.busy {
		t.Fatal("The thumbnail did not start decoding")
	}
	old := h.a.previewScale()
	act(func() { h.a.scale = 2.5 })()
	if h.a.previewScale() == old {
		t.Fatal("The scale did not change")
	}
	h.until("the thumbnail at the new scale", func() bool { return previewThumb(h, 3) != nil })
}

// Pages read earlier have left memory; their previews come from the disk cache.
func TestReaderPreviewReadsDiskCache(t *testing.T) {
	heavyTest(t)
	h := previewReader(t, "ltr", 30, 0, t.TempDir())
	previewGo(h, 20)
	r := h.a.reader
	if r.pages[0].data != nil {
		t.Fatal("Page 1 should have left memory")
	}
	before := h.fake.ImageRequests()
	h.tt.MoveTo(pointAtPage(h, 0))
	h.until("the thumbnail from disk", func() bool { return previewThumb(h, 0) != nil })
	if n := h.fake.ImageRequests() - before; n != 0 {
		t.Errorf("The preview requested %d images", n)
	}
}

// Sweeping across a long chapter keeps a bounded number of thumbnails.
func TestReaderPreviewKeepsFewThumbs(t *testing.T) {
	var v pagePreview
	b := new(ui.Bitmap)
	for i := range 3 * previewKeep {
		v.keep(thumbKey{page: pageKey{1, i}}, b)
	}
	if len(v.thumbs) != previewKeep || len(v.recent) != previewKeep {
		t.Fatalf("Kept %d thumbnails and %d keys, want %d", len(v.thumbs), len(v.recent), previewKeep)
	}
	if v.thumbs[thumbKey{page: pageKey{1, 3*previewKeep - 1}}] == nil {
		t.Error("The newest thumbnail was dropped")
	}
}
