package app

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The completion and rereading card shows completed and repeat chapters, then groups newly started, caught-up, finished, and reread works.
const (
	rsDoneGroupN    = 3 // Number of works shown per group.
	rsDoneCoverW    = 24
	rsDoneCoverH    = 32
	rsDoneBarH      = 8
	rsDoneLegendDot = 8
)

type rsDoneGroup struct {
	filter int
	works  []statsWork
	more   int
}

// rsWorksSig changes only with work rows or their loading state and keys the card's work-list rebuild.
type rsWorksSig struct {
	key             statsWorksKey
	loading, failed bool
}

func (a *app) rsWorksSigOf(p *readStatsPage) rsWorksSig {
	a.statsWorks(p)
	s := rsWorksSig{key: p.wrows.key}
	if p.log != nil {
		s.loading, s.failed = p.log.loading, p.log.err != nil
	}
	return s
}

// rsDoneState captures the card's display inputs. Work rows are memoized for the page state, so it is inexpensive to compute.
type rsDoneState struct {
	loading, failed bool
	works           int
	chapters        int
	rereads         int
	groups          [4]rsDoneGroup
}

func (a *app) rsDoneOf(p *readStatsPage) rsDoneState {
	var s rsDoneState
	if p.log == nil || p.log.log == nil {
		s.loading = p.log == nil || p.log.loading
		s.failed = p.log != nil && p.log.err != nil
		return s
	}
	rows := a.statsWorks(p)
	s.works = len(rows)
	first := statsShowNew
	if p.rng == readstats.All {
		first = statsShowAll
	}
	for i, f := range [4]int{first, statsShowLatest, statsShowDone, statsShowReread} {
		g := rsDoneGroup{filter: f}
		for _, w := range rows {
			if !w.shows(f) {
				continue
			}
			if len(g.works) < rsDoneGroupN {
				g.works = append(g.works, w)
			} else {
				g.more++
			}
		}
		s.groups[i] = g
	}
	for _, w := range rows {
		s.chapters += w.chapters
		s.rereads += w.rereads
	}
	return s
}

// rsDone shows four groups on one row if wide enough, otherwise two per row. With regroup it has just gone from one to the other.
func (a *app) rsDone(p *readStatsPage, form rsForm, regroup bool) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	card := a.rsGlide(p, "done", rsCard("stats-done"))
	// On its way to another height it may have more than it shows.
	card.Style(style.When(func() bool { return a.sidePose != nil && a.sidePose.Get() != boolF(a.sideOpen()) }, style.Overflow(style.Clip)))
	card.Role(ui.RoleGroup).Label(m.StatsDone()).Children(func() {
		ui.DynamicOn(live(func() rsWorksSig { return a.rsWorksSigOf(p) }), func(rsWorksSig) {
			s := a.rsDoneOf(p)
			note := ""
			if !s.loading && !s.failed {
				note = m.StatsDoneLine(s.chapters, s.works)
			}
			rsCardHead(m.StatsDone(), note, nil)
			switch {
			case s.failed:
				ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
					cardProblem(homeStatsErrorMessage(m, p.log.err), m.HomeRetryStats(), func() { a.retryStats(p) })
				})
				return
			case s.loading:
				ui.Row().Style(style.Height(rsRankRowH), style.Justify(style.Center), style.Align(style.Center)).Children(func() { spinner() })
				return
			}
			// Rereads require session data and are only available from duration-aware backends.
			if p.timed && s.chapters > 0 {
				rsDoneBar(m, s.chapters-s.rereads, s.rereads)
			}
			cols := 4
			if form.low {
				cols = 2
			}
			const gap = 16
			rows := ui.Column().Style(style.Gap(gap))
			if regroup {
				fadeIn(rows, contSwapAnim)
				regroup = false
			}
			rows.Children(func() {
				for i := 0; i < len(s.groups); i += cols {
					ui.Row().Style(style.Gap(gap), style.Align(style.Start)).Children(func() {
						for _, g := range s.groups[i : i+cols] {
							a.rsDoneGroupView(p, g).Style(style.Grow(1), style.Basis(0))
						}
					})
				}
			})
		})
	})
	return card
}

func rsDoneBar(m locales.Messages, fresh, again int) {
	ink := statsColors(ui.Untrack(ui.Current().Theme))
	total := fresh + again
	ui.Column().Style(style.Gap(8)).Children(func() {
		ui.Box().Role(ui.RoleImage).Label(m.StatsDoneBarAria(fresh, again)).Style(style.Height(rsDoneBarH), style.Radius(rsDoneBarH/2),
			style.Background(ink.track)).Draw(func(pt *ui.Painter, r ui.Rect) {
			if total <= 0 {
				return
			}
			k := float32(fresh) / float32(total)
			if fresh > 0 {
				pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}, ink.soft, r.H/2)
			}
			if again > 0 {
				x := r.X + r.W*k
				pt.Fill(ui.Rect{X: x, Y: r.Y, W: r.X + r.W - x, H: r.H}, ink.strong, r.H/2)
			}
		})
		ui.Row().IgnoreInput(true).Style(style.Gap(16), style.Align(style.Center)).Children(func() {
			legend := func(col style.Color, text string) {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Box().Style(style.Width(rsDoneLegendDot), style.Height(rsDoneLegendDot), style.Radius(2), style.Background(col))
					ui.Text(text).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
				})
			}
			legend(ink.soft, m.StatsDoneNew(fresh))
			legend(ink.strong, m.StatsDoneReread(again))
			ui.Spacer()
			share := 0
			if total > 0 {
				share = (again*100 + total/2) / total
			}
			ui.Text(m.StatsDoneShare(share)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
	})
}

func rsDoneGroupName(m locales.Messages, filter int) string {
	if filter == statsShowAll {
		return m.StatsGroupEver()
	}
	return rsWorksFilters(m)[filter]
}

func (a *app) rsDoneGroupView(p *readStatsPage, g rsDoneGroup) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	name := rsDoneGroupName(m, g.filter)
	col := ui.Column().Role(ui.RoleGroup).Label(name).Style(style.Gap(8), style.MinWidth(0))
	col.Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(name).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
			ui.Text(strconv.Itoa(len(g.works)+g.more)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
		if len(g.works) == 0 {
			ui.Text(m.StatsGroupNone()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted))
			return
		}
		for _, w := range g.works {
			mg := w.m
			note := rsDoneNote(a, m, g.filter, w)
			slot := "done:" + strconv.Itoa(g.filter) + ":" + strconv.FormatInt(w.key, 10)
			row := ui.ButtonBase().Key(slot).Label(mg.title+" "+note).Style(
				style.Gap(10), style.Align(style.Center), style.Radius(8), style.Padding(3, 6), style.Margin(-3, -6),
				style.Hover(style.Background(rowHover)),
			)
			row.Children(func() {
				cover := ui.Box().Style(style.Width(rsDoneCoverW), style.Height(rsDoneCoverH), style.Overflow(style.Clip),
					style.NoShrink(true), style.Background(ink.track))
				a.statsDetailCover(row, cover, mg, slot, 3)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(mg.title).Style(style.FontSize(fontSmall), style.SingleLine(true), style.MinWidth(0))
					if note != "" {
						ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
					}
				})
			})
		}
		if g.more > 0 {
			filter := g.filter
			key := "done-more:" + strconv.Itoa(filter)
			row := ui.ButtonBase().Key(key).Label(m.StatsGroupMore(g.more)).Style(
				style.Gap(2), style.Align(style.Center), style.Radius(6), style.Padding(2, 6), style.Margin(0, -6), style.AlignSelf(style.Start),
				style.Hover(style.Background(rowHover)),
			)
			hov := ui.NewSignal(false)
			row.OnHover(hov.Set)
			row.OnClick(act(func() { a.openStatsWorks(p, filter, key) })).Children(func() {
				ui.Text(m.StatsGroupMore(g.more)).Style(a.rsWorksLink(p, key), style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
				animIcon(iconChevronRight, 12, iconAnimOpts{Hovered: hov.Get, Color: ink.muted})
			})
		}
	})
	return col
}

// rsDoneNote explains why a work belongs to this group.
func rsDoneNote(a *app, m locales.Messages, filter int, w statsWork) string {
	switch filter {
	case statsShowNew:
		return m.StatsNoteStarted(a.rsDate(m, w.first))
	case statsShowDone:
		return m.StatsWorkAllRead(w.lib.total)
	case statsShowReread:
		return m.StatsDoneReread(w.rereads)
	case statsShowLatest:
		if w.name != "" {
			return w.name
		}
		return m.StatsWorkCaughtUpPlain()
	}
	return a.rsDate(m, w.last)
}

// rsWorksAll navigates from Most Read to the works list once its rows have been built.
func (a *app) rsWorksAll(p *readStatsPage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ink := statsColors(ui.Untrack(c.Theme))
	ui.DynamicOn(live(func() rsWorksSig { return a.rsWorksSigOf(p) }), func(rsWorksSig) {
		n := len(a.statsWorks(p))
		if n == 0 {
			return
		}
		const key = "stats-works-all"
		row := ui.ButtonBase().Key(key).Label(m.StatsWorksAll(n)).Style(
			style.Gap(2), style.Align(style.Center), style.Radius(6), style.Padding(4, 6), style.Margin(-4, -6), style.AlignSelf(style.Start),
			style.Hover(style.Background(rowHover)),
		)
		hov := ui.NewSignal(false)
		row.OnHover(hov.Set)
		row.OnClick(act(func() { a.openStatsWorks(p, statsShowAll, key) })).Children(func() {
			ui.Text(m.StatsWorksAll(n)).Style(a.rsWorksLink(p, key), style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
			animIcon(iconChevronRight, 12, iconAnimOpts{Hovered: hov.Get, Color: ink.muted})
		})
	})
}
