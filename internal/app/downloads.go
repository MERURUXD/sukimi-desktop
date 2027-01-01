package app

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type download struct {
	taskID         string
	chapter, manga int
	title, cover   string
	source         string // Source ID also supplies source-wide NSFW status for titles outside the library.
	name           string
	pages          int
	progress       float64
	state          backend.DownloadState
	tries          int
}

type downloads struct {
	collection downloadCollection
	books      downloadBooks
	tab        downloadTab
	queue      []download // One immutable snapshot per successful poll.
	index      downloadQueueIndex
	running    bool
	full       bool // The server has hit its download storage cap; queued chapters will not start.
	missing    bool // The server finds none of its downloaded files and holds the queue.
	forgetAsk  bool // The user is asked to confirm that they are gone.
	loaded     bool
	loading    bool
	polling    bool
	slow       bool
	pollID     int
	err        catalogError
	list       legacyListState
	listCols   int
	bar        pageBar
	opening    int
	revision   int
	command    *downloadCommand
	failed     *downloadCommand
	actionErr  catalogError
	notice     actionMessage
	toastKey   string                      // Replace the current command toast only when its displayed state changes.
	open       map[dlCell]*ui.Signal[bool] // Expansion state per work cell.

	sourceLookup *downloadSourceLookup
	sourceRev    int

	// Cache Home's hide decision per manga. Polls replace the queue, but only library data, NSFW flags, or the hide setting can change this decision.
	homeHide    map[int]bool
	homeHideKey homeHideKey
}

// Failures are listed per chapter for individual retries. The queue (active and waiting) and recent completions are grouped by manga.
var downloadSections = [...]backend.DownloadState{backend.DownloadFailed, backend.DownloadQueued, backend.DownloadFinished}

func downloadSectionOf(s backend.DownloadState) backend.DownloadState {
	if s == backend.DownloadDownloading {
		return backend.DownloadQueued
	}
	return s
}

// A dlCell represents one failed chapter or all chapters for one manga ID in either other section.
type dlCell struct {
	section backend.DownloadState
	manga   int
	chapter int // Set only in the failed section.
}

const (
	dlColsMax  = 2
	dlCellMin  = 560 // Fits a cover, title, progress, and actions: one column at the default width, two starting at 2K and 125% scaling.
	dlTitleMax = 320 // Cap the title width so extra space goes to progress rather than leaving a wide gap.
	dlStatusW  = 200 // Minimum progress column width.
	dlActionsW = 72
	dlSubH     = 36
)

func dlColsFor(w float32) int {
	return min(dlColsMax, max(1, int((w+feedGapX)/(dlCellMin+feedGapX))))
}

// dlLook gives each section its row height and cover size, with the queue largest and recent completions smallest.
type dlLook struct{ h, coverW, coverH float32 }

func dlLookOf(section backend.DownloadState) dlLook {
	switch section {
	case backend.DownloadFailed:
		return dlLook{64, 32, 48}
	case backend.DownloadFinished:
		return dlLook{52, 24, 36}
	}
	return dlLook{76, 44, 66}
}

type downloadRowKind uint8

const (
	dlPageHeader downloadRowKind = iota
	dlQueueSection
	dlQueueCells
	dlPageFooter
	dlCollectionHeader
	dlBook
	dlChapter
)

type downloadListRow struct {
	kind  downloadRowKind
	book  *savedBook
	index int
	state backend.DownloadState
	count int
	cols  int
	cells [dlColsMax]dlCell
}

// downloadRowKey separates row kinds. A section header uses its state; a cell row uses its first cell.
type downloadRowKey struct {
	kind    downloadRowKind
	state   backend.DownloadState
	cell    dlCell
	book    int64
	chapter int
}

func (r downloadListRow) key() downloadRowKey {
	switch r.kind {
	case dlQueueSection:
		return downloadRowKey{kind: r.kind, state: r.state}
	case dlQueueCells:
		return downloadRowKey{kind: r.kind, cell: r.cells[0]}
	case dlBook:
		return downloadRowKey{kind: r.kind, book: r.book.id}
	case dlChapter:
		return downloadRowKey{kind: r.kind, book: r.book.id, chapter: r.book.chapters[r.index].preferred().Chapter}
	}
	return downloadRowKey{kind: r.kind}
}

// downloadsIdlePoll is used when the window is away or hidden and the menu-bar panel is closed, or off the Downloads page when the queue is known to be idle. Tests can shorten it.
var (
	downloadsPoll     = 2 * time.Second
	downloadsIdlePoll = 30 * time.Second
)

func (a *app) openDownloads() *downloads {
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	if q := a.downloads; !q.polling && !q.loading && q.command == nil && q.err == nil {
		a.loadDownloads()
	}
	a.quickenDownloads()
	return a.downloads
}

// downloadsSlow always backs off when the window is away or nothing of it shows, and the menu-bar UI is closed. Otherwise it only backs off
// off the Downloads page when the queue is known to be idle; Home and Updates still get live progress for active queues.
func (a *app) downloadsSlow(q *downloads) bool {
	if (a.windowAway || a.windowHidden) && !a.mbOpen {
		return true
	}
	return a.section != sectionDownload && q.loaded && q.err == nil && q.pending() == 0
}

// quickenDownloads invalidates a pending idle poll when returning to the window or opening Downloads
// if the slow interval no longer applies, so fresh progress need not wait for downloadsIdlePoll.
func (a *app) quickenDownloads() {
	if q := a.downloads; q != nil && q.polling && q.slow && !q.loading && q.command == nil && !a.downloadsSlow(q) {
		a.loadDownloads()
	}
}

// Invalidate both scheduled polls and snapshots already being fetched.
func (q *downloads) invalidateQueue() int {
	q.revision++
	q.pollID++
	q.polling = false
	return q.revision
}

// A confirmed enqueue supersedes even an idle queue. An in-flight refresh
// will pick up the invalidation when it finishes.
func (a *app) downloadsQueued() {
	if q := a.downloads; q != nil {
		q.invalidateQueue()
		a.loadDownloads()
	}
}

func (a *app) loadDownloads() {
	q := a.downloads
	if q == nil || q.loading || q.command != nil {
		return
	}
	q.loading, q.polling, q.slow = true, true, false
	q.pollID++
	s, ctx := a.conn, a.sessionCtx
	revision := q.revision
	a.later(func() func() {
		r, err := s.DownloadQueue(ctx)
		return func() {
			q.loading = false
			a.finishQueueRefresh(q, revision, r, err)
		}
	})
}

func (a *app) finishQueueRefresh(q *downloads, revision int, r backend.DownloadQueue, err error) {
	if revision != q.revision {
		if !q.polling {
			a.loadDownloads()
		}
		return
	}
	if err != nil {
		q.err = detailOf(err)
	} else {
		a.applyDownloads(q, r)
	}
	a.scheduleDownloads(q)
}

// Keep polling at the interval set by downloadsSlow. Ignore pending callbacks from an old session, queue or poll generation.
// Changing pages does not stop polling; Home and Updates still need fresh download status after the user leaves Downloads.
func (a *app) scheduleDownloads(q *downloads) {
	q.pollID++
	q.polling = true
	q.slow = a.downloadsSlow(q)
	wait := downloadsPoll
	if q.slow {
		wait = downloadsIdlePoll
	}
	gen, pollID := a.gen, q.pollID
	time.AfterFunc(wait, func() {
		a.post(func() {
			if gen == a.gen && q == a.downloads && pollID == q.pollID {
				q.polling = false
				a.loadDownloads()
			}
		})
	})
}

func (a *app) applyDownloads(q *downloads, r backend.DownloadQueue) {
	reconnected := q.err != nil
	first := !q.loaded
	q.err, q.loaded = nil, true
	wasMissing := q.missing
	q.running, q.full, q.missing = r.Running && !r.FilesMissing, r.Full, r.FilesMissing
	if wasMissing != q.missing {
		if !q.missing {
			q.collection.checkVolume = true
			q.revision++ // Discard an inventory that started before recovery.
		} else {
			a.shelfDownloadsChanged(shelfServerChange)
		}
		a.libraryRev++
	} else if first && !q.serverFilesBlocked() {
		a.shelfVolumeKnown()
	}
	q.forgetAsk = q.forgetAsk && q.missing
	was := make(map[int]bool, len(q.queue)-q.counts()[backend.DownloadFinished])
	for _, d := range q.queue {
		if d.state != backend.DownloadFinished {
			was[d.chapter] = true
			q.collection.observe(downloadBook{d.manga, d.title, d.cover, d.source})
		}
	}
	q.queue = make([]download, len(r.Items))
	q.index = downloadQueueIndex{of: q.queue}
	for i, n := range r.Items {
		if n.State != backend.DownloadFinished {
			delete(was, n.Chapter)
		}
		q.queue[i] = download{
			taskID: n.TaskID, chapter: n.Chapter, manga: n.Manga, title: n.Title, cover: n.Cover, source: n.SourceID,
			name: n.Name, pages: n.Pages, progress: n.Progress, state: n.State, tries: n.Tries,
		}
	}
	q.pruneOpen()
	// An unfinished item completed or left the queue. Refetch Updates for the server's authoritative downloaded flags.
	if len(was) > 0 {
		a.updatesDownloadsChanged()
	}
	// Opening Downloads during sign-in can consume the scheduled inventory
	// before the first queue arrives. Recheck outstanding receipts once,
	// coalescing with any scan still in flight.
	if first && !q.collection.again {
		st := a.offStore()
		q.collection.again = st != nil && st.HasPendingDownloads()
	}
	if len(was) > 0 || wasMissing != q.missing || q.collection.again ||
		reconnected ||
		((a.section == sectionDownload || q.collection.err != nil) && !q.collection.loading && time.Since(q.collection.checked) >= downloadsIdlePoll) {
		a.refreshDownloadCollection(q)
	}
}

// Some servers leave finished tasks in their queue. Once the file is in
// the collection, keep the raw queue for commands but show the chapter once.
func (q *downloads) inQueueList(d download) bool {
	if d.state != backend.DownloadFinished {
		return true
	}
	_, saved := q.collection.byChapter[d.chapter]
	return !saved && !q.serverFilesBlocked() && q.collection.unavailable[d.chapter] == 0
}

// Row bindings, Updates and the sidebar can read the same poll many times.
// Build the chapter and list indexes only on screens that need them.
type downloadQueueIndex struct {
	of       []download
	counts   map[backend.DownloadState]int
	chapters map[int]*download
	list     *downloadQueueList
}

func (q *downloads) queueIndex() *downloadQueueIndex {
	ix := &q.index
	if len(ix.of) != len(q.queue) || len(q.queue) > 0 && &ix.of[0] != &q.queue[0] {
		*ix = downloadQueueIndex{of: q.queue}
	}
	return ix
}

func (q *downloads) byChapter(id int) *download {
	if len(q.queue) == 0 {
		return nil
	}
	ix := q.queueIndex()
	if ix.chapters == nil {
		ix.chapters = make(map[int]*download, len(q.queue))
		// Match the first task in server order even if an ID occurs twice.
		for i := len(q.queue) - 1; i >= 0; i-- {
			ix.chapters[q.queue[i].chapter] = &q.queue[i]
		}
	}
	return ix.chapters[id]
}

func (q *downloads) counts() map[backend.DownloadState]int {
	ix := q.queueIndex()
	if ix.counts == nil {
		ix.counts = map[backend.DownloadState]int{}
		for i := range q.queue {
			ix.counts[q.queue[i].state]++
		}
	}
	return ix.counts
}

type queueGroup struct {
	ids     []int
	current *download
}

// The inventory can hide completed tasks independently of a queue poll.
// Keep these groups separate from the raw queue used by commands and Home.
type downloadQueueList struct {
	version int
	blocked bool
	counts  map[backend.DownloadState]int
	cells   [len(downloadSections)][]dlCell
	lookup  map[dlCell]int
	groups  []queueGroup // Group zero is the empty result for a missing or filtered cell.
}

func (q *downloads) queueList() *downloadQueueList {
	ix := q.queueIndex()
	blocked := q.serverFilesBlocked()
	if l := ix.list; l != nil && l.version == q.collection.version && l.blocked == blocked {
		return l
	}
	l := &downloadQueueList{
		version: q.collection.version, blocked: blocked,
		counts: make(map[backend.DownloadState]int), lookup: make(map[dlCell]int),
	}
	var owner, ids []int
	for i := range q.queue {
		d := &q.queue[i]
		if !q.inQueueList(*d) {
			continue
		}
		l.counts[d.state]++
		k := dlCell{section: downloadSectionOf(d.state), manga: d.manga}
		if k.section == backend.DownloadFailed {
			k.chapter = d.chapter
		}
		j := l.lookup[k]
		if j == 0 {
			// The first occurrence determines a cell's position in its section.
			if section := slices.Index(downloadSections[:], k.section); section >= 0 {
				l.cells[section] = append(l.cells[section], k)
			}
			j = len(l.lookup) + 1
			l.lookup[k] = j
			if j == 1 {
				owner = make([]int, len(q.queue))
				ids = make([]int, len(q.queue)+1)
			}
		}
		owner[i] = j
		ids[j]++
	}
	// Use the ID buffer for group sizes first. Give each group exactly
	// its own capacity before filling the slices in server order.
	l.groups = make([]queueGroup, len(l.lookup)+1)
	start := 0
	for j := 1; j < len(l.groups); j++ {
		end := start + ids[j]
		l.groups[j].ids = ids[start:start:end]
		start = end
	}
	for i, j := range owner {
		if j == 0 {
			continue
		}
		d, g := &q.queue[i], &l.groups[j]
		g.ids = append(g.ids, d.chapter)
		if g.current == nil || g.current.state != backend.DownloadDownloading && d.state == backend.DownloadDownloading {
			g.current = d
		}
	}
	ix.list = l
	return l
}

func (q *downloads) listedCounts() map[backend.DownloadState]int { return q.queueList().counts }

func (q *downloads) group(k dlCell) queueGroup {
	l := q.queueList()
	return l.groups[l.lookup[k]]
}

func (q *downloads) chapters(k dlCell) []int { return q.group(k).ids }

// listRows lays out section cells in cols columns, with section headers and page bookends.
func (q *downloads) listRows(cols int) []downloadListRow {
	l := q.queueList()
	out := []downloadListRow{{kind: dlPageHeader}}
	for i, s := range downloadSections {
		cs := l.cells[i]
		if len(cs) == 0 {
			continue
		}
		count := l.counts[s]
		if s == backend.DownloadQueued {
			count += l.counts[backend.DownloadDownloading]
		}
		out = append(out, downloadListRow{kind: dlQueueSection, state: s, count: count, cols: cols})
		for j := 0; j < len(cs); j += cols {
			r := downloadListRow{kind: dlQueueCells, state: s, cols: cols}
			copy(r.cells[:], cs[j:min(j+cols, len(cs))])
			out = append(out, r)
		}
	}
	return append(out, downloadListRow{kind: dlPageFooter})
}

func (q *downloads) openOf(k dlCell) *ui.Signal[bool] {
	if q.open == nil {
		q.open = map[dlCell]*ui.Signal[bool]{}
	}
	if s := q.open[k]; s != nil {
		return s
	}
	s := ui.NewSignal(false)
	q.open[k] = s
	return s
}

// pruneOpen removes expanded-state signals for cells no longer present in q.queue.
func (q *downloads) pruneOpen() {
	if len(q.open) == 0 {
		return
	}
	if len(q.queue) == 0 {
		clear(q.open)
		return
	}
	valid := make(map[dlCell]struct{}, len(q.open))
	for _, d := range q.queue {
		k := dlCell{section: downloadSectionOf(d.state), manga: d.manga}
		if k.section == backend.DownloadFailed {
			k.chapter = d.chapter
		}
		if slices.Contains(downloadSections[:], k.section) {
			valid[k] = struct{}{}
		}
	}
	for k := range q.open {
		if _, ok := valid[k]; !ok {
			delete(q.open, k)
		}
	}
}

func (q *downloads) pending() int {
	n := q.counts()
	return n[backend.DownloadDownloading] + n[backend.DownloadQueued]
}

// canToggle reports whether pausing or resuming would affect anything. Failed chapters wait for a retry, not for the queue to resume,
// and a queue held for missing files resumes from the notice about them.
func (q *downloads) canToggle() bool {
	return q.command == nil && q.loaded && !q.missing && q.pending() > 0
}

func (a *app) downloadsView() {
	q := a.openDownloads()
	if !q.collection.loading {
		a.refreshDownloadCollection(q)
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	scroll := q.list.state()
	box := ui.Box().Style(style.Grow(1))
	boxSize, winSize := box.Size(), c.Size()
	// Subscribe only to the column count so a width change that keeps the same count does not rebuild rows.
	room := a.listRoom(boxSize, winSize)
	deal := a.newGridDeal(c)
	cols := ui.NewMemo(func() int { return dlColsFor(room()) })
	rowW := a.rowRoom(room, dlColsFor)
	cells := glides[dlCell]{}
	rowsMemo := ui.NewMemoFunc(func() []downloadListRow {
		contentEpoch.Get()
		q.listCols = cols.Get()
		deal.deal(q.listCols)
		return a.downloadPageRows(q)
	}, slices.Equal)
	a.watchDownloadSources(q, rowsMemo.Get)

	box.Children(func() {
		list := ui.List(rowsMemo.Get, downloadListRow.key, func(r downloadListRow, slot ui.ListRow) {
			// Each item exposes its own name and actions. Announcing the
			// layout slot too would add a second focus target for the chapter.
			slot.Element().Role(ui.RoleNone)
			switch r.kind {
			case dlPageHeader:
				ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, 0, 0)), style.Gap(14)).Children(func() {
					pageTitle(m.DownloadsTitle(), "")
					a.downloadToolbar(q, m)
					ui.DynamicOn(live(func() loadErrKey {
						if q.err == nil || !q.loaded || q.loading {
							return loadErrKey{}
						}
						return loadErrKey{true, q.err(locales.In(c.Locale()))}
					}), func(e loadErrKey) {
						if e.failed {
							pageProblem(locales.In(c.Locale()).DownloadsQueueLoadFailed(e.text), act(a.loadDownloads))
						}
					})
					ui.DynamicOn(live(func() missingFilesKey {
						if !q.loaded || !q.missing {
							return missingFilesKey{}
						}
						return missingFilesKey{shown: true, ask: q.forgetAsk, busy: q.command != nil, admin: a.canForgetMissing()}
					}), func(k missingFilesKey) {
						if k.shown {
							a.missingFilesNotice(q, k)
						}
					})
					a.downloadDeviceStatus(q, m)
					a.downloadCollectionNotice(q, m)
				})
			case dlCollectionHeader:
				a.downloadBooksHead(q, m)
			case dlBook:
				a.savedBookRow(q, r.book, r.count > 1, m)
			case dlChapter:
				a.savedChapterRow(q, r.book, r.index, m)
			case dlPageFooter:
				type footState struct {
					kind   uint8 // 0=none, 1=spinner, 2=message, 3=queue failure, 4=storage failure
					failed loadErrKey
				}
				ui.Column().Style(style.Padding(a.pagePad(32, shelfRight, 64, 0)), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.DynamicOn(live(func() footState {
						if problem := a.downloadStorageProblem(m, q.tab); problem.text != "" {
							if problem.failed {
								return footState{kind: 4, failed: problem}
							}
							return footState{kind: 2, failed: problem}
						}
						if q.tab != downloadAll && a.offStore() == nil {
							return footState{kind: 1}
						}
						switch {
						case !q.loaded && q.loading:
							return footState{kind: 1}
						case q.err != nil && !q.loaded:
							return footState{kind: 3, failed: loadErrKey{true, q.err(locales.In(c.Locale()))}}
						case !q.loaded:
							return footState{kind: 1}
						case len(q.books.rows) > 0:
							return footState{}
						case (q.collection.byChapter == nil || q.collection.awaitingVolume()) && q.collection.loading:
							return footState{kind: 1}
						case q.collection.err == nil && !q.missing && (q.tab != downloadAll || len(q.listedCounts()) == 0):
							return footState{kind: 2, failed: loadErrKey{text: downloadEmptyTitle(m, q.tab)}}
						}
						return footState{}
					}), func(s footState) {
						switch s.kind {
						case 1:
							spinner()
						case 2:
							emptyBlock(s.failed.text, "").Style(style.Margin(64, 0, 0, 0))
						case 3:
							failBlockCentered(locales.In(c.Locale()).DownloadsQueueLoadFailed(s.failed.text), act(a.loadDownloads))
						case 4:
							failBlockCentered(s.failed.text, act(a.retryDownloadStorage))
						}
					})
				})
			case dlQueueSection:
				cells.addDealt(a, deal, dlCell{section: r.state}, a.downloadSectionHead(q, r))
			case dlQueueCells:
				// Align cell tops so expanding one work leaves its neighbors alone. Pad the last row to keep equal column widths.
				a.pageRow(rowW, feedGapX, 2, func() {
					for _, k := range r.cells[:r.cols] {
						cell := ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
						if k != (dlCell{}) {
							cells.addDealt(a, deal, k, cell)
							cell.Key(k).Children(func() { a.downloadCell(q, k) })
						}
					}
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		q.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
	})
}

type missingFilesKey struct{ shown, ask, busy, admin bool }

func (a *app) canForgetMissing() bool {
	_, ok := a.conn.(backend.MissingDownloads)
	return ok && a.admin()
}

// missingFilesNotice says that the server holds the queue because it finds none of its downloaded files, and lets an admin
// confirm that they are gone. Everyone can have the server look again.
func (a *app) missingFilesNotice(q *downloads, k missingFilesKey) {
	c := ui.Current()
	m := locales.In(c.Locale())
	title, hint := m.DownloadsMissingTitle(), m.DownloadsMissingHint()
	color := errText(ui.Untrack(c.Theme))
	switch {
	case k.ask:
		title, hint, color = m.DownloadsMissingConfirmTitle(), m.DownloadsMissingConfirmHint(), style.Palette.Text
	case !k.admin:
		hint = m.DownloadsMissingHintUser()
	}
	ui.Column().Key("downloads-missing").Style(style.Padding(14, 16), style.Gap(12), style.Radius(rowR), style.Background(style.Palette.Surface)).Children(func() {
		// The text wraps: a confirmation must show everything it will do.
		ui.Column().Style(style.Gap(4)).Children(func() {
			ui.Text(title).Role(ui.RoleAlert).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(color))
			ui.Text(hint).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted))
		})
		ui.Row().Style(style.Gap(8)).Children(func() {
			if k.ask {
				softButton(m.CommonCancel()).Disabled(k.busy).OnClick(act(func() { q.forgetAsk = false }))
				onConfirmClick(kitButton(m.DownloadsMissingConfirm(), kitButtonOpts{Variant: btnDanger, Size: sizeSM, Disabled: k.busy}).Key("downloads-missing-confirm"),
					act(func() { a.runDownload(downloadCommand{kind: downloadForget}) }))
				return
			}
			softButton(m.DownloadsMissingRecheck()).Key("downloads-missing-recheck").Disabled(k.busy).
				OnClick(act(func() { a.runDownload(downloadCommand{kind: downloadRecheck}) }))
			if k.admin {
				softButton(m.DownloadsMissingForget()).Key("downloads-missing-forget").Disabled(k.busy).
					OnClick(act(func() { q.forgetAsk = true }))
			}
		})
	})
}

func (a *app) downloadSectionHead(q *downloads, r downloadListRow) (head ui.Element) {
	m := locales.In(ui.Current().Locale())
	var right func()
	switch {
	case r.state == backend.DownloadFailed && r.count > 1:
		right = func() {
			softButton(m.DownloadsRetryAllFailed()).Key("downloads-retry-failed").OnClick(act(func() {
				if ids := q.ids(backend.DownloadFailed); len(ids) > 0 {
					a.runDownload(downloadCommand{kind: downloadRetry, ids: ids})
				}
			}))
		}
	case r.state == backend.DownloadFinished:
		right = func() {
			softButton(m.DownloadsViewDownloaded()).Key("downloads-view-downloaded").OnClick(act(a.showDownloadedLibrary))
		}
	}
	onPage(func() {
		head = sectionHead(downloadGroupLabel(m, r.state), m.DownloadsChapterCount(r.count), right).
			Style(style.Padding(a.pagePad(22, shelfRight+10, 4, 10)))
	})
	return head
}

func downloadGroupLabel(m locales.Messages, state backend.DownloadState) string {
	switch state {
	case backend.DownloadFailed:
		return m.DownloadsGroupFailed()
	case backend.DownloadQueued:
		return m.DownloadsGroupQueue()
	case backend.DownloadFinished:
		return m.DownloadsGroupFinished()
	}
	return ""
}

// downloadCell shows a single chapter directly and makes a multi-chapter work cell expandable.
func (a *app) downloadCell(q *downloads, k dlCell) {
	ui.DynamicOn(live(func() int {
		if ids := q.chapters(k); len(ids) == 1 {
			return ids[0]
		}
		return 0
	}), func(single int) {
		if single != 0 {
			a.downloadRowView(q, single, dlLookOf(k.section), false)
			return
		}
		a.downloadGroupView(q, k)
	})
}

func (a *app) downloadGroupView(q *downloads, k dlCell) {
	g := ui.NewMemoFunc(live(func() queueGroup { return q.group(k) }), func(a, b queueGroup) bool {
		return a.current == b.current && slices.Equal(a.ids, b.ids)
	})
	ids := ui.NewMemoFunc(func() []int { return g.Get().ids }, slices.Equal)
	first := ui.Untrack(ids.Get)
	if len(first) == 0 {
		return
	}
	d0 := q.byChapter(first[0])
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	look := dlLookOf(k.section)
	ref := a.strayFrom(a.mangaRef(d0.manga, d0.title, d0.cover), d0.source)
	title := d0.title
	key := "dlg-" + string(k.section) + "-" + strconv.Itoa(k.manga)
	count := func() int { return len(ids.Get()) }
	open := q.openOf(k)
	hov := ui.NewSignal(false)
	menuOpen := a.rowMenuOpen(key)
	items := func() []menuItem { return a.downloadGroupItems(q, k, ref, ids.Get()) }
	cur := func() *download { return g.Get().current }
	var moreBtn ui.Element
	_, parts := accessibleCollapsibleHead(open, live(func() string {
		label := m.DownloadsGroupAccessible(title, count())
		if q.pausedState(k.section) {
			return joinNonEmpty(" · ", label, m.DownloadsStatusPaused())
		}
		return label
	}), collapsibleHeadSpec{
		rowStyle: func(row ui.Element) {
			row.OnHover(hov.Set)
			row.Style(
				style.Radius(rowR),
				style.Background(func() style.Color {
					if hov.Get() || row.FocusWithin() || menuOpen() {
						return rowHover
					}
					return style.Transparent
				}),
			)
		},
		triggerStyle: func(trigger ui.Element) {
			trigger.Key(key).Style(
				style.Height(look.h), style.Padding(0, 8), style.Gap(14), style.Radius(rowR), style.Align(style.Center), style.Justify(style.Start),
			)
			a.rowMenu(trigger, key, m.CommonItemActions(title), items)
		},
		triggerBody: func(row ui.Element) {
			show := func() bool { return hov.Get() || row.FocusWithin() || menuOpen() }
			cover := ui.Box().Style(style.Width(look.coverW), style.Height(look.coverH), style.NoShrink(true), style.Radius(miniR), style.Background(style.Palette.Surface), style.Overflow(style.Clip))
			cover.Children(func() { a.coverArtLive(cover, ref, show, "") })
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MaxWidth(dlTitleMax), style.Gap(3)).Children(func() {
				ui.Text(title).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
				ui.Text(func() string { return m.DownloadsChapterCount(count()) }).
					Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
			})
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(dlStatusW), style.Gap(7)).Children(func() {
				if k.section != backend.DownloadQueued {
					return
				}
				ui.Show(live(func() bool { return !open.Get() }), func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(live(func() string {
							if d := cur(); d != nil {
								return d.name
							}
							return ""
						})).Style(style.FontSize(fontSmall), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
						ui.Text(live(func() string {
							if d := cur(); d != nil {
								return q.note(d, m)
							}
							return ""
						})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
					})
					ui.Show(live(func() bool {
						d := cur()
						return d != nil && d.state == backend.DownloadDownloading
					}), func() {
						dlBar(q, t, live(func() float64 {
							if d := cur(); d != nil {
								return d.progress
							}
							return 0
						}))
					})
				})
			})
			ui.Row().Style(style.Width(dlActionsW), style.NoShrink(true), style.Gap(4), style.Align(style.Center), style.Justify(style.End)).Children(func() {
				// Reserve the exact 32x32 slot for the sibling more-actions button rendered in overlay.
				ui.Box().Style(style.Width(32), style.Height(32), style.NoShrink(true))
				animIcon(iconChevronDown, 18, iconAnimOpts{
					Hovered: hov.Get, Active: open.Get, Color: style.Palette.TextMuted,
				}).Style(
					style.Width(18), style.Height(18), style.NoShrink(true),
					style.Rotate(func() float32 {
						if open.Get() {
							return 180
						}
						return 0
					}),
				)
			})
		},
		overlay: func(row ui.Element) {
			show := func() bool { return hov.Get() || row.FocusWithin() || menuOpen() }
			ui.Box().Style(style.Position(style.Absolute), style.Right(8+18+4), style.Top((look.h-32)/2)).Children(func() {
				moreBtn = a.downloadMoreButton("downloads-more-"+key, show, func(more ui.Element) {
					a.openMenuBelow(more, "downloads-more-"+key, m.CommonItemActions(title), items())
				})
			})
		},
	})
	a.rowMenuKeys(moreBtn, parts.Trigger, key, m.CommonItemActions(title), items)
	parts.Panel(func(panel ui.Element) {
		panel.Role(ui.RoleList).Style(
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut}}),
			style.Enter(style.Collapse(true)),
			style.Exit(style.Collapse(true)),
		)
		ui.For(ids.Get, func(id int) int { return id }, func(id int) { a.downloadRowView(q, id, look, true) })
		ui.Box().Style(style.Height(6))
	})
}

// downloadGroupItems operates on this cell's manga. Queue cells offer move-to-front and removal; completed cells offer deletion.
func (a *app) downloadGroupItems(q *downloads, k dlCell, ref *manga, ids []int) []menuItem {
	m := a.messages()
	detail := menuItem{label: m.CommonViewDetails(), icon: iconBookOpen, do: func() { a.openDetailFrom(ref, sectionDownload) }}
	if k.section == backend.DownloadFinished {
		items := []menuItem{detail}
		if a.admin() {
			items = append(items, menuItem{separator: true},
				a.downloadBulkItem(m.DownloadsDeleteChapters(len(ids)), m.DownloadsConfirmDelete(len(ids)), downloadCommand{kind: downloadDelete, ids: ids}))
		}
		return items
	}
	var queued []int
	for _, id := range ids {
		if d := q.byChapter(id); d != nil && d.state == backend.DownloadQueued {
			queued = append(queued, id)
		}
	}
	var items []menuItem
	if len(queued) > 0 {
		items = append(items, menuItem{label: m.DownloadsMoveAllToTop(), icon: iconArrowUp, do: func() { a.runDownload(downloadCommand{kind: downloadTop, ids: queued}) }})
	}
	return append(items, detail, menuItem{separator: true},
		menuItem{label: m.DownloadsRemoveAllFromQueue(), icon: iconTrash, danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: ids}) }})
}

func dlBar(q *downloads, t *ui.Theme, progress func() float64) {
	fill := live(func() style.Color {
		if !q.running {
			return style.Palette.TextMuted
		}
		return style.Palette.Text
	})
	ui.Box().Style(style.Width(style.Fill), style.Height(3), style.Radius(1.5), style.Overflow(style.Clip), style.Background(trackColor(t))).Children(func() {
		ui.Box().Style(style.Height(3), style.Background(fill), style.Width(func() style.Length {
			return style.Percent(100 * float32(min(max(progress(), 0), 1)))
		}))
	})
}

// downloadMoreButton keeps the trailing slot for DownloadsMoreActions reserved. Show its icon while hovered, focused, or its menu is open.
func (a *app) downloadMoreButton(key string, show func() bool, open func(more ui.Element)) ui.Element {
	m := locales.In(ui.Current().Locale())
	hov := ui.NewSignal(false)
	more := ui.ButtonBase().Key(key).Label(m.DownloadsMoreActions()).Tooltip(m.DownloadsMoreActions()).Style(
		style.Width(32), style.Height(32), style.Radius(16), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center),
		style.Background(func() style.Color {
			if hov.Get() {
				return style.RGBA(128, 128, 128, 0.2)
			}
			return style.Transparent
		}),
	)
	more.OnHover(hov.Set)
	more.Children(func() {
		ui.Show(show, func() {
			animIcon(iconMore, 16, iconAnimOpts{Hovered: hov.Get})
		})
	})
	more.OnClick(act(func() { open(more) }))
	return more
}

func downloadStateLabel(m locales.Messages, state backend.DownloadState) string {
	switch state {
	case backend.DownloadFailed:
		return m.DownloadsStateFailed()
	case backend.DownloadDownloading:
		return m.DownloadsStateDownloading()
	case backend.DownloadQueued:
		return m.DownloadsStateQueued()
	case backend.DownloadFinished:
		return m.DownloadsStateFinished()
	}
	return ""
}

// A paused downloader may requeue its active chapter. A missing volume
// holds the whole queue, even if the old storage limit is also reported.
func (q *downloads) pausedState(state backend.DownloadState) bool {
	return !q.running && (!q.full || q.missing) && downloadSectionOf(state) == backend.DownloadQueued
}

func (q *downloads) note(d *download, m locales.Messages) string {
	pages := func(k int) string {
		if d.pages == 0 {
			return m.DownloadsProgressPercent(int(d.progress * 100))
		}
		return m.DownloadsProgressPages(k, d.pages)
	}
	switch d.state {
	case backend.DownloadFailed:
		if d.tries > 0 {
			return m.DownloadsFailedAfterRetries(d.tries)
		}
		return m.DownloadsFailed()
	case backend.DownloadFinished:
		if d.pages > 0 {
			return m.DownloadsFinishedPages(d.pages)
		}
		return m.DownloadsFinished()
	case backend.DownloadDownloading:
		s := pages(int(d.progress * float64(d.pages)))
		if !q.running {
			s = m.DownloadsPausedProgress(s)
		}
		return s
	}
	if q.pausedState(d.state) {
		return m.DownloadsStatusPaused()
	}
	return m.DownloadsQueuedNote()
}

// downloadRowView displays one chapter. An expanded subrow omits the cover and work title and aligns its chapter title with the work title.
func (a *app) downloadRowView(q *downloads, chapter int, look dlLook, sub bool) {
	d := q.byChapter(chapter)
	if d == nil {
		return
	}
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ref := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
	key := "dl" + strconv.Itoa(chapter)
	hov := ui.NewSignal(false)
	menuOpen := ui.NewMemo(a.rowMenuOpen(key))
	h := look.h
	if sub {
		h = dlSubH
	}
	row := accessibleListItem(live(func() string {
		current := q.byChapter(chapter)
		if current == nil {
			return ""
		}
		state := downloadStateLabel(m, current.state)
		if q.pausedState(current.state) {
			state = m.DownloadsStatusPaused()
		}
		return m.DownloadsItemAccessible(current.title, current.name, state)
	})).Key(key)
	row.Style(
		style.Height(h), style.Padding(0, 8), style.Gap(14), style.Radius(rowR), style.Align(style.Center),
		style.Background(func() style.Color {
			if hov.Get() || row.FocusWithin() || menuOpen.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	cur := func() *download { return q.byChapter(chapter) }
	items := func() []menuItem {
		d := cur()
		if d == nil {
			return nil
		}
		detail := menuItem{label: m.CommonViewDetails(), icon: iconBookOpen, do: func() { a.openDetailFrom(ref, sectionDownload) }}
		switch d.state {
		case backend.DownloadFinished:
			items := []menuItem{{label: m.DownloadsStartReading(), icon: iconPlay, do: func() { a.readDownload(q, d) }}, detail}
			if !a.admin() {
				return items
			}
			return append(items, menuItem{separator: true},
				menuItem{label: m.DownloadsDeleteChapter(), icon: iconTrash, danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadDelete, ids: []int{chapter}}) }})
		case backend.DownloadFailed:
			return []menuItem{{label: m.CommonRetry(), icon: iconRefresh, do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{chapter}}) }}, detail, {separator: true},
				{label: m.DownloadsRemoveFromQueue(), icon: iconTrash, danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{chapter}}) }}}
		case backend.DownloadDownloading:
			return []menuItem{detail, {separator: true}, {label: m.DownloadsCancelDownload(), icon: iconClose, danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{chapter}}) }}}
		}
		return []menuItem{{label: m.DownloadsMoveToTop(), icon: iconArrowUp, do: func() { a.runDownload(downloadCommand{kind: downloadTop, ids: []int{chapter}}) }}, detail, {separator: true},
			{label: m.DownloadsRemoveFromQueue(), icon: iconTrash, danger: true, do: func() { a.runDownload(downloadCommand{kind: downloadRemove, ids: []int{chapter}}) }}}
	}
	a.rowMenu(row, key, m.CommonItemActions(d.title+" "+d.name), items)
	show := func() bool { return hov.Get() || row.FocusWithin() || menuOpen.Get() }
	row.Children(func() {
		if sub {
			ui.Box().Style(style.Width(look.coverW), style.NoShrink(true))
		} else {
			cover := ui.Box().Style(style.Width(look.coverW), style.Height(look.coverH), style.NoShrink(true), style.Radius(miniR), style.Background(style.Palette.Surface), style.Overflow(style.Clip))
			cover.Children(func() { a.coverArtLive(cover, ref, show, "") })
		}
		nameText := live(func() string {
			d := cur()
			if d == nil {
				return ""
			}
			if q.opening == chapter {
				return m.DownloadsOpening()
			}
			return d.name
		})
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MaxWidth(dlTitleMax), style.Gap(3)).Children(func() {
			if !sub {
				ui.Text(d.title).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true))
				return
			}
			ui.Text(nameText).Style(style.FontSize(fontBody), style.SingleLine(true))
		})
		statusCol := ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(dlStatusW), style.Gap(7))
		if sub {
			statusCol.Style(style.Align(style.End))
		}
		statusCol.Children(func() {
			fg := style.Palette.TextMuted
			if d.state == backend.DownloadFailed {
				fg = errText(t)
			}
			noteText := live(func() string {
				if x := cur(); x != nil {
					return q.note(x, m)
				}
				return ""
			})
			if !sub {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(nameText).Style(style.FontSize(fontSmall), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
					ui.Text(noteText).Style(style.FontSize(fontSmall), style.TextColor(fg), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
				})
			} else {
				ui.Text(noteText).Style(style.FontSize(fontSmall), style.TextColor(fg), style.FontFeatures("tnum"), style.SingleLine(true))
			}
			ui.Show(live(func() bool {
				x := cur()
				return x != nil && x.state == backend.DownloadDownloading
			}), func() {
				dlBar(q, t, live(func() float64 {
					if x := cur(); x != nil {
						return x.progress
					}
					return 0
				}))
			})
		})
		ui.Row().Style(style.Width(dlActionsW), style.NoShrink(true), style.Justify(style.End)).Children(func() {
			if d.state == backend.DownloadFailed {
				btnKey := "downloads-retry-" + strconv.Itoa(chapter)
				label := m.DownloadsRetryChapter(d.name)
				onPage(func() {
					b := glassButton(ui.ButtonBase().Key(btnKey).Label(label).Disabled(live(func() bool { return q.command != nil })).Style(style.Height(30), style.Padding(0, 14), style.Radius(15)), t, false).
						Children(func() { ui.Text(m.CommonRetry()).Style(style.FontSize(fontBody)) })
					onPageRow(b, t, show)
					b.OnClick(act(func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{chapter}}) }))
				})
				return
			}
			btnKey := "downloads-more-" + strconv.Itoa(chapter)
			a.downloadMoreButton(btnKey, show, func(more ui.Element) {
				a.openMenuBelow(more, btnKey, m.CommonItemActions(d.title+" "+d.name), items())
			})
		})
	})
	if d.state == backend.DownloadFailed {
		row.OnShortcut(0, ui.KeyEnter, act(func() {
			if x := cur(); x != nil && x.state == backend.DownloadFailed {
				a.runDownload(downloadCommand{kind: downloadRetry, ids: []int{chapter}})
			}
		}))
	}
	a.entryAt(entryKey(entryDownload, chapter), row, rowR)
	if d.state == backend.DownloadFinished {
		row.OnClick(act(func() {
			if x := cur(); x != nil && x.state == backend.DownloadFinished {
				a.readDownload(q, x)
			}
		}))
	}
}

func (a *app) readDownload(q *downloads, d *download) {
	// A finished queue item can appear before its inventory row. Open it
	// through the same path, including any local copy and pending page turns.
	a.readSavedEdition(q, savedEdition{
		CompletedDownload: backend.CompletedDownload{Manga: d.manga, Chapter: d.chapter, Title: d.title, Cover: d.cover, SourceID: d.source},
		server:            true, device: a.offlineHas(d.chapter),
	})
}

func (a *app) downloadsBar() {
	q := a.downloads
	if q == nil {
		return
	}
	a.floatIslandLive("downloads-island", live(func() bool { return q.bar.stuck(&q.list) }), func() { a.downloadsIsland(q) })
}

func (a *app) downloadsIsland(q *downloads) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Row().Style(style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true), style.Background(live(func() style.Color {
			n := q.counts()
			if q.running && n[backend.DownloadDownloading] > 0 {
				return t.Success
			}
			return glassMuted()
		})))
		ui.Text(m.DownloadsTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
	})
	ui.Show(live(q.showQueueControls), func() { a.downloadsToggleButton(q, barBtn) })
	const key = "dlmore-island"
	hov := ui.NewSignal(false)
	var moreHov bool
	open := live(func() bool { cm := a.menus[key]; return cm != nil && cm.open })
	more := ui.ButtonBase().Key("island-more").Label(m.DownloadsMore()).Tooltip(m.DownloadsMore()).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2), style.Align(style.Center), style.Justify(style.Center),
		style.Background(func() style.Color {
			switch {
			case open():
				return navSelected(t)
			case hov.Get():
				return rowHover
			}
			return style.Transparent
		}),
	)
	more.OnHover(func(in bool) { moreHov = in; hov.Set(in) })
	more.Children(func() { barGlyph(iconMore, 15, iconAnimOpts{Hovered: hov.Get, Active: open}) })
	src := popSource{hovered: &moreHov, glyph: func() { ui.Icon(iconMore).Style(style.Width(15), style.Height(15)) }}
	a.actionMenu(key, more, style.AnchorTopEnd, m.DownloadsQueueActions(), src, func() []menuItem { return a.downloadsMoreItems(q, m) })
	islandBackToTop(func() { q.bar.scrollTop(&q.list) })
}

func (a *app) downloadsStatus(q *downloads) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Row().Style(style.MinWidth(0), style.Height(ctrlH), style.Gap(8), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true), style.Background(live(func() style.Color {
			n := q.counts()
			if q.running && n[backend.DownloadDownloading] > 0 {
				return t.Success
			}
			return style.Palette.TextMuted
		})))
		ui.Text(live(func() string {
			if !q.loaded {
				return ""
			}
			n := q.counts()
			var parts []string
			waiting := n[backend.DownloadQueued]
			if k := n[backend.DownloadDownloading]; q.pausedState(backend.DownloadQueued) && waiting+k > 0 {
				parts = append(parts, m.DownloadsPausedRemaining(waiting+k))
				waiting = 0
			} else if !q.running {
				waiting += k
			} else if k > 0 {
				parts = append(parts, m.DownloadsStatusDownloading(k))
			}
			if k := waiting; k > 0 {
				parts = append(parts, m.DownloadsStatusQueued(k))
				if q.full && !q.missing {
					parts = append(parts, m.DownloadsStatusFull())
				}
			}
			if k := n[backend.DownloadFailed]; k > 0 {
				parts = append(parts, m.DownloadsStatusFailed(k))
			}
			if len(parts) == 0 {
				parts = []string{m.DownloadsQueueEmpty()}
			}
			return strings.Join(parts, " · ")
		})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	})
}

func (a *app) downloadsToggleButton(q *downloads, h float32) {
	c := ui.Current()
	m := locales.In(c.Locale())
	label := live(func() string {
		if !q.running {
			return m.DownloadsResumeAll()
		}
		return m.DownloadsPauseAll()
	})
	main := ui.ButtonBase().Key("toggle").Label(label).Disabled(live(func() bool { return !q.canToggle() })).Style(style.Height(h), style.Padding(0, 14), style.Radius(h/2), style.NoShrink(true)).
		Children(func() {
			ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
		})
	solidFace(main, style.Palette.Accent, h/2)
	main.OnClick(act(func() {
		kind := downloadStart
		if q.running {
			kind = downloadStop
		}
		a.runDownload(downloadCommand{kind: kind})
	}))
}

// downloadBulkItem is a menu item for a command that drops many chapters at once.
// The first choice switches the label in place without closing the menu; a second choice runs it.
func (a *app) downloadBulkItem(label, confirm string, cmd downloadCommand) menuItem {
	return a.confirmItem(menuItem{label: label, icon: iconTrash, danger: true, do: func() { a.runDownload(cmd) }}, confirm, "")
}

// downloadsMoreItems puts the destructive actions last: the menu opens over its button, with the first item under the pointer.
func (a *app) downloadsMoreItems(q *downloads, m locales.Messages) []menuItem {
	var items, danger []menuItem
	if ids := q.ids(backend.DownloadFailed); len(ids) > 0 {
		items = append(items, menuItem{label: m.DownloadsRetryAllFailed(), icon: iconRefresh, do: func() { a.runDownload(downloadCommand{kind: downloadRetry, ids: ids}) }})
	}
	items = append(items, menuItem{label: m.DownloadsViewDownloaded(), icon: iconLibrary, do: a.showDownloadedLibrary})
	if ids := q.ids(backend.DownloadQueued); len(ids) > 0 {
		danger = append(danger, a.downloadBulkItem(m.DownloadsClearQueued(len(ids)), m.DownloadsConfirmRemove(len(ids)), downloadCommand{kind: downloadRemove, ids: ids}))
	}
	if ids := q.ids(backend.DownloadFinished); len(ids) > 0 && a.admin() {
		danger = append(danger, a.downloadBulkItem(m.DownloadsDeleteFinished(), m.DownloadsConfirmDelete(len(ids)), downloadCommand{kind: downloadDelete, ids: ids}))
	}
	if len(danger) > 0 {
		items = append(append(items, menuItem{separator: true}), danger...)
	}
	return items
}

// The transfer controls describe the queue, never the readable collection.
func (q *downloads) showQueueControls() bool {
	return q.loaded && (q.missing || len(q.queue) > q.counts()[backend.DownloadFinished])
}

func (a *app) downloadToolbar(q *downloads, m locales.Messages) {
	ctrl := ui.Column().Key("downloads-ctrl").Style(style.Gap(10))
	q.bar.dock(&q.list, ctrl)
	ctrl.Children(func() {
		// Keep the menu anchor and focus stable when a poll completes the last task.
		ui.Row().Style(style.MinHeight(ctrlH), style.Align(style.Center), style.Gap(8)).Children(func() {
			onPage(func() {
				a.downloadFilters(q, m)
				a.downloadsMoreButton(q)
			})
		})
		ui.Show(live(q.showQueueControls), func() {
			ui.Row().Style(style.Height(ctrlH), style.Gap(stickyGap), style.Align(style.Center)).Children(func() {
				barSides(func() { a.downloadsStatus(q) }, func() { a.downloadsToggleButton(q, ctrlH) })
			})
		})
	})
}

func (a *app) downloadsMoreButton(q *downloads) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	var hov bool
	moreHov := ui.NewSignal(false)
	more := glassButton(ui.ButtonBase().Key("downloads-more").Label(m.DownloadsMore()).Tooltip(m.DownloadsMore()).Style(
		style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
	), t, false)
	more.OnHover(func(in bool) { hov = in; moreHov.Set(in) })
	more.Children(func() { animIcon(iconMore, 15, iconAnimOpts{Hovered: moreHov.Get}) })
	src := popSource{glass: true, hovered: &hov, glyph: func() { ui.Icon(iconMore).Style(style.Width(15), style.Height(15)) }}
	a.actionMenu("dlmore", more, style.AnchorTopEnd, m.DownloadsQueueActions(), src, func() []menuItem { return a.downloadsMoreItems(q, m) })
}
