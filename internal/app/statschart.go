package app

import (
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
		// 换指标只重画图，指标的滑块留着弹过去
		ui.DynamicOn(live(func() int { return p.rsMetric() }), func(metric int) {
			cur := a.rsBarsOf(m, p, per, metric)
			var old *rsBars
			mo := p.motion
			if mo.running(c.Now()) && (mo.kind == rsZoom || mo.kind == rsFlip || mo.kind == rsMetric) {
				old = a.rsBarsOf(m, p, mo.from.per, mo.from.metric)
			}
			a.rsChart(m, p, cur, old, h, ink, m.StatsTrendAria(title, a.rsPeriodLabel(m, p)))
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

// rsTick 是第 i 根柱子下的刻度：周标星期，月标 1、8、15、22 和月底，年标 1、4、7、10、12 月，全部标年份（多于十年时隔几年标一个）。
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
							// 进页面时从左长出来，一行比一行晚一点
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
		}
	})
	return card
}
