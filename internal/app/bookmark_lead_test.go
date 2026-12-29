package app

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

// zoomToRead enlarges the bookmark on page 8 and holds back what its reader still has to load.
func (b *bookmarkHarness) zoomToRead() (release func()) {
	b.t.Helper()
	b.openBookmarks()
	b.click(b.label("雾港灯塔", 4, 7))
	b.until("original", func() bool { return b.a.history.marks.zoom != nil && b.a.history.marks.zoom.full != nil })
	b.settle()
	b.motionOn()
	hold := make(chan struct{})
	b.mu.Lock()
	b.hold = hold
	b.mu.Unlock()
	release = sync.OnceFunc(func() { close(hold) })
	b.t.Cleanup(release)
	return release
}

// readerPage is where the reader draws the page it is on.
func (b *bookmarkHarness) readerPage() ui.Rect {
	r := b.a.reader
	return r.pageEls[r.key(r.pages[r.index])][0].LayoutBounds()
}

// The picture goes from the list to the place of its page in every layout, and stays until the page is drawn.
func TestBookmarkLeadCoversPageUntilDrawn(t *testing.T) {
	for name, set := range map[string]func(c *config){
		"single": func(c *config) { c.Reading, c.ReaderDouble = "rtl", false },
		"double": func(c *config) { c.Reading, c.ReaderDouble, c.ReaderStitch = "rtl", true, false },
		"width":  func(c *config) { c.Reading, c.ReaderDouble, c.ReaderFit = "ltr", false, "width" },
		"strip":  func(c *config) { c.Reading = "strip" },
	} {
		t.Run(name, func(t *testing.T) {
			b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
			set(b.a.cfg)
			release := b.zoomToRead()
			from := b.a.history.marks.zoom.at
			b.click(zh.GalleryReadHere())
			if b.a.screen != screenReader || b.a.lead == nil {
				t.Fatal("the reader waits before it shows")
			}
			b.until("pages", func() bool { return b.a.reader != nil && len(b.a.reader.pages) > 0 })
			for range 60 {
				b.tt.Advance(16 * time.Millisecond)
			}
			l := b.a.lead
			if l == nil || b.a.motion != nil || !l.fade.IsZero() {
				t.Fatalf("the picture is gone before the page is there: %+v", l)
			}
			if l.drawn == from {
				t.Error("the picture did not move")
			}
			release()
			b.until("page", func() bool { return b.a.reader.pages[b.a.reader.index].image != nil })
			if b.a.lead == nil {
				t.Fatal("the picture went before the page was drawn")
			}
			b.until("handoff", func() bool {
				if b.a.lead != nil && !b.a.lead.fade.IsZero() {
					if gap := boxGap(rectBox(b.a.lead.drawn), rectBox(b.readerPage())); gap > 1 {
						t.Fatalf("the picture fades at %v over the page at %v", b.a.lead.drawn, b.readerPage())
					}
				}
				b.tt.Advance(16 * time.Millisecond)
				return b.a.lead == nil
			})
			b.settle()
			if b.tt.FrameRequested() {
				t.Error("frames are still requested")
			}
		})
	}
}

// Turning the page does not wait for the picture.
func TestBookmarkLeadGivesWayToTurns(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.a.cfg.Reading, b.a.cfg.ReaderDouble = "ltr", false
	b.zoomToRead()
	b.click(zh.GalleryReadHere())
	b.until("pages", func() bool { return b.a.reader != nil && len(b.a.reader.pages) > 0 })
	for range 60 {
		b.tt.Advance(16 * time.Millisecond)
	}
	b.tt.Key(0, ui.KeyRight)
	for range 5 {
		b.tt.Advance(16 * time.Millisecond)
	}
	if b.a.lead != nil || b.a.reader.pages[b.a.reader.index].num != 8 {
		t.Errorf("page %d shows with the picture %+v", b.a.reader.pages[b.a.reader.index].num, b.a.lead)
	}
}

// A chapter that cannot be loaded leads back to the enlarged picture, and from there to the list.
func TestBookmarkLeadReturnsOnFailure(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.zoomToRead()
	home := b.picture(b.key(0, 4, 7))
	z := b.a.history.marks.zoom
	b.mu.Lock()
	b.noImg = true
	b.mu.Unlock()
	b.click(zh.GalleryReadHere())
	b.until("return", func() bool { return b.a.screen == screenMain })
	b.settle()
	if h := b.a.history; h.marks.zoom != z || !z.open || z.shown < 1 || z.back.W != 0 || b.a.reader != nil || b.a.lead != nil {
		t.Fatalf("the picture is not enlarged again: %+v", z)
	}
	if !b.shows(zh.GalleryReadHere()) {
		t.Error("reading cannot be tried again")
	}
	b.tt.MoveTo(ui.Point{X: 999, Y: 699})
	b.tt.Key(0, ui.KeyEscape)
	b.settle()
	if b.a.history.marks.zoom != nil || b.picture(b.key(0, 4, 7)) != home {
		t.Errorf("the page is at %v, want %v", b.picture(b.key(0, 4, 7)), home)
	}
}

// If opening the reader fails after zoomView cleanup canceled an in-flight full-res decode,
// restoring the enlarged picture must restart loadBookmarkZoom so it does not stay on the thumbnail.
func TestBookmarkLeadReturnsOnFailureRestartsCanceledFullDecode(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.zoomToRead()
	z := b.a.history.marks.zoom
	var fullCanceled bool
	act(func() {
		z.full = nil
		z.fullCancel = func() { fullCanceled = true }
	})()
	b.mu.Lock()
	b.noImg = true
	b.mu.Unlock()

	b.click(zh.GalleryReadHere())
	b.until("return", func() bool { return b.a.screen == screenMain })
	b.settle()

	if !fullCanceled {
		t.Fatal("expected zoomView cleanup to cancel in-flight full-res decode when entering reader")
	}
	if h := b.a.history; h.marks.zoom != z || !z.open {
		t.Fatalf("expected zoom to be restored after reader open failure: %+v", z)
	}
	if err := b.drainWithin("restored zoom reloads full-res image", func() bool {
		return z.full != nil && z.fullCancel == nil
	}, 2*time.Second); err != nil {
		t.Fatalf("expected failOpening to restart loadBookmarkZoom and decode full-res image: %v (full=%v fullCancel=%v)", err, z.full != nil, z.fullCancel != nil)
	}
}

// Leaving while the work is still loading leads to the list, and what arrives later opens nothing.
func TestBookmarkLeadClosesWhileLoading(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	release := b.zoomToRead()
	b.click(zh.GalleryReadHere())
	b.tt.Advance(100 * time.Millisecond)
	b.tt.Key(0, ui.KeyEscape)
	b.until("list", func() bool { return b.a.screen == screenMain })
	release()
	b.settle()
	if b.a.reader != nil || b.a.lead != nil || b.a.motion != nil || b.a.history.marks.zoom != nil {
		t.Errorf("left with reader %v, picture %+v", b.a.reader, b.a.lead)
	}
}

// A wide page that splits shows its first half, so the picture has to end up as that half too.
func TestBookmarkLeadMatchesSplitPage(t *testing.T) {
	for _, mode := range []string{"rtl", "ltr", "strip"} {
		t.Run(mode, func(t *testing.T) {
			b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
			b.image = func(work, ch, page int) []byte {
				if work != 0 || ch != 4 || page != 7 {
					return nil
				}
				return syntheticDistinctPagePNG(t, 800, 500, 8)
			}
			c := b.a.cfg
			c.Reading, c.ReaderDouble, c.ReaderSplit, c.ReaderGap = mode, false, true, true
			release := b.zoomToRead()
			b.click(zh.GalleryReadHere())
			b.until("pages", func() bool { return b.a.reader != nil && len(b.a.reader.pages) > 0 })
			for range 60 {
				b.tt.Advance(16 * time.Millisecond)
			}
			if b.a.lead == nil {
				t.Fatal("the picture is gone before the page is there")
			}
			release()
			faded := false
			b.until("handoff", func() bool {
				if l := b.a.lead; l != nil && !l.fade.IsZero() {
					faded = true
					if want := 1 - boolF(b.a.reader.firstHalfLeft()); l.focus != want {
						t.Fatalf("the picture shows the half at %v, want %v", l.focus, want)
					}
					if gap := boxGap(rectBox(l.drawn), rectBox(b.readerPage())); gap > 1 {
						t.Fatalf("the picture fades at %v over the half at %v", l.drawn, b.readerPage())
					}
				}
				b.tt.Advance(16 * time.Millisecond)
				return b.a.lead == nil
			})
			if !faded {
				t.Error("the picture went without fading over its page")
			}
		})
	}
}

// If the other half of a joined spread fails, the picture must not hide that and the way to try again.
func TestBookmarkLeadShowsFailedHalf(t *testing.T) {
	b, _ := spreadBookmarks(t)
	b.openBookmarks()
	b.zoomSpread()
	b.settle()
	b.motionOn()
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	b.mu.Lock()
	b.hold = hold
	b.mu.Unlock()
	b.click(zh.GalleryReadHere())
	b.until("pages", func() bool { return b.a.reader != nil && len(b.a.reader.pages) > 0 })
	for range 60 {
		b.tt.Advance(16 * time.Millisecond)
	}
	r := b.a.reader
	if l := b.a.lead; l == nil || !l.spread {
		t.Fatalf("the spread does not cover its pages: %+v", l)
	}
	if !slices.Contains(r.spread(), 8) {
		t.Fatalf("the reader shows %v", r.spread())
	}
	act(func() { r.pages[8].err = catalogError(func(m locales.Messages) string { return "fixture" }) })()
	b.tt.Advance(16 * time.Millisecond)
	b.tt.Advance(16 * time.Millisecond)
	if b.a.lead != nil {
		t.Error("the picture still covers the page that failed")
	}
}

// Signing out in between must not leave a picture for the next session.
func TestBookmarkLeadEndsWithSession(t *testing.T) {
	b := newBookmarkHarness(t, bookmarkTitles, decemberMarks())
	b.zoomToRead()
	b.click(zh.GalleryReadHere())
	b.until("pages", func() bool { return b.a.reader != nil && len(b.a.reader.pages) > 0 })
	if b.a.lead == nil {
		t.Fatal("the picture is gone before the page is there")
	}
	act(b.a.resetSession)()
	if b.a.lead != nil {
		t.Error("the picture outlives its session")
	}
}

// A joined spread closes to the bookmarked page where the reader shows one page at a time, and stays whole where it
// shows the spread.
func TestBookmarkLeadFollowsSpread(t *testing.T) {
	for name, double := range map[string]bool{"single": false, "double": true} {
		t.Run(name, func(t *testing.T) {
			b, _ := spreadBookmarks(t)
			b.a.cfg.ReaderDouble = double
			b.openBookmarks()
			b.zoomSpread()
			b.settle()
			_, left := b.a.bookmarkZoomSpread(b.a.history.marks.zoom)
			b.motionOn()
			b.click(zh.GalleryReadHere())
			faded := false
			b.until("handoff", func() bool {
				if l := b.a.lead; l != nil && !l.fade.IsZero() {
					faded = true
					ratio, focus := l.drawn.W/l.drawn.H, float32(0.5)
					want := float32(600.0 / 430)
					if !double {
						want, focus = 300.0/430, 1-boolF(left)
						if gap := boxGap(rectBox(l.drawn), rectBox(b.readerPage())); gap > 1 {
							t.Fatalf("the picture fades at %v over the page at %v", l.drawn, b.readerPage())
						}
					}
					if absFloat32(ratio-want) > 0.02 || l.focus != focus {
						t.Fatalf("the picture fades at %v from %v across", l.drawn, l.focus)
					}
				}
				b.tt.Advance(16 * time.Millisecond)
				return b.a.lead == nil && b.a.reader != nil
			})
			if !faded {
				t.Error("the picture went without fading over its page")
			}
		})
	}
}
