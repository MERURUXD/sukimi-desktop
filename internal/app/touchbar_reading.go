package app

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/touchbar"
	"github.com/egoist/mygo/style"
)

func (a *app) homeTouchBar(b *browseBar) {
	p := a.homePage
	if p != nil && (p.editing || p.adding || p.sheet != "") {
		b.suspend()
		return
	}
	m := a.messages()
	r, ok := p.current()
	if !ok || !a.homeShows("continue") || a.homeHidePending() {
		b.button(m.NavLibrary(), false, func() { a.goTo(sectionLib) })
		b.button(m.NavHistory(), false, func() { a.goTo(sectionHistory) })
		b.button(m.NavBrowse(), false, func() { a.goTo(sectionBrowse) })
		return
	}
	at := slices.IndexFunc(p.reads, func(x homeRead) bool { return x.Manga == a.barHomeID })
	if at < 0 {
		at = p.cur % len(p.reads)
	} else {
		r = p.reads[at]
	}
	md := a.homeManga(r)
	if a.homeHidden(md) {
		b.suspend()
		return
	}
	b.scope(fmt.Sprintf("home/%d/%d/%d", p.recentRev, r.Manga, r.Target.Chapter.ID))
	if !a.nsfwBlurred(md) {
		b.accent(md)
	}
	step := func(delta int) func() {
		id := p.reads[(at+delta+len(p.reads))%len(p.reads)].Manga
		return func() { a.barHomeID = id }
	}
	if len(p.reads) > 1 {
		b.button("‹", false, step(-1))
	}
	g := progressOf(r)
	b.progress(joinNonEmpty(" · ", md.title, r.Target.Chapter.Name), g.page, g.pages, func() {
		a.openDetailFrom(md, sectionHome)
	})
	if len(p.reads) > 1 {
		b.button("›", false, step(1))
	}
	var resume func()
	if p.opening == 0 {
		resume = func() { a.homeContinue(p, r) }
	}
	b.button(m.CommonContinueReading(), false, resume)
}

func (a *app) detailTouchBar(b *browseBar, d *detail) {
	if d.sheet || d.tags.open || d.zoom || d.work != nil && d.work.open {
		b.suspend()
		return
	}
	m := a.messages()
	v := a.chapterView(d)
	b.scope(fmt.Sprintf("detail/%d/%d/%d/%t/%t", d.m.id, v.mode, d.filter, d.asc, d.picking))
	if !a.nsfwBlurred(d.m) {
		b.accent(d.m)
	}
	if d.work.multi() {
		b.scope(fmt.Sprint(d.work.view, d.work.work.MangaIDs))
	}
	lines := v.chapterLines()
	if d.picking {
		a.chapterPickTouchBar(b, d, v, lines)
		return
	}
	if a.marksReady(marks.Favorite) && a.favoriteInLibrary(d.m.id) {
		on := a.isFavorite(d.m.id)
		var toggle func()
		if !a.markPending(marks.Favorite, d.m.id) {
			toggle = func() { a.setFavorites([]int{d.m.id}, !on) }
		}
		b.button(m.LibraryFavorite(), on, toggle)
	}
	if len(lines) > 0 {
		a.chapterTouchTrack(b, d, v, lines)
	}
	if d.work.multi() {
		b.panel(m.DetailChapterSources(), func(child *browseBar) {
			for _, item := range a.sourceChoices(d, m) {
				child.button(item.label, item.on, func() {
					item.do()
					a.barChapterID = 0
				})
			}
		})
	}
	b.panel(m.DetailFilterChapters(), func(child *browseBar) {
		for i, count := range v.counts {
			child.button(detailChapterFilterLabel(m, i, count), d.filter == i, func() { d.filter = i })
		}
		child.button(m.DetailSortFirst(), d.asc, func() { d.asc = true })
		child.button(m.DetailSortNewest(), !d.asc, func() { d.asc = false })
	})
	b.button(m.DetailSelect(), false, d.togglePicking)
}

func (a *app) chapterTouchTrack(b *browseBar, d *detail, v *chapterView, lines []*chapterLine) {
	m := a.messages()
	at := 0
	if !d.asc && v.next == 0 {
		at = len(lines) - 1
	}
	labels := make([]string, len(lines))
	states := make([]touchbar.ChapterState, len(lines))
	ids := make([]byte, 0, len(lines)*6)
	for i, l := range lines {
		ids = strconv.AppendInt(ids, int64(l.key.id), 10)
		st := a.lineState(v, l)
		if rep := st.rep.ch().id; rep != l.key.id {
			ids = strconv.AppendInt(append(ids, ':'), int64(rep), 10)
		}
		ids = append(ids, '/')
		states[i] = touchbar.ChapterState{Read: st.read, Started: st.inProgress(), Downloaded: st.downloaded, Bookmarked: st.bookmarked}
		label := st.rep.ch().name
		switch {
		case st.read:
			label = "✓ " + label
		case st.inProgress():
			label = "◐ " + label
		}
		if st.downloaded {
			label += " ↓"
		}
		if st.bookmarked {
			label += " ★"
		}
		labels[i] = label
		if l.key.id == v.next {
			at = i
		}
	}
	chosen := slices.IndexFunc(lines, func(l *chapterLine) bool { return l.key.id == a.barChapterID })
	if chosen >= 0 {
		at = chosen
	}
	key := lines[at].key
	b.scope(string(ids))
	b.scope(fmt.Sprint(key.id, chosen))
	b.track(labels, at, func(i int) {
		if i < 0 || i >= len(lines) {
			return
		}
		target := lines[i].key
		if row, ok := a.chapterView(d).index[target]; ok {
			a.barChapterID = target.id
			// The cover and section heading precede v.lines. index already accounts for note and version rows.
			d.list.ScrollTo(row+2, style.Center)
		}
	})
	b.controls[len(b.controls)-1].Chapters = states
	if chosen < 0 && v.mode != listSource && (key.id == v.next || v.next == 0 && d.filter == 0) {
		if verb, _, click := a.detailReadTarget(d, m, entryBar); click != nil {
			b.button(verb, false, click)
		}
	} else {
		b.button(m.DetailRead(), false, func() {
			if loc, ok := a.lineRep(d, key); ok {
				a.openChapter(loc.d, loc.i, entryKey(entryChapter, loc.ch().id))
			}
		})
	}
	st := a.lineState(v, lines[at])
	if !st.downloaded && !a.downloadBusy() {
		b.button(m.DetailDownload(), false, func() {
			if loc, ok := a.lineRep(d, key); ok {
				a.downloadLocs([]chapterLoc{loc})
			}
		})
	}
}

func (a *app) chapterPickTouchBar(b *browseBar, d *detail, v *chapterView, lines []*chapterLine) {
	m := a.messages()
	var picked []*chapterLine
	var visible []byte
	for _, l := range lines {
		visible = append(strconv.AppendInt(visible, int64(l.key.id), 10), '/')
		if d.picked[l.key.id] {
			picked = append(picked, l)
		}
	}
	b.scope(string(visible))
	s := a.scopeOf(v, picked)
	b.scope(fmt.Sprint(s.read, s.unread, s.download, s.bookmark, s.unbookmark))
	b.button(m.DetailExitSelect(), false, func() {
		a.offlineDeleteConfirm = nil
		d.togglePicking()
	})
	all := len(lines) > 0 && len(lines) == len(picked)
	label := m.DetailSelectAll()
	if all {
		label = m.DetailSelectNone()
	}
	b.button(label, false, func() {
		d.picked = map[int]bool{}
		if !all {
			for _, l := range lines {
				d.picked[l.key.id] = true
			}
		}
	})
	if len(picked) == 0 {
		b.button(m.DetailPickSelected(0), false, nil)
		return
	}
	status := m.DetailPickSelected(s.rows)
	if v.mode == listUnified {
		status = m.DetailPickRepresentatives(s.rows)
	}
	b.button(status, false, nil)
	if len(s.read) > 0 {
		b.button(m.DetailMarkRead(), false, func() {
			a.markIDs(d, s.read, true)
			d.togglePicking()
		})
	}
	if len(s.unread) > 0 {
		label := m.DetailMarkUnread()
		if d.unreadArmed(s.unread, a) {
			label = m.DetailConfirmMarkUnread()
		}
		b.button(label, false, func() { a.markUnread(d, s, d.togglePicking) })
	}
	if len(s.download) > 0 && !a.downloadBusy() {
		b.button(m.DetailDownload(), false, func() { a.downloadLocs(a.locsOf(d, s.download)) })
	}
	if !a.bookmarkIDsPending(append(slices.Clone(s.bookmark), s.unbookmark...)) {
		if s.allBookmarked {
			b.button(m.DetailRemoveBookmarks(), true, func() { a.setChapterBookmarks(d, a.locsOf(d, s.unbookmark), false) })
		} else {
			b.button(m.DetailAddBookmarks(), false, func() { a.setChapterBookmarks(d, a.locsOf(d, s.bookmark), true) })
		}
	}
}
