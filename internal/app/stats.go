package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
)

// The stats page fetches daily reading time, completed chapters, and pages in one report, then builds summaries, bars, and calendars locally.
// Fetch rankings and unique-page counts for each selected period. For backends without duration support (Suwayomi or older Shiki),
// count completed chapters by their last-read date in history instead.

const (
	statsTopN = 5
	// statsFillJobs limits concurrent requests for duration outside the ranking.
	statsFillJobs = 4
	// statsMaxSlices caps how many period rankings stay cached in memory.
	statsMaxSlices = 12
	// Refresh on return only after this interval to avoid repeated requests during quick navigation.
	statsRefresh = 30 * time.Second
)

// statsTopAll caps the per-period ranking. The works list and completion and rereading summary use it to recover imported duration.
// Tests lower the cap to exercise a full ranking.
var statsTopAll = 100

type readStatsPage struct {
	rng    readstats.Range
	metric int  // 0 for duration, 1 for chapters, and 2 for pages.
	picked bool // A user-selected metric takes precedence over the automatic duration-based choice.
	period readstats.Period
	placed bool // The first successful load has positioned period.

	book     *readstats.Book
	timed    bool        // The backend supplied reading duration and page counts.
	reads    []statsRead // Fallback history for backends without duration support.
	loading  bool
	err      error
	stale    bool
	loadedAt time.Time
	gen      int

	slices      map[statsSpan]*statsSlice
	sliceCtx    context.Context
	sliceCancel context.CancelFunc
	sliceSeq    uint64
	needPrune   bool
	log         *statsLog // Sessions and history used to summarize reads by work.
	logGen      int
	sig         statsBookSig    // Daily-report signature last applied to log; a matching signature avoids another session/history fetch.
	bookSig     statsBookSig    // Latest daily-report signature from loadStatsBook, used when openStats recovers a skipped log load.
	needLog     bool            // loadStatsBook saw a needed log refresh while the stats page was hidden.
	works       *statsWorksPage // Non-nil while the works list is open.
	wrows       statsWorksMemo

	list legacyListState
	bar  pageBar

	glides glides[string] // The cards, taken over as the sidebar brings the page to another form.
	form   rsForm

	clock    *rsClock
	motion   rsMotion
	figRolls [5]digitRoll
	busy     time.Time // Keep the animation clock ticking until this deadline.
	moving   time.Time // Suppress hover tooltips until the range change, page turn, or metric change settles. Entrance is excluded.
	enter    bool      // Defer the entrance animation until data arrives.
	view     latestView
	toDetail bool // Do not replay the entrance after returning from work details.
}

type statsSpan struct {
	rng   readstats.Range
	start int64
}

// statsSlice holds the per-period ranking and unique-page total.
type statsSlice struct {
	per readstats.Period // Use this ranking's period to fill durations, even after the user selects a different period.
	top []statsRank
	all []statsRank // Duration ranking capped at statsTopAll; it can include imported time missing from the reading log.
	// When the ranking reaches its cap, more caches supplemental durations (including imported time) for logged works outside it.
	more    map[int64]time.Duration
	filling bool
	filled  bool
	fillGen int
	fillSeq uint64
	fillCtx context.Context
	byWork  bool
	recent  bool // For history-only backends, rank by recency when the period has no completed chapters.
	unique  int
	loading bool
	loadCtx context.Context
	loaded  bool
	used    uint64
	err     error
}

type statsRank struct {
	m        *manga
	workID   int64 // Server work ID when the ranking is grouped by work.
	duration time.Duration
	chapters int
	last     time.Time // Last read time used for recency-based rankings.
}

type statsRead struct {
	manga        int
	title, cover string
	source       string
	chapter      string
	at           int64
	read         bool
}

// statsVisible reports whether the stats page is currently mounted and visible without a detail overlay.
func (a *app) statsVisible() bool {
	return a.screen == screenMain && a.section == sectionStats && a.shownDetail() == nil
}

// A confirmed report supersedes both the daily totals and the independent
// history/session log, even when the aggregate day signature is unchanged.
func (a *app) markStatsStale() {
	p := a.stats
	if p == nil {
		return
	}
	p.cancelSlice()
	p.gen++
	p.logGen++
	p.loading, p.stale, p.needLog = false, true, true
	if p.log != nil {
		p.log.loading = false
	}
}

func (a *app) openStats() *readStatsPage {
	p := a.stats
	if p == nil {
		p = &readStatsPage{rng: readstats.Week}
		a.stats = p
	}
	if !p.loading {
		if p.stale || p.book == nil || a.now.Sub(p.loadedAt) >= statsRefresh {
			a.loadStatsBook(p)
		} else if p.placed {
			// Recover a period whose ranking or supplemental fill was canceled when leaving the page,
			// as well as a reading log skipped when loadStatsBook finished while hidden.
			if sl := p.slice(); sl == nil || sl.err == nil {
				a.loadStatsSlice(p)
			}
			if p.timed && (p.needLog || p.log == nil || (!p.log.loading && p.log.err == nil && p.sig != p.bookSig)) {
				a.loadStatsLog(p, p.bookSig)
			}
		}
	}
	return p
}

func (a *app) statsOffset() time.Duration {
	_, off := a.now.Zone()
	return time.Duration(off) * time.Second
}

// loadStatsBook fetches the daily report and then replaces the ranking for the selected period.
func (a *app) loadStatsBook(p *readStatsPage) {
	// readingSent will resume a visible request once the batch settles.
	if a.reading.sending {
		p.stale = true
		return
	}
	p.cancelSlice()
	p.gen++
	gen := p.gen
	p.loading, p.stale = true, false
	s, ctx := a.conn, a.sessionCtx
	off, loc := a.statsOffset(), a.now.Location()
	a.later(func() func() {
		var rep backend.StatsReport
		var reads []statsRead
		var log *statsLog
		var err error
		timed := false
		if rs, ok := s.(backend.ReadingStats); ok {
			rep, err = rs.ReadingStats(ctx, backend.StatsQuery{Offset: off, Top: 1})
			timed = err == nil
			if errors.Is(err, backend.ErrNotSupported) {
				err = nil
			}
		}
		if !timed && err == nil {
			reads, err = statsHistory(ctx, s)
			if err == nil {
				log = buildStatsLog(nil, reads, loc)
			}
		}
		return func() {
			if gen != p.gen {
				return
			}
			p.loading = false
			p.loadedAt = a.now
			if err != nil {
				p.err = err
				return
			}
			p.err = nil
			p.timed, p.reads = timed, reads
			if timed {
				p.book = readstats.NewBook(rep.Days, loc)
				// If older records have no duration, default to chapter counts so the trend is not blank.
				if !p.picked {
					p.metric = 0
					if p.book.Summarize(p.book.First(), a.now.AddDate(0, 0, 1)).Duration <= 0 {
						p.metric = 1
					}
				}
			} else {
				p.book = readstats.NewBook(statsReadDays(reads, loc), loc)
			}
			// Recompute the all-time period on refresh; older records or a new calendar year can change its bounds.
			if !p.placed || p.period.Range == readstats.All {
				p.period = readstats.Current(p.rng, a.now, p.book.First())
				p.placed = true
			}
			p.cancelSlice()
			p.needPrune = p.needPrune || len(p.slices) > 0
			p.slices = nil
			sig := statsSigOf(rep.Days)
			p.bookSig = sig
			if !timed {
				p.log, p.sig, p.needLog = log, sig, false
			} else if p.log == nil || p.log.err != nil || p.sig != sig {
				p.needLog = true
			}
			if a.statsVisible() {
				a.loadStatsSlice(p)
				if p.needLog {
					a.loadStatsLog(p, sig)
				}
			}
		}
	})
}

// statsHistory reads all history pages. Backends without reading sessions only report each chapter's last-read time.
func statsHistory(ctx context.Context, s backend.Conn) ([]statsRead, error) {
	var out []statsRead
	for cursor := ""; ; {
		page, err := s.History(ctx, backend.ReadsQuery{Cursor: cursor, Limit: statsPage})
		if err != nil {
			return nil, err
		}
		for _, n := range page.Items {
			if !home.Visible(n.Chapter.LastReadAt, n.Chapter.HiddenAt) {
				continue
			}
			out = append(out, statsRead{manga: n.Manga.ID, title: n.Manga.Title, cover: n.Manga.Cover, source: n.Manga.SourceID, chapter: n.Chapter.Name, at: n.Chapter.LastReadAt, read: n.Chapter.Read})
		}
		if page.Next == "" {
			return out, nil
		}
		if len(page.Items) == 0 {
			return nil, errStatsIncomplete
		}
		cursor = page.Next
	}
}

// statsReadDays groups completed chapters by their last-read date in loc, without time or page totals.
func statsReadDays(reads []statsRead, loc *time.Location) []backend.StatsDay {
	count := map[time.Time]int{}
	for _, r := range reads {
		if r.read && r.at > 0 {
			count[readstats.Midnight(time.Unix(r.at, 0).In(loc), loc)]++
		}
	}
	out := make([]backend.StatsDay, 0, len(count))
	for d, n := range count {
		out = append(out, backend.StatsDay{Date: d, Chapters: n})
	}
	return out
}

func (p *readStatsPage) key() statsSpan { return statsSpan{p.period.Range, p.period.Start.Unix()} }

func (p *readStatsPage) slice() *statsSlice { return p.slices[p.key()] }

// cancelSlice cancels any in-flight ranking or supplemental duration fill for the active period.
func (p *readStatsPage) cancelSlice() {
	if p == nil {
		return
	}
	if p.sliceCancel != nil {
		p.sliceCancel()
		p.sliceCancel = nil
	}
	p.sliceCtx = nil
}

func (a *app) resetSliceCtx(p *readStatsPage) context.Context {
	p.cancelSlice()
	base := a.sessionCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	p.sliceCtx, p.sliceCancel = ctx, cancel
	return ctx
}

func (a *app) ensureSliceCtx(p *readStatsPage) context.Context {
	if p.sliceCtx != nil && p.sliceCtx.Err() == nil {
		return p.sliceCtx
	}
	return a.resetSliceCtx(p)
}

func (p *readStatsPage) touchSlice(sl *statsSlice) {
	if sl == nil {
		return
	}
	p.sliceSeq++
	sl.used = p.sliceSeq
}

// evictStatsSlices bounds cached period slices using LRU eviction while always preserving keep.
func (a *app) evictStatsSlices(p *readStatsPage, keep statsSpan) {
	if len(p.slices) <= statsMaxSlices {
		return
	}
	evicted := false
	for len(p.slices) > statsMaxSlices {
		var (
			victim  statsSpan
			minUsed uint64
			found   bool
		)
		for k, sl := range p.slices {
			if k == keep {
				continue
			}
			var u uint64
			if sl != nil {
				u = sl.used
			}
			if !found || u < minUsed {
				victim, minUsed, found = k, u, true
			}
		}
		if !found {
			break
		}
		delete(p.slices, victim)
		evicted = true
	}
	if evicted {
		a.pruneStrays()
	}
}

func (a *app) pruneStatsStrays(p *readStatsPage) {
	if p.needPrune && a.stats == p {
		p.needPrune = false
		a.pruneStrays()
	}
}

// loadStatsSlice loads the selected period's ranking, reusing a loaded or in-flight slice until a daily-report refresh invalidates it.
func (a *app) loadStatsSlice(p *readStatsPage) {
	if !p.placed {
		return
	}
	k := p.key()
	if p.slices == nil {
		p.slices = map[statsSpan]*statsSlice{}
	}
	if sl := p.slices[k]; sl != nil {
		if sl.loaded {
			p.touchSlice(sl)
			a.fillStatsSlice(p, sl)
			return
		}
		if sl.loading && sl.loadCtx != nil && sl.loadCtx.Err() == nil {
			p.touchSlice(sl)
			return
		}
	}
	per := p.period
	sl := &statsSlice{per: per}
	p.slices[k] = sl
	p.touchSlice(sl)
	a.evictStatsSlices(p, k)
	if !p.timed {
		a.rankReads(p, sl, per)
		a.pruneStatsStrays(p)
		return
	}
	rs, ok := a.conn.(backend.ReadingStats)
	if !ok {
		sl.loaded = true
		a.pruneStatsStrays(p)
		return
	}
	ctx := a.resetSliceCtx(p)
	sl.loading = true
	sl.loadCtx = ctx
	gen := p.gen
	off := a.statsOffset()
	a.later(func() func() {
		rep, err := rs.ReadingStats(ctx, backend.StatsQuery{Since: per.Start, Until: per.End, Offset: off, Top: statsTopAll})
		return func() {
			if gen != p.gen || p.slices[k] != sl {
				return
			}
			sl.loading = false
			sl.loadCtx = nil
			if err != nil {
				if errors.Is(err, context.Canceled) || ctx.Err() != nil {
					if p.slices[k] == sl {
						delete(p.slices, k)
					}
					return
				}
				sl.err = err
				return
			}
			if ctx.Err() != nil || p.slice() != sl {
				if p.slices[k] == sl {
					delete(p.slices, k)
				}
				return
			}
			sl.err, sl.loaded = nil, true
			sl.unique, sl.byWork = rep.UniquePages, rep.ByWork
			for _, w := range rep.Top {
				sl.all = append(sl.all, statsRank{m: a.laterRef(libraryManga(w.Manga)), workID: w.WorkID, duration: w.Duration})
			}
			sl.top = sl.all[:min(len(sl.all), statsTopN)]
			a.pruneStatsStrays(p)
			a.startCoverWorkers()
			if a.statsVisible() {
				a.fillStatsSlice(p, sl)
			}
		}
	})
}

// rankReads ranks by completed chapters in the period when duration is unavailable.
func (a *app) rankReads(p *readStatsPage, sl *statsSlice, per readstats.Period) {
	from, to := per.Start.Unix(), per.End.Unix()
	count := map[int]int{}
	first := map[int]statsRead{}
	for _, r := range p.reads {
		if !r.read || r.at < from || r.at >= to {
			continue
		}
		if count[r.manga] == 0 {
			first[r.manga] = r
		}
		count[r.manga]++
	}
	ids := make([]int, 0, len(count))
	for id := range count {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y int) int {
		if count[x] != count[y] {
			return count[y] - count[x]
		}
		return x - y
	})
	for _, id := range ids[:min(len(ids), statsTopN)] {
		r := first[id]
		sl.top = append(sl.top, statsRank{m: a.strayFrom(a.mangaRef(id, r.title, r.cover), r.source), chapters: count[id]})
	}
	if len(ids) == 0 {
		a.rankRecent(p, sl, from, to)
	}
	sl.loaded = true
}

// rankRecent falls back to read timestamps when no chapters were marked complete, which can happen with older history.
func (a *app) rankRecent(p *readStatsPage, sl *statsSlice, from, to int64) {
	last := map[int]statsRead{}
	for _, r := range p.reads {
		if r.at < from || r.at >= to || r.at <= 0 {
			continue
		}
		if l, ok := last[r.manga]; !ok || r.at > l.at {
			last[r.manga] = r
		}
	}
	ids := make([]int, 0, len(last))
	for id := range last {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y int) int {
		if c := cmp.Compare(last[y].at, last[x].at); c != 0 {
			return c
		}
		return x - y
	})
	for _, id := range ids[:min(len(ids), statsTopN)] {
		r := last[id]
		sl.top = append(sl.top, statsRank{m: a.strayFrom(a.mangaRef(id, r.title, r.cover), r.source), last: time.Unix(r.at, 0)})
	}
	sl.recent = len(sl.top) > 0
}

// Switch to the new range's period containing the previous anchor day (today when applicable) so the charts zoom continuously.
// Paging stays between the earliest record and today.
func (a *app) setStatsRange(p *readStatsPage, r readstats.Range) {
	if p.rng == r {
		return
	}
	a.rsWorksMove(p)
	if wp := p.works; wp != nil && r == readstats.All && wp.filter == statsShowNew {
		wp.filter = statsShowAll
	}
	from := p.rsShotOf()
	p.rng = r
	var first time.Time
	if p.book != nil {
		first = p.book.First()
	}
	at := a.now
	if p.placed && r != readstats.All {
		at = rsAnchor(p.period, a.now)
	}
	p.cancelSlice()
	p.period = readstats.Current(r, at, first)
	a.loadStatsSlice(p)
	if p.book != nil && p.placed && p.works == nil {
		p.rsPlay(rsZoom, 0, from)
	}
}

func (a *app) stepStats(p *readStatsPage, dir int) {
	if p.book == nil {
		return
	}
	if dir < 0 && !p.period.HasPrev(p.book.First()) || dir > 0 && !p.period.HasNext(a.now) {
		return
	}
	a.rsWorksMove(p)
	from := p.rsShotOf()
	p.cancelSlice()
	p.period = p.period.Step(dir)
	a.loadStatsSlice(p)
	if p.works == nil {
		p.rsPlay(rsFlip, dir, from)
	}
}

func (a *app) setStatsMetric(p *readStatsPage, metric int) {
	if p.metric == metric {
		return
	}
	from := p.rsShotOf()
	p.metric, p.picked = metric, true
	p.rsPlay(rsMetric, 0, from)
}

func (a *app) retryStats(p *readStatsPage) {
	if p.book == nil || p.err != nil {
		a.loadStatsBook(p)
		return
	}
	if p.log != nil && p.log.err != nil {
		a.loadStatsLog(p, p.bookSig)
	}
	if sl := p.slice(); sl != nil && sl.err != nil {
		delete(p.slices, p.key())
		a.loadStatsSlice(p)
	}
}
