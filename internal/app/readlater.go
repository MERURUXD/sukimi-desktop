package app

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

const laterCategory = -2

// 标记仅存 id 与加入时间，作品详情通过 MangasByIds 另取；不在书库的暂存 strays 并共享封面。
type laterList struct {
	items []*manga
	got   []int // 已排序的已拉取 id 列表，增量判重用
	query int
	busy  bool
	err   catalogError
	// 正在自动移出的：同一批只发一次，失败了等下次数据变化再试
	sweeping     map[int]bool
	failedSweeps map[workMarkRef]laterSweepAttempt
}

type laterSweepAttempt struct {
	added, revision int64
	libraryQuery    int
	progress        uint64
	count           shelfCount
}

// fetched 为真时强制重取，以获得最新未读数与阅读时间用于 sweepLater 判断；本机新增则补取，删除直接滤除。
func (a *app) syncLater(fetched bool) {
	l := &a.laterList
	times := a.markTimes(marks.Later)
	ids := slices.Sorted(maps.Keys(times))
	if !fetched && !slices.ContainsFunc(ids, func(id int) bool { return !slices.Contains(l.got, id) }) {
		a.libraryRev++
		return
	}
	l.query++
	query := l.query
	if len(ids) == 0 {
		l.items, l.got, l.busy, l.err = nil, nil, false, nil
		a.libraryRev++
		return
	}
	l.busy = true
	// 防止在途请求覆盖本机新写入的下载或进度状态
	downloadRevision, progressRevision := a.downloadSnapshot(), a.progressSnapshot()
	libraryQuery := a.libraryQuery
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		found, err := s.MangaSummaries(ctx, ids)
		if errors.Is(err, backend.ErrIncomplete) {
			err = catalogError(locales.Messages.LibraryNoMangaResponse)
		}
		var fresh []*manga
		for _, n := range found {
			fresh = append(fresh, libraryManga(n))
		}
		return func() {
			if query != l.query {
				return
			}
			l.busy = false
			if err != nil {
				l.err = func(m locales.Messages) string { return m.LibraryLaterLoadFailed(errorDetail(m, err)) }
				return
			}
			l.err, l.got, l.items = nil, ids, nil
			// 书库对象会覆盖查询结果，只把这次确认的成员摘要交给自动移出。
			var summaries map[int]shelfCount
			if libraryQuery == a.libraryQuery {
				summaries = make(map[int]shelfCount)
				for _, m := range fresh {
					if a.personalWork(m.id) != nil && a.progressChanges.mangas[m.id].revision <= progressRevision {
						summaries[m.id] = countOf(m)
					}
				}
			}
			a.restoreLibraryDownloads(fresh, downloadRevision)
			a.restoreLibraryProgress(fresh, progressRevision)
			for _, m := range fresh {
				l.items = append(l.items, a.laterRef(m))
			}
			a.indexTags()
			a.startCoverWorkers()
			a.sweepLaterWithSummaries(summaries)
		}
	})
}

// 复用书库或 strays 中的已有指针，保持详情与封面回调引用同一对象。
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

func (a *app) laterItems() []*manga {
	if !a.marksReady(marks.Later) {
		return nil
	}
	times := a.markTimes(marks.Later)
	var out []*manga
	at := make(map[int]int)
	for _, m := range a.laterList.items {
		if _, ok := times[m.id]; !ok {
			continue
		}
		primary := a.personalRepresentative(m.id)
		if primary != m.id {
			if member := a.mangaByID(primary); member != nil {
				m = member
			}
		}
		if i, ok := at[primary]; !ok {
			at[primary] = len(out)
			out = append(out, m)
		} else if m.id == primary {
			out[i] = m
		}
	}
	return out
}

// 自动移出加入后已读完的作品（对齐网页版）；仅在数据到达或关闭详情时调用，禁止在渲染中触发。
// 书库还是快照时未读数可能过时，按它删会误删标记，等最新书库到了（loadLibrary）再判断。
func (a *app) sweepLater() {
	a.sweepLaterWithSummaries(nil)
}

func (a *app) sweepLaterWithSummaries(summaries map[int]shelfCount) {
	if !a.cfg.laterAutoRemove() || a.libraryStale {
		return
	}
	l := &a.laterList
	times := a.markTimes(marks.Later)
	var done []int
	attempts := make(map[workMarkRef]laterSweepAttempt)
	for _, m := range a.laterItems() {
		id := a.personalRepresentative(m.id)
		if l.sweeping[id] || a.markPending(marks.Later, id) {
			continue
		}
		added := times[m.id]
		caughtUp := marks.CaughtUp(m.total > 0, m.unread, m.read, added)
		ref := a.personalRef(m.id)
		attempt := laterSweepAttempt{added: added, libraryQuery: a.libraryQuery, progress: a.progressSnapshot()}
		if w := a.personalWork(m.id); w != nil {
			attempt.revision = w.Revision
			caughtUp = a.laterWorkCaughtUp(w, added, summaries)
		} else {
			attempt.count = countOf(m)
		}
		if !caughtUp {
			continue
		}
		if failed, ok := l.failedSweeps[ref]; ok && failed == attempt {
			continue
		}
		done = append(done, id)
		if a.personalMarksActive() {
			attempts[ref] = attempt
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
			// API 8 写失败也会重读标记，防止同一份数据一直触发删除。
			if len(attempts) > 0 {
				if l.failedSweeps == nil {
					l.failedSweeps = make(map[workMarkRef]laterSweepAttempt)
				}
				maps.Copy(l.failedSweeps, attempts)
			}
			a.fail(a.messages().LibraryLaterSweepFailed(errorDetail(a.messages(), err)))
		} else {
			for ref := range attempts {
				delete(l.failedSweeps, ref)
			}
		}
	})
}

func (a *app) laterWorkCaughtUp(w *backend.Work, added int64, summaries map[int]shelfCount) bool {
	if a.busy || a.marksLoading(marks.Later) || a.changes.AllManga || slices.ContainsFunc(w.MangaIDs, func(id int) bool {
		return slices.Contains(a.changes.Manga, id)
	}) {
		return false
	}
	if t, ok := a.tally(&shelfWork{Work: *w}); ok {
		return marks.CaughtUp(t.total > 0, t.unread, t.read, added)
	}
	var lastRead int64
	for _, id := range w.MangaIDs {
		c, ok := summaries[id]
		if !ok || c.total <= 0 || c.unread != 0 {
			return false
		}
		lastRead = max(lastRead, c.read)
	}
	return marks.CaughtUp(len(w.MangaIDs) > 0, 0, lastRead, added)
}

func (a *app) isLater(id int) bool {
	_, ok := a.markTimes(marks.Later)[id]
	return ok
}

// 标记值为 Unix 秒，对齐网页版。
func (a *app) toggleLater(id int) {
	if !a.marksReady(marks.Later) || a.markPending(marks.Later, id) {
		return
	}
	failed := func(format func(string) string) func(error) {
		return func(err error) {
			if err != nil {
				a.fail(format(errorDetail(a.messages(), err)))
			}
		}
	}
	m := a.messages()
	if a.isLater(id) {
		a.deleteMarks(marks.Later, []int{id}, failed(m.LibraryMoveOutLaterFailed))
		return
	}
	now := a.now
	if now.IsZero() {
		now = time.Now()
	}
	a.setMark(marks.Later, id, strconv.FormatInt(now.Unix(), 10), failed(m.LibraryAddLaterFailed))
}

func (a *app) laterMenuItem(id int) []menuItem {
	if !a.marksReady(marks.Later) {
		return nil
	}
	on := a.isLater(id)
	icon := iconClockPlus
	if on {
		icon = iconClockCheck
	}
	return []menuItem{{label: a.messages().LibraryReadLater(), icon: icon, on: on, do: func() { a.toggleLater(id) }}}
}
