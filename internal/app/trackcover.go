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
	image  *ui.Bitmap
	order  uint64
	cancel context.CancelFunc
}

// trackCovers loads the thumbnails of one tracker's search results. Use it only on the UI thread.
type trackCovers struct {
	byURL   map[string]*trackCover
	nearRef map[string]int
	slots   chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	seq     uint64
}

func (tc *trackCovers) deleteEntry(address string) {
	cover := tc.byURL[address]
	if cover == nil {
		return
	}
	if cover.cancel != nil {
		cover.cancel()
		cover.cancel = nil
	}
	delete(tc.byURL, address)
}

// setNear counts mounted rows showing address near the viewport so trimming keeps them.
func (tc *trackCovers) setNear(address string, on bool) {
	if on {
		if tc.nearRef == nil {
			tc.nearRef = map[string]int{}
		}
		tc.nearRef[address]++
		if cover := tc.byURL[address]; cover != nil {
			tc.seq++
			cover.order = tc.seq
		}
		return
	}
	if tc.nearRef == nil {
		return
	}
	if n := tc.nearRef[address] - 1; n > 0 {
		tc.nearRef[address] = n
	} else {
		delete(tc.nearRef, address)
	}
	if len(tc.nearRef) == 0 {
		tc.nearRef = nil
	}
}

// watchNear follows an element's near-viewport state for as long as it is mounted.
func (tc *trackCovers) watchNear(address string, near func() bool) {
	on := false
	set := func(now bool) {
		if now != on {
			on = now
			tc.setNear(address, now)
		}
	}
	set(ui.Untrack(near))
	ui.Watch(near, func(now, _ bool) { set(now) })
	ui.OnCleanup(func() { set(false) })
}

// stop ends running downloads and forgets covers without an image, so the next search asks for them again.
func (tc *trackCovers) stop() {
	if tc.cancel != nil {
		tc.cancel()
		tc.ctx, tc.cancel = nil, nil
	}
	for u, cover := range tc.byURL {
		if cover == nil || cover.image == nil {
			tc.deleteEntry(u)
		} else {
			cover.cancel = nil
		}
	}
	if len(tc.byURL) == 0 {
		tc.byURL = nil
	}
}

// clear cancels in-flight downloads and drops all cached cover entries so decoded bitmaps can be reclaimed.
func (tc *trackCovers) clear() {
	tc.stop()
	for u := range tc.byURL {
		tc.deleteEntry(u)
	}
	tc.byURL = nil
	clear(tc.nearRef)
	tc.nearRef = nil
}

// prune drops cached covers whose URLs are not in keep and cancels any pending downloads for them.
func (tc *trackCovers) prune(keep map[string]bool) {
	for u := range tc.byURL {
		if !keep[u] {
			tc.deleteEntry(u)
		}
	}
	if len(tc.byURL) == 0 {
		tc.byURL = nil
	}
}

// trimTo evicts the oldest non-near cached entries (and cancels their pending downloads) until at most limit remain.
func (tc *trackCovers) trimTo(limit int) {
	if limit <= 0 {
		for u := range tc.byURL {
			tc.deleteEntry(u)
		}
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
		if tc.nearRef[u] > 0 {
			continue
		}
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
	drop := min(len(tc.byURL)-limit, len(entries))
	for i := range drop {
		tc.deleteEntry(entries[i].url)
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
	if cover := tc.byURL[address]; cover != nil {
		tc.seq++
		cover.order = tc.seq
		return
	}
	if !validPublicCoverURL(address) {
		return
	}
	if tc.byURL == nil {
		tc.byURL = map[string]*trackCover{}
	}
	if tc.slots == nil {
		tc.slots = make(chan struct{}, trackCoverJobs)
	}
	if tc.ctx == nil {
		tc.ctx, tc.cancel = a.trackingContext()
	}
	if a.trackCoverClient == nil {
		a.trackCoverClient = newTrackCoverClient()
	}
	reqCtx, reqCancel := context.WithCancel(tc.ctx)
	tc.seq++
	cover := &trackCover{order: tc.seq, cancel: reqCancel}
	tc.byURL[address] = cover
	slots, client := tc.slots, a.trackCoverClient
	post := a.postCover
	if post == nil {
		post = a.post
	}
	gen := a.gen
	a.inflight.Add(1)
	go func() {
		defer reqCancel()
		var bmp *ui.Bitmap
		select {
		case slots <- struct{}{}:
			if reqCtx.Err() == nil {
				bmp, _ = fetchTrackCover(reqCtx, client, address, px)
			}
			<-slots
		case <-reqCtx.Done():
		}
		post(func() {
			a.inflight.Add(-1)
			if gen != a.gen || bmp == nil || tc.byURL[address] != cover {
				return
			}
			cover.cancel = nil
			cover.image = bmp
			if done != nil {
				done()
			}
		})
	}()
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
func (a *app) trackHitCover(tc *trackCovers, m *manga, item backend.TrackSearchResult, i int) {
	box := ui.Box().Key("hit-cover-"+strconv.Itoa(i)).Style(style.Width(trackCoverW), style.Height(trackCoverH), style.Radius(miniR),
		style.Overflow(style.Clip), style.Background(fillColor(ui.Untrack(ui.Current().Theme))), style.NoShrink(true))
	if m == nil || item.CoverURL == "" {
		return
	}
	near := box.InView(ui.InViewOptions{Margin: style.Pad(miniCoverNear)})
	tc.watchNear(item.CoverURL, near.Get)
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
			img := ui.Image(live(func() ui.ImageSource { return image() })).Fit(ui.Cover).Element
			a.nsfwImage(img, m, false).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
	})
}
