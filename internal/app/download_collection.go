package app

import (
	"cmp"
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

// downloadCollection is independent of the queue. A task leaving the queue
// could have finished, failed, or been cancelled. Only a successful inventory
// can confirm a file, and the last good inventory survives a failed refresh.
type downloadCollection struct {
	byChapter               map[int]backend.CompletedDownload
	owners                  downloadOwners
	listings                map[int][]backend.Chapter
	listingRead             *downloadListingRead
	observed                map[int]downloadBook // Pending or just-departed books for the legacy inventory.
	unavailable             map[int]int          // Chapter to manga; the server still holds a record but cannot open its file.
	counts                  map[int]int
	loading, again, partial bool
	pages                   *downloadPageRead // Suwayomi page requests started during this scan.
	checkVolume             bool              // Queue recovery cannot establish which files survived.
	shelfHold               uint64            // Shelf read that requires a newer full inventory, even after a local match.
	err                     catalogError
	checked                 time.Time
	version                 int
}

func (c *downloadCollection) awaitingVolume() bool { return c.checkVolume || c.shelfHold != 0 }

// A different administrator can clear the hold. A fresh inventory is
// the only proof that any particular file survived, even after a recheck.
func (q *downloads) serverFilesBlocked() bool {
	return q.missing || q.collection.awaitingVolume()
}

// Old servers can confirm files on books we already know about. Never infer
// the absence of a file on an unrelated book from this limited result.
type downloadBook struct {
	id                   int
	title, cover, source string
}

type downloadLookup struct {
	downloadBook
	detail    bool // ChaptersOf omits withdrawn chapters and supplies no book metadata.
	confirmed map[int]bool
}

func (a *app) knownDownloadBooks(q *downloads) []downloadLookup {
	books := maps.Clone(q.collection.observed)
	if books == nil {
		books = map[int]downloadBook{}
	}
	lookups := make(map[int]downloadLookup)
	confirm := func(manga, chapter int, missing bool) {
		m := lookups[manga]
		if missing {
			m.detail = true
		} else {
			if m.confirmed == nil {
				m.confirmed = make(map[int]bool)
			}
			m.confirmed[chapter] = true
		}
		lookups[manga] = m
	}
	for _, item := range q.collection.byChapter {
		books[item.Manga] = downloadBook{item.Manga, item.Title, item.Cover, item.SourceID}
		confirm(item.Manga, item.Chapter, item.Missing)
	}
	for _, m := range a.mangas {
		if m.downloaded > 0 {
			books[m.id] = downloadBook{m.id, m.title, m.path, m.source}
		}
	}
	for _, d := range a.liveDetails() {
		if m := d.m; m != nil {
			books[m.id] = downloadBook{m.id, m.title, m.path, m.source}
			for _, ch := range d.chapters {
				if ch.downloaded {
					confirm(m.id, ch.id, ch.missing)
				}
			}
		}
	}
	for _, d := range q.queue {
		books[d.manga] = downloadBook{d.manga, d.title, d.cover, d.source}
	}
	out := make([]downloadLookup, 0, len(books))
	for _, id := range slices.Sorted(maps.Keys(books)) {
		m := lookups[id]
		m.downloadBook = books[id]
		m.detail = m.detail || m.title == ""
		out = append(out, m)
	}
	return out
}

func knownDownloads(ctx context.Context, conn backend.Conn, books []downloadLookup) ([]backend.CompletedDownload, error) {
	var out []backend.CompletedDownload
	var listing map[int][]backend.Chapter
	server, bulk := conn.(backend.DownloadListings)
	if bulk {
		ids := make([]int, 0, len(books))
		for _, m := range books {
			if !m.detail {
				ids = append(ids, m.id)
			}
		}
		if len(ids) > 0 {
			var err error
			listing, err = server.DownloadListings(ctx, ids)
			if err != nil {
				return nil, err
			}
		}
	}
	for i, m := range books {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chapters := listing[m.id]
		// A listed chapter can explicitly report deletion. A previously saved
		// chapter absent from ChaptersOf may have just been withdrawn.
		for _, ch := range chapters {
			delete(m.confirmed, ch.ID)
		}
		if !bulk || m.detail || len(m.confirmed) != 0 {
			books[i].detail = true
			d, err := backend.DownloadDetail(ctx, conn, m.id)
			if errors.Is(err, backend.ErrNotFound) || errors.Is(err, backend.ErrForbidden) {
				continue // A stale lookup hint grants no access to the book.
			}
			if err != nil {
				return nil, err
			}
			m.title, m.source = cmp.Or(d.Title, m.title), cmp.Or(d.SourceID, m.source)
			chapters = d.Chapters
		}
		for _, c := range chapters {
			if c.Downloaded {
				out = append(out, backend.CompletedDownload{Chapter: c.ID, Manga: m.id, Title: m.title, Cover: m.cover, SourceID: m.source,
					Name: c.Name, Order: c.Order, Pages: c.Pages, Number: c.Number, Scanlator: c.Scanlator, Missing: c.Missing})
			}
		}
	}
	return out, nil
}

// A detail opened during a legacy scan can reveal a saved withdrawn chapter
// that ChaptersOf cannot list. Recheck the book before clearing its flags.
func (a *app) needsDownloadDetail(books []downloadLookup) bool {
	for _, d := range a.liveDetails() {
		if d.m == nil || !slices.ContainsFunc(d.chapters, func(ch chapter) bool { return ch.missing && ch.downloaded }) {
			continue
		}
		if !slices.ContainsFunc(books, func(m downloadLookup) bool { return m.id == d.m.id && m.detail }) {
			return true
		}
	}
	return false
}

// Shiki's library summaries omit withdrawn chapters and cannot tell whether
// a file is currently on disk. Read the collection once, after the work
// relationships are known. Suwayomi already includes the flags in Library.
func (a *app) loadLibraryDownloads() {
	if _, ok := a.conn.(backend.DownloadCollection); !ok || a.conn.Kind() != backend.Shiki {
		return
	}
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	q := a.downloads
	if !q.collection.loading && !q.collection.again && q.collection.checked.IsZero() {
		a.refreshDownloadCollection(q)
	}
}

// When a Suwayomi page starts during a scan, either response may arrive
// first. Only successful pages can contradict the older scan. If the scan
// wins the race, its revision belongs before those pages, not after them.
type downloadPageRead struct {
	revision         uint64
	library, updates bool
}

func (a *app) beginDownloadPageRead() *downloadPageRead {
	q := a.downloads
	if q == nil || !q.collection.loading || a.kind() != backend.Suwayomi {
		return &downloadPageRead{revision: a.downloadSnapshot()}
	}
	if q.collection.pages == nil || q.collection.pages.revision != a.downloadSnapshot() {
		q.collection.pages = &downloadPageRead{revision: a.downloadSnapshot()}
	}
	return q.collection.pages
}

// Reload on entry, on completed mutations or queue transitions, and after
// reconnecting. Polling page progress must not rescan the entire collection.
func (a *app) refreshDownloadCollection(q *downloads) {
	if q == nil || q != a.downloads || a.conn == nil {
		return
	}
	c := &q.collection
	if c.loading || q.command != nil {
		c.again = true
		return
	}
	c.loading, c.again, c.pages = true, false, nil
	conn, ctx, st := a.conn, a.sessionCtx, a.offStore()
	// A full inventory does not need per-chapter lookup hints. Once this
	// session has returned one, avoid rebuilding them on every queue change.
	var known []downloadLookup
	collectHints := c.byChapter == nil || c.partial
	if collectHints {
		known = a.knownDownloadBooks(q)
	}
	groups, device := a.downloadGroups()
	through := time.Now().UnixNano()
	revision := q.revision
	// A task can finish between the first inventory page and the first
	// queue snapshot. Only a queue known before the scan can prove absence.
	queueReady := q.loaded && q.err == nil
	shelfHold := c.shelfHold
	// Only a scan started after the shelf read can supersede its report.
	// A scan already in flight may have sampled the pre-outage files.
	var shelfRead uint64
	if s := a.smartShelves; s != nil && s.state == smartShelvesLoading {
		shelfRead = s.readSeq
	}
	checkLocation := a.downloadLocationProbe()
	a.later(func() func() {
		if checkLocation != nil {
			_ = checkLocation() // The server catalog is independent of the device volume.
		}
		var rows []backend.CompletedDownload
		err := backend.ErrNotSupported
		if s, ok := conn.(backend.DownloadCollection); ok {
			rows, err = s.CompletedDownloads(ctx)
		}
		partial := errors.Is(err, backend.ErrNotSupported)
		if partial && !collectHints {
			// A server downgrade must not publish an empty inventory.
			return func() {
				if a.downloads == q {
					c.loading, c.partial = false, true
					a.refreshDownloadCollection(q)
				}
			}
		}
		if partial {
			if st != nil && conn.Kind() == backend.Shiki {
				// Recover out-of-library books after restart, without trusting
				// cached titles or treating a receipt as evidence of a file.
				ids := st.DownloadMangaIDs(time.Now())
				for _, m := range known {
					delete(ids, m.id)
				}
				for _, id := range slices.Sorted(maps.Keys(ids)) {
					known = append(known, downloadLookup{downloadBook: downloadBook{id: id}, detail: true})
				}
			}
			rows, err = knownDownloads(ctx, conn, known)
		}
		var listings map[int][]backend.Chapter
		var requested map[int]bool
		if err == nil && len(groups) > 0 {
			if server, ok := conn.(backend.DownloadListings); ok {
				counts := map[int]int{}
				for _, row := range rows {
					if !row.Unavailable {
						counts[row.Manga]++
						delete(device, row.Chapter)
					}
				}
				requested = groups.needed(counts, device)
				listings = fetchDownloadListings(ctx, server, requested, slices.Values(rows))
			}
		}
		return func() {
			if a.downloads != q {
				return
			}
			c.loading = false
			// A scan started before the shelf detected a missing volume
			// cannot certify recovery. Replace it once under the new hold.
			if revision != q.revision || q.command != nil || err == nil && c.shelfHold != 0 && shelfHold != c.shelfHold {
				a.refreshDownloadCollection(q)
				return
			}
			if err == nil && partial && c.shelfHold == 0 && a.needsDownloadDetail(known) {
				a.refreshDownloadCollection(q)
				return
			}
			// A busy queue can keep changing faster than a paged inventory
			// returns. Accept the positive evidence and coalesce a follow-up.
			// Only a quiet snapshot may retire absent requests.
			if c.again {
				defer a.refreshDownloadCollection(q)
			}
			c.checked = time.Now()
			if err != nil {
				c.err = detailOf(err)
				if errors.Is(err, backend.ErrDownloadsMissing) && !q.missing {
					q.running, q.missing = false, true
					a.libraryRev++
					a.shelfDownloadsChanged(shelfServerChange)
				}
				if !q.polling && !q.loading {
					a.watchQueue()
				}
				return
			}
			if !maps.EqualFunc(c.listings, listings, sameDownloadListing) {
				c.listings = listings
				c.version++
			}
			c.listingRead = &downloadListingRead{requested: requested}
			if s := a.smartShelves; s != nil && s.state == smartShelvesLoading && s.readSeq == shelfRead && !partial && !q.missing {
				s.verifiedDuring = shelfRead
			}
			if !a.acceptDownloadCollection(q, rows, partial, known) {
				// Coalesce conflicting pages with any pending queue refresh.
				if !c.again {
					a.refreshDownloadCollection(q)
				}
				return
			}
			if c.pages != nil {
				c.pages.revision = a.downloadSnapshot()
				c.pages = nil
			}
			// A departure during a legacy scan may be the next scan's only
			// hint for a book outside the library.
			if !partial || !c.again {
				c.observed = nil
			}
			a.ensureDownloadListings()
			if st := a.offStore(); st != nil && !q.serverFilesBlocked() {
				files := c.byChapter
				queued := map[int]string{}
				for _, d := range q.queue {
					queued[d.chapter] = d.taskID
				}
				for id := range c.unavailable {
					queued[id] = "" // Keep just the ambiguous requests.
				}
				complete := queueReady && q.err == nil && !partial && !c.again
				a.later(func() func() {
					var finished []offline.DownloadCompletion
					if err := a.downloadJournal.write(ctx, st, func() error {
						var err error
						finished, err = st.SettleDownloads(through, files, queued, complete)
						return err
					}); err != nil {
						// A failed initial read is shown in Recent with a retry
						// action. Do not fire another toast on each idle poll.
						if st.DownloadHistoryUnavailable() {
							return nil
						}
						log.Printf("Could not update download history: %v", err)
						return func() { a.fail(a.messages().DownloadsHistoryProblem()) }
					}
					return func() {
						if a.downloads == q && st == a.offStore() {
							for _, batch := range finished {
								a.downloadCompleted(q, batch)
							}
						}
					}
				})
			}
		}
	})
}

// Record a single revision for the new server facts, so slower library and
// details requests cannot restore stale flags. Never mix in device-only files.
// Return false if a newer live page contradicts this scan and we must retry.
func (a *app) acceptDownloadCollection(q *downloads, rows []backend.CompletedDownload, partial bool, known []downloadLookup) bool {
	c := &q.collection
	if partial && c.shelfHold != 0 {
		// Legacy chapter flags cannot verify files on a detached volume.
		c.partial = true
		return true
	}
	next := make(map[int]backend.CompletedDownload, len(rows))
	counts := map[int]int{}
	unavailable := map[int]int{}
	for _, item := range rows {
		if item.Unavailable {
			unavailable[item.Chapter] = item.Manga
			continue
		}
		if _, ok := next[item.Chapter]; ok {
			continue
		}
		next[item.Chapter] = item
		counts[item.Manga]++
	}
	covered := map[int]bool{}
	for _, m := range known {
		covered[m.id] = true
	}
	changes := make(map[int]backend.Downloaded)
	set := func(id, manga int, saved bool) {
		if !partial || covered[manga] {
			changes[id] = backend.Downloaded{Chapter: id, Manga: manga, Downloaded: saved, MangaDownloaded: counts[manga]}
		}
	}
	for id, item := range c.byChapter {
		if _, ok := next[id]; !ok {
			set(id, item.Manga, false)
		}
	}
	for id, item := range next {
		if _, ok := c.byChapter[id]; !ok {
			set(id, item.Manga, true)
		}
	}
	// A feed refresh can have observed a different file even when two
	// consecutive inventories are identical.
	if u := a.updates; u != nil && a.kind() == backend.Suwayomi {
		for _, r := range u.rows {
			if _, saved := next[r.id]; saved != r.downloaded && (!partial || covered[r.manga]) {
				if c.pages != nil && c.pages.updates {
					return false
				}
				set(r.id, r.manga, saved)
			}
		}
	}
	for _, d := range a.liveDetails() {
		for _, ch := range d.chapters {
			_, saved := next[ch.id]
			if saved != ch.downloaded {
				set(ch.id, d.m.id, saved)
			}
		}
	}
	// Counts can change before the first inventory even if no detail is open.
	missing := map[int]int{}
	for _, m := range a.mangas {
		if (!partial || covered[m.id]) && m.downloaded != counts[m.id] {
			if c.pages != nil && c.pages.library {
				return false
			}
			missing[m.id] = counts[m.id]
		}
	}
	recovered := !q.missing && (c.awaitingVolume() || !partial && a.shelfReportedMissingVolume())
	if recovered {
		c.checkVolume, c.shelfHold = false, 0
		a.libraryRev++ // The verified files may be identical to the last inventory.
	}
	c.err, c.partial = nil, partial
	if c.byChapter == nil || !maps.Equal(c.byChapter, next) || !maps.Equal(c.unavailable, unavailable) {
		previous := a.replayDownloads()
		c.byChapter, c.counts, c.unavailable = next, counts, unavailable
		c.version++
		a.mergeDownloadOwners(q, previous)
		// Login can start progress replay before this inventory arrives.
		// Only retry if a pending chapter acquired a different known owner.
		if st := a.offStore(); st != nil && a.account.Kind == backend.Shiki && st.Owner() == a.account {
			for _, p := range st.Pending() {
				owner := c.chapterOwner(p.Chapter)
				if owner == 0 || owner == previous.chapterOwner(p.Chapter) {
					continue
				}
				if local := st.MangaOf(p.Chapter); local != 0 && owner != cmp.Or(p.ServerManga, local) {
					a.syncOffline()
					break
				}
			}
		}
	}
	changed := len(changes) > 0 || len(missing) > 0
	if changed {
		a.applySavedDownloads(slices.Collect(maps.Values(changes)), missing)
	}
	switch {
	case recovered:
		a.shelfDownloadsChanged(shelfVolumeRestored)
	case changed:
		a.shelfDownloadsChanged(shelfServerChange)
	}
	return true
}

func (c *downloadCollection) observe(b downloadBook) {
	if b.id == 0 {
		return
	}
	if c.observed == nil {
		c.observed = map[int]downloadBook{}
	}
	c.observed[b.id] = b
}

func (a *app) observeDownloadBook(q *downloads, id int) {
	if m := a.mangaByID(id); m != nil {
		q.collection.observe(downloadBook{m.id, m.title, m.path, m.source})
	}
}

// A successful delete is stronger evidence than a cached inventory. Publish
// a new map: a pending history write can still be using the old snapshot.
func (c *downloadCollection) removeDeleted(results []backend.Downloaded) {
	changed := false
	for _, r := range results {
		if r.Downloaded {
			continue
		}
		file, found := c.byChapter[r.Chapter]
		c.owners.deleted(r)
		if !found && c.unavailable[r.Chapter] == 0 {
			continue
		}
		if !changed {
			c.byChapter, c.counts, c.unavailable = maps.Clone(c.byChapter), maps.Clone(c.counts), maps.Clone(c.unavailable)
			c.version++
			changed = true
		}
		if found && c.counts[file.Manga] > 0 {
			c.counts[file.Manga]--
		}
		delete(c.byChapter, r.Chapter)
		delete(c.unavailable, r.Chapter)
	}
}
