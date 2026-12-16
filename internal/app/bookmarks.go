package app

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
	// allPagesDistrusted：同上，对所有作品，记最近一次恢复备份结束时的 revision
	allPagesDistrusted uint64
	// pagesIdle 是等发出的页书签写入都回来后再做的事（见 afterPageWrites）
	pagesIdle []func()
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
	if d.m != nil && max(a.bookmarks.pagesDistrusted[d.m.id], a.bookmarks.allPagesDistrusted) > since {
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
	return a.bookmarkIDsPending(d.chapterIDs(idx))
}

func (a *app) bookmarkIDsPending(ids []int) bool {
	a.bookmarkSnapshot()
	return slices.ContainsFunc(ids, func(id int) bool { return a.bookmarks.chapters[id].pending })
}

// chapterIDs 是下标对应的章节 id，越界的不要（章节快照可能比界面请求的编号短）。
func (d *detail) chapterIDs(idx []int) []int {
	ids := make([]int, 0, len(idx))
	for _, i := range idx {
		if i >= 0 && i < len(d.chapters) {
			ids = append(ids, d.chapters[i].id)
		}
	}
	return ids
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
	ds := a.liveDetails()
	if origin != nil && !slices.Contains(ds, origin) {
		ds = append(ds, origin)
	}
	for _, d := range ds {
		a.restoreBookmarks(d, since)
	}
}

// setBookmarks 只改章节书签；和阅读进度、页面书签分别写入。
func (a *app) setBookmarks(d *detail, idx []int, bookmarked bool) {
	var locs []chapterLoc
	for _, i := range idx {
		if i >= 0 && i < len(d.chapters) {
			locs = append(locs, chapterLoc{d, i})
		}
	}
	a.setChapterBookmarks(d, locs, bookmarked)
}

// setChapterBookmarks 给几话（统一视图里可能分属几个来源）加上或去掉书签，提示说在 d 上。
func (a *app) setChapterBookmarks(d *detail, locs []chapterLoc, bookmarked bool) {
	for _, l := range locs {
		if l.d.m != nil && a.migrationOwns(l.d.m.id) {
			a.bookmarkNotice(d, a.messages().DetailBookmarkMigrationBusy())
			return
		}
	}
	ids := []int{}
	for _, l := range locs {
		if ch := l.ch(); ch.bookmarked != bookmarked && !slices.Contains(ids, ch.id) {
			ids = append(ids, ch.id)
		}
	}
	if a.bookmarkIDsPending(ids) || len(ids) == 0 {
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

func (a *app) togglePageBookmark(d *detail, id, page int) {
	ch := d.indexOf(id)
	if ch < 0 || page < 0 {
		return
	}
	// 页书签整份覆盖写回：按快照里或没取到时沿用的旧列表改，会删掉别处加的
	if !a.pageMarksWritable(d) {
		a.bookmarkNotice(d, untrustedPageMarks(a.messages(), d))
		// 只因恢复在进行就不用重取：取回来的照样可能是恢复写之前的，恢复完会让开着的都重取
		if !d.pageMarksTrusted() {
			a.syncPageBookmarks(d)
		}
		return
	}
	a.bookmarkSnapshot()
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
			defer a.pageWritesSettled()
			if err != nil {
				a.distrustPageMarks(d, errors.Is(err, backend.ErrAccountUnknown))
				a.bookmarkNotice(d, pageBookmarkError(a.messages(), err))
				return
			}
			a.syncBookmarks(d, since)
		}
	})
}

// afterPageWrites 等已经发出的页书签写入都回来再做 fn，没有在写的就马上做。
// 恢复备份要等它们：晚于导入落到服务端的整份写入会冲掉恢复来的页书签。
func (a *app) afterPageWrites(fn func()) {
	a.bookmarkSnapshot()
	for _, st := range a.bookmarks.pages {
		if st.pending {
			a.bookmarks.pagesIdle = append(a.bookmarks.pagesIdle, fn)
			return
		}
	}
	fn()
}

// pageWritesSettled 在一份页书签写入回来后，没有别的在写时做 afterPageWrites 排着的事。
func (a *app) pageWritesSettled() {
	for _, st := range a.bookmarks.pages {
		if st.pending {
			return
		}
	}
	idle := a.bookmarks.pagesIdle
	a.bookmarks.pagesIdle = nil
	for _, fn := range idle {
		fn()
	}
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
	for _, d := range append(a.liveDetails(), origin) {
		if d != origin && (d.m == nil || origin.m == nil || d.m.id != origin.m.id) {
			continue
		}
		d.pageMarksStale = true
		d.pageMarksUnknown = d.pageMarksUnknown || accountUnknown
	}
	a.syncPageBookmarks(origin)
}

// distrustAllPageMarks 在恢复备份结束后把开着的详情（含阅读器里那份）都标成待重取并重取：
// 恢复在服务端写了页书签，手里的是恢复前的。阅读器开着时服务端的变更压着不读（applyChanges），
// 不标的话下次改页书签会照旧列表整份写回，冲掉恢复来的。这之前发出的详情请求取回来的也不算数。
func (a *app) distrustAllPageMarks() {
	a.bookmarkSnapshot()
	a.bookmarks.revision++
	a.bookmarks.allPagesDistrusted = a.bookmarks.revision
	a.refetchLivePageMarks()
}

// restoredSince 说记下 mark（restoreMark 取的）之后有没有恢复结束过。
func (a *app) restoredSince(mark uint64) bool {
	a.bookmarkSnapshot()
	return a.bookmarks.allPagesDistrusted != mark
}

func (a *app) restoreMark() uint64 {
	a.bookmarkSnapshot()
	return a.bookmarks.allPagesDistrusted
}

// refetchLivePageMarks 把开着的详情都标成待重取并重取。
func (a *app) refetchLivePageMarks() {
	for _, d := range a.liveDetails() {
		d.pageMarksStale = true
		a.syncPageBookmarks(d)
	}
}

// pageMarksWritable：手里的页书签此刻可以照着改。恢复备份进行中服务端随时会写进页书签，
// 哪份都可能是恢复写之前的，一律不改；恢复完由 distrustAllPageMarks 让开着的重取。
func (a *app) pageMarksWritable(d *detail) bool {
	return d.pageMarksTrusted() && !a.restoreRunning()
}

// untrustedPageMarks 说页书签为什么现在不能改。
func untrustedPageMarks(m locales.Messages, d *detail) string {
	if d.pageMarksUnknown {
		return m.DetailBookmarkAccountUnavailable()
	}
	return m.DetailBookmarkSyncing()
}

func pageBookmarkBarButton(key, label string, icon *ui.SVG, size float32, on, disabled bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.Justify(style.Center),
	)
	if on {
		b.Style(style.Background(navSelected(t)))
	} else {
		b.Style(style.Hover(style.Background(rowHover)))
	}
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.Children(func() {
		barGlyph(icon, size, iconAnimOpts{Hovered: hovered.Get, Active: func() bool { return on }, Disabled: disabled})
	})
	return b
}

// pageBookmark 是一页书签此刻的样子，顶栏按钮和逐页菜单共用。
type pageBookmark struct {
	d               *detail
	id              int
	label           string
	icon            *ui.SVG
	marked, pending bool
}

func (a *app) pageBookmarkState(m locales.Messages, r *reader, p page) pageBookmark {
	s := r.stepOf(p)
	b := pageBookmark{d: s.d, id: s.id, label: m.DetailAddPageBookmark(), icon: iconBookmarkOutline}
	a.bookmarkSnapshot()
	b.marked = slices.Contains(s.chapter().pageMarks, p.num)
	if b.marked {
		b.label, b.icon = m.DetailRemovePageBookmark(), iconBookmark
	}
	// 不可信时手里的只是旧的：照画出来，但不说「添加」「移除」
	if !a.pageMarksWritable(s.d) {
		b.label = untrustedPageMarks(m, s.d)
	}
	if b.pending = a.bookmarks.pages[s.id].pending; b.pending {
		b.label = m.DetailBookmarkSavingPage()
	}
	return b
}

func (a *app) pageBookmarkButton(r *reader, p page) {
	c := ui.Current()
	b := a.pageBookmarkState(locales.In(c.Locale()), r, p)
	pageBookmarkBarButton("page-bookmark", b.label, b.icon, 20, b.marked, b.pending).Checked(b.marked).Disabled(b.pending).
		OnClick(act(func() { a.togglePageBookmark(b.d, b.id, p.num) }))
}
