package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
)

// The works list and the completion and rereading card share this per-work rollup.
// Use Shiki sessions for duration, completions, and rereads. For local dates with no session start or finish anywhere in the log, count history completions by last-read date.
// Supplement imported cumulative duration from the per-period ranking. Backends without sessions use history.
// Combine multiple source entries for each grouped work into one row.

// statsLog holds the reading data used for summaries. info keeps the newest history entry per manga for its title, cover, source, and last chapter.
type statsLog struct {
	log     *readstats.Log
	info    map[int]statsRead
	reads   []statsRead // All timestamped history rows, including unfinished chapters, for the fallback recency ranking.
	loading bool
	err     error
}

// statsBookSig summarizes the daily report so an unchanged signature avoids refetching sessions and history.
type statsBookSig struct {
	days     int
	duration time.Duration
	chapters int
	pages    int
	last     time.Time
}

func statsSigOf(days []backend.StatsDay) statsBookSig {
	var s statsBookSig
	for _, d := range days {
		s.days++
		s.duration += d.Duration
		s.chapters += d.Chapters
		s.pages += d.Pages
		if d.Date.After(s.last) {
			s.last = d.Date
		}
	}
	return s
}

// statsLogPage is the server's maximum number of reading sessions per page.
const statsLogPage = 500

// loadStatsLog fetches sessions and history while leaving the previous rollup visible.
func (a *app) loadStatsLog(p *readStatsPage, sig statsBookSig) {
	p.logGen++
	gen := p.logGen
	if p.log == nil {
		p.log = &statsLog{}
	}
	p.log.loading = true
	s, ctx, loc := a.conn, a.sessionCtx, a.now.Location()
	a.later(func() func() {
		entries, reads, err := fetchStatsLog(ctx, s)
		var built *statsLog
		if err == nil {
			built = buildStatsLog(entries, reads, loc)
		}
		return func() {
			if gen != p.logGen {
				return
			}
			if err != nil {
				p.log.loading, p.log.err = false, err
				return
			}
			p.log, p.sig = built, sig
			// Recompute extra-duration candidates after the log changes; the old selection was based on the previous reads.
			for _, sl := range p.slices {
				sl.more, sl.filled = nil, false
				sl.fillGen++
			}
			if sl := p.slice(); sl != nil && (a.section == "" || (a.section == sectionStats && a.shownDetail() == nil)) {
				a.fillStatsSlice(p, sl)
			}
		}
	})
}

func fetchStatsLog(ctx context.Context, s backend.Conn) ([]backend.ReadingEntry, []statsRead, error) {
	rl, ok := s.(backend.ReadingLog)
	if !ok {
		reads, err := statsHistory(ctx, s)
		return nil, reads, err
	}
	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		entries []backend.ReadingEntry
		reads   []statsRead
		errS    error
		errH    error
		wg      sync.WaitGroup
	)
	wg.Go(func() {
		entries, errS = statsSessions(fetchCtx, rl)
		if errors.Is(errS, backend.ErrNotSupported) {
			entries, errS = nil, nil
			return
		}
		if errS != nil {
			cancel()
		}
	})
	wg.Go(func() {
		reads, errH = statsHistory(fetchCtx, s)
		if errH != nil {
			cancel()
		}
	})
	wg.Wait()
	if err := firstStatsLogErr(errS, errH); err != nil {
		return nil, nil, err
	}
	return entries, reads, nil
}

func firstStatsLogErr(errS, errH error) error {
	switch {
	case errS == nil:
		return errH
	case errH == nil:
		return errS
	case errors.Is(errS, context.Canceled) && !errors.Is(errH, context.Canceled):
		return errH
	default:
		return errS
	}
}

func statsSessions(ctx context.Context, rl backend.ReadingLog) ([]backend.ReadingEntry, error) {
	var out []backend.ReadingEntry
	for cursor := ""; ; {
		page, err := rl.ReadingLog(ctx, backend.ReadingLogQuery{Cursor: cursor, Limit: statsLogPage})
		if err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.Next == "" {
			return out, nil
		}
		if len(page.Items) == 0 {
			return nil, errStatsIncomplete
		}
		cursor = page.Next
	}
}

func (a *app) statsLogOf(entries []backend.ReadingEntry, reads []statsRead) *statsLog {
	return buildStatsLog(entries, reads, a.now.Location())
}

func buildStatsLog(entries []backend.ReadingEntry, reads []statsRead, loc *time.Location) *statsLog {
	sessions := make([]readstats.Session, len(entries))
	for i, e := range entries {
		sessions[i] = readstats.Session{Manga: e.Manga, Chapter: int64(e.Chapter), Start: e.Started, Active: e.Active, Completed: e.Completed}
	}
	info := map[int]statsRead{}
	var hist []readstats.Read
	var seen []statsRead
	for _, r := range reads {
		// History is newest first, so the first entry per manga supplies its latest chapter.
		if _, ok := info[r.manga]; !ok {
			info[r.manga] = r
		}
		if r.at > 0 {
			seen = append(seen, r)
			if r.read {
				hist = append(hist, readstats.Read{Manga: r.manga, At: time.Unix(r.at, 0)})
			}
		}
	}
	return &statsLog{log: readstats.NewLog(sessions, hist, loc), info: info, reads: seen}
}

// statsWorkGroup uses the active personal projection, even for an ungrouped result. Fall back to library work cards only when the personal projection is not active.
// While an invalidated personal projection is loading, use the current work cards for library entries, not the pre-edit groups.
// A library entry without a card is ungrouped. Keep retained groups for entries outside the library so unchanged works do not split.
func (a *app) statsWorkGroup(id int) *backend.Work {
	// In a complete personal snapshot, absence means ungrouped even when the old library card has not refreshed after unlinking.
	if a.personalMarksActive() {
		return a.personalWork(id)
	}
	if card := a.shelfWorks[id]; card != nil && card.work != nil && card.work.ID != 0 {
		return &card.work.Work
	}
	if !a.marks.personal.ready && a.mangaByID(id) == nil {
		return a.personalWork(id)
	}
	return nil
}

// statsWorkKey uses the work ID for grouped manga and the negative manga ID for ungrouped entries.
func (a *app) statsWorkKey(id int) int64 {
	if w := a.statsWorkGroup(id); w != nil {
		return w.ID
	}
	return -int64(id)
}

// statsRankKey uses the server-supplied work ID for by-work rankings and otherwise resolves the manga locally.
func (a *app) statsRankKey(r statsRank) int64 {
	if r.workID != 0 {
		return r.workID
	}
	return a.statsWorkKey(r.m.id)
}

// statsWorkMembers includes grouped members not read this period. Without a group, keep only the entries read.
func (a *app) statsWorkMembers(read []int) []int {
	if len(read) > 0 {
		if w := a.statsWorkGroup(read[0]); w != nil {
			out := slices.Clone(read)
			key := a.statsWorkKey(read[0])
			for _, id := range append([]int{w.PrimaryMangaID}, w.MangaIDs...) {
				// Retained groups may contain detached members while a refresh is pending. Add only entries still resolved to the same work.
				if !slices.Contains(out, id) && a.statsWorkKey(id) == key {
					out = append(out, id)
				}
			}
			return out
		}
	}
	return read
}

// fillStatsSlice fetches duration for logged works outside a full ranking so their imported time can be included.
// If the ranking is below its cap, no supplemental requests are needed.
func (a *app) fillStatsSlice(p *readStatsPage, sl *statsSlice) {
	if !p.timed || !sl.loaded || sl.filled || len(sl.all) < statsTopAll || p.log == nil || p.log.log == nil {
		return
	}
	if sl.filling && sl.fillCtx != nil && sl.fillCtx.Err() == nil {
		return
	}
	rs, ok := a.conn.(backend.ReadingStats)
	if !ok {
		sl.filled = true
		return
	}
	ranked := map[int64]bool{}
	for _, r := range sl.all {
		ranked[a.statsRankKey(r)] = true
	}
	per := sl.per
	type ask struct {
		key   int64
		query []backend.StatsQuery
	}
	var asks []ask
	for _, w := range p.log.log.Works(per.Start, per.End, a.statsWorkKey) {
		if ranked[w.Key] {
			continue
		}
		q := backend.StatsQuery{Since: per.Start, Until: per.End, Top: 1}
		k := ask{key: w.Key}
		if w.Key > 0 && sl.byWork {
			q.WorkID = w.Key
			k.query = append(k.query, q)
		} else {
			for _, id := range w.Mangas {
				q.MangaID = int64(id)
				k.query = append(k.query, q)
			}
		}
		asks = append(asks, k)
	}
	if len(asks) == 0 {
		sl.filled = true
		return
	}
	ctx := a.ensureSliceCtx(p)
	sl.fillSeq++
	seq := sl.fillSeq
	sl.filling = true
	sl.fillCtx = ctx
	gen, fill := p.gen, sl.fillGen
	a.later(func() func() {
		more := make(map[int64]time.Duration, len(asks))
		var mu sync.Mutex
		var wg sync.WaitGroup
		next := make(chan ask)
		for range min(statsFillJobs, len(asks)) {
			wg.Go(func() {
				for k := range next {
					if ctx.Err() != nil {
						return
					}
					var d time.Duration
					for _, q := range k.query {
						if ctx.Err() != nil {
							return
						}
						rep, err := rs.ReadingStats(ctx, q)
						if err != nil {
							if ctx.Err() != nil {
								return
							}
							d = 0 // Discard the supplemental total if any request for this work fails; keep the session-derived duration.
							break
						}
						d += rep.Duration
					}
					if ctx.Err() != nil {
						return
					}
					mu.Lock()
					more[k.key] = d
					mu.Unlock()
				}
			})
		}
	feed:
		for _, k := range asks {
			if ctx.Err() != nil {
				break
			}
			select {
			case <-ctx.Done():
				break feed
			case next <- k:
			}
		}
		close(next)
		wg.Wait()
		return func() {
			if sl.fillSeq != seq {
				return
			}
			sl.filling = false
			sl.fillCtx = nil
			if gen != p.gen || ctx.Err() != nil || p.slice() != sl {
				return
			}
			if fill != sl.fillGen {
				// The reading log changed during the fetch. Select candidates again from the new log.
				a.fillStatsSlice(p, sl)
				return
			}
			sl.filled, sl.more = true, more
		}
	})
}

// Completion status uses the library entry's total, unread count, and publication status.
const (
	statsReading = iota // Not finished, or unknown without a library entry.
	statsLatest         // Caught up on a work not marked completed.
	statsDone           // All chapters of a completed work have been read.
)

// statsWork is one work's reading activity within the selected period.
type statsWork struct {
	key      int64
	m        *manga // Displayed manga; prefer a library member, otherwise the latest read member.
	lib      *manga // Library member, or nil when unavailable.
	sources  int    // Number of sources read within the period.
	duration time.Duration
	chapters int
	rereads  int
	last     time.Time // Last read within the period; zero for imported duration without a corresponding read.
	first    time.Time
	fresh    bool   // The work's earliest recorded read falls within this period; false in the all-time view.
	state    int    // Completion category, one of statsReading, statsLatest, or statsDone.
	name     string // Latest chapter label for the row.
}

type statsWorksKey struct {
	span   statsSpan
	log    *statsLog
	slice  *statsSlice
	loaded bool
	filled bool
	marks  int
	lib    int
}

type statsWorksMemo struct {
	key  statsWorksKey
	rows []statsWork
}

// statsWorks returns the period's rows in recency order, or nil until the reading log is available.
func (a *app) statsWorks(p *readStatsPage) []statsWork {
	if p.log == nil || p.log.log == nil {
		return nil
	}
	k := statsWorksKey{span: p.key(), log: p.log, slice: p.slice(), marks: a.marks.rev, lib: a.libraryRev}
	if k.slice != nil {
		k.loaded, k.filled = k.slice.loaded, k.slice.filled
	}
	if p.wrows.key == k && p.wrows.rows != nil {
		return p.wrows.rows
	}
	rows := a.statsWorksOf(p)
	p.wrows = statsWorksMemo{key: k, rows: rows}
	return rows
}

func (a *app) statsWorksOf(p *readStatsPage) []statsWork {
	per := p.period
	ws := p.log.log.Works(per.Start, per.End, a.statsWorkKey)
	// Ranking totals include imported time that sessions cannot reconstruct. Use the larger total instead of double-counting.
	extra := map[int64]time.Duration{}
	refs := map[int64]*manga{}
	if sl := p.slice(); sl != nil && sl.loaded {
		for _, r := range sl.all {
			k := a.statsRankKey(r)
			extra[k] += r.duration
			if refs[k] == nil {
				refs[k] = r.m
			}
		}
		for k, d := range sl.more {
			extra[k] = max(extra[k], d)
		}
	}
	out := make([]statsWork, 0, len(ws)+len(extra))
	seen := map[int64]bool{}
	for _, w := range ws {
		seen[w.Key] = true
		r := statsWork{
			key: w.Key, sources: len(w.Mangas), duration: max(w.Duration, extra[w.Key]),
			chapters: w.Chapters, rereads: w.Rereads, last: w.Last, first: w.First,
			fresh: per.Range != readstats.All && w.New(per.Start, per.End),
		}
		// The library member used for display may not have been read in this period.
		for _, id := range a.statsWorkMembers(w.Mangas) {
			if lm := a.mangaByID(id); lm != nil {
				r.lib = lm
				break
			}
		}
		info := p.log.info[w.Mangas[0]]
		r.m, r.name = r.lib, info.chapter
		if r.m == nil {
			r.m = a.strayFrom(a.mangaRef(w.Mangas[0], info.title, info.cover), info.source)
		} else if r.m.readName != "" {
			r.name = r.m.readName
		}
		r.state = statsStateOf(r.lib)
		out = append(out, r)
	}
	// Include works with imported duration but no sessions or history entries in the period.
	for k, d := range extra {
		if seen[k] || d <= 0 || refs[k] == nil {
			continue
		}
		r := statsWork{key: k, m: refs[k], sources: 1, duration: d}
		for _, id := range a.statsWorkMembers([]int{r.m.id}) {
			if lm := a.mangaByID(id); lm != nil {
				r.lib, r.m, r.name = lm, lm, lm.readName
				break
			}
		}
		r.state = statsStateOf(r.lib)
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(x, y statsWork) int {
		if c := y.last.Compare(x.last); c != 0 {
			return c
		}
		if c := cmp.Compare(y.duration, x.duration); c != 0 {
			return c
		}
		return cmp.Compare(x.key, y.key)
	})
	return out
}

func statsStateOf(lm *manga) int {
	switch {
	case lm == nil || lm.total == 0 || lm.unread > 0:
		return statsReading
	case lm.status == backend.StatusCompleted:
		return statsDone
	}
	return statsLatest
}

// Works-list filters.
const (
	statsShowAll = iota
	statsShowNew
	statsShowLatest
	statsShowDone
	statsShowReread
	statsShowReading
	statsShowCount
)

func (w statsWork) shows(filter int) bool {
	switch filter {
	case statsShowNew:
		return w.fresh
	case statsShowLatest:
		return w.state == statsLatest
	case statsShowDone:
		return w.state == statsDone
	case statsShowReread:
		return w.rereads > 0
	case statsShowReading:
		return w.state == statsReading
	}
	return true
}

// Works-list sort modes.
const (
	statsByTime = iota
	statsByChapters
	statsByRecent
)

// statsSorted applies the filter and sort mode, using recency to break duration or chapter-count ties.
func statsSorted(rows []statsWork, filter, sort int) []statsWork {
	out := make([]statsWork, 0, len(rows))
	for _, w := range rows {
		if w.shows(filter) {
			out = append(out, w)
		}
	}
	slices.SortStableFunc(out, func(x, y statsWork) int {
		switch sort {
		case statsByTime:
			if c := cmp.Compare(y.duration, x.duration); c != 0 {
				return c
			}
			if c := cmp.Compare(y.chapters, x.chapters); c != 0 {
				return c
			}
		case statsByChapters:
			if c := cmp.Compare(y.chapters, x.chapters); c != 0 {
				return c
			}
			if c := cmp.Compare(y.duration, x.duration); c != 0 {
				return c
			}
		}
		return y.last.Compare(x.last)
	})
	return out
}
