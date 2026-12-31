package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	trackCoverW, trackCoverH float32 = 36, 48
	trackCoverPx                     = 144 // Three times the drawn height, sharp on any display.
	trackCoverBytes                  = 4 << 20
	trackCoverTimeout                = 15 * time.Second
	trackCoverJobs                   = 4
	maxTrackCovers                   = 64
)

// trackCover is one search result's thumbnail. image stays nil while it loads and after a failure.
type trackCover struct {
	image *ui.Bitmap
	order uint64
}

// trackCovers loads the thumbnails of one tracker's search results. Use it only on the UI thread.
type trackCovers struct {
	byURL  map[string]*trackCover
	slots  chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	seq    uint64
}

// stop ends running downloads and forgets covers without an image, so the next search asks for them again.
func (tc *trackCovers) stop() {
	if tc.cancel != nil {
		tc.cancel()
		tc.ctx, tc.cancel = nil, nil
	}
	for u, cover := range tc.byURL {
		if cover.image == nil {
			delete(tc.byURL, u)
		}
	}
}

// clear cancels in-flight downloads and drops all cached cover entries so decoded bitmaps can be reclaimed.
func (tc *trackCovers) clear() {
	tc.stop()
	clear(tc.byURL)
	tc.byURL = nil
}

// prune drops cached covers whose URLs are not in keep.
func (tc *trackCovers) prune(keep map[string]bool) {
	for u := range tc.byURL {
		if !keep[u] {
			delete(tc.byURL, u)
		}
	}
	if len(tc.byURL) == 0 {
		tc.byURL = nil
	}
}

// trimTo evicts the oldest cached entries until at most limit remain.
func (tc *trackCovers) trimTo(limit int) {
	if limit <= 0 {
		clear(tc.byURL)
		tc.byURL = nil
		return
	}
	if len(tc.byURL) <= limit {
		return
	}
	type entry struct {
		url   string
		order uint64
	}
	entries := make([]entry, 0, len(tc.byURL))
	for u, cover := range tc.byURL {
		var ord uint64
		if cover != nil {
			ord = cover.order
		}
		entries = append(entries, entry{url: u, order: ord})
	}
	slices.SortFunc(entries, func(x, y entry) int {
		if x.order != y.order {
			if x.order < y.order {
				return -1
			}
			return 1
		}
		return strings.Compare(x.url, y.url)
	})
	drop := len(entries) - limit
	for i := range drop {
		delete(tc.byURL, entries[i].url)
	}
}

func validPublicCoverURL(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// newTrackCoverClient reaches the trackers' public image hosts. It never carries the server's login.
func newTrackCoverClient() *http.Client {
	return &http.Client{Timeout: trackCoverTimeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// wantTrackCover requests a cover once per search. Results stay usable without it, so failures only reach the caller as a missing image.
func (a *app) wantTrackCover(tc *trackCovers, address string) {
	// A closing window still draws its rows.
	if a.trackSheet == nil {
		return
	}
	if tc.byURL[address] == nil && validPublicCoverURL(address) && len(tc.byURL) >= maxTrackCovers {
		tc.trimTo(maxTrackCovers - 1)
	}
	a.wantPublicCover(tc, address, trackCoverPx)
}

// wantPublicCover requests a cover from a public image host, scaled down to px.
func (a *app) wantPublicCover(tc *trackCovers, address string, px int) {
	a.wantPublicCoverThen(tc, address, px, nil)
}

// wantPublicCoverThen also runs done on the UI thread once the image is there.
func (a *app) wantPublicCoverThen(tc *trackCovers, address string, px int, done func()) {
	if tc.byURL[address] != nil {
		return
	}
	if !validPublicCoverURL(address) {
		return
	}
	if tc.byURL == nil {
		tc.byURL, tc.slots = map[string]*trackCover{}, make(chan struct{}, trackCoverJobs)
	}
	if tc.ctx == nil {
		tc.ctx, tc.cancel = a.trackingContext()
	}
	if a.trackCoverClient == nil {
		a.trackCoverClient = newTrackCoverClient()
	}
	tc.seq++
	cover := &trackCover{order: tc.seq}
	tc.byURL[address] = cover
	ctx, slots, client := tc.ctx, tc.slots, a.trackCoverClient
	a.later(func() func() {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil
		}
		bmp, err := fetchTrackCover(ctx, client, address, px)
		if err != nil {
			return nil
		}
		return func() {
			if tc.byURL[address] != cover {
				return
			}
			cover.image = bmp
			if done != nil {
				done()
			}
		}
	})
}

func fetchTrackCover(ctx context.Context, client *http.Client, address string, px int) (*ui.Bitmap, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Sukimi-Desktop/0.1 (tracker covers)")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cover request returned HTTP status %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, trackCoverBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > trackCoverBytes {
		return nil, errors.New("cover exceeds the size limit")
	}
	return decodePageScaled(data, px)
}

// trackHitCover draws a search result's thumbnail. The list builds every row at once, so only rows near the view load theirs.
func (a *app) trackHitCover(tc *trackCovers, item backend.TrackSearchResult, i int) {
	box := ui.Box().Key("hit-cover-"+strconv.Itoa(i)).Style(style.Width(trackCoverW), style.Height(trackCoverH), style.Radius(miniR),
		style.Overflow(style.Clip), style.Background(fillColor(ui.Untrack(ui.Current().Theme))), style.NoShrink(true))
	if item.CoverURL == "" {
		return
	}
	near := box.InView(ui.InViewOptions{Margin: style.Pad(miniCoverNear)})
	image := func() *ui.Bitmap {
		if cover := tc.byURL[item.CoverURL]; cover != nil {
			return cover.image
		}
		return nil
	}
	box.Children(func() {
		ui.Show(live(func() bool {
			if near.Get() {
				a.wantTrackCover(tc, item.CoverURL)
			}
			return image() != nil
		}), func() {
			ui.Image(live(func() ui.ImageSource { return image() })).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
	})
}
