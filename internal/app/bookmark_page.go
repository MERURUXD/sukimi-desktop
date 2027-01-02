package app

import (
	"maps"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Page bookmarks of all works, shown on the History page in place of the reading records. bookmarkGallery loads and
// filters them; this file lays them out.

const entryBookmark = "bm"

const (
	bookmarkRatio    = 0.7  // Width to height of the room for a page.
	bookmarkFill     = 0.06 // A page whose shape is this close to its room fills it.
	bookmarkMinRatio = 0.45 // Taller pages, such as webtoon strips, show their middle.
)

// bookmarkPage is what the History page keeps for its page bookmarks.
type bookmarkPage struct {
	on           bool
	seg          int // 0 by time, 1 by work.
	lines        []feedLine
	place        feedPlace
	built        bookmarkBuild
	zoom         *bookmarkZoom
	away         string        // The page whose picture is enlarged, and so missing from its place.
	pick         *bookmarkPick // While several are being picked.
	pickBtn      ui.Element
	arrangeBtn   ui.Element
	tabBtn       ui.Element
	focusPickBtn bool
	closeUp      time.Time // Until then pages glide to the places of those removed.

	view     latestView // Releases decoded spreads when leaving the history view.
	zoomView latestView // Clears zoom and away.
	zoomPic  latestView // Clears away.
}

type bookmarkBuildKey struct {
	g             *bookmarkGallery
	rev, seg      int
	hide          homeHideKey
	library       int
	loaded, stale bool
}

type bookmarkBuild struct {
	key    bookmarkBuildKey
	groups []bookmarkGroup
}

type bookmarkGroup struct {
	key   string
	month time.Time // Zero for a work and for bookmarks without a date.
	work  string
	items []BookmarkGalleryItem
	open  bool // More of the group may still have to load, so its size is unknown.
}

func (g bookmarkGroup) label(m locales.Messages, now time.Time) string {
	switch {
	case g.work != "":
		return g.work
	case g.month.IsZero():
		return m.GalleryNoDate()
	case g.month.Year() == now.Year():
		return m.HomeMonthHeading(int(g.month.Month()))
	}
	return m.StatsMonthLabel(int(g.month.Month()), g.month.Year())
}

func bookmarkItemKey(k bookmarkmedia.Key) string {
	return strconv.Itoa(k.MangaID) + "." + strconv.Itoa(k.ChapterID) + "." + strconv.Itoa(k.Page)
}

func bookmarkEntry(k bookmarkmedia.Key) string { return entryBookmark + ":" + bookmarkItemKey(k) }

// bookmarkPlace says where a bookmark is, the way the list shows it.
func bookmarkPlace(m locales.Messages, it BookmarkGalleryItem) string {
	return m.DetailBookmarksThumbCaption(it.ChapterName, it.Page+1)
}

func bookmarkLost(it BookmarkGalleryItem) bool { return !it.SourceAvailable || it.ChapterMissing }

func (a *app) bookmarksShown() bool {
	return a.history != nil && a.history.marks.on && a.screen == screenMain && a.section == sectionHistory
}

// bookmarksOpen is bookmarksShown, or that they are what the reader or a work was opened from and leads back to.
func (a *app) bookmarksOpen() bool {
	return a.history != nil && a.history.marks.on && a.section == sectionHistory
}

// arrangeBookmarkSpreads gives pages the room their size asks for. Call it on the way to the bookmarks, not on the way
// back from a page read from there, whose place must not move.
func (a *app) arrangeBookmarkSpreads() {
	g := a.bookmarkGallery
	if g == nil {
		return
	}
	if rooms := a.bookmarkRooms(); !maps.Equal(g.wide, rooms) {
		g.wide = rooms
		g.rev++
	}
}

// bookmarkRooms tells which of the loaded pages want two columns.
func (a *app) bookmarkRooms() map[bookmarkmedia.Key]bool {
	g := a.bookmarkGallery
	out := map[bookmarkmedia.Key]bool{}
	for _, it := range g.raw {
		key := bookmarkKeyOf(it)
		out[key] = g.sizes[key]
		if g.paired[key] && !out[key] {
			_, out[key] = a.bookmarkJoins(key.MangaID, it.WorkID)
		}
	}
	return out
}

// bookmarkPictureLanded follows a thumbnail. Its original has been stored by then, where it can be.
func (a *app) bookmarkPictureLanded(key bookmarkmedia.Key, bmp *ui.Bitmap) {
	if g := a.bookmarkGallery; g != nil {
		if g.sizes == nil {
			g.sizes = map[bookmarkmedia.Key]bool{}
		}
		g.sizes[key] = bitmapRatio(bmp) > 1
	}
	a.recheckBookmarkSpreads(key)
	if h := a.history; h != nil && h.marks.zoom != nil && h.marks.zoom.it.Key == key {
		a.loadBookmarkZoom(h, h.marks.zoom)
	}
}

// openBookmarkPage loads the bookmarks if they are missing or out of date. After a failure only entering the page tries
// again by itself.
func (a *app) openBookmarkPage(entering bool) {
	if _, ok := a.conn.(backend.PageBookmarks); !ok || a.sessionCtx == nil {
		return
	}
	g := a.ensureBookmarkGallery()
	switch g.state {
	case bookmarkGalleryUnloaded:
	case bookmarkGalleryReady, bookmarkGalleryEmpty:
		// A refresh can see a successful removal before its reply starts the glide.
		// Leave the list stale until the last removal finishes and the view checks again.
		if !g.stale || g.removeOps > 0 {
			return
		}
	case bookmarkGalleryFailed:
		if !entering {
			return
		}
	default:
		return
	}
	a.loadBookmarkGallery(g.filter, false)
	if !entering { // On entering, the page is built after this.
		touch()
	}
}

func (a *app) retryBookmarkPage() {
	if g := a.bookmarkGallery; g != nil && g.state == bookmarkGalleryFailed {
		a.loadBookmarkGallery(g.filter, g.errMore && !g.stale)
	}
}

func (a *app) buildBookmarkPage(h *history) bookmarkBuild {
	p, g := &h.marks, a.bookmarkGallery
	if g == nil {
		return bookmarkBuild{}
	}
	key := bookmarkBuildKey{g, g.rev, p.seg, a.homeHideKey(), a.libraryRev, a.libraryLoaded, a.libraryStale}
	if p.built.key == key {
		return p.built
	}
	b := bookmarkBuild{key: key}
	g.groupBy, g.sortBy = groupByNone, sortNewest
	if p.seg == 1 {
		g.groupBy = groupByWork
	}
	view := a.bookmarkGalleryView()
	if p.seg == 1 {
		for _, w := range view.Groups {
			b.groups = append(b.groups, bookmarkGroup{key: w.Key, work: w.Label, items: w.Items, open: view.HasMore})
		}
	} else {
		for _, it := range view.Items {
			var month time.Time
			if !it.CreatedAt.IsZero() {
				at := it.CreatedAt.In(a.now.Location())
				month = time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, at.Location())
			}
			if n := len(b.groups); n == 0 || !b.groups[n-1].month.Equal(month) {
				b.groups = append(b.groups, bookmarkGroup{key: month.Format("2006-01"), month: month})
			}
			last := &b.groups[len(b.groups)-1]
			last.items = append(last.items, it)
		}
		if n := len(b.groups); n > 0 {
			b.groups[n-1].open = view.HasMore
		}
	}
	p.built = b
	return b
}

func (b bookmarkBuild) item(day, i int) (BookmarkGalleryItem, bool) {
	if day < 0 || day >= len(b.groups) || i < 0 || i >= len(b.groups[day].items) {
		return BookmarkGalleryItem{}, false
	}
	return b.groups[day].items[i], true
}

// bookmarkSpan is the number of columns a page takes.
func (a *app) bookmarkSpan(k bookmarkmedia.Key, cols int) int {
	if cols > 1 && a.bookmarkGallery != nil && a.bookmarkGallery.wide[k] {
		return 2
	}
	return 1
}

// bookmarkLayout fills rows of cols columns, in order: a spread that no longer fits starts the next row.
func bookmarkLayout(groups []bookmarkGroup, cols int, span func(bookmarkmedia.Key) int) []feedLine {
	var out []feedLine
	for d, g := range groups {
		out = append(out, feedLine{day: d, from: -1})
		from, used := 0, 0
		for i, it := range g.items {
			n := span(it.Key)
			if used+n > cols {
				out = append(out, feedLine{day: d, from: from, to: i})
				from, used = i, 0
			}
			used += n
		}
		if from < len(g.items) {
			out = append(out, feedLine{day: d, from: from, to: len(g.items)})
		}
	}
	return out
}

func (a *app) bookmarkRows(h *history, cols int) []historyListRow {
	b, p := a.buildBookmarkPage(h), &h.marks
	keys := func(ln feedLine) (out []string) {
		if ln.from < 0 || ln.day >= len(b.groups) {
			return nil
		}
		items := b.groups[ln.day].items
		for _, it := range items[min(ln.from, len(items)):min(ln.to, len(items))] {
			out = append(out, bookmarkItemKey(it.Key))
		}
		return out
	}
	p.place.hold(cols, topLine(&h.list, 1, p.lines, keys))
	p.lines = bookmarkLayout(b.groups, cols, func(k bookmarkmedia.Key) int { return a.bookmarkSpan(k, cols) })
	out := make([]historyListRow, 0, 2+len(p.lines))
	out = append(out, historyListRow{key: "head", kind: 0})
	for _, ln := range p.lines {
		if ln.from < 0 {
			out = append(out, historyListRow{key: "bg" + b.groups[ln.day].key, kind: 4, line: ln, cols: cols})
			continue
		}
		out = append(out, historyListRow{key: "bm" + p.place.key(keys(ln)), kind: 5, line: ln, cols: cols})
	}
	return append(out, historyListRow{key: "foot", kind: 3})
}

// morePageBookmarks is the number of rows while more bookmarks can be fetched, otherwise zero.
func (a *app) morePageBookmarks(h *history) int {
	if g := a.bookmarkGallery; g == nil || !g.hasMore || g.state != bookmarkGalleryReady || g.stale {
		return 0
	}
	return 1 + len(h.marks.lines) + 1
}

// switchesBookmarks reports whether the server can list page bookmarks, so that History has them beside it, even if there
// are none yet.
func (a *app) switchesBookmarks(h *history) bool {
	if h.marks.on {
		return true
	}
	if _, ok := a.conn.(backend.PageBookmarks); !ok {
		return false
	}
	g := a.bookmarkGallery
	return g == nil || g.state != bookmarkGalleryUnsupported
}

func (a *app) showBookmarks(h *history, on bool) {
	if h.marks.on == on {
		return
	}
	if h.marks.on = on; on {
		a.arrangeBookmarkSpreads()
	} else {
		if p := h.marks.pick; p != nil && !p.busy() {
			h.marks.pick = nil
		}
		h.marks.focusPickBtn = false
		a.releaseBookmarkSpreadsIfClosed()
	}
	h.bar.scrollTop(&h.list)
	touch()
}

func historyPageName(m locales.Messages, marks bool) string {
	if marks {
		return m.HistoryTabBookmarks()
	}
	return m.NavHistory()
}

func (a *app) historyPageChoices(m locales.Messages, h *history) []menuChoice {
	var out []menuChoice
	for _, marks := range []bool{false, true} {
		out = append(out, menuChoice{label: historyPageName(m, marks), checkable: true, on: h.marks.on == marks, do: func() { a.showBookmarks(h, marks) }})
	}
	return out
}

// historyHead is the title row, with the tools of the page at its end. Below window buttons at the top right, they take a
// second row.
func (a *app) historyHead(h *history) {
	tools := func(inTitle bool) {
		ui.Show(live(func() bool { return a.capsRoom() <= shelfRight == inTitle }), func() {
			h.bar.run = 0
			if inTitle {
				h.bar.run = shelfTop - edge
			}
			row := ui.Row().Key("history-ctrl").Style(style.Height(ctrlH), style.Grow(1), style.MinWidth(0), style.Gap(stickyGap), style.Align(style.Center))
			h.bar.dock(&h.list, row)
			row.Children(func() { barSides(func() {}, func() { a.historyTools(h) }) })
		})
	}
	ui.Row().Style(style.Gap(16), style.Align(style.Center), style.MinHeight(ctrlH)).Children(func() {
		m := locales.In(ui.Current().Locale())
		able := live(func() bool { return a.switchesBookmarks(h) })
		ui.Show(able, func() { a.historyTitles(h) }, func() {
			pageTitle(m.NavHistory(), "").Style(style.NoShrink(true))
		})
		tools(true)
	})
	tools(false)
}

// historyTitles is the page title when there are two pages: both names, the one that does not show being fainter.
func (a *app) historyTitles(h *history) {
	c := ui.Current()
	m := locales.In(c.Locale())
	sel := ui.NewSignal(b2i(h.marks.on))
	parts := ui.SegmentedBase(sel)
	parts.Group.Label(m.HistoryContents()).Style(style.Gap(18), style.NoShrink(true), style.Align(style.Center)).OnChange(func() {
		a.showBookmarks(h, sel.Peek() == 1)
	})
	ui.Watch(live(func() bool { return h.marks.on }), func(on, _ bool) { sel.Set(b2i(on)) })
	parts.Group.Children(func() {
		for i, name := range []string{m.NavHistory(), m.HistoryTabBookmarks()} {
			seg := parts.Segment().Label(name)
			if i == 1 {
				seg.Ref(&h.marks.tabBtn)
			}
			hov := ui.NewSignal(false)
			seg.OnHover(hov.Set)
			seg.Style(
				style.Radius(8), style.NoShrink(true),
				style.TextColor(func() style.Color {
					if sel.Get() == i || hov.Get() {
						return c.Theme().Text
					}
					return c.Theme().TextMuted
				}),
				ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: kitEaseOut}}),
			)
			seg.Children(func() {
				ui.Text(name).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true))
			})
		}
	})
}

func (a *app) historyTools(h *history) {
	m := locales.In(ui.Current().Locale())
	ui.DynamicOn(live(func() bool { return h.marks.on }), func(marks bool) {
		if marks {
			a.bookmarkPickButton(h)
			a.bookmarkArrange(h)
			return
		}
		in := searchReveal(&h.query, searchRevealOpts{Label: m.HistorySearch()}, nil)
		in.Ref(&h.search)
		h.bar.claimSearch(&h.list, in)
	})
}

func (a *app) bookmarkArrangeChoices(m locales.Messages, h *history) []menuChoice {
	var out []menuChoice
	for i, label := range []string{m.GalleryByTime(), m.GalleryByWork()} {
		out = append(out, menuChoice{label: label, checkable: true, on: h.marks.seg == i, do: func() {
			if h.marks.seg != i {
				h.marks.seg = i
				h.bar.scrollTop(&h.list)
			}
		}})
	}
	return out
}

func bookmarkArrangeLabel(m locales.Messages, h *history) string {
	if h.marks.seg == 1 {
		return m.GalleryByWork()
	}
	return m.GalleryByTime()
}

func (a *app) bookmarkArrange(h *history) {
	c := ui.Current()
	m := locales.In(c.Locale())
	var hov bool
	hovSig := ui.NewSignal(false)
	label := live(func() string { return bookmarkArrangeLabel(m, h) })
	aria := live(func() string { return m.SettingsPickerAria(m.GalleryArrange(), label()) })
	b := ui.ButtonBase().Key("bookmark-arrange").Label(aria).Tooltip(aria).Style(
		style.Height(ctrlH), style.NoShrink(true), style.Padding(0, 10, 0, 14), style.Gap(6), style.Radius(ctrlR), style.Align(style.Center),
	)
	b.Ref(&h.marks.arrangeBtn)
	b.OnHover(func(in bool) { hov = in; hovSig.Set(in) })
	face := func(animated bool) {
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
		if animated {
			animIcon(iconChevronDown, 14, iconAnimOpts{Hovered: hovSig.Get})
			return
		}
		ui.Icon(iconChevronDown).Style(style.Width(14), style.Height(14), style.NoShrink(true))
	}
	glassButton(b, ui.Untrack(c.Theme), false).Children(func() { face(true) })
	glyph := func() {
		ui.Row().Style(style.Width(glyphWidth(b)), style.Height(ctrlH), style.Padding(0, 10, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() { face(false) })
	}
	a.choiceMenuLive("bookmark-arrange", b, style.AnchorTopEnd, m.GalleryArrange(), popSource{glass: true, hovered: &hov, glyph: glyph}, func() []menuChoice {
		return a.bookmarkArrangeChoices(m, h)
	})
}

func (a *app) bookmarkIsland(h *history) {
	m := locales.In(ui.Current().Locale())
	a.islandChoiceButtonLive("bookmark-arrange-bar", m.GalleryArrange(),
		func() string { return bookmarkArrangeLabel(m, h) },
		func() []menuChoice { return a.bookmarkArrangeChoices(m, h) })
	islandBackToTop(func() { h.bar.scrollTop(&h.list) })
}

// bookmarkPageProblem is shown over a list that is still there.
func (a *app) bookmarkPageProblem(m locales.Messages) loadErrKey {
	g := a.bookmarkGallery
	if g == nil || g.state != bookmarkGalleryFailed || g.errMore || len(g.raw) == 0 {
		return loadErrKey{}
	}
	return loadErrKey{true, m.GalleryRefreshFailed(errorDetail(m, g.err))}
}

type bookmarkFoot struct {
	loading, empty bool
	failed         loadErrKey
	picking        bool // Leaves room for the bar.
}

func (a *app) bookmarkFootState(h *history) bookmarkFoot {
	k := a.bookmarkFootLoad(h)
	k.picking = h.marks.pick != nil
	return k
}

func (a *app) bookmarkFootLoad(h *history) bookmarkFoot {
	g := a.bookmarkGallery
	if g == nil {
		return bookmarkFoot{}
	}
	m := locales.In(ui.Current().Locale())
	switch g.state {
	case bookmarkGalleryFailed:
		if g.errMore || len(g.raw) == 0 {
			return bookmarkFoot{failed: loadErrKey{true, m.GalleryLoadFailed(errorDetail(m, g.err))}}
		}
	case bookmarkGalleryUnloaded, bookmarkGalleryLoadingMore:
		return bookmarkFoot{loading: true}
	}
	if len(a.buildBookmarkPage(h).groups) > 0 {
		return bookmarkFoot{}
	}
	if g.state == bookmarkGalleryLoading || g.hasMore || a.homeHidePending() {
		return bookmarkFoot{loading: true}
	}
	return bookmarkFoot{empty: true}
}

func (a *app) bookmarkFootView(k bookmarkFoot) {
	m := locales.In(ui.Current().Locale())
	bottom := float32(64)
	if k.picking {
		bottom = 100
	}
	ui.Column().Style(style.Padding(a.pagePad(32, shelfRight, bottom, 0)), style.Align(style.Center), style.Gap(12)).Children(func() {
		switch {
		case k.loading:
			spinner()
		case k.failed.failed:
			failBlock(k.failed.text, act(a.retryBookmarkPage))
		case k.empty:
			emptyBlock(m.GalleryEmpty(), m.GalleryEmptyHint()).Style(style.Margin(32, 0, 0, 0))
		}
	})
}

func (a *app) bookmarkGroupHead(h *history, ln feedLine, cells glides[string], deal *gridDeal) {
	m := locales.In(ui.Current().Locale())
	type head struct {
		key, label, count string
		cover             *manga // Of a work.
	}
	ui.DynamicOn(live(func() head {
		b := a.buildBookmarkPage(h)
		if ln.day >= len(b.groups) {
			return head{}
		}
		g := b.groups[ln.day]
		hd := head{key: g.key, label: g.label(m, a.now)}
		if g.work != "" {
			hd.cover = a.bookmarkManga(g.items[0])
		}
		if !g.open {
			hd.count = m.GalleryPages(len(g.items))
		}
		return hd
	}), func(hd head) {
		if hd.label == "" {
			return
		}
		ui.Box().Style(style.Padding(a.pagePad(14, shelfRight, 14, 0))).Children(func() {
			row := ui.Row().Style(style.Gap(10), style.Align(style.Center))
			cells.glide(a.bookmarksMoving(h, deal), a.bookmarkMotion(h), "group "+hd.key, row)
			row.Children(func() {
				if hd.cover != nil {
					box := ui.Box().AccessHidden(true).Style(style.Width(27), style.Height(36), style.NoShrink(true), style.Radius(radiusSM), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
					box.Children(func() { a.coverArtLive(box, hd.cover, func() bool { return false }, "") })
				}
				sectionHead(hd.label, hd.count, nil).Style(style.MinWidth(0))
				a.bookmarkGroupPick(h, hd.key, hd.label)
			})
		})
	})
}

// bookmarksMoving reports whether pages glide from where they showed to where they are made anew.
func (a *app) bookmarksMoving(h *history, deal *gridDeal) bool {
	return a.sideMoving() || deal.moving() || a.now.Before(h.marks.closeUp)
}

func (a *app) bookmarkMotion(h *history) ui.Animation {
	if a.now.Before(h.marks.closeUp) {
		return sideFold
	}
	return a.dealMotion()
}

// bookmarkCellKey is what a cell shows, so that it is remade only when that changes.
type bookmarkCellKey struct {
	key          bookmarkmedia.Key
	title, place string
	lost         bool
	span, seg    int
}

func (a *app) bookmarkRow(h *history, ln feedLine, cols int, room func() float32, cells glides[string], deal *gridDeal) {
	m := locales.In(ui.Current().Locale())
	unit := func() float32 { return max((room()-float32(cols-1)*tileGapX)/float32(cols), 1) }
	a.pageRow(room, tileGapX, 22, func() {
		for i := ln.from; i < ln.to; i++ {
			ui.DynamicOn(live(func() bookmarkCellKey {
				it, ok := a.buildBookmarkPage(h).item(ln.day, i)
				if !ok {
					return bookmarkCellKey{}
				}
				return bookmarkCellKey{key: it.Key, title: it.Title, place: bookmarkPlace(m, it), lost: bookmarkLost(it), span: a.bookmarkSpan(it.Key, cols), seg: h.marks.seg}
			}), func(k bookmarkCellKey) {
				if it, ok := a.buildBookmarkPage(h).item(ln.day, i); ok && it.Key == k.key {
					a.bookmarkTile(h, it, i, k.span, unit, cells, deal)
				}
			})
		}
		ui.DynamicOn(live(func() int {
			left, b := cols, a.buildBookmarkPage(h)
			for i := ln.from; i < ln.to; i++ {
				if it, ok := b.item(ln.day, i); ok {
					left -= a.bookmarkSpan(it.Key, cols)
				}
			}
			return left
		}), func(left int) {
			if left > 0 {
				ui.Box().Style(bookmarkCellWidth(left))
			}
		})
	})
}

// bookmarkCellWidth takes span columns and the gaps between them.
func bookmarkCellWidth(span int) style.Attr {
	return style.Of(style.Grow(float32(span)), style.Basis(style.Px(float32(span-1)*tileGapX)), style.MinWidth(0))
}

// bookmarkFit is the size at which a page of the given shape shows in its room.
func bookmarkFit(w, h, ratio float32) (float32, float32) {
	room := w / h
	if ratio <= 0 || absFloat32(ratio/room-1) < bookmarkFill {
		return w, h
	}
	ratio = max(ratio, bookmarkMinRatio)
	if ratio > room {
		return w, w / ratio
	}
	return h * ratio, h
}

func bitmapRatio(b *ui.Bitmap) float32 {
	if b == nil {
		return 0
	}
	w, h := b.Size()
	if w <= 0 || h <= 0 {
		return 0
	}
	return float32(w) / float32(h)
}

// bookmarkItemThumb is the picture of a page in the grid: the spread it belongs to, if that is joined.
func (a *app) bookmarkItemThumb(it BookmarkGalleryItem) (*ui.Bitmap, bool) {
	bmp, loading := a.bookmarkPageThumb(it)
	if bmp == nil || !a.bookmarksOpen() {
		return bmp, loading
	}
	if sp := a.bookmarkSpreadOf(it); sp != nil {
		if sp.bmp != nil {
			return sp.bmp, false
		}
		if !sp.checked {
			return nil, true // Rather than show the page alone and then swap it.
		}
	}
	return bmp, loading
}

func (a *app) bookmarkPageThumb(it BookmarkGalleryItem) (*ui.Bitmap, bool) {
	return a.bookmarkThumbOf(bmThumbJob{
		key: it.Key, workID: it.WorkID, sourceID: it.SourceID, chName: it.ChapterName, chMissing: it.ChapterMissing,
		wide: a.bookmarkGallery != nil && a.bookmarkGallery.wide[it.Key], onlyShown: true,
	})
}

func (a *app) bookmarkManga(it BookmarkGalleryItem) *manga {
	return a.strayFrom(a.mangaRef(it.MangaID, it.Title, it.cover), it.SourceID)
}

func (a *app) bookmarkTile(h *history, it BookmarkGalleryItem, at, span int, unit func() float32, cells glides[string], deal *gridDeal) {
	c := ui.Current()
	m := locales.In(c.Locale())
	id := bookmarkItemKey(it.Key)
	mg := a.bookmarkManga(it)
	a.showBookmarkThumb(it.Key)
	thumb := live(func() bmThumbView {
		bmp, loading := a.bookmarkItemThumb(it)
		return bmThumbView{bmp: bmp, loading: loading, reduceMotion: a.reduceMotion}
	})
	place := bookmarkPlace(m, it)
	label := place
	if bookmarkLost(it) {
		label = joinDot(place, m.GallerySourceUnavailable())
		place = m.GallerySourceUnavailable()
	}
	hov := ui.NewSignal(false)
	picking := live(func() bool { return h.marks.pick != nil })
	picked := live(func() bool { return h.marks.pick != nil && h.marks.pick.on[it.Key] })
	// The key has the place too: as pages close up, one is at two places until its row is through.
	tile := accessibleWorkCard(func() string {
		if picking() {
			return joinNonEmpty(m.LibraryListSeparator(), it.Title, label)
		}
		return m.GalleryItemLabel(it.Title, label)
	}, picked).Key(id+"@"+strconv.Itoa(at)).Style(style.Gap(8), bookmarkCellWidth(span))
	cells.glide(a.bookmarksMoving(h, deal), a.bookmarkMotion(h), id, tile)
	tile.OnHover(hov.Set)
	menu := entryBookmark + id
	a.rowMenu(tile, menu, m.CommonItemActions(it.Title), func() []menuItem {
		if h.marks.pick != nil {
			return nil
		}
		return a.bookmarkMenu(m, it)
	})
	menuOpen := a.rowMenuOpen(menu)
	tile.Children(func() {
		roomH := func() float32 { return unit() / bookmarkRatio }
		size := func() (float32, float32) {
			w := unit()*float32(span) + float32(span-1)*tileGapX
			return bookmarkFit(w, roomH(), bitmapRatio(thumb().bmp))
		}
		var pic ui.Element
		ui.Column().Style(style.Height(func() style.Length { return style.Px(roomH()) }), style.Justify(style.End), style.Align(style.Start)).Children(func() {
			pic = ui.Box().Style(
				style.Width(func() style.Length { w, _ := size(); return style.Px(w) }),
				style.Height(func() style.Length { _, h := size(); return style.Px(h) }),
				style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
				style.Opacity(live(func() float32 {
					switch p := h.marks.pick; {
					case h.marks.away == id:
						return 0
					case p != nil && !p.on[it.Key]:
						return 0.55
					}
					return 1
				})),
				style.When(picked, style.BorderWidth(2), style.BorderColor(style.Palette.Text)),
			)
			seen := ui.Untrack(thumb).bmp != nil
			pic.Children(func() {
				ui.DynamicOn(thumb, func(v bmThumbView) {
					if v.bmp == nil {
						bookmarkBlank(v.loading, m, style.Palette.TextMuted)
						if v.loading {
							a.coverShimmer(pic)
						}
						return
					}
					box := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
						img := ui.Image(v.bmp).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
						a.nsfwImageLive(img, mg, func() bool { return hov.Get() || menuOpen() || tile.FocusWithin() })
					})
					if !seen && !v.reduceMotion {
						fadeIn(box, ui.Animation{Duration: coverFadeIn, Ease: ui.EaseOut})
					}
					seen = true
				})
				ui.Show(picking, func() { pickDotLive(picked, 8) })
			})
		})
		liftCover(pic, func() bool { return !picking() && (hov.Get() || menuOpen()) })
		a.entryAt(bookmarkEntry(it.Key), pic, coverR)
		ui.Column().Style(style.Gap(1)).Children(func() {
			if h.marks.seg == 0 { // By work, the head of the group has the title.
				ui.Text(it.Title).Style(style.SingleLine(true), style.FontSize(fontBody), style.FontWeight(500))
			}
			ui.Text(place).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.FontFeatures("tnum"))
		})
	})
	entry := bookmarkEntry(it.Key)
	a.registerFocusTarget(readerFocusKey(entry), readerFocusGroup(entry), tile)
	a.registerFocusTarget(detailFocusKey(sectionHistory, entry), detailFocusGroup(sectionHistory), tile)
	tile.OnClick(act(func() {
		if h.marks.pick != nil {
			a.pickBookmark(h, it.Key, c.Modifiers()&ui.Shift != 0)
			return
		}
		a.zoomBookmark(h, it)
	}))
}

// bookmarkBlank stands in for a page without a picture.
func bookmarkBlank(loading bool, m locales.Messages, ink style.Color) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(8), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Icon(iconBookmarkOutline).Style(style.Width(22), style.Height(22), style.NoShrink(true), style.TextColor(ink))
		if !loading {
			ui.Text(m.GalleryNoImage()).Style(style.FontSize(fontSmall), style.TextColor(ink), style.TextAlign(style.Center))
		}
	})
}

func (a *app) bookmarkMenu(m locales.Messages, it BookmarkGalleryItem) []menuItem {
	return []menuItem{
		{label: m.GalleryReadHere(), icon: iconPlay, do: func() { a.readBookmark(it) }},
		detailItem(m.UpdatesViewDetails(), func() { a.openDetailFrom(a.bookmarkManga(it), sectionHistory) }),
		{separator: true},
		{label: m.GalleryExportPage(), icon: iconPush, do: func() { a.exportBookmark(it) }},
		// The page's saved picture goes with the bookmark and cannot be brought back.
		a.confirmItem(menuItem{label: m.GalleryRemovePage(it.Page + 1), icon: iconBookmarkOutline, danger: true, do: func() { a.removeBookmark(it) }},
			m.GalleryRemoveConfirm(1), m.GalleryRemoveWithPicture()),
	}
}

func (a *app) removeBookmark(it BookmarkGalleryItem) {
	a.removeBookmarkPages([]bookmarkRemovalTarget{{MangaID: it.MangaID, ChapterID: it.ChapterID, Pages: []int{it.Page}}}, func(res bookmarkRemovalResult) {
		m := a.messages()
		switch {
		case len(res.Failed) > 0:
			a.fail(pageBookmarkError(m, res.Failed[0].Err))
		case len(res.Busy) > 0:
			a.fail(m.DetailBookmarkSyncing())
		default:
			a.done(m.GalleryRemoved(it.Page + 1))
		}
	})
}

// readBookmark opens the reader on the bookmarked page without moving the saved reading place. A chapter that is gone
// leads to the work instead.
func (a *app) readBookmark(it BookmarkGalleryItem) { a.readBookmarkWith(it, nil) }

// readBookmarkWith opens the reader at once if lead is the picture to do so with.
func (a *app) readBookmarkWith(it BookmarkGalleryItem, lead *readerLead) {
	request := 0
	target := timeline.Target{MangaID: it.MangaID, SourceID: it.SourceID, ChapterID: it.ChapterID, Page: it.Page, HasPage: true}
	a.openTimelineVisitWith(target, bookmarkEntry(it.Key), lead, func(loaded bool) {
		if loaded && request == a.readerRequest && a.readerReqCancel == nil && a.bookmarksShown() && !a.libraryWriting {
			a.openDetailFrom(a.bookmarkManga(it), sectionHistory)
		}
	})
	request = a.readerRequest
}
