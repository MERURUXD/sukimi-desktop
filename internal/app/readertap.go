package app

import (
	"math"
	"time"
)

// Paged click handling matches the web reader: double-click anywhere to zoom or reset, and defer a single-click turn until the double-click interval expires.
// Otherwise the first click would turn prematurely. Strip mode has no double-click zoom, so single clicks act immediately.
const (
	doubleClickWait = 250 * time.Millisecond
	doubleClickSlop = 40 // Maximum distance between clicks for a double-click.
	clickSlop       = 6  // Treat more movement between press and release as dragging.
	clickZoom       = 2.5
	zoomGlideTime   = 200 * time.Millisecond
	zoomGlideSnap   = 0.05 // Snap interrupted glide poses within this zoom delta of an endpoint.
)

type pageClick struct {
	at   time.Time // Time of the last click; zero means the next click cannot complete a double-click.
	x, y float32
	seq  int // Increment to invalidate a pending delayed turn.
}

func (p *pageClick) cancel() { p.at, p.seq = time.Time{}, p.seq+1 }

type zoomPose struct{ zoom, x, y float32 }

// zoomGlide animates double-click zoom. Invalidate it when another action changes zoom or offset away from to.
type zoomGlide struct {
	at       time.Time
	from, to zoomPose
}

func (r *reader) pose() zoomPose { return zoomPose{r.zoom, r.panX, r.panY} }

// settleGlide commits the currently displayed zoom pose to state and clears any pending glide.
func (r *reader) settleGlide(now time.Time) {
	if p, moving := r.shownPose(now); moving {
		g := r.glide
		switch {
		case math.Abs(float64(p.zoom-g.to.zoom)) < zoomGlideSnap:
			p = g.to
		case math.Abs(float64(p.zoom-g.from.zoom)) < zoomGlideSnap:
			p = g.from
		}
		if p.zoom <= 1 {
			p = zoomPose{zoom: 1}
		}
		r.zoom, r.panX, r.panY = p.zoom, p.x, p.y
		r.clampPan()
	}
	r.glide = zoomGlide{}
}

// shownPose gives this frame's zoom and offset; moving means the transition is still running.
// Interpolate zoom and offset together so the point clicked stays fixed.
func (r *reader) shownPose(now time.Time) (p zoomPose, moving bool) {
	g, cur := r.glide, r.pose()
	t := max(0, float32(now.Sub(g.at))/float32(zoomGlideTime))
	if g.at.IsZero() || g.to != cur || t >= 1 {
		return cur, false
	}
	k := 1 - (1-t)*(1-t)*(1-t)
	return zoomPose{lerp(g.from.zoom, cur.zoom, k), lerp(g.from.x, cur.x, k), lerp(g.from.y, cur.y, k)}, true
}

func (a *app) pagedClick(x, y float32, at time.Time) {
	r := a.reader
	last := r.click
	r.click.cancel()
	if !last.at.IsZero() && at.Sub(last.at) < doubleClickWait &&
		math.Hypot(float64(x-last.x), float64(y-last.y)) < doubleClickSlop {
		a.toggleZoom(x, y, at)
		return
	}
	r.click.at, r.click.x, r.click.y = at, x, y
	if a.tapTurn(x, y) == 0 {
		return
	}
	seq := r.click.seq
	a.delayClick(func() {
		// The reader remains mounted during exit, but cannot turn pages and edit progress.
		if a.reader != r || r.click.seq != seq || a.motion != nil && a.motion.exit {
			return
		}
		// Recheck at execution time: a pinch may have zoomed in during the wait.
		if delta := a.tapTurn(x, y); delta != 0 {
			a.turn(delta)
		}
	})
}

// delayClick runs fn on the UI thread after the double-click interval.
func (a *app) delayClick(fn func()) {
	if a.afterClick != nil {
		a.afterClick(fn)
		return
	}
	time.AfterFunc(doubleClickWait, func() { a.post(fn) })
}

// tapTurn chooses the single-click direction for (x, y). Each outside 30% is a turn zone; return zero in the middle, when zoomed, or when zones are disabled.
func (a *app) tapTurn(x, y float32) int {
	r := a.reader
	zones := a.cfg.tapZones(false)
	pos, size := x, r.viewW
	if zones == "tb" {
		pos, size = y, r.viewH
	}
	first := pos < size*0.3
	switch {
	case r.zoom > 1 || zones == "off" || !first && pos <= size*0.7:
		return 0
	case zones != "tb":
		return r.forward(first)
	case first:
		return -1
	}
	return 1
}

// toggleZoom zooms around (x, y), or resets if already zoomed.
func (a *app) toggleZoom(x, y float32, at time.Time) {
	r := a.reader
	from, _ := r.shownPose(at)
	to := float32(clickZoom)
	if r.zoom > 1 {
		to = 1
	}
	r.zoomTo(x, y, to)
	if !a.reduceMotion {
		r.glide = zoomGlide{at: at, from: from, to: r.pose()}
	}
}
