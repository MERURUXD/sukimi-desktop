package app

import (
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The works list is reached from the most-read list or overflow actions on the completion and rereading card.
// It shares the stats period and paging; changes to filters, sort, or period slide retained rows into place and fade in new ones.
const (
	rsWorkRowH    = 60
	rsWorkStep    = rsWorkRowH + 2
	rsWorkCoverW  = 33
	rsWorkCoverH  = 44
	rsWorkRankW   = 22
	rsWorkTimeW   = 92
	rsWorkDoneW   = 64
	rsWorkRecentW = 76
	rsWorkGap     = 12
	rsWorkInsetX  = 12 // Inset each row within the card; an additional 8 units inside the row leave room for its hover fill.
	rsWorkMove    = 280 * time.Millisecond
	rsWorksWide   = 760 // On wide layouts, show relative-length bars and the last-read column.
)

type statsWorksPage struct {
	origin string
	filter int
	sort   int
	order  *rsWorkOrder
	list   legacyListState
	bar    pageBar
	// from records each work's visible row position and opacity at at, when the filter, sort, or period changes.
	// If that move interrupts another, capture its in-flight frame instead of jumping to the previous endpoint.
	from map[int64]rsWorkPos
	at   time.Time
}

type rsWorkPos struct{ y, o float32 }

// moved returns the eased position in the move from at, between 0 and 1.
func (wp *statsWorksPage) moved(now time.Time) float32 {
	return kitEaseOut(clamp01(float32(now.Sub(wp.at)) / float32(rsWorkMove)))
}

// pos returns item i's current interpolated position and opacity.
func (wp *statsWorksPage) pos(key int64, i int, now time.Time) rsWorkPos {
	if wp.from == nil {
		return rsWorkPos{float32(i), 1}
	}
	k := wp.moved(now)
	old, had := wp.from[key]
	if !had {
		return rsWorkPos{float32(i), k}
	}
	return rsWorkPos{rsLerp(old.y, float32(i), k), rsLerp(old.o, 1, k)}
}

func (a *app) openStatsWorks(p *readStatsPage, filter int, origin string) {
	sort := statsByTime
	if !p.timed {
		sort = statsByChapters
	}
	p.works = &statsWorksPage{origin: origin, filter: filter, sort: sort}
}

func (a *app) statsWorksOpen() bool {
	return a.section == sectionStats && a.stats != nil && a.stats.works != nil
}

func (a *app) closeStatsWorks() {
	a.menu = nil
	if p := a.stats; p != nil {
		p.works = nil
	}
}

// Share one immutable ordering between the list, its controls, footer and move animation.
// Its identity changes only when the underlying rollup, filter or sort changes.
type rsWorkOrder struct {
	key          statsWorksKey
	filter, sort int
	shown        []statsWork
	counts       [statsShowCount]int
	untimed      bool
}

func (a *app) rsWorksOrder(p *readStatsPage) *rsWorkOrder {
	wp := p.works
	if wp == nil {
		return nil
	}
	rows := a.statsWorks(p)
	if rows == nil {
		// The previous rollup may still be cached while a replacement log loads.
		wp.order = nil
		return nil
	}
	if o := wp.order; o != nil && o.key == p.wrows.key && o.filter == wp.filter && o.sort == wp.sort {
		return o
	}
	o := &rsWorkOrder{key: p.wrows.key, filter: wp.filter, sort: wp.sort}
	o.shown = statsSorted(rows, o.filter, o.sort)
	o.untimed = slices.ContainsFunc(o.shown, func(w statsWork) bool { return w.duration <= 0 })
	for _, w := range rows {
		for i := range statsShowCount {
			if w.shows(i) {
				o.counts[i]++
			}
		}
	}
	wp.order = o
	return o
}

func (a *app) rsWorksShown(p *readStatsPage) []statsWork {
	if order := a.rsWorksOrder(p); order != nil {
		return order.shown
	}
	return nil
}

// rsWorksMove captures the currently visible row positions before changing the list.
func (a *app) rsWorksMove(p *readStatsPage) {
	wp, clk := p.works, p.clock
	if wp == nil {
		return
	}
	if clk == nil || ui.Untrack(clk.ctx.Preferences).ReduceMotion {
		wp.from = nil
		return
	}
	now := clk.ctx.Now()
	from := map[int64]rsWorkPos{}
	for i, w := range a.rsWorksShown(p) {
		from[w.key] = wp.pos(w.key, i, now)
	}
	wp.from, wp.at = from, now
	if end := wp.at.Add(rsWorkMove); end.After(p.busy) {
		p.busy = end
	}
	clk.loop.Start()
}

// rsWorkItem represents a list row: header, filter controls, columns, work, or footer.
type rsWorkItem struct {
	kind  int
	w     statsWork
	rank  int
	frac  float32
	timed bool
}

const (
	rsWorkHead = iota
	rsWorkTools
	rsWorkCols
	rsWorkRow
	rsWorkFoot
)

func (it rsWorkItem) id() string {
	if it.kind == rsWorkRow {
		return "w:" + strconv.FormatInt(it.w.key, 10)
	}
	return "k:" + strconv.Itoa(it.kind)
}

func rsWorkBarW(cw float32) float32 {
	if cw >= 900 {
		return 140
	}
	return 100
}

// rsWorkCells are the widths of the columns that depend on the room. The sidebar brings them in and out by its own progress,
// so the rows need not be made anew.
type rsWorkCells struct{ wide, barW func() float32 }

func (a *app) rsWorkCellsOf(room func() float32) rsWorkCells {
	return rsWorkCells{
		wide: live(func() float32 { return a.foldLerp(room(), func(w float32) float32 { return boolF(w >= rsWorksWide) }) }),
		barW: live(func() float32 { return a.foldLerp(room(), rsWorkBarW) }),
	}
}

// cell shows a column of the given width, as far as it is in.
func (x rsWorkCells) cell(width func() float32, fill func()) {
	ui.Show(func() bool { return x.wide() > 0 }, func() {
		ui.Row().Style(style.Width(func() float32 { return width() * x.wide() }), style.NoShrink(true), style.Overflow(style.Clip), style.Opacity(x.wide),
			// The row's gap comes in with it.
			style.Margin(func() style.Edges { return style.Pad(0, 0, 0, (x.wide()-1)*rsWorkGap) })).Children(fill)
	})
}

func rsWorkRecent() float32 { return rsWorkRecentW }

func (a *app) rsWorksView(p *readStatsPage) {
	c := ui.Current()
	wp := p.works
	scroll := wp.list.state()
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	winSize := c.Size()
	cw := func() float32 {
		w := boxSize.Get().Width
		if w <= 0 {
			w = winSize.Get().Width
		}
		return max(a.pageRoom(w), 200)
	}
	cells := a.rsWorkCellsOf(cw)
	// Cover art tracks its own updates. Keep unrelated content changes from rebuilding list items.
	type listState struct {
		order *rsWorkOrder
		timed bool
	}
	state := ui.NewMemo(func() listState {
		contentEpoch.Get()
		return listState{a.rsWorksOrder(p), p.timed}
	})
	items := func() []rsWorkItem {
		s := state.Get()
		var shown []statsWork
		if s.order != nil {
			shown = s.order.shown
		}
		out := make([]rsWorkItem, 0, len(shown)+4)
		out = append(out, rsWorkItem{kind: rsWorkHead}, rsWorkItem{kind: rsWorkTools, timed: s.timed})
		if len(shown) > 0 {
			out = append(out, rsWorkItem{kind: rsWorkCols, timed: s.timed})
		}
		fracs := rsWorkFracs(shown, s.timed && wp.sort != statsByChapters)
		for i, x := range shown {
			out = append(out, rsWorkItem{kind: rsWorkRow, w: x, rank: i + 1, timed: s.timed, frac: fracs[i]})
		}
		return append(out, rsWorkItem{kind: rsWorkFoot})
	}
	box.Children(func() {
		list := ui.List(items, func(it rsWorkItem) string { return it.id() }, func(it rsWorkItem, _ ui.ListRow) {
			switch it.kind {
			case rsWorkHead:
				a.rsWorksHead(p)
			case rsWorkTools:
				a.rsWorksTools(p, it.timed)
			case rsWorkCols:
				a.rsWorksCols(it, cells)
			case rsWorkRow:
				a.rsWorkRowView(p, it, cells)
			default:
				a.rsWorksFoot(p)
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		wp.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		wp.list.visible = func() (int, int) {
			f, e := list.Visible()
			if e > f {
				return f, e - 1
			}
			return -1, -1
		}
	})
}

// rsWorkFracs scales bars relative to the largest shown value. Use duration for a time-sorted list with duration data; otherwise use completed chapters.
func rsWorkFracs(shown []statsWork, byTime bool) []float32 {
	byTime = byTime && slices.ContainsFunc(shown, func(x statsWork) bool { return x.duration > 0 })
	value := func(x statsWork) float64 {
		if byTime {
			return float64(x.duration)
		}
		return float64(x.chapters)
	}
	var top float64
	for _, x := range shown {
		top = max(top, value(x))
	}
	out := make([]float32, len(shown))
	for i, x := range shown {
		if top > 0 {
			out[i] = float32(value(x) / top)
		}
	}
	return out
}

func (a *app) rsWorksHead(p *readStatsPage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	wp := p.works
	ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, 16, 0)), style.Gap(14)).Children(func() {
		ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
			kitIconButton(m.StatsWorksBack(), iconBack, kitButtonOpts{Tooltip: m.BrowseSourceBackShortcut(backKeyName)}).
				Style(style.NoShrink(true)).OnClick(act(a.closeStatsWorks))
			// Match the title alone. With the summary in the box, the short entry label would stretch to the width of both.
			ui.Text(m.StatsWorks()).Style(a.rsWorksLink(p, wp.origin), style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true), style.NoShrink(true))
			ui.Text(a.rsWorksSummary(m, p)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted),
				style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0), style.Shrink(1), style.Margin(6, 0, 0, 0))
		})
		wp.bar.inFlow(&wp.list, "stats-works-ctrl", func() { a.rsRangeTabs(p) }, func() { a.rsStepper(p) })
	})
}

// Summarize visits every day in the period. Only run it when the summary inputs change.
func (a *app) rsWorksSummary(m locales.Messages, p *readStatsPage) func() string {
	type summary struct {
		book   *readstats.Book
		period readstats.Period
		timed  bool
		works  int
	}
	input := ui.NewMemo(func() summary {
		contentEpoch.Get()
		if p.book == nil || p.log == nil || p.log.log == nil {
			return summary{}
		}
		return summary{p.book, p.period, p.timed, len(a.statsWorks(p))}
	})
	return func() string {
		k := input.Get()
		if k.book == nil {
			return ""
		}
		s := k.book.Summarize(k.period.Start, k.period.End)
		if k.timed && s.Duration > 0 {
			return m.StatsWorksSummaryTimed(k.works, rsDuration(m, s.Duration), s.Chapters)
		}
		return m.StatsWorksSummary(k.works, s.Chapters)
	}
}

func (a *app) rsWorksCard(top, right, bottom, left float32) style.Attr {
	return style.Of(style.Margin(a.pagePad(0, shelfRight, 0, 0)), kitSolidSurfaceEdges(top, right, bottom, left))
}

// rsWorksFilters returns filter captions indexed by filter ID.
func rsWorksFilters(m locales.Messages) [statsShowCount]string {
	return [statsShowCount]string{m.CommonAll(), m.StatsFilterNew(), m.StatsFilterLatest(), m.StatsFilterDone(), m.StatsFilterReread(), m.StatsFilterReading()}
}

func (a *app) rsWorksTools(p *readStatsPage, timed bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	wp := p.works
	labels := rsWorksFilters(m)
	ui.Row().Style(a.rsWorksCard(1, 1, 0, 1), style.Radius(rsCardR, rsCardR, 0, 0), style.Padding(14, rsCardPadX, 10, rsCardPadX),
		style.Gap(12), style.Align(style.Center)).Children(func() {
		type chips struct {
			n      [statsShowCount]int
			all    bool
			filter int
		}
		ui.DynamicOn(func() chips {
			contentEpoch.Get()
			k := chips{all: p.rng == readstats.All, filter: wp.filter}
			if order := a.rsWorksOrder(p); order != nil {
				k.n = order.counts
			}
			return k
		}, func(k chips) {
			rsWrapBox(func() ui.Element {
				return ui.Row().Role(ui.RoleGroup).Label(m.StatsWorksFilter()).Style(style.Gap(6), style.Wrap(true), style.NoShrink(true))
			}, func() {
				for i, label := range labels {
					// Keep All and the selected filter available. Hide other empty filters and omit newly started in the all-time view.
					if i != statsShowAll && i != k.filter && (k.n[i] == 0 || i == statsShowNew && k.all) {
						continue
					}
					filterChip(label, chipIs(i == k.filter), chipOpts{Count: strconv.Itoa(k.n[i])}).Key("works-filter-" + strconv.Itoa(i)).
						Style(ui.Animate(&ui.Transition{Animation: contSwapAnim, Position: true})).
						OnClick(act(func() {
							if wp.filter != i {
								a.rsWorksMove(p)
								wp.filter = i
							}
						}))
				}
			})
		})
		ui.Spacer()
		ui.Text(m.StatsWorksSort()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
		sorts := []int{statsByTime, statsByChapters, statsByRecent}
		names := []string{m.StatsMetricTime(), m.StatsMetricChapters(), m.StatsSortRecent()}
		if !timed {
			sorts, names = sorts[1:], names[1:]
		}
		sel := max(0, indexOf(sorts, wp.sort))
		capsuleTabsWith(&sel, capsuleTabsOpts{Size: sizeSM}, names...).Label(m.StatsWorksSort()).Style(style.NoShrink(true)).OnChange(func() {
			if sorts[sel] == wp.sort {
				return
			}
			tick()
			a.rsWorksMove(p)
			wp.sort = sorts[sel]
			touch()
		})
	})
}

// rsWrapBox holds a wrapping row. As a width that changes gives it more or fewer lines, its height glides, so that what is
// below does not jump. A Height transition would do so too, but keeps the row's items from gliding to their new lines.
func rsWrapBox(row func() ui.Element, items func()) {
	box := ui.Column().Style(style.Shrink(1), style.MinWidth(0))
	box.Children(func() {
		r := row()
		size := r.Size()
		h := ui.NewAnimated(0, contSwapAnim)
		ui.Watch(func() float32 { return size.Get().Height }, func(now, was float32) {
			if was <= 0 {
				h.Jump(now)
				return
			}
			h.Set(now)
		})
		box.Style(style.Dynamic(func() style.Attr {
			if v := h.Get(); v > 0 {
				return style.Height(v)
			}
			return style.Of()
		}))
		r.Children(items)
	})
}

func indexOf(xs []int, v int) int {
	for i, x := range xs {
		if x == v {
			return i
		}
	}
	return -1
}

func (a *app) rsWorksCols(it rsWorkItem, cells rsWorkCells) {
	c := ui.Current()
	m := locales.In(c.Locale())
	muted := func(text string, w float32) {
		t := ui.Text(text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
		if w > 0 {
			t.Style(style.Width(w), style.TextAlign(style.End))
		}
	}
	ui.Box().Style(a.rsWorksCard(0, 1, 0, 1), style.Padding(0, rsWorkInsetX)).Children(func() {
		ui.Row().IgnoreInput(true).Style(style.Height(26), style.Gap(rsWorkGap), style.Align(style.Center), style.Padding(0, 8),
			style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.Border)).Children(func() {
			muted("#", rsWorkRankW)
			ui.Text(m.StatsColWork()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1),
				style.Margin(0, 0, 0, rsWorkCoverW+12))
			cells.cell(cells.barW, func() {
				ui.Text(m.StatsColShare()).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			})
			if it.timed {
				muted(m.StatsMetricTime(), rsWorkTimeW)
			}
			muted(m.StatsFigChapters(), rsWorkDoneW)
			cells.cell(rsWorkRecent, func() { muted(m.StatsColRecent(), rsWorkRecentW) })
		})
	})
}

func (a *app) rsWorkRowView(p *readStatsPage, it rsWorkItem, cells rsWorkCells) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	wp, w := p.works, it.w
	mg := w.m
	// Retained rows slide from their previous positions; newly visible rows fade in.
	// Read from on each frame because a row can remain mounted through several sort changes.
	dy := func() float32 {
		return (wp.pos(w.key, it.rank-1, p.rsTime()).y - float32(it.rank-1)) * rsWorkStep
	}
	op := func() float32 { return wp.pos(w.key, it.rank-1, p.rsTime()).o }
	done := m.HomeChapters(w.chapters)
	spoken := mg.title + " " + done
	timeText := m.StatsNoValue()
	if w.duration > 0 {
		timeText = rsDuration(m, w.duration)
	}
	if it.timed {
		spoken = mg.title + " " + timeText + " " + done
	}
	ui.Box().Style(a.rsWorksCard(0, 1, 0, 1), style.Padding(1, rsWorkInsetX)).Children(func() {
		slot := "work:" + strconv.FormatInt(w.key, 10)
		row := ui.ButtonBase().Key(slot).Label(spoken).Style(
			style.Height(rsWorkRowH), style.Gap(rsWorkGap), style.Align(style.Center), style.Radius(12), style.Padding(0, 8),
			style.Hover(style.Background(rowHover)),
			ui.LivePose(func() style.Transform { return style.Transform{Y: dy()} }), ui.LiveOpacity(op),
		)
		row.Children(func() {
			ui.Text(strconv.Itoa(it.rank)).Style(style.Width(rsWorkRankW), style.TextAlign(style.End), style.FontSize(fontSmall),
				style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			cover := ui.Box().Style(style.Width(rsWorkCoverW), style.Height(rsWorkCoverH), style.Overflow(style.Clip),
				style.NoShrink(true), style.Background(ink.track))
			a.statsDetailCover(row, cover, mg, slot, 4)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
					ui.Text(mg.title).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
					if tag := rsWorkTag(m, w); tag != "" {
						rsTag(tag)
					}
				})
				if s := rsWorkStatus(m, w); s != "" {
					ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
				}
			})
			cells.cell(cells.barW, func() {
				ui.Box().Style(style.Grow(1), style.Height(4), style.Radius(2), style.Background(ink.track)).
					Draw(func(pt *ui.Painter, r ui.Rect) {
						if it.frac > 0 {
							pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.H, r.W*it.frac), H: r.H}, ink.soft, 2)
						}
					})
			})
			cell := func(text string, width float32, col style.Color) {
				ui.Text(text).Style(style.Width(width), style.TextAlign(style.End), style.FontSize(fontBody), style.TextColor(col),
					style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			}
			if it.timed {
				col := style.Palette.Text
				if w.duration <= 0 {
					col = ink.muted
				}
				cell(timeText, rsWorkTimeW, col)
			}
			cell(done, rsWorkDoneW, style.Palette.Text)
			cells.cell(rsWorkRecent, func() {
				ui.Text(a.rsDate(m, w.last)).Style(style.Width(rsWorkRecentW), style.TextAlign(style.End), style.FontSize(fontSmall),
					style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
		})
	})
}

func rsTag(text string) {
	t := ui.Untrack(ui.Current().Theme)
	ui.Text(text).Style(style.FontSize(fontSmall), style.Padding(1, 6), style.Radius(8), style.Background(chipFill(t.Dark, false)),
		style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
}

// rsWorkTag displays at most one badge, preferring multiple sources, then started this period, then rereads.
func rsWorkTag(m locales.Messages, w statsWork) string {
	switch {
	case w.sources > 1:
		return m.StatsWorkSources(w.sources)
	case w.fresh:
		return m.StatsFilterNew()
	case w.rereads > 0:
		return m.StatsFilterReread()
	}
	return ""
}

// rsWorkStatus formats progress beneath a work title. Counts and publication status require a library entry.
func rsWorkStatus(m locales.Messages, w statsWork) string {
	switch w.state {
	case statsDone:
		return m.StatsWorkAllRead(w.lib.total)
	case statsLatest:
		if w.name != "" {
			return m.StatsWorkCaughtUp(w.name)
		}
		return m.StatsWorkCaughtUpPlain()
	}
	if lm := w.lib; lm != nil && lm.total > 0 {
		if w.name != "" {
			return m.StatsWorkReadingOf(w.name, lm.total)
		}
		return m.StatsWorkUnread(lm.unread)
	}
	if w.name != "" {
		return m.StatsWorkReadTo(w.name)
	}
	return ""
}

// rsDate omits the year for dates in the current year and uses an em dash for missing dates.
func (a *app) rsDate(m locales.Messages, t time.Time) string {
	if t.IsZero() {
		return m.StatsNoValue()
	}
	t = t.In(a.now.Location())
	if t.Year() == a.now.Year() {
		return m.StatsDateMD(int(t.Month()), t.Day())
	}
	return m.StatsDateYMD(t.Year(), int(t.Month()), t.Day())
}

func (a *app) rsWorksFoot(p *readStatsPage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(a.rsWorksCard(0, 1, 1, 1), style.Margin(a.pagePad(0, shelfRight, 40, 0)), style.Radius(0, 0, rsCardR, rsCardR),
		style.Padding(8, rsCardPadX, 16, rsCardPadX), style.Gap(10)).Children(func() {
		type foot struct {
			loading, failed bool
			rows, shown     int
			untimed, merged bool
		}
		ui.DynamicOn(func() foot {
			contentEpoch.Get()
			f := foot{loading: p.log == nil, merged: a.personalMarksActive()}
			if p.log != nil {
				f.loading, f.failed = p.log.log == nil && p.log.loading, p.log.err != nil
			}
			if order := a.rsWorksOrder(p); order != nil {
				f.rows, f.shown = order.counts[statsShowAll], len(order.shown)
				f.untimed = p.timed && order.untimed
			}
			return f
		}, func(f foot) {
			muted := func(text string) {
				ui.Text(text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
			}
			switch {
			case f.failed:
				ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
					cardProblem(homeStatsErrorMessage(m, p.log.err), m.HomeRetryStats(), func() { a.retryStats(p) })
				})
				return
			case f.loading:
				ui.Row().Style(style.Height(rsWorkRowH), style.Justify(style.Center), style.Align(style.Center)).Children(func() { spinner() })
				return
			case f.rows == 0:
				ui.Text(m.StatsWorksEmpty()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(12, 0))
				return
			case f.shown == 0:
				ui.Text(m.StatsWorksFilterEmpty()).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(12, 0))
				return
			}
			if f.merged {
				muted(m.StatsWorksFootMerged())
			}
			if f.untimed {
				muted(m.StatsWorksFootUntimed())
			}
		})
	})
}

// readStatsWorksIsland floats after the header scrolls away and provides back, range, paging, and scroll-to-top controls.
func (a *app) readStatsWorksIsland(p *readStatsPage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	wp := p.works
	barIcon(m.StatsWorksBack(), iconBack, 16, false).Tooltip(m.BrowseSourceBackShortcut(backKeyName)).OnClick(act(a.closeStatsWorks))
	ui.Text(m.StatsWorks()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true), style.MaxWidth(180), style.Margin(0, 2, 0, 4))
	a.readStatsRangeIsland(p)
	islandBackToTop(func() { wp.bar.scrollTop(&wp.list) })
}
