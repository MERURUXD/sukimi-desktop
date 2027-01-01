package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	similarCoverPx = 560
	// similarCoverBudget bounds the decoded covers that are kept, about 40 of them. Those in view always stay.
	similarCoverBudget = 64 << 20
)

// similarCovers are AniList's covers. They have no manga, so the budget of the library's covers does not see them.
type similarCovers struct {
	trackCovers
	use  map[string]*similarCoverUse
	tick int
}

type similarCoverUse struct {
	near int // Elements in or close to the view that show it.
	seen int // Orders covers by when they were last in view.
}

// near counts an element that shows the cover while it is in or close to the view.
func (c *similarCovers) near(address string, on bool) {
	if !on {
		u := c.use[address]
		if u == nil {
			return
		}
		if u.near > 0 {
			u.near--
		}
		c.tick++
		u.seen = c.tick
		return
	}
	if c.use == nil {
		c.use = map[string]*similarCoverUse{}
	}
	u := c.use[address]
	if u == nil {
		u = &similarCoverUse{}
		c.use[address] = u
	}
	u.near++
	c.tick++
	u.seen = c.tick
}

// stop cancels in-flight downloads and drops visibility records for covers no longer cached.
func (c *similarCovers) stop() {
	c.trackCovers.stop()
	for address := range c.use {
		if c.byURL[address] == nil {
			delete(c.use, address)
		}
	}
	if len(c.use) == 0 {
		c.use = nil
		c.tick = 0
	}
}

// clear cancels in-flight downloads and releases all decoded covers and visibility records.
func (c *similarCovers) clear() {
	c.trackCovers.clear()
	clear(c.use)
	c.use = nil
	c.tick = 0
}

// trim drops the covers that were out of view the longest once the budget is exceeded.
func (c *similarCovers) trim() {
	type entry struct {
		address string
		bytes   int
		seen    int
	}
	var idle []entry
	total := 0
	for address, cover := range c.byURL {
		if cover.image == nil {
			continue
		}
		w, h := cover.image.Size()
		e := entry{address: address, bytes: 4 * w * h}
		total += e.bytes
		u := c.use[address]
		if u != nil {
			e.seen = u.seen
		}
		if u == nil || u.near <= 0 {
			idle = append(idle, e)
		}
	}
	slices.SortFunc(idle, func(x, y entry) int {
		if x.seen != y.seen {
			return x.seen - y.seen
		}
		return strings.Compare(x.address, y.address)
	})
	for _, e := range idle {
		if total <= similarCoverBudget {
			return
		}
		total -= e.bytes
		c.deleteEntry(e.address)
		delete(c.use, e.address)
	}
}

func (a *app) wantSimilarCover(data *similarData, address string) {
	a.wantPublicCoverThen(&data.covers.trackCovers, address, similarCoverPx, data.covers.trim)
}

// trackNear follows an element's visibility for as long as it is mounted.
func (c *similarCovers) trackNear(address string, near func() bool) {
	on := false
	set := func(now bool) {
		if now != on {
			on = now
			c.near(address, now)
		}
	}
	set(ui.Untrack(near))
	ui.Watch(near, func(now, _ bool) { set(now) })
	ui.OnCleanup(func() { set(false) })
}
