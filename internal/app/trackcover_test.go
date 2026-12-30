package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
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
