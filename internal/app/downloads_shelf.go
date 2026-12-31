package app

import (
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Make expanded chapters independent list rows. Opening a long series must
// not mount hundreds of buttons, menus and covers outside the viewport.
func (a *app) downloadPageRows(q *downloads) []downloadListRow {
	a.rebuildDownloadBooks(q)
	out := []downloadListRow{{kind: dlPageHeader}}
	if q.tab == downloadAll {
		queue := q.listRows(q.listCols)
		out = queue[:len(queue)-1]
	}
	st := a.offStore()
	if len(q.books.rows) > 0 || q.tab == downloadRecent && st != nil && !st.DownloadHistoryUnavailable() {
		out = append(out, downloadListRow{kind: dlCollectionHeader})
	}
	finished := a.finishedBookTasks(q)
	for _, b := range q.books.rows {
		out = append(out, downloadListRow{kind: dlBook, book: b, count: len(finished[b.id])})
		if b.open {
			for i := range b.chapters {
				out = append(out, downloadListRow{kind: dlChapter, book: b, index: i})
			}
		}
	}
	return append(out, downloadListRow{kind: dlPageFooter})
}

func (a *app) downloadStorageProblem(m locales.Messages, tab downloadTab) loadErrKey {
	if tab == downloadAll {
		return loadErrKey{}
	}
	if st := a.offStore(); st != nil {
		if tab == downloadRecent && st.DownloadHistoryUnavailable() {
			return loadErrKey{failed: true, text: m.DownloadsHistoryUnavailable()}
		}
		return loadErrKey{}
	}
	switch {
	case a.offlineMoving:
		return loadErrKey{text: m.OfflineMoving()}
	case a.offlineOpenErr != nil:
		return loadErrKey{failed: true, text: m.OfflineStoreOpenFailed(offlineErrorText(m, a.offlineOpenErr))}
	case a.offlineRoot == "":
		return loadErrKey{text: m.OfflineNoStorage()}
	case !a.account.Resolved():
		return loadErrKey{text: m.ErrorAccountUnknown()}
	}
	return loadErrKey{}
}

func (a *app) retryDownloadStorage() {
	st, ctx := a.offStore(), a.sessionCtx
	if st == nil {
		if a.offlineOpenErr != nil && !a.offlineMoving {
			a.reopenOffline(a.account, false)
		}
		return
	}
	a.later(func() func() {
		err := a.downloadJournal.write(ctx, st, nil)
		return func() {
			if a.offStore() != st {
				return
			}
			if err != nil {
				a.fail(a.messages().DownloadsHistoryUnavailable())
			} else {
				a.refreshDownloadCollection(a.downloads)
			}
		}
	})
}

func downloadEmptyTitle(m locales.Messages, tab downloadTab) string {
	switch tab {
	case downloadOffline:
		return m.DownloadsDeviceEmpty()
	case downloadRecent:
		return m.DownloadsNoHistory()
	}
	return m.DownloadsEmptyTitle()
}

func (a *app) downloadFilters(q *downloads, m locales.Messages) {
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Wrap(true)).Children(func() {
		filter := func(tab downloadTab, label string) {
			filterChip(label, live(func() chipState {
				if q.tab == tab {
					return chipOn
				}
				return chipOff
			}), chipOpts{}).OnClick(act(func() {
				q.tab = tab
				q.bar.scrollTop(&q.list)
			}))
		}
		filter(downloadAll, m.DetailDownloaded())
		if !a.embeddedDownloads() {
			filter(downloadOffline, m.DownloadsAvailableOffline())
		}
		filter(downloadRecent, m.DownloadsRecent())
	})
}

func (a *app) downloadCollectionNotice(q *downloads, m locales.Messages) {
	ui.DynamicOn(live(func() loadErrKey {
		c := &q.collection
		if c.err != nil && !q.missing {
			return loadErrKey{true, c.err(m)}
		}
		if n := len(c.unavailable); n > 0 {
			return loadErrKey{true, m.DownloadsUnavailableFiles(n)}
		}
		if c.partial {
			return loadErrKey{text: m.DownloadsPartial()}
		}
		return loadErrKey{}
	}), func(e loadErrKey) {
		if e.failed {
			pageProblem(m.DownloadsShelfProblem(e.text), act(func() { a.refreshDownloadCollection(q) }))
		} else if e.text != "" {
			ui.Text(e.text).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted))
		}
	})
}

func (a *app) clearDownloadHistory() {
	st := a.offStore()
	if st == nil {
		return
	}
	o, ctx := a.off, a.sessionCtx
	// Clear the records of transfers that already committed, including
	// blocked history writes. Never cancel a pending page transfer.
	var completed []*atomic.Bool
	for _, jobs := range [][]offlineJob{o.jobs, o.failed} {
		for _, job := range jobs {
			if job.historyCleared != nil && (job.historyOnly || st.Has(job.chapter)) {
				completed = append(completed, job.historyCleared)
			}
		}
	}
	a.later(func() func() {
		if err := a.downloadJournal.write(ctx, st, func() error {
			if err := st.ClearDownloadHistory(); err != nil {
				return err
			}
			for _, cleared := range completed {
				cleared.Store(true)
			}
			return nil
		}); err != nil {
			return func() { a.fail(a.messages().DownloadsHistoryProblem()) }
		}
		return func() {
			if a.off == o {
				o.dropClearedRecords()
			}
		}
	})
}

func (a *app) downloadBooksHead(q *downloads, m locales.Messages) {
	type summary struct {
		tab         downloadTab
		n, chapters int
	}
	ui.DynamicOn(live(func() summary { return summary{q.tab, len(q.books.rows), q.books.chapters} }), func(v summary) {
		label, count := m.DownloadsTitleCount(v.n), m.DownloadsChapterCount(v.chapters)
		var right func()
		if v.tab == downloadRecent {
			label, count = m.DownloadsRecentCaption(), m.DownloadsHistoryCount(v.n)
			if v.n > 0 {
				right = func() {
					ask := ui.NewSignal(false)
					ui.DynamicOn(ask.Get, func(confirm bool) {
						if !confirm {
							softButton(m.DownloadsHistoryClear()).Key("clear-download-history").Tooltip(m.DownloadsHistoryClearHint()).OnClick(func() { ask.Set(true) })
							return
						}
						quietButton(m.CommonCancel(), sizeSM).Key("clear-download-history-confirm-cancel").OnClick(act(func() { ask.Set(false) }))
						clear := kitButton(m.CommonClear(), kitButtonOpts{Variant: btnDanger, Size: sizeSM}).Key("clear-download-history-confirm")
						onConfirmClick(clear, act(func() {
							ask.Set(false)
							a.clearDownloadHistory()
						}))
					})
				}
			}
		}
		onPage(func() {
			sectionHead(label, count, right).Style(style.Padding(a.pagePad(18, shelfRight+10, 4, 10)))
		})
	})
}

func (a *app) downloadDeviceStatus(q *downloads, m locales.Messages) {
	type status struct {
		active, failed, blocked, paused int
		historyFailed                   bool
		name                            string
	}
	ui.DynamicOn(live(func() status {
		var s status
		if o := a.off; o != nil && q.tab == downloadAll {
			for _, job := range o.failed {
				if job.historyOnly {
					s.historyFailed = true
				} else {
					s.failed++
				}
			}
			if n := len(o.jobs); n > 0 {
				s.name = joinNonEmpty(" · ", o.jobs[0].title, o.jobs[0].name)
				switch {
				case o.full:
					s.blocked = n
					s.historyFailed = s.historyFailed || o.jobs[0].historyOnly
				case o.paused:
					s.paused = n
				default:
					s.active = n
				}
			}
		}
		return s
	}), func(s status) {
		if s == (status{}) {
			return
		}
		o := a.off
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				var note string
				switch {
				case s.blocked > 0:
					note = m.DownloadsDeviceBlocked(s.blocked)
				case s.paused > 0:
					note = m.OfflineSavePaused(s.paused)
				case s.active > 0:
					note = joinNonEmpty(" · ", m.DownloadsDeviceQueue(), m.DownloadsChapterCount(s.active))
				}
				if s.failed > 0 {
					note = joinNonEmpty(" · ", note, m.DownloadsDeviceFailed(s.failed))
				}
				if s.historyFailed {
					note = joinNonEmpty(" · ", note, m.DownloadsHistoryProblem())
				}
				ui.Text(note).Style(style.FontSize(fontBody), style.FontWeight(500))
				if s.name != "" {
					ui.Text(live(func() string {
						if o.total > 0 && o.running {
							return joinNonEmpty(" · ", s.name, m.DownloadsProgressPages(o.done, o.total))
						}
						return s.name
					})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				}
			})
			if s.active == 0 {
				label := m.CommonRetry()
				if s.blocked > 0 {
					label = m.DownloadsDeviceResume()
				}
				softButton(label).Key("retry-device").OnClick(act(func() {
					if a.off != o || o.running {
						return
					}
					o.full = false
					o.enqueue(o.failed)
					if o.paused {
						a.probeOffline(o)
					} else {
						a.pumpOffline()
					}
				}))
				textButton(m.DownloadsDeviceCancel(), kitButtonOpts{}).Key("cancel-device").OnClick(act(func() {
					if a.off == o && !o.running {
						o.clearJobs()
						a.resumeOffline()
					}
				}))
			}
		})
	})
}

func (a *app) downloadRef(e savedEdition) *manga {
	source := e.SourceID
	if source == "" {
		source = a.personalSource(e.Manga)
	}
	ref := a.strayFrom(a.mangaRef(e.Manga, e.Title, e.Cover), source)
	if ref.path == "" && e.Cover != "" && !ref.offlineCover {
		ref.path = e.Cover
	}
	if st := a.offStore(); ref.path == "" && e.device && ref.source != "" && st != nil && st.HasCover(e.Manga) {
		a.startOfflineCoverWorkers(st)
		ref.offlineCover = true
	}
	return ref
}

// A Shiki plugin rename can move the manga to a new source without
// changing its ID. The manifest and a stray made from it can both be old.
func (a *app) downloadCoverSource(q *downloads, e savedEdition) string {
	if m := a.mangaByID(e.Manga); m != nil && m.source != "" {
		return m.source
	}
	if id := a.personalSource(e.Manga); id != "" {
		return id
	}
	if a.changes.Sources {
		return ""
	}
	if d := q.sourceLookup; d != nil {
		if id, asked := d.manga[e.Manga]; asked {
			return id
		}
		if _, listed := d.available[e.SourceID]; listed && a.browse == nil {
			return e.SourceID
		}
	}
	if b := a.browse; b != nil && b.srcState.loaded && !b.srcState.loading && b.extAction == "" {
		match := func(s source) bool { return s.id == e.SourceID }
		if slices.ContainsFunc(b.sources, match) || slices.ContainsFunc(b.unavailable, match) {
			return e.SourceID
		}
	}
	return ""
}

func (a *app) downloadCoverNeedsSource(e savedEdition) bool {
	// A manual mark or release already decides the cover regardless of source.
	_, explicit := a.nsfwMarks().Manga[e.Manga]
	return a.nsfwBlurs() && !(explicit && a.nsfwKnown())
}

func (a *app) savedBookCover(q *downloads, e savedEdition, show func() bool) {
	draw := func(ref *manga) {
		cover := ui.Box().Style(style.Width(38), style.Height(56), style.NoShrink(true), style.Radius(miniR), style.Background(style.Palette.Surface), style.Overflow(style.Clip))
		if ref != nil {
			cover.Children(func() { a.coverArtLive(cover, ref, show, "") })
		}
	}
	if !e.device || e.server || a.kind() != backend.Shiki {
		draw(a.downloadRef(e))
		return
	}
	type state struct {
		source  string
		pending bool
	}
	ui.DynamicOn(live(func() state {
		id := a.downloadCoverSource(q, e)
		return state{id, id == "" && !a.nsfwRevealed && a.downloadCoverNeedsSource(e)}
	}), func(s state) {
		if s.pending {
			draw(nil)
			return
		}
		if s.source == "" {
			draw(a.downloadRef(e))
			return
		}
		current := e
		current.SourceID = s.source
		ref := a.downloadRef(current)
		if ref == a.strays[e.Manga] {
			ref.source = s.source
		}
		draw(ref)
	})
}

// Suwayomi may keep finished tasks in its queue. Restore the group's
// original action on the saved book without deleting its older downloads.
func (a *app) finishedBookTasks(q *downloads) map[int64][]int {
	if q.tab != downloadAll || a.kind() != backend.Suwayomi || !a.admin() || !q.loaded ||
		q.err != nil || q.collection.err != nil || q.serverFilesBlocked() {
		return nil
	}
	var groups map[int64][]int
	for _, d := range q.queue {
		if d.state != backend.DownloadFinished {
			continue
		}
		if file, ok := q.collection.byChapter[d.chapter]; ok && file.Manga == d.manga {
			if groups == nil {
				groups = make(map[int64][]int)
			}
			id := int64(a.downloadWorkID(d.manga))
			groups[id] = append(groups[id], d.chapter)
		}
	}
	return groups
}

func (a *app) finishedBookActions(q *downloads, book int64, e savedEdition) []menuItem {
	m := a.messages()
	items := []menuItem{{label: m.CommonViewDetails(), icon: iconBookOpen, do: func() { a.openDetailFrom(a.downloadRef(e), sectionDownload) }}}
	ids := a.finishedBookTasks(q)[book]
	if len(ids) < 2 {
		return items
	}
	remove := menuItem{
		label: m.DownloadsServerDelete(), hint: m.DownloadsFinishedForBook(len(ids)),
		icon: iconTrash, danger: true, do: func() {
			if a.downloads == q {
				a.runDownload(downloadCommand{kind: downloadDelete, ids: ids, finishedBook: book})
			}
		},
	}
	return append(items, menuItem{separator: true}, a.confirmItem(remove, m.DownloadsConfirmDelete(len(ids)), m.DownloadsGroupServerImpact()))
}

func (a *app) savedBookRow(q *downloads, b *savedBook, group bool, m locales.Messages) {
	e := b.chapters[0].preferred()
	title := b.title
	if q.tab == downloadRecent {
		works := map[int]bool{}
		for _, ch := range b.chapters {
			works[a.downloadWorkID(ch.preferred().Manga)] = true
		}
		if len(works) > 1 {
			title = m.DownloadsBatchWorks(title, len(works))
		}
	}
	hover := ui.NewSignal(false)
	key := "saved-book-" + strconv.FormatInt(b.id, 10)
	expanded := live(func() bool { return b.open })
	note := m.DownloadsChapterCount(len(b.chapters))
	if q.tab == downloadRecent && b.last > 0 {
		note = joinNonEmpty(" · ", note, ago(m, time.Unix(b.last, 0), time.Now()))
	}
	hint := a.downloadBookHint(q, b, m)
	label := joinNonEmpty(" · ", title, note, hint)
	if group {
		label = joinNonEmpty(" · ", m.DownloadsGroupAccessible(title, len(b.chapters)), hint)
	}
	row := ui.Row().Style(style.Padding(a.pagePad(1, shelfRight, 1, 0)), style.MinWidth(0))
	row.OnHover(hover.Set)
	row.Children(func() {
		trigger := ui.ButtonBase().Key(key).Role(ui.RoleDisclosure).Label(label).Expanded(expanded).Style(
			style.Height(72), style.Padding(0, 12, 0, 8), style.Radius(rowR), style.Gap(14), style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Start))
		menuOpen := a.rowMenuOpen(key)
		show := func() bool { return hover.Get() || row.FocusWithin() || menuOpen() }
		trigger.Style(style.Background(func() style.Color {
			if show() {
				return rowHover
			}
			return style.Transparent
		}))
		trigger.Children(func() {
			a.savedBookCover(q, e, show)
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
				ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.FontFeatures("tnum"))
			})
			if hint != "" {
				ui.Text(hint).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			}
			ui.Icon(iconChevronDown).Style(style.Width(15), style.Height(15), style.NoShrink(true), style.Rotate(func() float32 {
				if expanded() {
					return 180
				}
				return 0
			}))
		})
		trigger.OnClick(act(func() { b.open = !b.open }))
		if group {
			actions := m.CommonItemActions(title)
			items := func() []menuItem { return a.finishedBookActions(q, b.id, e) }
			a.rowMenu(trigger, key, actions, items)
			more := a.downloadMoreButton("more-"+key, show, func(more ui.Element) { a.openMenuBelow(more, key, actions, items()) })
			a.rowMenuKeys(more, trigger, key, actions, items)
		}
	})
}

func (q *downloads) unverifiedRemoval(e savedEdition) bool {
	c := &q.collection
	return !e.server && !e.device && (q.serverFilesBlocked() || c.err != nil || c.partial || c.byChapter == nil || c.unavailable[e.Chapter] != 0)
}

func (a *app) downloadBookHint(q *downloads, b *savedBook, m locales.Messages) string {
	switch {
	case b.removed > 0:
		if slices.ContainsFunc(b.chapters, func(ch savedChapter) bool { return q.unverifiedRemoval(ch.preferred()) }) {
			return m.DownloadsUnverified()
		}
		if b.removed == len(b.chapters) {
			return m.DownloadsRemoved()
		}
		return m.DownloadsRecentRemoved(b.removed)
	case a.embeddedDownloads() || q.tab == downloadOffline:
		return ""
	case b.device == 0:
		return m.DownloadsNeedsServer()
	case b.device == len(b.chapters):
		return m.DownloadsAvailableOffline()
	default:
		return m.DownloadsDeviceCount(b.device)
	}
}

func (a *app) savedChapterRow(q *downloads, b *savedBook, index int, m locales.Messages) {
	ch := b.chapters[index]
	e := ch.preferred()
	key := "saved-chapter-" + strconv.FormatInt(b.id, 10) + "-" + strconv.Itoa(e.Chapter)
	hover := ui.NewSignal(false)
	menuOpen := a.rowMenuOpen(key)
	note := m.DetailDownloaded()
	switch {
	case q.unverifiedRemoval(e):
		note = m.DownloadsUnverified()
	case !e.server && !e.device:
		note = m.DownloadsRemoved()
	case !a.embeddedDownloads() && e.device:
		note = m.DownloadsAvailableOffline()
	case !a.embeddedDownloads():
		note = m.DownloadsNeedsServer()
	}
	if len(ch.versions) > 1 {
		note = joinNonEmpty(" · ", m.DownloadsVersions(len(ch.versions)), note)
	}
	items := func() []menuItem { return a.savedChapterActions(q, b, ch) }
	ui.Row().Style(style.Padding(a.pagePad(0, shelfRight, 0, 0))).Children(func() {
		readable := e.server || e.device
		row := ui.Row().Key(key).Role(ui.RoleListItem)
		if readable {
			row.Focusable().Label(m.DownloadsItemAccessible(e.Title, e.Name, note))
		} else {
			// Keep the completion visible without offering a menu or a tab stop.
			row.Label(m.HomeDownloadRowLabel(e.Title, e.Name, note))
		}
		show := func() bool { return readable && (hover.Get() || row.FocusWithin() || menuOpen()) }
		row.Style(style.Height(40), style.Grow(1), style.MinWidth(0), style.Padding(0, 8, 0, 60), style.Gap(10), style.Align(style.Center), style.Radius(rowR),
			style.Background(func() style.Color {
				if show() {
					return rowHover
				}
				return style.Transparent
			}))
		row.OnHover(hover.Set)
		row.Children(func() {
			title := e.Name
			if q.tab == downloadRecent && e.Title != b.title {
				title = joinNonEmpty(" · ", e.Title, title)
			}
			ui.Text(title).Style(style.Grow(1), style.MinWidth(0), style.FontSize(fontBody), style.SingleLine(true))
			ui.Text(note).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			if readable {
				a.downloadMoreButton("more-"+key, show, func(more ui.Element) { a.openMenuBelow(more, key, m.CommonItemActions(e.Name), items()) })
			}
		})
		if readable {
			a.rowMenu(row, key, m.CommonItemActions(e.Name), items)
			row.OnClick(act(func() { a.readSavedEdition(q, e) }))
			a.entryAt(entryKey(entryDownload, e.Chapter), row, rowR)
		}
	})
}
