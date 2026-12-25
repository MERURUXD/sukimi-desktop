package app

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The list has no visible rows until its first layout, and a page that stays shorter than the window never scrolls
// to report them, so Back must not wait for either.
func TestSourceBackStaysWhileLoading(t *testing.T) {
	for _, c := range []struct {
		name string
		fail bool
	}{{"loading", false}, {"failed", true}} {
		t.Run(c.name, func(t *testing.T) {
			h := browseHarness(t)
			h.settle()
			if c.fail {
				h.fake.FailDownload("FetchSourceManga", 1)
			} else {
				defer h.fake.Hold("FetchSourceManga")()
			}
			h.click(zh.BrowseOpenSource("青空漫画"))
			if c.fail {
				h.until("failure", func() bool { return h.a.browse.open.err != nil })
			}
			h.tt.Frame()
			h.tt.Frame()
			back, ok := h.tt.AccessNamed(zh.BrowseSourceBack())
			if !ok || back.Bounds.W == 0 {
				t.Fatal("Back is missing from the source page")
			}
			h.tt.ClickAt(back.Bounds.Center())
			h.tt.Frame()
			if h.a.browse.open != nil {
				t.Fatal("Back did not return to Browse")
			}
		})
	}
}

// zoomHarness shows Browse with one source pinned, with motion on.
func zoomHarness(t *testing.T) (*harness, *pinRow) {
	t.Helper()
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	r := pinnedRow(h, "竹林书屋")
	h.motionOn()
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	h.settle()
	return h, r
}

func (h *harness) openPinned() *sourcePage {
	h.t.Helper()
	h.click(zh.BrowseViewAllIn("竹林书屋"))
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	if h.a.zoom == nil {
		h.t.Fatal("opening the pinned source did not start the transition")
	}
	return h.a.browse.open
}

// checkZoomLands runs the transition out and checks that handing over to the page changes nothing where the parts landed.
func checkZoomLands(t *testing.T, h *harness, covers int) {
	t.Helper()
	z := h.a.zoom
	if len(z.covers) != covers {
		t.Fatalf("%d covers took part, want %d", len(z.covers), covers)
	}
	var last *image.RGBA
	for range 60 {
		if testerNow(h.tt).Sub(z.start) >= flightDuration-64*time.Millisecond {
			last = h.tt.Image()
		}
		h.tt.Advance(16 * time.Millisecond)
		if h.a.zoom == nil {
			break
		}
	}
	if h.a.zoom != nil || last == nil {
		t.Fatal("the transition did not end")
	}
	img := h.tt.Image()
	parts := []ui.Rect{z.name.to.r}
	for _, cv := range z.covers {
		parts = append(parts, cv.to.r)
	}
	for i, r := range parts {
		if r.W == 0 {
			t.Fatalf("part %d has no destination", i)
		}
		worst := 0
		for y := int(r.Y) - 2; y < int(r.Y+r.H)+2; y++ {
			for x := int(r.X) - 2; x < int(r.X+r.W)+2; x++ {
				if image.Pt(x, y).In(img.Rect) {
					worst = max(worst, colorGap(img.RGBAAt(x, y), last.RGBAAt(x, y)))
				}
			}
		}
		if worst > 8 {
			t.Errorf("part %d jumped on landing: maximum color difference %d", i, worst)
		}
	}
}

func TestSourceZoomInAndOut(t *testing.T) {
	heavyTest(t)
	h, r := zoomHarness(t)
	defer h.fake.Hold("FetchSourceManga")()
	p := h.openPinned()
	if len(p.items) != len(r.items) || p.page != 1 || p.more != r.more || p.loading {
		t.Fatalf("the page did not start from the pinned row: %d titles, page %d, loading %v", len(p.items), p.page, p.loading)
	}
	if waiting, _ := h.fake.Held("FetchSourceManga"); waiting != 0 {
		t.Error("the page fetched its first page again")
	}
	// Every cover showing in the strip flies, also those that move to the second row.
	shown := int((testerW-pageLeft-1)/(stripTileW+stripTileGap)) + 1
	if shown <= p.cols {
		t.Fatalf("the strip shows %d covers for %d columns, so none changes rows", shown, p.cols)
	}
	checkZoomLands(t, h, shown)
	h.tt.Key(backMods, backKey)
	if h.a.zoom == nil || h.a.zoom.enter {
		t.Fatal("going back did not start the transition")
	}
	checkZoomLands(t, h, shown)
}

// Cards whose covers do not fly come in from below, one row after another.
func TestSourceZoomRowsRiseInTurn(t *testing.T) {
	h, _ := zoomHarness(t)
	h.tt.Resize(testerW, 1400)
	h.settle()
	p := h.openPinned()
	y := func(row int) float32 {
		t.Helper()
		// The last column of the second row and on: the first ones hold covers that fly.
		card, ok := h.tt.AccessNamed(zh.BrowseCardOpenLabel(p.items[(row+1)*p.cols-1].title))
		if !ok {
			t.Fatalf("row %d is not shown", row)
		}
		return card.Bounds.Y
	}
	h.tt.Advance(260 * time.Millisecond)
	h.tt.Frame()
	mid := []float32{y(0), y(1), y(2)}
	h.tt.Advance(time.Second)
	h.tt.Frame()
	off := []float32{mid[0] - y(0), mid[1] - y(1), mid[2] - y(2)}
	if off[0] != 0 || off[1] <= 0 || off[2] <= off[1] || off[2] > zoomRowRise {
		t.Errorf("offsets of the first rows midway: %v", off)
	}
}

// Sources without a strip have only their name to carry.
func TestSourceZoomFromListRow(t *testing.T) {
	heavyTest(t)
	h, _ := zoomHarness(t)
	defer h.fake.Hold("FetchSourceManga")()
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	checkZoomLands(t, h, 0)
	h.tt.Key(backMods, backKey)
	checkZoomLands(t, h, 0)
}

// Scrolled down, the header and the top row are gone, so only the name in the floating bar goes back.
func TestSourceZoomBackFromFloatingBar(t *testing.T) {
	heavyTest(t)
	h, _ := zoomHarness(t)
	p := h.openPinned()
	h.tt.Advance(time.Second)
	h.until("more rows", func() bool {
		p.list.ScrollToEnd()
		return !p.more && !p.loading
	})
	h.settle()
	if !p.bar.stuck(&p.list) {
		t.Fatal("the floating bar is not shown")
	}
	h.tt.Key(backMods, backKey)
	z := h.a.zoom
	if z == nil || z.name.from.fontSize != fontBody || z.name.from.r.Y < 0 || z.name.from.r.Y > barH+edge {
		t.Fatalf("the name did not leave from the floating bar: %+v", z)
	}
	checkZoomLands(t, h, 0)
}

func TestSourceZoomTurnsBackMidway(t *testing.T) {
	h, _ := zoomHarness(t)
	h.openPinned()
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Frame()
	name, cover := h.a.zoom.name.cur, h.a.zoom.covers[1].cur
	h.tt.Key(backMods, backKey)
	z := h.a.zoom
	if z == nil || z.enter {
		t.Fatal("turning back did not reverse the transition")
	}
	if z.name.from.r.W == 0 || absFloat32(z.name.from.r.Y-name.r.Y) > 40 || absFloat32(z.covers[1].from.r.W-cover.r.W) > 20 {
		t.Errorf("turning back jumped: name %+v to %+v, cover %+v to %+v", name, z.name.from, cover, z.covers[1].from)
	}
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if h.a.zoom != nil {
		t.Error("the reversed transition did not end")
	}
}

func TestSourceZoomEndsWithDetail(t *testing.T) {
	h, _ := zoomHarness(t)
	p := h.openPinned()
	h.tt.Advance(100 * time.Millisecond)
	h.click(zh.BrowseCardOpenLabel(p.items[0].title))
	h.tt.Frame()
	if h.a.shownDetail() == nil || h.a.zoom != nil {
		t.Fatalf("the transition outlived its page: details=%v", h.a.shownDetail() != nil)
	}
}

func TestSourceZoomReducedMotion(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	pinnedRow(h, "竹林书屋")
	h.click(zh.BrowseViewAllIn("竹林书屋"))
	if h.a.zoom != nil || h.a.browse.open == nil {
		t.Fatal("reduced motion should open the page without the transition")
	}
}

// Once the destination page lays out, advancing sourceZoom frames must composite via LivePose/LiveOpacity
// without triggering per-frame layout (Arranged) or restyle (Restyled) on the flying covers and title.
func TestSourceZoomNoPerFrameRelayout(t *testing.T) {
	h, _ := zoomHarness(t)
	defer h.fake.Hold("FetchSourceManga")()
	h.openPinned()
	// Let the destination page mount and lock cover/name baselines.
	h.tt.Advance(16 * time.Millisecond)
	if h.a.zoom == nil || len(h.a.zoom.covers) == 0 {
		t.Fatal("sourceZoom is not active with flying covers")
	}
	// Before zoomRowDelay (160ms), only sourceZoom is animating: both Arranged and Restyled must stay 0.
	before := h.tt.Stats()
	for range 3 {
		h.tt.Advance(16 * time.Millisecond)
	}
	mid := h.tt.Stats()
	if d := mid.Arranged - before.Arranged; d != 0 {
		t.Errorf("sourceZoom triggered %d Arranged nodes over 3 animation frames, want 0", d)
	}
	if d := mid.Restyled - before.Restyled; d != 0 {
		t.Errorf("sourceZoom triggered %d Restyled nodes over 3 animation frames, want 0", d)
	}
	// Continuing through the rest of the flight must still trigger 0 Arranged nodes.
	for range 6 {
		h.tt.Advance(16 * time.Millisecond)
	}
	after := h.tt.Stats()
	if d := after.Arranged - before.Arranged; d != 0 {
		t.Errorf("sourceZoom triggered %d Arranged nodes over 9 animation frames, want 0", d)
	}
}

func TestSourceZoomPoseHelpers(t *testing.T) {
	// Zero-size baseline must not divide by zero.
	if p := zoomCoverPose(ui.Rect{X: 10, Y: 20, W: 80, H: 120}, ui.Rect{}); p != (style.Transform{}) {
		t.Errorf("zero base pose = %+v, want zero", p)
	}
	// Landed rect matching baseline returns identity.
	base := ui.Rect{X: 100, Y: 200, W: 160, H: 240}
	if p := zoomCoverPose(base, base); p != (style.Transform{}) {
		t.Errorf("identity cover pose = %+v, want zero", p)
	}
	// Translated + scaled rect computes exact offset and scale.
	cur := ui.Rect{X: 120, Y: 180, W: 80, H: 120}
	if p := zoomCoverPose(cur, base); p.X != 20 || p.Y != -20 || p.ScaleX != 0.5 || p.ScaleY != 0.5 {
		t.Errorf("cover pose = %+v, want X=20 Y=-20 ScaleX=0.5 ScaleY=0.5", p)
	}
	// Name base locks upper-bound width and target weight; zero fontSize falls back safely.
	from := zoomText{r: ui.Rect{X: 10, Y: 20, W: 100, H: 24}, fontSize: 16, weight: 500}
	end := zoomText{r: ui.Rect{X: 40, Y: 60, W: 150, H: 36}, fontSize: 28, weight: 700}
	nb := zoomNameBaseFor(from, end)
	if nb.weight != 700 || nb.w <= end.r.W {
		t.Errorf("name base = %+v, want weight=700 and w > %v", nb, end.r.W)
	}
	if p := zoomNamePose(end, nb); p != (style.Transform{}) {
		t.Errorf("identity name pose = %+v, want zero", p)
	}
	if p := zoomNamePose(zoomText{r: ui.Rect{X: 40, Y: 60}}, zoomNameBase{x: 40, y: 60}); p != (style.Transform{}) {
		t.Errorf("zero fontSize name pose = %+v, want zero", p)
	}
}

// Only a fresh first page of the same listing may stand in for a fetch.
func TestSourcePageReusesOnlyMatchingPinnedRow(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	r := pinnedRow(h, "竹林书屋")
	var src source
	for _, s := range h.a.browse.sources {
		if s.name == "竹林书屋" {
			src = s
		}
	}
	defer h.fake.Hold("FetchSourceManga")()
	open := func(kind backend.Listing) *sourcePage {
		h.post(act(func() { h.a.openSource(src, kind) }))
		h.drain("open", func() bool { return h.a.browse.open != nil && h.a.browse.open.kind() == kind })
		return h.a.browse.open
	}
	if p := open(backend.Popular); !p.loading || len(p.items) != 0 {
		t.Error("Popular opened with the titles of Latest")
	}
	if p := open(backend.Latest); p.loading || len(p.items) != len(r.items) {
		t.Error("Latest did not reuse the pinned row")
	}
	r.at = time.Now().Add(-pinRowStale - time.Minute)
	if p := open(backend.Latest); !p.loading || len(p.items) != 0 {
		t.Error("a stale pinned row stood in for a fetch")
	}
}

// SUKIMI_SOURCE_VIDEO names a directory to record opening sources from a pinned strip and from the list, and going back.
// Point SUKIMI_DEMO_DATA at the demo assets for real covers.
func TestSourceZoomVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_SOURCE_VIDEO")
	if dir == "" {
		t.Skip("set SUKIMI_SOURCE_VIDEO to record the source page videos")
	}
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			if err := useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")); err != nil {
				t.Skip("demo assets are unavailable:", err)
			}
			h.tt.Resize(1280, 800)
			h.tt.SetDark(dark)
			h.connect()
			h.until("library", func() bool { return h.a.libraryLoaded })
			h.click(zh.NavBrowse())
			h.until("source", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
			h.click(zh.BrowsePinSource("竹林书屋"))
			pinnedRow(h, "竹林书屋")
			h.motionOn()
			away := ui.Point{X: 1279, Y: 799}
			h.tt.MoveTo(away)
			h.settle()

			frames := filepath.Join(t.TempDir(), "frames")
			if err := os.MkdirAll(frames, 0o755); err != nil {
				t.Fatal(err)
			}
			const fps = 60
			n := 0
			record := func(d time.Duration) {
				for range int(d * fps / time.Second) {
					f, err := os.Create(filepath.Join(frames, fmt.Sprintf("%04d.png", n)))
					if err != nil {
						t.Fatal(err)
					}
					if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, h.tt.Image()); err != nil {
						t.Fatal(err)
					}
					f.Close()
					n++
					h.drain("frame", func() bool { return true })
					h.tt.Advance(time.Second / fps)
				}
			}
			record(500 * time.Millisecond)
			for _, open := range []string{zh.BrowseViewAllIn("竹林书屋"), zh.BrowseOpenSource("青空漫画")} {
				h.click(open)
				h.tt.MoveTo(away)
				record(900 * time.Millisecond)
				h.click(zh.BrowseSourceBack())
				h.tt.MoveTo(away)
				record(900 * time.Millisecond)
			}
			// Turn back halfway in.
			h.click(zh.BrowseViewAllIn("竹林书屋"))
			h.tt.MoveTo(away)
			record(150 * time.Millisecond)
			h.tt.Key(backMods, backKey)
			record(800 * time.Millisecond)
			out := filepath.Join(dir, "source-zoom-"+name+".mp4")
			cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprint(fps),
				"-i", filepath.Join(frames, "%04d.png"), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-crf", "18", out)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v: %s", err, b)
			}
		})
	}
}
