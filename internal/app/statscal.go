package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Calendar.
//
// Year lays out twelve mini calendars; Month and Week zoom into one month; All compresses each month into a cell.
// Keep calendar cell identities across these layouts so the same cell can move and scale continuously as the range changes.

type rsCalKind uint8

const (
	rsCalDay rsCalKind = iota
	rsCalMonth
	rsCalLabel
)

type rsCalEl struct {
	x, y, w, h, o float32
	kind          rsCalKind
	col, ink      style.Color
	hatch         bool
	text          string
	ring          float32 // Stroke width; zero suppresses the outline.
	center        bool    // Center the label on text elements.
	head          bool    // Weekday header, which remains stationary when paging.
	hover         bool    // Whether the element can show a hover tooltip.
	key           string  // Stable identity within a layer, used to resume from the current geometry when interrupted.
}

type rsCalLayer struct {
	keys []string
	els  map[string]rsCalEl
	h    float32
}

func (l *rsCalLayer) put(key string, e rsCalEl) {
	e.key = key
	if _, ok := l.els[key]; !ok {
		l.keys = append(l.keys, key)
	}
	l.els[key] = e
}

// rsCalGeo holds calendar geometry at width w: P is the month-view day pitch, and p is the day pitch within a year-view mini calendar.
// All uses month-cell size q and either one row of twelve or two rows of six per year, aiming to fit within the month-view height.
type rsCalGeo struct {
	w, P, ox        float32
	cols            int
	blockW, p, rowH float32
	aCols, aRows    int
	q, aGap         float32
	y0, years       int
}

const (
	rsCalCell   = 0.86 // Cell size as a fraction of cell pitch.
	rsCalHead   = 18   // Height of the month-view weekday header.
	rsCalBlockG = 10   // Gap between year-view mini calendars.
	rsCalYearW  = 40   // Width of the All-view year-label column.
)

func rsCalGeom(w float32, y0, years int) rsCalGeo {
	P := min(48, w/6.86)
	cols := 4
	if w >= 450 {
		cols = 6
	}
	blockW := (w - float32(cols-1)*rsCalBlockG) / float32(cols)
	p := blockW / 6.86
	g := rsCalGeo{w: w, P: P, ox: (w - 6.86*P) / 2, cols: cols, blockW: blockW, p: p, rowH: 16 + 6*p + 10, y0: y0, years: max(years, 1)}
	g.aCols = 6
	g.aGap = 15
	if (w-rsCalYearW)/12 >= 0.8*P {
		g.aCols, g.aGap = 12, 10
	}
	g.aRows = 12 / g.aCols
	n := float32(g.years * g.aRows)
	fit := min(P, (w-rsCalYearW)/float32(g.aCols))
	g.q = max(min(fit, (rsCalHead+5.86*P-float32(g.years-1)*g.aGap)/(n-0.14)), min(fit, 14))
	return g
}

func (g rsCalGeo) allH() float32 {
	n := float32(g.years * g.aRows)
	return (n-0.14)*g.q + float32(g.years-1)*g.aGap
}

func (g rsCalGeo) yearH() float32 { return float32((12+g.cols-1)/g.cols)*g.rowH - 10 }

func (g rsCalGeo) monthH(month time.Time) float32 {
	lead := (int(month.Weekday()) + 6) % 7
	days := month.AddDate(0, 1, -1).Day()
	return rsCalHead + float32((lead+days+6)/7)*g.P - 0.14*g.P
}

// fixH reserves the largest of the six-week month, year, and All layouts in side-by-side mode, so the card height stays fixed as the range changes.
func (g rsCalGeo) fixH() float32 { return max(rsCalHead+5.86*g.P, g.yearH(), g.allH()) }

func (g rsCalGeo) allPos(y, mo int) (float32, float32) {
	r, c := (mo-1)/g.aCols, (mo-1)%g.aCols
	yi := y - g.y0
	return rsCalYearW + float32(c)*g.q, float32(yi*g.aRows+r)*g.q + float32(yi)*g.aGap
}

// rsCalMonths contains all monthly aggregates. Color levels are relative to the month with the most reading time.
type rsCalMonths struct {
	b  map[string]readstats.Bucket
	lv map[string]int
}

func rsMonthKey(y, mo int) string { return "c" + strconv.Itoa(y) + "-" + strconv.Itoa(mo) }

func (a *app) rsCalMonthsOf(p *readStatsPage, g rsCalGeo) rsCalMonths {
	out := rsCalMonths{b: map[string]readstats.Bucket{}, lv: map[string]int{}}
	loc := a.now.Location()
	var most time.Duration
	for y := g.y0; y < g.y0+g.years; y++ {
		for mo := 1; mo <= 12; mo++ {
			start := time.Date(y, time.Month(mo), 1, 0, 0, 0, 0, loc)
			s := p.book.Summarize(start, start.AddDate(0, 1, 0))
			out.b[rsMonthKey(y, mo)] = readstats.Bucket{Start: start, End: start.AddDate(0, 1, 0), Day: s.Day, ReadDays: s.ReadDays, UntimedDays: s.UntimedDays, Future: start.After(a.now)}
			most = max(most, s.Duration)
		}
	}
	for k, b := range out.b {
		out.lv[k] = readstats.LevelOf(b.Duration, most, b.UntimedDays > 0)
	}
	return out
}

// rsCalLayerOf positions the elements for view. Y chooses the year of day cells; month is the focus of Month and Week.
func (a *app) rsCalLayerOf(m locales.Messages, p *readStatsPage, view readstats.Range, per readstats.Period, Y int, month time.Time,
	g rsCalGeo, mons rsCalMonths, ink statsInk) *rsCalLayer {
	l := &rsCalLayer{els: map[string]rsCalEl{}}
	card := ink.card
	loc := a.now.Location()
	today := readstats.Midnight(a.now, loc)
	zoom := view == readstats.Week || view == readstats.Month
	AM := int(month.Month())
	blk := func(mi int) (float32, float32) {
		return float32(mi%g.cols) * (g.blockW + rsCalBlockG), float32(mi/g.cols)*g.rowH + 16
	}
	abx, aby := blk(AM - 1)
	s := g.P / g.p
	T := func(x, y float32) (float32, float32) {
		if zoom {
			return g.ox + (x-abx)*s, rsCalHead + (y-aby)*s
		}
		return x, y
	}
	textInk := func(lv int, future bool) style.Color {
		switch {
		case future:
			return ink.muted
		case lv >= 3:
			return card
		case lv == 2:
			return ink.strong
		}
		return ink.muted
	}
	cs := rsCalCell * g.p
	if zoom {
		cs = rsCalCell * g.P
	}
	for mo := 1; mo <= 12; mo++ {
		ms := time.Date(Y, time.Month(mo), 1, 0, 0, 0, 0, loc)
		bx, by := blk(mo - 1)
		lead := (int(ms.Weekday()) + 6) % 7
		for d := 1; d <= ms.AddDate(0, 1, -1).Day(); d++ {
			date := ms.AddDate(0, 0, d-1)
			lv := readstats.Level(p.book.On(date))
			future := date.After(a.now)
			e := rsCalEl{kind: rsCalDay, col: rsLevelColor(ink, lv), hatch: lv < 0, ink: textInk(lv, future), text: strconv.Itoa(d), hover: true}
			if future {
				e.col, e.hatch = ink.track, false
			}
			if view == readstats.All {
				x, y := g.allPos(Y, mo)
				c := rsCalCell * g.q / 2
				e.x, e.y = x+c, y+c
			} else {
				i := lead + d - 1
				e.x, e.y = T(bx+float32(i%7)*g.p, by+float32(i/7)*g.p)
				e.w, e.h, e.o = cs, cs, 1
				switch {
				case zoom && mo != AM:
					e.o = 0
				case view == readstats.Week && !per.Contains(date):
					e.o = 0.3
				}
				if date.Equal(today) {
					e.ring = 1
					if zoom {
						e.ring = 1.5
					}
				}
			}
			l.put("d"+date.Format("20060102"), e)
		}
	}
	thisMonth := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc)
	for y := g.y0; y < g.y0+g.years; y++ {
		for mo := 1; mo <= 12; mo++ {
			key := rsMonthKey(y, mo)
			b, lv := mons.b[key], mons.lv[key]
			e := rsCalEl{kind: rsCalMonth, col: rsLevelColor(ink, lv), hatch: lv < 0, ink: textInk(lv, b.Future), text: strconv.Itoa(mo), hover: true}
			if b.Future {
				e.col, e.hatch = ink.track, false
			}
			ax, ay := g.allPos(y, mo)
			switch {
			case view == readstats.All:
				e.x, e.y, e.w, e.h, e.o = ax, ay, rsCalCell*g.q, rsCalCell*g.q, 1
				if b.Start.Equal(thisMonth) {
					e.ring = 1.5
				}
			case y == Y:
				bx, by := blk(mo - 1)
				k := float32(1)
				if zoom {
					k = s
				}
				e.x, e.y = T(bx, by)
				e.w, e.h = g.blockW*k, 5.86*g.p*k
			default:
				e.x, e.y, e.w, e.h = ax+g.q*0.3, ay+g.q*0.3, g.q*0.26, g.q*0.26
			}
			l.put(key, e)
		}
	}
	for mi := range 12 {
		bx, by := blk(mi)
		x, y := T(bx, by-15)
		e := rsCalEl{x: x, y: y, w: 44, h: 13, kind: rsCalLabel, text: m.HomeMonthShort(mi + 1)}
		if view == readstats.Year {
			e.o = 1
		}
		l.put("L"+strconv.Itoa(mi), e)
	}
	monday := time.Date(2024, 1, 1, 0, 0, 0, 0, loc)
	for i := range 7 {
		e := rsCalEl{x: g.ox + float32(i)*g.P, y: 0, w: rsCalCell * g.P, h: 14, kind: rsCalLabel, center: true, head: true, text: m.HomeWeekdayNarrow(monday.AddDate(0, 0, i))}
		if zoom {
			e.o = 1
		}
		l.put("w"+strconv.Itoa(i), e)
	}
	for y := g.y0; y < g.y0+g.years; y++ {
		_, ay := g.allPos(y, 1)
		e := rsCalEl{x: 0, y: ay, w: rsCalYearW - 4, h: float32(g.aRows-1)*g.q + rsCalCell*g.q, kind: rsCalLabel, text: m.StatsYearTick(y)}
		if view == readstats.All {
			e.o = 1
		}
		l.put("Y"+strconv.Itoa(y), e)
	}
	switch {
	case zoom:
		l.h = g.monthH(month)
	case view == readstats.Year:
		l.h = g.yearH()
	default:
		l.h = g.allH()
	}
	return l
}

func rsCalMix(A, B *rsCalLayer, k float32) []rsCalEl {
	keys := append([]string(nil), A.keys...)
	for _, key := range B.keys {
		if _, ok := A.els[key]; !ok {
			keys = append(keys, key)
		}
	}
	out := make([]rsCalEl, 0, len(keys))
	for _, key := range keys {
		a, okA := A.els[key]
		b, okB := B.els[key]
		if !okA {
			a = b
			a.o = 0
		}
		if !okB {
			b = a
			b.o = 0
		}
		e := b
		e.x, e.y, e.w, e.h, e.o = rsLerp(a.x, b.x, k), rsLerp(a.y, b.y, k), rsLerp(a.w, b.w, k), rsLerp(a.h, b.h, k), rsLerp(a.o, b.o, k)
		if k < 0.5 {
			e.ring = a.ring
		}
		e.hover = false
		out = append(out, e)
	}
	return out
}

// rsCalShift translates non-header cells by dx, keeping weekday headers stationary when head is true and omitting them otherwise.
// rsCalHit includes nearby gaps between day cells and mini calendars in the nearest cell's hit area,
// so a tooltip slides from cell to cell instead of hiding and reappearing across each gap.
// rsCalReach provides enough hit reach to cover month labels and spaces between vertically adjacent mini calendars.
const rsCalReach = 28

func rsCalHit(els []rsCalEl, px, py float32) int {
	hit, best := -1, float32(0)
	for i, e := range els {
		if !e.hover || e.o <= 0.5 || e.w <= 1 {
			continue
		}
		dx := max(e.x-px, 0, px-(e.x+e.w))
		dy := max(e.y-py, 0, py-(e.y+e.h))
		d := max(dx, dy)
		if d > max(0.6*max(e.w, e.h), rsCalReach) {
			continue
		}
		if hit < 0 || d < best {
			hit, best = i, d
		}
	}
	return hit
}

// rsCalLayerFrom captures a calendar mid-transition. During paging, two visible cells can share an identity:
// keep the more opaque one under the original key and give the other a separate key so it fades from its current position.
func rsCalLayerFrom(els []rsCalEl) *rsCalLayer {
	best := map[string]int{}
	for i, e := range els {
		if j, ok := best[e.key]; !ok || e.o > els[j].o {
			best[e.key] = i
		}
	}
	l := &rsCalLayer{els: map[string]rsCalEl{}}
	for i, e := range els {
		key := e.key
		if best[key] != i {
			key += "\x00" + strconv.Itoa(i)
		}
		l.put(key, e)
	}
	return l
}

func rsCalShift(els []rsCalEl, dx float32, head bool, out []rsCalEl) []rsCalEl {
	for _, e := range els {
		if e.head {
			if head {
				out = append(out, e)
			}
			continue
		}
		e.x += dx
		e.hover = false
		out = append(out, e)
	}
	return out
}

func rsCalSteady(L *rsCalLayer, keys *[]string) []rsCalEl {
	out := make([]rsCalEl, 0, len(L.keys))
	for _, key := range L.keys {
		out = append(out, L.els[key])
	}
	if keys != nil {
		*keys = L.keys
	}
	return out
}

func rsCalPaint(pt *ui.Painter, r ui.Rect, els []rsCalEl, H float32, ink statsInk, alpha float32, hot int) {
	attr := style.Of(style.FontSize(fontSmall), style.FontFeatures("tnum"))
	for i, e := range els {
		o := e.o * alpha
		if o < 0.01 || e.x > r.W+2 || e.x+e.w < -2 || e.y > H+2 || e.y+e.h < -2 {
			continue
		}
		x, y := r.X+e.x, r.Y+e.y
		if e.kind == rsCalLabel {
			if e.text == "" {
				continue
			}
			l := pt.ShapeText(e.text, attr, 0)
			tx := x
			if e.center {
				tx = x + (e.w-l.Width)/2
			}
			pt.Text(l, tx, y+(e.h-l.Height)/2, fadeColor(ink.muted, o))
			continue
		}
		if e.w <= 0.5 || e.h <= 0.5 {
			continue
		}
		rect := ui.Rect{X: x, Y: y, W: e.w, H: e.h}
		rad := min(e.w, e.h) * 0.22
		if e.hatch {
			rsHatch(pt, rect, rad, fadeColor(ink.soft, o), fadeColor(ink.track, o))
		} else {
			pt.Fill(rect, fadeColor(e.col, o), rad)
		}
		ring := e.ring
		if i == hot {
			ring = max(ring, 1.5)
		}
		if ring > 0 {
			pt.Border(rect, fadeColor(ink.strong, o), ring, rad)
		}
		if to := clamp01((e.w-20)/10) * o; to > 0.01 && e.text != "" {
			l := pt.ShapeText(e.text, attr, 0)
			pt.Text(l, x+(e.w-l.Width)/2, y+(e.h-l.Height)/2, fadeColor(e.ink, to))
		}
	}
}

// rsCalYear selects the year for day cells. All has no fixed year and follows the other side of the transition.
func rsCalYear(per readstats.Period) int {
	switch per.Range {
	case readstats.Week, readstats.Month:
		return rsShownMonth(per).Year()
	case readstats.Year:
		return per.Start.Year()
	}
	return -1
}

func (a *app) rsCalendar(p *readStatsPage, calW func() float32, side bool) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	per := p.period
	card := a.rsGlide(p, "calendar", rsCard("stats-calendar"))
	if side {
		card.Style(style.Width(rsCalW + 2*rsCardPadX))
	}
	var title, note string
	switch per.Range {
	case readstats.Week, readstats.Month:
		month := rsShownMonth(per)
		title = m.StatsMonthLabel(month.Year(), int(month.Month()))
		s := p.book.Summarize(per.Start, per.End)
		switch {
		case per.Range == readstats.Week:
			note = m.StatsWeekDays(s.ReadDays)
		case per.Contains(a.now):
			note = m.StatsStreakMonth(p.book.Streak(a.now), p.book.Longest(per.Start, per.End))
		default:
			note = m.StatsReadDaysLongest(s.ReadDays, p.book.Longest(per.Start, per.End))
		}
	case readstats.Year:
		title = m.StatsYearLabel(per.Start.Year())
		s := p.book.Summarize(per.Start, per.End)
		note = m.StatsReadDaysLongest(s.ReadDays, p.book.Longest(per.Start, per.End))
	default:
		title, note = m.StatsAllTime(), m.StatsMonthCells()
	}
	card.Role(ui.RoleGroup).Label(m.StatsCalendar()).Children(func() {
		rsCardHead(title, "", nil)
		a.rsCalBoard(m, p, calW, side, ink, strings.TrimSpace(title+" "+note))
		ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Height(16)).Children(func() {
			ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.Margin(0, 8, 0, 0))
			ui.Text(m.HomeStatsLess()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.Margin(0, 2, 0, 0), style.NoShrink(true))
			for _, x := range ink.cell {
				ui.Box().Style(style.Width(rsLegend), style.Height(rsLegend), style.Radius(3), style.NoShrink(true), style.Background(x))
			}
			ui.Text(m.HomeStatsMore()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.Margin(0, 0, 0, 2), style.NoShrink(true))
		})
	})
	return card
}

// rsCalLevel transitions from La to Lb. Layer zero is current, followed by interrupted layers. A metric-only layer delegates to the next calendar layer.
type rsCalLevel struct {
	mo     *rsMotion
	La, Lb *rsCalLayer
	mix    bool
}

// rsCalFrame renders layer lv at time t. settled indicates that geometry is at rest.
func rsCalFrame(ch []rsCalLevel, lv int, t time.Time, calW float32) (els []rsCalEl, settled bool) {
	L := ch[lv]
	mo := L.mo
	el := t.Sub(mo.at)
	gap := calW + 24
	switch {
	case mo.kind == rsMetric:
		if lv+1 < len(ch) {
			return rsCalFrame(ch, lv+1, t, calW)
		}
	case mo.reduce:
	case mo.cuts(t) && lv+1 < len(ch):
		// Resume from the previous transition's rendered frame at the interruption.
		src, _ := rsCalFrame(ch, lv+1, mo.cut, calW)
		k := mo.prog(t, 0, mo.dur())
		if mo.kind == rsFlip {
			d := float32(mo.dir)
			els = rsCalShift(src, -d*k*gap, false, nil)
			return rsCalShift(rsCalSteady(L.Lb, nil), d*(1-k)*gap, true, els), false
		}
		// For a range zoom, match cells from their current size and position rather than crossfading whole calendars.
		return rsCalMix(rsCalLayerFrom(src), L.Lb, k), false
	case L.La != nil && el < mo.dur():
		k := mo.prog(t, 0, mo.dur())
		if L.mix {
			return rsCalMix(L.La, L.Lb, k), false
		}
		d := float32(mo.dir)
		els = rsCalShift(rsCalSteady(L.La, nil), -d*k*gap, false, nil)
		return rsCalShift(rsCalSteady(L.Lb, nil), d*(1-k)*gap, true, els), false
	case mo.moves(rsEnter, t):
		els = rsCalSteady(L.Lb, nil)
		for i := range els {
			e := &els[i]
			if e.kind == rsCalLabel {
				continue
			}
			k := mo.prog(t, rsCalAt+time.Duration(float32(rsCalSweep)*max(0, e.x)/calW), enterCellIn)
			sc := 0.6 + 0.4*k
			e.o *= k
			e.x += e.w * (1 - sc) / 2
			e.y += e.h * (1 - sc) / 2
			e.w *= sc
			e.h *= sc
		}
		return els, false
	}
	return rsCalSteady(L.Lb, nil), true
}

// rsCalHeight animates the calendar height with its cells in the stacked layout.
func rsCalHeight(ch []rsCalLevel, lv int, t time.Time) float32 {
	L := ch[lv]
	mo := L.mo
	switch {
	case mo.kind == rsMetric:
		if lv+1 < len(ch) {
			return rsCalHeight(ch, lv+1, t)
		}
	case mo.reduce:
	case mo.cuts(t) && lv+1 < len(ch):
		return rsLerp(rsCalHeight(ch, lv+1, mo.cut), L.Lb.h, mo.prog(t, 0, mo.dur()))
	case L.La != nil && t.Sub(mo.at) < mo.dur():
		return rsLerp(L.La.h, L.Lb.h, mo.prog(t, 0, mo.dur()))
	}
	return L.Lb.h
}

// rsCalChain includes the current calendar transition and retained interrupted layers.
func (a *app) rsCalChain(m locales.Messages, p *readStatsPage, g rsCalGeo, mons rsCalMonths, ink statsInk, now time.Time) []rsCalLevel {
	per := p.period
	loc := a.now.Location()
	cache := map[string]*rsCalLayer{}
	// layer builds the cells for q. In All, day cells follow the year Y from the other side of the transition.
	layer := func(q readstats.Period, Y int) *rsCalLayer {
		key := strconv.Itoa(int(q.Range)) + q.Start.Format("20060102") + strconv.Itoa(Y)
		if l, ok := cache[key]; ok {
			return l
		}
		month := time.Date(Y, time.January, 1, 0, 0, 0, 0, loc)
		if q.Range == readstats.Week || q.Range == readstats.Month {
			month = rsShownMonth(q)
		}
		l := a.rsCalLayerOf(m, p, q.Range, q, Y, month, g, mons, ink)
		cache[key] = l
		return l
	}
	yearOf := func(q, other readstats.Period) int {
		if y := rsCalYear(q); y >= 0 {
			return y
		}
		if y := rsCalYear(other); y >= 0 {
			return y
		}
		return a.now.Year()
	}
	mo := p.motion
	var ch []rsCalLevel
	to := per
	for at := &mo; at != nil; at = at.prev {
		L := rsCalLevel{mo: at}
		if at.kind == rsMetric {
			// The metric does not affect the calendar; let the next layer keep rendering toward the same target period.
			ch = append(ch, L)
			continue
		}
		from := at.from.per
		L.Lb = layer(to, yearOf(to, from))
		if (at.kind == rsZoom || at.kind == rsFlip) && now.Before(p.busy) {
			L.La = layer(from, yearOf(from, to))
			L.mix = at.kind == rsZoom || from.Range == readstats.Week && to.Range == readstats.Week && rsShownMonth(from).Equal(rsShownMonth(to))
		}
		ch = append(ch, L)
		if L.La == nil {
			break
		}
		to = from
	}
	// A metric-only layer takes its final cells from the next layer, or from the current period if there is no next layer.
	for i := len(ch) - 1; i >= 0; i-- {
		if ch[i].Lb == nil {
			if i+1 < len(ch) {
				ch[i].Lb = ch[i+1].Lb
			} else {
				ch[i].Lb = layer(per, yearOf(per, per))
			}
		}
	}
	return ch
}

// rsCalScene is what the board shows at one width.
type rsCalScene struct {
	w      float32
	g      rsCalGeo
	ch     []rsCalLevel
	steady []rsCalEl
	keys   []string
}

// rsCalBoard moves cells by identity during a range change, slides different calendar pages, and reveals cells left to right on entry.
func (a *app) rsCalBoard(m locales.Messages, p *readStatsPage, calW func() float32, side bool, ink statsInk, aria string) {
	now := ui.Current().Now()
	all := readstats.Current(readstats.All, a.now, p.book.First())
	geom := func(w float32) rsCalGeo { return rsCalGeom(w, all.Start.Year(), all.End.Year()-all.Start.Year()) }
	loc := a.now.Location()
	mons := a.rsCalMonthsOf(p, geom(rsCalW))
	mo := p.motion
	// The sidebar changes the width in each frame. The height needs the scene too, for the width it goes to.
	scenes := [2]*rsCalScene{}
	scene := func(slot int, w float32) *rsCalScene {
		if s := scenes[slot]; s != nil && s.w == w {
			return s
		}
		if s := scenes[1-slot]; s != nil && s.w == w {
			scenes[slot] = s
			return s
		}
		s := &rsCalScene{w: w, g: geom(w)}
		s.ch = a.rsCalChain(m, p, s.g, mons, ink, now)
		s.steady = rsCalSteady(s.ch[0].Lb, &s.keys)
		scenes[slot] = s
		return s
	}
	height := func() float32 {
		if side {
			return geom(rsCalW).fixH()
		}
		return rsCalHeight(scene(0, max(calW(), 1)).ch, 0, p.rsTime())
	}
	// The board takes the card's height as that glides.
	box := ui.Box().Key("board").Style(style.Width(style.Fill), style.Basis(height), style.Grow(1), style.MinHeight(0), style.Margin(0, 0, 14, 0)).
		Role(ui.RoleImage).Label(aria)
	size := box.Size()
	shown := func() *rsCalScene {
		w := size.Get().Width
		if w <= 0 {
			w = max(calW(), 1)
		}
		return scene(1, w)
	}
	hv := ui.NewSignal(-1)
	box.OnPointerMove(func(px, py float32) { hv.Set(rsCalHit(ui.Untrack(shown).steady, px, py)) })
	box.OnHover(func(in bool) {
		if !in {
			hv.Set(-1)
		}
	})
	ui.Watch(hv.Get, func(_, _ int) { box.Repaint() })
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		t := pt.Now()
		els, settled := rsCalFrame(scene(1, max(r.W, 1)).ch, 0, t, r.W)
		hot := -1
		if settled && !p.rsMovingAt(t) {
			hot = hv.Peek()
		}
		pt.Clip(ui.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}, 0, func() {
			rsCalPaint(pt, r, els, r.H, ink, mo.fade(t), hot)
		})
		if t.Before(p.busy) {
			pt.AnimationFrame()
		}
	})
	box.Children(func() {
		ui.Show(func() bool { return hv.Get() >= 0 && !p.rsMoving() }, func() {
			last := ui.Untrack(hv.Get)
			at := func() int {
				if i := hv.Get(); i >= 0 {
					last = i
				}
				return last
			}
			rsTip(func() string {
				key := shown().keys[at()]
				var b readstats.Bucket
				if key[0] == 'd' {
					d, err := time.ParseInLocation("20060102", key[1:], loc)
					if err != nil {
						return ""
					}
					b = a.rsDayBucket(p, d)
				} else {
					b = mons.b[key]
				}
				return rsBucketDate(m, b) + " · " + rsBucketDetail(m, b, -1)
			}, func() float32 {
				e := shown().steady[at()]
				return e.x + e.w/2
			}, func() float32 { return shown().steady[at()].y }, func() float32 { return size.Get().Width })
		})
	})
}
