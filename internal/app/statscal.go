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

// ── 日历 ───────────────────────────────────────────────────────
//
// 日历是同一组格子：一整年的日格排成 12 个小月历（年）；月、周是把当月那块放大；
// 全部是把每个月收成一格。三种视图只是格子的位置和大小不同，换范围时同一个格子连续地移过去。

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
	ring          float32 // 描边宽，0 为不描
	center        bool    // 文字居中（只用于文字）
	hover         bool    // 悬停有说明
}

type rsCalLayer struct {
	keys []string
	els  map[string]rsCalEl
	h    float32
}

func (l *rsCalLayer) put(key string, e rsCalEl) {
	if _, ok := l.els[key]; !ok {
		l.keys = append(l.keys, key)
	}
	l.els[key] = e
}

// rsCalGeo 是日历在宽 w 里的尺寸：月视图日格的间距 P，年视图每个小月历的宽和日格间距 p，
// 全部视图月格的边长 q（放得下就一年一行 12 格，不然两行各 6 格；总高尽量不超过月视图）。
type rsCalGeo struct {
	w, P, ox        float32
	cols            int
	blockW, p, rowH float32
	aCols, aRows    int
	q, aGap         float32
	y0, years       int
}

const (
	rsCalCell   = 0.86 // 格子占间距的比例
	rsCalHead   = 18   // 月视图星期那一行
	rsCalBlockG = 10   // 年视图小月历之间
	rsCalYearW  = 40   // 全部视图左边写年份的宽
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

// fixH 是并排时日历固定的高：取 6 周的月视图、年视图、全部视图里最高的，换范围时卡片不变高。
func (g rsCalGeo) fixH() float32 { return max(rsCalHead+5.86*g.P, g.yearH(), g.allH()) }

func (g rsCalGeo) allPos(y, mo int) (float32, float32) {
	r, c := (mo-1)/g.aCols, (mo-1)%g.aCols
	yi := y - g.y0
	return rsCalYearW + float32(c)*g.q, float32(yi*g.aRows+r)*g.q + float32(yi)*g.aGap
}

// rsCalMonths 是全部年份每个月的汇总，月格的深浅按最多的那个月分级。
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

// rsCalLayerOf 是 view 视图下全部格子的位置：Y 是日格画哪一年，month 是月、周视图放大的那个月。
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
		e := rsCalEl{x: g.ox + float32(i)*g.P, y: 0, w: rsCalCell * g.P, h: 14, kind: rsCalLabel, center: true, text: m.HomeWeekdayNarrow(monday.AddDate(0, 0, i))}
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

// rsCalShift 把一层整体横移 dx；head 为真时星期那一行留在原地。
func rsCalShift(L *rsCalLayer, dx float32, head bool, out []rsCalEl) []rsCalEl {
	for _, key := range L.keys {
		e := L.els[key]
		if key[0] == 'w' {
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

// rsCalYear 是一段的日格画哪一年；全部视图没有自己的，跟着另一头。
func rsCalYear(per readstats.Period) int {
	switch per.Range {
	case readstats.Week, readstats.Month:
		return rsShownMonth(per).Year()
	case readstats.Year:
		return per.Start.Year()
	}
	return -1
}

func (a *app) rsCalendar(p *readStatsPage, calW float32, side bool) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	per := p.period
	card := rsCard("stats-calendar").Style(style.Width(calW + 2*rsCardPadX))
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
		ui.Spacer()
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

// rsCalBoard 画日历的格子；换范围时同一个格子连续移过去，翻页时整块推过去，进页面时从左到右浮现。
func (a *app) rsCalBoard(m locales.Messages, p *readStatsPage, calW float32, side bool, ink statsInk, aria string) {
	now := ui.Current().Now()
	per := p.period
	mo := p.motion
	loc := a.now.Location()
	all := readstats.Current(readstats.All, a.now, p.book.First())
	g := rsCalGeom(calW, all.Start.Year(), all.End.Year()-all.Start.Year())
	mons := a.rsCalMonthsOf(p, g)
	monthOf := func(q readstats.Period) time.Time {
		if q.Range == readstats.Week || q.Range == readstats.Month {
			return rsShownMonth(q)
		}
		return time.Date(rsCalYear(q), time.January, 1, 0, 0, 0, 0, loc)
	}
	yB := rsCalYear(per)
	var La *rsCalLayer
	mix := false
	dur := rsZoomDur
	if !mo.reduce && mo.running(now) && (mo.kind == rsZoom || mo.kind == rsFlip) {
		from := mo.from.per
		yA := rsCalYear(from)
		if yA < 0 {
			yA = yB
		}
		if yB < 0 {
			yB = yA
		}
		if yA < 0 {
			yA, yB = a.now.Year(), a.now.Year()
		}
		fm := monthOf(from)
		if from.Range == readstats.All {
			fm = time.Date(yA, time.January, 1, 0, 0, 0, 0, loc)
		}
		La = a.rsCalLayerOf(m, p, from.Range, from, yA, fm, g, mons, ink)
		mix = mo.kind == rsZoom || from.Range == readstats.Week && per.Range == readstats.Week && rsShownMonth(from).Equal(rsShownMonth(per))
		if mo.kind == rsFlip {
			dur = rsFlipDur
		}
	}
	if yB < 0 {
		yB = a.now.Year()
	}
	bm := monthOf(per)
	if per.Range == readstats.All {
		bm = time.Date(yB, time.January, 1, 0, 0, 0, 0, loc)
	}
	Lb := a.rsCalLayerOf(m, p, per.Range, per, yB, bm, g, mons, ink)
	moving := func(t time.Time) (float32, bool) {
		if La == nil || !mo.running(t) || t.Sub(mo.at) >= dur {
			return 1, false
		}
		return mo.prog(t, 0, dur), true
	}
	height := func(t time.Time) float32 {
		if side {
			return g.fixH()
		}
		if k, ok := moving(t); ok {
			return rsLerp(La.h, Lb.h, k)
		}
		return Lb.h
	}
	var hStyle style.Attr
	if side || La == nil {
		hStyle = style.Height(height(now))
	} else {
		hStyle = style.Height(func() float32 { return height(p.rsTime()) })
	}
	box := ui.Box().Key("board").Style(style.Width(calW), hStyle).Role(ui.RoleImage).Label(aria)
	var keys []string
	steady := rsCalSteady(Lb, &keys)
	hv := ui.NewSignal(-1)
	box.OnPointerMove(func(px, py float32) {
		for i, e := range steady {
			if e.hover && e.o > 0.5 && e.w > 1 && px >= e.x && px < e.x+e.w && py >= e.y && py < e.y+e.h {
				hv.Set(i)
				return
			}
		}
		hv.Set(-1)
	})
	box.OnHover(func(in bool) {
		if !in {
			hv.Set(-1)
		}
	})
	ui.Watch(hv.Get, func(_, _ int) { box.Repaint() })
	gap := calW + 24
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		t := pt.Now()
		var els []rsCalEl
		hot := -1
		if k, ok := moving(t); ok {
			if mix {
				els = rsCalMix(La, Lb, k)
			} else {
				d := float32(mo.dir)
				els = rsCalShift(La, -d*k*gap, false, nil)
				els = rsCalShift(Lb, d*(1-k)*gap, true, els)
			}
		} else {
			els = steady
			if mo.moves(rsEnter, t) {
				els = make([]rsCalEl, len(steady))
				copy(els, steady)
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
			} else if !mo.running(t) || mo.kind == rsEnter {
				hot = hv.Peek()
			}
		}
		pt.Clip(ui.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}, 0, func() {
			rsCalPaint(pt, r, els, r.H, ink, mo.fade(t), hot)
		})
		if mo.running(t) {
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
				key := keys[at()]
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
				e := steady[at()]
				return e.x + e.w/2
			}, func() float32 { return steady[at()].y }, func() float32 { return calW })
		})
	})
}
