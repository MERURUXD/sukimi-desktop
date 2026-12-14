package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 章节行的操作：右键菜单和多选操作条。统一视图里一行可能有几个版本，范围按 lineState 的聚合规则定：
// 标为已读、下载、存到本机、加书签只动代表版本；一行算读过、算有书签、算有本机副本是因为任一版本有，
// 所以取消这些时要动所有有的版本，否则这一行看上去不会变。单来源和只看一个来源时每行只有一个版本，同以前。

func (d *detail) togglePicking() {
	d.picking, d.picked, d.anchor, d.unreadArm = !d.picking, map[int]bool{}, 0, nil
}

func (d *detail) pick(v *chapterView, id int, shift bool) {
	lines := v.chapterLines()
	at := func(id int) int { return slices.IndexFunc(lines, func(l *chapterLine) bool { return l.key.id == id }) }
	from, to := at(d.anchor), at(id)
	if shift && from >= 0 && to >= 0 {
		for _, l := range lines[min(from, to) : max(from, to)+1] {
			d.picked[l.key.id] = true
		}
	} else {
		d.picked[id] = !d.picked[id]
	}
	d.anchor = id
}

// chapterAt 按章节 id 找这一话此刻在哪份详情的哪一格：详情自己或作品的某个成员。
func (a *app) chapterAt(d *detail, id int) (chapterLoc, bool) {
	if i := d.indexOf(id); i >= 0 {
		return chapterLoc{d, i}, true
	}
	if d.work != nil {
		for _, md := range d.work.others {
			if i := md.indexOf(id); i >= 0 {
				return chapterLoc{md, i}, true
			}
		}
	}
	return chapterLoc{}, false
}

func (a *app) locsOf(d *detail, ids []int) []chapterLoc {
	var out []chapterLoc
	for _, id := range ids {
		if l, ok := a.chapterAt(d, id); ok {
			out = append(out, l)
		}
	}
	return out
}

// lineRep 是此刻身份为 key 的章节行的代表版本。
func (a *app) lineRep(d *detail, key lineKey) (chapterLoc, bool) {
	v := a.chapterView(d)
	l, ok := v.line(key)
	if !ok || len(l.versions) == 0 {
		return chapterLoc{}, false
	}
	return a.lineState(v, l).rep, true
}

// lineScope 是几行在一个操作下要动的章节 id。
type lineScope struct {
	read, unread                 []int // 标为已读（代表版本）、标为未读（读过或读到一半的所有版本）
	download, save               []int // 代表版本，已有的行跳过
	stored                       []int // 有本机副本的所有版本
	bookmark, unbookmark         []int // 加书签（代表版本）、去书签（有书签的所有版本）
	rows, readRows, unreadRows   int
	allBookmarked, allStored     bool
	anyOfflineWait, extraUnreads bool
}

func (a *app) scopeOf(v *chapterView, lines []*chapterLine) lineScope {
	s := lineScope{rows: len(lines), allBookmarked: len(lines) > 0, allStored: len(lines) > 0}
	for _, l := range lines {
		st := a.lineState(v, l)
		rep := st.rep.ch()
		if !st.read {
			s.read = append(s.read, rep.id)
		}
		changed := 0
		for _, loc := range l.versions {
			ch := loc.ch()
			if ch.read || ch.lastPage > 0 {
				s.unread = append(s.unread, ch.id)
				changed++
			}
			if ch.bookmarked {
				s.unbookmark = append(s.unbookmark, ch.id)
			}
			if a.off != nil && a.offlineHas(ch.id) {
				s.stored = append(s.stored, ch.id)
			}
		}
		if changed > 0 {
			s.unreadRows++
		}
		s.extraUnreads = s.extraUnreads || changed > 1
		if !st.downloaded {
			s.download = append(s.download, rep.id)
		}
		if !st.offline && !st.offlineWait {
			s.save = append(s.save, rep.id)
		}
		if !st.bookmarked {
			s.bookmark = append(s.bookmark, rep.id)
		}
		s.allBookmarked = s.allBookmarked && st.bookmarked
		s.allStored = s.allStored && st.offline
		s.anyOfflineWait = s.anyOfflineWait || st.offlineWait
	}
	return s
}

// markIDs 把几话标为已读或未读；失败只在这份详情还显示着时说（统一视图里的成员也算）。
func (a *app) markIDs(d *detail, ids []int, read bool) {
	var change []int
	for _, l := range a.locsOf(d, ids) {
		if ch := l.ch(); ch.read != read || !read && ch.lastPage > 0 {
			change = append(change, ch.id)
		}
	}
	a.markChapterIDs(change, read, func(err error) {
		if a.shows(d) {
			a.fail(a.messages().ReaderMarkFailed(errorDetail(a.messages(), err)))
		}
	})
}

// unreadArmed 说「标为未读」这一批是否已点过一次、还在确认时限内。
func (d *detail) unreadArmed(ids []int, a *app) bool {
	return len(ids) > 0 && slices.Equal(d.unreadArm, ids) && a.now.Before(d.unreadUntil)
}

// markUnread 标为未读；会连带代表版本以外的版本时先说明要改几个版本，限时内再点一次才改。
func (a *app) markUnread(d *detail, s lineScope, done func()) {
	if s.extraUnreads && !d.unreadArmed(s.unread, a) {
		d.unreadArm, d.unreadUntil = slices.Clone(s.unread), a.now.Add(removeArm)
		a.sayFor(a.messages().DetailMarkUnreadVersionsConfirmation(len(s.unread)), removeArm)
		return
	}
	d.unreadArm = nil
	a.markIDs(d, s.unread, false)
	done()
}

// lineMenuItems 是章节行的右键菜单。
func (a *app) lineMenuItems(d *detail, key lineKey, m locales.Messages) []menuItem {
	v := a.chapterView(d)
	l, ok := v.line(key)
	if !ok {
		return nil
	}
	s := a.scopeOf(v, []*chapterLine{l})
	items := []menuItem{}
	if len(s.read) > 0 {
		ids := s.read
		items = append(items, menuItem{label: m.DetailMarkRead(), icon: iconCheck, do: func() { a.markIDs(d, ids, true) }})
	} else {
		ids, label := s.unread, m.DetailMarkUnread()
		if len(ids) > 1 {
			label = m.DetailMarkUnreadVersions(len(ids))
		}
		items = append(items, menuItem{label: label, icon: iconCircle, do: func() { a.markIDs(d, ids, false) }})
	}
	if through := v.through(key); len(through) > 1 {
		ptrs := make([]*chapterLine, len(through))
		for k := range through {
			ptrs[k] = &through[k]
		}
		ids := a.scopeOf(v, ptrs).read
		items = append(items, menuItem{label: m.DetailMarkThroughRead(), icon: iconCheckAll, do: func() { a.markIDs(d, ids, true) }})
	}
	return append(items, a.keepItems(d, s, m)...)
}

// chapterMenuItems 是展开后一个版本自己的右键菜单，只动这一版。
func (a *app) chapterMenuItems(d *detail, id int, m locales.Messages) []menuItem {
	loc, ok := a.chapterAt(d, id)
	if !ok {
		return nil
	}
	v := a.chapterView(d)
	s := a.scopeOf(v, []*chapterLine{{versions: []chapterLoc{loc}}})
	items := []menuItem{{label: m.DetailMarkRead(), icon: iconCheck, do: func() { a.markIDs(d, []int{id}, true) }}}
	if ch := loc.ch(); ch.read {
		items[0] = menuItem{label: m.DetailMarkUnread(), icon: iconCircle, do: func() { a.markIDs(d, []int{id}, false) }}
	}
	return append(items, a.keepItems(d, s, m)...)
}

// keepItems 是书签与本机副本两项。
func (a *app) keepItems(d *detail, s lineScope, m locales.Messages) []menuItem {
	var items []menuItem
	switch {
	case a.bookmarkIDsPending(append(slices.Clone(s.bookmark), s.unbookmark...)):
		items = append(items, menuItem{label: m.DetailSavingChapterBookmark(), icon: iconBookmark})
	case s.allBookmarked:
		ids := s.unbookmark
		items = append(items, menuItem{label: m.DetailRemoveChapterBookmark(), icon: iconBookmark, do: func() { a.setChapterBookmarks(d, a.locsOf(d, ids), false) }})
	default:
		ids := s.bookmark
		items = append(items, menuItem{label: m.DetailAddChapterBookmark(), icon: iconBookmarkOutline, do: func() { a.setChapterBookmarks(d, a.locsOf(d, ids), true) }})
	}
	switch {
	case a.off == nil:
	case s.anyOfflineWait:
		items = append(items, menuItem{label: m.DetailSavingLocallyBusy(), icon: iconOffline})
	case s.allStored:
		ids := s.stored
		items = append(items, menuItem{label: m.DetailDeleteLocalCopy(), icon: iconTrash, do: func() { a.deleteOffline(ids) }})
	default:
		ids := s.save
		items = append(items, menuItem{label: m.DetailSaveLocally(), icon: iconOffline, do: func() { a.saveOfflineLocs(a.locsOf(d, ids)) }})
	}
	return items
}

func (a *app) chapterPickBar(d *detail, w float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	v := a.chapterView(d)
	lines := v.chapterLines()
	var picked []*chapterLine
	allPicked := len(lines) > 0
	for _, l := range lines {
		if d.picked[l.key.id] {
			picked = append(picked, l)
		} else {
			allPicked = false
		}
	}
	s := a.scopeOf(v, picked)
	status := ""
	if v.mode == listUnified {
		status = m.DetailPickRepresentatives(len(picked))
	}
	deleteLocal := s.allStored
	deleteLocalConfirmed := deleteLocal && a.offlineDeleteConfirmed(s.stored)
	localLabel := m.DetailSaveLocally()
	if deleteLocal {
		localLabel = m.DetailDeleteLocalCopy()
		if deleteLocalConfirmed {
			localLabel = m.DetailConfirmDeleteLocalCopy()
		}
	}
	bookmarkLabel := m.DetailAddBookmarks()
	if s.allBookmarked {
		bookmarkLabel = m.DetailRemoveBookmarks()
	}
	unreadLabel := m.DetailMarkUnread()
	unreadArmed := d.unreadArmed(s.unread, a)
	if unreadArmed {
		unreadLabel = m.DetailConfirmMarkUnread()
	}
	actionLabels := []string{m.DetailMarkRead(), unreadLabel, m.DetailDownload(), bookmarkLabel}
	if a.off != nil {
		actionLabels = append(actionLabels, localLabel)
	}
	a.raiseFloor(20 + barH)
	detailPickBar(w, 760, len(picked), status, allPicked, func() {
		d.picked = map[int]bool{}
		if !allPicked {
			for _, l := range lines {
				d.picked[l.key.id] = true
			}
		}
	}, func() {
		a.offlineDeleteConfirm = nil
		d.togglePicking()
	}, func(none, compact bool) {
		barAction("mark-read", m.DetailMarkRead(), iconCheckAll, false, none, compact).OnClick(act(func() {
			a.markIDs(d, s.read, true)
			d.togglePicking()
		}))
		barAction("mark-unread", unreadLabel, iconCircle, unreadArmed, none, compact).OnClick(act(func() {
			a.markUnread(d, s, d.togglePicking)
		}))
		barAction("download", m.DetailDownload(), iconDownloaded, false, none || a.downloadBusy(), compact).OnClick(act(func() {
			a.downloadLocs(a.locsOf(d, s.download))
		}))
		if a.off != nil {
			if deleteLocal {
				barAction("delete-local", localLabel, iconOffline, deleteLocalConfirmed, none, compact).OnClick(act(func() {
					a.askDeleteOffline(s.stored)
				}))
			} else {
				barAction("save-local", localLabel, iconOffline, false, none, compact).OnClick(act(func() {
					a.saveOfflineLocs(a.locsOf(d, s.save))
				}))
			}
		}
		pending := a.bookmarkIDsPending(append(slices.Clone(s.bookmark), s.unbookmark...))
		barAction("bookmark", bookmarkLabel, iconBookmark, false, none || pending, compact).OnClick(act(func() {
			if s.allBookmarked {
				a.setChapterBookmarks(d, a.locsOf(d, s.unbookmark), false)
			} else {
				a.setChapterBookmarks(d, a.locsOf(d, s.bookmark), true)
			}
		}))
	}, actionLabels...)
}
