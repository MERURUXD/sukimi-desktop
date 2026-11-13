package main

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
)

// laterCategory 是书库「稍后再看」标签的 shelf.category：和网页版一样放在书库分类后面，
// 不在书库的作品也列在里面。
const laterCategory = -2

// laterList 是稍后再看里的作品。标记只有 id 和加入时间，作品按 id 另取（MangasByIds）；
// 在书库的用书库那一份，不在的放进 strays，封面都共用。
type laterList struct {
	items []*manga
	got   []int // 上次取的 id（排好序）：标记里出现了没取过的才重取
	query int
	busy  bool
	err   string
	// 正在自动移出的：同一批只发一次，失败了等下次数据变化再试
	sweeping map[int]bool
}

// syncLater 在稍后再看的标记变了以后跟上：重新读到的标记（fetched）连作品一起重取，
// 未读数、阅读时间要最新的才判断得了读完没有；本机加了一部也要取它的数据，本机删的直接从列表里滤掉。
func (a *app) syncLater(fetched bool) {
	l := &a.laterList
	times := a.markTimes(marks.Later)
	ids := slices.Sorted(maps.Keys(times))
	if !fetched && !slices.ContainsFunc(ids, func(id int) bool { return !slices.Contains(l.got, id) }) {
		a.libraryRev++ // 书库缓存里的标签数、稍后再看的格子要重算
		return
	}
	l.query++
	query := l.query
	if len(ids) == 0 {
		l.items, l.got, l.busy, l.err = nil, nil, false, ""
		a.libraryRev++
		return
	}
	l.busy = true
	// 和书库载入一样：取的途中本机标了已读、删了下载的，回来时补上，不让旧数据盖掉
	downloadRevision, progressRevision := a.downloadSnapshot(), a.progressSnapshot()
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.MangasByIds(ctx, s, ids)
		if err == nil && (r == nil || r.Mangas.Nodes == nil) {
			err = errors.New("服务端未返回作品")
		}
		var fresh []*manga
		if err == nil {
			for _, n := range r.Mangas.Nodes {
				fresh = append(fresh, libraryManga(n.LibraryMangaFields))
			}
		}
		return func() {
			if query != l.query {
				return
			}
			l.busy = false
			if err != nil {
				l.err = "稍后再看载入失败：" + err.Error()
				return
			}
			l.err, l.got, l.items = "", ids, nil
			a.restoreLibraryDownloads(fresh, downloadRevision)
			a.restoreLibraryProgress(fresh, progressRevision)
			for _, m := range fresh {
				l.items = append(l.items, a.laterRef(m))
			}
			a.libraryRev++
			a.startCoverWorkers()
			a.sweepLater()
		}
	})
}

// laterRef 换成同一部作品已有的那一份：书库里的以书库为准（进度跟着本机的写入走），
// 临时的就地更新，详情页、封面下载回调手里的还是同一个。
func (a *app) laterRef(fresh *manga) *manga {
	if m := a.mangaByID(fresh.id); m != nil {
		return m
	}
	if old := a.strays[fresh.id]; old != nil {
		keepCovers([]*manga{old}, []*manga{fresh})
		*old = *fresh
		return old
	}
	if a.strays == nil {
		a.strays = map[int]*manga{}
	}
	a.strays[fresh.id] = fresh
	return fresh
}

// laterItems 是稍后再看里现在还标着的作品；本机刚删的不等重取。
func (a *app) laterItems() []*manga {
	if !a.marksReady(marks.Later) {
		return nil
	}
	times := a.markTimes(marks.Later)
	var out []*manga
	for _, m := range a.laterList.items {
		if _, ok := times[m.id]; ok {
			out = append(out, m)
		}
	}
	return out
}

// sweepLater 把加入之后读完了已有章节的自动移出（网页版的默认做法）。在数据回来、
// 关掉详情页这些时候调，不在画界面时调。
func (a *app) sweepLater() {
	l := &a.laterList
	times := a.markTimes(marks.Later)
	var done []int
	for _, m := range a.laterItems() {
		if !l.sweeping[m.id] && !a.markPending(marks.Later, m.id) && marks.CaughtUp(m.total > 0, m.unread, m.read, times[m.id]) {
			done = append(done, m.id)
		}
	}
	if len(done) == 0 {
		return
	}
	if l.sweeping == nil {
		l.sweeping = map[int]bool{}
	}
	for _, id := range done {
		l.sweeping[id] = true
	}
	a.deleteMarks(marks.Later, done, func(err error) {
		for _, id := range done {
			delete(l.sweeping, id)
		}
		if err != nil {
			a.message = "读完的作品没能移出稍后再看：" + err.Error()
		}
	})
}

// isLater：这部作品标着稍后再看。
func (a *app) isLater(id int) bool {
	_, ok := a.markTimes(marks.Later)[id]
	return ok
}

// toggleLater 加入或移出稍后再看。值是加入时间（秒），和网页版一样。
func (a *app) toggleLater(id int) {
	if !a.marksReady(marks.Later) || a.markPending(marks.Later, id) {
		return
	}
	failed := func(what string) func(error) {
		return func(err error) {
			if err != nil {
				a.message = what + "：" + err.Error()
			}
		}
	}
	a.message = ""
	if a.isLater(id) {
		a.deleteMarks(marks.Later, []int{id}, failed("没能移出稍后再看"))
		return
	}
	now := a.now
	if now.IsZero() {
		now = time.Now()
	}
	a.setMark(marks.Later, id, strconv.FormatInt(now.Unix(), 10), failed("没能加入稍后再看"))
}

// laterMenuItem 是封面右键菜单里加入 / 移出稍后再看的那一项；还没读到标记时不显示。
func (a *app) laterMenuItem(id int) []menuItem {
	if !a.marksReady(marks.Later) {
		return nil
	}
	label := "稍后再看"
	if a.isLater(id) {
		label = "移出稍后再看"
	}
	return []menuItem{{label: label, do: func() { a.toggleLater(id) }}}
}
