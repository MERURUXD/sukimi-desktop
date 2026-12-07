package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type chapterBookmarkState struct {
	pending    bool
	bookmarked bool
	revision   uint64
}

type pageBookmarkState struct {
	pending  bool
	pages    []int
	revision uint64
}

// 查询开始时记版本，只补回查询途中保存的书签，避免旧详情盖掉新结果。
type bookmarkState struct {
	gen      int
	revision uint64
	chapters map[int]chapterBookmarkState
	pages    map[int]pageBookmarkState // 按章节 id
	// pagesDistrusted：按作品 id，记最近一次页书签没写成时的 revision；在那之前发出的详情请求
	// 取回来的页书签可能是写之前的，不能当成可信的
	pagesDistrusted map[int]uint64
}

func (a *app) bookmarkSnapshot() uint64 {
	if a.bookmarks.gen != a.gen || a.bookmarks.chapters == nil {
		a.bookmarks = bookmarkState{gen: a.gen, chapters: map[int]chapterBookmarkState{}, pages: map[int]pageBookmarkState{}, pagesDistrusted: map[int]uint64{}}
	}
	return a.bookmarks.revision
}

func (a *app) restoreBookmarks(d *detail, since uint64) {
	a.bookmarkSnapshot()
	for i := range d.chapters {
		ch := &d.chapters[i]
		if saved := a.bookmarks.chapters[ch.id]; saved.revision > since {
			ch.bookmarked = saved.bookmarked
		}
		if saved := a.bookmarks.pages[ch.id]; saved.revision > since {
			ch.pageMarks = slices.Clone(saved.pages)
		}
	}
	if d.m != nil && a.bookmarks.pagesDistrusted[d.m.id] > since {
		d.pageMarksStale = true
	}
}

func (d *detail) allBookmarked(idx []int) bool {
	if len(idx) == 0 {
		return false
	}
	for _, i := range idx {
		if i < 0 || i >= len(d.chapters) || !d.chapters[i].bookmarked {
			return false
		}
	}
	return true
}

func (a *app) bookmarksPending(d *detail, idx []int) bool {
	a.bookmarkSnapshot()
	for _, i := range idx {
		if i >= 0 && i < len(d.chapters) && a.bookmarks.chapters[d.chapters[i].id].pending {
			return true
		}
	}
	return false
}

func (a *app) bookmarkNotice(d *detail, msg string) {
	sameManga := func(other *detail) bool {
		return other != nil && (other == d || other.m != nil && d.m != nil && other.m.id == d.m.id)
	}
	// 阅读器开着就只在它顶栏说，免得退出阅读器后底部还留一条同样的
	if r := a.reader; r != nil && sameManga(r.d) {
		r.bookmarkError = msg
		if msg != "" {
			r.barSince = a.now // 出错时亮出顶栏，随后照常收起；翻页即清
		}
	} else {
		a.fail(msg)
	}
}

func (a *app) syncBookmarks(origin *detail, since uint64) {
	for _, d := range []*detail{origin, a.detail} {
		if d != nil {
			a.restoreBookmarks(d, since)
		}
	}
	if a.reader != nil {
		a.restoreBookmarks(a.reader.d, since)
	}
}

// setBookmarks 只改章节书签；和阅读进度、页面书签分别写入。
func (a *app) setBookmarks(d *detail, idx []int, bookmarked bool) {
	if d.m != nil && a.migrationOwns(d.m.id) {
		a.bookmarkNotice(d, a.messages().DetailBookmarkMigrationBusy())
		return
	}
	if a.bookmarksPending(d, idx) {
		return
	}
	ids := []int{}
	for _, i := range idx {
		if i >= 0 && i < len(d.chapters) {
			ch := d.chapters[i]
			if ch.bookmarked != bookmarked && !slices.Contains(ids, ch.id) {
				ids = append(ids, ch.id)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	for _, id := range ids {
		state := a.bookmarks.chapters[id]
		state.pending = true
		a.bookmarks.chapters[id] = state
	}
	a.bookmarkNotice(d, "")
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		err := s.SetBookmarks(ctx, ids, bookmarked)
		if errors.Is(err, backend.ErrBookmarkUnconfirmed) {
			err = catalogError(locales.Messages.DetailBookmarkConfirmAllFailed)
		}
		return func() {
			since := a.bookmarks.revision
			for _, id := range ids {
				state := a.bookmarks.chapters[id]
				state.pending = false
				if err == nil {
					a.bookmarks.revision++
					state.bookmarked, state.revision = bookmarked, a.bookmarks.revision
				}
				a.bookmarks.chapters[id] = state
			}
			if err != nil {
				a.bookmarkNotice(d, a.messages().DetailBookmarkChapterSaveFailed(strings.TrimSpace(errorDetail(a.messages(), err))))
				return
			}
			a.syncBookmarks(d, since)
		}
	})
}

func (a *app) togglePageBookmark(d *detail, ch, page int) {
	if ch < 0 || ch >= len(d.chapters) || page < 0 {
		return
	}
	// 页书签整份覆盖写回：按快照里或没取到时沿用的旧列表改，会删掉别处加的
	if !d.pageMarksTrusted() {
		a.bookmarkNotice(d, untrustedPageMarks(a.messages(), d))
		a.syncPageBookmarks(d)
		return
	}
	a.bookmarkSnapshot()
	id := d.chapters[ch].id
	state := a.bookmarks.pages[id]
	if state.pending {
		return
	}
	pages := slices.Clone(d.chapters[ch].pageMarks)
	if i := slices.Index(pages, page); i >= 0 {
		pages = slices.Delete(pages, i, i+1)
	} else {
		pages = append(pages, page)
		slices.Sort(pages)
	}
	state.pending = true
	a.bookmarks.pages[id] = state
	a.bookmarkNotice(d, "")
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		err := s.SetPageBookmarks(ctx, id, pages)
		return func() {
			state := a.bookmarks.pages[id]
			state.pending = false
			since := a.bookmarks.revision
			if err == nil {
				a.bookmarks.revision++
				state.pages, state.revision = pages, a.bookmarks.revision
			}
			a.bookmarks.pages[id] = state
			if err != nil {
				a.distrustPageMarks(d, errors.Is(err, backend.ErrAccountUnknown))
				a.bookmarkNotice(d, pageBookmarkError(a.messages(), err))
				return
			}
			a.syncBookmarks(d, since)
		}
	})
}

func pageBookmarkError(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, backend.ErrAccountUnknown):
		return m.DetailBookmarkAccountUnavailable()
	case errors.Is(err, backend.ErrBookmarkUnconfirmed):
		return m.DetailBookmarkConfirmPageFailed()
	}
	return m.DetailBookmarkPageSaveFailed(strings.TrimSpace(errorDetail(m, err)))
}

// distrustPageMarks 在页书签没写成时把同一部作品开着的详情都标成待重取，并重取一次：
// 失败或没确认的写入可能已经落了盘，再照手里的旧列表整份写回会冲掉它。
// 这之前就发出的详情请求取回来的也不算数（见 restoreBookmarks），回来后再取。
func (a *app) distrustPageMarks(origin *detail, accountUnknown bool) {
	if origin.m != nil {
		a.bookmarkSnapshot()
		a.bookmarks.revision++
		a.bookmarks.pagesDistrusted[origin.m.id] = a.bookmarks.revision
	}
	for _, d := range []*detail{origin, a.detail, a.readerDetail()} {
		if d == nil || d != origin && (d.m == nil || origin.m == nil || d.m.id != origin.m.id) {
			continue
		}
		d.pageMarksStale = true
		d.pageMarksUnknown = d.pageMarksUnknown || accountUnknown
	}
	a.syncPageBookmarks(origin)
}

// untrustedPageMarks 说页书签为什么现在不能改。
func untrustedPageMarks(m locales.Messages, d *detail) string {
	if d.pageMarksUnknown {
		return m.DetailBookmarkAccountUnavailable()
	}
	return m.DetailBookmarkSyncing()
}

func pageBookmarkBarButton(key, label string, icon *ui.SVG, size float32, on bool) ui.Element {
	c := ui.Current()
	t := c.Theme()
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(label).Size(barBtn, barBtn).Style(style.Radius(barBtn/2), style.Align(style.Center), style.Justify(style.Center))
	b.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		animIcon(icon, size, iconAnimOpts{Hovered: b.Hovered(), Active: on})
	})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case on:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(navSelected(t))
	case b.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(rowHover)
	}
	return b
}

func (a *app) pageBookmarkButton(r *reader, p page) {
	c := ui.Current()
	m := locales.In(c.Locale())
	d := r.d
	a.bookmarkSnapshot()
	id := d.chapters[p.ch].id
	marked := slices.Contains(d.chapters[p.ch].pageMarks, p.num)
	label, icon := m.DetailAddPageBookmark(), iconBookmarkOutline
	if marked {
		label, icon = m.DetailRemovePageBookmark(), iconBookmark
	}
	// 不可信时手里的只是旧的：照画出来，但不说「添加」「移除」
	if !d.pageMarksTrusted() {
		label = untrustedPageMarks(m, d)
	}
	pending := a.bookmarks.pages[id].pending
	if pending {
		label = m.DetailBookmarkSavingPage()
	}
	pageBookmarkBarButton("page-bookmark", label, icon, 20, marked).Checked(marked).Disabled(pending).
		OnClick(func() { a.togglePageBookmark(d, p.ch, p.num) })
}
