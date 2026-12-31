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
	creds bool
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
		host.creds = host.creds || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != ""
		host.mu.Unlock()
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
	if host.count("/40.png") != 0 || host.count("/plain.png") != 0 || host.count("/missing.png") != 1 {
		t.Fatalf("requests %v", host.asked)
	}
	if host.creds {
		t.Fatal("a cover request carried credentials")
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
