package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// zoomTestInk is a color nothing else on the page has, so a test can find the cover in what is drawn.
var zoomTestInk = color.RGBA{R: 255, G: 0, B: 200, A: 255}

func coverZoomHarness(t *testing.T) (*harness, *detail) {
	t.Helper()
	h := detailHarness(t, 30)
	d := h.a.detail
	h.motionOn()
	h.until("the page's cover", func() bool { return d.m.image != nil })
	untilCoverClear(h)
	act(func() { d.m.image = zoomTestCover() })()
	h.settle()
	return h, d
}

// untilCoverClear waits for the marks: until they are known every cover is blurred, and settle does not run the callback
// that brings them.
func untilCoverClear(h *harness) {
	h.t.Helper()
	h.until("cover classification", func() bool { return !h.a.nsfwBlurred(h.a.detail.m) })
}

func zoomTestCover() *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 300, 400))
	draw.Draw(img, img.Rect, image.NewUniform(zoomTestInk), image.Point{}, draw.Src)
	return ui.NewBitmap(img)
}

// shownCover is the box of the cover as drawn.
func shownCover(h *harness) image.Rectangle {
	return zoomInkBounds(h.tt.Image(), zoomTestInk)
}

func zoomInkBounds(img *image.RGBA, ink color.RGBA) image.Rectangle {
	if img.Rect.Empty() {
		return image.Rectangle{}
	}
	// colorGap < 12 checks each RGB channel independently. Only the first
	// and last matching pixels in a row can extend the bounding box.
	near := func(c uint8) (match [256]bool) {
		for i := range match {
			match[i] = absDiffU8(uint8(i), c) < 12
		}
		return match
	}
	red, green, blue := near(ink.R), near(ink.G), near(ink.B)
	var box image.Rectangle
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		start := img.PixOffset(img.Rect.Min.X, y)
		row := img.Pix[start : start+4*img.Rect.Dx()]
		left, right := img.Rect.Max.X, img.Rect.Min.X
		for i := 0; i < len(row); i += 4 {
			if blue[row[i+2]] && green[row[i+1]] && red[row[i]] {
				x := img.Rect.Min.X + i/4
				left, right = min(left, x), x+1
			}
		}
		if left < right {
			box = box.Union(image.Rect(left, y, right, y+1))
		}
	}
	return box
}

func TestZoomInkBounds(t *testing.T) {
	if got := zoomInkBounds(&image.RGBA{}, zoomTestInk); got != (image.Rectangle{}) {
		t.Fatalf("empty image: got %v", got)
	}
	img := image.NewRGBA(image.Rect(-4, 2, 6, 8))
	pixel := img.SubImage(image.Rect(-3, 3, -2, 4)).(*image.RGBA)
	for _, ink := range []color.RGBA{zoomTestInk, {80, 130, 190, 255}} {
		for i := range 256 {
			v := uint8(i)
			for _, c := range []color.RGBA{{v, ink.G, ink.B, 255}, {ink.R, v, ink.B, 255}, {ink.R, ink.G, v, 0}} {
				pixel.SetRGBA(-3, 3, c)
				var want image.Rectangle
				if colorGap(c, ink) < 12 {
					want = pixel.Rect
				}
				if got := zoomInkBounds(pixel, ink); got != want {
					t.Fatalf("pixel %v, ink %v: got %v, want %v", c, ink, got, want)
				}
			}
		}
	}
	img.SetRGBA(-3, 3, zoomTestInk)
	img.SetRGBA(3, 3, zoomTestInk)
	img.SetRGBA(1, 6, zoomTestInk)
	img.SetRGBA(5, 4, zoomTestInk) // Outside the crop, in the row padding.
	crop := img.SubImage(image.Rect(-4, 3, 5, 7)).(*image.RGBA)
	if got, want := zoomInkBounds(crop, zoomTestInk), image.Rect(-3, 3, 4, 7); got != want {
		t.Fatalf("cropped image: got %v, want %v", got, want)
	}
}

func boxGap(a, b image.Rectangle) int {
	worst := 0
	for _, v := range []int{a.Min.X - b.Min.X, a.Min.Y - b.Min.Y, a.Max.X - b.Max.X, a.Max.Y - b.Max.Y} {
		worst = max(worst, v, -v)
	}
	return worst
}

func rectBox(r ui.Rect) image.Rectangle {
	return image.Rect(int(r.X+0.5), int(r.Y+0.5), int(r.X+r.W+0.5), int(r.Y+r.H+0.5))
}

// zoomRoom is the room the dialog keeps for the enlarged cover.
func zoomRoom(h *harness) image.Rectangle {
	h.t.Helper()
	n, ok := h.tt.AccessNamed(zh.DetailCoverOf(h.a.detail.name()))
	if !ok {
		h.t.Fatal("the enlarged cover is missing for assistive technology")
	}
	return rectBox(n.Bounds)
}

func TestCoverZoomGrowsFromPageAndBack(t *testing.T) {
	h, d := coverZoomHarness(t)
	home := shownCover(h)
	if gap := boxGap(home, rectBox(d.heroEl.Bounds())); gap > 1 {
		t.Fatalf("the page's cover is at %v, drawn at %v", d.heroEl.Bounds(), home)
	}
	run := func(what string, from image.Rectangle, grows bool) image.Rectangle {
		prev := from
		for i := range 40 {
			h.tt.Advance(16 * time.Millisecond)
			box := shownCover(h)
			if box.Empty() {
				t.Fatalf("%s: no cover in frame %d", what, i)
			}
			if i == 0 && boxGap(box, from) > 90 {
				t.Errorf("%s: started at %v, away from %v", what, box, from)
			}
			if d := box.Dx() - prev.Dx(); grows && d < -1 || !grows && d > 1 {
				t.Errorf("%s: went back from %v to %v in frame %d", what, prev, box, i)
			}
			prev = box
		}
		return prev
	}
	h.click(zh.DetailZoomCover())
	up := run("opening", home, true)
	if gap := boxGap(up, zoomRoom(h)); gap > 1 {
		t.Errorf("the cover landed at %v, not in its room %v", up, zoomRoom(h))
	}
	if !d.coverAway {
		t.Error("the page still shows its cover under the enlarged one")
	}
	full := zoomTestCover()
	act(func() { d.full = full })()
	h.settle()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(32 * time.Millisecond)
	if d.full != full {
		t.Error("the original was dropped while the cover was still on its way")
	}
	up = shownCover(h)
	if back := run("closing", up, false); boxGap(back, home) > 0 {
		t.Errorf("the cover landed at %v, want %v", back, home)
	}
	if d.full != nil {
		t.Error("the original is still held after closing")
	}
	if d.coverAway || h.tt.FrameRequested() {
		t.Errorf("the transition did not end: away %v, frame requested %v", d.coverAway, h.tt.FrameRequested())
	}
}

func TestCoverZoomReversesFromWhereItIs(t *testing.T) {
	h, d := coverZoomHarness(t)
	home := shownCover(h)
	h.click(zh.DetailZoomCover())
	h.tt.Advance(48 * time.Millisecond)
	mid := shownCover(h)
	if mid.Dx() <= home.Dx()+20 {
		t.Fatalf("the cover has not grown: %v from %v", mid, home)
	}
	h.tt.Key(0, ui.KeyEscape)
	if box := shownCover(h); d.zoom || boxGap(box, mid) > 90 {
		t.Errorf("closing on the way jumped from %v to %v (open %v)", mid, box, d.zoom)
	}
	h.tt.Advance(48 * time.Millisecond)
	mid = shownCover(h)
	h.tt.ClickAt(d.heroEl.Bounds().Center())
	if box := shownCover(h); !d.zoom || boxGap(box, mid) > 90 {
		t.Errorf("reopening on the way jumped from %v to %v (open %v)", mid, box, d.zoom)
	}
	h.settle()
	if box := shownCover(h); boxGap(box, zoomRoom(h)) > 1 {
		t.Errorf("the reopened cover is at %v, not in its room %v", box, zoomRoom(h))
	}
}

func TestCoverZoomKeepsToItsRoom(t *testing.T) {
	h, d := coverZoomHarness(t)
	h.click(zh.DetailZoomCover())
	h.settle()
	check := func(what string) {
		t.Helper()
		h.settle()
		if box := shownCover(h); boxGap(box, zoomRoom(h)) > 1 {
			t.Errorf("%s: the cover is at %v, its room at %v", what, box, zoomRoom(h))
		}
	}
	h.tt.Resize(980, 640)
	check("smaller window")
	act(func() { d.coverNotice = func(locales.Messages) string { return "已复制虚构封面" } })()
	check("notice")
	h.tt.SetDark(true)
	check("dark theme")
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if box, want := shownCover(h), rectBox(d.heroEl.Bounds()); boxGap(box, want) > 1 {
		t.Errorf("after resizing the cover went back to %v, want %v", box, want)
	}
}

func TestCoverZoomReducedMotion(t *testing.T) {
	h, d := coverZoomHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.settle()
	home := shownCover(h)
	h.click(zh.DetailZoomCover())
	h.tt.Frame()
	h.tt.Frame()
	if box := shownCover(h); d.coverAway || boxGap(box, zoomRoom(h)) > 1 {
		t.Errorf("the cover did not open at once: %v, away %v", box, d.coverAway)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Frame()
	if box := shownCover(h); boxGap(box, home) > 0 {
		t.Errorf("the cover did not close at once: %v, want %v", box, home)
	}
}

// A cover partly under the top bar changes places with the picture gradually, as the picture is drawn above the bar.
func TestCoverZoomFromUnderTopBar(t *testing.T) {
	h, d := coverZoomHarness(t)
	d.list.state().ScrollTo(0, 70)
	h.settle()
	before := h.tt.Image()
	h.tt.ClickAt(d.heroEl.Bounds().Center())
	h.settle()
	if !d.zoom || !d.coverAway {
		t.Fatalf("open %v, page's cover hidden %v", d.zoom, d.coverAway)
	}
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	h.tt.Key(0, ui.KeyEscape)
	prev := h.tt.Image()
	r := d.heroEl.Bounds()
	at := image.Pt(int(r.X+r.W/2), int(r.Y)+8)
	for range 40 {
		h.tt.Advance(16 * time.Millisecond)
		img := h.tt.Image()
		if !d.coverAway {
			if gap := colorGap(img.RGBAAt(at.X, at.Y), prev.RGBAAt(at.X, at.Y)); gap > 70 {
				t.Errorf("the covered edge jumped by %d while landing", gap)
			}
		}
		prev = img
	}
	if gap := colorGap(prev.RGBAAt(at.X, at.Y), before.RGBAAt(at.X, at.Y)); gap > 2 {
		t.Errorf("the page did not come back as it was: %d", gap)
	}
}

// Export the way in and back at normal speed. Set SUKIMI_COVER_ZOOM_VIDEO to a directory to enable it; it needs ffmpeg
// and uses fictional data only.
func TestCoverZoomExport(t *testing.T) {
	dir := os.Getenv("SUKIMI_COVER_ZOOM_VIDEO")
	if dir == "" {
		t.Skip("run only when exporting the cover zoom video")
	}
	setForTest(t, &glassShaderOnCPU, true)
	// Shading glass on the CPU is slow, so each theme can be exported by its own process.
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			h := detailHarness(t, 30)
			d := h.a.detail
			h.tt.SetDark(theme == "dark")
			h.tt.Resize(1280, 800)
			h.motionOn()
			untilCoverClear(h)
			act(func() { d.m.image = ui.NewBitmap(makeSeaCoverImage()) })()
			h.settle()
			frames, n := t.TempDir(), 0
			rec := func(dur time.Duration) {
				for range int(dur / (16 * time.Millisecond)) {
					f, err := os.Create(filepath.Join(frames, fmt.Sprintf("%04d.png", n)))
					if err != nil {
						t.Fatal(err)
					}
					if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, h.tt.Image()); err != nil {
						t.Fatal(err)
					}
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					n++
					h.tt.Advance(16 * time.Millisecond)
				}
			}
			h.tt.MoveTo(d.heroEl.Bounds().Center())
			rec(300 * time.Millisecond)
			h.click(zh.DetailZoomCover())
			rec(900 * time.Millisecond)
			h.tt.Key(0, ui.KeyEscape)
			rec(800 * time.Millisecond)
			h.click(zh.DetailZoomCover())
			rec(96 * time.Millisecond)
			h.tt.Key(0, ui.KeyEscape)
			rec(700 * time.Millisecond)
			name := "cover-zoom-" + theme
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", // Each frame is 16 ms.
				"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(dir, name+".mp4"))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg %s: %v: %s", name, err, out)
			}
		})
	}
}

// Opened from the page, the controls must be above the scrim, not dimmed by it.
func TestCoverZoomControlsAboveScrim(t *testing.T) {
	h, _ := coverZoomHarness(t)
	for _, what := range []string{"opened", "reopened on the way back"} {
		h.click(zh.DetailZoomCover())
		h.settle()
		r, ok := h.tt.Find(zh.DetailSaveImage())
		if !ok {
			t.Fatal("the save button is missing")
		}
		img, brightest := h.tt.Image(), uint8(0)
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				c := img.RGBAAt(x, y)
				brightest = max(brightest, min(c.R, c.G, c.B))
			}
		}
		if brightest < 220 {
			t.Errorf("%s: the button's white label shows at %d", what, brightest)
		}
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(48 * time.Millisecond)
	}
}
