package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// Chapter rows share context-menu and multi-select actions. In unified view, lineState determines the scope across versions.
// Mark read, download, save offline, and add a bookmark target the representative. Any version can make the row appear read, bookmarked, or saved;
// reversing one of those states must affect every applicable version. Single-source views still target one chapter per row.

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

// chapterAt locates a chapter ID in the current detail or one of its work members.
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
	// Keep direct lookups for context menus and small selections.
	if len(ids) <= 32 {
		var out []chapterLoc
		for _, id := range ids {
			if l, ok := a.chapterAt(d, id); ok {
				if out == nil {
					out = make([]chapterLoc, 0, len(ids))
				}
				out = append(out, l)
			}
		}
		return out
	}

	// Resolve the current lists once, with the open detail taking precedence as in chapterAt.
	// Store each match at its last requested position, so compacting in input
	// order cannot overwrite a match still needed by a duplicate ID.
	slot := make(map[int]int, len(ids))
	for i, id := range ids {
		slot[id] = i
	}
	left := len(slot)
	var out []chapterLoc
	collect := func(src *detail) {
		for i := range src.chapters {
			at, ok := slot[src.chapters[i].id]
			if !ok {
				continue
			}
			if out == nil {
				out = make([]chapterLoc, len(ids))
			}
			if out[at].d == nil {
				out[at] = chapterLoc{src, i}
				left--
				if left == 0 {
					return
				}
			}
		}
	}
	collect(d)
	if d.work != nil {
		for _, md := range d.work.others {
			if left == 0 {
				break
			}
			collect(md)
		}
	}
	if out == nil {
		return nil
	}
	n := 0
	for _, id := range ids {
		if l := out[slot[id]]; l.d != nil {
			out[n] = l
			n++
		}
	}
	return out[:n]
}

// lineRep finds the current representative for the row identified by key.
func (a *app) lineRep(d *detail, key lineKey) (chapterLoc, bool) {
	v := a.chapterView(d)
	l, ok := v.line(key)
	if !ok || len(l.versions) == 0 {
		return chapterLoc{}, false
	}
	return a.lineState(v, l).rep, true
}

// lineScope collects the chapter IDs each action should touch across selected rows.
type lineScope struct {
	read, unread                 []int // Mark the representative read; mark every read or partially read version unread.
	download, save, keep         []int // Use the representative; skip rows already satisfying the operation.
	stored                       []int // All versions with an offline copy.
	bookmark, unbookmark         []int // Add to the representative; remove from every bookmarked version.
	rows, readRows, unreadRows   int
	allBookmarked, allStored     bool
	canDownload, onServer        bool
	anyOfflineWait, extraUnreads bool
}

func (a *app) pendingOfflineSet() map[int]bool {
	st := a.offStore()
	if st == nil {
		return nil
	}
	ps := st.Pending()
	if len(ps) == 0 {
		return nil
	}
	set := make(map[int]bool, len(ps))
	for _, p := range ps {
		set[p.Chapter] = true
	}
	return set
}

func (a *app) hasPendingProgress(chapter int, pending map[int]bool) bool {
	return pending[chapter] || a.unsaved.has(chapter) || a.replayTrack.pending(chapter)
}

func (a *app) scopeOf(v *chapterView, lines []*chapterLine) lineScope {
	s := lineScope{rows: len(lines), allBookmarked: len(lines) > 0, allStored: len(lines) > 0}
	pending := a.pendingOfflineSet()
	for _, l := range lines {
		st := a.lineState(v, l)
		rep := st.rep.ch()
		if !st.read {
			s.read = append(s.read, rep.id)
			s.readRows++
		} else {
			// Include already-read versions that still carry pending/unsaved progress so mark-read drops superseded records without marking unread alternates read.
			for _, loc := range l.versions {
				if ch := loc.ch(); ch.read && a.hasPendingProgress(ch.id, pending) {
					s.read = append(s.read, ch.id)
				}
			}
		}
		changed := 0
		for _, loc := range l.versions {
			ch := loc.ch()
			if ch.read || ch.lastPage > 0 || a.hasPendingProgress(ch.id, pending) {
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
		if a.canDownloadChapter(st.rep) {
			s.canDownload = true
			if !st.downloaded && !(a.embeddedDownloads() && st.offline) {
				s.download = append(s.download, rep.id)
			}
		}
		if st.downloaded {
			s.onServer = true
			if id := a.automaticDownload(l.versions); id != 0 {
				s.canDownload = true
				s.keep = append(s.keep, id)
			}
		}
		if !a.embeddedDownloads() && !st.offline && !st.offlineWait && (!rep.missing || rep.downloaded && a.serverFileAvailable(rep.id)) {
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

// markIDs updates the read flags and reports failures only while the affected detail or its unified work is still shown.
func (a *app) markIDs(d *detail, ids []int, read bool) {
	var change, same []int
	for _, l := range a.locsOf(d, ids) {
		if ch := l.ch(); ch.read != read || !read && ch.lastPage > 0 {
			change = append(change, ch.id)
		} else {
			same = append(same, ch.id)
		}
	}
	a.markChapterIDsWithSame(change, same, read, func(err error) {
		if a.shows(d) {
			a.fail(a.messages().ReaderMarkFailed(errorDetail(a.messages(), err)))
		}
	})
}

// unreadArmed reports whether this batch has been requested once and is still within the confirmation window.
func (d *detail) unreadArmed(ids []int, a *app) bool {
	return len(ids) > 0 && slices.Equal(d.unreadArm, ids) && a.now.Before(d.unreadUntil)
}

// markUnread requires a second press within the window if other versions are affected, and says how many.
func (a *app) markUnread(d *detail, s lineScope, done func()) {
	if s.extraUnreads && !d.unreadArmed(s.unread, a) {
		d.unreadArm, d.unreadUntil = slices.Clone(s.unread), a.now.Add(removeArm)
		a.sayArm(a.messages().DetailMarkUnreadVersionsConfirmation(len(s.unread)), toastArm)
		return
	}
	if s.extraUnreads && armedJustNow(a.now, d.unreadUntil) {
		d.unreadUntil = a.now.Add(removeArm)
		return
	}
	d.unreadArm = nil
	a.markIDs(d, s.unread, false)
	done()
}

// lineMenuItems is the shared context menu for a chapter row.
func (a *app) lineMenuItems(d *detail, key lineKey, m locales.Messages) []menuItem {
	v := a.chapterView(d)
	l, ok := v.line(key)
	if !ok {
		return nil
	}
	s := a.scopeOf(v, []*chapterLine{l})
	items := []menuItem{}
	if s.readRows > 0 {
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

// chapterMenuItems is an expanded member version's menu; its actions affect only that version.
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

// Menus can stay open while the source directory changes.
func (a *app) downloadPicked(d *detail, s lineScope) {
	locs := a.locsOf(d, s.download)
	locs = slices.DeleteFunc(locs, func(l chapterLoc) bool { return !a.canDownloadChapter(l) })
	if len(s.download) > 0 && len(locs) == 0 && len(s.keep) == 0 {
		return
	}
	a.downloadSelection(locs, s.keep)
}

func (s lineScope) downloadLabel(m locales.Messages) string {
	if len(s.download) == 0 && len(s.keep) > 0 {
		return m.DownloadsKeep()
	}
	return m.DetailDownload()
}

// In embedded mode both files are on this device. Only the old format
// lives in the offline store. Name it explicitly on removal.
func (a *app) deviceRemovalLabels(m locales.Messages, count int) (label, confirm string) {
	if count > 1 {
		if a.embeddedDownloads() {
			return m.DownloadsDeleteLegacyFiles(count), m.DownloadsConfirmDeleteLegacyFiles(count)
		}
		return m.DownloadsDeleteDeviceFiles(count), m.DownloadsConfirmDeleteDeviceFiles(count)
	}
	if a.embeddedDownloads() {
		return m.DownloadsDeleteLegacy(), m.DownloadsConfirmDeleteLegacy()
	}
	return m.DetailDeleteLocalCopy(), m.DetailConfirmDeleteLocalCopy()
}

func (a *app) deviceRemovalHint(m locales.Messages, onServer bool) string {
	if !onServer {
		return ""
	}
	if a.embeddedDownloads() {
		return m.DownloadsKeepEmbedded()
	}
	return m.DownloadsNoDeviceChanges()
}

// keepItems builds bookmark and download actions for one logical chapter.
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
	if len(s.download)+len(s.keep) > 0 {
		items = append(items, menuItem{label: s.downloadLabel(m), icon: iconDownloaded, do: func() { a.downloadPicked(d, s) }})
	}
	switch {
	case a.off == nil:
	case s.anyOfflineWait:
		items = append(items, menuItem{label: m.DetailSavingLocallyBusy(), icon: iconOffline})
	case s.allStored:
		ids := s.stored
		label, confirm := a.deviceRemovalLabels(m, len(ids))
		item := menuItem{label: label, icon: iconTrash, danger: true, do: func() { a.deleteOffline(ids) }}
		if len(ids) > 1 || s.onServer || a.embeddedDownloads() {
			item = a.confirmItem(item, confirm, a.deviceRemovalHint(m, s.onServer))
		}
		items = append(items, item)
	case len(s.save) > 0:
		ids := s.save
		items = append(items, menuItem{label: m.DetailSaveLocally(), icon: iconOffline, do: func() { a.saveOfflineLocs(a.locsOf(d, ids)) }})
	}
	return items
}

type chapterPickBarKey struct {
	locale               string
	width                int
	unified              bool
	pickedCount          int
	allPicked            bool
	hasOffline           bool
	deleteLocal          bool
	deleteLocalConfirmed bool
	allBookmarked        bool
	anyOfflineWait       bool
	extraUnreads         bool
	unreadArmed          bool
	downloadBusy         bool
	canDownload          bool
	bookmarkPending      bool
	idsHash              uint64
}

func mixHashUint64(h, v uint64) uint64 {
	h ^= v
	return h * 1099511628211
}

func mixHashIntSlice(h uint64, ids []int) uint64 {
	h = mixHashUint64(h, uint64(len(ids)))
	for _, id := range ids {
		h = mixHashUint64(h, uint64(id))
	}
	return h
}

func (a *app) chapterPickBarKey(d *detail, w float32, locale string) chapterPickBarKey {
	v := a.chapterView(d)
	lines := v.chapterLines()
	var picked []*chapterLine
	allPicked := len(lines) > 0
	var h uint64 = 14695981039346656037
	h = mixHashUint64(h, uint64(len(lines)))
	for _, l := range lines {
		h = mixHashUint64(h, uint64(l.key.id))
		if d.picked[l.key.id] {
			picked = append(picked, l)
			h = mixHashUint64(h, 1)
		} else {
			allPicked = false
			h = mixHashUint64(h, 0)
		}
	}
	s := a.scopeOf(v, picked)
	h = mixHashIntSlice(h, s.read)
	h = mixHashIntSlice(h, s.unread)
	h = mixHashIntSlice(h, s.download)
	h = mixHashIntSlice(h, s.keep)
	h = mixHashIntSlice(h, s.stored)
	h = mixHashIntSlice(h, s.save)
	h = mixHashIntSlice(h, s.bookmark)
	h = mixHashIntSlice(h, s.unbookmark)
	return chapterPickBarKey{
		locale:               locale,
		width:                int(w + 0.5),
		unified:              v.mode == listUnified,
		pickedCount:          len(picked),
		allPicked:            allPicked,
		hasOffline:           a.off != nil && (!a.embeddedDownloads() || s.allStored),
		deleteLocal:          s.allStored,
		deleteLocalConfirmed: s.allStored && a.offlineDeleteConfirmed(s.stored),
		allBookmarked:        s.allBookmarked,
		anyOfflineWait:       s.anyOfflineWait,
		extraUnreads:         s.extraUnreads,
		unreadArmed:          d.unreadArmed(s.unread, a),
		downloadBusy:         a.downloadBusy(),
		canDownload:          s.canDownload,
		bookmarkPending:      a.bookmarkIDsPending(append(slices.Clone(s.bookmark), s.unbookmark...)),
		idsHash:              h,
	}
}

func (a *app) chapterPickBar(d *detail, w float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	v := ui.Untrack(func() *chapterView { return a.chapterView(d) })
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
	if v.mode == listUnified && !(s.allStored && len(s.stored) > len(picked)) {
		status = m.DetailPickRepresentatives(len(picked))
	}
	deleteLocal := s.allStored
	deleteLocalConfirmed := deleteLocal && a.offlineDeleteConfirmed(s.stored)
	localLabel := m.DetailSaveLocally()
	if deleteLocal {
		var confirm string
		localLabel, confirm = a.deviceRemovalLabels(m, len(s.stored))
		if deleteLocalConfirmed {
			localLabel = confirm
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
	actionLabels := []string{m.DetailMarkRead(), unreadLabel, bookmarkLabel}
	showDownload := len(picked) == 0 || s.canDownload
	if showDownload {
		actionLabels = append(actionLabels, s.downloadLabel(m))
	}
	showLocal := a.off != nil && (!a.embeddedDownloads() || deleteLocal)
	if showLocal {
		actionLabels = append(actionLabels, localLabel)
	}
	a.raiseFloor(20 + barH)
	detailPickBar(a.sideRoom, &d.pickRoll, w, 760, len(picked), status, allPicked, func() {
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
		if showDownload {
			barAction("download", s.downloadLabel(m), iconDownloaded, false, none || a.downloadBusy(), compact).OnClick(act(func() {
				a.downloadPicked(d, s)
			}))
		}
		if showLocal {
			if deleteLocal {
				barAction("delete-local", localLabel, iconOffline, deleteLocalConfirmed, none, compact).OnClick(act(func() {
					a.askDeleteOffline(s.stored)
				}))
			} else {
				barAction("save-local", localLabel, iconOffline, false, none || len(s.save) == 0, compact).OnClick(act(func() {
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
