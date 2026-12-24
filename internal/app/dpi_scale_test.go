package app

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/egoist/mygo/ui"
)

func TestReaderUpscaleRecalculatesOnDPIScaleChange(t *testing.T) {
	h := readerHarness(t, "ltr", 1, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.useCacheRoot(t.TempDir())

	runner := &stubUpscaleRunner{out: solidImage(64, 96, color.RGBA{R: 50, G: 180, B: 120, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	h.until("Page 1 loaded", func() bool { return h.a.reader.pages[0].image != nil })

	// At 1x scale (viewport ~700 DIP tall), a 1000x1000 page starts as ReasonHighRes (700/1000 <= 1.25).
	// Moving to a 2x display with the same logical DIP size doubles targetH to ~1400 px (1400/1000 > 1.25), requiring AI upscaling.
	bigData := encodeSolidPNG(1000, 1000, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	shown, err := processPage(bigData, h.a.reader.look)
	if err != nil {
		t.Fatal(err)
	}
	p0 := &h.a.reader.pages[0]
	p0.data, p0.image = bigData, shown.bmp
	p0.aspect, p0.width, p0.orig = float32(shown.w)/float32(shown.h), float32(shown.w), shown.orig

	h.a.setEnhance(enhanceAuto)
	h.until("AI upscaling skipped initially at 1x scale", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaleDone && p.upscaleDecision.Reason == upscale.ReasonHighRes && h.a.inflight.Load() == 0
	})
	h.settle()
	// Drain any remaining cover/background callbacks before testing the DPI transition.
	h.take()
	if h.a.reader.pages[0].upscaled != nil {
		t.Fatal("1x viewport should not trigger AI upscaling")
	}

	// Simulate moving the window to a 2x display without changing its logical DIP size.
	h.tt.SetScale(2)
	h.tt.Frame()
	if fns, _ := h.take(); len(fns) == 0 {
		t.Fatalf("SetScale(2)+Frame() did not enqueue an async notification (scale=%v, upscaleView=%+v)", h.a.scale, h.a.reader.upscaleView)
	} else {
		tick()
		for _, fn := range fns {
			fn()
		}
		touch()
	}
	h.tt.Frame()
	h.until("AI upscaling triggered after DPI scale increased to 2x", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaled != nil && p.upscaleDecision.Kind == upscale.DecisionAI && h.a.reader.upscaleView.scale == 2
	})
}

func TestNoteScaleIgnoresInvalidValues(t *testing.T) {
	posts := 0
	a := &app{
		scale: 1,
		post:  func(fn func()) { posts++ },
	}
	for _, bad := range []float32{0, -1, -2.5, float32(math.NaN())} {
		a.noteScale(bad)
		if a.scale != 1 {
			t.Fatalf("noteScale(%v) overwrote scale to %v, want 1", bad, a.scale)
		}
		if posts != 0 {
			t.Fatalf("noteScale(%v) posted %d updates, want 0", bad, posts)
		}
	}
	// Unchanged scale must be a no-op.
	a.noteScale(1)
	if posts != 0 {
		t.Fatalf("noteScale(1) posted %d updates for unchanged scale, want 0", posts)
	}
	// Valid scale change updates a.scale and posts asynchronously.
	a.noteScale(2)
	if a.scale != 2 || posts != 1 {
		t.Fatalf("noteScale(2): scale=%v posts=%d, want scale=2 posts=1", a.scale, posts)
	}
}

func TestCoverUpgradesFromDiskCacheOnDPIScaleIncrease(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.useCacheRoot(t.TempDir())
	hiRes := encodeSolidPNG(600, 900, color.RGBA{R: 90, G: 130, B: 210, A: 255})
	h.fake.SetCoverImage(func(int) []byte { return hiRes })

	// Establish 1x scale before loading library covers so initial decode targets 256 px.
	h.tt.SetScale(1)
	h.connect()
	h.until("library covers loaded at 1x", h.coversLoaded)

	m := h.a.mangaByID(1)
	if m == nil || m.image == nil {
		t.Fatal("manga 1 cover did not load")
	}
	oldBmp := m.image
	w1, _ := oldBmp.Size()
	if w1 != coverThumbW {
		t.Fatalf("1x cover width = %d, want %d", w1, coverThumbW)
	}
	requestsBefore := h.fake.ImageRequests()

	// Move window to 2x display: cover should upgrade to 512 px from disk cache with zero extra network requests.
	h.tt.SetScale(2)
	h.tt.Frame()
	h.until("library cover upgraded to 2x width", func() bool {
		cur := h.a.mangaByID(1)
		if cur == nil || cur.image == nil {
			return false
		}
		w, _ := cur.image.Size()
		return w == 2*coverThumbW
	})
	if got := h.fake.ImageRequests(); got != requestsBefore {
		t.Fatalf("2x cover upgrade made %d extra server requests, want 0 (should reuse disk cache)", got-requestsBefore)
	}
	bmp2x := h.a.mangaByID(1).image

	// Moving back to 1x display must keep the 2x bitmap and avoid downgrade thrashing.
	h.tt.SetScale(1)
	h.tt.Frame()
	h.settle()
	if cur := h.a.mangaByID(1); cur.image != bmp2x {
		t.Fatal("moving back to 1x replaced the 2x cover bitmap")
	}
	if got := h.fake.ImageRequests(); got != requestsBefore {
		t.Fatalf("moving back to 1x made %d extra server requests, want 0", got-requestsBefore)
	}
}

func TestWantCoverUpgradePreservesBitmapAndSkipsInFlightOrDowngrade(t *testing.T) {
	jobs := make(chan coverJob, 4)
	a := &app{
		scale:     1,
		coverJobs: jobs,
	}
	m := &manga{id: 1, path: thumb1, coverDisk: true, coverStamp: "0"}

	// Initial 1x request -> 256 px.
	a.wantCover(m)
	if len(jobs) != 1 {
		t.Fatalf("initial wantCover queued %d jobs, want 1", len(jobs))
	}
	j1 := <-jobs
	if j1.maxW != coverThumbW {
		t.Fatalf("initial job maxW = %d, want %d", j1.maxW, coverThumbW)
	}

	// Scale jumps to 2x while 1x decode is still in flight -> must not queue a duplicate concurrent job.
	a.scale = 2
	a.wantCover(m)
	if len(jobs) != 0 {
		t.Fatalf("wantCover while in flight queued %d jobs, want 0", len(jobs))
	}

	// Simulate 1x decode landing on the UI thread.
	bmp1x := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, coverThumbW, coverThumbW)))
	m.coverPending = max(0, m.coverPending-1)
	a.replaceCover(m, bmp1x, 4*coverThumbW*coverThumbW)

	// Now 2x wantCover must queue a 512 px upgrade while retaining bmp1x to prevent a white flash.
	a.wantCover(m)
	if len(jobs) != 1 {
		t.Fatalf("upgrade wantCover queued %d jobs, want 1", len(jobs))
	}
	j2 := <-jobs
	if j2.maxW != 2*coverThumbW {
		t.Fatalf("upgrade job maxW = %d, want %d", j2.maxW, 2*coverThumbW)
	}
	if m.image != bmp1x {
		t.Fatal("old bitmap was cleared while upgrading cover; should stay visible to avoid flash")
	}

	// Simulate 2x decode landing.
	bmp2x := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2*coverThumbW, 2*coverThumbW)))
	m.coverPending = max(0, m.coverPending-1)
	a.replaceCover(m, bmp2x, 4*2*coverThumbW*2*coverThumbW)

	// Dropping back to 1x must not queue a downgrade decode.
	a.scale = 1
	a.wantCover(m)
	if len(jobs) != 0 {
		t.Fatalf("downgrade wantCover queued %d jobs, want 0", len(jobs))
	}
}
