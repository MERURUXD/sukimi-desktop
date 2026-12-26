package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// Trackpad page turns use precise, non-momentum scroll input while the fingers are down. ScrollBegan starts the gesture:
// macOS reports contact with no displacement; Windows Precision Touchpad reports it with the first movement. ScrollEnded is lift; ScrollCanceled cancels the gesture.
// Momentum has no phase. Silence does not release a phased gesture; wait for an explicit end, cancellation, a new gesture, or momentum.
// For input without phases (such as high-resolution wheels or Linux X11), infer release from swipeQuiet. Momentum also releases an active gesture.
//
// At base zoom, lock the gesture at swipeLock. Above base zoom it pans immediately. An overflowing image pans if it can move that way,
// and reaching the pan limit does not turn a pan into a page gesture. A page gesture follows the fingers; release uses raw distance and velocity, not the resisted visual offset.
// Cancellation only settles back. A gesture turns at most one screen; momentum never turns another. Consumed scroll cannot become MyGo's two-finger Back gesture.
const (
	swipeLock     = 8                      // distance before locking the gesture direction and kind
	swipeCommit   = 0.3                    // raw drag needed on release, as a fraction of one stride (viewport dimension plus pageGap)
	swipeFlick    = 0.35                   // minimum release speed toward the exposed page in DIP/ms
	swipeFlickMin = 16                     // minimum raw drag distance for a flick, in DIP
	swipeSample   = 80 * time.Millisecond  // lookback used to estimate release speed
	swipeSettle   = 280 * time.Millisecond // time to finish the turn or settle back after release
	swipeBand     = 0.55                   // resistance coefficient when there is no neighboring screen
	swipeQuiet    = 200 * time.Millisecond // infer lift after this quiet interval only for unphased gestures
	wheelTurn     = 90                     // DIPs accumulated from an unphased high-resolution vertical wheel before turning one screen
	wheelQuiet    = 800 * time.Millisecond // reset partial high-resolution wheel accumulation after this quiet interval
	pageGap       = 24                     // gap between adjacent screens during a swipe
)

type swipeKind uint8

const (
	swipeOpen swipeKind = iota // waiting for enough movement to classify the gesture
	swipePan                   // pan the image without turning a page
	swipePage                  // drag the page with the fingers
	swipePass                  // let a vertical gesture through when vertical page turns are off and the image fits
)

type swipeAxis uint8

const (
	axisFree swipeAxis = iota // pan on both axes when zoomed in
	axisX
	axisY
)

type swipeMove struct {
	at time.Time
	d  float32
}

// pageSwipe tracks a two-finger gesture and its settle transition. Keep kind after release so momentum follows the same rule until the next gesture.
type pageSwipe struct {
	down bool
	// phased distinguishes explicit gesture phases from release inferred from silence.
	phased     bool
	kind       swipeKind
	axis       swipeAxis
	sumX, sumY float32 // displacement accumulated before classification
	// drag is screen displacement along the turn axis before resistance; positive is right or down.
	drag  float32
	last  time.Time
	moves []swipeMove
	// A settle offset from is stored in screen strides so it survives a resize. A zero at means no transition; slideY selects its axis.
	// out preserves the screen left by a committed turn instead of recomputing the neighbor under current rules.
	// For example, when turning back with auto-advance off, forward navigation may reject that screen. A settle-back has no out.
	from    float32
	at      time.Time
	slideY  bool
	out     shownScreen
	preview *readerEnd
}

// shownScreen stores page keys so prepending a chapter does not invalidate the remembered screen.
type shownScreen struct {
	end    *readerEnd
	pages  []pageKey
	halved bool
	half   int
}

func (r *reader) remember(s pageScreen) shownScreen {
	keys := make([]pageKey, len(s.sp))
	for i, p := range s.sp {
		keys[i] = r.key(r.pages[p])
	}
	return shownScreen{pages: keys, halved: s.halved, half: s.half, end: s.end}
}

// recall fails if any of the remembered pages has left the page table.
func (r *reader) recall(o shownScreen) (pageScreen, bool) {
	if o.end != nil {
		return completionScreen(o.end), true
	}
	if len(o.pages) == 0 {
		return pageScreen{}, false
	}
	sp := make([]int, len(o.pages))
	for i, k := range o.pages {
		if sp[i] = r.find(k); sp[i] < 0 {
			return pageScreen{}, false
		}
	}
	return r.screenOf(sp, o.halved, o.half), true
}

func (s *pageSwipe) vertical() bool { return s.axis == axisY }

func (s *pageSwipe) following() bool { return s.down && s.kind == swipePage }

// stale treats a quiet interval as release only for an unphased gesture.
func (s *pageSwipe) stale(now time.Time) bool {
	return s.down && !s.phased && now.Sub(s.last) >= swipeQuiet
}

// shownVertical follows the live gesture axis or, when settling, the saved transition axis.
func (s *pageSwipe) shownVertical() bool {
	if s.following() {
		return s.vertical()
	}
	return s.slideY
}

// along drops the orthogonal component of an axis-locked gesture; a free pan retains both.
func (s *pageSwipe) along(dx, dy float32) (float32, float32) {
	switch s.axis {
	case axisX:
		return dx, 0
	case axisY:
		return 0, dy
	}
	return dx, dy
}

// speed estimates release velocity in DIP/ms from recent displacement; no movement in swipeSample means zero.
func (s *pageSwipe) speed(now time.Time) float32 {
	var d float32
	for _, m := range s.moves {
		if now.Sub(m.at) <= swipeSample {
			d += m.d
		}
	}
	return d / float32(swipeSample.Milliseconds())
}

func (s *pageSwipe) follow(d float32, now time.Time) {
	s.drag += d
	keep := s.moves[:0]
	for _, m := range s.moves {
		if now.Sub(m.at) <= swipeSample {
			keep = append(keep, m)
		}
	}
	s.moves = append(keep, swipeMove{now, d})
}

// stride is the viewport dimension along the turn axis plus the gap between screens.
func (r *reader) stride(vertical bool) float32 {
	if vertical {
		return r.viewH + pageGap
	}
	return r.viewW + pageGap
}

// nextSide places the next screen below for vertical turns, on the left for right-to-left turns, and on the right otherwise.
func (r *reader) nextSide(vertical bool) int {
	if !vertical && r.mode == "rtl" {
		return -1
	}
	return 1
}

func (r *reader) neighbor(off float32, vertical bool) (pageScreen, bool) {
	if off == 0 {
		return pageScreen{}, false
	}
	delta := r.revealed(off, vertical)
	if r.end != nil {
		return r.spreadScreen(), delta < 0
	}
	t := r.target(delta, r.allowAutoNext(delta, r.cfg.autoNext()))
	if t.past > 0 && r.swipe.preview != nil {
		return completionScreen(r.swipe.preview), true
	}
	if t.past != 0 || t.held {
		return pageScreen{}, false
	}
	n := r.screenAt(t)
	return n, n.id != r.current().id
}

// revealed converts screen displacement to the logical turn direction.
func (r *reader) revealed(off float32, vertical bool) int {
	return -int(sign(off)) * r.nextSide(vertical)
}

// band caps motion at one stride when a neighbor is present and progressively resists the drag otherwise.
func (r *reader) band(off float32, vertical bool) float32 {
	stride := r.stride(vertical)
	if _, ok := r.neighbor(off, vertical); ok {
		return min(stride, max(-stride, off))
	}
	a := float32(math.Abs(float64(off)))
	return sign(off) * (1 - 1/(a*swipeBand/stride+1)) * stride
}

// shift returns the current offset and whether a gesture or transition is active. Reduce Motion suppresses displacement and settling, not gesture tracking.
func (r *reader) shift(now time.Time, reduce bool) (off float32, moving bool) {
	s := &r.swipe
	switch {
	case reduce:
		return 0, s.following()
	case s.following():
		return r.band(s.drag, s.vertical()), true
	case s.at.IsZero():
		return 0, false
	}
	t := float32(now.Sub(s.at)) / float32(swipeSettle)
	if t >= 1 {
		return 0, false
	}
	k := 1 - (1-t)*(1-t)*(1-t)
	return s.from * (1 - k) * r.stride(s.slideY), true
}

// stopSlide clears visual displacement after a page or layout change without resetting gesture classification or momentum handling.
func (r *reader) stopSlide() {
	r.swipe.preview = nil
	r.swipe.drag, r.swipe.at, r.swipe.out = 0, time.Time{}, shownScreen{}
	r.resetWheel()
}

func (r *reader) resetWheel() {
	r.wheelAcc, r.wheelAt = 0, time.Time{}
}

// wheelStep accumulates unphased high-resolution vertical wheel deltas and returns ±1 when a screen turn threshold is reached.
// Resetting the remainder on each turn caps a single fast-spin burst to at most one screen.
func (r *reader) wheelStep(dy float32, now time.Time) int {
	if dy == 0 {
		return 0
	}
	if (!r.wheelAt.IsZero() && now.Sub(r.wheelAt) > wheelQuiet) || (r.wheelAcc != 0 && sign(r.wheelAcc) != sign(dy)) {
		r.wheelAcc = 0
	}
	r.wheelAcc += dy
	r.wheelAt = now
	if math.Abs(float64(r.wheelAcc)) < wheelTurn {
		return 0
	}
	dir := int(sign(r.wheelAcc))
	r.wheelAcc = 0
	return dir
}

func (a *app) swipeScroll(ev ui.ScrollEvent, now time.Time) bool {
	r := a.reader
	s := &r.swipe
	switch ev.Phase {
	case ui.ScrollEnded, ui.ScrollCanceled:
		if s.down {
			a.releaseSwipe(now, now, ev.Phase == ui.ScrollEnded)
		}
		return s.kind != swipePass
	case ui.ScrollBegan:
		a.beginSwipe(true, now)
	case ui.ScrollMoved:
		if !s.down || !s.phased {
			a.beginSwipe(true, now) // ScrollBegan may have been delivered elsewhere.
		}
	default:
		// An unphased event may represent post-lift momentum or motion from a device with no phase reporting.
		if s.stale(now) {
			a.quietRelease(now)
		}
		if ev.Momentum {
			if s.down {
				a.releaseSwipe(now, now, true) // Momentum means the fingers are already up.
			}
			switch s.kind {
			case swipePan:
				r.scrollPan(s.along(ev.DX, ev.DY))
			case swipePage:
			default:
				return false
			}
			return true
		}
		if !s.down && (ev.DX != 0 || ev.DY != 0) {
			a.beginSwipe(false, now)
		}
	}
	if !s.down || ev.DX == 0 && ev.DY == 0 {
		return s.kind != swipePass // macOS sends ScrollBegan before any movement.
	}
	s.last = now
	switch s.kind {
	case swipeOpen:
		s.sumX, s.sumY = s.sumX+ev.DX, s.sumY+ev.DY
		if r.end == nil && r.zoom > 1 {
			s.kind = swipePan
			r.scrollPan(s.sumX, s.sumY)
		} else if math.Hypot(float64(s.sumX), float64(s.sumY)) >= swipeLock {
			a.lockSwipe(now)
		}
	case swipePan:
		r.scrollPan(s.along(ev.DX, ev.DY))
	case swipePage:
		d := -ev.DX
		if s.vertical() {
			d = -ev.DY
		}
		s.follow(d, now)
	}
	return s.kind != swipePass
}

// beginSwipe resolves any earlier gesture that never reported release, using its last movement as the lift time.
func (a *app) beginSwipe(phased bool, now time.Time) {
	a.reader.resetWheel()
	s := &a.reader.swipe
	if s.down {
		a.releaseSwipe(s.last, now, true)
	}
	s.down, s.phased, s.kind, s.axis, s.sumX, s.sumY, s.moves = true, phased, swipeOpen, axisFree, 0, 0, s.moves[:0]
}

// lockSwipe chooses an axis and gesture kind, then applies the movement accumulated so far.
func (a *app) lockSwipe(now time.Time) {
	r := a.reader
	s := &r.swipe
	s.axis = axisX
	if math.Abs(float64(s.sumY)) > math.Abs(float64(s.sumX)) {
		s.axis = axisY
	}
	dx, dy := s.along(s.sumX, s.sumY)
	switch {
	case r.end == nil && r.overflows() && r.canPan(dx, dy):
		s.kind = swipePan
		r.scrollPan(dx, dy)
	case s.vertical() && !a.cfg.swipeVertical():
		s.kind = swipePass
		if r.end == nil && r.overflows() {
			s.kind = swipePan // At the pan limit, consume the gesture without turning or passing it through.
		}
	default:
		// Finish an earlier settle transition before tracking a new turn. This caps displacement at one stride,
		// so only the current screen and one neighbor are needed and the decision uses only the new gesture.
		r.stopSlide()
		if r.end == nil && r.seesEnd() {
			last := r.path[len(r.path)-1]
			if r.onward(last).kind == onEnd && a.endState(last) == endKnown {
				s.preview = &readerEnd{last: last}
			}
		}
		s.kind = swipePage
		s.follow(-dx-dy, now)
	}
}

// quietRelease uses the last movement time for a release inferred from silence, not the later timeout time.
// The quiet interval exceeds swipeSample, so using the timeout time would discard all flick samples.
func (a *app) quietRelease(now time.Time) {
	s := &a.reader.swipe
	a.releaseSwipe(s.last, now, true)
}

// releaseSwipe decides the turn using distance and velocity at lifted, and starts settling at now.
// If commit is false, cancel the turn and only settle back.
func (a *app) releaseSwipe(lifted, now time.Time, commit bool) {
	r := a.reader
	s := &r.swipe
	s.down, s.phased, s.sumX, s.sumY = false, false, 0, 0
	if s.kind != swipePage {
		return
	}
	vertical := s.vertical()
	shown := r.band(s.drag, vertical)
	delta := 0
	if commit {
		delta = r.swipeTurn(s.drag, s.speed(lifted), vertical)
	}
	stride := r.stride(vertical)
	from, out := shown/stride, shownScreen{}
	if delta != 0 {
		was := r.current()
		if was.end != nil && delta < 0 {
			a.resumeLastSpread()
		} else {
			a.turn(delta)
		}
		if r.current().id != was.id {
			// Start the incoming screen at the position where it was already visible.
			from += float32(r.nextSide(vertical) * delta)
			out = r.remember(was)
		}
	}
	s.drag, s.moves = 0, s.moves[:0]
	if from != 0 && !a.reduceMotion {
		s.from, s.at, s.slideY, s.out = from, now, vertical, out
	}
}

// swipeTurn accepts a drag of at least swipeCommit strides or a forward flick meeting both minimums. A release back at swipeFlick/2 or faster vetoes either.
func (r *reader) swipeTurn(drag, speed float32, vertical bool) int {
	if drag == 0 {
		return 0
	}
	toward := speed * sign(drag)
	dist := float32(math.Abs(float64(drag)))
	switch {
	case toward <= -swipeFlick/2:
		return 0
	case dist >= r.stride(vertical)*swipeCommit, toward >= swipeFlick && dist >= swipeFlickMin:
		return r.revealed(drag, vertical)
	}
	return 0
}

// yieldSwipe settles back when a pinch or modifier-wheel zoom takes over; remaining scroll for that gesture pans instead of turning.
func (a *app) yieldSwipe(now time.Time) {
	r := a.reader
	r.resetWheel()
	s := &r.swipe
	if !s.following() {
		return
	}
	if off, _ := r.shift(now, a.reduceMotion); off != 0 {
		s.from, s.at, s.slideY, s.out = off/r.stride(s.vertical()), now, s.vertical(), shownScreen{}
	}
	s.kind, s.axis, s.drag = swipePan, axisFree, 0
}

// scrollPan returns whether the image moved. At base zoom, map vertical-only scroll to horizontal reading direction if the image fits vertically.
func (r *reader) scrollPan(dx, dy float32) bool {
	if _, h := r.shownSize(); r.zoom == 1 && h <= r.viewH+0.5 && dx == 0 {
		dx, dy = dy, 0
		if r.mode == "rtl" {
			dx = -dx
		}
	}
	x, y := r.panX, r.panY
	r.panX, r.panY = r.panX-dx, r.panY-dy
	r.clampPan()
	return x != r.panX || y != r.panY
}

// canPan checks whether the requested pan would move the image without keeping the new position.
func (r *reader) canPan(dx, dy float32) bool {
	x, y := r.panX, r.panY
	moved := r.scrollPan(dx, dy)
	r.panX, r.panY = x, y
	return moved
}

func sign(v float32) float32 {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

// screenID uses the first page's key and its split half (-1 for unsplit), so a screen's elements survive a swipe turn.
type screenID [3]int

// pageScreen is a rendered viewport. k is zero for the current screen or ±1 for a revealed neighbor, with right or down positive.
type pageScreen struct {
	end    *readerEnd
	id     screenID
	sp     []int
	halved bool
	half   int
	k      int
}

func (r *reader) screenOf(sp []int, halved bool, half int) pageScreen {
	k := r.key(r.pages[sp[0]])
	id := screenID{k[0], k[1], -1}
	if halved {
		id[2] = half
	}
	return pageScreen{id: id, sp: sp, halved: halved, half: half}
}

var completionID = screenID{0, 0, -2}

func completionScreen(e *readerEnd) pageScreen { return pageScreen{id: completionID, end: e} }

func (r *reader) current() pageScreen {
	if r.end != nil {
		return completionScreen(r.end)
	}
	return r.spreadScreen()
}

func (r *reader) spreadScreen() pageScreen { return r.screenOf(r.spread(), r.halved(), r.half) }

func (r *reader) screenAt(t turnTarget) pageScreen {
	return r.screenOf(pickSpreadStitched(r.pages, r.double(), r.cfg.offsetFirst(), r.stitchFn(), t.index, t.pin), r.splits(t.index), t.half)
}

// screens draws the current screen and, during a swipe, the visible neighboring screen if available.
func (r *reader) screens(now time.Time, reduce bool) []pageScreen {
	out := []pageScreen{r.current()}
	vertical := r.swipe.shownVertical()
	off, _ := r.shift(now, reduce)
	if off == 0 {
		return out
	}
	n, ok := r.recall(r.swipe.out)
	if r.swipe.following() || (len(r.swipe.out.pages) == 0 && r.swipe.out.end == nil) {
		n, ok = r.neighbor(off, vertical)
	}
	if ok {
		n.k = -int(sign(off))
		out = append(out, n)
	}
	return out
}

// slots returns the rendered pages of a screen in visual left-to-right order.
func (r *reader) slots(s pageScreen) []pageSlot {
	out := make([]pageSlot, 0, len(s.sp))
	for _, i := range s.sp {
		q := r.pages[i]
		p := pageSlot{at: r.key(q), image: q.image, failed: q.err != nil, halved: s.halved}
		if s.halved {
			p.half = s.half
		}
		out = append(out, p)
	}
	if r.mode == "rtl" {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}
