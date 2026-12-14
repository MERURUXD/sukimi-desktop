package app

import (
	"math"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ── 趋势 ───────────────────────────────────────────────────────

// rsMetric 是柱子按哪项画；不记时长的服务端只有话数。
func (p *readStatsPage) rsMetric() int {
	if !p.timed {
		return 1
	}
	return p.metric
}

func rsTrendTitle(m locales.Messages, r readstats.Range) string {
	switch r {
	case readstats.Year:
		return m.StatsTrendMonths()
	case readstats.All:
		return m.StatsTrendYears()
	}
	return m.StatsTrendDays()
}

func rsValue(b readstats.Bucket, metric int) float64 {
	switch metric {
	case 1:
		return float64(b.Chapters)
	case 2:
		return float64(b.Pages)
	}
	return b.Duration.Minutes()
}

func (a *app) rsTrend(p *readStatsPage, cw float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	per := p.period
	buckets := p.book.Buckets(per, a.now)
	metric := p.rsMetric()
	title := rsTrendTitle(m, per.Range)
	h := float32(rsChartH)
	if cw < 700 {
		h = rsChartLow
	}
	most := 0.0
	for _, b := range buckets {
		most = max(most, rsValue(b, metric))
	}
	var top float64
	var axis string
	switch metric {
	case 1:
		top = readstats.NiceTop(most)
		axis = m.HomeChapters(int(top))
	case 2:
		top = readstats.NiceTop(most)
		axis = m.StatsPages(int(top))
	default:
		top = readstats.NiceMinutes(most)
		axis = m.StatsAxisMinutes(int(top))
		if top >= 120 {
			axis = m.StatsAxisHours(int(top / 60))
		}
	}
	rsCard("stats-trend").Children(func() {
		rsCardHead(title, "", func() {
			if !p.timed {
				return
			}
			sel := p.metric
			capsuleTabsWith(&sel, capsuleTabsOpts{Size: sizeSM}, m.StatsMetricTime(), m.StatsMetricChapters(), m.StatsMetricPages()).
				Label(m.StatsMetric()).OnChange(func() {
				if sel != p.metric {
					p.metric = sel
					touch()
				}
			})
		})
		a.rsChart(m, buckets, metric, top, axis, h, ink, m.StatsTrendAria(title, a.rsPeriodLabel(m, p)))
	})
}

func (a *app) rsChart(m locales.Messages, buckets []readstats.Bucket, metric int, top float64, axis string, h float32, ink statsInk, aria string) {
	n := len(buckets)
	if n == 0 {
		return
	}
	box := ui.Box().Key("chart").Style(style.Height(h), style.Width(style.Fill)).Role(ui.RoleImage).Label(aria)
	size := box.Size()
	plotTop, plotBottom := float32(rsChartTop), h-rsTickH-rsTickGap
	slot := func(w float32) float32 { return w / float32(n) }
	barW := func(w float32) float32 {
		gap := float32(6)
		if n > 12 {
			gap = 3
		}
		return max(2, min(rsBarMaxW, slot(w)-gap))
	}
	// 柱顶到图顶的距离；画、浮层都用它
	barTop := func(i int) float32 {
		b := buckets[i]
		v := rsValue(b, metric)
		switch {
		case b.Future || v <= 0 && !(metric == 0 && b.UntimedDays > 0):
			return plotBottom - 3
		case v <= 0:
			return plotBottom - 0.35*(plotBottom-plotTop)
		}
		return plotBottom - max(3, float32(v/top)*(plotBottom-plotTop))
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
		// 顶线：虚线
		for x := r.X; x < r.X+r.W; x += 8 {
			pt.Fill(ui.Rect{X: x, Y: r.Y + plotTop, W: min(4, r.X+r.W-x), H: 1}, ink.faint, 0)
		}
		pt.Fill(ui.Rect{X: r.X, Y: r.Y + plotBottom, W: r.W, H: 1}, ink.track, 0)
		cur := hv.Peek()
		sw, bw := slot(r.W), barW(r.W)
		for i, b := range buckets {
			x := r.X + float32(i)*sw + (sw-bw)/2
			y := r.Y + barTop(i)
			bar := ui.Rect{X: x, Y: y, W: bw, H: r.Y + plotBottom - y}
			rad := min(4, bw/2)
			col := ink.soft
			if i == cur {
				col = ink.strong
			}
			v := rsValue(b, metric)
			switch {
			case b.Future:
				pt.FillRadii(bar, [4]float32{2, 2, 0, 0}, ink.faint)
			case v <= 0 && metric == 0 && b.UntimedDays > 0:
				rsHatch(pt, bar, rad, col, ink.faint)
			case v <= 0:
				pt.FillRadii(bar, [4]float32{2, 2, 0, 0}, ink.track)
			default:
				pt.FillRadii(bar, [4]float32{rad, rad, 2, 2}, col)
			}
		}
	})
	box.Children(func() {
		ui.Text(axis).Style(style.Position(style.Absolute), style.Right(0), style.Top(0), style.FontSize(fontSmall),
			style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
		ui.DynamicOn(func() float32 { return float32(math.Floor(float64(size.Get().Width))) }, func(w float32) {
			if w <= 0 {
				return
			}
			sw := slot(w)
			for i, b := range buckets {
				label, ok := rsTick(m, b, i, n)
				if !ok {
					continue
				}
				ui.Text(label).Key("tick"+strconv.Itoa(i)).Style(
					style.Position(style.Absolute), style.Left(float32(i)*sw+sw/2-30), style.Width(60), style.Top(h-rsTickH),
					style.FontSize(fontSmall), style.TextColor(ink.muted), style.TextAlign(style.Center), style.SingleLine(true), style.FontFeatures("tnum"),
				)
			}
		})
		ui.Show(func() bool { return hv.Get() >= 0 }, func() {
			last := ui.Untrack(hv.Get)
			at := func() int {
				if i := hv.Get(); i >= 0 {
					last = i
				}
				return last
			}
			rsTip(func() string {
				i := at()
				return rsBucketDate(m, buckets[i]) + " · " + rsBucketDetail(m, buckets[i], metric)
			}, func() float32 { return float32(at())*slot(size.Get().Width) + slot(size.Get().Width)/2 },
				func() float32 { return barTop(at()) }, func() float32 { return size.Get().Width })
		})
	})
}

// rsHatch 画没有时长记录的格子或柱子：浅底加斜线。
func rsHatch(pt *ui.Painter, r ui.Rect, radius float32, line, fill style.Color) {
	pt.Fill(r, fill, radius)
	pt.Clip(r, radius, func() {
		for x := r.X - r.H; x < r.X+r.W; x += 5 {
			pt.Line(x, r.Y+r.H, x+r.H, r.Y, 1.2, line)
		}
	})
}

// rsTick 是第 i 根柱子下的刻度：周标星期，月标 1、8、15、22 和月底，年标 1、4、7、10、12 月，全部标年份。
func rsTick(m locales.Messages, b readstats.Bucket, i, n int) (string, bool) {
	switch {
	case n == 7:
		return m.HomeWeekdayNarrow(b.Start), true
	case n <= 12 && n > 7:
		mo := int(b.Start.Month())
		return m.HomeMonthShort(mo), mo == 1 || mo == 4 || mo == 7 || mo == 10 || mo == 12
	case n > 12 && b.Start.Month() == b.End.AddDate(0, 0, -1).Month() && b.End.Sub(b.Start) < 48*time.Hour:
		d := b.Start.Day()
		return m.StatsDayTick(d), d == 1 || d == 8 || d == 15 || d == 22 || i == n-1
	}
	every := max(1, (n+9)/10)
	return m.StatsYearTick(b.Start.Year()), i%every == 0 || i == n-1
}

func rsBucketDate(m locales.Messages, b readstats.Bucket) string {
	switch {
	case b.End.Sub(b.Start) < 48*time.Hour:
		return m.HomeStatsHeatDate(int(b.Start.Month()), b.Start.Day(), m.HomeWeekdayShort(b.Start))
	case b.End.Sub(b.Start) < 40*24*time.Hour:
		return m.StatsMonthLabel(b.Start.Year(), int(b.Start.Month()))
	}
	return m.StatsYearLabel(b.Start.Year())
}

// rsBucketDetail 是浮层里日期后面的那半句。metric 为 -1 时写全时长和读完（日历）。
func rsBucketDetail(m locales.Messages, b readstats.Bucket, metric int) string {
	switch {
	case b.Future:
		return m.StatsNotYet()
	case !b.Any():
		return m.StatsNotRead()
	}
	switch metric {
	case 1:
		return m.StatsFinished(b.Chapters)
	case 2:
		return m.StatsPages(b.Pages)
	}
	if b.Duration <= 0 {
		return m.StatsFinished(b.Chapters) + " · " + m.StatsNoTime()
	}
	s := rsDuration(m, b.Duration)
	if metric < 0 && b.Chapters > 0 {
		s += " · " + m.StatsFinished(b.Chapters)
	}
	return s
}

// rsTip 是悬停的说明：在 cx 处居中，底边停在 top 上方，左右不出 width。
func rsTip(text func() string, cx, top, width func() float32) {
	tip := ui.Row().Key("tip").Style(
		style.Position(style.Absolute), style.Padding(7, 11), style.Radius(12), style.ZIndex(5), style.Origin(0.5, 1),
		style.Enter(style.Scale(0.94), style.Opacity(0)), style.Exit(style.Scale(0.94), style.Opacity(0)),
		ui.Animate(&ui.Transition{Animation: heatTipSlide, Position: true, Pose: true, Opacity: true}),
	).IgnoreInput(true)
	tipSize := tip.Size()
	tip.Style(
		style.Left(func() float32 {
			w := tipSize.Get().Width
			return min(max(cx()-w/2, 0), max(width()-w, 0))
		}),
		style.Top(func() float32 { return top() - tipSize.Get().Height - 8 }),
	)
	panelGlass(tip).Children(func() {
		ui.Text(text).Style(style.FontSize(fontSmall), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
	})
}

// ── 日历 ───────────────────────────────────────────────────────

func (a *app) rsCalendar(p *readStatsPage, calW float32) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	per := p.period
	card := rsCard("stats-calendar").Style(style.Width(calW + 2*rsCardPadX))
	card.Role(ui.RoleGroup).Label(m.StatsCalendar()).Children(func() {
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
		rsCardHead(title, "", nil)
		switch per.Range {
		case readstats.Week, readstats.Month:
			a.rsMonthGrid(m, p, calW, ink)
		case readstats.Year:
			a.rsYearGrid(m, p, calW, ink)
		default:
			a.rsAllGrid(m, p, calW, ink)
		}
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

// rsShownMonth 是月历画哪个月：周跨两个月时取周四所在的月。
func rsShownMonth(per readstats.Period) time.Time {
	d := per.Start
	if per.Range == readstats.Week {
		d = d.AddDate(0, 0, 3)
	}
	return time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, d.Location())
}

func rsLevelColor(ink statsInk, lv int) style.Color {
	if lv <= 0 {
		return ink.cell[0]
	}
	return ink.cell[min(lv, 4)]
}

func (a *app) rsDayBucket(p *readStatsPage, d time.Time) readstats.Bucket {
	day := p.book.On(d)
	b := readstats.Bucket{Start: d, End: d.AddDate(0, 0, 1), Day: day, Future: d.After(a.now)}
	if day.Any() {
		b.ReadDays = 1
		if day.Untimed() {
			b.UntimedDays = 1
		}
	}
	return b
}

func (a *app) rsMonthGrid(m locales.Messages, p *readStatsPage, calW float32, ink statsInk) {
	per := p.period
	month := rsShownMonth(per)
	pitch := min(48, calW/6.86)
	cell := float32(math.Round(float64(pitch * 0.86)))
	gap := pitch - cell
	lead := (int(month.Weekday()) + 6) % 7
	days := month.AddDate(0, 1, -1).Day()
	rows := (lead + days + 6) / 7
	gridW := 7*pitch - gap
	headH := float32(18)
	gridH := headH + 6 + float32(rows)*pitch - gap
	today := readstats.Midnight(a.now, a.now.Location())
	card := homeCardColor(ui.Untrack(ui.Current().Theme))
	hv := ui.NewSignal(-1)
	ui.Box().Key("month").Style(style.Width(gridW), style.Height(gridH)).Children(func() {
		for i := range 7 {
			ui.Text(m.HomeWeekdayNarrow(month.AddDate(0, 0, i-lead))).Key("wd"+strconv.Itoa(i)).Style(
				style.Position(style.Absolute), style.Left(float32(i)*pitch), style.Width(cell), style.Top(0),
				style.FontSize(fontSmall), style.TextColor(ink.muted), style.TextAlign(style.Center), style.SingleLine(true),
			)
		}
		for d := 1; d <= days; d++ {
			date := time.Date(month.Year(), month.Month(), d, 0, 0, 0, 0, month.Location())
			i := lead + d - 1
			b := a.rsDayBucket(p, date)
			lv := readstats.Level(b.Day)
			op := float32(1)
			if per.Range == readstats.Week && !per.Contains(date) {
				op = 0.3
			}
			bg := rsLevelColor(ink, lv)
			if b.Future {
				bg = ink.track
				op *= 0.6
			}
			txt := ink.muted
			switch {
			case lv >= 3:
				txt = card
			case lv == 2:
				txt = ink.strong
			}
			box := ui.Box().Key("d"+strconv.Itoa(d)).Style(
				style.Position(style.Absolute), style.Left(float32(i%7)*pitch), style.Top(headH+6+float32(i/7)*pitch),
				style.Width(cell), style.Height(cell), style.Radius(cell*0.24), style.Background(bg), style.Opacity(op),
				style.Align(style.Center), style.Justify(style.Center),
			)
			idx := d
			if lv < 0 {
				box.Draw(func(pt *ui.Painter, r ui.Rect) { rsHatch(pt, r, cell*0.24, ink.soft, ink.track) })
			}
			if date.Equal(today) {
				box.DrawOver(func(pt *ui.Painter, r ui.Rect) { pt.Border(r, ink.strong, 1.5, cell*0.24) })
			}
			box.OnHover(func(in bool) {
				if in {
					hv.Set(idx)
				} else if hv.Peek() == idx {
					hv.Set(-1)
				}
			}).Children(func() {
				ui.Text(strconv.Itoa(d)).Style(style.FontSize(fontSmall), style.TextColor(txt), style.FontFeatures("tnum"), style.SingleLine(true))
			})
		}
		ui.Show(func() bool { return hv.Get() > 0 }, func() {
			last := ui.Untrack(hv.Get)
			at := func() int {
				if d := hv.Get(); d > 0 {
					last = d
				}
				return last
			}
			rsTip(func() string {
				b := a.rsDayBucket(p, time.Date(month.Year(), month.Month(), at(), 0, 0, 0, 0, month.Location()))
				return rsBucketDate(m, b) + " · " + rsBucketDetail(m, b, -1)
			}, func() float32 { return float32((lead+at()-1)%7)*pitch + cell/2 },
				func() float32 { return headH + 6 + float32((lead+at()-1)/7)*pitch }, func() float32 { return gridW })
		})
	})
}

func (a *app) rsYearGrid(m locales.Messages, p *readStatsPage, calW float32, ink statsInk) {
	year := p.period.Start
	cols := 4
	if calW >= 450 {
		cols = 6
	}
	const colGap, rowGap, labelH = 12, 12, 16
	mw := (calW - float32(cols-1)*colGap) / float32(cols)
	q := mw / 7
	cell := q * 0.8
	blockH := labelH + 4 + 6*q
	rows := (12 + cols - 1) / cols
	gridH := float32(rows)*blockH + float32(rows-1)*rowGap
	origin := func(mo int) (float32, float32) {
		return float32(mo%cols) * (mw + colGap), float32(mo/cols)*(blockH+rowGap) + labelH + 4
	}
	monthStart := func(mo int) time.Time {
		return time.Date(year.Year(), time.Month(mo+1), 1, 0, 0, 0, 0, year.Location())
	}
	// 第 mo 月第 d 日（从 1 起）的格子左上角
	cellAt := func(mo, d int) (float32, float32) {
		ms := monthStart(mo)
		i := (int(ms.Weekday())+6)%7 + d - 1
		x, y := origin(mo)
		return x + float32(i%7)*q, y + float32(i/7)*q
	}
	hv := ui.NewSignal(time.Time{})
	box := ui.Box().Key("year").Style(style.Width(calW), style.Height(gridH))
	box.OnPointerMove(func(px, py float32) {
		for mo := range 12 {
			ms := monthStart(mo)
			for d := 1; d <= ms.AddDate(0, 1, -1).Day(); d++ {
				x, y := cellAt(mo, d)
				if px >= x && px < x+q && py >= y && py < y+q {
					hv.Set(ms.AddDate(0, 0, d-1))
					return
				}
			}
		}
		hv.Set(time.Time{})
	})
	box.OnHover(func(in bool) {
		if !in {
			hv.Set(time.Time{})
		}
	})
	ui.Watch(hv.Get, func(_, _ time.Time) { box.Repaint() })
	today := readstats.Midnight(a.now, a.now.Location())
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		cur := hv.Peek()
		for mo := range 12 {
			ms := monthStart(mo)
			for d := 1; d <= ms.AddDate(0, 1, -1).Day(); d++ {
				date := ms.AddDate(0, 0, d-1)
				x, y := cellAt(mo, d)
				sq := ui.Rect{X: r.X + x + (q-cell)/2, Y: r.Y + y + (q-cell)/2, W: cell, H: cell}
				lv := readstats.Level(p.book.On(date))
				switch {
				case date.After(a.now):
					pt.Fill(sq, ink.faint, 2)
				case lv < 0:
					rsHatch(pt, sq, 2, ink.soft, ink.track)
				default:
					pt.Fill(sq, rsLevelColor(ink, lv), 2)
				}
				if date.Equal(today) || date.Equal(cur) {
					pt.Border(sq, ink.strong, 1, 2)
				}
			}
		}
	})
	box.Children(func() {
		for mo := range 12 {
			x, y := origin(mo)
			ui.Text(m.HomeMonthShort(mo+1)).Key("m"+strconv.Itoa(mo)).Style(style.Position(style.Absolute), style.Left(x), style.Top(y-labelH-4),
				style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
		}
		ui.Show(func() bool { return !hv.Get().IsZero() }, func() {
			last := ui.Untrack(hv.Get)
			at := func() time.Time {
				if d := hv.Get(); !d.IsZero() {
					last = d
				}
				return last
			}
			rsTip(func() string {
				b := a.rsDayBucket(p, at())
				return rsBucketDate(m, b) + " · " + rsBucketDetail(m, b, -1)
			}, func() float32 {
				x, _ := cellAt(int(at().Month())-1, at().Day())
				return x + q/2
			}, func() float32 {
				_, y := cellAt(int(at().Month())-1, at().Day())
				return y
			}, func() float32 { return calW })
		})
	})
}

func (a *app) rsAllGrid(m locales.Messages, p *readStatsPage, calW float32, ink statsInk) {
	per := p.period
	const labelW, yearGap = 44, 10
	cols := 12
	if calW-labelW < 12*18 {
		cols = 6
	}
	lines := 12 / cols
	pitch := min(36, (calW-labelW)/float32(cols))
	cell := pitch * 0.82
	years := per.End.Year() - per.Start.Year()
	blockH := float32(lines) * pitch
	gridH := float32(years)*blockH + float32(max(years-1, 0))*yearGap
	type monthCell struct {
		b   readstats.Bucket
		lv  int
		now bool
	}
	thisMonth := time.Date(a.now.Year(), a.now.Month(), 1, 0, 0, 0, 0, a.now.Location())
	months := make([]monthCell, 0, years*12)
	var most time.Duration
	for y := range years {
		for mo := range 12 {
			start := time.Date(per.Start.Year()+y, time.Month(mo+1), 1, 0, 0, 0, 0, per.Start.Location())
			s := p.book.Summarize(start, start.AddDate(0, 1, 0))
			b := readstats.Bucket{Start: start, End: start.AddDate(0, 1, 0), Day: s.Day, ReadDays: s.ReadDays, UntimedDays: s.UntimedDays, Future: start.After(a.now)}
			most = max(most, s.Duration)
			months = append(months, monthCell{b: b, now: start.Equal(thisMonth)})
		}
	}
	for i := range months {
		x := &months[i]
		x.lv = readstats.LevelOf(x.b.Duration, most, x.b.UntimedDays > 0)
	}
	pos := func(i int) (float32, float32) {
		y, mo := i/12, i%12
		return labelW + float32(mo%cols)*pitch, float32(y)*(blockH+yearGap) + float32(mo/cols)*pitch
	}
	hv := ui.NewSignal(-1)
	box := ui.Box().Key("all").Style(style.Width(calW), style.Height(gridH))
	box.OnPointerMove(func(px, py float32) {
		for i := range months {
			x, y := pos(i)
			if px >= x && px < x+pitch && py >= y && py < y+pitch {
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
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		cur := hv.Peek()
		for i, x := range months {
			px, py := pos(i)
			sq := ui.Rect{X: r.X + px + (pitch-cell)/2, Y: r.Y + py + (pitch-cell)/2, W: cell, H: cell}
			rad := cell * 0.2
			switch {
			case x.b.Future:
				pt.Fill(sq, ink.faint, rad)
			case x.lv < 0:
				rsHatch(pt, sq, rad, ink.soft, ink.track)
			default:
				pt.Fill(sq, rsLevelColor(ink, x.lv), rad)
			}
			if x.now || i == cur {
				pt.Border(sq, ink.strong, 1.5, rad)
			}
		}
	})
	box.Children(func() {
		for y := range years {
			ui.Text(m.StatsYearTick(per.Start.Year()+y)).Key("y"+strconv.Itoa(y)).Style(style.Position(style.Absolute), style.Left(0),
				style.Top(float32(y)*(blockH+yearGap)+(pitch-16)/2), style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
		}
		ui.Show(func() bool { return hv.Get() >= 0 }, func() {
			last := ui.Untrack(hv.Get)
			at := func() int {
				if i := hv.Get(); i >= 0 {
					last = i
				}
				return last
			}
			rsTip(func() string {
				b := months[at()].b
				return rsBucketDate(m, b) + " · " + rsBucketDetail(m, b, -1)
			}, func() float32 {
				x, _ := pos(at())
				return x + pitch/2
			}, func() float32 {
				_, y := pos(at())
				return y
			}, func() float32 { return calW })
		})
	})
}

// ── 读得最多 ───────────────────────────────────────────────────

func (a *app) rsRanking(p *readStatsPage, innerW float32) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	sl := p.slice()
	note := m.StatsTopByChapters()
	if p.timed {
		note = m.StatsTopBySource()
		if sl != nil && sl.byWork {
			note = m.StatsTopByWork()
		}
	}
	valueW := float32(130)
	if innerW < 400 {
		valueW = 92
	}
	card := rsCard("stats-top")
	card.Role(ui.RoleGroup).Label(m.StatsTop()).Children(func() {
		rsCardHead(m.StatsTop(), note, nil)
		switch {
		case sl != nil && sl.err != nil:
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				cardProblem(homeStatsErrorMessage(m, sl.err), m.HomeRetryStats(), func() { a.retryStats(p) })
			})
		case sl == nil || !sl.loaded:
			ui.Row().Style(style.Height(rsRankRowH), style.Justify(style.Center), style.Align(style.Center)).Children(func() { spinner() })
		case len(sl.top) == 0:
			empty := m.StatsTopEmptyChapters()
			if p.timed {
				empty = m.StatsTopEmpty()
			}
			ui.Text(empty).Style(style.FontSize(fontBody), style.TextColor(ink.muted))
		default:
			best := sl.top[0]
			for i, r := range sl.top {
				frac := float32(1)
				var value string
				if p.timed {
					value = rsDuration(m, r.duration)
					if best.duration > 0 {
						frac = float32(r.duration) / float32(best.duration)
					}
				} else {
					value = m.HomeChapters(r.chapters)
					if best.chapters > 0 {
						frac = float32(r.chapters) / float32(best.chapters)
					}
				}
				bar := ink.soft
				if i == 0 {
					bar = ink.strong
				}
				mg := r.m
				row := ui.ButtonBase().Key("top:"+strconv.Itoa(mg.id)).Label(mg.title+" "+value).Style(
					style.Height(rsRankRowH), style.Gap(12), style.Align(style.Center), style.Radius(10), style.Padding(0, 6), style.Margin(0, -6),
					style.Hover(style.Background(rowHover)),
				)
				row.OnClick(act(func() { a.openDetailFrom(mg, sectionStats) })).Children(func() {
					cover := ui.Box().Style(style.Width(rsRankCoverW), style.Height(rsRankCoverH), style.Radius(4), style.Overflow(style.Clip), style.NoShrink(true), style.Background(ink.track))
					cover.Children(func() { a.coverArt(cover, mg, false) })
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(7)).Children(func() {
						ui.Text(mg.title).Style(style.FontSize(fontBody), style.SingleLine(true))
						ui.Box().Style(style.Height(4), style.Radius(2), style.Background(ink.track)).Draw(func(pt *ui.Painter, r ui.Rect) {
							pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.H, r.W*frac), H: r.H}, bar, 2)
						})
					})
					ui.Text(value).Style(style.Width(valueW), style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"),
						style.TextAlign(style.End), style.SingleLine(true), style.NoShrink(true))
				})
			}
		}
	})
	return card
}
