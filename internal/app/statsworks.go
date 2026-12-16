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

// 按作品汇总的阅读：「读过的作品」列表和「读完与重读」卡片共用。Shiki 记了阅读会话时，
// 时长、读完和重读按会话算，没有会话的日子按历史里最后阅读的时间数读完的话（和按天的统计一致）；
// 导入的累计时长只在按段的排行里有，拿它补上。不记会话的服务端只按历史数。
// 同一部作品的几个来源按作品分组合成一行。

// statsLog 是汇总用的全部阅读。info 是每个条目在历史里最新的一条：书名、封面、来源、最近读的一话。
type statsLog struct {
	log     *readstats.Log
	info    map[int]statsRead
	reads   []statsRead // 历史里有时间的每一条，含没标读完的：读得最多按最近读兜底时用
	loading bool
	err     error
}

// statsBookSig 记下按天记录的样子：重取后没变就不重取会话和历史。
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

// statsLogPage 是取会话时一页几条（服务端最多 500）。
const statsLogPage = 500

// loadStatsLog 取全部的阅读会话和历史；取的时候旧的照常显示。
func (a *app) loadStatsLog(p *readStatsPage, sig statsBookSig) {
	p.logGen++
	gen := p.logGen
	if p.log == nil {
		p.log = &statsLog{}
	}
	p.log.loading = true
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		var entries []backend.ReadingEntry
		var err error
		if rl, ok := s.(backend.ReadingLog); ok {
			entries, err = statsSessions(ctx, rl)
			if errors.Is(err, backend.ErrNotSupported) {
				err = nil
			}
		}
		var reads []statsRead
		if err == nil {
			reads, err = statsHistory(ctx, s)
		}
		return func() {
			if gen != p.logGen {
				return
			}
			if err != nil {
				p.log.loading, p.log.err = false, err
				return
			}
			p.log, p.sig = a.statsLogOf(entries, reads), sig
			// 排不进排行的作品是按旧记录挑的，换了记录要重挑
			for _, sl := range p.slices {
				sl.more, sl.filled = nil, false
				sl.fillGen++
			}
			if sl := p.slice(); sl != nil {
				a.fillStatsSlice(p, sl)
			}
		}
	})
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
	loc := a.now.Location()
	sessions := make([]readstats.Session, len(entries))
	for i, e := range entries {
		sessions[i] = readstats.Session{Manga: e.Manga, Chapter: int64(e.Chapter), Start: e.Started, Active: e.Active, Completed: e.Completed}
	}
	info := map[int]statsRead{}
	var hist []readstats.Read
	var seen []statsRead
	for _, r := range reads {
		// 历史从新到旧：每个条目先碰到的就是最近读的一话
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

// statsWorkGroup 是条目所在的作品：先看个人分组，服务端还没有个人分组时看书库的作品卡，与按作品的排行一致。
// 个人分组作废（重新取的路上，比如刚改过关联）时，书库里的条目先看书库的作品卡：留着的分组是改之前的，
// 书库里的条目不在哪张作品卡上就是没分组。不在书库的条目仍用留着的分组，不让没动过的作品拆开。
func (a *app) statsWorkGroup(id int) *backend.Work {
	// 完整快照中缺席即未分组，解除关联后书库卡可能还没刷新。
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

// statsWorkKey 把条目归到作品：分了组的用作品编号，没分组的用负的条目编号。
func (a *app) statsWorkKey(id int) int64 {
	if w := a.statsWorkGroup(id); w != nil {
		return w.ID
	}
	return -int64(id)
}

// statsRankKey 是排行一项归到的作品：服务端按作品排时直接用它给的编号。
func (a *app) statsRankKey(r statsRank) int64 {
	if r.workID != 0 {
		return r.workID
	}
	return a.statsWorkKey(r.m.id)
}

// statsWorkMembers 是作品的全部条目：分了组的是组里所有来源（含这段没读的），没分组的就是读过的那些。
func (a *app) statsWorkMembers(read []int) []int {
	if len(read) > 0 {
		if w := a.statsWorkGroup(read[0]); w != nil {
			out := slices.Clone(read)
			key := a.statsWorkKey(read[0])
			for _, id := range append([]int{w.PrimaryMangaID}, w.MangaIDs...) {
				// 个人分组作废期间留着的分组可能还列着已经拆出去的成员：只认此刻仍归到这部作品的
				if !slices.Contains(out, id) && a.statsWorkKey(id) == key {
					out = append(out, id)
				}
			}
			return out
		}
	}
	return read
}

// fillStatsSlice 在排行满了 statsTopAll 部时，给这段读过、却排不进排行的作品逐部取一次时长，
// 好把它们导入的时长也算上；排行没满时排行本身就是全部。
func (a *app) fillStatsSlice(p *readStatsPage, sl *statsSlice) {
	if !p.timed || !sl.loaded || sl.filling || sl.filled || len(sl.all) < statsTopAll || p.log == nil || p.log.log == nil {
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
	sl.filling = true
	gen, fill := p.gen, sl.fillGen
	ctx := a.sessionCtx
	a.later(func() func() {
		more := make(map[int64]time.Duration, len(asks))
		var mu sync.Mutex
		var wg sync.WaitGroup
		next := make(chan ask)
		for range min(statsFillJobs, len(asks)) {
			wg.Go(func() {
				for k := range next {
					var d time.Duration
					for _, q := range k.query {
						rep, err := rs.ReadingStats(ctx, q)
						if err != nil {
							d = 0 // 取不到就不补，照会话算
							break
						}
						d += rep.Duration
					}
					mu.Lock()
					more[k.key] = d
					mu.Unlock()
				}
			})
		}
		for _, k := range asks {
			if ctx.Err() != nil {
				break
			}
			next <- k
		}
		close(next)
		wg.Wait()
		return func() {
			sl.filling = false
			if gen != p.gen {
				return
			}
			if fill != sl.fillGen {
				// 取的时候阅读记录刷新了：按新记录重挑重取
				a.fillStatsSlice(p, sl)
				return
			}
			sl.filled, sl.more = true, more
		}
	})
}

// 作品的读完状态：看书库里的条目（有话数、没读的话和连载状态）。
const (
	statsReading = iota // 没读完，或不在书库里、不知道
	statsLatest         // 读到最新，还在连载
	statsDone           // 已完结，全读完
)

// statsWork 是一部作品在这段时间里的阅读。
type statsWork struct {
	key      int64
	m        *manga // 显示的条目：书库里的优先，其次最近读的
	lib      *manga // 书库里的条目，没有时为 nil
	sources  int    // 这段里读过几个来源
	duration time.Duration
	chapters int
	rereads  int
	last     time.Time // 这段里最后读的时间；只有导入时长的作品为零
	first    time.Time
	fresh    bool   // 这段里开始读的（全部时间不算）
	state    int    // statsReading 等
	name     string // 最近读的一话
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

// statsWorks 是这段时间读过的作品，按最近读排；会话和历史还没取到时为 nil。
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
	// 排行里的时长含导入的累计，会话算不出来：取大的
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
		// 书库里的条目可能是这段没读的那个来源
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
	// 只有导入时长、这段里没有会话也没有历史的作品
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

// 作品列表的筛选。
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

// 作品列表的排序。
const (
	statsByTime = iota
	statsByChapters
	statsByRecent
)

// statsSorted 按 sort 排、按 filter 筛：时长和话数相同时按最近读。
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
