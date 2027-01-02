package app

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// This summary uses each chapter's last read time, not session durations (see internal/home/stats.go).
// The fixed 250-unit body fits a 46-unit summary row, a 152-unit heatmap (month labels, gap, and seven rows), and a 16-unit legend, with 18-unit gaps.
const (
	heatCell     = 16
	heatGap      = 3
	heatStep     = heatCell + heatGap
	heatR        = 4
	heatLegend   = 12
	heatLabelW   = 16
	heatLabelX   = heatLabelW + 8
	heatMonthH   = 16
	heatTop      = heatMonthH + 6
	heatH        = heatTop + 7*heatStep - heatGap
	statsGap     = 18
	statsFigH    = 46
	statsFigGap  = 16
	statsSideMin = 272
	statsSideGap = 24
	heatTipW     = 220
	heatTipLift  = 10
	heatGrowTo   = 1.45
	statsChipH   = 18
	statsCoverW  = 15
	statsCoverH  = 20
)

var heatAlpha = [5]float32{0.07, 0.22, 0.4, 0.62, 0.9}

// Reveal the heatmap column by column and animate numbers and charts from zero.
const (
	enterColStep = 14 * time.Millisecond
	enterCellIn  = 320 * time.Millisecond
	enterCellPop = 420 * time.Millisecond
	enterRollAt  = 120 * time.Millisecond
	enterRoll    = 900 * time.Millisecond
)

var (
	heatHoverGrow = webSpring(180*time.Millisecond, 0.12)
	heatTipSlide  = webSpring(220*time.Millisecond, 0.08)
)

// Tests can lower the history page size to exercise pagination.
var statsPage = 1000

type homeStats struct {
	reads       []statRead
	gen         int // The Home generation for which this history was requested.
	seq         int
	loaded      bool
	loading     bool
	cancel      context.CancelFunc
	worksCancel context.CancelFunc
	err         error
	rev         int
	sum         home.Stats
	sumKey      statsKey
	sumRev      int // Advances when sum is rebuilt.
	// sumReads caches the last summary inputs after mapping works to representative members; sumLibrary records the library revision.
	// Do not rebuild a year's summary for a library-only refresh that did not change the grouped reads or their source IDs.
	sumReads   []home.StatRead
	sumSources []int
	sumLibrary int
	enterAt    time.Time // First successful history load; subsequent refreshes do not replay the entrance.
}

// Keep hidden history records until aggregation applies the visibility rule.
type statRead struct {
	home.StatRead
	hiddenAt int64
}

type statsKey struct {
	rev int
	day int
	// Membership changes can alter the grouping by work, even if the reading records did not change.
	marks int
}

func (a *app) homeShows(id string) bool { return !slices.Contains(a.homeLayout().Hidden, id) }

func (a *app) homeLazy(p *homePage) {
	if (a.homeShows("stats") || a.widgets != nil) && p.stats.gen != p.gen {
		a.loadStats(p)
	}
	if a.homeWantsQueue() {
		a.watchQueue()
	}
}

func (a *app) loadStats(p *homePage) {
	st := &p.stats
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	if st.worksCancel != nil {
		st.worksCancel()
		st.worksCancel = nil
	}
	st.seq++
	st.gen, st.loading = p.gen, true
	seq, since := st.seq, home.StatsSince(a.now)
	reqCtx, reqCancel := a.homeReqCtx()
	st.cancel = reqCancel
	s := a.conn
	a.later(func() func() {
		defer reqCancel()
		var reads []statRead
		var err error
		for cursor := ""; ; {
			if err = reqCtx.Err(); err != nil {
				break
			}
			var page backend.Page[backend.Read]
			page, err = s.History(reqCtx, backend.ReadsQuery{Cursor: cursor, Limit: statsPage, Since: since})
			if err != nil {
				break
			}
			for _, n := range page.Items {
				x := statRead{home.StatRead{Manga: n.Manga.ID, At: n.Chapter.LastReadAt, Read: n.Chapter.Read}, n.Chapter.HiddenAt}
				reads = append(reads, x)
			}
			if page.Next == "" {
				break
			}
			if len(page.Items) == 0 {
				err = errStatsIncomplete
				break
			}
			cursor = page.Next
		}
		return func() {
			defer a.settleQuit() // On quit, wait for the fetch used to prepare the Reading Statistics widget.
			if seq != st.seq {
				return
			}
			st.cancel = nil
			st.loading = false
			if err != nil {
				st.err = err
				return
			}
			if !st.loaded {
				st.enterAt = a.now
			}
			st.reads, st.loaded, st.err = reads, true, nil
			st.rev++
			a.saveHomeStats(reads)
			a.writeStatsWidget(p)
			a.loadStatWorks(p, seq)
		}
	})
}

var errStatsIncomplete = errors.New("reading stats are incomplete")

// Fetch titles and covers for works absent from the library, such as those read while browsing, and cache them as strays.
func (a *app) loadStatWorks(p *homePage, seq int) {
	st := &p.stats
	if st.worksCancel != nil {
		st.worksCancel()
		st.worksCancel = nil
	}
	var ids []int
	for _, r := range st.reads {
		if a.statManga(r.Manga) == nil && !slices.Contains(ids, r.Manga) {
			ids = append(ids, r.Manga)
		}
	}
	if len(ids) == 0 {
		return
	}
	reqCtx, reqCancel := a.homeReqCtx()
	st.worksCancel = reqCancel
	s := a.conn
	a.later(func() func() {
		defer reqCancel()
		found, err := s.MangaSummaries(reqCtx, ids)
		return func() {
			if seq != st.seq {
				return
			}
			st.worksCancel = nil
			if err != nil {
				return
			}
			for _, n := range found {
				a.laterRef(libraryManga(n))
			}
			a.startCoverWorkers()
			a.writeStatsWidget(p) // A newly resolved title can affect the most-read widget entry.
		}
	})
}

// Avoid mangaRef here: a lookup must not create an untitled stray.
func (a *app) statManga(id int) *manga {
	if m := a.mangaByID(id); m != nil {
		return m
	}
	if m := a.strays[id]; m != nil && m.title != "" {
		return m
	}
	return nil
}

// statWorks returns up to n visible works. sources supplies the members actually read in the summary period for each work.
// reps contains the corresponding summary IDs, which may differ from the displayed member IDs.
func (a *app) statWorks(ids []int, sources func(id int) []int, n int) (out []*manga, reps []int) {
	for _, id := range ids {
		if len(out) == n {
			break
		}
		if m := a.statShown(id, sources(id), func(m *manga) bool { return !a.homeHidden(m) }); m != nil {
			out, reps = append(out, m), append(reps, id)
		}
	}
	return out, reps
}

func (a *app) homeStatsSum(p *homePage) home.Stats {
	st := &p.stats
	key := statsKey{st.rev, a.now.Year()*1000 + a.now.YearDay(), a.marks.rev}
	if key == st.sumKey && a.libraryRev == st.sumLibrary {
		return st.sum
	}
	reads := make([]home.StatRead, 0, len(st.reads))
	// Group reads by the same work key as the stats page, falling back to library work cards without personal groups.
	// Prefer an in-library member as the representative; break ties by read recency.
	// Keep the actual source of each read so a hidden representative can only be replaced by another source read in that period.
	var sources []int
	latest := map[int64]home.StatRead{}
	for _, r := range st.reads {
		if home.Visible(r.At, r.hiddenAt) {
			reads, sources = append(reads, r.StatRead), append(sources, r.Manga)
			k := a.statsWorkKey(r.Manga)
			if l, ok := latest[k]; !ok || a.statRepBetter(r.StatRead, l) {
				latest[k] = r.StatRead
			}
		}
	}
	for i := range reads {
		reads[i].Manga = latest[a.statsWorkKey(reads[i].Manga)].Manga
	}
	st.sumLibrary = a.libraryRev
	// Progress or download updates can change the library revision without changing the summary inputs.
	if key == st.sumKey && slices.Equal(reads, st.sumReads) && slices.Equal(sources, st.sumSources) {
		return st.sum
	}
	st.sum, st.sumKey, st.sumReads, st.sumSources = home.SummarizeSources(reads, sources, a.now), key, reads, sources
	st.sumRev++
	return st.sum
}

// statShown searches only sources read in the period, most recent first, and tries the representative first if it was read.
// Skip sources with no title or rejected by shown; return nil when none qualify.
// Never attribute the period's reads from a hidden source to a member not read in that period.
func (a *app) statShown(id int, sources []int, shown func(*manga) bool) *manga {
	cands := sources
	if slices.Contains(sources, id) {
		cands = append([]int{id}, slices.DeleteFunc(slices.Clone(sources), func(c int) bool { return c == id })...)
	}
	for _, c := range cands {
		if m := a.statManga(c); m != nil && shown(m) {
			return m
		}
	}
	return nil
}

// countSources indexes the source lists of ranked or daily completed works by summary ID for statWorks.
func countSources(ws []home.WorkCount) func(int) []int {
	m := make(map[int][]int, len(ws))
	for _, w := range ws {
		m[w.Manga] = w.Sources
	}
	return func(id int) []int { return m[id] }
}

// statRepBetter prefers an in-library member because its metadata is already available.
// When both or neither are in the library, prefer the most recently read member; an unresolved title can prevent display.
func (a *app) statRepBetter(r, l home.StatRead) bool {
	if in := a.mangaByID(r.Manga) != nil; in != (a.mangaByID(l.Manga) != nil) {
		return in
	}
	return r.At > l.At || r.At == l.At && r.Manga < l.Manga
}

func (a *app) statsBlock(p *homePage, w float32) (homeBlock, bool) {
	st := &p.stats
	m := a.messages()
	meta := m.HomeStatsBasis()
	if !st.loaded || !a.homeStatsSum(p).Any {
		if st.err == nil {
			return homeBlock{}, false
		}
		return homeBlock{meta: meta, sig: func() string { return homeStatsErrorMessage(a.messages(), st.err) }, body: func() {
			ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() { a.statsError(p) })
		}}, true
	}
	room := a.statsRoomOf(p, w)
	b := homeBlock{meta: meta, sig: func() string { return a.statsSig(p, room) }, body: func() { a.statsView(p, room) }}
	if st.err != nil {
		b.action = func() { a.statsError(p) }
	}
	return b, true
}

// statsSig covers the works shown at rest. The heatmap's tooltip looks its works up when it opens.
func (a *app) statsSig(p *homePage, room statsRoom) string {
	st := &p.stats
	s := a.homeStatsSum(p)
	var g homeSig
	g.add(
		heatWeeks(room.to), heatWeeks(room.other),
		statsSide(room.to), statsSide(room.other),
		statsFigures(room.to+2*homeCardPad), statsFigures(room.other+2*homeCardPad),
		st.sumRev, st.enterAt,
	)
	if st.err != nil {
		g.add(homeStatsErrorMessage(a.messages(), st.err))
	}
	works, _ := a.statWeekWorks(s.WeekWorks, s.WeekSources)
	for _, m := range works {
		g.manga(m)
	}
	if statsSide(max(room.to, room.other)) {
		works, _, _ := a.statTopWorks(s)
		for _, m := range works {
			g.manga(m)
		}
	}
	return g.String()
}

func (a *app) statWeekWorks(ids []int, sources map[int][]int) ([]*manga, []int) {
	return a.statWorks(ids, func(id int) []int { return sources[id] }, 3)
}

// statTopWorks also returns the chapter count of each summary ID.
func (a *app) statTopWorks(s home.Stats) (works []*manga, reps []int, count map[int]int) {
	ids := make([]int, len(s.Top))
	count = map[int]int{}
	for j, w := range s.Top {
		ids[j], count[w.Manga] = w.Manga, w.N
	}
	works, reps = a.statWorks(ids, countSources(s.Top), 3)
	return works, reps, count
}

func (a *app) statsError(p *homePage) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.MinWidth(0), style.Shrink(1)).Children(func() {
		cardProblem(homeStatsErrorMessage(m, p.stats.err), m.HomeRetryStats(), func() { a.loadStats(p) })
	})
}

// Allow about 110 units of outer card width per metric and its chart.
func statsFigures(cardW float32) int {
	switch {
	case cardW < 480:
		return 3
	case cardW < 760:
		return 4
	case cardW < 1000:
		return 5
	}
	return 6
}

// Cell size is fixed by card height; width only changes how many recent weeks fit.
func heatWeeks(inner float32) int {
	return max(1, min(home.HeatWeeks, int((inner-heatLabelX+heatGap)/heatStep)))
}

func heatWidth(weeks int) float32 { return float32(weeks*heatStep - heatGap) }

// Show the 30-day most-read list only when it fits beside the full-year heatmap.
func statsSide(inner float32) bool {
	return heatWeeks(inner) == home.HeatWeeks && inner-heatLabelX-heatWidth(home.HeatWeeks) >= statsSideMin
}

type statFigure struct {
	rank  int // Keep lower ranks first on narrow cards without changing the display order.
	label string
	n     int
	unit  string
	aria  string
	mini  func(roll func() float32)
	chip  string
}

type statsInk struct {
	cell   [5]style.Color
	muted  style.Color
	track  style.Color
	soft   style.Color
	faint  style.Color
	strong style.Color
	card   style.Color
}

func statsColors(t *ui.Theme) statsInk {
	k := statsInk{
		muted:  t.TextMuted,
		track:  weekInk(t, 0.08, 0.06),
		soft:   weekInk(t, 0.32, 0.32),
		faint:  weekInk(t, 0.1, 0.1),
		strong: weekInk(t, 0.9, 0.9),
		card:   homeCardColor(t),
	}
	for i, x := range heatAlpha {
		k.cell[i] = weekInk(t, x, x)
	}
	return k
}

// Entrance progress runs from 0 to 1 and is immediately 1 with reduced motion.
func statsRoll(c *ui.Context, at time.Time) float32 {
	if at.IsZero() || ui.Untrack(c.Preferences).ReduceMotion {
		return 1
	}
	x := float32(c.Now().Sub(at)-enterRollAt) / float32(enterRoll)
	if x >= 1 {
		return 1
	}
	return statsEase(clamp01(x))
}

func statsEase(x float32) float32 { return 1 - (1-x)*(1-x)*(1-x) }

func statsRolled(n int, k float32) int { return int(statsRound(float32(n) * k)) }

func statsRound(x float32) float32 { return float32(math.Round(float64(x))) }

func watchRoll(roll func() float32, box ui.Element) {
	if ui.Untrack(roll) < 1 {
		ui.Watch(roll, func(float32, float32) { box.Repaint() })
	}
}

// statsRoom is the room of the card's content. As the sidebar moves, what depends on the room by steps lies between
// what it is at either end, as the room itself does.
type statsRoom struct{ w, to, other float32 }

func (a *app) statsRoomOf(p *homePage, w float32) statsRoom {
	if e := p.statsEnds; e[0] > 0 && a.sideMoving() {
		return statsRoom{w, e[0], e[1]}
	}
	return statsRoom{w, w, w}
}

func (a *app) statsView(p *homePage, room statsRoom) {
	c := ui.Current()
	at := p.stats.enterAt
	roll := ui.NewSignal(statsRoll(c, at))
	if ui.Untrack(roll.Get) < 1 {
		ui.OnFrame(func(ui.Frame) bool {
			v := statsRoll(c, at)
			roll.Set(v)
			return v < 1
		})
	}
	a.statsBody(p, room, roll.Get)
}

func (a *app) statsBody(p *homePage, room statsRoom, roll func() float32) {
	c := ui.Current()
	s := a.homeStatsSum(p)
	ink := statsColors(ui.Untrack(c.Theme))
	m := locales.In(c.Locale())
	weeks := heatWeeks(room.to)
	liveW := a.cardInnerW(p, "stats", room.w)
	mix := func(f func(w float32) float32) func() float32 {
		to, other := f(room.to), f(room.other)
		if to == other || room.to == room.other {
			return func() float32 { return to }
		}
		return func() float32 {
			return lerp(to, other, clamp01((liveW()-room.to)/(room.other-room.to)))
		}
	}
	heatW := mix(func(w float32) float32 { return heatWidth(heatWeeks(w)) })
	side := mix(func(w float32) float32 { return boolF(statsSide(w)) })
	hasSide := statsSide(room.to) || statsSide(room.other)
	maxFigs := max(statsFigures(room.to+2*homeCardPad), statsFigures(room.other+2*homeCardPad))
	from := (home.HeatWeeks - weeks) * 7
	done := s.Done(from)
	span := m.HomeStatsRangeWeeks(weeks)
	if weeks == home.HeatWeeks {
		span = m.HomeStatsRangeYear()
	}
	ui.Column().Style(style.Gap(statsGap)).Children(func() {
		a.statsFigureRowLive(s, roll, ink, maxFigs, func(rank int) func() float32 {
			return mix(func(w float32) float32 { return boolF(rank <= statsFigures(w+2*homeCardPad)) })
		})
		ui.Row().Style(style.Height(heatH)).Children(func() {
			heatDayLabels(s, ink)
			a.heatMap(p, &s, max(weeks, heatWeeks(room.other)), heatW, ink, span)
			if hasSide {
				a.statsTop(s, side, roll, ink)
			}
		})
		ui.Row().Style(style.Height(heatMonthH), style.Width(func() float32 { return heatLabelX + heatW() }), style.Shrink(1), style.Padding(0, 0, 0, heatLabelX), style.Gap(4), style.Align(style.Center)).Children(func() {
			ui.Text(func() string { return m.HomeStatsRangeRead(span, statsRolled(done, roll())) }).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Text(m.HomeStatsLess()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.Margin(0, 2, 0, 0))
			for _, x := range ink.cell {
				ui.Box().Style(style.Width(heatLegend), style.Height(heatLegend), style.Radius(heatR), style.NoShrink(true), style.Background(x))
			}
			ui.Text(m.HomeStatsMore()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.Margin(0, 0, 0, 2))
		})
	})
}

// shows is how far the figure of a rank is in, from 0 to 1.
func (a *app) statsFigureRow(s home.Stats, roll func() float32, ink statsInk, shows func(rank int) float32) {
	maxFigs := 0
	for rank := 1; rank <= 6; rank++ {
		if shows(rank) > 0 {
			maxFigs = rank
		}
	}
	a.statsFigureRowLive(s, roll, ink, maxFigs, func(rank int) func() float32 {
		v := shows(rank)
		return func() float32 { return v }
	})
}

func (a *app) statsFigureRowLive(s home.Stats, roll func() float32, ink statsInk, maxFigs int, shows func(rank int) func() float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	week := s.Heat[(home.HeatWeeks-1)*7:]
	monthDate := time.Date(s.First.Year(), s.Month, 1, 12, 0, 0, 0, s.First.Location())
	month := m.HomeStatsMonthDone(int(monthDate.Month()))
	delta := s.MonthDone - s.PrevSame
	figs := []statFigure{
		{rank: 1, label: m.HomeStatsWeekDone(), n: s.WeekDone, unit: homeStatsChapterUnit(m, s.WeekDone),
			aria: m.HomeStatsWeekDoneAria(s.WeekDone), mini: func(roll func() float32) { weekBars(week, s.Today%7, roll, ink) }},
		{rank: 4, label: m.HomeStatsWeekRead(), n: len(s.WeekWorks), unit: homeStatsWorkUnit(m, len(s.WeekWorks)),
			aria: m.HomeStatsWeekReadAria(len(s.WeekWorks)), mini: func(roll func() float32) { a.weekCovers(s.WeekWorks, s.WeekSources, roll, ink) }},
		{rank: 2, label: m.HomeStatsStreak(), n: s.Streak, unit: homeStatsDayUnit(m, s.Streak),
			aria: m.HomeStatsStreakAria(s.Streak), mini: func(roll func() float32) { streakDots(s.Heat[max(0, s.Today-6):s.Today+1], roll, ink) }},
		{rank: 3, label: month, n: s.MonthDone, unit: homeStatsChapterUnit(m, s.MonthDone), chip: homeStatsMonthChip(m, delta),
			aria: homeStatsMonthAria(m, month, s.MonthDone, delta)},
		{rank: 5, label: m.HomeStatsLongest(), n: s.Longest, unit: homeStatsDayUnit(m, s.Longest)},
		{rank: 6, label: m.HomeStatsYearDone(), n: s.YearDone, unit: homeStatsChapterUnit(m, s.YearDone),
			aria: m.HomeStatsYearDoneAria(s.YearDone), mini: func(roll func() float32) { yearBars(s.YearMonths[:s.Month], roll, ink) }},
	}
	if s.Longest > 0 {
		endDate := s.Day(s.LongestEnd)
		end := homeMonthShort(m, endDate)
		figs[4].chip, figs[4].aria = end, m.HomeStatsLongestAria(s.Longest, end)
	} else {
		figs[4].aria = m.HomeStatsLongestEmptyAria(s.Longest)
	}
	ui.Row().Style(style.Height(statsFigH), style.Gap(statsFigGap)).Children(func() {
		for _, f := range figs {
			if f.rank > maxFigs {
				continue
			}
			k := shows(f.rank)
			// The gap before it comes in with it.
			statFigureView(f, roll, ink).Style(
				style.Grow(k), style.Opacity(k),
				style.Margin(func() style.Edges { return style.Pad(0, 0, 0, (k()-1)*statsFigGap) }),
			)
		}
	})
}

func statFigureView(f statFigure, roll func() float32, ink statsInk) ui.Element {
	return ui.Column().Key("fig:"+strconv.Itoa(f.rank)).Style(style.Basis(0), style.MinWidth(0), style.Gap(4), style.Overflow(style.Clip)).Label(f.aria).Children(func() {
		ui.Text(f.label).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
		ui.Row().Style(style.Height(26), style.Gap(8), style.Align(style.End)).Children(func() {
			ui.Row().Style(style.Gap(3), style.Align(style.Baseline), style.NoShrink(true)).Children(func() {
				ui.Box().Children(func() {
					ui.Text(strconv.Itoa(f.n)).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true), style.Opacity(0))
					ui.Text(func() string { return strconv.Itoa(statsRolled(f.n, roll())) }).Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true), style.Position(style.Absolute), style.Left(0), style.Top(0))
				})
				ui.Text(f.unit).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
			})
			switch {
			case f.chip != "":
				ui.Box().Style(style.Height(statsChipH), style.Padding(0, 7), style.Radius(statsChipH/2), style.Margin(0, 0, 4, 0), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(ink.track), style.Opacity(roll)).
					Children(func() {
						ui.Text(f.chip).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
					})
			case f.mini != nil:
				f.mini(roll)
			}
		})
	})
}

const (
	miniBarW   = 5
	miniBarGap = 2
	miniBarH   = 22
	miniDot    = 5
	miniDotGap = 3
	monthBarW  = 4
)

// Show Monday through Sunday, emphasize today, and use short muted bars for future days.
func weekBars(week []int, today int, roll func() float32, ink statsInk) {
	top := 1
	for _, n := range week {
		top = max(top, n)
	}
	box := ui.Box().Style(style.Width(7*miniBarW+6*miniBarGap), style.Height(miniBarH), style.Margin(0, 0, 3, 0), style.NoShrink(true))
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		k := ui.Untrack(roll)
		for i, n := range week {
			h, col := float32(3), ink.soft
			switch {
			case n < 0:
				col = ink.faint
			default:
				h = max(3, statsRound(float32(n)/float32(top)*miniBarH*k))
				if i == today {
					col = ink.strong
				}
			}
			pt.Fill(ui.Rect{X: r.X + float32(i*(miniBarW+miniBarGap)), Y: r.Y + r.H - h, W: miniBarW, H: h}, col, 2)
		}
	})
	watchRoll(roll, box)
}

func yearBars(months []int, roll func() float32, ink statsInk) {
	top := 1
	for _, n := range months {
		top = max(top, n)
	}
	n := len(months)
	box := ui.Box().Style(style.Width(float32(n*monthBarW+(n-1)*miniBarGap)), style.Height(miniBarH), style.Margin(0, 0, 3, 0), style.NoShrink(true))
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		k := ui.Untrack(roll)
		for i, v := range months {
			h := max(3, statsRound(float32(v)/float32(top)*miniBarH*k))
			col := ink.soft
			if i == n-1 {
				col = ink.strong
			}
			pt.Fill(ui.Rect{X: r.X + float32(i*(monthBarW+miniBarGap)), Y: r.Y + r.H - h, W: monthBarW, H: h}, col, 2)
		}
	})
	watchRoll(roll, box)
}

// Reveal seven daily dots in order, filled only when a chapter was completed.
func streakDots(days []int, roll func() float32, ink statsInk) {
	box := ui.Box().Style(style.Width(7*miniDot+6*miniDotGap), style.Height(miniDot), style.Margin(0, 0, 8, 0), style.NoShrink(true))
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		k := ui.Untrack(roll)
		for j, n := range days {
			sc := clamp01(k*9 - float32(j))
			d := miniDot * sc
			if d <= 0 {
				continue
			}
			cx := r.X + float32(j*(miniDot+miniDotGap)) + miniDot/2
			box := ui.Rect{X: cx - d/2, Y: r.Y + (miniDot-d)/2, W: d, H: d}
			if n > 0 {
				pt.Fill(box, ink.strong, d/2)
			} else {
				pt.Border(box, ink.soft, 1, d/2)
			}
		}
	})
	watchRoll(roll, box)
}

func (a *app) weekCovers(ids []int, sources map[int][]int, roll func() float32, ink statsInk) {
	works, _ := a.statWeekWorks(ids, sources)
	ui.Row().Style(style.Margin(0, 0, 3, 0), style.NoShrink(true)).Children(func() {
		for j, m := range works {
			idx := float32(j)
			box := ui.Box().Key("cover:"+strconv.Itoa(m.id)).Style(
				style.Width(statsCoverW), style.Height(statsCoverH), style.Radius(miniR),
				style.Overflow(style.Clip), style.NoShrink(true),
				style.BorderWidth(1.5), style.BorderColor(ink.card), style.Background(ink.track),
				style.Opacity(func() float32 { return clamp01(roll()*3 - idx*0.6) }),
				style.X(func() float32 { return statsRound((1 - clamp01(roll()*2-idx*0.3)) * -6) }),
			)
			if j > 0 {
				box.Style(style.Margin(0, 0, 0, -5))
			}
			box.Children(func() { a.coverArt(box, m, false) })
		}
	})
}

func heatDayLabels(s home.Stats, ink statsInk) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(style.Width(heatLabelW), style.Margin(0, 8, 0, 0), style.Padding(heatTop, 0, 0, 0), style.Gap(heatGap), style.NoShrink(true)).Children(func() {
		for i := range home.WeekDays {
			label := ""
			if i%2 == 0 && i < 5 {
				label = m.HomeWeekdayNarrow(s.Day(i))
			}
			ui.Box().Style(style.Height(heatCell), style.Justify(style.Center)).Children(func() {
				if label != "" {
					ui.Text(label).Key("day"+strconv.Itoa(i)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true))
				}
			})
		}
	})
}

// One Draw call avoids laying out 371 elements per frame. The map is width wide, less than its weeks while the sidebar moves. Anchor the latest week on the right and clip older weeks first.
func (a *app) heatMap(p *homePage, s *home.Stats, weeks int, width func() float32, ink statsInk, span string) {
	full := heatWidth(weeks)
	hidden := home.HeatWeeks - weeks
	heat := s.Heat
	c := ui.Current()
	box := ui.Box().Key("heat").Style(style.Width(width), style.Shrink(1), style.MinWidth(0), style.Height(heatH)).
		Role(ui.RoleImage).Label(locales.In(c.Locale()).HomeStatsHeatAria(span))
	boxSize := box.Size()
	boxW := func() float32 {
		if w := boxSize.Get().Width; w > 0 {
			return w
		}
		return width()
	}
	hvSig := ui.NewSignal(-1)
	var ptrWinX, ptrWinY float32
	hasPtr := false
	hitAt := func(px, py float32) int {
		w := ui.Untrack(boxW)
		if px < 0 || py < 0 || px >= w || py >= heatH {
			return -1
		}
		left := w - full
		col := int((px - left) / heatStep)
		row := int((py - heatTop) / heatStep)
		if px >= left && py >= heatTop && col >= 0 && col < weeks && row >= 0 && row < 7 {
			j := (hidden+col)*7 + row
			if home.HeatLevel(heat[j]) >= 0 {
				return j
			}
		}
		return -1
	}
	box.OnPointerMove(func(px, py float32) {
		b := box.Bounds()
		ptrWinX, ptrWinY, hasPtr = b.X+px, b.Y+py, true
		hvSig.Set(hitAt(px, py))
	})
	box.OnHover(func(in bool) {
		if !in {
			hasPtr = false
			hvSig.Set(-1)
		}
	})
	syncHover := func() {
		if hvSig.Peek() < 0 {
			return
		}
		if !hasPtr {
			hvSig.Set(-1)
			return
		}
		b := box.Bounds()
		if b.W <= 0 || b.H <= 0 {
			hvSig.Set(-1)
			return
		}
		hvSig.Set(hitAt(ptrWinX-b.X, ptrWinY-b.Y))
	}
	ui.Watch(boxSize.Get, func(sz, old ui.Size) {
		if sz != old {
			syncHover()
		}
	})
	if a.sidePose != nil {
		ui.Watch(a.sidePose.Get, func(v, old float32) {
			if v != old {
				syncHover()
			}
		})
	}
	// Grow the hovered cell; the previous cell shrinks from its current animated size.
	grow := ui.NewAnimated(0, heatHoverGrow)
	shrink := ui.NewAnimated(0, heatHoverGrow)
	prev := -1
	ui.Watch(hvSig.Get, func(i, old int) {
		if old >= 0 {
			prev = old
			shrink.Jump(grow.Peek())
			shrink.Set(0)
		}
		if i >= 0 {
			grow.Jump(0)
			grow.Set(1)
		}
		box.Repaint()
	})
	repaint := func(float32, float32) { box.Repaint() }
	ui.Watch(grow.Get, repaint)
	ui.Watch(shrink.Get, repaint)
	enterAt := p.stats.enterAt
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		cur := hvSig.Peek()
		back := -1
		if prev != cur && shrink.Peek() > 0.001 {
			back = prev
		}
		x0 := r.X + r.W - full
		t := time.Duration(math.MaxInt64)
		if !enterAt.IsZero() && !kitPainterPrefs(pt).ReduceMotion {
			t = pt.Now().Sub(enterAt)
		}
		moving := false
		pt.Clip(ui.Rect{X: r.X, Y: r.Y, W: r.W + 4, H: r.H + 4}, 0, func() {
			for col := range weeks {
				d := t - time.Duration(col)*enterColStep
				fade := clamp01(float32(d) / float32(enterCellIn))
				pop := 0.4 + 0.6*statsEase(clamp01(float32(d)/float32(enterCellPop)))
				if fade < 1 || pop < 1 {
					moving = true
				}
				if fade <= 0 {
					continue
				}
				for row := range 7 {
					j := (hidden+col)*7 + row
					lv := home.HeatLevel(heat[j])
					if lv < 0 || j == cur || j == back {
						continue
					}
					cx, cy := x0+float32(col*heatStep)+heatCell/2, r.Y+heatTop+float32(row*heatStep)+heatCell/2
					pt.Fill(heatSquare(cx, cy, heatCell*pop), fadeColor(ink.cell[lv], fade), heatR*pop)
				}
			}
			// Paint the enlarged cell last so it overlays its neighbors.
			big := func(j int, k float32) {
				col, row := j/7-hidden, j%7
				sz := heatCell * (1 + (heatGrowTo-1)*k)
				cx, cy := x0+float32(col*heatStep)+heatCell/2, r.Y+heatTop+float32(row*heatStep)+heatCell/2
				pt.Fill(heatSquare(cx, cy, sz), ink.cell[home.HeatLevel(heat[j])], heatR*sz/heatCell)
			}
			if back >= 0 {
				big(back, shrink.Peek())
			}
			if cur >= 0 {
				big(cur, grow.Peek())
			}
		})
		if moving {
			pt.RepaintNext()
		}
	})
	box.Children(func() {
		heatMonthsLive(s, hidden, weeks, boxW, full, ink)
		ui.Show(func() bool { return hvSig.Get() >= 0 }, func() {
			last := ui.Untrack(hvSig.Get)
			a.heatTip(s, func() int {
				if i := hvSig.Get(); i >= 0 {
					last = i
				}
				return last
			}, hidden, boxW, full, ink)
		})
	})
}

func heatSquare(cx, cy, size float32) ui.Rect {
	return ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}
}

func fadeColor(col style.Color, k float32) style.Color {
	col.A = uint8(float32(col.A)*k + 0.5)
	return col
}

// Label the column containing the first of each month, unless it is in the last two columns.
func heatMonthsLive(s *home.Stats, hidden, weeks int, boxW func() float32, full float32, ink statsInk) {
	c := ui.Current()
	m := locales.In(c.Locale())
	for col := range max(0, weeks-2) {
		for row := range 7 {
			d := s.Day((hidden+col)*7 + row)
			if d.Day() != 1 {
				continue
			}
			off := float32(col * heatStep)
			x := func() float32 { return boxW() - full + off }
			ui.Text(homeMonthShort(m, d)).Key("month:"+strconv.Itoa(col)).Style(
				style.Opacity(func() float32 { return clamp01(1 + x()/heatStep) }),
				style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true),
				style.Position(style.Absolute), style.Left(x), style.Top(0),
			)
		}
	}
}

// heatTip stays mounted to slide between cells. On first show it jumps to the current cell; while closing, day keeps the last cell.
func (a *app) heatTip(s *home.Stats, day func() int, hidden int, boxW func() float32, full float32, ink statsInk) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	ink.muted = panelMuted()
	tip := ui.Column().Key("heatTip").Style(
		style.Position(style.Absolute), style.Width(heatTipW),
		style.Left(func() float32 {
			w := boxW()
			left := w - full
			cx := left + float32((day()/7-hidden)*heatStep) + heatCell/2
			return min(max(cx, left+heatTipW/2), w-heatTipW/2) - heatTipW/2
		}),
		style.Bottom(func() float32 { return heatH - (heatTop + float32((day()%7)*heatStep) - heatTipLift) }),
		style.Padding(10-1, 12-1, 12-1, 12-1), style.Gap(8), style.Radius(16), style.ZIndex(5), style.Origin(0.5, 1),
		style.Enter(style.Scale(0.94), style.Opacity(0)), style.Exit(style.Scale(0.94), style.Opacity(0)),
		ui.Animate(&ui.Transition{Animation: heatTipSlide, Position: true, Pose: true, Opacity: true}),
	).IgnoreInput(true)
	panelGlass(tip)
	tip.Children(func() {
		ui.DynamicOn(day, func(i int) {
			n := s.Heat[i]
			d := s.Day(i)
			date := msgs.HomeStatsHeatDate(int(d.Month()), d.Day(), msgs.HomeWeekdayShort(d))
			if i == s.Today {
				date = msgs.HomeStatsTodayPrefix() + date
			}
			head := msgs.HomeStatsDayNone()
			if n > 0 {
				head = msgs.HomeStatsDayRead(n)
			}
			ids := make([]int, len(s.Works[i]))
			count := map[int]int{}
			for j, w := range s.Works[i] {
				ids[j], count[w.Manga] = w.Manga, w.N
			}
			ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
				ui.Text(head).Style(style.FontSize(fontBody), style.FontWeight(600), style.FontFeatures("tnum"), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Text(date).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true), style.NoShrink(true))
			})
			works, reps := a.statWorks(ids, countSources(s.Works[i]), 3)
			for j, m := range works {
				ui.Row().Key("tip:"+strconv.Itoa(m.id)).Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					box := ui.Box().Style(style.Width(18), style.Height(24), style.Radius(4), style.Overflow(style.Clip), style.NoShrink(true), style.Background(ink.track))
					box.Children(func() { a.coverArt(box, m, false) })
					ui.Text(m.title).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
					ui.Text(msgs.HomeChapters(count[reps[j]])).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
				})
			}
		})
	})
}

// in is how far the list is in, from 0 to 1.
func (a *app) statsTop(s home.Stats, in func() float32, roll func() float32, ink statsInk) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	works, reps, count := a.statTopWorks(s)
	most := 1
	for _, id := range reps {
		most = max(most, count[id])
	}
	ui.Column().Key("statsTop").Style(
		style.Grow(func() float32 {
			if in() <= 0 {
				return 0
			}
			return 1
		}), style.Basis(0), style.MinWidth(0),
		style.Margin(func() style.Edges { return style.Pad(0, 0, 0, statsSideGap*in()) }),
		style.Opacity(in), style.Gap(10),
		style.When(func() bool { return in() <= 0 }, style.Overflow(style.Clip)),
	).Role(ui.RoleGroup).Label(msgs.HomeStatsTop()).Children(func() {
		ui.Row().Style(style.Height(heatMonthH), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(msgs.HomeStatsTop()).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Text(msgs.HomeStatsTopTotal(s.TopWorks)).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
		for j, m := range works {
			n := count[reps[j]]
			idx := float32(j)
			bar := ink.soft
			if j == 0 {
				bar = ink.strong
			}
			ui.Row().Key("top:"+strconv.Itoa(m.id)).Style(
				style.Height(32), style.Gap(10), style.Align(style.Center),
				style.Opacity(func() float32 { return clamp01(roll()*3 - idx*0.5) }),
				style.X(func() float32 { return statsRound((1 - clamp01(roll()*2-idx*0.3)) * 8) }),
			).Children(func() {
				box := ui.Box().Style(style.Width(24), style.Height(32), style.Radius(4), style.Overflow(style.Clip), style.NoShrink(true), style.Background(ink.track))
				box.Children(func() { a.coverArt(box, m, false) })
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Baseline)).Children(func() {
						ui.Text(m.title).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						ui.Text(func() string { return msgs.HomeChapters(statsRolled(n, roll())) }).Style(style.FontSize(fontSmall), style.TextColor(ink.muted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
					})
					barBox := ui.Box().Style(style.Height(4), style.Radius(2), style.Background(ink.track))
					barBox.Draw(func(pt *ui.Painter, r ui.Rect) {
						pct := float32(n) / float32(most) * ui.Untrack(roll)
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * pct, H: r.H}, bar, 2)
					})
					watchRoll(roll, barBox)
				})
			})
		}
	})
}
