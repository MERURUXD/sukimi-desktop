package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"weak"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// coverHost serves made-up covers over TLS and records what was asked. Paths under /missing fail.
type coverHost struct {
	*httptest.Server
	mu    sync.Mutex
	asked map[string]int
}

func newCoverHost(t *testing.T, h *harness) *coverHost {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 225, 320))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	img.SetNRGBA(0, 0, color.NRGBA{A: 0xff})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	host := &coverHost{asked: map[string]int{}}
	host.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host.mu.Lock()
		host.asked[r.URL.Path]++
		host.mu.Unlock()
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("a cover request carried credentials")
		}
		if strings.HasPrefix(r.URL.Path, "/missing") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(buf.Bytes())
	}))
	t.Cleanup(host.Close)
	h.a.trackCoverClient = host.Client()
	return host
}

func (c *coverHost) count(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asked[path]
}

func TestTrackerSearchShowsCovers(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	host := newCoverHost(t, h)
	h.until("trackers", func() bool { return h.a.trackingData().loaded })
	hits := []apitest.TrackSearch{
		{ID: 1, RemoteID: "1", Title: "Entry 1", CoverURL: host.URL + "/1.png"},
		{ID: 2, RemoteID: "2", Title: "Entry 2", CoverURL: host.URL + "/missing.png"},
		{ID: 3, RemoteID: "3", Title: "Entry 3"},
		{ID: 4, RemoteID: "4", Title: "Entry 4", CoverURL: "http" + strings.TrimPrefix(host.URL, "https") + "/plain.png"},
	}
	for i := 5; i <= 40; i++ {
		hits = append(hits, apitest.TrackSearch{ID: i, RemoteID: fmt.Sprint(i), Title: fmt.Sprintf("Entry %d", i), CoverURL: fmt.Sprintf("%s/%d.png", host.URL, i)})
	}
	h.fake.SetTrackSearch(1, "Kakuu", hits)
	h.post(act(func() {
		h.a.openTrackerSearch(h.a.detail, 1)
		h.a.trackSheet.query = "Kakuu"
		h.a.searchTracker(1, 1, "Kakuu")
	}))
	st := func() *trackSearchState { return h.a.mangaTracking(1).searches[1] }
	loaded := func(path string) bool {
		c := st().covers.byURL[host.URL+path]
		return c != nil && c.image != nil
	}
	h.until("first cover", func() bool { return h.tt.HasText("Entry 1") && loaded("/1.png") && host.count("/missing.png") == 1 })
	h.settle()
	if _, height := st().covers.byURL[host.URL+"/1.png"].image.Size(); int(height) > trackCoverPx {
		t.Fatalf("cover kept at %v px", height)
	}
	// Rows far below wait until they are near; plain HTTP is never asked; a failure is not retried in place.
	far, plain, missing := host.count("/40.png"), host.count("/plain.png"), host.count("/missing.png")
	if far != 0 || plain != 0 || missing != 1 {
		t.Fatalf("cover requests: /40.png=%d /plain.png=%d /missing.png=%d", far, plain, missing)
	}
	// Searching again keeps what was loaded and retries what failed.
	h.post(act(func() { h.a.searchTracker(1, 1, "Kakuu") }))
	h.until("failed cover asked again", func() bool { return host.count("/missing.png") == 2 })
	h.settle()
	if n := host.count("/1.png"); n != 1 {
		t.Fatalf("a loaded cover was downloaded %d times", n)
	}
}

func TestClosingTrackerSearchStopsCovers(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	host := newCoverHost(t, h)
	h.until("trackers", func() bool { return h.a.trackingData().loaded })
	started, release := make(chan struct{}, 16), make(chan struct{})
	host.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })
	h.fake.SetTrackSearch(1, "Kakuu", []apitest.TrackSearch{{ID: 1, RemoteID: "1", Title: "Entry 1", CoverURL: host.URL + "/1.png"}})
	h.post(act(func() {
		h.a.openTrackerSearch(h.a.detail, 1)
		h.a.searchTracker(1, 1, "Kakuu")
	}))
	h.until("cover requested", func() bool { return len(started) == 1 })
	h.post(act(func() { h.a.trackSheet.win.open = false }))
	h.until("window closed and download canceled", func() bool { return h.a.trackSheet == nil && h.a.inflight.Load() == 0 })
	if covers := h.a.mangaTracking(1).searches[1].covers; covers.cancel != nil || len(covers.byURL) != 0 {
		t.Fatalf("left behind %+v", covers)
	}
}

func TestTrackerSearchPrunesAndClearsCovers(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	host := newCoverHost(t, h)
	h.until("trackers", func() bool { return h.a.trackingData().loaded })

	// Offline reading copy sentinel must stay untouched throughout tracking cover lifecycle.
	offlineDir := t.TempDir()
	sentinelPath := filepath.Join(offlineDir, "offline-sentinel.bin")
	sentinelBytes := []byte("fictional-offline-chapter-sentinel-v1")
	if err := os.WriteFile(sentinelPath, sentinelBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	makeHits := func(prefix string, startID int) []apitest.TrackSearch {
		hits := make([]apitest.TrackSearch, 0, 4)
		for i := range 4 {
			id := startID + i
			hits = append(hits, apitest.TrackSearch{
				ID:       id,
				RemoteID: fmt.Sprint(id),
				Title:    fmt.Sprintf("%s %d", prefix, i+1),
				CoverURL: fmt.Sprintf("%s/%s-%d.png", host.URL, prefix, i+1),
			})
		}
		return hits
	}
	h.fake.SetTrackSearch(1, "Alpha", makeHits("alpha", 10))
	h.fake.SetTrackSearch(1, "Beta", makeHits("beta", 20))
	h.fake.SetTrackSearch(1, "Gamma", makeHits("gamma", 30))

	st := func() *trackSearchState { return h.a.mangaTracking(1).searches[1] }
	allLoaded := func(prefix string) bool {
		for i := 1; i <= 4; i++ {
			c := st().covers.byURL[fmt.Sprintf("%s/%s-%d.png", host.URL, prefix, i)]
			if c == nil || c.image == nil {
				return false
			}
		}
		return true
	}

	h.post(act(func() {
		h.a.openTrackerSearch(h.a.detail, 1)
		h.a.trackSheet.query = "Alpha"
		h.a.searchTracker(1, 1, "Alpha")
	}))
	h.until("alpha covers loaded", func() bool { return allLoaded("alpha") })

	// Switching to a new query must prune old URLs once new hits arrive.
	h.post(act(func() {
		h.a.trackSheet.query = "Beta"
		h.a.searchTracker(1, 1, "Beta")
	}))
	h.until("beta covers loaded", func() bool { return allLoaded("beta") })
	h.settle()
	if got := len(st().covers.byURL); got != 4 {
		t.Fatalf("after switching query to Beta, byURL has %d entries, want 4", got)
	}
	if st().covers.byURL[host.URL+"/alpha-1.png"] != nil {
		t.Fatal("stale Alpha cover remained in byURL after switching to Beta")
	}

	// Clearing the query must release all cached covers.
	act(func() {
		h.a.trackSheet.query = ""
		h.a.searchTracker(1, 1, "")
	})()
	h.settle()
	if got := len(st().covers.byURL); got != 0 {
		t.Fatalf("after clearing query, byURL has %d entries, want 0", got)
	}

	// Load another round of covers, track weak pointers to bitmaps, then close the sheet.
	h.post(act(func() {
		h.a.trackSheet.query = "Gamma"
		h.a.searchTracker(1, 1, "Gamma")
	}))
	h.until("gamma covers loaded", func() bool { return allLoaded("gamma") })
	h.settle()

	var tracked []weak.Pointer[ui.Bitmap]
	for _, c := range st().covers.byURL {
		if c != nil && c.image != nil {
			tracked = append(tracked, weak.Make(c.image))
		}
	}
	if len(tracked) != 4 {
		t.Fatalf("tracked %d bitmaps, want 4", len(tracked))
	}

	h.post(act(func() { h.a.trackSheet.win.open = false }))
	h.until("sheet closed", func() bool { return h.a.trackSheet == nil && h.a.inflight.Load() == 0 })
	h.settle()

	if got := len(st().covers.byURL); got != 0 {
		t.Fatalf("after closing sheet, byURL has %d entries, want 0", got)
	}

	// Decoded bitmaps must become reclaimable by GC after closing the sheet.
	alive := len(tracked)
	for range 6 {
		runtime.GC()
		alive = 0
		for _, wp := range tracked {
			if wp.Value() != nil {
				alive++
			}
		}
		if alive == 0 {
			break
		}
	}
	if alive != 0 {
		t.Fatalf("after closing sheet and GC, %d/%d bitmaps still alive, want 0", alive, len(tracked))
	}

	gotSentinel, err := os.ReadFile(sentinelPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotSentinel, sentinelBytes) {
		t.Fatalf("offline sentinel modified: got %q, want %q", gotSentinel, sentinelBytes)
	}
}

func TestEvictTrackingCancelsInFlightCoverFetch(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	host := newCoverHost(t, h)
	h.until("trackers", func() bool { return h.a.trackingData().loaded })

	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var canceled atomic.Bool
	host.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			canceled.Store(true)
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })

	h.fake.SetTrackSearch(1, "Slow", []apitest.TrackSearch{
		{ID: 1, RemoteID: "1", Title: "Slow Entry", CoverURL: host.URL + "/slow.png"},
	})
	h.post(act(func() {
		h.a.openTrackerSearch(h.a.detail, 1)
		h.a.searchTracker(1, 1, "Slow")
	}))
	h.until("slow cover request started and tracking idle", func() bool {
		return len(started) == 1 && !h.a.mangaTracking(1).busy()
	})

	// Simulate manga 1 no longer being the open detail and getting evicted by LRU pressure
	// while its cover fetch is still in flight.
	h.post(act(func() {
		h.a.detail = nil
		for id := 2; id <= maxTrackingMangaCache+5; id++ {
			h.a.mangaTracking(id)
		}
	}))
	h.until("evicted cover fetch canceled", func() bool {
		return h.a.tracking.mangas[1] == nil && canceled.Load() && h.a.inflight.Load() == 0
	})
}

func TestTrackCoverCacheRespectsCap(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	host := newCoverHost(t, h)
	h.until("trackers", func() bool { return h.a.trackingData().loaded })

	act(func() { h.a.openTrackerSearch(h.a.detail, 1) })()
	tc := &trackCovers{}
	t.Cleanup(func() { act(tc.clear)() })

	total := maxTrackCovers + 16
	act(func() {
		for i := 1; i <= total; i++ {
			h.a.wantTrackCover(tc, fmt.Sprintf("%s/cap-%d.png", host.URL, i))
			if got := len(tc.byURL); got > maxTrackCovers {
				t.Fatalf("after requesting %d covers, byURL grew to %d > maxTrackCovers (%d)", i, got, maxTrackCovers)
			}
		}
		// Invalid URL must not evict valid cached entries.
		h.a.wantTrackCover(tc, "http://insecure.invalid/bad.png")
	})()

	if got := len(tc.byURL); got != maxTrackCovers {
		t.Fatalf("byURL has %d entries, want %d", got, maxTrackCovers)
	}
	if tc.byURL[fmt.Sprintf("%s/cap-1.png", host.URL)] != nil {
		t.Fatal("oldest cover cap-1.png was not evicted when exceeding maxTrackCovers")
	}
	if tc.byURL[fmt.Sprintf("%s/cap-%d.png", host.URL, total)] == nil {
		t.Fatalf("newest cover cap-%d.png was unexpectedly missing", total)
	}

	h.until("capped cover downloads drained", func() bool { return h.a.inflight.Load() == 0 })
	if got := len(tc.byURL); got > maxTrackCovers {
		t.Fatalf("after downloads completed, byURL has %d entries, want <= %d", got, maxTrackCovers)
	}
}

func TestTrackCoverTrimCancelsEvictedAndBoundsBackAndForth(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	host := newCoverHost(t, h)
	h.until("trackers", func() bool { return h.a.trackingData().loaded })

	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var (
		mu       sync.Mutex
		inFlight int
		canceled = map[string]int{}
		served   = map[string]int{}
		release  = make(chan struct{})
	)
	var releaseOnce sync.Once
	doRelease := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(doRelease)

	host.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inFlight++
		mu.Unlock()
		defer func() {
			mu.Lock()
			inFlight--
			mu.Unlock()
		}()
		select {
		case <-r.Context().Done():
			mu.Lock()
			canceled[r.URL.Path]++
			mu.Unlock()
			return
		case <-release:
			mu.Lock()
			served[r.URL.Path]++
			mu.Unlock()
			_, _ = w.Write(pngBytes)
		}
	})

	act(func() { h.a.openTrackerSearch(h.a.detail, 1) })()
	tc := &trackCovers{}
	t.Cleanup(func() { act(tc.clear)() })

	urlOf := func(name string) string { return fmt.Sprintf("%s/%s.png", host.URL, name) }

	// 1. Pin two near-viewport covers and start exactly trackCoverJobs (4) requests first so
	// near-1, near-2, item-1, and item-2 deterministically hold all HTTP worker slots.
	near1, near2 := urlOf("near-1"), urlOf("near-2")
	act(func() {
		tc.setNear(near1, true)
		tc.setNear(near2, true)
		h.a.wantTrackCover(tc, near1)
		h.a.wantTrackCover(tc, near2)
		h.a.wantTrackCover(tc, urlOf("item-1"))
		h.a.wantTrackCover(tc, urlOf("item-2"))
	})()

	// Wait until worker slots are saturated with these 4 delayed HTTP requests.
	h.until("cover slots saturated", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return inFlight == trackCoverJobs
	})

	// Queue the remaining entries up to maxTrackCovers (all waiting on slots).
	act(func() {
		for i := 3; i <= maxTrackCovers-2; i++ {
			h.a.wantTrackCover(tc, urlOf(fmt.Sprintf("item-%d", i)))
		}
	})()

	// 2. Scroll forward past maxTrackCovers: oldest non-near entries (both in-flight and queued)
	// must be evicted and canceled while near-viewport entries stay intact.
	act(func() {
		for i := maxTrackCovers - 1; i <= maxTrackCovers+20; i++ {
			h.a.wantTrackCover(tc, urlOf(fmt.Sprintf("item-%d", i)))
		}
	})()

	if tc.byURL[near1] == nil || tc.byURL[near2] == nil {
		t.Fatal("near-viewport covers were evicted during trimTo")
	}
	if tc.byURL[urlOf("item-1")] != nil || tc.byURL[urlOf("item-2")] != nil {
		t.Fatal("oldest non-near covers were not evicted during trimTo")
	}
	if got := len(tc.byURL); got != maxTrackCovers {
		t.Fatalf("after forward scroll, byURL has %d entries, want %d", got, maxTrackCovers)
	}

	// Evicted in-flight and queued tasks must cancel promptly so inflight stays bounded by cache cap.
	h.until("evicted tasks canceled and inflight bounded", func() bool {
		mu.Lock()
		c1, c2 := canceled["/item-1.png"], canceled["/item-2.png"]
		mu.Unlock()
		return c1 >= 1 && c2 >= 1 && h.a.inflight.Load() <= int32(maxTrackCovers)
	})

	// 3. Rapid back-and-forth scrolling across the same URLs must not accumulate duplicate inflight tasks.
	for range 4 {
		act(func() {
			for i := 1; i <= 16; i++ {
				h.a.wantTrackCover(tc, urlOf(fmt.Sprintf("item-%d", i)))
			}
			for i := maxTrackCovers + 1; i <= maxTrackCovers+16; i++ {
				h.a.wantTrackCover(tc, urlOf(fmt.Sprintf("item-%d", i)))
			}
		})()
	}
	// Revisit item-1 as an active entry before releasing delayed responses.
	revisitURL := urlOf("item-1")
	act(func() { h.a.wantTrackCover(tc, revisitURL) })()

	h.until("back-and-forth inflight bounded by cap", func() bool {
		return h.a.inflight.Load() <= int32(maxTrackCovers)
	})
	if tc.byURL[near1] == nil || tc.byURL[near2] == nil {
		t.Fatal("near-viewport covers were lost during back-and-forth scrolling")
	}

	// 4. Release delayed responses: valid late results for active entries (near1, near2, revisitURL)
	// must populate their bitmaps while stale evicted entries never reappear.
	doRelease()
	h.until("active covers decoded", func() bool {
		return h.a.inflight.Load() == 0 &&
			tc.byURL[near1] != nil && tc.byURL[near1].image != nil &&
			tc.byURL[near2] != nil && tc.byURL[near2].image != nil &&
			tc.byURL[revisitURL] != nil && tc.byURL[revisitURL].image != nil
	})
	if got := len(tc.byURL); got > maxTrackCovers {
		t.Fatalf("after late results applied, byURL has %d entries, want <= %d", got, maxTrackCovers)
	}

	// Once near1 leaves the viewport, it becomes eligible for eviction again.
	act(func() {
		tc.setNear(near1, false)
		tc.trimTo(maxTrackCovers - 1)
	})()
	if got := len(tc.byURL); got != maxTrackCovers-1 {
		t.Fatalf("after unpinning near1 and trimming, byURL has %d entries, want %d", got, maxTrackCovers-1)
	}
}

func TestTrackerSearchDelayedReuseAndCloseClearsNear(t *testing.T) {
	h := trackPanelHarness(t, fakeTrackers)
	host := newCoverHost(t, h)
	h.until("trackers", func() bool { return h.a.trackingData().loaded })

	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()

	var (
		mu      sync.Mutex
		asked   = map[string]int{}
		release = make(chan struct{})
	)
	var releaseOnce sync.Once
	doRelease := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(doRelease)

	host.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path]++
		mu.Unlock()
		select {
		case <-r.Context().Done():
			return
		case <-release:
			_, _ = w.Write(pngBytes)
		}
	})

	hits := make([]apitest.TrackSearch, 0, maxTrackCovers+16)
	for i := 1; i <= maxTrackCovers+16; i++ {
		hits = append(hits, apitest.TrackSearch{
			ID:       i,
			RemoteID: fmt.Sprint(i),
			Title:    fmt.Sprintf("Fictional Work %d", i),
			CoverURL: fmt.Sprintf("%s/work-%d.png", host.URL, i),
		})
	}
	h.fake.SetTrackSearch(1, "Fictional", hits)

	st := func() *trackSearchState { return h.a.mangaTracking(1).searches[1] }
	h.post(act(func() {
		h.a.openTrackerSearch(h.a.detail, 1)
		h.a.trackSheet.query = "Fictional"
		h.a.searchTracker(1, 1, "Fictional")
	}))
	h.until("near-viewport rows registered", func() bool {
		s := st()
		return s != nil && len(s.covers.nearRef) > 0 && s.covers.byURL[host.URL+"/work-1.png"] != nil
	})
	// Far off-screen row must not be queued before scrolling near it.
	if st().covers.byURL[fmt.Sprintf("%s/work-%d.png", host.URL, maxTrackCovers+16)] != nil {
		t.Fatal("off-screen cover was requested before scrolling near viewport")
	}

	// Release delayed covers and verify first cover decodes.
	doRelease()
	h.until("first cover decoded", func() bool {
		c := st().covers.byURL[host.URL+"/work-1.png"]
		return c != nil && c.image != nil && h.a.inflight.Load() == 0
	})
	mu.Lock()
	firstCount := asked["/work-1.png"]
	mu.Unlock()
	if firstCount != 1 {
		t.Fatalf("/work-1.png requested %d times, want 1", firstCount)
	}

	// Same-query search reuses already-decoded covers without re-fetching.
	h.post(act(func() { h.a.searchTracker(1, 1, "Fictional") }))
	h.until("same-query search settled", func() bool {
		s := st()
		return s != nil && !s.loading && h.a.inflight.Load() == 0
	})
	h.settle()
	mu.Lock()
	afterReuse := asked["/work-1.png"]
	mu.Unlock()
	if afterReuse != 1 {
		t.Fatalf("same-query reuse re-fetched /work-1.png (%d times)", afterReuse)
	}

	// Closing the sheet clears covers, nearRef, cancel, and drains inflight.
	h.post(act(func() { h.a.trackSheet.win.open = false }))
	h.until("sheet closed and cleared", func() bool {
		return h.a.trackSheet == nil && h.a.inflight.Load() == 0
	})
	h.settle()
	if c := st().covers; len(c.byURL) != 0 || len(c.nearRef) != 0 || c.cancel != nil {
		t.Fatalf("after closing sheet, covers not fully cleared: byURL=%d nearRef=%d cancel=%v", len(c.byURL), len(c.nearRef), c.cancel != nil)
	}
}
