package main

import (
	"errors"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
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
	sweeping map[int]bool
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
	s, ctx := a.conn, a.sessionCtx
	m := a.messages()
	a.later(func() func() {
		found, err := s.MangaSummaries(ctx, ids)
		if errors.Is(err, backend.ErrIncomplete) {
			err = errors.New(m.LibraryNoMangaResponse())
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
			a.restoreLibraryDownloads(fresh, downloadRevision)
			a.restoreLibraryProgress(fresh, progressRevision)
			for _, m := range fresh {
				l.items = append(l.items, a.laterRef(m))
			}
			a.indexTags()
			a.startCoverWorkers()
			a.sweepLater()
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
	for _, m := range a.laterList.items {
		if _, ok := times[m.id]; ok {
			out = append(out, m)
		}
	}
	return out
}

// 自动移出加入后已读完的作品（对齐网页版）；仅在数据到达或关闭详情时调用，禁止在渲染中触发。
// 书库还是快照时未读数可能过时，按它删会误删标记，等最新书库到了（loadLibrary）再判断。
func (a *app) sweepLater() {
	if !a.cfg.laterAutoRemove() || a.libraryStale {
		return
	}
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
			a.fail(a.messages().LibraryLaterSweepFailed(errorDetail(a.messages(), err)))
		}
	})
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
	m := a.messages()
	label := m.LibraryReadLater()
	if a.isLater(id) {
		label = m.LibraryRemoveFromLater()
	}
	return []menuItem{{label: label, do: func() { a.toggleLater(id) }}}
}
