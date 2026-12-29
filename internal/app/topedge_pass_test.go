package app

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func inkPage(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 70, 100))
	draw.Draw(img, img.Rect, image.NewUniform(zoomTestInk), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// passHarness lists enough bookmarks to scroll the first row partly under the floating bar, and returns its first page.
func passHarness(t *testing.T) (b *bookmarkHarness, it BookmarkGalleryItem) {
	t.Helper()
	var marks []bookmarkMark
	for i := range 30 {
		marks = append(marks, bookmarkMark{i % 2, i, 4, bookmarkNow().Add(-time.Duration(i) * time.Hour)})
	}
	b = newBookmarkHarness(t, bookmarkTitles, marks)
	page := inkPage(t)
	b.image = func(_, _, _ int) []byte { return page }
	b.openBookmarks()
	it = b.a.buildBookmarkPage(b.a.history).groups[0].items[0]
	list := b.a.history.list.state()
	list.ScrollTo(0, ui.Untrack(list.Y)+b.picture(it.Key).Y+40)
	b.settle()
	b.pictures()
	b.motionOn()
	b.settle()
	if r := b.picture(it.Key); r.Y > 0 || r.Y+r.H < dragH+40 || !b.a.history.bar.stuck(&b.a.history.list) {
		t.Fatalf("the page is not partly under the floating bar: %v", r)
	}
	return b, it
}

// barLabel is the box of the choice of order in the floating bar. The title row has one too, out of view by now.
func (b *bookmarkHarness) barLabel() image.Rectangle {
	b.t.Helper()
	for _, n := range b.tt.AccessAll() {
		if n.Name == zh.GalleryArrange() && n.Bounds.Y >= 0 && n.Bounds.Y+n.Bounds.H <= dragH {
			return rectBox(n.Bounds)
		}
	}
	b.t.Fatal("the floating bar is missing")
	return image.Rectangle{}
}

// inkIn counts the pixels of box that show the bare page: nothing, such as glass or its label, lies over them.
func inkIn(img *image.RGBA, box image.Rectangle) (n int) {
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			if colorGap(img.RGBAAt(x, y), zoomTestInk) < 12 {
				n++
			}
		}
	}
	return n
}

// landsUnderBar follows a picture back to its place, which moved tells. By the second half of the way it is under the bar.
func (b *bookmarkHarness) landsUnderBar(before *image.RGBA, moving func() bool) {
	b.t.Helper()
	label, frames := b.barLabel(), 0
	start := b.tt.Now()
	for at := time.Duration(0); at < flightDuration+100*time.Millisecond; at = b.tt.Now().Sub(start) {
		b.tt.Frame()
		if at < flightDuration/2 || !moving() {
			continue
		}
		frames++
		if n := inkIn(b.tt.Image(), label); n > 0 {
			b.t.Fatalf("the picture covers %d pixels of the floating bar after %v", n, at)
		}
	}
	if frames < 5 {
		b.t.Fatalf("only %d frames of the way were seen", frames)
	}
	b.settle()
	after := b.tt.Image()
	for y := range int(topBlurH) + 40 {
		for x := range after.Rect.Dx() {
			if gap := colorGap(after.RGBAAt(x, y), before.RGBAAt(x, y)); gap > 2 {
				b.t.Fatalf("the page did not come back as it was: off by %d at %d,%d", gap, x, y)
			}
		}
	}
	if b.a.topPass.Peek() != nil {
		b.t.Error("the picture is still kept under the bar")
	}
}

func (b *bookmarkHarness) openUnderBar(it BookmarkGalleryItem) (before *image.RGBA) {
	b.t.Helper()
	away := ui.Point{X: 1, Y: 1}
	b.tt.MoveTo(away)
	b.settle()
	before = b.tt.Image()
	r := b.picture(it.Key)
	b.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H - 20})
	b.tt.MoveTo(away)
	return before
}

// An enlarged bookmark whose place is partly under the floating bar passes under the bar on its way back, as the covers of
// the library do, instead of staying above until it lands.
func TestBookmarkZoomPassesUnderFloatingBar(t *testing.T) {
	b, it := passHarness(t)
	before := b.openUnderBar(it)
	b.settle()
	h := b.a.history
	if h.marks.zoom == nil || !h.marks.zoom.open {
		t.Fatal("the bookmark did not enlarge")
	}
	b.tt.Key(0, ui.KeyEscape)
	b.landsUnderBar(before, func() bool { return h.marks.zoom != nil })
}

// Where the part above the bar fades into the part below it, the picture is no darker than the scrim makes the latter:
// its own shadow must not show through.
func TestBookmarkZoomPassKeepsShadowOut(t *testing.T) {
	b, it := passHarness(t)
	b.openUnderBar(it)
	b.settle()
	b.tt.Key(0, ui.KeyEscape)
	z := b.a.history.marks.zoom
	seen := 0
	for range 40 {
		b.tt.Frame()
		if z.shown <= 0 || z.shown > 0.4 || z.at.Y+z.at.H < topBlurH+20 {
			continue
		}
		seen++
		img, x := b.tt.Image(), int(z.at.X+z.at.W/2)
		want := float32(zoomTestInk.R) * (1 - coverZoomDim*z.shown)
		for y := int(dragH) + 1; y < int(topBlurH)+4; y++ {
			if got := float32(img.RGBAAt(x, y).R); got < want-6 {
				t.Fatalf("%.2f of the way out, the picture shows at %.0f at y %d, want at least %.0f", z.shown, got, y, want)
			}
		}
	}
	if seen < 5 {
		t.Fatalf("only %d frames near the page were seen", seen)
	}
}

// The reader closes to a bookmark under the bar in the same way.
func TestReaderReturnsUnderFloatingBar(t *testing.T) {
	b, it := passHarness(t)
	before := b.openUnderBar(it)
	b.settle()
	b.click(zh.GalleryReadHere())
	b.until("page", func() bool {
		return b.a.reader != nil && len(b.a.reader.pages) > 0 && b.a.lead == nil && b.a.motion == nil
	})
	b.tt.MoveTo(ui.Point{X: 1, Y: 1})
	b.settle()
	b.tt.Key(0, ui.KeyEscape)
	b.until("way back", func() bool { return b.a.motion != nil && b.a.motion.run })
	b.landsUnderBar(before, func() bool { return b.a.motion != nil })
}

func (b *bookmarkHarness) lowBookmark() (BookmarkGalleryItem, ui.Rect) {
	b.t.Helper()
	for _, g := range b.a.buildBookmarkPage(b.a.history).groups {
		for _, it := range g.items {
			r := b.picture(it.Key)
			if r.W > 0 && r.H > 0 && r.Y >= topBlurH+40 && r.Y+r.H <= 760 {
				return it, r
			}
		}
	}
	b.t.Fatal("no visible bookmark below the top fade")
	return BookmarkGalleryItem{}, ui.Rect{}
}

// A scrolled list still shows the floating bar, but zooming a bookmark well below the top fade must bypass passTop and
// allocate no transient offscreen flatten layers.
func TestBookmarkZoomLowItemSkipsTopPass(t *testing.T) {
	b, _ := passHarness(t)
	_, r := b.lowBookmark()
	away := ui.Point{X: 1, Y: 1}
	b.tt.MoveTo(away)
	b.settle()

	step := func(phase string, moving func() bool) {
		t.Helper()
		st0 := b.tt.Stats()
		frames, under := 0, 0
		start := b.tt.Now()
		for at := time.Duration(0); at < flightDuration+100*time.Millisecond; at = b.tt.Now().Sub(start) {
			b.tt.Frame()
			if !moving() {
				continue
			}
			frames++
			if p := b.a.topPass.Peek(); p != nil && p.active {
				under++
			}
		}
		dLayers := b.tt.Stats().Layers - st0.Layers
		if frames < 5 {
			t.Fatalf("%s: only %d frames seen", phase, frames)
		}
		if under > 0 {
			t.Errorf("%s: passTop activated on %d/%d frames for low bookmark at y=%.1f", phase, under, frames, r.Y)
		}
		if dLayers != 0 {
			t.Errorf("%s: allocated %d offscreen layers for low bookmark at y=%.1f, want 0", phase, dLayers, r.Y)
		}
	}

	b.tt.ClickAt(r.Center())
	b.tt.MoveTo(away)
	h := b.a.history
	step("opening", func() bool { return h.marks.zoom != nil && h.marks.zoom.shown < 1 })
	b.settle()
	if h.marks.zoom == nil || !h.marks.zoom.open {
		t.Fatal("the low bookmark did not enlarge")
	}

	b.tt.Key(0, ui.KeyEscape)
	step("closing", func() bool { return h.marks.zoom != nil })
	b.settle()
}

// Closing the reader to a bookmark well below the top fade on an unscrolled page must bypass passTop.
func TestReaderCloseLowItemSkipsTopPass(t *testing.T) {
	var marks []bookmarkMark
	for i := range 30 {
		marks = append(marks, bookmarkMark{i % 2, i, 4, bookmarkNow().Add(-time.Duration(i) * time.Hour)})
	}
	b := newBookmarkHarness(t, bookmarkTitles, marks)
	page := inkPage(t)
	b.image = func(_, _, _ int) []byte { return page }
	b.openBookmarks()
	b.settle()
	b.pictures()
	b.motionOn()
	b.settle()

	_, r := b.lowBookmark()
	away := ui.Point{X: 1, Y: 1}
	b.tt.MoveTo(away)
	b.settle()
	b.tt.ClickAt(r.Center())
	b.tt.MoveTo(away)
	b.settle()
	b.click(zh.GalleryReadHere())
	b.until("page", func() bool {
		return b.a.reader != nil && len(b.a.reader.pages) > 0 && b.a.lead == nil && b.a.motion == nil
	})
	b.tt.MoveTo(away)
	b.settle()

	b.tt.Key(0, ui.KeyEscape)
	b.until("way back", func() bool { return b.a.motion != nil && b.a.motion.run })
	// Let the first frame run so faceCamera captures the entry once, then measure the remaining closing frames.
	b.tt.Frame()
	st0 := b.tt.Stats()
	frames, under := 0, 0
	start := b.tt.Now()
	for at := time.Duration(0); at < flightDuration+100*time.Millisecond; at = b.tt.Now().Sub(start) {
		b.tt.Frame()
		if b.a.motion == nil {
			continue
		}
		frames++
		if p := b.a.topPass.Peek(); p != nil && p.active {
			under++
		}
	}
	dLayers := b.tt.Stats().Layers - st0.Layers
	if frames < 5 {
		t.Fatalf("only %d closing frames seen", frames)
	}
	if under > 0 {
		t.Errorf("passTop activated on %d/%d frames for low reader close at y=%.1f", under, frames, r.Y)
	}
	if dLayers != 0 {
		t.Errorf("allocated %d offscreen layers during low reader close at y=%.1f, want 0", dLayers, r.Y)
	}
	b.settle()
}

// With ReduceMotion enabled, zooming a scrolled low bookmark opens and closes immediately without activating passTop or offscreen layers.
func TestBookmarkZoomLowItemReduceMotion(t *testing.T) {
	b, _ := passHarness(t)
	setPrefs(b.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	b.settle()
	_, r := b.lowBookmark()
	away := ui.Point{X: 1, Y: 1}
	b.tt.MoveTo(away)
	b.settle()

	st0 := b.tt.Stats()
	b.tt.ClickAt(r.Center())
	b.tt.MoveTo(away)
	b.tt.Frame()
	b.tt.Frame()
	h := b.a.history
	if h.marks.zoom == nil || !h.marks.zoom.open {
		t.Fatal("the bookmark did not open immediately with ReduceMotion")
	}
	if p := b.a.topPass.Peek(); p != nil && p.active {
		t.Error("passTop activated while ReduceMotion is enabled")
	}
	b.tt.Key(0, ui.KeyEscape)
	b.tt.Frame()
	b.tt.Frame()
	if h.marks.zoom != nil {
		t.Error("the bookmark did not close immediately with ReduceMotion")
	}
	if dLayers := b.tt.Stats().Layers - st0.Layers; dLayers != 0 {
		t.Errorf("allocated %d offscreen layers with ReduceMotion, want 0", dLayers)
	}
}
