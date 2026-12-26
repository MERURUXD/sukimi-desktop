package app

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Trend bars.

type rsBarKind uint8

const (
	rsBarEmpty   rsBarKind = iota // No value for the selected metric.
	rsBarValue                    // Positive value.
	rsBarUntimed                  // Reading with no recorded duration in the time metric.
	rsBarFuture                   // Future bucket.
)

// rsBars describes the time bucket, visual kind, value, and scale for a period's bars.
type rsBars struct {
	rng    readstats.Range
	metric int
	bs     []readstats.Bucket
	kinds  []rsBarKind
	vals   []float64
	top    float64
	axis   string
}

func (a *app) rsBarsOf(m locales.Messages, p *readStatsPage, per readstats.Period, metric int) *rsBars {
	s := &rsBars{rng: per.Range, metric: metric, bs: p.book.Buckets(per, a.now)}
	most := 0.0
	for _, b := range s.bs {
		v := rsValue(b, metric)
		k := rsBarValue
		switch {
		case b.Future:
			k = rsBarFuture
		case v <= 0 && metric == 0 && b.UntimedDays > 0:
			k = rsBarUntimed
		case v <= 0:
			k = rsBarEmpty
		}
		s.kinds = append(s.kinds, k)
		s.vals = append(s.vals, v)
		most = max(most, v)
	}
	switch metric {
	case 1:
		s.top = readstats.NiceTop(most)
		s.axis = m.HomeChapters(int(s.top))
	case 2:
		s.top = readstats.NiceTop(most)
		s.axis = m.StatsPages(int(s.top))
	default:
		s.top = readstats.NiceMinutes(most)
		s.axis = m.StatsAxisMinutes(int(s.top))
		if s.top >= 120 {
			s.axis = m.StatsAxisHours(int(s.top / 60))
		}
	}
	return s
}

// height scales bar i to plot height H, using fixed markers for untimed and empty buckets.
func (s *rsBars) height(i int, H float32) float32 {
	switch s.kinds[i] {
	case rsBarValue:
		if s.top <= 0 {
			return 3
		}
		return max(3, float32(s.vals[i]/s.top)*H)
	case rsBarUntimed:
		return 0.35 * H
	}
	return 3
}

// has marks positive or untimed bars that can contribute to a merge.
func (s *rsBars) has(i int) bool { return s.kinds[i] == rsBarValue || s.kinds[i] == rsBarUntimed }

// rsSlot computes the side inset for each of n bars across plot width W.
func rsSlot(n int, W float32) float32 {
	gap := float32(6)
	if n > 12 {
		gap = 3
	}
	slot := W / float32(n)
	bw := max(2, min(rsBarMaxW, slot-gap))
	return max(0, (slot-bw)/2)
}

// rsBarDraw describes a bar in one frame: x and w are fractions of plot width, and pad is the pixel inset on each side.
// rl and rr are corner-radius factors. Interior edges straighten as bars merge.
type rsBarDraw struct {
	x, w, pad, h, o float32
	rl, rr          float32
	kind            rsBarKind
	hot, opaque     bool
	span            [2]int64 // Start and end Unix seconds identify the bar across interrupted transitions.
}

func rsSpanOf(b readstats.Bucket) [2]int64 { return [2]int64{b.Start.Unix(), b.End.Unix()} }

func rsSteady(s *rsBars, W, H float32, hover int, grow func(i int) float32) []rsBarDraw {
	n := len(s.bs)
	pad := rsSlot(n, W)
	out := make([]rsBarDraw, n)
	for i := range n {
		h := s.height(i, H)
		if grow != nil {
			h *= grow(i)
		}
		out[i] = rsBarDraw{span: rsSpanOf(s.bs[i]), x: float32(i) / float32(n), w: 1 / float32(n), pad: pad, h: h, o: 1, rl: 1, rr: 1, kind: s.kinds[i], hot: i == hover}
	}
	return out
}

// rsRelation aligns bars by time: equal spans morph directly, and containment determines which bars merge or split.
// Unmatched bars follow the same viewport transform, exiting when zooming in and entering when zooming out.
type rsRelation struct {
	cOf, pOf     []int
	kidsN, kidsO [][]int
	hit          []bool
	a, b         float32 // Viewport transform from old x to new x: a*x + b.
}

func (g *rsRelation) f(x float32) float32  { return g.a*x + g.b }
func (g *rsRelation) fi(x float32) float32 { return (x - g.b) / g.a }

func rsInside(x, y readstats.Bucket) bool { return !x.Start.Before(y.Start) && !x.End.After(y.End) }
func rsSame(x, y readstats.Bucket) bool   { return x.Start.Equal(y.Start) && x.End.Equal(y.End) }

func rsRelate(O, N *rsBars) *rsRelation {
	nO, nN := len(O.bs), len(N.bs)
	g := &rsRelation{cOf: make([]int, nO), pOf: make([]int, nN), kidsN: make([][]int, nN), kidsO: make([][]int, nO), hit: make([]bool, nN)}
	for i, o := range O.bs {
		g.cOf[i] = -1
		for j, n := range N.bs {
			if rsInside(o, n) {
				g.cOf[i] = j
				break
			}
		}
	}
	for j, n := range N.bs {
		g.pOf[j] = -1
		for i, o := range O.bs {
			if rsInside(n, o) && !rsSame(n, o) {
				g.pOf[j] = i
				break
			}
		}
	}
	for i, c := range g.cOf {
		if c < 0 {
			continue
		}
		if rsSame(O.bs[i], N.bs[c]) {
			g.hit[c] = true
		} else {
			g.kidsN[c] = append(g.kidsN[c], i)
		}
	}
	for j, i := range g.pOf {
		if i >= 0 {
			g.kidsO[i] = append(g.kidsO[i], j)
		}
	}
	var invO, invN []int
	for i := range nO {
		if g.cOf[i] >= 0 || len(g.kidsO[i]) > 0 {
			invO = append(invO, i)
		}
	}
	for j := range nN {
		if g.hit[j] || len(g.kidsN[j]) > 0 || g.pOf[j] >= 0 {
			invN = append(invN, j)
		}
	}
	span := func(ix []int, n int) (float32, float32) {
		if len(ix) == 0 {
			return 0, 1
		}
		return float32(ix[0]) / float32(n), float32(ix[len(ix)-1]+1) / float32(n)
	}
	o0, o1 := span(invO, nO)
	n0, n1 := span(invN, nN)
	g.a = 1
	if o1 > o0 {
		g.a = (n1 - n0) / (o1 - o0)
	}
	if g.a <= 0 {
		g.a = 1
	}
	g.b = n0 - g.a*o0
	return g
}

// rsMorph draws a range zoom at elapsed time el. Reading bars first adopt the merged height and then move together;
// empty and future bars narrow and fade at their old heights. On a split, each bar grows from the original height to its own.
func rsMorph(O, N *rsBars, g *rsRelation, el, dur time.Duration, W, H float32) []rsBarDraw {
	nO, nN := len(O.bs), len(N.bs)
	padO, padN := rsSlot(nO, W), rsSlot(nN, W)
	t := float32(el) / float32(dur)
	k := kitEaseOut(clamp01(t))
	kM := kitEaseOut(clamp01(t / 0.55))
	done := el >= dur
	ov := 1 / W
	type span struct{ x, w float32 }
	R := func(i, n int) span { return span{float32(i) / float32(n), 1 / float32(n)} }
	// Divide the merged bar's visible width among its pieces. Preserve outer corners and straighten interior edges so the pieces join cleanly.
	slice := func(p span, pad float32, q, K int) span {
		pp := pad / W
		ix, iw := p.x+pp, p.w-2*pp
		w := iw / float32(K)
		if q < K-1 {
			w += ov
		}
		return span{ix + float32(q)/float32(K)*iw, w}
	}
	gapAt := func(p span, pad float32, q, K int) span {
		pp := pad / W
		return span{p.x + pp + float32(q)/float32(K)*(p.w-2*pp), 0}
	}
	sideR := func(q, K int, u float32) (float32, float32) {
		l, r := u, u
		if q == 0 {
			l = 1
		}
		if q == K-1 {
			r = 1
		}
		return l, r
	}
	// Only bars with reads fill the merged bar; other bars collapse to the seam at their relative position. If all are empty, use every bar.
	seat := func(B *rsBars, ks []int, x int) (q, K int, empty bool) {
		var fs []int
		for _, y := range ks {
			if B.has(y) {
				fs = append(fs, y)
			}
		}
		if len(fs) == 0 {
			fs = ks
		}
		for i, y := range fs {
			if y == x {
				return i, len(fs), false
			}
		}
		for _, y := range fs {
			if y < x {
				q++
			}
		}
		return q, len(fs), true
	}
	pick := func(a, b rsBarKind) rsBarKind {
		if k < 0.5 {
			return a
		}
		return b
	}
	var out []rsBarDraw
	for i := range nO {
		a, c := R(i, nO), g.cOf[i]
		hO := O.height(i, H)
		switch {
		case c >= 0 && rsSame(O.bs[i], N.bs[c]):
			b := R(c, nN)
			out = append(out, rsBarDraw{span: rsSpanOf(O.bs[i]), x: rsLerp(a.x, b.x, k), w: rsLerp(a.w, b.w, k), pad: rsLerp(padO, padN, k), h: rsLerp(hO, N.height(c, H), k),
				o: 1, rl: 1, rr: 1, kind: pick(O.kinds[i], N.kinds[c])})
		case c >= 0:
			q, K, empty := seat(O, g.kidsN[c], i)
			if empty {
				z := gapAt(R(c, nN), padN, q, K)
				out = append(out, rsBarDraw{span: rsSpanOf(O.bs[i]), x: rsLerp(a.x, z.x, k), w: rsLerp(a.w, z.w, k), pad: rsLerp(padO, 0, k), h: hO,
					o: 1 - clamp01(t/0.6), rl: 1, rr: 1, kind: O.kinds[i]})
				continue
			}
			z := slice(R(c, nN), padN, q, K)
			o := float32(1)
			if done {
				o = 0
			}
			l, r := sideR(q, K, 1-k)
			out = append(out, rsBarDraw{span: rsSpanOf(O.bs[i]), x: rsLerp(a.x, z.x, k), w: rsLerp(a.w, z.w, k), pad: rsLerp(padO, 0, k), h: rsLerp(hO, N.height(c, H), kM),
				o: o, rl: l, rr: r, kind: pick(O.kinds[i], N.kinds[c]), opaque: true})
		case len(g.kidsO[i]) > 0:
			// Draw the split via the child bars below.
		default:
			out = append(out, rsBarDraw{span: rsSpanOf(O.bs[i]), x: rsLerp(a.x, g.f(a.x), k), w: a.w * rsLerp(1, g.a, k), pad: padO * rsLerp(1, g.a, k), h: hO * (1 - k),
				o: 1 - clamp01(k/0.7), rl: 1, rr: 1, kind: O.kinds[i]})
		}
	}
	for j := range nN {
		if g.hit[j] {
			continue
		}
		b := R(j, nN)
		hN := N.height(j, H)
		switch {
		case len(g.kidsN[j]) > 0:
			if done {
				out = append(out, rsBarDraw{span: rsSpanOf(N.bs[j]), x: b.x, w: b.w, pad: padN, h: hN, o: 1, rl: 1, rr: 1, kind: N.kinds[j]})
			}
		case g.pOf[j] >= 0:
			i := g.pOf[j]
			q, K, empty := seat(N, g.kidsO[i], j)
			if empty {
				z := gapAt(R(i, nO), padO, q, K)
				out = append(out, rsBarDraw{span: rsSpanOf(N.bs[j]), x: rsLerp(z.x, b.x, k), w: rsLerp(z.w, b.w, k), pad: rsLerp(0, padN, k), h: hN,
					o: clamp01((t - 0.35) / 0.5), rl: 1, rr: 1, kind: N.kinds[j]})
				continue
			}
			z := slice(R(i, nO), padO, q, K)
			l, r := sideR(q, K, k)
			out = append(out, rsBarDraw{span: rsSpanOf(N.bs[j]), x: rsLerp(z.x, b.x, k), w: rsLerp(z.w, b.w, k), pad: rsLerp(0, padN, k), h: rsLerp(O.height(i, H), hN, k),
				o: 1, rl: l, rr: r, kind: pick(O.kinds[i], N.kinds[j]), opaque: true})
		default:
			out = append(out, rsBarDraw{span: rsSpanOf(N.bs[j]), x: rsLerp(g.fi(b.x), b.x, k), w: b.w * rsLerp(1/g.a, 1, k), pad: padN * rsLerp(1/g.a, 1, k), h: hN * k,
				o: clamp01(k / 0.4), rl: 1, rr: 1, kind: N.kinds[j]})
		}
	}
	return out
}

// rsRetarget starts from the frame actually visible when a range or metric change interrupts another one.
// Align by time span: merge contained bars, split enclosing bars, and transform unmatched bars as they shrink, fade, or grow in.
func rsRetarget(src []rsBarDraw, N *rsBars, el, dur time.Duration, W, H float32) []rsBarDraw {
	nN := len(N.bs)
	padN := rsSlot(nN, W)
	t := clamp01(float32(el) / float32(dur))
	k := kitEaseOut(t)
	kM := kitEaseOut(clamp01(t / 0.55))
	done := el >= dur
	ov := 1 / W
	pickKind := func(a, b rsBarKind) rsBarKind {
		if k < 0.5 {
			return a
		}
		return b
	}
	inside := func(x, y [2]int64) bool { return x[0] >= y[0] && x[1] <= y[1] }
	inner := func(b rsBarDraw) (float32, float32) { return b.x + b.pad/W, max(0, b.w-2*b.pad/W) }
	used := make([]bool, len(src))
	parent := make([]int, nN) // Source bar containing this target span, to split.
	kids := make([][]int, nN) // Source bars contained by this target span, to merge.
	for j, b := range N.bs {
		sp := rsSpanOf(b)
		parent[j] = -1
		for i, d := range src {
			if d.span != sp && inside(sp, d.span) && (parent[j] < 0 || d.o > src[parent[j]].o) {
				parent[j] = i
			}
		}
		if parent[j] >= 0 {
			used[parent[j]] = true
			continue
		}
		for i, d := range src {
			if inside(d.span, sp) {
				kids[j] = append(kids[j], i)
				used[i] = true
			}
		}
	}
	// Fit an approximate affine transform from matched bar positions and apply it to unmatched bars.
	var s0, s1, d0, d1 float32
	seen := false
	for j := range nN {
		var ix []int
		if parent[j] >= 0 {
			ix = []int{parent[j]}
		} else {
			ix = kids[j]
		}
		for _, i := range ix {
			x, w := src[i].x, src[i].w
			bx := float32(j) / float32(nN)
			if !seen {
				s0, s1, d0, d1, seen = x, x+w, bx, bx+1/float32(nN), true
				continue
			}
			s0, s1, d0, d1 = min(s0, x), max(s1, x+w), min(d0, bx), max(d1, bx+1/float32(nN))
		}
	}
	ca, cb := float32(1), float32(0)
	if seen && s1 > s0 && d1 > d0 {
		ca = (d1 - d0) / (s1 - s0)
		cb = d0 - ca*s0
	}
	var out []rsBarDraw
	for i, d := range src {
		if used[i] {
			continue
		}
		d.x, d.w, d.pad = rsLerp(d.x, ca*d.x+cb, k), d.w*rsLerp(1, ca, k), d.pad*rsLerp(1, ca, k)
		d.h *= 1 - k
		d.o *= 1 - clamp01(k/0.7)
		d.hot = false
		out = append(out, d)
	}
	for j := range nN {
		bx, bw := float32(j)/float32(nN), 1/float32(nN)
		hN := N.height(j, H)
		sp := rsSpanOf(N.bs[j])
		switch {
		case parent[j] >= 0:
			// Divide the old visible bar among the new bars, then grow each piece to its target position and height.
			pi := parent[j]
			var sib []int
			for y := range nN {
				if parent[y] == pi {
					sib = append(sib, y)
				}
			}
			q, K := 0, len(sib)
			for x, y := range sib {
				if y == j {
					q = x
				}
			}
			ix, iw := inner(src[pi])
			zw := iw / float32(K)
			if q < K-1 {
				zw += ov
			}
			zx := ix + float32(q)/float32(K)*iw
			l, r := float32(k), float32(k)
			if q == 0 {
				l = rsLerp(src[pi].rl, 1, k)
			}
			if q == K-1 {
				r = rsLerp(src[pi].rr, 1, k)
			}
			out = append(out, rsBarDraw{span: sp, x: rsLerp(zx, bx, k), w: rsLerp(zw, bw, k), pad: rsLerp(0, padN, k), h: rsLerp(src[pi].h, hN, k),
				o: rsLerp(src[pi].o, 1, k), rl: l, rr: r, kind: pickKind(src[pi].kind, N.kinds[j]), opaque: true})
		case len(kids[j]) > 0:
			// Raise or lower contained pieces to the target height as they join; replace them with the target bar when settled.
			if done {
				out = append(out, rsBarDraw{span: sp, x: bx, w: bw, pad: padN, h: hN, o: 1, rl: 1, rr: 1, kind: N.kinds[j]})
				continue
			}
			K := len(kids[j])
			iw := bw - 2*padN/W
			for q, i := range kids[j] {
				d := src[i]
				zw := iw / float32(K)
				if q < K-1 {
					zw += ov
				}
				zx := bx + padN/W + float32(q)/float32(K)*iw
				l, r := rsLerp(d.rl, 0, k), rsLerp(d.rr, 0, k)
				if q == 0 {
					l = rsLerp(d.rl, 1, k)
				}
				if q == K-1 {
					r = rsLerp(d.rr, 1, k)
				}
				hk := kM
				if K == 1 {
					hk = k
				}
				out = append(out, rsBarDraw{span: d.span, x: rsLerp(d.x, zx, k), w: rsLerp(d.w, zw, k), pad: rsLerp(d.pad, 0, k), h: rsLerp(d.h, hN, hk),
					o: rsLerp(d.o, 1, k), rl: l, rr: r, kind: pickKind(d.kind, N.kinds[j]), opaque: K > 1})
			}
		default:
			out = append(out, rsBarDraw{span: sp, x: rsLerp((bx-cb)/ca, bx, k), w: bw * rsLerp(1/ca, 1, k), pad: padN * rsLerp(1/ca, 1, k), h: hN * k,
				o: clamp01(k / 0.4), rl: 1, rr: 1, kind: N.kinds[j]})
		}
	}
	return out
}

// rsPaintBars draws bars in r from the bottom baseline, applying a shared fade alpha.
func rsPaintBars(pt *ui.Painter, r ui.Rect, bottom float32, bars []rsBarDraw, ink statsInk, alpha float32) {
	for _, b := range bars {
		o := b.o * alpha
		x := r.X + b.x*r.W + b.pad
		w := b.w*r.W - 2*b.pad
		if o < 0.01 || w <= 0.05 || b.h <= 0 {
			continue
		}
		bar := ui.Rect{X: x, Y: bottom - b.h, W: w, H: b.h}
		top, bot := min(2, w/2), float32(0)
		if b.kind == rsBarValue || b.kind == rsBarUntimed {
			top, bot = min(4, w/2), min(2, w/2)
		}
		radii := [4]float32{top * b.rl, top * b.rr, bot * b.rr, bot * b.rl}
		col := ink.soft
		if b.hot {
			col = ink.strong
		}
		switch b.kind {
		case rsBarFuture:
			pt.FillRadii(bar, radii, fadeColor(ink.faint, o))
		case rsBarEmpty:
			pt.FillRadii(bar, radii, fadeColor(ink.track, o))
		case rsBarUntimed:
			rsHatch(pt, bar, min(top*min(b.rl, b.rr), w/2), fadeColor(col, o), fadeColor(ink.faint, o))
		default:
			if b.opaque {
				col = rsOpaque(col, ink.card)
			}
			pt.FillRadii(bar, radii, fadeColor(col, o))
		}
	}
}

// rsBarLevel maps the old and new charts for a transition. Layer zero is current; subsequent layers are interrupted transitions.
type rsBarLevel struct {
	mo   *rsMotion
	O, N *rsBars
	g    *rsRelation
}

// rsBarChain builds the active transition and its still-rendered predecessors.
func (a *app) rsBarChain(m locales.Messages, p *readStatsPage, cur *rsBars, now time.Time) []rsBarLevel {
	mo := p.motion
	if !now.Before(p.busy) {
		return []rsBarLevel{{mo: &mo, N: cur}}
	}
	var ch []rsBarLevel
	N := cur
	for at := &mo; at != nil && N != nil; at = at.prev {
		L := rsBarLevel{mo: at, N: N}
		if at.kind == rsZoom || at.kind == rsFlip || at.kind == rsMetric {
			L.O = a.rsBarsOf(m, p, at.from.per, at.from.metric)
			if at.kind == rsZoom && at.prev == nil {
				L.g = rsRelate(L.O, L.N)
			}
		}
		ch = append(ch, L)
		N = L.O
	}
	return ch
}

// rsBarFrame draws transition layer lv at t. settled reports whether the chart has reached its resting frame.
func rsBarFrame(ch []rsBarLevel, lv int, t time.Time, W, H float32) (bars []rsBarDraw, settled bool) {
	L := ch[lv]
	mo := L.mo
	el := t.Sub(mo.at)
	switch {
	case mo.reduce:
	case mo.cuts(t) && lv+1 < len(ch):
		// Retarget from the previous transition's rendered frame at the interruption time.
		src, _ := rsBarFrame(ch, lv+1, mo.cut, W, H)
		k := mo.prog(t, 0, mo.dur())
		if mo.kind == rsFlip {
			d := float32(mo.dir)
			for _, b := range src {
				b.x -= d * k
				bars = append(bars, b)
			}
			for _, b := range rsSteady(L.N, W, H, -1, nil) {
				b.x += d * (1 - k)
				bars = append(bars, b)
			}
			return bars, false
		}
		return rsRetarget(src, L.N, t.Sub(mo.at), mo.dur(), W, H), false
	case L.g != nil && mo.kind == rsZoom && el < rsZoomDur:
		return rsMorph(L.O, L.N, L.g, el, rsZoomDur, W, H), false
	case L.O != nil && mo.kind == rsFlip && el < rsFlipDur:
		k := mo.prog(t, 0, rsFlipDur)
		d := float32(mo.dir)
		for _, b := range rsSteady(L.O, W, H, -1, nil) {
			b.x -= d * k
			bars = append(bars, b)
		}
		for _, b := range rsSteady(L.N, W, H, -1, nil) {
			b.x += d * (1 - k)
			bars = append(bars, b)
		}
		return bars, false
	case L.O != nil && mo.kind == rsMetric && el < rsMetricDur && len(L.O.bs) == len(L.N.bs):
		k := mo.prog(t, 0, rsMetricDur)
		bars = rsSteady(L.N, W, H, -1, nil)
		for i := range bars {
			bars[i].h = rsLerp(L.O.height(i, H), L.N.height(i, H), k)
		}
		return bars, false
	case mo.moves(rsEnter, t):
		return rsSteady(L.N, W, H, -1, func(i int) float32 {
			return mo.prog(t, rsBarAt+time.Duration(i)*enterColStep, enterCellIn)
		}), false
	}
	return rsSteady(L.N, W, H, -1, nil), true
}

// rsChart renders the trend; ch[0].N is the current target, reached from the previous period or an interrupted frame.
func (a *app) rsChart(m locales.Messages, p *readStatsPage, ch []rsBarLevel, h float32, ink statsInk, aria string) {
	cur, old, g := ch[0].N, ch[0].O, ch[0].g
	var pg *rsRelation // An interrupted zoom's viewport transform, used to fade old ticks at their last positions.
	if len(ch) > 1 {
		pg = ch[1].g
	}
	n := len(cur.bs)
	if n == 0 {
		return
	}
	mo := p.motion
	box := ui.Box().Key("chart").Style(style.Basis(h), style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Role(ui.RoleImage).Label(aria)
	size := box.Size()
	// The card's height glides as the sidebar brings it to another form, so the plot takes what there is.
	const plotTop = float32(rsChartTop)
	bottomOf := func(h float32) float32 { return h - rsTickH - rsTickGap }
	slot := func(w float32) float32 { return w / float32(n) }
	barTop := func(i int) float32 {
		bottom := bottomOf(size.Get().Height)
		return bottom - cur.height(i, bottom-plotTop)
	}
	hv := ui.NewSignal(-1)
	box.OnPointerMove(func(px, _ float32) {
		w := ui.Untrack(size.Get).Width
		if i := int(px / slot(w)); w > 0 && px >= 0 && i < n {
			hv.Set(i)
			return
		}
		hv.Set(-1)
	})
	box.OnHover(func(in bool) {
		if !in {
			hv.Set(-1)
		}
	})
	ui.Watch(hv.Get, func(_, _ int) { box.Repaint() })
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		plotBottom := bottomOf(r.H)
		H := plotBottom - plotTop
		for x := r.X; x < r.X+r.W; x += 8 {
			pt.Fill(ui.Rect{X: x, Y: r.Y + plotTop, W: min(4, r.X+r.W-x), H: 1}, ink.faint, 0)
		}
		pt.Fill(ui.Rect{X: r.X, Y: r.Y + plotBottom, W: r.W, H: 1}, ink.track, 0)
		now := pt.Now()
		bars, settled := rsBarFrame(ch, 0, now, r.W, H)
		if settled && !p.rsMovingAt(now) {
			if hot := hv.Peek(); hot >= 0 && hot < len(bars) {
				bars[hot].hot = true
			}
		}
		pt.Clip(r, 0, func() { rsPaintBars(pt, r, r.Y+plotBottom, bars, ink, mo.fade(now)) })
		if now.Before(p.busy) {
			pt.AnimationFrame()
		}
	})
	box.Children(func() {
		// Crossfade axis labels and ticks on range or metric changes instead of abruptly swapping scales.
		axisIn := func() float32 {
			now := p.rsTime()
			if old != nil && old.axis != cur.axis && (mo.moves(rsZoom, now) || mo.moves(rsMetric, now)) {
				d := rsZoomDur
				if mo.kind == rsMetric {
					d = rsMetricDur
				}
				return mo.prog(now, 0, d)
			}
			return 1
		}
		axis := func(text string, op func() float32) {
			ui.Text(text).Style(style.Position(style.Absolute), style.Right(0), style.Top(0), style.FontSize(fontSmall),
				style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), ui.LiveOpacity(op))
		}
		if old != nil && old.axis != cur.axis {
			ui.Show(func() bool { return mo.running(p.rsTime()) }, func() {
				axis(old.axis, func() float32 { return 1 - axisIn() })
			})
		}
		axis(cur.axis, axisIn)
		ticks := ui.Box().Key("ticks").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0),
			style.Height(rsTickH), style.Overflow(style.Clip)).IgnoreInput(true)
		ticks.Children(func() {
			w := func() float32 { return size.Get().Width }
			if old != nil && (mo.kind == rsZoom || mo.kind == rsFlip) {
				ui.Show(func() bool { return mo.running(p.rsTime()) }, func() { a.rsTicks(m, p, old, true, g, pg, w, ink) })
			}
			a.rsTicks(m, p, cur, false, g, pg, w, ink)
		})
		ui.Show(func() bool { return hv.Get() >= 0 && !p.rsMoving() }, func() {
			last := ui.Untrack(hv.Get)
			at := func() int {
				if i := hv.Get(); i >= 0 {
					last = i
				}
				return last
			}
			rsTip(func() string {
				i := at()
				return rsBucketDate(m, cur.bs[i]) + " · " + rsBucketDetail(m, cur.bs[i], cur.metric)
			}, func() float32 { return float32(at())*slot(size.Get().Width) + slot(size.Get().Width)/2 },
				func() float32 { return barTop(at()) }, func() float32 { return size.Get().Width })
		})
	})
}

// rsTickAtCut returns the position and opacity of a new tick in the previous transition at the interruption time.
func rsTickAtCut(prev *rsMotion, g *rsRelation, cut time.Time, x float32) (float32, float32) {
	if prev == nil || prev.reduce || !prev.running(cut) {
		return x, 1
	}
	kc := prev.prog(cut, 0, prev.dur())
	switch {
	case prev.cuts(cut) && prev.kind != rsFlip:
		return x, kc
	case prev.kind == rsZoom && g != nil && cut.Sub(prev.at) < rsZoomDur:
		return rsLerp(g.fi(x), x, kc), clamp01((kc - 0.3) / 0.7)
	case prev.kind == rsFlip && cut.Sub(prev.at) < rsFlipDur:
		return x + float32(prev.dir)*(1-kc), 1
	}
	return x, 1
}

// rsTicks renders one set of ticks at their shares of the width, which is known only once laid out, moving and fading them with the viewport during a transition.
func (a *app) rsTicks(m locales.Messages, p *readStatsPage, s *rsBars, old bool, g, pg *rsRelation, w func() float32, ink statsInk) {
	n := len(s.bs)
	mo := p.motion
	place := func(x float32) (float32, float32) {
		now := p.rsTime()
		switch {
		case mo.cuts(now) && mo.kind != rsFlip:
			// An interrupted tick fades from the position and opacity it had at the cut.
			k := mo.prog(now, 0, mo.dur())
			if old {
				cx, co := rsTickAtCut(mo.prev, pg, mo.cut, x)
				return cx, co * (1 - k)
			}
			return x, k
		case g != nil && mo.moves(rsZoom, now):
			k := mo.prog(now, 0, rsZoomDur)
			if old {
				return rsLerp(x, g.f(x), k), 1 - clamp01(k/0.6)
			}
			return rsLerp(g.fi(x), x, k), clamp01((k - 0.3) / 0.7)
		case mo.moves(rsFlip, now):
			k := mo.prog(now, 0, rsFlipDur)
			d := float32(mo.dir)
			if old {
				return x - d*k, 1
			}
			return x + d*(1-k), 1
		}
		if old {
			return x, 0
		}
		return x, mo.fade(now)
	}
	for i, b := range s.bs {
		label, ok := rsTick(m, s.rng, b, i, n)
		if !ok {
			continue
		}
		x := (float32(i) + 0.5) / float32(n)
		key := "tick" + strconv.Itoa(i)
		if old {
			key = "old" + key
		}
		ui.Text(label).Key(key).Style(
			style.Position(style.Absolute), style.Left(style.Percent(x*100)), style.Margin(0, 0, 0, -30), style.Width(60), style.Top(0),
			style.FontSize(fontSmall), style.TextColor(ink.muted), style.TextAlign(style.Center), style.SingleLine(true), style.FontFeatures("tnum"),
			ui.LiveOpacity(func() float32 {
				_, o := place(x)
				return o
			}),
			ui.LivePose(func() style.Transform {
				nx, _ := place(x)
				return style.Transform{X: (nx - x) * w()}
			}),
		)
	}
}
