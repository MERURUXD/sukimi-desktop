package main

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type chapterBookmarkState struct {
	pending    bool
	bookmarked bool
	revision   uint64
}

type pageBookmarkTarget struct {
	chapter int
	key     string
}

type pageBookmarkState struct {
	pending  bool
	value    string
	revision uint64
}

// 查询开始时记版本，只补回查询途中保存的书签，避免旧详情盖掉新结果。
type bookmarkState struct {
	gen      int
	revision uint64
	chapters map[int]chapterBookmarkState
	pages    map[pageBookmarkTarget]pageBookmarkState
}

func (a *app) bookmarkSnapshot() uint64 {
	if a.bookmarks.gen != a.gen || a.bookmarks.chapters == nil {
		a.bookmarks = bookmarkState{gen: a.gen, chapters: map[int]chapterBookmarkState{}, pages: map[pageBookmarkTarget]pageBookmarkState{}}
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
		for target, saved := range a.bookmarks.pages {
			if target.chapter == ch.id && saved.revision > since {
				if ch.meta == nil {
					ch.meta = map[string]string{}
				}
				ch.meta[target.key] = saved.value
			}
		}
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
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.SetBookmarks(ctx, s, ids, bookmarked)
		if err == nil {
			seen := map[int]bool{}
			for _, ch := range r.UpdateChapters.Chapters {
				if slices.Contains(ids, ch.Id) && ch.User.IsBookmarked == bookmarked {
					seen[ch.Id] = true
				}
			}
			if len(seen) != len(ids) {
				err = errors.New(a.messages().DetailBookmarkConfirmAllFailed())
			}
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

func pageBookmarkKey(user int) string { return "sukimi.pageBookmarks." + strconv.Itoa(user) }

func parsePageBookmarks(value string) []int {
	pages := []int{}
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" || strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			continue
		}
		if page, err := strconv.Atoi(part); err == nil && !slices.Contains(pages, page) {
			pages = append(pages, page)
		}
	}
	slices.Sort(pages)
	return pages
}

func formatPageBookmarks(pages []int) string {
	values := make([]string, 0, len(pages))
	for _, page := range pages {
		values = append(values, strconv.Itoa(page))
	}
	return strings.Join(values, ",")
}

func (a *app) loadBookmarkUser(d *detail) {
	if d.user != nil || d.userLoading {
		return
	}
	d.userLoading = true
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.CurrentUser(ctx, s)
		return func() {
			d.userLoading = false
			if err != nil {
				a.bookmarkNotice(d, a.messages().DetailBookmarkAccountLoadFailed())
				return
			}
			d.user = &r.User.Id
			a.bookmarkNotice(d, "")
		}
	})
}

func (a *app) togglePageBookmark(d *detail, ch, page int) {
	if d.user == nil || ch < 0 || ch >= len(d.chapters) || page < 0 {
		a.bookmarkNotice(d, a.messages().DetailBookmarkAccountUnavailable())
		return
	}
	// 页书签整份覆盖写回：按快照里的旧列表改会删掉别处后来加的
	if !d.fresh {
		a.bookmarkNotice(d, a.messages().DetailBookmarkSyncing())
		a.syncPageBookmarks(d)
		return
	}
	a.bookmarkSnapshot()
	target := pageBookmarkTarget{d.chapters[ch].id, pageBookmarkKey(*d.user)}
	state := a.bookmarks.pages[target]
	if state.pending {
		return
	}
	pages := parsePageBookmarks(d.chapters[ch].meta[target.key])
	if i := slices.Index(pages, page); i >= 0 {
		pages = slices.Delete(pages, i, i+1)
	} else {
		pages = append(pages, page)
		slices.Sort(pages)
	}
	value := formatPageBookmarks(pages)
	state.pending = true
	a.bookmarks.pages[target] = state
	a.bookmarkNotice(d, "")
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.SetPageBookmarks(ctx, s, target.chapter, target.key, value)
		if err == nil {
			confirmed := false
			for _, m := range r.SetChapterMetas.Metas {
				confirmed = confirmed || m.ChapterId == target.chapter && m.Key == target.key && m.Value == value
			}
			if !confirmed {
				err = errors.New(a.messages().DetailBookmarkConfirmPageFailed())
			}
		}
		return func() {
			state := a.bookmarks.pages[target]
			state.pending = false
			since := a.bookmarks.revision
			if err == nil {
				a.bookmarks.revision++
				state.value, state.revision = value, a.bookmarks.revision
			}
			a.bookmarks.pages[target] = state
			if err != nil {
				a.bookmarkNotice(d, a.messages().DetailBookmarkPageSaveFailed(strings.TrimSpace(errorDetail(a.messages(), err))))
				return
			}
			a.syncBookmarks(d, since)
		}
	})
}

var iconBookmarkOutline = lucide(`<path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z"/>`)

func pageBookmarkBarButton(c *ui.Context, key, label string, icon *ui.SVG, size float32, on bool) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Size(barBtn, barBtn).Radius(barBtn / 2).Center().
		Children(func() { ui.Icon(c, icon).Size(size, size) })
	switch {
	case on:
		b.Background(navSelected(t))
	case b.Hovered():
		b.Background(rowHover)
	}
	return b
}

func (a *app) pageBookmarkButton(c *ui.Context, r *reader, p page) {
	m := locales.In(c.Locale())
	d := r.d
	if d.user == nil {
		label := m.DetailBookmarkRetryAccount()
		if d.userLoading {
			label = m.DetailBookmarkLoadingAccount()
		}
		pageBookmarkBarButton(c, "bookmark-account", label, iconBookmarkOutline, 20, false).
			Disabled(d.userLoading).OnClick(func() { a.loadBookmarkUser(d) })
		return
	}
	a.bookmarkSnapshot()
	target := pageBookmarkTarget{d.chapters[p.ch].id, pageBookmarkKey(*d.user)}
	marked := slices.Contains(parsePageBookmarks(d.chapters[p.ch].meta[target.key]), p.num)
	label, icon := m.DetailAddPageBookmark(), iconBookmarkOutline
	if marked {
		label, icon = m.DetailRemovePageBookmark(), iconBookmark
	}
	pending := a.bookmarks.pages[target].pending
	if pending {
		label = m.DetailBookmarkSavingPage()
	}
	pageBookmarkBarButton(c, "page-bookmark", label, icon, 20, marked).Checked(marked).Disabled(pending).
		OnClick(func() { a.togglePageBookmark(d, p.ch, p.num) })
}
