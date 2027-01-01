package app

import (
	"context"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo/ui"
)

func (a *app) readSavedEdition(q *downloads, e savedEdition) {
	if a.downloads != q || q.opening != 0 {
		return
	}
	if st := a.offStore(); e.device && st != nil && st.Has(e.Chapter) {
		owner := st.MangaOf(e.Chapter)
		if d := a.storedDetail(&manga{id: owner}); d != nil {
			if i := d.indexOf(e.Chapter); i >= 0 && d.chapters[i].pages > 0 {
				// Only the manifest lookup uses the old ID. Reader metadata,
				// progress verification and the live listing use the current one.
				d.m = a.downloadRef(e)
				a.openReaderAt(d, i, entryKey(entryDownload, e.Chapter), readerStart{alone: true, device: true})
				return
			}
		}
	}
	if e.server && !q.serverFilesBlocked() {
		// Acknowledging a turn can prune the last manifest while the
		// server listing is in flight. Keep its position for this open.
		id, from := e.Chapter, entryKey(entryDownload, e.Chapter)
		pending := a.downloadProgress(e.Manga, id)
		q.opening = id
		a.detailForReadingWith(a.downloadRef(e), id, from, readingLookup{download: true}, func() { q.opening = 0 }, func(d *detail) {
			q.opening = 0
			mergeDownloadProgress(d, pending)
			mergeDownloadProgress(d, a.downloadProgress(e.Manga, id))
			a.openChapterAlone(d, d.indexOf(id), from)
		})
	}
}

type downloadListingResult struct {
	detail  backend.MangaDetail
	listing offlineListing
}

// Read the server's stored listing, never the source. Keep the local
// manifest usable if the title has gone away or the request stalls.
func downloadListing(ctx context.Context, conn backend.Conn, manga int, st *offline.Store) <-chan downloadListingResult {
	result := make(chan downloadListingResult, 1)
	go func() {
		defer close(result)
		listing := beginOfflineListing(st)
		if r, err := backend.DownloadDetail(ctx, conn, manga); err == nil {
			result <- downloadListingResult{detail: r, listing: listing}
		}
	}()
	return result
}

// Reconcile only before the reader takes ownership. A later callback must
// never move someone who has already turned a page.
func (a *app) resumeDownload(d *detail, id int, remote downloadListingResult, since uint64) {
	st := a.offStore()
	if st == nil {
		return
	}
	savedSince := a.progressChanges.mangas[d.m.id].revision > since
	if slices.ContainsFunc(remote.detail.Chapters, func(c backend.Chapter) bool { return c.ID == id }) {
		d.fill(remote.detail)
		if !savedSince {
			// Keep the confirmed position for the next offline open. Never
			// promote a speculative page turn into the stored listing.
			a.offlineSeen(d, remote.listing)
		}
	}
	// A save can finish while the listing is in flight, leaving neither
	// a queued write nor a pending progress entry when it returns.
	if savedSince {
		if local := a.storedDetail(&manga{id: st.MangaOf(id)}); local != nil {
			c := (step{local, id}).chapter()
			mergeDownloadProgress(d, []offline.Progress{{Chapter: id, Page: c.lastPage, Read: c.read, At: c.lastReadAt}})
		}
	}
	mergeDownloadProgress(d, a.downloadProgress(d.m.id, id))
}

func (a *app) downloadProgress(manga, chapter int) []offline.Progress {
	var pending []offline.Progress
	if st := a.offStore(); st != nil {
		byManga := st.PendingByManga()
		pending = byManga[manga]
		// After a merge only this chapter is known to have followed the new owner.
		if owner := st.MangaOf(chapter); owner != manga {
			for _, p := range byManga[owner] {
				if p.Chapter == chapter {
					pending = append(pending, p)
					break
				}
			}
		}
	}
	for _, w := range a.outstandingProgress() {
		if w.Manga == manga || w.Manga == 0 || w.Chapter == chapter {
			pending = append(pending, offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: w.At})
		}
	}
	return pending
}

func mergeDownloadProgress(d *detail, pending []offline.Progress) {
	for _, p := range pending {
		i := d.indexOf(p.Chapter)
		if i < 0 {
			continue
		}
		c := &d.chapters[i]
		if _, ok := replay(p, c.read, c.lastPage); ok {
			c.lastPage, c.read, c.lastReadAt = p.Page, p.Read, p.At
		}
	}
}

func (a *app) savedChapterActions(q *downloads, b *savedBook, ch savedChapter) []menuItem {
	batch := int64(0)
	if q.tab == downloadRecent {
		batch = b.id
	}
	if len(ch.versions) == 1 {
		return a.editionActions(q, ch.versions[0], batch)
	}
	var items []menuItem
	for _, e := range ch.versions {
		label := joinNonEmpty(" · ", a.sourceLabel(a.downloadSourceID(e)), e.Scanlator, e.Name)
		items = append(items, menuItem{label: label, sub: a.editionActions(q, e, batch)})
	}
	return items
}

func (a *app) canKeepDownloads() bool {
	q := a.downloads
	return q != nil && !q.serverFilesBlocked() && q.collection.err == nil && !q.collection.partial && a.conn != nil && a.conn.Kind() == backend.Shiki
}

// If a logical chapter is already retained, no other edition needs to
// change. Prefer the last edition read in progress, then the first file.
func (a *app) automaticDownload(versions []chapterLoc) int {
	if !a.canKeepDownloads() {
		return 0
	}
	var best *chapter
	for _, v := range versions {
		ch := v.ch()
		if file, ok := a.downloads.collection.byChapter[ch.id]; ok {
			if file.Retained {
				return 0
			}
			if best == nil || ch.inProgress() && (!best.inProgress() || ch.lastReadAt > best.lastReadAt) {
				best = ch
			}
		}
	}
	if best == nil {
		return 0
	}
	return best.id
}

type downloadSourceLookup struct {
	loading   bool
	available map[string]bool
	manga     map[int]string // Empty while pending or if the book is hidden.
}

// The queue outlives its view. Keep source queries scoped to this page,
// account role and store, and discard replies from an older directory.
func (a *app) watchDownloadSources(q *downloads, rows func() []downloadListRow) {
	if a.kind() != backend.Shiki {
		return
	}
	type scope struct {
		store          *offline.Store
		revision       int
		admin, blocked bool
	}
	ui.Watch(live(func() scope {
		return scope{a.offStore(), q.sourceRev, a.admin(), a.changes.Sources || a.outage || q.serverFilesBlocked() || q.collection.err != nil}
	}), func(s, _ scope) {
		if s.blocked || s.store == nil {
			return
		}
		ctx, cancel := context.WithCancel(a.sessionCtx)
		d := &downloadSourceLookup{manga: map[int]string{}}
		q.sourceLookup = d
		ui.OnCleanup(func() {
			cancel()
			if q.sourceLookup == d {
				q.sourceLookup = nil
			}
		})
		// A collapsed book already shows its cover. Chapter actions still
		// need a directory only when their book is open.
		ui.Watch(live(a.nsfwBlurs), func(bool, bool) {
			ui.WatchFunc(rows, func(list, _ []downloadListRow) {
				a.prepareDownloadSources(ctx, q, list)
			}, nil)
		})
	})
}

// Ask only the connected server. Never open Browse, refresh extensions or
// contact a manga source to classify a cover or check a download action.
func (a *app) prepareDownloadSources(ctx context.Context, q *downloads, rows []downloadListRow) {
	d := q.sourceLookup
	var missing []int
	request := func(id int) {
		if _, known := d.manga[id]; !known {
			missing = append(missing, id)
			d.manga[id] = ""
		}
	}
	needed := false
	st := a.offStore()
	for _, row := range rows {
		if row.kind == dlBook {
			e := row.book.chapters[0].preferred()
			if e.device && !e.server && a.downloadCoverSource(q, e) == "" && a.downloadCoverNeedsSource(e) {
				m := a.strays[e.Manga]
				if st != nil && st.HasCover(e.Manga) || m != nil && (m.image != nil || m.path != "") {
					request(e.Manga)
				}
			}
			continue
		}
		if row.kind != dlChapter {
			continue
		}
		for _, e := range row.book.chapters[row.index].versions {
			if !a.downloadCandidate(q, e) {
				continue
			}
			needed = true
			if a.downloadSourceID(e) == "" {
				request(e.Manga)
			}
		}
	}
	load := needed && a.browse == nil && d.available == nil && !d.loading
	if !load && len(missing) == 0 {
		return
	}
	if load {
		d.loading = true
	}
	conn := a.conn
	a.later(func() func() {
		var available map[string]bool
		if load {
			if sources, err := conn.Sources(ctx); err == nil {
				available = make(map[string]bool, len(sources))
				for _, s := range sources {
					available[s.ID] = !s.Local && !s.Unavailable
				}
			}
		}
		var sums []backend.Manga
		var err error
		if len(missing) > 0 && ctx.Err() == nil {
			sums, err = conn.MangaSummaries(ctx, missing)
		}
		return func() {
			if ctx.Err() != nil || a.downloads != q || q.sourceLookup != d {
				return
			}
			if load {
				d.available, d.loading = available, false
			}
			if err != nil {
				for _, id := range missing {
					delete(d.manga, id)
				}
				return
			}
			for _, m := range sums {
				d.manga[m.ID] = m.SourceID
			}
		}
	})
}

func (a *app) downloadSourceID(e savedEdition) string {
	if q := a.downloads; e.device && !e.server && q != nil && q.sourceLookup != nil {
		if id, asked := q.sourceLookup.manga[e.Manga]; asked {
			return id
		}
	}
	if e.SourceID != "" {
		return e.SourceID
	}
	if id := a.personalSource(e.Manga); id != "" {
		return id
	}
	if m := a.mangaByID(e.Manga); m != nil && m.source != "" {
		return m.source
	}
	if m := a.strays[e.Manga]; m != nil && m.source != "" {
		return m.source
	}
	return ""
}

func (a *app) downloadCandidate(q *downloads, e savedEdition) bool {
	if !e.device || e.server || a.embeddedDownloads() || q.serverFilesBlocked() {
		return false
	}
	// A recent activity can omit a later server file with a different receipt.
	_, saved := q.collection.byChapter[e.Chapter]
	return !saved && q.collection.err == nil && q.collection.unavailable[e.Chapter] == 0
}

func (a *app) canDownloadEdition(q *downloads, e savedEdition) bool {
	if !a.downloadCandidate(q, e) {
		return false
	}
	if a.kind() != backend.Shiki {
		return true
	}
	id := a.downloadSourceID(e)
	if id == "" || a.changes.Sources || a.outage {
		return false
	}
	// Only a live listing can establish availability. Non-admin listings
	// omit managed sources entirely, including copies saved as an admin.
	if b := a.browse; b != nil {
		return b.srcState.loaded && !b.srcState.loading && b.extAction == "" &&
			slices.ContainsFunc(b.sources, func(s source) bool { return s.id == id && !s.local() })
	}
	return q.sourceLookup != nil && q.sourceLookup.available[id]
}

func (a *app) editionActions(q *downloads, e savedEdition, batch int64) []menuItem {
	if !e.server && !e.device {
		return nil
	}
	m := a.messages()
	items := []menuItem{
		{label: m.DetailRead(), icon: iconBookOpen, do: func() { a.readSavedEdition(q, e) }},
		{label: m.CommonViewDetails(), icon: iconLibrary, do: func() { a.openDetailFrom(a.downloadRef(e), sectionDownload) }},
	}
	if !a.embeddedDownloads() && !e.device && a.off != nil && !a.offlineQueued(e.Chapter) {
		task := backend.DownloadTask{Chapter: e.Chapter, TaskID: e.TaskID}
		items = append(items, menuItem{label: m.DetailSaveLocally(), icon: iconOffline, do: func() {
			a.copyDownloadsToDevice(q, []backend.DownloadTask{task}, batch)
		}})
	}
	if a.canDownloadEdition(q, e) {
		items = append(items, menuItem{label: m.DetailDownload(), icon: iconDownloaded, do: func() {
			if a.downloads == q && a.canDownloadEdition(q, e) {
				a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{e.Chapter}, owners: map[int]int{e.Chapter: e.Manga}})
			}
		}})
	}
	// Legacy history can still open a chapter, but cannot identify the
	// server file to retain or remove. Manage it from the live inventory.
	manageServer := e.server && (q.tab != downloadRecent || e.TaskID != "")
	if manageServer && !e.Retained && a.canKeepDownloads() {
		items = append(items, menuItem{label: m.DownloadsKeep(), icon: iconDownloaded, do: func() { a.runDownload(downloadCommand{kind: downloadEnqueue, keep: []int{e.Chapter}}) }})
	}
	if e.device || manageServer && a.admin() {
		items = append(items, menuItem{separator: true})
	}
	if e.device {
		label, confirm := a.deviceRemovalLabels(m, 1)
		hint := a.deviceRemovalHint(m, e.server)
		items = append(items, a.confirmItem(menuItem{label: label, icon: iconTrash, danger: true, do: func() { a.deleteOffline([]int{e.Chapter}) }}, confirm, hint))
	}
	if manageServer && a.admin() {
		label, confirm, hint := m.DownloadsServerDelete(), m.DownloadsConfirmDelete(1), m.DownloadsServerImpact()
		switch {
		case a.embeddedDownloads() && e.device:
			label, confirm, hint = m.DownloadsDeleteEmbedded(), m.DownloadsConfirmDeleteEmbedded(), m.DownloadsKeepLegacy()
		case a.embeddedDownloads():
			label, hint = m.DownloadsDeleteChapter(), ""
		}
		items = append(items, a.confirmItem(menuItem{label: label, icon: iconTrash, danger: true, do: func() {
			if a.downloads == q && !q.serverFilesBlocked() && a.admin() {
				cmd := downloadCommand{kind: downloadDelete, ids: []int{e.Chapter}}
				if a.kind() == backend.Shiki {
					cmd.confirmed = &backend.DownloadTask{Chapter: e.Chapter, TaskID: e.TaskID}
				}
				a.runDownload(cmd)
			}
		}}, confirm, hint))
	}
	return items
}

// A chapter can acquire a different file while an action is pending.
// An empty receipt matches only a listing that also lacks a receipt.
func (c *downloadCollection) fileForTask(chapter int, taskID string) (backend.CompletedDownload, bool) {
	file, ok := c.byChapter[chapter]
	return file, ok && file.TaskID == taskID
}

// The command toast only confirms submission. Offer an offline download
// after the files have actually appeared, using the same activity record.
func (a *app) downloadCompleted(q *downloads, b offline.DownloadCompletion) {
	if q != a.downloads || q.serverFilesBlocked() {
		return
	}
	m := a.messages()
	var tasks []backend.DownloadTask
	count := 0
	for _, task := range b.Tasks {
		if _, ok := q.collection.fileForTask(task.Chapter, task.TaskID); !ok {
			continue
		}
		count++
		if !a.offlineHas(task.Chapter) && !a.offlineQueued(task.Chapter) {
			tasks = append(tasks, task)
		}
	}
	if count == 0 {
		return
	}
	t := ui.Toast{ID: "download-completed", Title: m.DownloadsConfirmedCount(count), Type: toastDone}
	if len(tasks) > 0 && a.off != nil && !a.embeddedDownloads() {
		t.Action, t.Timeout = m.DetailSaveLocally(), undoLife
		t.OnAction = func() { a.copyDownloadsToDevice(q, tasks, b.Batch) }
	}
	a.toast(t)
}

func (a *app) copyDownloadsToDevice(q *downloads, tasks []backend.DownloadTask, batch int64) {
	if a.downloads != q || q.serverFilesBlocked() || a.embeddedDownloads() || a.conn == nil || a.off == nil {
		return
	}
	conn, o := a.conn, a.off
	// An existing activity already points at these chapter IDs. Its
	// locations update with the inventory, even if the user clears history
	// before the device write finishes.
	var record int64
	if batch == 0 {
		record = time.Now().UnixNano()
	}
	var files []backend.CompletedDownload
	changed := false
	for _, task := range tasks {
		if item, ok := q.collection.fileForTask(task.Chapter, task.TaskID); !ok {
			changed = true
		} else if !a.offlineHas(task.Chapter) && !a.offlineQueued(task.Chapter) {
			files = append(files, item)
		}
	}
	if len(files) == 0 {
		if changed {
			a.fail(a.messages().DownloadsChanged())
		} else {
			a.say(a.messages().OfflineAlreadySaved())
		}
		return
	}
	if o.copyCtx == nil {
		o.copyCtx, o.cancelCopies = context.WithCancel(a.sessionCtx)
	}
	ctx := o.copyCtx
	a.later(func() func() {
		type result struct {
			data backend.MangaDetail
			err  error
		}
		results := map[int]result{}
		for _, e := range files {
			if ctx.Err() != nil {
				return nil
			}
			if _, ok := results[e.Manga]; ok {
				continue
			}
			data, err := backend.DownloadDetail(ctx, conn, e.Manga)
			results[e.Manga] = result{data, err}
		}
		return func() {
			if ctx.Err() != nil || a.downloads != q || a.off != o || q.serverFilesBlocked() {
				return
			}
			m := a.messages()
			details := map[int]*detail{}
			receipts := make(map[int]string, len(files))
			var locs []chapterLoc
			for _, e := range files {
				if current, ok := q.collection.fileForTask(e.Chapter, e.TaskID); !ok || current.Manga != e.Manga {
					changed = true
					continue
				}
				d, seen := details[e.Manga]
				if !seen {
					r := results[e.Manga]
					if r.err != nil {
						a.fail(m.OfflineSaveFailed(e.Title, e.Name, errorDetail(m, r.err)))
					} else {
						d = &detail{m: a.downloadRef(savedEdition{CompletedDownload: e, server: true})}
						d.fill(r.data)
					}
					details[e.Manga] = d
				}
				if d == nil {
					continue
				}
				i := d.indexOf(e.Chapter)
				if i < 0 {
					a.fail(m.OfflineSaveFailed(e.Title, e.Name, m.OfflineStoreChapterNotListed()))
					continue
				}
				locs = append(locs, chapterLoc{d, i})
				receipts[e.Chapter] = e.TaskID
			}
			if changed {
				a.fail(m.DownloadsChanged())
			}
			if len(locs) > 0 {
				a.saveOfflineBatch(locs, record, receipts)
			}
		}
	})
}
