package app

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The stats page starts with the heading, range, and paging controls, then the summary and trend. Calendar and ranking sit side by side only when there is room.
const (
	rsCardR      = 20
	rsCardPadY   = 18
	rsCardPadX   = 20
	rsCardGap    = 16
	rsSideMin    = 760 // Minimum card-area width for side-by-side calendar and ranking.
	rsCalW       = 282 // Calendar width in the side-by-side layout.
	rsChartH     = 160
	rsChartLow   = 140 // Chart height for cards narrower than 700.
	rsChartTop   = 24  // Top inset for the plot's upper line, leaving space for the scale label.
	rsTickH      = 18
	rsTickGap    = 6
	rsBarMaxW    = 40
	rsRankRowH   = 50
	rsRankCoverW = 30
	rsRankCoverH = 40
	rsStepLabelW = 132
	rsTipW       = 220
	rsLegend     = 10
)

func (a *app) readStatsView() {
	p := a.openStats()
	c := ui.Current()
	// Play the entrance from the sidebar, not on return from a work detail page.
	back := p.toDetail
	p.toDetail = false
	a.rsStartClock(p, c)
	ui.OnCleanup(func() {
		p.toDetail = a.detail != nil
		p.cancelSlice()
	})
	if !back {
		p.enter = true
		if p.book != nil && !p.book.Empty() {
			p.enter = false
			p.rsPlay(rsEnter, 0, rsShot{})
			p.motion.head = true
		}
	}
	// The works list replaces the main stats view within this page without replaying the entrance on return.
	ui.DynamicOn(live(func() bool { return p.works != nil }), func(works bool) {
		if works {
			a.rsWorksView(p)
			return
		}
		a.rsMainView(p)
	})
}

func (a *app) rsMainView(p *readStatsPage) {
	c := ui.Current()
	scroll := p.list.state()
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	winSize := c.Size()
	width := func() float32 {
		if w := boxSize.Get().Width; w > 0 {
			return w
		}
		return winSize.Get().Width
	}
	rows := []string{"head", "body"}
	box.Children(func() {
		list := ui.List(func() []string { return rows }, func(r string) string { return r }, func(r string, _ ui.ListRow) {
			if r == "head" {
				a.rsHead(p)
				return
			}
			ui.DynamicOn(live(func() rsSig { return a.rsSigOf(c, p, max(width()-a.pageLeft()-shelfRight, 200)) }), func(sig rsSig) {
				a.rsBody(p, sig.w)
			})
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		p.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		p.list.visible = func() (int, int) {
			f, e := list.Visible()
			if e > f {
				return f, e - 1
			}
			return -1, -1
		}
	})
}

// rsSig captures the inputs that rebuild the body so unrelated updates do not interrupt local state such as hover.
type rsSig struct {
	w       float32
	rng     readstats.Range
	start   int64
	today   int64
	book    *readstats.Book
	timed   bool
	loading bool
	failed  bool
	slice   *statsSlice
	sliceOK bool
	sliceNG bool
	dark    bool
}

func (a *app) rsSigOf(c *ui.Context, p *readStatsPage, w float32) rsSig {
	s := rsSig{
		w: float32(math.Floor(float64(w))), rng: p.rng, start: p.period.Start.Unix(),
		today: readstats.Midnight(a.now, a.now.Location()).Unix(), book: p.book, timed: p.timed,
		loading: p.loading, failed: p.err != nil, dark: c.Theme().Dark,
	}
	if sl := p.slice(); sl != nil {
		s.slice, s.sliceOK, s.sliceNG = sl, sl.loaded, sl.err != nil
	}
	return s
}

func (a *app) rsHead(p *readStatsPage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	p.rsRise(ui.Column(), 0).Style(style.Padding(a.pagePad(shelfTop, shelfRight, 0, 0)), style.Gap(14)).Children(func() {
		pageTitle(m.StatsTitle(), "")
		p.bar.inFlow(&p.list, "stats-ctrl", func() { a.rsRangeTabs(p) }, func() { a.rsStepper(p) })
	})
}

// rsRangeTabs switches among Week, Month, Year, and All in both the stats page and the works list.
func (a *app) rsRangeTabs(p *readStatsPage) {
	m := locales.In(ui.Current().Locale())
	ui.Dynamic(func() {
		sel := int(p.rng)
		capsuleTabs(&sel, m.StatsWeek(), m.StatsMonth(), m.StatsYear(), m.CommonAll()).Label(m.StatsRange()).Style(style.NoShrink(true)).OnChange(func() {
			if readstats.Range(sel) == p.rng {
				return
			}
			a.setStatsRange(p, readstats.Range(sel))
			touch()
		})
		ui.Watch(live(func() int { return int(p.rng) }), func(v, _ int) {
			if v != sel {
				sel = v
				touch()
			}
		})
	})
}

func (a *app) rsStepper(p *readStatsPage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	kitIconButton(m.StatsEarlier(), iconBack, kitButtonOpts{DisabledFn: live(func() bool {
		return p.book == nil || !p.period.HasPrev(p.book.First())
	})}).OnClick(act(func() { a.stepStats(p, -1) }))
	// Paging slides the previous period label out and the new one in; range changes crossfade them.
	h := (kitButtonOpts{}).Size.height()
	ui.Box().Style(style.Width(rsStepLabelW), style.Height(h), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
		ui.DynamicOn(live(func() int { return p.motion.seq }), func(int) {
			mo := p.motion
			in := func() float32 {
				if mo.reduce {
					return 1
				}
				switch mo.kind {
				case rsFlip:
					return mo.prog(p.rsTime(), 0, rsFlipDur)
				case rsZoom:
					return mo.prog(p.rsTime(), 0, rsZoomDur)
				}
				return 1
			}
			label := func(text any, op func() float32, dx func() float32) {
				row := ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
					style.Align(style.Center), style.Justify(style.Center),
					ui.LiveOpacity(op), ui.LivePose(func() style.Transform { return style.Transform{X: dx()} }))
				row.Children(func() {
					var t ui.Element
					switch v := text.(type) {
					case string:
						t = ui.Text(v)
					case func() string:
						t = ui.Text(v)
					}
					t.Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true))
				})
			}
			slide := func(sign float32) func() float32 {
				return func() float32 {
					if mo.kind != rsFlip {
						return 0
					}
					k := in()
					if sign < 0 {
						return -float32(mo.dir) * k * 60
					}
					return float32(mo.dir) * (1 - k) * 60
				}
			}
			if (mo.kind == rsFlip || mo.kind == rsZoom) && !mo.reduce {
				old := a.rsPeriodLabelOf(m, mo.from.per, true)
				ui.Show(func() bool { return mo.running(p.rsTime()) }, func() {
					label(old, func() float32 { return 1 - in() }, slide(-1))
				})
			}
			label(live(func() string { return a.rsPeriodLabel(m, p) }), in, slide(1))
		})
	})
	kitIconButton(m.StatsLater(), iconChevron, kitButtonOpts{DisabledFn: live(func() bool {
		return p.book == nil || !p.period.HasNext(a.now)
	})}).OnClick(act(func() { a.stepStats(p, 1) }))
}

func (a *app) rsPeriodLabel(m locales.Messages, p *readStatsPage) string {
	return a.rsPeriodLabelOf(m, p.period, p.placed)
}

func (a *app) rsPeriodLabelOf(m locales.Messages, per readstats.Period, placed bool) string {
	if !placed {
		per = readstats.Current(per.Range, a.now, time.Time{})
	}
	switch per.Range {
	case readstats.Week:
		if per.Contains(a.now) {
			return m.StatsThisWeek()
		}
		from, to := per.Start, per.End.AddDate(0, 0, -1)
		switch {
		case from.Year() != a.now.Year() && to.Year() != a.now.Year():
			return m.StatsWeekOfYear(from.Year(), int(from.Month()), from.Day())
		case from.Month() == to.Month():
			return m.StatsWeekSpanSameMonth(int(from.Month()), from.Day(), to.Day())
		}
		return m.StatsWeekSpan(int(from.Month()), from.Day(), int(to.Month()), to.Day())
	case readstats.Month:
		return m.StatsMonthLabel(per.Start.Year(), int(per.Start.Month()))
	case readstats.Year:
		return m.StatsYearLabel(per.Start.Year())
	}
	return m.StatsAllTime()
}

func (a *app) rsBody(p *readStatsPage, cw float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(style.Padding(a.pagePad(22, shelfRight, 40, 0)), style.Gap(rsCardGap)).Children(func() {
		if p.book == nil {
			switch {
			case p.err != nil:
				ui.Column().Style(style.Gap(14), style.Align(style.Start)).Children(func() {
					failBlock(homeStatsErrorMessage(m, p.err), act(func() { a.retryStats(p) }))
				})
			default:
				ui.Row().Style(style.Height(120), style.Justify(style.Center), style.Align(style.Center)).Children(func() { spinner() })
			}
			return
		}
		if p.err != nil {
			pageProblem(homeStatsErrorMessage(m, p.err), act(func() { a.retryStats(p) }))
		}
		if p.book.Empty() {
			ui.Column().Style(style.Gap(6), style.Padding(24, 0)).Children(func() { emptyBlock(m.StatsEmpty(), "") })
			return
		}
		if p.enter {
			p.enter = false
			p.rsPlay(rsEnter, 0, rsShot{})
		}
		a.rsOverview(p, cw)
		a.rsTrend(p, cw)
		if cw >= rsSideMin {
			p.rsRise(ui.Row(), 3).Style(style.Gap(rsCardGap), style.Align(style.Stretch)).Children(func() {
				a.rsCalendar(p, rsCalW, true).Style(style.NoShrink(true))
				a.rsRanking(p, cw-rsCalW-2*rsCardPadX-rsCardGap).Style(style.Grow(1), style.MinWidth(0))
			})
			p.rsRise(a.rsDone(p, cw), 4)
			return
		}
		p.rsRise(a.rsCalendar(p, cw-2*rsCardPadX, false), 3)
		p.rsRise(a.rsRanking(p, cw-2*rsCardPadX), 4)
		p.rsRise(a.rsDone(p, cw), 5)
	})
}

func rsCard(key string) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	return ui.Column().Key(key).Style(style.Radius(rsCardR), style.Padding(rsCardPadY, rsCardPadX), style.Background(homeCardColor(t)), style.Gap(14))
}

func rsCardHead(title, note string, right func()) {
	rsCardHeadWith(func() { ui.Text(title).Style(rsTitleStyle()) }, note, right)
}

func rsTitleStyle() style.Attr {
	return style.Of(style.FontSize(fontTitle), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
}

// rsCrossTitle crossfades card titles as the range changes.
func (p *readStatsPage) rsCrossTitle(old, cur string, dur time.Duration) {
	if old == "" || old == cur {
		ui.Text(cur).Style(rsTitleStyle())
		return
	}
	mo := p.motion
	in := func() float32 {
		if mo.reduce {
			return 1
		}
		return mo.prog(p.rsTime(), 0, dur)
	}
	ui.Box().Style(style.NoShrink(true)).Children(func() {
		ui.Text(cur).Style(rsTitleStyle(), ui.LiveOpacity(in))
		ui.Show(func() bool { return mo.running(p.rsTime()) }, func() {
			ui.Text(old).Style(rsTitleStyle(), style.Position(style.Absolute), style.Left(0), style.Top(0),
				ui.LiveOpacity(func() float32 { return 1 - in() }))
		})
	})
}

func rsCardHeadWith(title func(), note string, right func()) {
	ui.Row().Style(style.Height(28), style.Gap(10), style.Align(style.Center)).Children(func() {
		title()
		if note != "" {
			ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
		}
		ui.Spacer()
		if right != nil {
			right()
		}
	})
}

// Summary.

type rsFigure struct {
	slot                          int
	key, label, value, unit, note string
	raw                           float64              // Raw value for animation; negative disables the roll.
	show                          func(float64) string // Formats the displayed value while the roll is in progress.
}

// rsFigureCols uses three plus two items rather than leaving one alone when five no longer fit.
func rsFigureCols(cw float32) int {
	if cw < 700 {
		return 3
	}
	return 5
}

func (a *app) rsOverview(p *readStatsPage, cw float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	figs := a.rsFigures(m, p)
	cols := max(1, min(rsFigureCols(cw), len(figs)))
	p.rsRise(rsCard("stats-overview"), 1).Role(ui.RoleGroup).Label(a.rsPeriodLabel(m, p)).Children(func() {
		for i := 0; i < len(figs); i += cols {
			ui.Row().Style(style.Gap(16)).Children(func() {
				for j := i; j < i+cols; j++ {
					if j >= len(figs) {
						ui.Box().Style(style.Grow(1), style.Basis(0))
						continue
					}
					rsFigureView(p, figs[j].slot, figs[j])
				}
			})
		}
		if !p.timed {
			if f := p.book.First(); p.period.Range == readstats.All && !f.IsZero() {
				ui.Text(m.StatsSince(f.Year(), int(f.Month()))).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			}
			ui.Text(m.StatsUntimedServer()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
		}
	})
}

func rsFigureView(p *readStatsPage, i int, f rsFigure) {
	label := strings.TrimSpace(f.label + " " + f.value + " " + f.unit)
	ui.Column().Key("fig:"+f.key).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(4), style.Overflow(style.Clip)).Label(label).Children(func() {
		ui.Text(f.label).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		ui.Row().Style(style.Gap(4), style.Align(style.Baseline)).Children(func() {
			var value ui.Element
			if f.show != nil && f.raw >= 0 {
				value = p.rsFigureValue(i, f)
			} else {
				value = ui.Text(f.value).Style(rsFigureStyle, style.SingleLine(true))
			}
			value.Style(style.NoShrink(true))
			if f.unit != "" {
				ui.Text(f.unit).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
			}
		})
		ui.Text(f.note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.Height(16))
	})
}

var rsFigureStyle = style.Of(style.FontSize(fontPage), style.FontWeight(style.Bold), style.FontFeatures("tnum"))

// rsFigureValue counts summary item i up on entry and rolls its digits when the period changes.
func (p *readStatsPage) rsFigureValue(i int, f rsFigure) ui.Element {
	now := ui.Untrack(p.rsTime)
	if rsCounts(&p.motion, now) {
		return ui.Text(func() string { return f.show(p.rsRoll(i, f.raw)) }).Style(rsFigureStyle, style.SingleLine(true))
	}
	r, old := &p.figRolls[i], p.motion.from.figs[i]
	o := rollOpts{}
	if k := p.motion.kind; (k == rsZoom || k == rsFlip) && p.motion.running(now) && old >= 0 {
		// The unit can change along with the number, as from 45 minutes to 1.2 hours, so the direction comes from the raw values.
		if o.Down = f.raw < old; !o.Down {
			o.Up = f.raw > old
		}
		// Nothing has rolled here yet if the entrance counted the figure up. Start from the number it reached.
		r.startFrom(f.show(old), rsFigureStyle)
	}
	return rollingText(r, f.value, rsFigureStyle, o)
}

func rsDecimal(v float64) string {
	if v >= 100 {
		return strconv.Itoa(int(math.Round(v)))
	}
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', 1, 64)
}

func (a *app) rsFigures(m locales.Messages, p *readStatsPage) []rsFigure {
	per := p.period
	s := p.book.Summarize(per.Start, per.End)
	none := m.StatsNoValue()
	dur := rsFigure{slot: 0, key: "time", label: m.StatsFigDuration(), value: none}
	pages := rsFigure{slot: 3, key: "pages", label: m.StatsFigPages(), value: none}
	speed := rsFigure{slot: 4, key: "speed", label: m.StatsFigSpeed(), value: none}
	raws := rsRaws(p)
	whole := func(v float64) string { return strconv.Itoa(int(math.Round(v))) }
	if p.timed {
		dur.value, dur.unit = rsDecimal(s.Duration.Hours()), m.StatsUnitHours()
		dur.show = func(v float64) string { return rsDecimal(v / 60) }
		if s.Duration < time.Hour {
			dur.value, dur.unit = strconv.Itoa(int(math.Round(s.Duration.Minutes()))), m.StatsUnitMinutes()
			dur.show = whole
		}
		dur.raw = raws[0]
		pages.value, pages.unit = strconv.Itoa(s.Pages), m.StatsPageUnit(s.Pages)
		pages.raw, pages.show = raws[3], whole
		switch {
		case s.UntimedDays > 0:
			dur.note = m.StatsUntimedDays(s.UntimedDays)
			pages.note = m.StatsPagesTimedOnly()
		default:
			dur.note = a.rsCompare(m, p, s.Duration)
			if sl := p.slice(); sl != nil && sl.loaded && sl.unique > 0 {
				pages.note = m.StatsUniquePages(sl.unique)
			}
		}
		if per := s.PerChapter(); per > 0 {
			speed.value, speed.unit = rsDecimal(per.Minutes()), m.StatsUnitPerChapter()
			speed.raw, speed.show = raws[4], rsDecimal
			if pp := s.PerPage(); pp > 0 {
				speed.note = m.StatsPerPage(int(math.Round(pp.Seconds())))
			}
		}
	}
	if p.timed && per.Range == readstats.All && dur.note == "" {
		if f := p.book.First(); !f.IsZero() {
			dur.note = m.StatsSince(f.Year(), int(f.Month()))
		}
	}
	done := rsFigure{slot: 1, key: "done", label: m.StatsFigChapters(), value: strconv.Itoa(s.Chapters), unit: m.HomeStatsChapterUnit(s.Chapters), raw: raws[1], show: whole}
	if s.ReadDays > 0 {
		done.note = m.StatsPerReadingDay(rsDecimal(float64(s.Chapters) / float64(s.ReadDays)))
	}
	days := rsFigure{slot: 2, key: "days", label: m.StatsFigDays(), value: strconv.Itoa(s.ReadDays), unit: m.HomeStatsDayUnit(s.ReadDays), raw: raws[2], show: whole}
	switch {
	case per.Range == readstats.All:
		days.note = m.StatsLongestRun(p.book.Longest(per.Start, per.End))
	case per.Contains(a.now):
		days.note = m.StatsElapsed(per.Elapsed(a.now))
	default:
		days.note = m.StatsOfDays(per.Days())
	}
	if !p.timed {
		return []rsFigure{done, days}
	}
	return []rsFigure{dur, done, days, pages, speed}
}

// rsRaws supplies duration in minutes, completed chapters, reading days, pages, and minutes per chapter. A missing value is -1.
func rsRaws(p *readStatsPage) [5]float64 {
	per := p.period
	s := p.book.Summarize(per.Start, per.End)
	out := [5]float64{-1, float64(s.Chapters), float64(s.ReadDays), -1, -1}
	if p.timed {
		out[0], out[3] = s.Duration.Minutes(), float64(s.Pages)
		if per := s.PerChapter(); per > 0 {
			out[4] = per.Minutes()
		}
	}
	return out
}

// rsCompare compares reading time with the previous period. For an active period, use the same number of elapsed local calendar days, capped at the previous period's end.
func (a *app) rsCompare(m locales.Messages, p *readStatsPage, cur time.Duration) string {
	per := p.period
	from, to, ok := per.Compare(a.now)
	if !ok {
		return ""
	}
	// Skip the comparison when no records reach into the previous interval.
	if f := p.book.First(); f.IsZero() || !f.Before(to) {
		return ""
	}
	prev := p.book.Summarize(from, to)
	if prev.UntimedDays > 0 && prev.Duration == 0 {
		return ""
	}
	soFar := per.Contains(a.now)
	var base string
	switch per.Range {
	case readstats.Week:
		base = m.StatsBaseWeek()
		if soFar {
			base = m.StatsBaseWeekSoFar()
		}
	case readstats.Month:
		base = m.StatsBaseMonth(int(from.Month()))
		if soFar {
			base = m.StatsBaseMonthSoFar(int(from.Month()))
		}
	default:
		base = m.StatsBaseYear(from.Year())
		if soFar {
			base = m.StatsBaseYearSoFar(from.Year())
		}
	}
	d := cur - prev.Duration
	abs := d
	if abs < 0 {
		abs = -abs
	}
	if abs < 3*time.Minute {
		return m.StatsCompareSame(base)
	}
	amount := m.StatsAmountMinutes(int(math.Round(abs.Minutes())))
	if abs >= time.Hour {
		amount = m.StatsAmountHours(rsDecimal(abs.Hours()))
	}
	if d > 0 {
		return m.StatsCompareMore(base, amount)
	}
	return m.StatsCompareLess(base, amount)
}

// rsDuration formats hours and minutes (for example, 「1 小时 5 分」 in Chinese), using at least one minute for positive durations.
func rsDuration(m locales.Messages, d time.Duration) string {
	mins := int(math.Round(d.Minutes()))
	if d > 0 {
		mins = max(mins, 1)
	}
	h, mm := mins/60, mins%60
	switch {
	case h > 0 && mm > 0:
		return m.StatsDurationHM(h, mm)
	case h > 0:
		return m.StatsDurationH(h)
	}
	return m.StatsDurationM(mm)
}

// readStatsBar floats after the header scrolls out, enabling range changes, paging, and scrolling to the top.
func (a *app) readStatsBar() {
	p := a.stats
	if p == nil {
		return
	}
	ui.DynamicOn(live(func() bool { return p.works != nil }), func(works bool) {
		if works {
			wp := p.works
			a.floatIslandLive("stats-works-island", live(func() bool { return wp.bar.stuck(&wp.list) }), func() { a.readStatsWorksIsland(p) })
			return
		}
		a.floatIslandLive("stats-island", live(func() bool { return p.bar.stuck(&p.list) }), func() { a.readStatsIsland(p) })
	})
}

func (a *app) readStatsIsland(p *readStatsPage) {
	a.readStatsRangeIsland(p)
	islandBackToTop(func() { p.bar.scrollTop(&p.list) })
}

// readStatsRangeIsland supplies the floating range and paging controls shared by both views.
func (a *app) readStatsRangeIsland(p *readStatsPage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	labels := []string{m.StatsWeek(), m.StatsMonth(), m.StatsYear(), m.CommonAll()}
	a.islandChoiceButtonLive("stats-range", m.StatsRange(),
		func() string { return labels[min(max(int(p.rng), 0), len(labels)-1)] },
		func() []menuChoice {
			items := make([]menuChoice, len(labels))
			for i, label := range labels {
				r := readstats.Range(i)
				items[i] = menuChoice{label: label, checkable: true, on: p.rng == r, do: func() {
					if r != p.rng {
						a.setStatsRange(p, r)
					}
				}}
			}
			return items
		})
	barIcon(m.StatsEarlier(), iconBack, 15, false).OnClick(act(func() { a.stepStats(p, -1) }))
	barIcon(m.StatsLater(), iconChevron, 15, false).OnClick(act(func() { a.stepStats(p, 1) }))
}

// The same work may appear in both the ranking and a completion group.
// Return to the exact row that opened it, including keyboard focus.
func (a *app) statsDetailCover(row, cover ui.Element, m *manga, slot string, radius float32) {
	cover.Style(style.Radius(radius))
	cover.Children(func() { a.coverArt(cover, m, false) })
	a.flyingTo(m, false, slot, cover, nil)
	a.registerFocusTarget(detailFocusKey(sectionStats, slot), detailFocusGroup(sectionStats), row)
	row.OnClick(act(func() {
		a.openDetailFromCover(m, sectionStats, feedFlight{slot: slot, from: cover.Bounds(), r: radius})
	}))
}
