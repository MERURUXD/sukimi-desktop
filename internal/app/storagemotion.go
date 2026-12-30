package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// The storage bar keeps its motion here, outside the view: opening a category remakes the page, and the bar must go on from the frame before.
// Springs carry their velocity, so going back halfway, a late count, or clearing a cache on the way all continue from what is on screen.

const (
	storageBarH     = 124
	storageBarGap   = 1  // Half the gap between two blocks.
	storageBarMin   = 10 // A tiny category stays visible and clickable.
	storageBarSlim  = 24 // Below this width a category is too narrow for the camera to zoom into.
	storageRowAt    = 60 * time.Millisecond
	storageRowStep  = 40 * time.Millisecond
	storageRowIn    = 260 * time.Millisecond
	storageRowRise  = 8
	storageSweepDur = 1100 * time.Millisecond
	// A rebuild remakes the bar within one frame. After a longer absence it opens again.
	storageBarAway = 100 * time.Millisecond
	storageStep    = 4 * time.Millisecond
	storageMaxStep = 2 * time.Second
)

// storageLeaf is one measured folder.
type storageLeaf struct{ path, label string }

// storagePart is a category of the overview, with a page of its own.
type storagePart struct {
	page, label string
	cache       bool // Can be rebuilt after clearing.
	leaves      []storageLeaf
}

// storageSpring moves x to t. response is the period in seconds of the undamped spring, and damping 1 does not overshoot.
type storageSpring struct {
	x, v, t, response, damping float64
	span                       float64 // How far the last change took it.
}

func (s *storageSpring) step(dt float64) {
	w := 2 * math.Pi / s.response
	s.v += (w*w*(s.t-s.x) - 2*s.damping*w*s.v) * dt
	s.x += s.v * dt
}

func (s *storageSpring) settle() { s.x, s.v = s.t, 0 }

// rest snaps to the target once within eps of it, and reports whether the spring stands still.
func (s *storageSpring) rest(eps float64) bool {
	if math.Abs(s.x-s.t) > eps || math.Abs(s.v) > eps*20 {
		return false
	}
	s.settle()
	return true
}

type storageMotion struct {
	zoom  storageSpring // 0 shows every category, 1 only focus.
	open  storageSpring // How far the bar is spread, which follows the share of folders counted.
	sizes map[string]*storageSpring
	lit   map[string]*storageSpring // Opacity of blocks while another one is pointed at.
	held  map[string]float64        // What a category had before it was emptied, for its last block to shrink from.

	page        string // The page shown.
	focus, next string // The category zoomed into, and the one to go to once the bar is back.
	hover       string // A page in the overview, or a folder within a category.
	fromBar     bool

	now     time.Time
	enterAt time.Time // The overview's rows rise from here.
	drillAt time.Time // The rows of a page reached within Storage rise from here.
	sweepAt time.Time
	busy    time.Time
	moving  bool
	slow    bool // The entrance opens slower than later changes move.

	// Where the names show in the window, kept from one page to the next for the name to fly between.
	titleAt ui.Rect
	rowAt   map[string]ui.Rect

	views int
	gone  time.Time
}

func (m *storageMotion) size(path string) *storageSpring {
	s := m.sizes[path]
	if s == nil {
		if m.sizes == nil {
			m.sizes = map[string]*storageSpring{}
		}
		s = &storageSpring{response: 0.5, damping: 0.92}
		m.sizes[path] = s
	}
	return s
}

func (m *storageMotion) light(key string) *storageSpring {
	s := m.lit[key]
	if s == nil {
		if m.lit == nil {
			m.lit = map[string]*storageSpring{}
		}
		s = &storageSpring{x: 1, t: 1, response: 0.2, damping: 1}
		m.lit[key] = s
	}
	return s
}

func (m *storageMotion) until(t time.Time) {
	if t.After(m.busy) {
		m.busy = t
	}
}

// mount starts showing page. Coming from elsewhere plays the entrance; another page of Storage zooms.
func (m *storageMotion) mount(page string, now time.Time) {
	m.fromBar = false
	arrival := m.views == 0 && (m.gone.IsZero() || now.Sub(m.gone) > storageBarAway)
	m.views++
	m.wake(now)
	m.zoom.response, m.zoom.damping = 0.44, 1
	m.open.response, m.open.damping = 0.72, 1
	switch {
	case arrival:
		m.now, m.busy, m.sweepAt, m.drillAt = now, now, time.Time{}, time.Time{}
		m.page, m.focus, m.next, m.hover = page, page, "", ""
		m.zoom.t = float64(boolF(page != ""))
		m.zoom.settle()
		m.open.x, m.open.v = 0, 0
		m.held = nil
		for _, s := range m.sizes {
			s.x, s.v, s.span = 0, 0, s.t
		}
		m.slow, m.enterAt = true, now
		m.until(now.Add(storageRowAt + 6*storageRowStep + storageRowIn))
	case page != m.page:
		m.page, m.hover = page, ""
		m.enterAt, m.drillAt = time.Time{}, now
		m.until(now.Add(storageRowAt + storageRowIn))
		switch {
		case page == "":
			m.next, m.zoom.t = "", 0
		case page == m.focus || m.focus == "" || m.zoom.x < 0.02:
			m.focus, m.next, m.zoom.t = page, "", 1
		default:
			m.next, m.zoom.t = page, 0
		}
	}
}

// wake runs before the springs start again. Time that passed at rest does not count as motion.
func (m *storageMotion) wake(now time.Time) {
	if !m.moving {
		m.now, m.moving = now, true
	}
}

func (m *storageMotion) unmount(now time.Time) {
	m.views--
	m.gone = now
}

// measure sets where the sizes head. shown has the last known size of each folder, negative when it cannot be read.
func (m *storageMotion) measure(parts []storagePart, shown map[string]int64) {
	known, all := 0, 0
	for _, p := range parts {
		m.light(p.page)
		var was, sum, left float64
		for _, l := range p.leaves {
			n, ok := shown[l.path]
			all++
			known += b2i(ok)
			m.light(l.path)
			s := m.size(l.path)
			was += s.t
			left += s.x
			if t := float64(max(n, 0)); t != s.t {
				s.t, s.span = t, math.Abs(t-s.x)
			}
			sum += s.t
			if m.slow {
				s.response, s.damping = 0.72, 1
			}
		}
		switch {
		case sum > 0:
			delete(m.held, p.page)
		case was > 0:
			if m.held == nil {
				m.held = map[string]float64{}
			}
			m.held[p.page] = left
		}
	}
	m.open.t = 0
	if all > 0 {
		m.open.t = float64(known) / float64(all)
	}
}

// point dims every block but key. An empty key lights them all.
func (m *storageMotion) point(key string, fromBar bool) {
	m.hover, m.fromBar = key, fromBar && key != ""
}

// advance moves to now and reports whether anything still moves.
func (m *storageMotion) advance(now time.Time, reduce bool) bool {
	dt := min(max(now.Sub(m.now), 0), storageMaxStep)
	m.now = now
	for k, s := range m.lit {
		s.t = 1
		if m.hover != "" && k != m.hover {
			s.t = 0.4
		}
	}
	if reduce {
		if m.next != "" {
			m.focus, m.next, m.zoom.t = m.next, "", 1
		}
		m.zoom.settle()
		m.open.settle()
		for _, s := range m.sizes {
			s.settle()
		}
		for _, s := range m.lit {
			s.settle()
		}
		m.enterAt, m.drillAt, m.sweepAt, m.busy = time.Time{}, time.Time{}, time.Time{}, now
		m.finish()
		m.moving = false
		return false
	}
	for ; dt > 0; dt -= storageStep {
		h := min(dt, storageStep).Seconds()
		m.zoom.step(h)
		m.open.step(h)
		for _, s := range m.sizes {
			s.step(h)
		}
		for _, s := range m.lit {
			s.step(h)
		}
		if m.next != "" && m.zoom.x < 0.02 {
			m.focus, m.next, m.zoom.t = m.next, "", 1
		}
	}
	still := m.zoom.rest(0.0008)
	still = m.open.rest(0.0008) && still
	var total float64
	for _, s := range m.sizes {
		total += s.t
	}
	for _, s := range m.sizes {
		still = s.rest(max(min(total*0.0004, s.span*0.004), 1)) && still // A small folder fills its own page, where a snap would show.
	}
	for _, s := range m.lit {
		still = s.rest(0.01) && still
	}
	if still {
		m.finish()
	}
	m.moving = !still || now.Before(m.busy)
	return m.moving
}

// finish runs once the springs stand still.
func (m *storageMotion) finish() {
	if m.zoom.t == 0 {
		m.focus = ""
	}
	if m.open.t < 1 {
		return
	}
	m.slow = false
	for _, s := range m.sizes {
		s.response, s.damping = 0.5, 0.92
	}
}

// flying reports whether the name of page is on its way between its row and the title.
func (m *storageMotion) flying(page string) bool {
	return m.focus == page && page != "" && m.zoom.x != 0 && m.zoom.x != 1
}

// titled reports whether the title of the open page has landed.
func (m *storageMotion) titled() bool { return m.page == "" || m.focus == m.page && m.zoom.x == 1 }

// sum adds up a category as it shows now, or the size it heads for.
func (m *storageMotion) sum(p storagePart, target bool) (n float64) {
	for _, l := range p.leaves {
		if s := m.sizes[l.path]; s != nil {
			if target {
				n += s.t
			} else {
				n += max(s.x, 0)
			}
		}
	}
	return n
}

// total is the number beside the title: everything in the overview, turning into the category's share on the way in.
func (m *storageMotion) total(parts []storagePart) (now, target float64) {
	var all, allT, one, oneT float64
	for _, p := range parts {
		n, t := m.sum(p, false), m.sum(p, true)
		all, allT = all+n, allT+t
		if p.page == m.focus {
			one = n
		}
		if p.page == m.page {
			oneT = t
		}
	}
	if m.page != "" {
		allT = oneT
	}
	return all + (one-all)*float64(clamp01(float32(m.zoom.x))), allT
}

// rowIn is the progress of row i of the overview, or of a page's rows when i is negative.
func (m *storageMotion) rowIn(i int) float32 {
	at, wait := m.enterAt, storageRowAt+time.Duration(max(i, 0))*storageRowStep
	if !m.drillAt.IsZero() {
		at, wait = m.drillAt, storageRowAt
	}
	if at.IsZero() {
		return 1
	}
	return kitEaseOut(clamp01(float32(m.now.Sub(at)-wait) / float32(storageRowIn)))
}

// captionIn fades in the line under the title after another page of Storage. The entrance leaves it alone.
func (m *storageMotion) captionIn() float32 {
	switch {
	case m.drillAt.IsZero():
		return 1
	case m.page != "": // The name flies past it on the way to the title.
		if m.focus != m.page {
			return 0
		}
		return clamp01(float32(m.zoom.x-0.9) / 0.1)
	}
	return m.rowIn(-1)
}

// sweep starts one pass of light over the bar, which tells that a refresh began while the old sizes stay.
func (m *storageMotion) sweep(now time.Time) {
	m.sweepAt = now
	m.until(now.Add(storageSweepDur))
}

// storageBlock is one solid piece of the bar.
type storageBlock struct {
	part   int
	leaf   int     // The folder it shows, or -1 for the whole category.
	x, w   float32 // Within the bar, which clips it.
	from   float32 // Left edge of the category, to which stripes align.
	rl, rr float32
	step   float32 // How far it takes the second shade of its category.
	alpha  float32
}

// storageLabel is the name on a block. full is the width it settles at, so a name keeps one orientation while the bar opens.
type storageLabel struct {
	part, leaf int
	x, w, full float32
	alpha      float32
}

func (b storageBlock) key(parts []storagePart) string {
	if b.leaf < 0 {
		return parts[b.part].page
	}
	return parts[b.part].leaves[b.leaf].path
}

// layout places the blocks in a bar of width w. The camera zooms at a constant rate from the whole bar to the focused category.
func (m *storageMotion) layout(parts []storagePart, w float32) (blocks []storageBlock, labels []storageLabel) {
	W := float64(w)
	if W <= 0 || len(parts) == 0 {
		return nil, nil
	}
	unit := func(n float64) float64 { return min(max(n, 0), 1) }
	mixed := func(a, b, k float64) float64 { return a + (b-a)*k }
	const mb = 1 << 20
	live, all := make([]float64, len(parts)), 0.0
	for i, p := range parts {
		live[i] = m.sum(p, false)
		all += live[i]
	}
	all = max(all, 1)
	widths, over, big := make([]float64, len(parts)), -W, 0.0
	for i, n := range live {
		widths[i] = max(W*n/all, storageBarMin*unit(n/(4*mb)))
		over += widths[i]
		if widths[i] > 4*storageBarMin {
			big += widths[i]
		}
	}
	open := unit(m.open.x)
	for i := range widths {
		if over > 0 && big > 0 && widths[i] > 4*storageBarMin {
			widths[i] -= over * widths[i] / big
		}
		widths[i] *= open
	}
	starts, at, focus := make([]float64, len(parts)), 0.0, -1
	for i, n := range widths {
		starts[i] = at
		at += n
		if parts[i].page == m.focus {
			focus = i
		}
	}
	p := m.zoom.x
	t := unit(p)
	scale, left, bw, kept, others, push := 1.0, 0.0, W, 1.0, 1.0, 0.0
	if focus >= 0 && p > 0 {
		bw = min(max(6, widths[focus]), W)
		switch held, size := m.held[m.focus], m.sum(parts[focus], true); {
		case held > 0:
			kept = unit(live[focus] / held)
		case size > 0:
			kept = unit(live[focus] / min(size, mb))
		default: // Never had anything.
			kept = 0
		}
		// An empty or tiny category has no width to zoom to. Move a little instead and let its neighbors fade, or they would rush past, and stay in view beside it.
		if slim := max(unit((2*storageBarSlim-2*widths[focus])/storageBarSlim), 1-kept); slim > 0 {
			others = 1 - t
			bw = max(bw, W*0.25*slim)
		}
		vw := W * math.Pow(bw/W, p)
		scale = W / vw
		if W-bw > 1 {
			left = starts[focus] * (W - vw) / (W - bw)
		}
	}
	for ci, part := range parts {
		x0, x1 := (starts[ci]-left)*scale+push, (starts[ci]+widths[ci]-left)*scale+push
		mine := ci == focus && t > 0
		if mine {
			// It ends up as wide as the bar, however little it has, and shrinks with what is left once emptied. What follows moves along.
			end := mixed(x1, x0+bw*scale*kept, t)
			push = end - x1
			x1 = x0 + (end-x0)*mixed(1, open, t) // Arriving on a page opens it from the left, like the overview.
		}
		alpha, shown := others, others
		if mine {
			shown = 1
			alpha = unit(1 - t*3)
		}
		if alpha > 0 {
			labels = append(labels, storageLabel{part: ci, leaf: -1, x: float32(x0), w: float32(x1 - x0), full: float32((x1 - x0) / max(open, 0.01)), alpha: float32(alpha)})
		}
		add := func(b storageBlock, lx, rx float64) (float32, float32) {
			lx, rx = max(lx, -3000), min(rx, W+3000)
			if rx-lx > 0.2 && lx < W && rx > 0 && shown > 0 {
				b.part, b.x, b.w, b.from, b.alpha = ci, float32(lx), float32(rx-lx), float32(x0), float32(shown)
				blocks = append(blocks, b)
			}
			return float32(lx), float32(rx - lx)
		}
		if !mine {
			add(storageBlock{leaf: -1, rl: settingsTileR, rr: settingsTileR}, x0+storageBarGap, x1-storageBarGap)
			continue
		}
		shares, sum := make([]float64, len(part.leaves)), 0.0
		for i, l := range part.leaves {
			n := max(m.size(l.path).x, 0)
			shares[i] = max(n/max(live[ci], 1), 0.05*unit(n/(2*mb)))
			sum += shares[i]
		}
		x := x0
		for i, l := range part.leaves {
			wd := (x1 - x0) * shares[i] / max(sum, 1e-9)
			first, last := i == 0, i == len(part.leaves)-1
			// The seams open on the way in. Until then neighbors overlap a little, or the canvas would shine through.
			ga, gb := mixed(-0.6, storageBarGap, t), storageBarGap*t
			rl, rr := settingsTileR*t, settingsTileR*t
			if first {
				ga, rl = storageBarGap, settingsTileR
			}
			if last {
				gb, rr = storageBarGap, settingsTileR
			}
			lx, lw := add(storageBlock{leaf: i, rl: float32(rl), rr: float32(rr), step: float32(t) * float32(i%2)}, x+ga, x+wd-gb)
			if k := unit((t-0.45)*2.5) * unit(m.size(l.path).x/(1.5*mb)); k > 0 {
				labels = append(labels, storageLabel{part: ci, leaf: i, x: lx, w: lw, full: lw, alpha: float32(k)})
			}
			x += wd
		}
	}
	return blocks, labels
}
