package app

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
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

func seedOfflineCoverStore(t *testing.T, root string, hiRes []byte) *offline.Store {
	t.Helper()
	st, err := offline.Open(root, suwayomiAccount("https://offline-dpi.example"), "https://offline-dpi.example")
	if err != nil {
		t.Fatalf("offline.Open: %v", err)
	}
	meta := offline.Manga{
		ID:     1,
		Title:  "虚构离线清晰度作品",
		Author: "虚构作者",
		Chapters: []offline.Chapter{
			{ID: 101, Order: 1, Name: "第 1 话", Pages: 1, SavedAt: 1700000001},
		},
	}
	if err := st.PutManga(meta, 1700000001); err != nil {
		t.Fatalf("PutManga: %v", err)
	}
	if err := st.SaveCover(1, hiRes); err != nil {
		t.Fatalf("SaveCover: %v", err)
	}
	return st
}

func TestOfflineCoverUpgradesOnDPIScaleChange(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	hiRes := encodeSolidPNG(600, 900, color.RGBA{R: 70, G: 140, B: 220, A: 255})
	st := seedOfflineCoverStore(t, h.a.offlineRoot, hiRes)

	h.tt.SetScale(1)
	h.tt.Frame()
	act(func() { h.a.showOffline(st, nil) })()
	h.tt.Frame()

	h.until("offline cover loaded at 1x", func() bool {
		return h.a.off != nil && len(h.a.off.shelf) == 1 && h.a.off.shelf[0].m.image != nil
	})
	m := h.a.off.shelf[0].m
	bmp1x := m.image
	w1, h1 := bmp1x.Size()
	if w1 != coverThumbW || h1 != 384 {
		t.Fatalf("1x offline cover size = %dx%d, want %dx384 (scale=%v)", w1, h1, coverThumbW, h.a.scale)
	}

	// Move window to 2x display while staying on screenOffline.
	h.tt.SetScale(2)
	h.tt.Frame()
	if m.image == nil {
		t.Fatal("offline cover bitmap was cleared during 2x upgrade; should remain visible to avoid flash")
	}
	h.until("offline cover upgraded to 2x", func() bool {
		if m.image == nil {
			t.Error("offline cover bitmap became nil while upgrading")
			return true
		}
		w, _ := m.image.Size()
		return h.a.scale == 2 && w == 2*coverThumbW
	})
	bmp2x := m.image
	w2, h2 := bmp2x.Size()
	if w2 != 2*coverThumbW || h2 != 768 {
		t.Fatalf("2x offline cover size = %dx%d, want %dx768 (scale=%v)", w2, h2, 2*coverThumbW, h.a.scale)
	}

	// Move back to 1x display: must retain the 2x bitmap without downgrading.
	h.tt.SetScale(1)
	h.tt.Frame()
	h.settle()
	if h.a.scale != 1 {
		t.Fatalf("scale after moving back to 1x = %v, want 1", h.a.scale)
	}
	if m.image != bmp2x {
		t.Fatal("moving back to 1x replaced the 2x offline cover bitmap")
	}
}

func TestOfflineCoverColdStartAt2x(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	hiRes := encodeSolidPNG(600, 900, color.RGBA{R: 110, G: 180, B: 130, A: 255})
	st := seedOfflineCoverStore(t, h.a.offlineRoot, hiRes)

	// Simulate cold start on a 2x display: first frame reports scale=2 before entering screenOffline.
	h.a.scale = 0
	h.tt.SetScale(2)
	h.tt.Frame()
	if h.a.scale != 2 {
		t.Fatalf("cold-start first frame scale = %v, want 2", h.a.scale)
	}

	act(func() { h.a.showOffline(st, nil) })()
	h.tt.Frame()

	h.until("offline cover loaded at 2x on cold start", func() bool {
		return h.a.off != nil && len(h.a.off.shelf) == 1 && h.a.off.shelf[0].m.image != nil
	})
	m := h.a.off.shelf[0].m
	w, hPx := m.image.Size()
	if w != 2*coverThumbW || hPx != 768 {
		t.Fatalf("cold-start 2x offline cover size = %dx%d, want %dx768 (coverPx=%d)", w, hPx, 2*coverThumbW, m.coverPx)
	}
}

func TestBookmarkThumbUpgradesFromLocalMediaOnDPIScaleIncrease(t *testing.T) {
	hiRes := encodeSolidPNG(600, 900, color.RGBA{R: 190, G: 95, B: 85, A: 255})
	var pagesCalls, fetchCalls atomic.Int32
	conn := newFakeBookmarkConn()
	conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
		pagesCalls.Add(1)
		return makeSyntheticChapterPages(ch, 4), nil
	}
	conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
		fetchCalls.Add(1)
		return hiRes, nil
	}

	rig := newGalleryTestRig(t, conn)
	rig.a.scale = 1
	d := makeThumbDetail(701, 7011)
	bm := detailPageMark{manga: d, chID: 7011, page: 0, chPages: 4, chName: "Ch 7011"}

	if bmp, loading := rig.a.bookmarkThumb(bm); bmp != nil || !loading {
		t.Fatalf("initial bookmarkThumb = (%v, %v), want (nil, true)", bmp, loading)
	}
	rig.waitUntil("1x bookmark thumb loaded", func() bool {
		bmp, loading := rig.a.bookmarkThumb(bm)
		return bmp != nil && !loading
	})
	bmp1x, _ := rig.a.bookmarkThumb(bm)
	w1, h1 := bmp1x.Size()
	if w1 != bmThumbBaseW || h1 != 330 {
		t.Fatalf("1x bookmark thumb size = %dx%d, want %dx330", w1, h1, bmThumbBaseW)
	}
	pagesBefore := pagesCalls.Load()
	fetchBefore := fetchCalls.Load()

	// Increase scale to 2x: should keep returning bmp1x while upgrading from local bookmarkmedia.
	rig.a.scale = 2
	bmpDuring, loadingDuring := rig.a.bookmarkThumb(bm)
	if bmpDuring != bmp1x {
		t.Fatal("old bookmark thumb bitmap was not preserved while upgrading")
	}
	if !loadingDuring {
		t.Fatal("bookmarkThumb did not start an upgrade load when scale increased to 2x")
	}
	rig.waitUntil("2x bookmark thumb upgraded", func() bool {
		bmp, loading := rig.a.bookmarkThumb(bm)
		if bmp == nil || loading {
			return false
		}
		w, _ := bmp.Size()
		return w == 2*bmThumbBaseW
	})
	bmp2x, loadingAfter := rig.a.bookmarkThumb(bm)
	if loadingAfter {
		t.Fatal("bookmarkThumb still loading after 2x upgrade settled")
	}
	w2, h2 := bmp2x.Size()
	if w2 != 2*bmThumbBaseW || h2 != 660 {
		t.Fatalf("2x bookmark thumb size = %dx%d, want %dx660", w2, h2, 2*bmThumbBaseW)
	}
	if got := pagesCalls.Load(); got != pagesBefore {
		t.Fatalf("2x upgrade made %d extra ChapterPages requests, want 0", got-pagesBefore)
	}
	if got := fetchCalls.Load(); got != fetchBefore {
		t.Fatalf("2x upgrade made %d extra Fetch requests, want 0", got-fetchBefore)
	}

	// Dropping scale back to 1x must keep the 2x bitmap without downgrading.
	rig.a.scale = 1
	bmpBack, loadingBack := rig.a.bookmarkThumb(bm)
	if bmpBack != bmp2x || loadingBack {
		t.Fatalf("downgrade to 1x returned (%v, %v), want (bmp2x, false)", bmpBack, loadingBack)
	}
}

func TestBookmarkThumbUpgradeEdgeCases(t *testing.T) {
	t.Run("ensureBookmarkOriginalSaved entry upgrades at 2x", func(t *testing.T) {
		hiRes := encodeSolidPNG(600, 900, color.RGBA{R: 60, G: 160, B: 190, A: 255})
		var fetchCalls atomic.Int32
		conn := newFakeBookmarkConn()
		conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
			return makeSyntheticChapterPages(ch, 4), nil
		}
		conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
			fetchCalls.Add(1)
			return hiRes, nil
		}

		rig := newGalleryTestRig(t, conn)
		rig.a.scale = 1
		d := makeThumbDetail(702, 7021)
		bm := detailPageMark{manga: d, chID: 7021, page: 0, chPages: 4, chName: "Ch 7021"}

		rig.a.ensureBookmarkOriginalSaved(d, 7021, 0)
		rig.waitUntil("ensureBookmarkOriginalSaved 1x thumb ready", func() bool {
			bmp, loading := rig.a.bookmarkThumb(bm)
			return bmp != nil && !loading
		})
		bmp1x, _ := rig.a.bookmarkThumb(bm)
		if w, _ := bmp1x.Size(); w != bmThumbBaseW {
			t.Fatalf("1x saved thumb width = %d, want %d", w, bmThumbBaseW)
		}
		fetchBefore := fetchCalls.Load()

		rig.a.scale = 2
		bmpDuring, loadingDuring := rig.a.bookmarkThumb(bm)
		if bmpDuring != bmp1x || !loadingDuring {
			t.Fatalf("2x upgrade start = (%v, %v), want (bmp1x, true)", bmpDuring, loadingDuring)
		}
		rig.waitUntil("2x saved thumb upgraded", func() bool {
			bmp, loading := rig.a.bookmarkThumb(bm)
			if bmp == nil || loading {
				return false
			}
			w, _ := bmp.Size()
			return w == 2*bmThumbBaseW
		})
		if got := fetchCalls.Load(); got != fetchBefore {
			t.Fatalf("2x upgrade of saved entry made %d extra Fetch requests, want 0", got-fetchBefore)
		}
	})

	t.Run("in-flight load does not enqueue duplicate job on scale increase", func(t *testing.T) {
		hiRes := encodeSolidPNG(600, 900, color.RGBA{R: 130, G: 110, B: 200, A: 255})
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		t.Cleanup(func() {
			select {
			case <-release:
			default:
				close(release)
			}
		})

		conn := newFakeBookmarkConn()
		conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
			return makeSyntheticChapterPages(ch, 4), nil
		}
		conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
				return hiRes, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		rig := newGalleryTestRig(t, conn)
		rig.a.scale = 1
		d := makeThumbDetail(703, 7031)
		bm := detailPageMark{manga: d, chID: 7031, page: 0, chPages: 4, chName: "Ch 7031"}

		rig.a.bookmarkThumb(bm)
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for in-flight bookmark fetch to start")
		}

		// Scale jumps to 2x while 1x load is still in flight: must not enqueue a duplicate job.
		rig.a.scale = 2
		if bmp, loading := rig.a.bookmarkThumb(bm); bmp != nil || !loading {
			t.Fatalf("in-flight bookmarkThumb at 2x = (%v, %v), want (nil, true)", bmp, loading)
		}
		if got := len(rig.a.bmThumbs.queue); got != 0 {
			t.Fatalf("in-flight scale jump queued %d duplicate jobs, want 0", got)
		}
		if got := rig.a.bmThumbs.inFlight; got != 1 {
			t.Fatalf("inFlight = %d, want 1", got)
		}

		// Finish the 1x load; subsequent call at 2x should now upgrade cleanly.
		close(release)
		rig.waitUntil("1x load settled", func() bool {
			c := rig.a.bmThumbs
			return c != nil && c.inFlight == 0 && len(c.queue) == 0
		})
		bmpDuring, loadingDuring := rig.a.bookmarkThumb(bm)
		if bmpDuring == nil || !loadingDuring {
			t.Fatalf("post-1x bookmarkThumb at 2x = (%v, %v), want (non-nil, true)", bmpDuring, loadingDuring)
		}
		rig.waitUntil("2x upgrade settled", func() bool {
			bmp, loading := rig.a.bookmarkThumb(bm)
			if bmp == nil || loading {
				return false
			}
			w, _ := bmp.Size()
			return w == 2*bmThumbBaseW
		})
	})

	t.Run("upgrade failure retains old bitmap without retry loop", func(t *testing.T) {
		hiRes := encodeSolidPNG(600, 900, color.RGBA{R: 210, G: 150, B: 60, A: 255})
		var failFetch atomic.Bool
		var fetchCalls atomic.Int32
		conn := newFakeBookmarkConn()
		conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
			return makeSyntheticChapterPages(ch, 4), nil
		}
		conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
			fetchCalls.Add(1)
			if failFetch.Load() {
				return nil, errors.New("synthetic fetch failure")
			}
			return hiRes, nil
		}

		rig := newGalleryTestRig(t, conn)
		rig.a.scale = 1
		d := makeThumbDetail(704, 7041)
		bm := detailPageMark{manga: d, chID: 7041, page: 0, chPages: 4, chName: "Ch 7041"}
		key := bookmarkmedia.Key{MangaID: 704, ChapterID: 7041, Page: 0}

		rig.a.bookmarkThumb(bm)
		rig.waitUntil("1x thumb loaded", func() bool {
			bmp, loading := rig.a.bookmarkThumb(bm)
			return bmp != nil && !loading
		})
		bmp1x, _ := rig.a.bookmarkThumb(bm)

		// Remove local original and fail server fetch so the 2x upgrade decode fails.
		st, err := rig.a.bookmarkMediaStore()
		if err != nil {
			t.Fatalf("bookmarkMediaStore: %v", err)
		}
		if _, err := st.Delete(key); err != nil {
			t.Fatalf("st.Delete: %v", err)
		}
		failFetch.Store(true)

		rig.a.scale = 2
		bmpDuring, loadingDuring := rig.a.bookmarkThumb(bm)
		if bmpDuring != bmp1x || !loadingDuring {
			t.Fatalf("upgrade attempt = (%v, %v), want (bmp1x, true)", bmpDuring, loadingDuring)
		}
		rig.waitUntil("failed upgrade settled", func() bool {
			c := rig.a.bmThumbs
			return c != nil && c.inFlight == 0 && len(c.queue) == 0
		})

		e := rig.a.bmThumbs.entries[key]
		if e == nil || e.bmp != bmp1x {
			t.Fatalf("failed upgrade did not preserve old bitmap: entry=%+v", e)
		}
		if e.failed {
			t.Fatal("failed upgrade marked entry.failed = true")
		}
		if _, inFailed := rig.a.bmThumbs.failed[key]; inFailed {
			t.Fatal("failed upgrade added key to cache.failed")
		}

		// Calling bookmarkThumb again at the same 2x scale must not re-enqueue a retry loop.
		fetchAfterFail := fetchCalls.Load()
		bmpAfter, loadingAfter := rig.a.bookmarkThumb(bm)
		if bmpAfter != bmp1x || loadingAfter {
			t.Fatalf("post-failure bookmarkThumb = (%v, %v), want (bmp1x, false)", bmpAfter, loadingAfter)
		}
		if len(rig.a.bmThumbs.queue) != 0 || rig.a.bmThumbs.inFlight != 0 {
			t.Fatalf("post-failure bookmarkThumb enqueued retry: queue=%d inFlight=%d", len(rig.a.bmThumbs.queue), rig.a.bmThumbs.inFlight)
		}
		if got := fetchCalls.Load(); got != fetchAfterFail {
			t.Fatalf("post-failure bookmarkThumb triggered %d extra fetches, want 0", got-fetchAfterFail)
		}
	})
}

func TestBookmarkSpreadUpgradesOnDPIScaleIncrease(t *testing.T) {
	conn := newFakeBookmarkConn()
	rig := newGalleryTestRig(t, conn)
	rig.a.cfg.ReaderStitch = true
	rig.a.cfg.Reading = "rtl"
	rig.a.scale = 1
	rig.a.section = sectionHistory
	rig.a.history = &history{}
	rig.a.history.marks.on = true
	rig.a.bookmarkGallery = &bookmarkGallery{}

	st, err := rig.a.bookmarkMediaStore()
	if err != nil {
		t.Fatalf("bookmarkMediaStore: %v", err)
	}
	mates, err := rig.a.bookmarkMateStore()
	if err != nil {
		t.Fatalf("bookmarkMateStore: %v", err)
	}

	first, second := syntheticSplitSpreadPNG(t, 600, 860, 0, 0, true)
	alonePNG := syntheticDistinctPagePNG(t, 600, 860, 3)

	spreadKey := bookmarkmedia.Key{MangaID: 710, ChapterID: 7101, Page: 7}
	mateKey := bookmarkmedia.Key{MangaID: 710, ChapterID: 7101, Page: 8}
	aloneKey := bookmarkmedia.Key{MangaID: 710, ChapterID: 7101, Page: 2}
	meta := bookmarkmedia.Meta{WorkID: 710, SourceID: "src-dpi"}

	if _, _, err := st.Save(spreadKey, meta, first); err != nil {
		t.Fatalf("save spread original: %v", err)
	}
	if _, _, err := mates.Save(mateKey, meta, second); err != nil {
		t.Fatalf("save spread mate: %v", err)
	}
	if _, _, err := st.Save(aloneKey, meta, alonePNG); err != nil {
		t.Fatalf("save alone original: %v", err)
	}

	spreadItem := BookmarkGalleryItem{Key: spreadKey, MangaID: 710, WorkID: 710, SourceID: "src-dpi", Page: 7}
	aloneItem := BookmarkGalleryItem{Key: aloneKey, MangaID: 710, WorkID: 710, SourceID: "src-dpi", Page: 2}

	if sp := rig.a.bookmarkSpreadOf(spreadItem); sp == nil {
		t.Fatal("initial bookmarkSpreadOf(spreadItem) returned nil")
	}
	if al := rig.a.bookmarkSpreadOf(aloneItem); al == nil {
		t.Fatal("initial bookmarkSpreadOf(aloneItem) returned nil")
	}
	rig.waitUntil("1x spread and standalone probes settled", func() bool {
		sp := rig.a.bookmarkGallery.spreads[spreadKey]
		al := rig.a.bookmarkGallery.spreads[aloneKey]
		return sp != nil && sp.checked && sp.cancel == nil && al != nil && al.checked && al.cancel == nil
	})

	sp := rig.a.bookmarkGallery.spreads[spreadKey]
	if sp.bmp == nil {
		t.Fatalf("1x spread probe finished with sp.bmp == nil (paired=%v)", rig.a.bookmarkGallery.paired[spreadKey])
	}
	bmp1x := sp.bmp
	if w, _ := bmp1x.Size(); w != 2*bmThumbBaseW {
		t.Fatalf("1x spread thumb width = %d, want %d", w, 2*bmThumbBaseW)
	}
	al := rig.a.bookmarkGallery.spreads[aloneKey]
	if al.bmp != nil {
		t.Fatal("standalone page unexpectedly joined as spread")
	}
	aloneSeqBefore := al.seq

	// Move to 2x display: cached 1x spread should upgrade in place while keeping old 1x bitmap visible.
	rig.a.scale = 2
	gotDuring := rig.a.bookmarkSpreadOf(spreadItem)
	if gotDuring != sp || gotDuring.bmp != bmp1x {
		t.Fatal("old 1x spread bitmap was not preserved while starting 2x upgrade")
	}
	if gotDuring.cancel == nil {
		t.Fatal("bookmarkSpreadOf did not start a 2x upgrade decode when scale increased")
	}
	rig.waitUntil("2x spread thumb upgraded", func() bool {
		cur := rig.a.bookmarkGallery.spreads[spreadKey]
		if cur == nil || cur.bmp == nil || cur.cancel != nil {
			return false
		}
		w, _ := cur.bmp.Size()
		return w == 4*bmThumbBaseW
	})
	bmp2x := rig.a.bookmarkGallery.spreads[spreadKey].bmp
	if bmp2x == bmp1x {
		t.Fatal("spread bitmap did not replace 1x bitmap after 2x upgrade")
	}

	// Standalone checked page must not be re-probed when scale increases.
	gotAlone := rig.a.bookmarkSpreadOf(aloneItem)
	if gotAlone == nil || gotAlone.cancel != nil || gotAlone.seq != aloneSeqBefore {
		t.Fatalf("standalone page was re-probed on scale increase: cancel=%v seq=%d want %d", gotAlone.cancel != nil, gotAlone.seq, aloneSeqBefore)
	}

	// Dropping scale back to 1x must keep the 2x spread bitmap without downgrading.
	rig.a.scale = 1
	gotBack := rig.a.bookmarkSpreadOf(spreadItem)
	if gotBack != sp || gotBack.bmp != bmp2x || gotBack.cancel != nil {
		t.Fatalf("downgrade to 1x did not retain 2x spread bitmap (cancel=%v)", gotBack.cancel != nil)
	}
}

func TestBookmarkSpreadUpgradeFailureRetainsOldBitmapWithoutRetryLoop(t *testing.T) {
	conn := newFakeBookmarkConn()
	rig := newGalleryTestRig(t, conn)
	rig.a.cfg.ReaderStitch = true
	rig.a.cfg.Reading = "rtl"
	rig.a.scale = 1
	rig.a.section = sectionHistory
	rig.a.history = &history{}
	rig.a.history.marks.on = true
	rig.a.bookmarkGallery = &bookmarkGallery{}

	st, err := rig.a.bookmarkMediaStore()
	if err != nil {
		t.Fatalf("bookmarkMediaStore: %v", err)
	}
	mates, err := rig.a.bookmarkMateStore()
	if err != nil {
		t.Fatalf("bookmarkMateStore: %v", err)
	}

	first, second := syntheticSplitSpreadPNG(t, 600, 860, 0, 0, true)
	spreadKey := bookmarkmedia.Key{MangaID: 711, ChapterID: 7111, Page: 7}
	mateKey := bookmarkmedia.Key{MangaID: 711, ChapterID: 7111, Page: 8}
	meta := bookmarkmedia.Meta{WorkID: 711, SourceID: "src-dpi"}

	if _, _, err := st.Save(spreadKey, meta, first); err != nil {
		t.Fatalf("save spread original: %v", err)
	}
	if _, _, err := mates.Save(mateKey, meta, second); err != nil {
		t.Fatalf("save spread mate: %v", err)
	}

	spreadItem := BookmarkGalleryItem{Key: spreadKey, MangaID: 711, WorkID: 711, SourceID: "src-dpi", Page: 7}
	rig.a.bookmarkSpreadOf(spreadItem)
	rig.waitUntil("1x spread loaded", func() bool {
		sp := rig.a.bookmarkGallery.spreads[spreadKey]
		return sp != nil && sp.bmp != nil && sp.cancel == nil
	})
	sp := rig.a.bookmarkGallery.spreads[spreadKey]
	bmp1x := sp.bmp

	// Remove stored mate so local 2x re-decode fails (fetch=false).
	if _, err := mates.Delete(mateKey); err != nil {
		t.Fatalf("delete mate: %v", err)
	}

	rig.a.scale = 2
	gotDuring := rig.a.bookmarkSpreadOf(spreadItem)
	if gotDuring != sp || gotDuring.bmp != bmp1x || gotDuring.cancel == nil {
		t.Fatalf("2x upgrade start failed to preserve 1x bitmap or launch decode (cancel=%v)", gotDuring.cancel != nil)
	}
	rig.waitUntil("failed 2x spread upgrade settled", func() bool {
		cur := rig.a.bookmarkGallery.spreads[spreadKey]
		return cur != nil && cur.cancel == nil
	})

	if sp.bmp != bmp1x {
		t.Fatal("failed 2x spread upgrade cleared old 1x bitmap")
	}
	if !rig.a.bookmarkGallery.paired[spreadKey] {
		t.Fatal("failed 2x spread upgrade cleared paired flag")
	}

	seqAfterFail := sp.seq
	gotAfter := rig.a.bookmarkSpreadOf(spreadItem)
	if gotAfter != sp || gotAfter.bmp != bmp1x || gotAfter.cancel != nil || gotAfter.seq != seqAfterFail {
		t.Fatalf("post-failure bookmarkSpreadOf at 2x triggered retry loop (cancel=%v seq=%d want %d)", gotAfter.cancel != nil, gotAfter.seq, seqAfterFail)
	}
}

func TestBookmarkThumbOnlyShownSkippedUpgradeRetriesOnReenter(t *testing.T) {
	hiRes := encodeSolidPNG(600, 900, color.RGBA{R: 95, G: 140, B: 210, A: 255})
	started := make(chan struct{}, bmThumbMaxConcurrent+1)
	release := make(chan struct{})
	var holdFetches atomic.Bool
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	conn := newFakeBookmarkConn()
	conn.chapterPagesFn = func(ctx context.Context, ch int) ([]string, error) {
		return makeSyntheticChapterPages(ch, 8), nil
	}
	conn.fetchFn = func(ctx context.Context, path string) ([]byte, error) {
		if holdFetches.Load() {
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return hiRes, nil
	}

	rig := newGalleryTestRig(t, conn)
	rig.a.scale = 1
	c := rig.a.ensureBookmarkThumbs()
	c.shown = map[bookmarkmedia.Key]int{}

	const total = bmThumbMaxConcurrent + 1
	keys := make([]bookmarkmedia.Key, total)
	jobs := make([]bmThumbJob, total)
	for i := range total {
		k := bookmarkmedia.Key{MangaID: 712, ChapterID: 7121, Page: i}
		keys[i] = k
		c.shown[k] = 1
		jobs[i] = bmThumbJob{
			key:       k,
			workID:    712,
			sourceID:  "src-dpi",
			chPages:   8,
			chName:    "Ch 7121",
			onlyShown: true,
		}
		rig.a.bookmarkThumbOf(jobs[i])
	}
	rig.waitUntil("all 1x onlyShown bookmark thumbs loaded", func() bool {
		for _, j := range jobs {
			bmp, loading := rig.a.bookmarkThumbOf(j)
			if bmp == nil || loading {
				return false
			}
		}
		return true
	})

	bmp3_1x, _ := rig.a.bookmarkThumbOf(jobs[bmThumbMaxConcurrent])
	if w, _ := bmp3_1x.Size(); w != bmThumbBaseW {
		t.Fatalf("card 4 initial 1x width = %d, want %d", w, bmThumbBaseW)
	}

	// Remove local originals for the first 3 cards so their 2x upgrades occupy all concurrent slots in conn.fetchFn,
	// forcing card 4's 2x upgrade to sit in the queue.
	st, err := rig.a.bookmarkMediaStore()
	if err != nil {
		t.Fatalf("bookmarkMediaStore: %v", err)
	}
	for i := range bmThumbMaxConcurrent {
		if _, err := st.Delete(keys[i]); err != nil {
			t.Fatalf("st.Delete(%d): %v", i, err)
		}
	}
	holdFetches.Store(true)

	rig.a.scale = 2
	for i := range bmThumbMaxConcurrent {
		if bmp, loading := rig.a.bookmarkThumbOf(jobs[i]); bmp == nil || !loading {
			t.Fatalf("card %d 2x upgrade start = (%v, %v), want (non-nil, true)", i, bmp, loading)
		}
	}
	for range bmThumbMaxConcurrent {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent 2x upgrades to start")
		}
	}

	// Enqueue card 4 while all 3 workers are busy, then scroll it out of view before it is dequeued.
	if bmp, loading := rig.a.bookmarkThumbOf(jobs[bmThumbMaxConcurrent]); bmp != bmp3_1x || !loading {
		t.Fatalf("card 4 2x queued upgrade = (%v, %v), want (bmp3_1x, true)", bmp, loading)
	}
	if len(c.queue) != 1 {
		t.Fatalf("queue length = %d, want 1", len(c.queue))
	}
	delete(c.shown, keys[bmThumbMaxConcurrent])

	// Release the first 3 workers; pumpBookmarkThumbs dequeues card 4 and skips it because shown == 0.
	close(release)
	rig.waitUntil("first 3 upgrades finished and card 4 skipped", func() bool {
		return c.inFlight == 0 && len(c.queue) == 0
	})

	e3 := c.entries[keys[bmThumbMaxConcurrent]]
	if e3 == nil || e3.bmp != bmp3_1x || e3.loading {
		t.Fatalf("skipped card 4 state unexpected: entry=%+v", e3)
	}

	// Scroll card 4 back into the 2x viewport: it must trigger a fresh 2x upgrade instead of staying stuck at 1x.
	c.shown[keys[bmThumbMaxConcurrent]] = 1
	bmpReenter, loadingReenter := rig.a.bookmarkThumbOf(jobs[bmThumbMaxConcurrent])
	if bmpReenter != bmp3_1x || !loadingReenter {
		t.Fatalf("re-entered card 4 at 2x = (%v, %v), want (bmp3_1x, true)", bmpReenter, loadingReenter)
	}
	rig.waitUntil("re-entered card 4 upgraded to 2x", func() bool {
		bmp, loading := rig.a.bookmarkThumbOf(jobs[bmThumbMaxConcurrent])
		if bmp == nil || loading {
			return false
		}
		w, _ := bmp.Size()
		return w == 2*bmThumbBaseW
	})
}
