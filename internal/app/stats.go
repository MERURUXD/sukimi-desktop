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

// 阅读统计页：服务端按天给的时长、读完和页数一次取全，各段的汇总、柱子和日历都在本地算；
// 「读得最多」和不重复页数要按段另取。不记时长的服务端（Suwayomi、旧 Shiki）退回按历史里的
// 最后阅读时间数读完的话。

const (
	statsTopN = 5
	// statsFillJobs 是逐部补时长时同时发几个请求
	statsFillJobs = 4
	// 回到统计页时隔了这么久才重取，免得来回切栏时反复请求
	statsRefresh = 30 * time.Second
)

// statsTopAll 是按段取的作品时长有几部（服务端最多给这么多）：作品列表和读完与重读用它补上导入的时长；
// 测试里调小，好试排行满了的情形。
var statsTopAll = 100

type readStatsPage struct {
	rng    readstats.Range
	metric int  // 0 时长 1 话数 2 页数
	picked bool // 指标是自己选的：之后不再按有没有时长自动换
	period readstats.Period
	placed bool // period 已按第一次取到的记录定下

	book     *readstats.Book
	timed    bool        // 服务端记了时长和页
	reads    []statsRead // 不记时长时用的历史
	loading  bool
	err      error
	loadedAt time.Time
	gen      int

	slices map[statsSpan]*statsSlice
	log    *statsLog // 按作品汇总用的会话和历史
	logGen int
	sig    statsBookSig    // 上次取到的按天记录：没变就不重取会话
	works  *statsWorksPage // 开着「读过的作品」
	wrows  statsWorksMemo

	list legacyListState
	bar  pageBar

	clock    *rsClock
	motion   rsMotion
	busy     time.Time // 动画时钟走到这时为止
	moving   time.Time // 换范围、翻页、换指标的变化到这时放完（进场不算）：放完前不出悬停浮层
	enter    bool      // 进页面时数据还没到：到了再播进场
	toDetail bool      // 离开时是去了作品详情：回来不再播进场
}

type statsSpan struct {
	rng   readstats.Range
	start int64
}

// statsSlice 是一段里要另取的：排行、不重复页数。
type statsSlice struct {
	per readstats.Period // 这份排行是哪一段的：补时长按它，不按页面这会儿选的段
	top []statsRank
	all []statsRank // 按时长排的前 statsTopAll 部：作品列表拿它补上导入的时长
	// 排行满了 statsTopAll 部时，排不进的作品逐部再取一次时长（含导入的），记在 more
	more    map[int64]time.Duration
	filling bool
	filled  bool
	fillGen int
	byWork  bool
	recent  bool // 没接 Shiki、这段又没有读完的话：按最近读排
	unique  int
	loading bool
	loaded  bool
	err     error
}

type statsRank struct {
	m        *manga
	workID   int64 // 按作品排时服务端给的作品编号
	duration time.Duration
	chapters int
	last     time.Time // 按最近读排时这部最后读的时间
}

type statsRead struct {
	manga        int
	title, cover string
	source       string
	chapter      string
	at           int64
	read         bool
}

func (a *app) openStats() *readStatsPage {
	p := a.stats
	if p == nil {
		p = &readStatsPage{rng: readstats.Week}
		a.stats = p
	}
	if !p.loading && (p.book == nil || a.now.Sub(p.loadedAt) >= statsRefresh) {
		a.loadStatsBook(p)
	}
	return p
}

func (a *app) statsOffset() time.Duration {
	_, off := a.now.Zone()
	return time.Duration(off) * time.Second
}

// loadStatsBook 取全部的按天记录；取到后重取当前这段的排行。
func (a *app) loadStatsBook(p *readStatsPage) {
	p.gen++
	gen := p.gen
	p.loading = true
	s, ctx := a.conn, a.sessionCtx
	off, loc := a.statsOffset(), a.now.Location()
	a.later(func() func() {
		var rep backend.StatsReport
		var reads []statsRead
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
				// 一点时长都没记的（老数据）趋势默认按话数画，不然柱子全是空的
				if !p.picked {
					p.metric = 0
					if p.book.Summarize(p.book.First(), a.now.AddDate(0, 0, 1)).Duration <= 0 {
						p.metric = 1
					}
				}
			} else {
				p.book = readstats.NewBook(statsReadDays(reads, loc), loc)
			}
			// 全部时间的起止跟着记录和今天走：取回更早的记录、跨了年都要重算
			if !p.placed || p.period.Range == readstats.All {
				p.period = readstats.Current(p.rng, a.now, p.book.First())
				p.placed = true
			}
			p.slices = nil
			a.loadStatsSlice(p)
			sig := statsSigOf(rep.Days)
			if !timed {
				p.log, p.sig = a.statsLogOf(nil, reads), sig
			} else if p.log == nil || p.log.err != nil || p.sig != sig {
				a.loadStatsLog(p, sig)
			}
		}
	})
}

// statsHistory 翻完全部历史：没有阅读会话的服务端只有每话最后一次阅读的时间。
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

// statsReadDays 把读完的话按最后阅读那天归天，没有时长和页。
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

// loadStatsSlice 取当前这段的排行；同一段取过就不再取。
func (a *app) loadStatsSlice(p *readStatsPage) {
	if !p.placed {
		return
	}
	k := p.key()
	if p.slices == nil {
		p.slices = map[statsSpan]*statsSlice{}
	}
	if sl := p.slices[k]; sl != nil && (sl.loaded || sl.loading) {
		a.fillStatsSlice(p, sl)
		return
	}
	per := p.period
	sl := &statsSlice{per: per}
	p.slices[k] = sl
	if !p.timed {
		a.rankReads(p, sl, per)
		return
	}
	rs, ok := a.conn.(backend.ReadingStats)
	if !ok {
		sl.loaded = true
		return
	}
	sl.loading = true
	gen := p.gen
	ctx, off := a.sessionCtx, a.statsOffset()
	a.later(func() func() {
		rep, err := rs.ReadingStats(ctx, backend.StatsQuery{Since: per.Start, Until: per.End, Offset: off, Top: statsTopAll})
		return func() {
			if gen != p.gen || p.slices[k] != sl {
				return
			}
			sl.loading = false
			if err != nil {
				sl.err = err
				return
			}
			sl.err, sl.loaded = nil, true
			sl.unique, sl.byWork = rep.UniquePages, rep.ByWork
			for _, w := range rep.Top {
				sl.all = append(sl.all, statsRank{m: a.laterRef(libraryManga(w.Manga)), workID: w.WorkID, duration: w.Duration})
			}
			sl.top = sl.all[:min(len(sl.all), statsTopN)]
			a.startCoverWorkers()
			a.fillStatsSlice(p, sl)
		}
	})
}

// rankReads 按这段里读完的话数排，没有时长可排。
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

// rankRecent 在这段没有读完的话时，按最近读过的排：老数据可能只记了读到哪、没标读完。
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

// 换范围时落到含原来那段定位日的那段（含今天就是含今天的那段），好让柱子和日历连着缩放；
// 翻页时不越过最早的记录和今天。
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
		a.loadStatsLog(p, p.sig)
	}
	if sl := p.slice(); sl != nil && sl.err != nil {
		delete(p.slices, p.key())
		a.loadStatsSlice(p)
	}
}
