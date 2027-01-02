package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const updatesPage = 60

// Polling interval for a running background update check; tests shorten it.
var pollEvery = 3 * time.Second

type updateJob struct {
	running     bool
	done, total int
}

type update struct {
	id, manga           int
	name, title, source string
	cover, sourceID     string // Used to attach cover art to update notifications.
	fetched             int64  // Unix seconds.
	read, downloaded    bool
	lastPage            int // Zero in rows restored from a snapshot.
}

type updates struct {
	feedPager
	snapshotMore bool     // Partial unread count until a live response arrives.
	liveFiles    bool     // Suwayomi has supplied per-chapter flags for these rows.
	rows         []update // Server order, excluding chapters fetched with the initial library addition.
	raw          int      // Raw rows returned so far, including filtered ones; a reload requests at least this many.
	total        int
	lastCheck    int64 // Unix seconds; zero means unknown.
	checkGen     int   // Only the last dispatched "last checked" request may update the timestamp.
	feedCheck    int64 // Check time read before requesting the applied list, so the list includes that check; catchUp compares against it.
	opening      int
	list         legacyListState
	lines        []feedLine
	place        feedPlace
	bar          pageBar

	// Use date#work ID so a newly fetched first chapter does not reset the expanded state.
	open   map[string]*feedSheet
	sheets *feedSheets // Of the view on screen.

	rev, builtRev int
	builtDay      string
	builtFavs     map[int]bool
	builtWorks    map[int]int
	built         []updateDay
	copies        [][]int // See updatecopies.go; built together with built.

	days feedDays
}

// Covers bind their own images. A cover can be the first update after midnight,
// when the feeds also need fresh day labels.
type feedRevision struct {
	content int
	day     time.Time
}

func (a *app) feedRevision() feedRevision {
	return feedRevision{contentEpoch.Peek(), localDay(a.now)}
}

// Share updateDays across rows and cover arrivals. Checking group membership
// and favorites otherwise takes a walk over all grouped works.
type feedDays struct {
	valid bool
	at    feedRevision
	rev   int
	favs  map[int]bool
	days  []updateDay
}

// updateListRow is one row in the Updates ui.List.
type updateListRow struct {
	key  string
	kind int // 0 head, 1 note, 2 day, 3 items, 4 foot
	line feedLine
	cols int // Of the grid, for its rows and headings.
}

func (u *updates) openOf(slot string) *ui.Signal[bool] { return u.sheetOf(slot).open }

func (u *updates) sheetOf(slot string) *feedSheet {
	if u.open == nil {
		u.open = map[string]*feedSheet{}
	}
	s := u.open[slot]
	if s == nil {
		s = newFeedSheet(false)
		u.open[slot] = s
	}
	return s
}

// updateSlot names the cell of a work on a day.
func (a *app) updateSlot(date time.Time, manga int) string {
	return "upd" + date.Format(time.DateOnly) + "#" + strconv.Itoa(a.updateRowMangaID(manga))
}

// pruneUpdatesOpen removes expanded-state signals for slots no longer present in u.rows.
func (a *app) pruneUpdatesOpen(u *updates) {
	if u == nil || len(u.open) == 0 {
		return
	}
	if len(u.rows) == 0 {
		clear(u.open)
		return
	}
	loc := a.now.Location()
	valid := make(map[string]struct{}, len(u.open))
	for _, r := range u.rows {
		date := localDay(time.Unix(r.fetched, 0).In(loc))
		valid[a.updateSlot(date, r.manga)] = struct{}{}
	}
	for k := range u.open {
		if _, ok := valid[k]; !ok {
			delete(u.open, k)
		}
	}
}

// updateRowMangaID returns the representative manga ID used for an update row's slot key without allocating stray entries.
func (a *app) updateRowMangaID(mangaID int) int {
	if card := a.shelfWorks[mangaID]; card != nil && card.work.multi() {
		return card.id
	}
	return mangaID
}

type updateDay struct {
	date   time.Time
	count  int
	groups [][]int
}

func (a *app) subscribe() {
	s, gen, ctx, read := a.conn, a.gen, a.sessionCtx, a.libraryRead
	wake := make(chan struct{}, 1)
	a.watchWake = wake
	onLive := func(up bool) {
		a.post(func() {
			if gen != a.gen {
				return
			}
			a.live = up
			a.liveChanged(up)
			if up {
				if a.wasLive {
					a.catchUp()
					// Progress and reading reports kept while the server was unreachable go back now, not at the next launch.
					a.syncOffline()
					a.resendProgress(true)
					a.loadReading()
				}
				a.wasLive = true
			}
		})
	}
	go s.Watch(ctx, backend.Watcher{Live: onLive, Job: func(j backend.UpdateJob) {
		a.post(func() {
			if gen == a.gen {
				a.jobChanged(jobOf(j))
			}
		})
	}, Changed: func(ch backend.Change) {
		a.post(func() {
			if gen == a.gen {
				a.changed(ch)
			}
		})
	}, Loaded: read.Load, Reconnect: wake})
}

func jobOf(j backend.UpdateJob) updateJob { return updateJob{j.Running, j.Done, j.Total} }

func (a *app) jobChanged(j updateJob) {
	was := a.job != nil && a.job.running
	// Each replacement also invalidates older in-flight status reads.
	a.job = &j
	if was && !j.running {
		a.roundEnded()
	}
	if !was && j.running {
		a.pollUpdates()
	}
}

// jobRead applies a status read that was requested while a.job was before, unless something newer replaced it.
// An idle status also yields to a check being started: it was likely read before the start, whose own reply follows.
func (a *app) jobRead(before *updateJob, j backend.UpdateJob) {
	if a.job != before || a.updateStarting && !j.Running {
		return
	}
	a.jobChanged(jobOf(j))
}

func (a *app) roundEnded() {
	if u := a.updates; u != nil {
		a.loadCheckedUpdates(u, max(updatesPage, u.raw))
	}
	a.loadLibrary()
	a.homeStale()
}

// Poll even while push is connected: reconnecting can miss the completion event and leave the UI stuck checking.
// Each round starts a new chain. Superseded chains stop at their next step rather than accumulating across reconnects.
func (a *app) pollUpdates() {
	a.updatePoll++
	a.pollUpdatesStep(a.updatePoll)
}

func (a *app) pollUpdatesStep(chain int) {
	gen, s, ctx := a.gen, a.conn, a.sessionCtx
	time.AfterFunc(pollEvery, func() {
		a.post(func() {
			if gen != a.gen || chain != a.updatePoll || a.job == nil || !a.job.running {
				return
			}
			before := a.job
			a.later(func() func() {
				j, err := s.UpdateStatus(ctx)
				return func() {
					if chain != a.updatePoll || a.job == nil || !a.job.running {
						return
					}
					if err == nil && before == a.job {
						a.jobChanged(jobOf(j))
					}
					if a.job.running {
						a.pollUpdatesStep(chain)
					}
				}
			})
		})
	})
}

func (a *app) openUpdates() *updates {
	if a.updates != nil {
		if a.updates.stale && !a.updates.loading {
			a.loadUpdates(a.updates, false, max(updatesPage, a.updates.raw))
		}
		return a.updates
	}
	u := &updates{}
	u.list.Key = func(i int) any {
		k := i - u.lead()
		switch {
		case i == 0:
			return "head"
		case k < 0:
			return "note"
		case k < len(u.lines):
			ln := u.lines[k]
			g := u.built[ln.day]
			if ln.from < 0 {
				return "d" + g.date.Format(time.DateOnly)
			}
			return "m" + g.date.Format(time.DateOnly) + "#" + strconv.Itoa(u.rows[g.groups[ln.from][0]].manga)
		}
		return "foot"
	}
	a.updates = u
	a.loadCheckedUpdates(u, updatesPage)
	a.showUpdatesSnap(u)
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		j, err := s.UpdateStatus(ctx)
		return func() {
			if err == nil {
				a.jobRead(nil, j)
			}
		}
	})
	return u
}

// loadUpdates fetches limit rows from the start when next is false, or continues from the saved cursor.
func (a *app) loadUpdates(u *updates, next bool, limit int) {
	a.fetchUpdates(u, next, limit, false)
}

// loadCheckedUpdates reloads the list together with the last check time. Read the time first: requested side by side, it could belong to a check
// that finished after the list was read, and catchUp would then take that check as already shown and never announce its chapters.
func (a *app) loadCheckedUpdates(u *updates, limit int) {
	a.fetchUpdates(u, false, limit, true)
}

func (a *app) fetchUpdates(u *updates, next bool, limit int, withCheck bool) {
	req, ok := u.begin(next)
	if !ok {
		return
	}
	s, ctx := a.conn, a.sessionCtx
	downloads := a.beginDownloadPageRead()
	if withCheck {
		u.checkGen++
	}
	checkGen := u.checkGen
	a.later(func() func() {
		var at int64
		checked := false
		if withCheck {
			// The list is still useful without the time, so a failure here does not stop it.
			var checkErr error
			at, checkErr = s.LastUpdate(ctx)
			checked = checkErr == nil
		}
		page, err := s.Updates(ctx, backend.UpdatesQuery{Cursor: req.cursor, Limit: limit})
		return func() {
			if checked && checkGen == u.checkGen {
				u.lastCheck = at
			}
			if !u.finish(req, page.Next, err) {
				return
			}
			if checked {
				u.feedCheck = at
			}
			var rows []update
			var newest int64
			for _, n := range page.Items {
				fetched := n.Chapter.FetchedAt
				newest = max(newest, fetched)
				// Ignore chapters fetched with the library addition (or migration), matching the web client.
				if fetched <= n.Manga.AddedAt {
					continue
				}
				rows = append(rows, update{n.Chapter.ID, n.Manga.ID, n.Chapter.Name, n.Manga.Title, n.Manga.SourceName, n.Manga.Cover, n.Manga.SourceID,
					fetched, n.Chapter.Read, n.Chapter.Downloaded, n.Chapter.LastPage})
			}
			downloads.updates = true
			u.liveFiles = s.Kind() == backend.Suwayomi
			a.restoreUpdateDownloads(rows, downloads.revision)
			if next {
				u.rows = append(u.rows, rows...)
			} else {
				u.rows, u.raw = rows, 0
				a.pruneUpdatesOpen(u)
				a.noticeFeed(rows, newest)
			}
			u.raw += len(page.Items)
			u.total, u.snapshotMore = page.Total, false
			u.rev++
			if !next {
				a.saveUpdatesSnap(u)
			}
		}
	})
}

// updatesDownloadsChanged handles completion, enqueueing, and deletion. The server feed is the source of downloaded state.
// Reload now if Updates is visible, invalidating any in-flight fetch; otherwise reload the next time it opens.
func (a *app) updatesDownloadsChanged() {
	u := a.updates
	if u == nil {
		return
	}
	if a.section == sectionUpdate {
		a.loadUpdates(u, false, max(updatesPage, u.raw))
	} else {
		u.stale = true
	}
}

func (a *app) checkUpdates() {
	if a.updateStarting || a.job != nil && a.job.running {
		return
	}
	a.updateStarting = true
	before := a.job
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		j, err := s.UpdateLibrary(ctx)
		return func() {
			a.updateStarting = false
			if err != nil {
				a.fail(a.messages().UpdatesCheckFailed(errorDetail(a.messages(), err)))
				return
			}
			if before != a.job {
				// An idle snapshot can race the start as well as its completion.
				// Recheck the server instead of resurrecting a completed round.
				if !a.job.running && j.Running {
					a.catchUp()
				}
				return
			}
			a.jobChanged(jobOf(j))
		}
	})
}

func (a *app) readUpdate(u *updates, row update) {
	if u.opening != 0 {
		return
	}
	u.opening = row.id
	a.readChapterByID(a.mangaRef(row.manga, row.title, ""), row.id, entryKey(entryUpdate, row.id), func() { u.opening = 0 })
}

const (
	entryUpdate   = "upd"
	entryHistory  = "his"
	entryDownload = "dl"
)

// readChapterByID opens a chapter without the details page. It calls done on either outcome in the current session.
func (a *app) readChapterByID(m *manga, chapterID int, from string, done func()) {
	a.detailForReading(m, chapterID, from, done, func(d *detail) {
		done()
		a.openChapterAlone(d, d.indexOf(chapterID), from)
	})
}

// detailForReading loads m's chapter list for a direct reader open. Use a saved snapshot only if it includes chapterID,
// Then refresh from the server. Otherwise wait for the server. Within the current session, invoke then or failed once; a superseded open invokes failed.
func (a *app) detailForReading(m *manga, chapterID int, from string, failed func(), then func(d *detail)) {
	a.detailForReadingWith(m, chapterID, from, readingLookup{}, failed, then)
}

type readingLookup struct {
	begun    func(*detail)
	download bool // Read the stored listing and its current progress, without refreshing a source.
}

func (a *app) detailForReadingWith(m *manga, chapterID int, from string, lookup readingLookup, failed func(), then func(d *detail)) {
	if a.libraryWriting {
		a.say(a.messages().UpdatesBusy())
		failed()
		return
	}
	a.enterFrom(from)
	d := &detail{m: m}
	bookmarkRevision := a.bookmarkSnapshot()
	downloadRevision := a.downloadSnapshot()
	a.cancelReaderRequest()
	a.cancelDetailSnapRefresh(m.id)
	a.readerRequest++
	request := a.readerRequest
	reqCtx, reqCancel := context.WithCancel(a.sessionCtx)
	a.readerReqCancel = reqCancel
	s, ctx, id := a.conn, reqCtx, m.id
	snaps, server, cached := a.snaps, a.account, a.inLibrary(m)
	if lookup.begun != nil {
		d.loading = true // So nothing saves it while it is empty.
		lookup.begun(d)
	}
	a.later(func() func() {
		defer reqCancel()
		// Open immediately from a snapshot that has the requested chapter; otherwise it may have appeared since the snapshot.
		// Navigation uses the chapter list and progress is written per chapter. The later refresh supplies current bookmarks.
		if !cached || lookup.download {
			snaps = nil
		}
		if snap, ok := loadDetailSnap(snaps, server, s.Kind(), id); ok &&
			slices.ContainsFunc(snap.Chapters, func(c chapterSnap) bool { return c.ID == chapterID }) {
			return func() {
				if request != a.readerRequest {
					failed()
					return
				}
				a.readerReqCancel = nil
				snap.fill(d)
				d.loading = false
				a.restoreBookmarks(d, 0)
				a.restoreDetailDownloads(d, 0)
				then(d)
				a.refreshDetail(d)
			}
		}
		var r backend.MangaDetail
		var err error
		if lookup.download {
			r, err = backend.DownloadDetail(ctx, s, id)
		} else {
			r, err = s.MangaDetail(ctx, id, false)
		}
		return func() {
			if request != a.readerRequest {
				failed()
				return
			}
			a.readerReqCancel = nil
			if err != nil {
				failed()
				if !errors.Is(err, context.Canceled) {
					a.fail(a.messages().UpdatesOpenFailed(errorDetail(a.messages(), err)))
				}
				return
			}
			d.fill(r)
			d.loading = false
			a.restoreBookmarks(d, bookmarkRevision)
			a.restoreDetailDownloads(d, downloadRevision)
			if d.indexOf(chapterID) < 0 {
				failed()
				return
			}
			then(d)
		}
	})
}

// Home and filters look up many library entries per frame; linear searches would make this quadratic.
// Rebuild if the backing array or length changes, or a cached position no longer matches. Callers do not maintain the index.
type mangaIndex struct {
	of []*manga
	at map[int]int
}

func (ix *mangaIndex) stale(mangas []*manga) bool {
	return ix.at == nil || len(ix.of) != len(mangas) || len(mangas) > 0 && &ix.of[0] != &mangas[0]
}

func (ix *mangaIndex) build(mangas []*manga) {
	ix.of, ix.at = mangas, make(map[int]int, len(mangas))
	for i, m := range mangas {
		ix.at[m.id] = i
	}
}

func (a *app) mangaByID(id int) *manga {
	ix := &a.byID
	if ix.stale(a.mangas) {
		ix.build(a.mangas)
	}
	i, ok := ix.at[id]
	if !ok {
		return nil
	}
	if m := a.mangas[i]; m.id == id {
		return m
	}
	ix.build(a.mangas)
	if i, ok := ix.at[id]; ok {
		return a.mangas[i]
	}
	return nil
}

// mangaRef prefers the library object, then reuses a temporary object by ID to share the cover cache.
func (a *app) mangaRef(id int, title, cover string) *manga {
	if m := a.mangaByID(id); m != nil {
		return m
	}
	if m := a.strays[id]; m != nil {
		return m
	}
	if a.strays == nil {
		a.strays = map[int]*manga{}
	}
	m := &manga{id: id, title: title, path: cover, search: strings.ToLower(title)}
	a.strays[id] = m
	return m
}

// strayFrom fills in a missing source ID on a temporary entry so that source-wide NSFW rules can apply.
func (a *app) strayFrom(m *manga, source string) *manga {
	if m.source == "" {
		m.source = source
	}
	return m
}

// activeStrayIDs collects manga IDs still referenced by active views or dialogs so pruneStrays never evicts live entries.
func (a *app) activeStrayIDs() map[int]bool {
	keep := make(map[int]bool)
	mark := func(m *manga) {
		if m != nil {
			keep[m.id] = true
		}
	}
	markHits := func(hits []*searchHit) {
		for _, h := range hits {
			if h == nil {
				continue
			}
			for _, m := range h.items {
				mark(m)
			}
		}
	}
	if a.browse != nil {
		if a.browse.open != nil {
			for _, m := range a.browse.open.items {
				mark(m)
			}
		}
		for id, r := range a.browse.pins {
			if r == nil || !a.isPinned(id) {
				continue
			}
			for _, m := range r.items {
				mark(m)
			}
		}
	}
	if a.search != nil {
		markHits(a.search.hits)
		markHits(a.search.order)
	}
	if a.similar != nil {
		mark(a.similar.origin.m)
		for _, s := range a.similar.trail {
			mark(s.m)
		}
		for _, h := range a.similar.hunts {
			markHits(h.hits)
		}
	}
	if a.detail != nil {
		mark(a.detail.m)
		if a.detail.work != nil {
			for _, o := range a.detail.work.others {
				if o != nil {
					mark(o.m)
				}
			}
			if a.detail.work.link != nil {
				markHits(a.detail.work.link.hits)
			}
		}
	}
	if a.reader != nil {
		if a.reader.d != nil {
			mark(a.reader.d.m)
		}
		if a.reader.home != nil {
			mark(a.reader.home.m)
		}
	}
	if a.flight != nil {
		mark(a.flight.m)
	}
	for _, m := range a.laterList.items {
		mark(m)
	}
	for id, card := range a.shelfWorks {
		keep[id] = true
		mark(card)
	}
	if a.libraryAdd != nil {
		mark(a.libraryAdd.target)
		for _, m := range a.libraryAdd.matches {
			mark(m)
		}
	}
	if a.history != nil {
		for _, r := range a.history.rows {
			keep[r.manga] = true
		}
	}
	if a.updates != nil {
		for _, r := range a.updates.rows {
			keep[r.manga] = true
		}
	}
	if a.homePage != nil {
		for _, r := range a.homePage.reads {
			keep[r.Manga] = true
		}
		for _, r := range a.homePage.recent {
			keep[r.Manga.ID] = true
		}
		for id := range a.homePage.week.works {
			keep[id] = true
		}
		for _, r := range a.homePage.stats.reads {
			keep[r.Manga] = true
		}
	}
	if a.downloads != nil {
		for _, d := range a.downloads.queue {
			keep[d.manga] = true
		}
		for _, d := range a.downloads.collection.byChapter {
			keep[d.Manga] = true
		}
	}
	if a.stats != nil {
		for _, r := range a.stats.reads {
			keep[r.manga] = true
		}
		for _, sl := range a.stats.slices {
			if sl == nil {
				continue
			}
			for _, rk := range sl.top {
				mark(rk.m)
			}
			for _, rk := range sl.all {
				mark(rk.m)
			}
		}
		for _, w := range a.stats.wrows.rows {
			mark(w.m)
			mark(w.lib)
		}
		if a.stats.log != nil {
			for id := range a.stats.log.info {
				keep[id] = true
			}
			for _, r := range a.stats.log.reads {
				keep[r.manga] = true
			}
		}
	}
	if a.migration != nil {
		keep[a.migration.pair.from] = true
		keep[a.migration.pair.to] = true
	}
	if a.migSheet != nil {
		mark(a.migSheet.from)
		mark(a.migSheet.to)
	}
	if a.migrationSearch != nil {
		keep[a.migrationSearch.fromID] = true
		markHits(a.migrationSearch.hits)
	}
	if a.batchMig != nil {
		for _, it := range a.batchMig.items {
			if it == nil {
				continue
			}
			mark(it.from)
			mark(it.to)
			for _, m := range it.hits {
				mark(m)
			}
		}
	}
	if a.bookmarkGallery != nil {
		for _, raw := range a.bookmarkGallery.raw {
			keep[raw.MangaID] = true
		}
	}
	return keep
}

// pruneStrays removes non-library cache entries no longer referenced by any active view (or already promoted to a.mangas)
// and immediately trims unreferenced cover bitmaps from memory.
func (a *app) pruneStrays() {
	if len(a.strays) == 0 {
		return
	}
	keep := a.activeStrayIDs()
	removed := false
	for id, m := range a.strays {
		if a.mangaByID(id) == m || !keep[id] {
			delete(a.strays, id)
			removed = true
		}
	}
	if removed {
		a.trimCovers()
	}
}

// Favorites are used to break ties within the same read-status tier (see updateFavorites).
// updateDays returns the day-and-work groups with the favorites used to sort them.
func (a *app) updateDays(u *updates) (map[int]bool, []updateDay) {
	// What the groups depend on besides the rows reaches the view through touch.
	if at := a.feedRevision(); !u.days.valid || u.days.at != at || u.days.rev != u.rev {
		favs := a.updateFavorites()
		u.days = feedDays{valid: true, at: at, rev: u.rev, favs: favs, days: u.build(a.now, favs, a.updateWorks(u.rows))}
	}
	return u.days.favs, u.days.days
}

// updateWorks maps library entries in a multi-source work to its representative manga ID, grouping that work's updates on each day.
// Use the current group projection without fetching; if none is available, fall back to grouping by manga entry.
func (a *app) updateWorks(rows []update) map[int]int {
	if a.personalMarksActive() {
		return feedWorkIDs(rows, a.marks.personal.groups, func(g *backend.WorkMarkGroup) (int, bool) {
			return g.PrimaryMangaID, true
		})
	}
	return feedWorkIDs(rows, a.shelfWorks, func(card *manga) (int, bool) {
		return card.id, card.work.multi()
	})
}

// Walk the smaller side. A first page needs few entries even in a large library,
// while a long feed can contain many chapters from just a handful of works.
func feedWorkIDs[T any](rows []update, byManga map[int]*T, primary func(*T) (int, bool)) map[int]int {
	var out map[int]int
	add := func(id int, item *T) {
		if work, ok := primary(item); ok {
			if out == nil {
				out = make(map[int]int, min(len(rows), len(byManga)))
			}
			out[id] = work // copiesOf also needs the primary's own entry.
		}
	}
	if len(byManga) <= len(rows) {
		for id, item := range byManga {
			add(id, item)
		}
	} else {
		for i := range rows {
			id := rows[i].manga
			if item := byManga[id]; item != nil {
				add(id, item)
			}
		}
	}
	return out
}

// build groups chapters by local day and by work when mapped in works, otherwise by manga entry.
// A chapter that several sources of a work released on the same day is listed once, under its first row.
func (u *updates) build(now time.Time, favs map[int]bool, works map[int]int) []updateDay {
	today := now.Format(time.DateOnly)
	if u.built != nil && u.builtRev == u.rev && u.builtDay == today && maps.Equal(u.builtFavs, favs) && maps.Equal(u.builtWorks, works) {
		return u.built
	}
	u.copies = copiesOf(u.rows, works)
	out := []updateDay{}
	for i := 0; i < len(u.rows); {
		day := localDay(time.Unix(u.rows[i].fetched, 0).In(now.Location()))
		j := i
		for j < len(u.rows) && localDay(time.Unix(u.rows[j].fetched, 0).In(now.Location())).Equal(day) {
			j++
		}
		var groups [][]int
		at := map[int]int{}
		count := 0
		for k := i; k < j; k++ {
			// The first copy of the day stands for the ones after it.
			if slices.ContainsFunc(u.copiesAt(k), func(c int) bool { return i <= c && c < k }) {
				continue
			}
			count++
			id := workOf(works, u.rows[k].manga)
			if g, ok := at[id]; ok {
				groups[g] = append(groups[g], k)
			} else {
				at[id] = len(groups)
				groups = append(groups, []int{k})
			}
		}
		slices.SortStableFunc(groups, func(x, y []int) int { return u.rank(x, favs, works) - u.rank(y, favs, works) })
		out = append(out, updateDay{date: day, count: count, groups: groups})
		i = j
	}
	u.built, u.builtRev, u.builtDay, u.builtFavs, u.builtWorks = out, u.rev, today, favs, works
	return out
}

// With no rows, reserve a top row for the empty state or error. With rows present, show the error at the bottom instead.
func (u *updates) lead() int {
	if len(u.rows) == 0 && (u.err != nil || !u.loading && !u.hasMore()) {
		return 2
	}
	return 1
}

func (u *updates) hasMore() bool { return u.snapshotMore || u.next != "" }

// unread counts each chapter once, however many sources released it. Go through updatesUnread so that copies are current.
func (u *updates) unread() (n int, more bool) {
	for k, r := range u.rows {
		if c := u.copiesAt(k); !r.read && (c == nil || c[0] == k && !u.readAt(k)) {
			n++
		}
	}
	return n, u.hasMore()
}

func (a *app) updatesUnread(u *updates) (n int, more bool) {
	a.updateDays(u)
	return u.unread()
}

// workOf returns the preferred-source manga ID for a grouped library entry, or the entry's own ID otherwise.
// Group sorting, favorite stars, and context-menu marks follow this ID, like a library work card.
func workOf(works map[int]int, id int) int {
	if w, ok := works[id]; ok {
		return w
	}
	return id
}

// rank puts groups with any unread chapter ahead of fully read ones, with favorites first within each tier.
func (u *updates) rank(g []int, favs map[int]bool, works map[int]int) int {
	r := 2
	if slices.ContainsFunc(g, func(k int) bool { return !u.readAt(k) }) {
		r = 0
	}
	if !favs[workOf(works, u.rows[g[0]].manga)] {
		r += 1
	}
	return r
}

// updateFavorites matches library stars: only library favorites count. The shortlist is small enough to compute each frame.
func (a *app) updateFavorites() map[int]bool {
	if !a.marksShown(marks.Favorite) {
		return nil
	}
	var out map[int]bool
	for id := range a.markTimes(marks.Favorite) {
		if a.favoriteInLibrary(id) {
			if out == nil {
				out = map[int]bool{}
			}
			out[id] = true
		}
	}
	return out
}

// favoriteMark draws the favorite star before an update row's title.
func favoriteMark() {
	c := ui.Current()
	ui.Icon(iconFavorite).Label(locales.In(c.Locale()).LibraryFavoriteBadge()).Style(
		style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(style.Palette.Text),
	)
}

var rowHover = style.RGBA(128, 128, 128, 0.1)

func (a *app) updatesView() {
	u := a.openUpdates()
	// Consume stale flags while this page is mounted, too: reread after progress or library changes elsewhere, as in homeView.
	ui.Watch(epoch.Get, func(_, _ int) {
		if u.stale && !u.loading && a.updates == u {
			a.openUpdates()
			touch() // Show the loading state immediately.
		}
	})
	if a.updatesWantQueue() {
		a.watchQueue()
	}
	c := ui.Current()
	m := locales.In(c.Locale())
	scroll := u.list.state()
	box := ui.Box().Style(style.Grow(1))
	boxSize := box.Size()
	winSize := c.Size()
	// Subscribe to the column count rather than raw widths; a width correction after layout need not rebuild rows if the count stays the same.
	room := a.listRoom(boxSize, winSize)
	deal := a.newGridDeal(c)
	colCount := ui.NewMemo(func() int { return feedColsFor(room()) })
	rowW := a.rowRoom(room, feedColsFor)
	cells := glides[string]{}
	u.sheets = newFeedSheets(&u.list, box, func() bool { return a.reduceMotion }, func() map[string]*feedSheet { return u.open })

	revision := ui.NewMemo(live(a.feedRevision))
	rowsMemo := ui.NewMemoFunc(func() []updateListRow {
		revision.Get()
		_, days := a.updateDays(u)
		cols := colCount.Get()
		keys := func(ln feedLine) (out []string) {
			if ln.from >= 0 && ln.day < len(days) {
				d := days[ln.day]
				for _, g := range d.groups[min(ln.from, len(d.groups)):min(ln.to, len(d.groups))] {
					out = append(out, d.date.Format(time.DateOnly)+"#"+strconv.Itoa(u.rows[g[0]].manga))
				}
			}
			return out
		}
		deal.deal(cols)
		u.place.hold(cols, topLine(&u.list, u.lead(), u.lines, keys))
		sizes := make([]int, len(days))
		for i, d := range days {
			sizes[i] = len(d.groups)
		}
		u.lines = feedLayout(sizes, cols)
		out := make([]updateListRow, 0, 2+len(u.lines))
		out = append(out, updateListRow{key: "head", kind: 0})
		if u.lead() == 2 {
			out = append(out, updateListRow{key: "note", kind: 1})
		}
		for _, ln := range u.lines {
			d := days[ln.day]
			if ln.from < 0 {
				out = append(out, updateListRow{key: "d" + d.date.Format(time.DateOnly), kind: 2, line: ln, cols: cols})
				continue
			}
			out = append(out, updateListRow{key: u.place.key(keys(ln)), kind: 3, line: ln, cols: cols})
		}
		out = append(out, updateListRow{key: "foot", kind: 4})
		return out
	}, slices.Equal)

	// The row and the lines below it of each cell that opens, by its slot.
	sheetRows := ui.NewMemoFunc(func() map[string]int {
		revision.Get() // A group can gain its second chapter while the rows stay the same.
		at := map[string]int{}
		_, days := a.updateDays(u)
		for i, r := range rowsMemo.Get() {
			if r.kind == 3 && r.line.day < len(days) {
				d := days[r.line.day]
				for _, g := range d.groups[min(r.line.from, len(d.groups)):min(r.line.to, len(d.groups))] {
					if len(g) > 1 {
						at[a.updateSlot(d.date, u.rows[g[0]].manga)] = i
					}
				}
			}
		}
		return at
	}, maps.Equal)

	u.list.loadNearEnd(6, func() int {
		if !u.autoAppend(len(u.rows)) {
			return 0
		}
		return u.lead() + len(u.lines) + 1
	}, func() { a.loadUpdates(u, true, updatesPage) })

	box.Children(func() {
		list := ui.List(rowsMemo.Get, func(r updateListRow) string { return r.key }, func(r updateListRow, row ui.ListRow) {
			switch r.kind {
			case 0:
				ui.Column().Style(style.Padding(a.pagePad(shelfTop, shelfRight, 0, 0)), style.Gap(14)).Children(func() {
					pageTitle(m.NavUpdates(), "")
					ui.DynamicOn(live(func() loadErrKey {
						if u.loading || u.err == nil || u.errNext {
							return loadErrKey{}
						}
						if _, days := a.updateDays(u); len(days) == 0 {
							return loadErrKey{}
						}
						return u.errKey(locales.In(c.Locale()))
					}), func(k loadErrKey) {
						if !k.failed {
							return
						}
						msg := locales.In(c.Locale())
						pageProblem(msg.UpdatesLoadFailed(k.text), act(func() {
							a.loadUpdates(u, false, max(updatesPage, u.raw))
						}))
					})
					// The status and the check button bind what they show; remaking them on
					// every touch would rebuild the glass button each time.
					u.bar.inFlow(&u.list, "updates-ctrl", func() { a.updatesStatus(u) }, func() { a.updatesCheck() })
				})
			// Rows remake only when what they show changes. Every touch (a cover
			// arriving, the download queue polled) used to remake every row in view,
			// hundreds of nodes, which made scrolling this page stutter.
			case 1:
				ui.DynamicOn(live(func() loadErrKey { return u.errKey(m) }), func(loadErrKey) { a.updatesNote(u) })
			case 4:
				type footState struct {
					loading bool
					failed  loadErrKey
				}
				ui.DynamicOn(live(func() footState {
					if u.loading {
						return footState{loading: true}
					}
					if u.errNext {
						if _, days := a.updateDays(u); len(days) > 0 {
							return footState{failed: u.errKey(locales.In(c.Locale()))}
						}
					}
					return footState{}
				}), func(s footState) {
					foot := ui.Column().Style(style.Padding(a.pagePad(feedFootT, shelfRight, feedFootH-feedFootT, feedPad)), style.Align(style.Start))
					foot.Children(func() {
						ui.Box().Style(style.Height(func() float32 {
							revision.Get()
							return u.sheetTail(rowsMemo.Get(), sheetRows.Get())
						}))
						switch {
						case s.loading:
							spinner()
						case s.failed.failed:
							a.loadFailed(u)
						}
					})
				})
			case 2:
				type dayHead struct{ label, count string }
				ui.DynamicOn(func() dayHead {
					revision.Get()
					_, days := a.updateDays(u)
					if ln := r.line; ln.day >= 0 && ln.day < len(days) {
						d := days[ln.day]
						return dayHead{feedDayLabel(m, d.date, a.now, false), m.UpdatesChapterCount(d.count)}
					}
					return dayHead{}
				}, func(h dayHead) {
					if h.label != "" {
						head := sectionHead(h.label, h.count, nil).Style(style.Padding(a.pagePad(30, shelfRight, 10, feedPad)))
						cells.addDealt(a, deal, r.key, head)
					}
				})
			default:
				// An open sheet lies over the rows after its own.
				row.Element().Style(style.ZIndex(live(func() int {
					z := 0
					if _, days := a.updateDays(u); r.line.day < len(days) {
						d := days[r.line.day]
						for _, g := range d.groups[min(r.line.from, len(d.groups)):min(r.line.to, len(d.groups))] {
							// The row is made before its cells: sheetOf has a state to follow already.
							if len(g) > 1 {
								z = max(z, u.sheetOf(a.updateSlot(d.date, u.rows[g[0]].manga)).z())
							}
						}
					}
					return z
				})))
				a.feedRow(r.line, r.cols, rowW, func(j int) {
					ui.DynamicOn(func() updateCellKey {
						revision.Get()
						return a.updateCellKey(m, u, r.line.day, j)
					}, func(k updateCellKey) {
						if k.m == nil {
							return
						}
						favs, days := a.updateDays(u)
						d := days[r.line.day]
						a.updateRowView(u, d.date, d.groups[j], favs, a.now, cells, deal)
					})
				})
			}
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.TrackScroll(scroll)
		// A sheet reaches further down than its row, and stays while only that part shows.
		list.Keep(func() (keep []int) {
			for slot, s := range u.open {
				if i, ok := ui.Untrack(sheetRows.Get)[slot]; ok && ui.Untrack(s.shown) {
					keep = append(keep, i)
				}
			}
			return keep
		})
		u.list.jump = func(i int, al style.Alignment) { list.ScrollTo(i, al) }
		u.list.first = func() int { f, _ := list.Visible(); return f }
		u.list.visible = func() (int, int) {
			f, e := list.Visible()
			if e > f {
				return f, e - 1
			}
			return -1, -1
		}
	})
}

// sheetTail is the room the end of the page needs for the sheets there to scroll into view.
func (u *updates) sheetTail(rows []updateListRow, at map[string]int) (tail float32) {
	for slot, i := range at {
		s := u.sheetOf(slot)
		if !s.shown() {
			continue
		}
		below := float32(feedFootH)
		for j := len(rows) - 2; j > i; j-- {
			if rows[j].kind == 3 {
				below += feedRowH
			}
			if below > sheetRowsH+sheetPad+sheetBelow {
				break
			}
		}
		need := max(s.rowsH+sheetBelow-below, 0)
		if !s.open.Get() {
			need *= clamp01(s.pose.Get())
		}
		tail = max(tail, need)
	}
	return tail
}

func (a *app) updatesNote(u *updates) {
	c := ui.Current()
	note := ui.Column().Style(style.Padding(a.pagePad(56, shelfRight, 0, feedPad)))
	if u.err != nil {
		note.Children(func() { a.loadFailed(u) })
		return
	}
	note.Style(style.Gap(6)).Children(func() {
		emptyBlock(locales.In(c.Locale()).UpdatesEmpty(), "")
	})
}

func (a *app) loadFailed(u *updates) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(style.Gap(14), style.Align(style.Start)).Children(func() {
		failBlock(m.UpdatesLoadFailed(u.err(m)), act(func() {
			if u.loading {
				return
			}
			if u.errNext {
				a.loadUpdates(u, true, updatesPage)
				return
			}
			a.loadUpdates(u, false, max(updatesPage, u.raw))
		}))
	})
}

func (a *app) updatesBar() {
	u := a.updates
	if u == nil {
		return
	}
	a.floatIslandLive("updates-island", live(func() bool { return u.bar.stuck(&u.list) }), func() { a.updatesIsland(u) })
}

func (a *app) updatesIsland(u *updates) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Row().Style(style.Height(barBtn), style.Padding(0, 10, 0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(live(func() style.Color {
			if a.live {
				return t.Success
			}
			return glassMuted()
		})))
		ui.Text(m.NavUpdates()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
		ui.Show(live(func() bool { return a.job != nil && a.job.running }), func() {
			ui.Text(live(func() string {
				if a.job == nil {
					return ""
				}
				return m.UpdatesCheckProgress(a.job.done, a.job.total)
			})).Style(style.FontSize(fontSmall), style.TextColor(glassMuted()), style.FontFeatures("tnum"), style.SingleLine(true))
		})
	})
	running := live(func() bool { return a.job != nil && a.job.running })
	label := live(func() string {
		if running() {
			return m.UpdatesChecking()
		}
		return m.UpdatesCheck()
	})
	fg := live(func() style.Color {
		if running() {
			return glassMuted()
		}
		return t.AccentText
	})
	checkHov := ui.NewSignal(false)
	check := ui.ButtonBase().Key("updates-check-island").Label(label).Disabled(running).Style(
		style.Height(barBtn), style.Padding(0, 14), style.Gap(6), style.Radius(barBtn/2), style.NoShrink(true), style.TextColor(fg),
	)
	check.OnHover(checkHov.Set)
	ui.Show(running, func() {
		check.Style(style.Background(style.Transparent))
	})
	ui.Show(live(func() bool { return !running() }), func() {
		solidFace(check, t.Accent, barBtn/2)
	})
	check.Children(func() {
		ui.DynamicOn(running, func(r bool) {
			c := t.AccentText
			if r {
				c = glassMuted()
			}
			animIcon(iconRefresh, 15, iconAnimOpts{Hovered: func() bool { return checkHov.Get() }, Color: c, Disabled: r})
		})
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(fg))
	}).OnClick(act(a.checkUpdates))
	islandBackToTop(func() { u.bar.scrollTop(&u.list) })
}

func (a *app) updatesStatus(u *updates) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	ui.Row().Style(style.MinWidth(0), style.Height(ctrlH), style.Gap(8), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
		ui.Show(live(func() bool { return a.job != nil && a.job.running }), func() {
			ui.Text(live(func() string {
				if a.job == nil {
					return ""
				}
				return m.UpdatesCheckProgress(a.job.done, a.job.total)
			})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
			ui.Show(live(func() bool { return a.job != nil && a.job.total > 0 }), func() {
				ui.ProgressBar(live(func() float64 {
					if a.job == nil || a.job.total == 0 {
						return 0
					}
					return float64(a.job.done) / float64(a.job.total)
				})).Label(m.UpdatesProgressLabel()).Style(
					style.Width(140), style.Height(4), style.Radius(2), style.NoShrink(true), style.Margin(0, 0, 0, 2), style.Background(trackColor(t)),
				)
			})
		})
		ui.Show(live(func() bool { return (a.job == nil || !a.job.running) && u.lastCheck > 0 }), func() {
			ui.Text(live(func() string {
				return m.UpdatesLastCheck(ago(m, time.Unix(u.lastCheck, 0), c.Now()))
			})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			// Refresh the relative time each minute while a last-check time is available.
			ui.Effect(func() {
				_ = live(func() int64 { return u.lastCheck })()
				cancel := c.After(time.Minute, touch)
				ui.OnCleanup(cancel)
			})
		})
	})
}

func (a *app) updatesCheck() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	running := live(func() bool { return a.job != nil && a.job.running })
	label := live(func() string {
		if running() {
			return m.UpdatesChecking()
		}
		return m.UpdatesCheck()
	})
	fg := live(func() style.Color {
		if running() {
			return glassMuted()
		}
		return t.AccentText
	})
	checkHov := ui.NewSignal(false)
	check := ui.ButtonBase().Key("updates-check").Label(label).Disabled(running).Style(
		style.Height(ctrlH), style.Padding(0, 16, 0, 13), style.Gap(7), style.Radius(ctrlR), style.NoShrink(true), style.TextColor(fg),
	)
	check.OnHover(checkHov.Set)
	ui.Show(running, func() {
		glassFace(check, style.Transparent).Style(style.Background(style.Transparent))
	})
	ui.Show(live(func() bool { return !running() }), func() {
		solidFace(check, t.Accent, ctrlR)
	})
	check.Children(func() {
		ui.DynamicOn(running, func(r bool) {
			c := t.AccentText
			if r {
				c = glassMuted()
			}
			animIcon(iconRefresh, 15, iconAnimOpts{Hovered: func() bool { return checkHov.Get() }, Color: c, Disabled: r})
		})
		ui.Text(label).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(fg))
	}).OnClick(act(a.checkUpdates))
}

func (a *app) updateRowView(u *updates, date time.Time, g []int, favs map[int]bool, now time.Time, cells glides[string], deal *gridDeal) {
	c := ui.Current()
	first := u.rows[g[0]]
	day := feedDayLabel(locales.In(c.Locale()), date, now, false)
	m, title := a.updateRowManga(first)
	slot := a.updateSlot(date, first.manga)
	at := time.Unix(first.fetched, 0).In(now.Location()).Format("15:04")
	fav := favs[m.id]
	cell := feedCell(slot)
	cells.addDealt(a, deal, slot, cell)
	cell.Children(func() {
		if len(g) == 1 {
			a.updateSingle(u, day, a.feedChapterAt(u, g[0]), m, title, slot, at, fav)
		} else {
			a.updateGroup(u, cell, day, g, m, title, slot, at, fav)
		}
	})
}

// updateRowManga is the entry a row of the feed shows for its first chapter.
func (a *app) updateRowManga(first update) (*manga, string) {
	m, title := a.mangaRef(first.manga, first.title, ""), first.title
	// For a grouped work, the title, cover, View Details action, favorite star, and marks come from the preferred source, as on the library card.
	if card := a.shelfWorks[first.manga]; card != nil && card.work.multi() {
		m = a.shelfWorkSource(card)
		title = m.title
	}
	return m, title
}

// updateCellKey is what a cell of the feed shows, so that the cell is
// remade only when that changes; covers and the queue bind their own. m is
// nil where the line has no such cell.
type updateCellKey struct {
	m        *manga
	title    string
	day      string
	fav      bool
	chapters string
}

func (a *app) updateCellKey(msg locales.Messages, u *updates, day, j int) updateCellKey {
	favs, days := a.updateDays(u)
	if day < 0 || day >= len(days) || j < 0 || j >= len(days[day].groups) {
		return updateCellKey{}
	}
	d := days[day]
	g := d.groups[j]
	m, title := a.updateRowManga(u.rows[g[0]])
	var b strings.Builder
	for _, k := range g {
		fmt.Fprintf(&b, "%v\n", a.feedChapterAt(u, k))
	}
	label := d.date.Format(time.DateOnly) + " " + a.now.Location().String() + " " + feedDayLabel(msg, d.date, a.now, false)
	return updateCellKey{m, title, label, favs[m.id], b.String()}
}

// loadErrKey tells whether a load failed, and how the failure reads.
type loadErrKey struct {
	failed bool
	text   string
}

func (u *updates) errKey(m locales.Messages) loadErrKey {
	if u.err == nil {
		return loadErrKey{}
	}
	return loadErrKey{true, u.err(m)}
}

// groupSources lists distinct chapter source names in encounter order. With only one, omit the source from member rows.
func groupSources(chs []feedChapter) []string {
	var out []string
	for _, ch := range chs {
		for _, s := range ch.sources {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

func (a *app) updateMenuItems(m *manga) func() []menuItem {
	c := ui.Current()
	return func() []menuItem {
		return append([]menuItem{detailItem(locales.In(c.Locale()).UpdatesViewDetails(), func() { a.openDetailFrom(m, sectionUpdate) })}, a.feedShelfItems(m.id)...)
	}
}

func (a *app) updateMenu(row ui.Element, slot, title string, m *manga) {
	c := ui.Current()
	a.rowMenu(row, slot, locales.In(c.Locale()).CommonItemActions(title), a.updateMenuItems(m))
}

func (a *app) updateMenuKeys(e, focus ui.Element, slot, title string, m *manga) {
	c := ui.Current()
	a.rowMenuKeys(e, focus, slot, locales.In(c.Locale()).CommonItemActions(title), a.updateMenuItems(m))
}

func (a *app) updateSingle(u *updates, day string, ch feedChapter, m *manga, title, slot, at string, fav bool) {
	c := ui.Current()
	msg := locales.In(c.Locale())
	state := msg.UpdatesRead()
	if !ch.read {
		state = msg.UpdatesUnread()
	}
	hov := ui.NewSignal(false)
	row := feedHead(accessibleListItem(msg.UpdatesEntryLabel(title, ch.name, state, day, at)))
	menuOpen := a.rowMenuOpen(slot)
	a.updateMenu(row, slot, title, m)
	row.OnHover(hov.Set)
	row.Style(style.Background(func() style.Color {
		if hov.Get() || row.FocusWithin() || menuOpen() {
			return rowHover
		}
		return style.Transparent
	}))
	show := func() bool { return hov.Get() || row.FocusWithin() || menuOpen() }
	row.Children(func() {
		a.feedCover(m, sectionUpdate, slot)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			feedTitleRow(!ch.read, fav, title, ch.read)
			ui.Show(live(func() bool { return u.opening == ch.id }), func() {
				feedLine2(msg.CommonOpening(), false)
			})
			ui.Show(live(func() bool { return u.opening != ch.id }), func() {
				feedLine2(ch.name, !ch.read)
			})
			feedMeta(joinDot(strings.Join(ch.sources, msg.BrowseListSeparator()), at))
		})
		a.updateActions(ch, show, style.Palette.TextMuted)
	})
	row.OnClick(act(func() { a.readUpdate(u, ch.update) }))
	a.updateEntry(ch, row)
}

func (a *app) updateGroup(u *updates, cell ui.Element, day string, g []int, m *manga, title, slot, at string, fav bool) {
	c := ui.Current()
	unread := 0
	chs := make([]feedChapter, len(g))
	for i, k := range g {
		chs[i] = a.feedChapterAt(u, k)
		if !chs[i].read {
			unread++
		}
	}
	s := u.sheetOf(slot)
	open := s.open
	t := ui.Untrack(c.Theme)
	// The page's muted inks are too faint on the glass of the sheet.
	onGlass := func(ink style.Color) func() style.Color {
		glass := panelMuted()
		return func() style.Color { return ink.Mix(glass, clamp01(s.pose.Get()*4)) }
	}
	muted, faint := onGlass(t.TextMuted), onGlass(faintText(t))
	dot, titleInk := s.dot(0, unread == 0, t.Text, t.TextMuted)
	line2 := func(text string) {
		line := ui.Text(text).Style(style.FontSize(fontBody), style.TextColor(muted), style.SingleLine(true), style.MinWidth(0))
		if unread > 0 {
			line.Style(style.TextColor(t.Text))
		}
	}
	msg := locales.In(c.Locale())
	summary := groupSummary(msg, u, g, unread)
	chapters := msg.UpdatesChapterCount(len(g))
	expandedSummary := chapters
	if unread > 0 && unread < len(g) {
		expandedSummary = joinDot(chapters, msg.UpdatesGroupUnread(unread))
	}
	label := msg.UpdatesGroupLabel(title, chapters, day, at)
	if unread > 0 {
		label = msg.UpdatesGroupUnreadLabel(title, chapters, unread, day, at)
	}
	sources := groupSources(chs)
	menuOpen := a.rowMenuOpen(slot)
	hov := ui.NewSignal(false)
	head := func() {
		var coverBtn ui.Element
		_, parts := accessibleCollapsibleHead(open, label, collapsibleHeadSpec{
			rowStyle: func(row ui.Element) {
				row.OnHover(hov.Set)
				row.Style(
					style.Radius(feedItemR),
					style.Background(func() style.Color {
						if !s.shown() && (hov.Get() || row.FocusWithin() || menuOpen()) {
							return rowHover
						}
						return style.Transparent
					}),
				)
			},
			triggerStyle: func(trigger ui.Element) {
				feedHead(trigger)
				a.updateMenu(trigger, slot, title, m)
			},
			triggerBody: func(ui.Element) {
				// Reserve the exact slot of the sibling cover button rendered in overlay.
				ui.Box().Style(style.Width(feedCoverW), style.Height(feedCoverH), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						dot()
						if fav {
							favoriteMark()
						}
						feedTitle(title, false).Style(style.TextColor(titleInk))
					})
					ui.Show(live(func() bool { return !open.Get() }), func() { line2(summary) })
					ui.Show(open.Get, func() { line2(expandedSummary) })
					feedMetaInk(joinDot(strings.Join(sources, msg.BrowseListSeparator()), at), faint)
				})
				animIcon(iconChevronDown, 22, iconAnimOpts{
					Hovered: hov.Get, Active: open.Get, Color: style.Palette.TextMuted,
				}).Style(
					style.Width(22), style.Height(22), style.NoShrink(true),
					style.Rotate(func() float32 { return 180 * s.pose.Get() }),
				)
			},
			overlay: func(ui.Element) {
				ui.Box().Style(style.Position(style.Absolute), style.Left(feedPad), style.Top((feedRowH-feedCoverH)/2)).Children(func() {
					coverBtn = a.feedCoverBadged(m, sectionUpdate, slot, func(bc badgeCover) {
						// The open sheet lists the chapters, and its head says how many.
						gone := func() float32 { return clamp01(s.pose.Get() * 3) }
						bc.count(msg.UpdatesCountBadge(len(g))).Style(
							style.Opacity(func() float32 { return 1 - gone() }), style.Scale(func() float32 { return 1 - gone()/4 }),
						)
					})
				})
			},
		})
		s.head = parts.Trigger
		a.updateMenuKeys(coverBtn, parts.Trigger, slot, title, m)
	}
	a.feedSheetBox(u.sheets, s, cell, len(chs), head, func(i int) { a.updateNested(u, s, chs[i], len(sources) > 1) })
}

// updateNested renders a chapter within a group's sheet, adding its source before the timestamp when the group spans sources.
func (a *app) updateNested(u *updates, s *feedSheet, ch feedChapter, withSource bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	muted := panelMuted()
	msg := locales.In(c.Locale())
	state := msg.UpdatesRead()
	if !ch.read {
		state = msg.UpdatesUnread()
	}
	at := time.Unix(ch.fetched, 0).Format("15:04")
	hov := ui.NewSignal(false)
	dot, ink := s.dot(ch.id, ch.read, t.Text, muted)
	// Include the work title in the screen-reader label to distinguish chapters with the same name.
	row := accessibleListItem(msg.UpdatesNestedLabel(ch.title, ch.name, state)).Key(ch.id)
	row.Style(
		style.Height(sheetRowH), style.Padding(0, 4, 0, sheetTextX), style.Radius(sheetRowR), style.Align(style.Center), style.Justify(style.Start),
		style.Background(func() style.Color {
			if hov.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	row.OnHover(hov.Set)
	show := func() bool { return hov.Get() || row.FocusWithin() }
	meta := func(text string) { feedMetaInk(text, func() style.Color { return muted }) }
	row.Children(func() {
		// Keep the chapter name, optional source, and time on one line, with the unread dot in the gutter before them.
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(12), style.Align(style.Center)).Children(func() {
			dot()
			// Let the name take the remaining width so the source and time stay aligned on the right regardless of name length.
			ui.Text(ch.name).Style(style.FontSize(fontBody), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0), style.Grow(1), style.TextColor(ink))
			ui.Show(live(func() bool { return u.opening == ch.id }), func() {
				meta(msg.CommonOpening())
			})
			ui.Show(live(func() bool { return u.opening != ch.id }), func() {
				if withSource {
					meta(joinDot(strings.Join(ch.sources, msg.BrowseListSeparator()), at))
				} else {
					meta(at)
				}
			})
		})
		a.updateActions(ch, show, muted)
	}).OnClick(act(func() { a.readUpdate(u, ch.update) }))
	a.updateEntry(ch, row)
}

// groupSummary lists one chapter name or up to three short ones; otherwise it shows the latest chapter and a count.
// The dot suffices when all chapters are unread. Show an unread count only when some have been read.
// Rows that build could not unite, such as a source's repeated upload of a chapter, still share one name here.
func groupSummary(msg locales.Messages, u *updates, g []int, unread int) string {
	var shown []update
	for _, k := range g {
		if r := u.rows[k]; !slices.ContainsFunc(shown, func(s update) bool { return sameChapter(s, r) }) {
			shown = append(shown, r)
		}
	}
	out := msg.UpdatesGroupSummary(shown[0].name, len(shown))
	if len(shown) <= groupListMax {
		names := make([]string, len(shown))
		for i, r := range shown {
			names[i] = r.name
		}
		if list := strings.Join(names, msg.BrowseListSeparator()); len(shown) == 1 || utf8.RuneCountInString(list) <= groupListRunes {
			out = list
		}
	}
	if unread > 0 && unread < len(g) {
		out = joinDot(out, msg.UpdatesGroupUnread(unread))
	}
	return out
}

// sameChapter reports whether two entries name the same chapter; see copyKeyOf.
func sameChapter(a, b update) bool {
	x, ok := copyKeyOf(a)
	y, ok2 := copyKeyOf(b)
	return a.manga != b.manga && ok && ok2 && x == y
}

const (
	groupListMax   = 3
	groupListRunes = 24 // Use the count form past this limit, leaving room for the partial-unread count.
)

// As in the web client, mark read/unread shows on hover or focus but always reserves space. Download stays visible, with progress or a check in its place as applicable.
func (a *app) updateActions(ch feedChapter, hover func() bool, ink style.Color) {
	c := ui.Current()
	msg := locales.In(c.Locale())
	tip, icon := msg.UpdatesMarkRead(), iconBookCheck
	ids := []int{ch.id}
	if ch.read {
		tip, icon, ids = msg.UpdatesMarkUnread(), iconBookOpen, ch.started
		if len(ids) > 1 {
			tip = msg.DetailMarkUnreadVersions(len(ids))
		}
	}
	// Include the work and chapter names for screen readers because several rows can expose the same action.
	mark := feedIconButton("mark", msg.UpdatesMarkLabel(ch.title, ch.name, tip), tip, icon, ink).Disabled(live(func() bool { return a.libraryWriting }))
	mark.Style(style.Opacity(func() float32 {
		if hover() || mark.Focused() {
			return 1
		}
		return 0
	}))
	mark.OnClick(act(func() {
		a.markChapterIDs(ids, !ch.read, func(err error) { a.fail(a.messages().UpdatesMarkFailed(errorDetail(a.messages(), err))) })
	}))
	ui.Box().Style(style.Width(feedQueueW), style.Height(ctrlH), style.NoShrink(true), style.Align(style.Center), style.Justify(style.End)).Children(func() {
		// Remade only when the state shown changes, not on each poll of the queue.
		type shown struct {
			queued, done, blocked bool
			text                  string
		}
		ui.DynamicOn(live(func() shown {
			q := a.queuedCopy(ch)
			switch {
			case q != nil && q.state != backend.DownloadFinished:
				text := msg.UpdatesQueued()
				switch {
				case a.downloads.pausedState(q.state):
					text = msg.DownloadsStatusPaused()
				case q.state == backend.DownloadFailed:
					text = msg.UpdatesDownloadFailed()
				case q.state == backend.DownloadDownloading:
					text = msg.UpdatesDownloading(int(q.progress * 100))
				}
				return shown{queued: true, text: text}
			case a.updateSaved(ch, q):
				return shown{done: true}
			case !a.canDownloadUpdate(ch):
				return shown{blocked: true}
			}
			return shown{}
		}), func(s shown) {
			switch {
			case s.blocked:
				return
			case s.queued:
				ui.Text(s.text).Style(style.FontSize(fontSmall), style.FontFeatures("tnum"), style.TextColor(ink), style.SingleLine(true))
			case s.done:
				ui.Box().Style(style.Width(ctrlH), style.Height(ctrlH), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Icon(iconCircleCheck).Label(msg.UpdatesDownloaded()).Style(style.Width(18), style.Height(18), style.TextColor(ink))
				})
			default:
				feedIconButton("download", msg.UpdatesEnqueueLabel(ch.title, ch.name), msg.UpdatesDownload(), iconDownloaded, ink).
					Disabled(live(func() bool { return a.downloadBusy() })).
					OnClick(act(func() {
						if a.canDownloadUpdate(ch) {
							a.runDownload(downloadCommand{kind: downloadEnqueue, ids: []int{ch.id}, owners: map[int]int{ch.id: ch.manga}})
						}
					}))
			}
		})
	})
}

func feedIconButton(key, label, tip string, icon *ui.SVG, ink style.Color) ui.Element {
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(tip).Style(
		style.Width(ctrlH), style.Height(ctrlH), style.Radius(ctrlR), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Background(func() style.Color {
			if hov.Get() {
				return rowHover
			}
			return style.Transparent
		}),
	)
	b.OnHover(hov.Set)
	return b.Children(func() {
		animIcon(icon, 18, iconAnimOpts{Hovered: hov.Get, Color: ink})
	})
}

func (a *app) queuedDownload(chapter int) *download {
	if a.downloads == nil {
		return nil
	}
	return a.downloads.byChapter(chapter)
}

// Keep the unread dot's space on read rows so their titles align.
func unreadDot(on bool, size float32) {
	dot := ui.Box().Style(style.Width(size), style.Height(size), style.Radius(size/2), style.NoShrink(true))
	if on {
		dot.Style(style.Background(style.Palette.Text))
	}
}
