package app

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Trend.

// rsMetric selects the chart measure. History-only backends supply chapter counts only.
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
	title := rsTrendTitle(m, per.Range)
	h := float32(rsChartH)
	if cw < 700 {
		h = rsChartLow
	}
	mo := p.motion
	oldTitle := ""
	if mo.kind == rsZoom && mo.running(c.Now()) {
		oldTitle = rsTrendTitle(m, mo.from.per.Range)
	}
	p.rsRise(rsCard("stats-trend"), 2).Children(func() {
		rsCardHeadWith(func() { p.rsCrossTitle(oldTitle, title, rsZoomDur) }, "", func() {
			if !p.timed {
				return
			}
			sel := p.metric
			capsuleTabsWith(&sel, capsuleTabsOpts{Size: sizeSM}, m.StatsMetricTime(), m.StatsMetricChapters(), m.StatsMetricPages()).
				Label(m.StatsMetric()).OnChange(func() {
				if sel != p.metric {
					a.setStatsMetric(p, sel)
					touch()
				}
			})
		})
		// Redraw just the plot on a metric change so the selector thumb remains mounted and can animate.
		ui.DynamicOn(live(func() int { return p.rsMetric() }), func(metric int) {
			cur := a.rsBarsOf(m, p, per, metric)
			a.rsChart(m, p, a.rsBarChain(m, p, cur, c.Now()), h, ink, m.StatsTrendAria(title, a.rsPeriodLabel(m, p)))
		})
	})
}

// rsHatch uses diagonal stripes over a light fill to mark reading with no recorded duration.
func rsHatch(pt *ui.Painter, r ui.Rect, radius float32, line, fill style.Color) {
	pt.Fill(r, fill, radius)
	path := rsHatchPath(r)
	if path == nil {
		return
	}
	pt.Clip(r, radius, func() { pt.StrokePath(path, 1.2, line) })
}

const rsHatchStep = 5

// rsHatchPath covers r with 45-degree strokes. Use paths because Painter.Line only handles horizontal and vertical lines;
// diagonal input can instead produce stray horizontal or vertical strokes.
func rsHatchPath(r ui.Rect) *ui.Path {
	if r.W <= 0 || r.H <= 0 {
		return nil
	}
	path := &ui.Path{}
	for x := r.X - r.H; x < r.X+r.W; x += rsHatchStep {
		path.MoveTo(x, r.Y+r.H).LineTo(x+r.H, r.Y)
	}
	return path
}

// rsTick labels weekdays, month days 1, 8, 15, 22 and month end, year months 1, 4, 7, 10 and 12, or years thinned for long spans.
func rsTick(m locales.Messages, rng readstats.Range, b readstats.Bucket, i, n int) (string, bool) {
	switch rng {
	case readstats.Week:
		return m.HomeWeekdayNarrow(b.Start), true
	case readstats.Month:
		d := b.Start.Day()
		return m.StatsDayTick(d), d == 1 || d == 8 || d == 15 || d == 22 || i == n-1
	case readstats.Year:
		mo := int(b.Start.Month())
		return m.HomeMonthShort(mo), mo == 1 || mo == 4 || mo == 7 || mo == 10 || mo == 12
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

// rsBucketDetail formats the tooltip after its date. A negative metric is the calendar variant, which shows duration and any completed chapters.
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

// rsTip centers the hover panel on cx above top and constrains it to width.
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

// Calendar.

// rsShownMonth picks the calendar month. When a week straddles two months, use the one containing Thursday.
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

// Most-read ranking.

func (a *app) rsRanking(p *readStatsPage, innerW float32) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	sl := p.slice()
	valueW := float32(130)
	if innerW < 400 {
		valueW = 92
	}
	card := rsCard("stats-top")
	// Without recorded duration, wait for the reading log before ranking; rebuild when it becomes available.
	card.Role(ui.RoleGroup).Label(m.StatsTop()).Children(func() {
		ui.DynamicOn(live(func() rsWorksSig { return a.rsWorksSigOf(p) }), func(rsWorksSig) {
			a.rsRankingBody(p, sl, valueW, m, ink)
		})
	})
	return card
}

func (a *app) rsRankingBody(p *readStatsPage, sl *statsSlice, valueW float32, m locales.Messages, ink statsInk) {
	top, by := a.rsTop(p, sl)
	note := m.StatsTopByChapters()
	switch {
	case by == rsTopByRecent:
		note = m.StatsTopByRecent()
	case by == rsTopByTime && sl != nil && sl.byWork:
		note = m.StatsTopByWork()
	case by == rsTopByTime:
		note = m.StatsTopBySource()
	}
	rsCardHead(m.StatsTop(), note, nil)
	switch {
	case sl != nil && sl.err != nil:
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			cardProblem(homeStatsErrorMessage(m, sl.err), m.HomeRetryStats(), func() { a.retryStats(p) })
		})
	case sl == nil || !sl.loaded:
		ui.Row().Style(style.Height(rsRankRowH), style.Justify(style.Center), style.Align(style.Center)).Children(func() { spinner() })
	case p.timed && p.log != nil && p.log.loading && len(top) == 0:
		ui.Row().Style(style.Height(rsRankRowH), style.Justify(style.Center), style.Align(style.Center)).Children(func() { spinner() })
	case len(top) == 0:
		ui.Text(m.StatsTopEmptyAny()).Style(style.FontSize(fontBody), style.TextColor(ink.muted))
	default:
		best := top[0]
		for i, r := range top {
			frac := float32(1)
			var value string
			switch by {
			case rsTopByTime:
				value = rsDuration(m, r.duration)
				if best.duration > 0 {
					frac = float32(r.duration) / float32(best.duration)
				}
			case rsTopByRecent:
				// Without a quantitative metric, use descending lengths by recency rank.
				value = a.rsDate(m, r.last)
				frac = 1 - float32(i)/float32(len(top)+1)
			default:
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
						// Grow the bars from the left on entry, delaying each successive row.
						k := float32(1)
						if mo := p.motion; mo.moves(rsEnter, pt.Now()) {
							k = mo.prog(pt.Now(), rsRankAt+time.Duration(i)*rsRankStep, enterCellPop)
							pt.AnimationFrame()
						}
						if k > 0 {
							pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.H, r.W*frac) * k, H: r.H}, bar, 2)
						}
					})
				})
				ui.Text(value).Style(style.Width(valueW), style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"),
					style.TextAlign(style.End), style.SingleLine(true), style.NoShrink(true))
			})
		}
		a.rsWorksAll(p)
	}
}

type rsTopBy int

const (
	rsTopByTime     rsTopBy = iota
	rsTopByChapters         // Rank by completed chapters when duration is unavailable.
	rsTopByRecent           // Rank by recency when no completions were recorded either.
)

// rsTop ranks by duration when available, then by completed chapters, then by last read time.
func (a *app) rsTop(p *readStatsPage, sl *statsSlice) ([]statsRank, rsTopBy) {
	if sl == nil {
		return nil, rsTopByChapters
	}
	if !p.timed {
		if sl.recent {
			return sl.top, rsTopByRecent
		}
		return sl.top, rsTopByChapters
	}
	for _, r := range sl.top {
		if r.duration > 0 {
			return sl.top, rsTopByTime
		}
	}
	ws := a.statsWorks(p)
	if top, by := rsTopFromWorks(ws); by == rsTopByChapters && len(top) > 0 {
		return top, by
	}
	return a.rsRecentFromLog(p, ws), rsTopByRecent
}

// rsRecentFromLog ranks work rows and timestamped history, including unfinished chapters.
// Keep the most recent read within the period for each work.
func (a *app) rsRecentFromLog(p *readStatsPage, ws []statsWork) []statsRank {
	last := map[int64]statsRank{}
	for _, w := range ws {
		if !w.last.IsZero() {
			last[w.key] = statsRank{m: w.m, last: w.last}
		}
	}
	if p.log != nil {
		from, to := p.period.Start.Unix(), p.period.End.Unix()
		for _, r := range p.log.reads {
			if r.at < from || r.at >= to {
				continue
			}
			k := a.statsWorkKey(r.manga)
			at := time.Unix(r.at, 0)
			if l, ok := last[k]; ok && !at.After(l.last) {
				continue
			}
			m := a.mangaByID(r.manga)
			if l, ok := last[k]; ok {
				m = l.m
			} else if m == nil {
				m = a.strayFrom(a.mangaRef(r.manga, r.title, r.cover), r.source)
			}
			last[k] = statsRank{m: m, last: at}
		}
	}
	keys := make([]int64, 0, len(last))
	for k := range last {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y int64) int {
		if c := last[y].last.Compare(last[x].last); c != 0 {
			return c
		}
		return cmp.Compare(x, y)
	})
	out := make([]statsRank, 0, min(len(keys), statsTopN))
	for _, k := range keys[:min(len(keys), statsTopN)] {
		out = append(out, last[k])
	}
	return out
}

func rsTopFromWorks(ws []statsWork) ([]statsRank, rsTopBy) {
	ws = slices.Clone(ws)
	slices.SortStableFunc(ws, func(x, y statsWork) int {
		if c := cmp.Compare(y.chapters, x.chapters); c != 0 {
			return c
		}
		return y.last.Compare(x.last)
	})
	by := rsTopByChapters
	if len(ws) > 0 && ws[0].chapters == 0 {
		by = rsTopByRecent
	}
	var out []statsRank
	for _, w := range ws {
		if len(out) == statsTopN {
			break
		}
		if by == rsTopByChapters && w.chapters == 0 || by == rsTopByRecent && w.last.IsZero() {
			break
		}
		out = append(out, statsRank{m: w.m, chapters: w.chapters, last: w.last})
	}
	return out, by
}
