package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/diskcache"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Use 「存到本机」 and 「本机副本」 for local copies in the UI to distinguish them from server downloads (downloadcommands.go).
type offlineState struct {
	store   *offline.Store
	jobs    []offlineJob
	queued  map[int]struct{} // Chapter-ID membership index mirroring jobs for O(1) queue checks.
	running bool
	done    int
	total   int

	// While the server is unreachable the queue waits instead of failing chapter by chapter; see offlinequeue.go.
	paused  bool
	probing bool
	noticed bool // The pause was announced and no chapter has been saved since.
	recheck *time.Timer

	shelf []offlineWork
	open  *detail
	note  catalogError
}

func (o *offlineState) hasQueued(chapter int) bool {
	if o == nil {
		return false
	}
	_, ok := o.queued[chapter]
	return ok
}

func (o *offlineState) enqueue(jobs []offlineJob) {
	if len(jobs) == 0 {
		return
	}
	if o.queued == nil {
		o.queued = make(map[int]struct{}, len(jobs))
	}
	o.jobs = append(o.jobs, jobs...)
	for _, j := range jobs {
		o.queued[j.chapter] = struct{}{}
	}
}

func (o *offlineState) finishHead() {
	if len(o.jobs) == 0 {
		return
	}
	delete(o.queued, o.jobs[0].chapter)
	o.jobs[0] = offlineJob{}
	o.jobs = o.jobs[1:]
	if len(o.jobs) == 0 {
		o.jobs = nil
		o.queued = nil
	}
}

func (o *offlineState) clearJobs() {
	o.jobs = nil
	o.queued = nil
}

type offlineJob struct {
	manga, chapter int
	title, name    string
	cover          coverSrc
	snapshot       *offline.Manga // Only the first job for each detail in a new batch carries its snapshot, avoiding duplicate manifest writes.

	// A job that waited out an outage writes listing, shared by its batch, only if the manifest no longer lists the chapter.
	// Rewriting it unconditionally could replace progress made since the job was queued.
	waited  bool
	listing *offline.Manga
	tries   int // Attempts cut off by the connection.
}

type offlineWork struct {
	m     *manga
	saved int
}

var (
	errOfflineFull        = errors.New("offline storage full")
	errOfflineMoveManaged = errors.New("cannot move offline data into a managed app directory")
)

type offlinePageError struct {
	page  int
	cause error
}

func (e offlinePageError) Error() string {
	return fmt.Sprintf("offline page %d: %v", e.page, e.cause)
}

func (e offlinePageError) Unwrap() error { return e.cause }

func offlineErrorText(m locales.Messages, err error) string {
	if errors.Is(err, errOfflineFull) {
		return m.OfflineStorageFull()
	}
	if errors.Is(err, errOfflineMoveManaged) {
		return m.SettingsStorageConflict()
	}
	var page offlinePageError
	if errors.As(err, &page) {
		return m.OfflinePageFailed(page.page, offlineErrorText(m, page.cause))
	}
	return errorDetail(m, err)
}

func offlineStoreErrorDetail(m locales.Messages, err error) (string, bool) {
	var index *offline.IndexDecodeError
	var broken *offline.BrokenMangaError
	switch {
	case errors.As(err, &broken):
		return m.OfflineStoreMangaDamaged(broken.Folder), true
	case errors.As(err, &index):
		return m.OfflineStoreIndexDecodeFailed(errorDetail(m, index.Unwrap())), true
	case errors.Is(err, offline.ErrNoLocation):
		return m.OfflineStoreNoLocation(), true
	case errors.Is(err, offline.ErrMangaNotListed):
		return m.OfflineStoreMangaNotListed(), true
	case errors.Is(err, offline.ErrChapterNotListed):
		return m.OfflineStoreChapterNotListed(), true
	case errors.Is(err, offline.ErrChapterNotSaved):
		return m.OfflineStoreChapterNotSaved(), true
	case errors.Is(err, offline.ErrEmptyPage):
		return m.OfflineStoreEmptyPage(), true
	case errors.Is(err, offline.ErrNoPages):
		return m.ReaderNoPages(), true
	case errors.Is(err, offline.ErrMoveTargetOccupied):
		return m.OfflineStoreMoveTargetOccupied(), true
	case errors.Is(err, offline.ErrMoveTargetBlocked):
		return m.OfflineStoreMoveTargetBlocked(), true
	case errors.Is(err, offline.ErrMoveStageBlocked):
		return m.OfflineStoreMoveStageBlocked(), true
	case errors.Is(err, offline.ErrMoveIntoSelf):
		return m.OfflineStoreMoveIntoSelf(), true
	case errors.Is(err, offline.ErrMoveOwnerMismatch):
		return m.OfflineStoreMoveOwnerMismatch(), true
	}
	return "", false
}

// offlineOwner returns the active account when connected, or the offline shelf's owner when reading offline.
func (a *app) offlineOwner() backend.Account {
	if a.conn != nil {
		return a.account
	}
	if st := a.offStore(); st != nil {
		return st.Owner()
	}
	return backend.Account{}
}

// serverInstance scopes shared cover, page, and upscale caches to the active server or the offline shelf's server.
func (a *app) serverInstance() backend.Instance {
	if a.conn != nil {
		return a.info.Instance
	}
	if st := a.offStore(); st != nil {
		return st.Owner().Instance
	}
	return backend.Instance{}
}

func (a *app) offStore() *offline.Store {
	if a.off == nil {
		return nil
	}
	return a.off.store
}

// holdOpenChapters protects chapters in the reader's page path. Their offline pages are read lazily from disk,
// so Trim and Expire must not remove them while the reader is open. Closing the reader releases this protection.
func (a *app) holdOpenChapters() {
	st := a.offStore()
	if st == nil {
		return
	}
	var ids []int
	if r := a.reader; r != nil {
		for _, s := range r.path {
			ids = append(ids, s.id)
		}
	}
	st.SetOpen(ids)
}

func (a *app) offlineHas(chapter int) bool {
	st := a.offStore()
	return st != nil && st.Has(chapter)
}

func (a *app) offlineQueued(chapter int) bool {
	return a.off.hasQueued(chapter)
}

func offlineManga(d *detail) offline.Manga {
	m := offline.Manga{ID: d.m.id, Title: d.m.title, Author: d.author, LastRead: d.lastRead}
	for _, c := range d.chapters {
		m.Chapters = append(m.Chapters, offline.Chapter{
			ID: c.id, Order: c.order, Name: c.name, Uploaded: c.uploaded,
			LastPage: c.lastPage, Read: c.read, LastReadAt: c.lastReadAt,
		})
	}
	return m
}

func (a *app) saveOffline(d *detail, idx []int) {
	locs := make([]chapterLoc, len(idx))
	for k, i := range idx {
		locs[k] = chapterLoc{d, i}
	}
	a.saveOfflineLocs(locs)
}

// saveOfflineLocs queues local copies. A unified selection can span sources; the first queued chapter for each member detail carries its snapshot.
func (a *app) saveOfflineLocs(locs []chapterLoc) {
	o := a.off
	if a.offlineMoving {
		a.fail(a.messages().OfflineMoving())
		return
	}
	if o == nil || a.conn == nil {
		a.fail(a.messages().OfflineNoStorage())
		return
	}
	var add []offlineJob
	var seen map[int]struct{}
	snaps := map[*detail]*offline.Manga{}
	var damaged map[int]error // Titles checked in this batch; nil means the title can be saved.
	for _, l := range locs {
		d, ch := l.d, l.ch()
		err, checked := damaged[d.m.id]
		if !checked {
			if damaged == nil {
				damaged = map[int]error{}
			}
			err = o.store.CheckManga(d.m.id)
			damaged[d.m.id] = err
			if err != nil {
				// Report once here instead of once for every queued chapter.
				m := a.messages()
				a.fail(m.OfflineSaveFailed(d.m.title, ch.name, offlineErrorText(m, err)))
			}
		}
		if err != nil {
			continue
		}
		if o.store.Has(ch.id) || o.hasQueued(ch.id) {
			continue
		}
		if _, dup := seen[ch.id]; dup {
			continue
		}
		if seen == nil {
			seen = make(map[int]struct{}, len(locs))
		}
		seen[ch.id] = struct{}{}
		job := offlineJob{manga: d.m.id, chapter: ch.id, title: d.m.title, name: ch.name, cover: d.m.coverSrc()}
		if snaps[d] == nil {
			snap := offlineManga(d)
			snaps[d], job.snapshot = &snap, &snap
		}
		job.listing, job.waited = snaps[d], o.paused
		add = append(add, job)
	}
	if len(add) == 0 {
		for _, err := range damaged {
			if err != nil {
				return
			}
		}
		a.say(a.messages().OfflineAlreadySaved())
		return
	}
	o.enqueue(add)
	if o.paused {
		a.noteOfflinePaused(o)
		a.probeOffline(o)
		return
	}
	a.pumpOffline()
}

// Save one chapter at a time because requesting its page list can trigger a server-side fetch from the source.
func (a *app) pumpOffline() {
	o := a.off
	if o == nil || o.running || o.paused || a.conn == nil {
		return
	}
	for len(o.jobs) > 0 && o.jobs[0].waited && o.store.Has(o.jobs[0].chapter) {
		o.finishHead() // The attempt interrupted by a reconnect finished after all.
	}
	if len(o.jobs) == 0 {
		return
	}
	o.running, o.done, o.total = true, 0, 0
	job, st, s, ctx, gen, limit, disk := o.jobs[0], o.store, a.conn, a.sessionCtx, a.gen, a.cfg.offlineLimit(), a.coverCache()
	step := func(done, total int) {
		a.post(func() {
			if gen == a.gen && a.off == o {
				o.done, o.total = done, total
			}
		})
	}
	probe := a.offlineProbe()
	a.later(func() func() {
		err := storeChapter(ctx, s, disk, st, job, limit, step)
		// The error alone cannot tell an unreachable server from one bad chapter, so ask the server.
		down := err != nil && !errors.Is(err, errOfflineFull) && probe(ctx) != nil
		return func() {
			if a.off != o {
				return
			}
			o.running = false
			if down || connectionCut(err) {
				o.jobs[0].tries++
				if o.jobs[0].tries < offlineTries {
					if down {
						a.pauseOffline(o)
					}
					a.pumpOffline()
					return
				}
			}
			o.finishHead()
			if err == nil {
				o.noticed = false
			} else {
				m := a.messages()
				a.fail(m.OfflineSaveFailed(job.title, job.name, offlineErrorText(m, err)))
				if errors.Is(err, errOfflineFull) {
					o.clearJobs() // Drop the rest of the queue on a full store to avoid one error per chapter.
				} else if len(o.jobs) > 0 && o.jobs[0].snapshot == nil {
					o.jobs[0].snapshot = job.snapshot // Pass the snapshot to the next job if it has none; this job may have failed before updating the manifest.
				}
				if down && len(o.jobs) > 0 {
					a.pauseOffline(o)
				}
			}
			a.pumpOffline()
		}
	})
}

const offlinePageFetchWorkers = 4

type fetchedChapterPage struct {
	idx  int
	data []byte
	err  error
}

// fetchAndWriteChapterPages prefetches pages within a bounded sliding window of at most
// offlinePageFetchWorkers in-flight/buffered pages and writes them to w strictly in index order.
// All worker goroutines exit before this function returns so the caller can safely call w.Abort.
func fetchAndWriteChapterPages(ctx context.Context, s backend.Conn, w *offline.Writer, paths []string, step func(done, total int)) error {
	workers := min(offlinePageFetchWorkers, len(paths))
	fetchCtx, cancel := context.WithCancel(ctx)
	jobs := make(chan int, workers)
	results := make(chan fetchedChapterPage, workers)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if err := fetchCtx.Err(); err != nil {
					results <- fetchedChapterPage{idx: idx, err: err}
					continue
				}
				data, err := s.Fetch(fetchCtx, paths[idx])
				results <- fetchedChapterPage{idx: idx, data: data, err: err}
			}
		}()
	}
	defer func() {
		cancel()
		close(jobs)
		wg.Wait()
	}()

	ready := make([]fetchedChapterPage, workers)
	hasReady := make([]bool, workers)
	nextDispatch, nextWrite := 0, 0
	for nextDispatch < workers {
		jobs <- nextDispatch
		nextDispatch++
	}

	for nextWrite < len(paths) {
		slot := nextWrite % workers
		for !hasReady[slot] {
			res := <-results
			sSlot := res.idx % workers
			ready[sSlot] = res
			hasReady[sSlot] = true
		}
		res := ready[slot]
		ready[slot] = fetchedChapterPage{}
		hasReady[slot] = false

		err := res.err
		if err == nil {
			err = w.Add(res.data)
		}
		if err != nil {
			return offlinePageError{page: nextWrite + 1, cause: err}
		}
		nextWrite++
		step(nextWrite, len(paths))
		if nextDispatch < len(paths) {
			jobs <- nextDispatch
			nextDispatch++
		}
	}
	return nil
}

// Cleanup after deletion, expiration, or replay can prune a work that has no saved chapters. Begin registers the writer that protects it.
// Make room and fetch the page list first, then write the snapshot just before Begin. Save the cover only after Begin succeeds.
func storeChapter(ctx context.Context, s backend.Conn, disk *diskcache.Cache, st *offline.Store, job offlineJob, limit int64, step func(done, total int)) error {
	if st.Usage() >= limit && !st.Trim(limit-1, 0) {
		return errOfflineFull
	}
	paths, err := chapterPages(ctx, s, job.chapter)
	if err != nil {
		return err
	}
	snap := job.snapshot
	if job.waited {
		snap = nil
		if st.MangaOf(job.chapter) != job.manga {
			snap = job.listing
		}
	}
	if snap != nil {
		if err := st.PutManga(*snap, time.Now().Unix()); err != nil {
			return err
		}
	}
	w, err := st.Begin(job.manga, job.chapter)
	if err != nil {
		return err
	}
	if job.cover.path != "" && !st.HasCover(job.manga) {
		// A cover is optional artwork for the offline shelf; a cover failure does not fail the chapter save.
		if data, err := readCover(ctx, s, disk, job.cover, func(b []byte) ([]byte, error) { return b, nil }); err == nil {
			st.SaveCover(job.manga, data)
		}
	}
	if len(paths) <= 1 {
		for i, p := range paths {
			data, err := s.Fetch(ctx, p)
			if err == nil {
				err = w.Add(data)
			}
			if err != nil {
				w.Abort()
				return offlinePageError{page: i + 1, cause: err}
			}
			step(i+1, len(paths))
		}
	} else if err := fetchAndWriteChapterPages(ctx, s, w, paths, step); err != nil {
		w.Abort()
		return err
	}
	if err := w.Commit(time.Now().Unix()); err != nil {
		return err
	}
	if !st.Trim(limit, job.chapter) {
		st.Delete(job.chapter)
		return errOfflineFull
	}
	return nil
}

func (a *app) askDeleteOffline(ids []int) {
	if a.offStore() == nil || len(ids) == 0 {
		return
	}
	if !a.offlineDeleteConfirmed(ids) {
		a.offlineDeleteConfirm = slices.Clone(ids)
		a.offlineDeleteUntil = a.now.Add(removeArm)
		a.sayArm(a.messages().DetailDeleteLocalCopyConfirmation(), toastDelete)
		return
	}
	if armedJustNow(a.now, a.offlineDeleteUntil) {
		a.offlineDeleteUntil = a.now.Add(removeArm)
		return
	}
	a.deleteOffline(ids)
}

func (a *app) offlineDeleteConfirmed(ids []int) bool {
	return len(ids) > 0 && slices.Equal(a.offlineDeleteConfirm, ids) && a.now.Before(a.offlineDeleteUntil)
}

func (a *app) deleteOffline(ids []int) {
	a.offlineDeleteConfirm = nil
	st := a.offStore()
	if st == nil || len(ids) == 0 {
		return
	}
	a.later(func() func() {
		err := st.Delete(ids...)
		return func() {
			if err != nil {
				m := a.messages()
				a.fail(m.OfflineDeleteFailed(offlineErrorText(m, err)))
			}
		}
	})
}

// Refresh the stored chapter list and progress for a work already tracked by the offline store.
func (a *app) offlineSeen(d *detail) {
	st := a.offStore()
	if st == nil || !st.Tracks(d.m.id) {
		return
	}
	m := offlineManga(d)
	a.later(func() func() {
		if err := st.PutManga(m, time.Now().Unix()); err != nil {
			return func() {
				m := a.messages()
				a.fail(m.OfflineManifestUpdateFailed(offlineErrorText(m, err)))
			}
		}
		return nil
	})
}

func (a *app) offlineExpire() {
	st, days := a.offStore(), a.cfg.OfflineExpireDays
	if st == nil || days <= 0 {
		return
	}
	before := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	a.later(func() func() {
		// Log background expiration failures without showing a notification.
		if _, err := st.Expire(before); err != nil {
			log.Printf("Could not remove expired offline chapters: %v", err)
		}
		return nil
	})
}

// For an offline page list, only len(paths) is meaningful; page bytes come from the local copy.
type pageList struct {
	paths []string
	local bool
}

func (a *app) pageLoader() func(ctx context.Context, chapter int) (pageList, error) {
	s, st := a.conn, a.offStore()
	return func(ctx context.Context, chapter int) (pageList, error) {
		if st != nil {
			if n := st.Pages(chapter); n > 0 {
				return pageList{paths: make([]string, n), local: true}, nil
			}
		}
		if s == nil {
			return pageList{}, catalogError(locales.Messages.OfflineNoCopyReader)
		}
		paths, err := chapterPages(ctx, s, chapter)
		return pageList{paths: paths}, err
	}
}

// pageFetcher captures the current connection and offline store to read original bytes. processPage decodes and processes them.
func (a *app) pageFetcher() func(ctx context.Context, p page, chapter int) ([]byte, error) {
	s, st := a.conn, a.offStore()
	return func(ctx context.Context, p page, chapter int) ([]byte, error) {
		if !p.local {
			return s.Fetch(ctx, p.path)
		}
		data, err := st.Page(chapter, p.num)
		if err != nil {
			return nil, catalogErrorWithCause{func(msg locales.Messages) string {
				return msg.OfflineCopyReadFailed(offlineErrorText(msg, err))
			}, err}
		}
		return data, nil
	}
}

func (a *app) keepProgress(st *offline.Store, w progress.Write) {
	p := offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: cmp.Or(w.At, time.Now().Unix())}
	if err := st.Record(p, true); err != nil {
		a.progressFailed(w, err)
		return
	}
	a.progressSaved(w.Chapter)
	ds := a.liveDetails()
	if a.off != nil && a.off.open != nil && !slices.Contains(ds, a.off.open) {
		ds = append(ds, a.off.open)
	}
	for _, d := range ds {
		applyChapterChange(d, []int{w.Chapter}, w.At, func(c *chapter) {
			c.lastPage, c.read, c.lastReadAt = w.Page, c.read || w.Read, p.At
		})
	}
}

// replay leaves a server-read chapter alone. Otherwise apply local completion, or a page-only update if it advances the server position.
func replay(p offline.Progress, serverRead bool, serverPage int) (progress.Write, bool) {
	switch {
	case serverRead:
		return progress.Write{}, false
	case p.Read:
		return progress.Write{Chapter: p.Chapter, Page: p.Page, Read: true}, true
	case p.Page > serverPage:
		return progress.Write{Chapter: p.Chapter, Page: p.Page}, true
	}
	return progress.Write{}, false
}

const offlineSyncDetailConcurrency = 4

type offlineSyncAccountGuard struct {
	ch   chan struct{}
	refs int
}

func (a *app) retainOfflineSyncGuard(account backend.Account) *offlineSyncAccountGuard {
	a.offlineSyncMu.Lock()
	defer a.offlineSyncMu.Unlock()
	if a.offlineSyncGuards == nil {
		a.offlineSyncGuards = make(map[backend.Account]*offlineSyncAccountGuard)
	}
	g := a.offlineSyncGuards[account]
	if g == nil {
		g = &offlineSyncAccountGuard{ch: make(chan struct{}, 1)}
		a.offlineSyncGuards[account] = g
	}
	g.refs++
	return g
}

func (a *app) releaseOfflineSyncGuard(account backend.Account, g *offlineSyncAccountGuard) {
	a.offlineSyncMu.Lock()
	defer a.offlineSyncMu.Unlock()
	g.refs--
	if g.refs == 0 && a.offlineSyncGuards[account] == g {
		delete(a.offlineSyncGuards, account)
	}
}

func (a *app) syncOffline() {
	st, s, ctx := a.offStore(), a.conn, a.sessionCtx
	// Replay only to the account that owns the offline store. Reusing an address with a different server or account does not make chapter IDs interchangeable.
	if st == nil || s == nil || st.Owner() != a.account {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if a.offlineSyncing {
		a.offlineSyncAgain = true
		return
	}
	a.offlineSyncing = true
	a.offlineSyncAgain = false
	account, gen, turn, replays := a.account, a.gen, a.progressLock(), a.replayState()
	// send reports whether the server accepted a completion. Check the queue and settle under the write turn: a reader save may supersede p before or after the server write.
	send := func(p offline.Progress, w progress.Write) (int, bool) {
		if turn.take(ctx) != nil {
			return 0, false
		}
		defer turn.release()
		if !st.Queued(p) {
			return 0, false
		}
		replays.begin(w.Chapter)
		u, err := s.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
		if err != nil {
			replays.abort(w.Chapter)
			return 0, false
		}
		seq := replays.savedWrite(w.Chapter)
		if err := st.Settle(p); err != nil {
			log.Printf("Could not settle offline progress: %v", err)
		}
		// Post before giving up the turn so the UI applies results in the order the server did.
		a.post(func() {
			if gen != a.gen {
				return
			}
			a.savedAt(u, []int{w.Chapter}, p.At, func(c *chapter) {
				c.lastPage, c.lastReadAt = w.Page, p.At
				c.read = c.read || w.Read
			})
			replays.markApplied(w.Chapter, seq)
		})
		return u.Manga, w.Read
	}
	a.later(func() func() {
		if ctx.Err() != nil {
			return func() {
				a.offlineSyncing = false
				a.offlineSyncAgain = false
			}
		}
		guard := a.retainOfflineSyncGuard(account)
		defer a.releaseOfflineSyncGuard(account, guard)
		select {
		case guard.ch <- struct{}{}:
		case <-ctx.Done():
			return func() {
				a.offlineSyncing = false
				a.offlineSyncAgain = false
			}
		}
		defer func() { <-guard.ch }()
		finished := runOfflineSync(ctx, st, s, send)
		return func() {
			a.offlineSyncing = false
			if len(finished) > 0 {
				a.syncTrackProgressMany(finished)
			}
			if a.offlineSyncAgain {
				a.offlineSyncAgain = false
				if ctx.Err() == nil {
					a.syncOffline()
				}
			}
		}
	})
}

func runOfflineSync(
	ctx context.Context,
	st *offline.Store,
	s backend.Conn,
	send func(offline.Progress, progress.Write) (int, bool),
) []int {
	byManga := st.PendingByManga()
	if len(byManga) == 0 {
		return nil
	}
	var toSettle []offline.Progress
	defer func() {
		if len(toSettle) > 0 {
			if err := st.SettleMany(toSettle); err != nil {
				log.Printf("Could not settle offline progress: %v", err)
			}
		}
	}()
	if orphans := byManga[0]; len(orphans) > 0 {
		// Drop the matching queued entry if the local manifest can no longer identify its manga; retain any newer update.
		toSettle = append(toSettle, orphans...)
		delete(byManga, 0)
	}
	if len(byManga) == 0 {
		return nil
	}

	mangaIDs := make([]int, 0, len(byManga))
	for manga := range byManga {
		mangaIDs = append(mangaIDs, manga)
	}
	if len(mangaIDs) > 1 {
		slices.Sort(mangaIDs)
	}

	var finished []int
	processManga := func(manga int, r backend.MangaDetail) {
		ps := byManga[manga]
		var chapByID map[int]int
		if len(ps) > 1 {
			chapByID = make(map[int]int, len(r.Chapters))
			for idx, n := range r.Chapters {
				if _, exists := chapByID[n.ID]; !exists {
					chapByID[n.ID] = idx
				}
			}
		}
		for _, p := range ps {
			if ctx.Err() != nil {
				break
			}
			var k int
			if chapByID != nil {
				var found bool
				k, found = chapByID[p.Chapter]
				if !found {
					k = -1
				}
			} else {
				k = slices.IndexFunc(r.Chapters, func(n backend.Chapter) bool { return n.ID == p.Chapter })
			}
			if k < 0 {
				toSettle = append(toSettle, p)
				continue
			}
			n := r.Chapters[k]
			w, ok := replay(p, n.Read, n.LastPage)
			if !ok {
				toSettle = append(toSettle, p)
				continue
			}
			// For Suwayomi, load the page list if the page count is zero, and keep the progress queued if loading fails. Shiki skips this prerequisite.
			if n.Pages == 0 && s.Kind() == backend.Suwayomi {
				if _, err := chapterPages(ctx, s, p.Chapter); err != nil {
					continue
				}
			}
			if id, read := send(p, w); read && !slices.Contains(finished, id) {
				finished = append(finished, id)
			}
		}
	}

	if len(mangaIDs) == 1 {
		if ctx.Err() == nil {
			if r, err := s.MangaDetail(ctx, mangaIDs[0], false); err == nil {
				processManga(mangaIDs[0], r)
			}
		}
		return finished
	}

	type detailResult struct {
		manga  int
		detail backend.MangaDetail
	}
	var nextIdx atomic.Int64
	workers := min(offlineSyncDetailConcurrency, len(mangaIDs))
	results := make(chan detailResult, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
				i := int(nextIdx.Add(1) - 1)
				if i >= len(mangaIDs) {
					return
				}
				manga := mangaIDs[i]
				r, err := s.MangaDetail(ctx, manga, false)
				if err != nil {
					continue
				}
				select {
				case results <- detailResult{manga: manga, detail: r}:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return finished
		case res, ok := <-results:
			if !ok {
				wg.Wait()
				return finished
			}
			if ctx.Err() != nil {
				wg.Wait()
				return finished
			}
			processManga(res.manga, res.detail)
		}
	}
}

func (a *app) home() screen {
	if a.conn == nil {
		return screenOffline
	}
	return screenMain
}

type offlineCoverJob struct {
	m    *manga
	maxW int
}

// Reuse a bounded pool of offline cover workers for the session; resetSession cancels their context.
func (a *app) startOfflineCoverWorkers(st *offline.Store) {
	if st == nil || a.offlineCoverJobs != nil {
		return
	}
	ctx, gen := a.sessionCtx, a.gen
	jobs := make(chan offlineCoverJob, coverQueue)
	a.offlineCoverJobs = jobs
	for range coverWorkers {
		a.coverWork.Add(1)
		go func() {
			defer a.coverWork.Done()
			for {
				var j offlineCoverJob
				select {
				case <-ctx.Done():
					return
				case j = <-jobs:
				}
				if ctx.Err() != nil {
					return
				}
				data, err := st.Cover(j.m.id)
				if ctx.Err() != nil {
					return
				}
				var c decodedCover
				if err == nil {
					c, err = makeCover(data, j.maxW)
				}
				if ctx.Err() != nil {
					return
				}
				a.postCover(func() {
					if gen != a.gen {
						return
					}
					j.m.coverPending = max(0, j.m.coverPending-1)
					if a.off == nil || a.off.store != st {
						return
					}
					if err != nil {
						j.m.coverFailed = true
						return
					}
					j.m.coverFailed = false
					if j.maxW > j.m.coverPx {
						j.m.coverPx = j.maxW
					}
					j.m.hue, j.m.sat, j.m.tinted, j.m.palette = c.hue, c.sat, c.tinted, c.palette
					a.replaceCover(j.m, c.bmp, c.size)
					a.noteOpaque(c)
				})
			}
		}()
	}
}

func (a *app) resumeOfflineCovers(o *offlineState) {
	if o == nil || o.store == nil {
		return
	}
	reset := func(m *manga) {
		if m == nil {
			return
		}
		// resetSession clears a.covers/a.coverBytes; drop any bitmap no longer tracked in the budget
		// so visible covers reload through the worker pool and re-register their size and opacity.
		if m.image != nil && a.covers[m.image] == nil {
			m.image = nil
		}
		if m.image == nil {
			m.requested, m.coverFailed, m.coverPx, m.coverPending = false, false, 0, 0
		} else {
			m.coverPending = 0
		}
	}
	for _, w := range o.shelf {
		reset(w.m)
	}
	if o.open != nil {
		reset(o.open.m)
	}
	a.startOfflineCoverWorkers(o.store)
}

func (a *app) showOffline(st *offline.Store, why catalogError) {
	// Entering the offline shelf ends the online session. While a reconnect probe runs, the main view and old connection can still be active.
	// Invalidate polling started during that probe so it cannot run after the connection is cleared.
	a.resetSession()
	o := &offlineState{store: st, note: why}
	for _, m := range st.Mangas() {
		w := offlineWork{m: &manga{id: m.ID, title: m.Title, author: m.Author, offlineCover: st.HasCover(m.ID)}}
		for _, c := range m.Chapters {
			if c.Saved() {
				w.saved++
			}
		}
		o.shelf = append(o.shelf, w)
	}
	a.conn, a.off = nil, o
	a.noteOfflineDamage(st)
	a.syncWidgetStatus()
	a.screen, a.authProblem = screenOffline, nil
	a.offlineExpire()
	a.startOfflineCoverWorkers(st)
}

func (a *app) openOfflineWork(w offlineWork) {
	o := a.off
	for _, m := range o.store.Mangas() {
		if m.ID != w.m.id {
			continue
		}
		d := &detail{m: w.m, author: m.Author, lastRead: m.LastRead}
		for _, c := range m.Chapters {
			d.chapters = append(d.chapters, chapter{
				id: c.ID, order: c.Order, name: c.Name, number: -1, uploaded: c.Uploaded, pages: c.Pages,
				lastPage: c.LastPage, read: c.Read, lastReadAt: c.LastReadAt,
			})
		}
		o.open, a.authProblem = d, nil
	}
}

func (a *app) offlineNext(d *detail) (int, detailReadAction) {
	i, action := nextToReadAction(d.chapters, d.lastRead)
	if i < 0 || a.offlineHas(d.chapters[i].id) {
		return i, action
	}
	for k := i + 1; k < len(d.chapters); k++ {
		if a.offlineHas(d.chapters[k].id) {
			return k, action
		}
	}
	for k := i - 1; k >= 0; k-- {
		if a.offlineHas(d.chapters[k].id) {
			return k, detailReadActionRestart
		}
	}
	return -1, detailReadActionNone
}

func sizeText(m locales.Messages, n int64) string {
	switch {
	case n >= 1<<30:
		return m.OfflineSizeGB(strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64))
	case n >= 1<<20:
		return m.OfflineSizeMB(strconv.FormatFloat(float64(n)/(1<<20), 'f', 0, 64))
	case n > 0:
		return m.OfflineSizeUnderMB()
	}
	return m.OfflineSizeMB("0")
}

func (a *app) offlineView() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ui.Shortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
	ui.Show(live(func() bool { return a.off != nil && a.off.open != nil }), func() {
		ui.Shortcut(0, ui.KeyEscape, act(func() {
			if a.off != nil {
				a.off.open = nil
			}
		}))
		onBack(func() {
			if a.off != nil {
				a.off.open = nil
			}
		})
	})
	backTarget := func() func() {
		if a.off == nil || a.off.open == nil {
			return nil
		}
		return func() { a.off.open = nil }
	}
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(t.Background))
	rootSize := root.Size()
	root.Children(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Key("offline").Style(style.Padding(dragH+16, 40, 56, 40)).Children(func() {
				ui.Show(live(func() bool { return a.off != nil && a.off.open != nil }), func() {
					ui.Dynamic(func() {
						epoch.Get()
						if a.off != nil && a.off.open != nil {
							a.offlineWorkView(a.off.open)
						}
					})
				})
				ui.Show(live(func() bool { return a.off != nil && a.off.open == nil }), func() {
					// Use the window width before the first layout. Derive only the column count so unchanged breakpoints and unrelated ticks do not rebuild the shelf.
					winSize := c.Size()
					width := ui.NewMemo(func() float32 {
						w := rootSize.Get().Width
						if w <= 0 {
							w = winSize.Get().Width
						}
						return max(w-80, 0)
					})
					colsMemo := ui.NewMemo(func() int {
						return max(tileCols(width.Get()), 1)
					})
					a.offlineShelf(colsMemo.Get)
				})
			})
		})
		a.windowChrome()
		root.OnScroll(a.backHint(noSide, backTarget, func() *detail {
			if a.off == nil {
				return nil
			}
			return a.off.open
		}))
	})
}

type offlineShelfKey struct {
	state *offlineState
	cols  int
	count int
	hash  uint64
}

func offlineShelfSig(o *offlineState, cols int) offlineShelfKey {
	if o == nil {
		return offlineShelfKey{}
	}
	const (
		fnvOffset64 = 14695981039346656037
		fnvPrime64  = 1099511628211
	)
	h := uint64(fnvOffset64)
	mix64 := func(v uint64) {
		for range 8 {
			h ^= v & 0xff
			h *= fnvPrime64
			v >>= 8
		}
	}
	for _, w := range o.shelf {
		if w.m != nil {
			mix64(uint64(w.m.id))
			mix64(uint64(len(w.m.title)))
			for i := 0; i < len(w.m.title); i++ {
				h ^= uint64(w.m.title[i])
				h *= fnvPrime64
			}
		} else {
			mix64(0)
		}
		mix64(uint64(w.saved))
	}
	return offlineShelfKey{
		state: o,
		cols:  max(cols, 1),
		count: len(o.shelf),
		hash:  h,
	}
}

func (a *app) offlineShelf(cols func() int) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	busy := live(func() bool { return a.busy })
	ui.Text(m.OfflineShelfTitle()).Style(style.FontSize(fontPage), style.FontWeight(style.Bold))
	ui.Text(live(func() string {
		o := a.off
		if o == nil {
			return ""
		}
		saved := 0
		for _, x := range o.shelf {
			saved += x.saved
		}
		return m.OfflineShelfSummary(serverHost(m, a.server), len(o.shelf), saved)
	})).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Margin(6, 0, 0, 0))
	ui.Show(live(func() bool { return a.off != nil && a.off.note != nil }), func() {
		ui.Text(live(func() string {
			if a.off == nil || a.off.note == nil {
				return ""
			}
			return a.off.note(m)
		})).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(4, 0, 0, 0))
	})
	ui.Row().Style(style.Gap(8), style.Margin(18, 0, 0, 0), style.Align(style.Center)).Children(func() {
		label := live(func() string {
			if a.busy {
				return m.OfflineConnecting()
			}
			return m.OfflineReconnect()
		})
		kitButton("", kitButtonOpts{Variant: btnPrimary, Size: sizeMD, Icon: iconServer, Text: label, DisabledFn: busy}).Key("reconnect").OnClick(act(a.submitConnect))
		softButton(m.OfflineChangeServer()).Style(style.Height(36), style.Radius(18)).Disabled(busy).OnClick(act(a.changeServer))
		ui.Spacer()
		ui.Show(a.hasLanguagePicker, func() {
			a.formLanguagePicker(style.AnchorTopEnd)
		})
	})
	ui.Show(live(func() bool {
		message, _ := a.authMessage(m)
		return message != ""
	}), func() {
		ui.Text(live(func() string {
			message, _ := a.authMessage(m)
			return message
		})).Style(style.FontSize(fontBody), style.TextColor(errText(t)), style.Margin(12, 0, 0, 0))
	})
	shelfKey := live(func() offlineShelfKey {
		return offlineShelfSig(a.off, cols())
	})
	ui.Column().Role(ui.RoleList).Style(style.Gap(tileGapY), style.Margin(30, 0, 0, 0)).Children(func() {
		ui.DynamicOn(shelfKey, func(k offlineShelfKey) {
			if k.state == nil || len(k.state.shelf) == 0 {
				return
			}
			shelf := k.state.shelf
			for at := 0; at < len(shelf); at += k.cols {
				at := at
				ui.Row().Key(at).Style(style.Gap(tileGapX), style.Align(style.Start)).Children(func() {
					for i := at; i < at+k.cols; i++ {
						if i >= len(shelf) {
							ui.Box().Style(style.Grow(1), style.Basis(0))
							continue
						}
						a.offlineTile(shelf[i])
					}
				})
			}
		})
	})
}

func (a *app) offlineTile(w offlineWork) {
	c := ui.Current()
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	tile := accessibleWorkCard(m.OfflineWorkLabel(w.m.title, w.saved)).Key(w.m.id).Style(
		style.Gap(8), style.Grow(1), style.Basis(0), style.MinWidth(0),
	)
	tile.OnHover(hov.Set)
	tile.Children(func() {
		cover := ui.Box().Style(style.AspectRatio(3.0/4), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
		cover.Children(func() {
			a.coverArtGrid(cover, w.m, hov.Get, m.OfflineCoverLabel(w.m.title), func() bool { return !hov.Get() })
		})
		liftCover(cover, hov.Get)
		ui.Text(w.m.title).Style(style.SingleLine(true), style.FontSize(fontBody), style.FontWeight(500))
		ui.Text(m.OfflineSavedChapterCount(w.saved)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})
	tile.OnClick(act(func() { a.openOfflineWork(w) }))
}

func (a *app) offlineWorkView(d *detail) {
	c := ui.Current()
	o, t := a.off, c.Theme()
	m := locales.In(c.Locale())
	backHov := ui.NewSignal(false)
	back := glassButton(ui.ButtonBase().Key("back").Label(m.OfflineBackToShelf()).
		Tooltip(m.OfflineBackToShelfShortcut()).Style(style.Width(barH), style.Height(barH), style.Radius(barH/2), style.Align(style.Center), style.Justify(style.Center)), t, false)
	back.OnHover(backHov.Set)
	back.Children(func() { animIcon(iconBack, 18, iconAnimOpts{Hovered: backHov.Get}) })
	back.OnClick(act(func() { o.open = nil }))

	rows := make([]int, 0, len(d.chapters))
	for i := len(d.chapters) - 1; i >= 0; i-- {
		if a.offlineHas(d.chapters[i].id) {
			rows = append(rows, i)
		}
	}
	accent, on := coverAccent(d.m, t)
	ui.Row().Style(style.Gap(28), style.Margin(20, 0, 0, 0), style.Align(style.End)).Children(func() {
		ui.Box().Style(style.Width(150), style.Height(200), style.NoShrink(true), style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface)).Children(func() {
			ui.Show(live(func() bool { return a.cover(d.m) != nil }), func() {
				img := ui.Image(live(func() ui.ImageSource { return d.m.image })).Fit(ui.Cover).Label(m.OfflineCoverLabel(d.m.title))
				a.nsfwImage(img, d.m, true).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			ui.Text(m.OfflineLocalCopy()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			ui.Text(d.m.title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true)).TooltipTruncated()
			ui.Show(live(func() bool { return d.author != "" }), func() {
				ui.Text(d.author).Style(style.FontSize(fontTitle), style.FontWeight(500), style.TextColor(accent), style.SingleLine(true))
			})
			ui.Dynamic(func() {
				epoch.Get()
				if i, action := a.offlineNext(d); i >= 0 {
					verb := detailReadLabel(m, action)
					ch := d.chapters[i]
					readHov := ui.NewSignal(false)
					readBtn := ui.ButtonBase().Key("read").Label(m.OfflineReadAction(verb, ch.name)).Style(
						style.Height(36), style.Padding(0, 18, 0, 16), style.Gap(8), style.Radius(18), style.Margin(14, 0, 0, 0), style.AlignSelf(style.Start), style.Align(style.Center),
					)
					readBtn.OnHover(readHov.Set)
					readFace(readBtn, accent, 18)
					readBtn.Children(func() {
						animIcon(iconPlay, 13, iconAnimOpts{Hovered: readHov.Get, Color: on})
						ui.Text(verb).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(on))
						ui.Text(ch.name).Style(style.FontSize(fontBody), style.TextColor(on), style.Opacity(0.7), style.SingleLine(true), style.MaxWidth(220))
					}).OnClick(act(func() { a.openChapter(d, i, "") }))
				}
			})
		})
	})
	sectionHead(m.OfflineLocalChapters(), m.OfflineChaptersStored(len(rows), len(d.chapters)), nil).Style(style.Margin(36, 0, 12, 12))
	now := c.Now()
	for _, i := range rows {
		i := i
		ch := d.chapters[i]
		prog := ""
		switch {
		case ch.inProgress() && ch.pages > 0:
			prog = m.OfflineReadPages(ch.lastPage+1, ch.pages)
		case ch.read:
			prog = m.OfflineRead()
		}
		label := m.OfflineChapterUnread(ch.name)
		if prog != "" {
			label = m.OfflineChapterStatus(ch.name, prog)
		}
		hov := ui.NewSignal(false)
		r := ui.ButtonBase().Key(ch.id).Label(label).Style(
			style.Height(48), style.Padding(0, 12), style.Gap(10), style.Radius(rowR), style.Justify(style.Start), style.Align(style.Center),
			style.Background(func() style.Color {
				if hov.Get() {
					return rowHover
				}
				return style.Transparent
			}),
		)
		r.OnHover(hov.Set)
		r.OnClick(act(func() { a.openChapter(d, i, "") })).Children(func() {
			ui.Box().Style(style.Width(chMarkW), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Show(live(func() bool { return !ch.read }), func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(style.Palette.Text))
				})
			})
			name := ui.Text(ch.name).Style(style.FontSize(fontBody), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			if ch.read {
				name.Style(style.TextColor(style.Palette.TextMuted))
			} else {
				name.Style(style.FontWeight(600))
			}
			ui.Text(prog).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Width(chProgW))
			ui.Text(chapterDate(m, ch.uploaded, now)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Width(chDateW), style.TextAlign(style.End))
		})
	}
}
