package app

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// Whole-source migration searches the destination source for each library title.
// Automatically choose a single normalized-title match only when the response has no next page. Otherwise, the user picks or skips it; confirmed jobs run through the single-title migration path.
// Keep the old library entry if any read flag or bookmark cannot be matched by chapter number.

type batchPhase uint8

const (
	batchChoose  batchPhase = iota // Choosing the destination source.
	batchMatch                     // Searching and reviewing matches.
	batchRunning                   // Running the confirmed jobs.
	batchDone
)

type batchItemState uint8

const (
	batchSearching batchItemState = iota
	batchSearchFailed
	batchReady   // Search is complete; nil to means no destination was selected.
	batchSkipped // The user chose to skip this title.
	batchQueued
	batchMigrating
	batchMigrated
	batchKept // The move completed, but unmatched read flags or bookmarks require keeping the old library entry.
	batchFailed
	batchUnconfirmed // Writes completed, but the result is incomplete; retry only rereads it.
)

type batchItem struct {
	from    *manga
	hits    []*manga
	inLib   map[int]bool
	to      *manga
	state   batchItemState
	err     migrationText
	picking bool // Whether the candidate list is expanded.
	// A nonzero retryAt schedules another search after the source's rate limit delay.
	retryAt time.Time
	lost    int // Number of unmatched read flags and bookmarks; a nonzero count prevents removal of the old library entry.
	// mig is the per-title migration state shared with single-title migration: recovery, warnings, and incomplete results. Allocate it when the title is queued.
	mig *migrationState
}

// pinned prevents retargeting while removal, cleanup, or result reconciliation is unfinished; retry resumes with the same destination.
func (it *batchItem) pinned() bool {
	m := it.mig
	return m != nil && (m.sourceRemoved || m.removeAttempted || len(m.cleanupKeys) > 0 || m.refreshError != nil)
}

func (it *batchItem) runnable() bool {
	return it.to != nil && (it.state == batchReady || it.state == batchFailed || it.state == batchUnconfirmed)
}

type batchMigration struct {
	open bool
	// keep retains progress and results when the panel is dismissed during search or migration, so it can be reopened from Settings.
	keep             bool
	fromID, fromName string
	target           string // Destination source ID.
	targets          []source
	srcState         loadState
	items            []*batchItem
	phase            batchPhase
	removeOld        bool
	stopping         bool
	problem          migrationText
	// stop takes effect between titles. Do not cancel the context and interrupt the current title's writes.
	stop atomic.Bool

	ctx    context.Context
	cancel context.CancelFunc
	// Serialize searches to avoid rate limits from issuing concurrent requests to one source.
	// Switching sources reuses the slot; a canceled request holds it until it exits.
	slots chan struct{}
}

// A throttled title holds the search slot while waiting to retry, pausing the rest of the batch. Use batchThrottleWait if the source gives no delay.
// Report throttling as a search failure after batchThrottleTries consecutive throttle responses.
var batchThrottleWait = 2 * time.Minute

const batchThrottleTries = 5

// busy reports background search or migration. Dismissing the panel keeps the active batch and prevents starting one for another source.
func (b *batchMigration) busy() bool { return b != nil && (b.running() || b.searching()) }

func (b *batchMigration) running() bool { return b != nil && b.phase == batchRunning }

// owns includes both entries for queued and migrating jobs, preventing competing writes before a queued job reads them.
func (b *batchMigration) owns(id int) bool {
	if !b.running() {
		return false
	}
	for _, it := range b.items {
		if (it.state == batchQueued || it.state == batchMigrating) && (it.from.id == id || it.to != nil && it.to.id == id) {
			return true
		}
	}
	return false
}

func (b *batchMigration) chosen() int {
	n := 0
	for _, it := range b.items {
		if it.runnable() {
			n++
		}
	}
	return n
}

// needsChoice identifies an unselected title with search results; list it first so the user can choose.
func (b *batchMigration) needsChoice(it *batchItem) bool {
	return (b.phase == batchMatch || b.phase == batchDone) && it.state == batchReady && it.to == nil && len(it.hits) > 0 && !it.pinned()
}

// grouped lists titles that still need a choice first, preserving title order within each group.
func (b *batchMigration) grouped() (pick, rest []*batchItem) {
	for _, it := range b.items {
		if b.needsChoice(it) {
			pick = append(pick, it)
		} else {
			rest = append(rest, it)
		}
	}
	return pick, rest
}

func (b *batchMigration) searching() bool {
	return slices.ContainsFunc(b.items, func(it *batchItem) bool { return it.state == batchSearching })
}

// librarySource counts titles for a source in the library. Include uninstalled sources using their stored names.
type librarySource struct {
	id, name string
	count    int
}

func (a *app) librarySources() []librarySource {
	var out []librarySource
	for _, m := range a.mangas {
		if m.source == "" {
			continue
		}
		i := slices.IndexFunc(out, func(s librarySource) bool { return s.id == m.source })
		if i < 0 {
			out = append(out, librarySource{id: m.source, name: m.sourceName})
			i = len(out) - 1
		}
		out[i].count++
		if out[i].name == "" {
			out[i].name = m.sourceName
		}
	}
	slices.SortStableFunc(out, func(x, y librarySource) int { return y.count - x.count })
	return out
}

func (a *app) openBatchMigration(src librarySource) {
	if b := a.batchMig; b != nil && b.fromID == src.id && (b.running() || b.keep) {
		b.open, b.keep = true, false
		return
	}
	if a.conn == nil || a.batchMig.busy() {
		return
	}
	a.closeBatchMigration()
	ctx, cancel := context.WithCancel(a.sessionCtx)
	b := &batchMigration{open: true, fromID: src.id, fromName: src.name, removeOld: true,
		ctx: ctx, cancel: cancel, slots: make(chan struct{}, 1)}
	for _, m := range a.mangas {
		if m.source == src.id {
			b.items = append(b.items, &batchItem{from: m, state: batchReady})
		}
	}
	slices.SortStableFunc(b.items, func(x, y *batchItem) int { return strings.Compare(x.from.title, y.from.title) })
	a.batchMig = b
	a.loadBatchTargets(b)
}

func (a *app) loadBatchTargets(b *batchMigration) {
	if b == nil || a.batchMig != b || a.conn == nil || b.ctx == nil || b.ctx.Err() != nil || b.srcState.loading {
		return
	}
	b.srcState = loadState{loading: true}
	b.targets = nil
	s, ctx := a.conn, b.ctx
	a.later(func() func() {
		r, err := s.Sources(ctx)
		return func() {
			if a.batchMig != b || ctx.Err() != nil {
				return
			}
			if err != nil {
				b.srcState = loadState{err: func(m locales.Messages) string { return m.MigrationSourcesLoadFailed(errorDetail(m, err)) }}
				return
			}
			b.srcState = loadState{loaded: true}
			b.targets = nil
			for _, src := range sourcesOf(r) {
				if src.id != b.fromID {
					b.targets = append(b.targets, src)
				}
			}
		}
	})
}

func (a *app) closeBatchMigration() {
	b := a.batchMig
	if b == nil {
		return
	}
	if b.busy() {
		b.open, b.keep = false, true
		return
	}
	b.cancel()
	a.batchMig = nil
}

// matchBatch searches for each title in the destination source. Changing sources discards earlier choices
// except for completed moves and pinned titles, whose destinations remain fixed.
func (a *app) matchBatch(target string) {
	b := a.batchMig
	if b == nil || b.running() || target == "" || target == b.fromID {
		return
	}
	b.cancel()
	b.ctx, b.cancel = context.WithCancel(a.sessionCtx)
	b.target, b.phase, b.problem = target, batchMatch, nil
	for _, it := range b.items {
		if it.pinned() || it.state == batchMigrated || it.state == batchKept {
			continue
		}
		*it = batchItem{from: it.from}
		a.fetchBatchItem(b, it)
	}
}

func (a *app) searchBatchItem(b *batchMigration, it *batchItem) {
	if b != a.batchMig || b.running() || it.state != batchSearchFailed || !slices.Contains(b.items, it) {
		return
	}
	a.fetchBatchItem(b, it)
}

func (a *app) fetchBatchItem(b *batchMigration, it *batchItem) {
	it.state, it.err, it.hits, it.inLib, it.to, it.retryAt = batchSearching, nil, nil, nil, nil, time.Time{}
	sess, ctx, slots, target := a.conn, b.ctx, b.slots, b.target
	var targetSrc source
	if i := slices.IndexFunc(b.targets, func(s source) bool { return s.id == target }); i >= 0 {
		targetSrc = b.targets[i]
	}
	q, timeout := it.from.title, searchWaitFor
	a.queueSearch(ctx, slots, func() func() {
		var r backend.Page[backend.Manga]
		var err error
		for try := 1; ; try++ {
			reqCtx, cancel := context.WithTimeout(ctx, timeout)
			r, err = sess.Browse(reqCtx, backend.BrowseQuery{Source: target, Listing: backend.Search, Query: q})
			cancel()
			after, throttled := backend.Throttled(err)
			if !throttled || try == batchThrottleTries {
				break
			}
			wait := batchThrottleWait
			if after > 0 {
				wait = after + 2*time.Second
			}
			at := time.Now().Add(wait)
			a.post(func() {
				if a.batchMig == b && ctx.Err() == nil {
					it.retryAt = at
				}
			})
			t := time.NewTimer(wait)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return nil
			}
			a.post(func() {
				if a.batchMig == b && ctx.Err() == nil {
					it.retryAt = time.Time{}
				}
			})
		}
		return func() {
			if a.batchMig != b {
				return
			}
			it.retryAt = time.Time{}
			defer a.batchSearchSettled(b)
			if err != nil {
				it.state = batchSearchFailed
				if ctxTimedOut(err) {
					it.err = func(m locales.Messages) string { return m.MigrationSearchTimeout(int(timeout.Seconds())) }
				} else {
					it.err = func(m locales.Messages) string { return m.MigrationSearchFailed(errorDetail(m, err)) }
				}
				return
			}
			it.state, it.inLib = batchReady, map[int]bool{}
			name := targetSrc.displayName(a.messages())
			key := titleKey(it.from.title)
			var same []*manga
			for _, n := range r.Items {
				if n.ID == it.from.id {
					continue
				}
				m := &manga{id: n.ID, title: n.Title, path: n.Cover, search: strings.ToLower(n.Title),
					status: n.Status, source: target, sourceName: name}
				it.hits = append(it.hits, m)
				it.inLib[n.ID] = n.InLibrary
				if key != "" && titleKey(n.Title) == key {
					same = append(same, m)
				}
			}
			// Do not auto-select when another page could contain another title match.
			if len(same) == 1 && r.Next == "" {
				it.to = same[0]
			}
		}
	})
}

// stopBatchSearch marks unfinished searches as failed so individual titles can be retried.
func (a *app) stopBatchSearch() {
	b := a.batchMig
	if b == nil || b.running() || !b.searching() {
		return
	}
	b.cancel()
	b.ctx, b.cancel = context.WithCancel(a.sessionCtx)
	for _, it := range b.items {
		if it.state == batchSearching {
			it.state, it.err, it.retryAt = batchSearchFailed, locales.Messages.MigrationBatchSearchStopped, time.Time{}
		}
	}
}

// batchSearchSettled notifies the user to review the results when the last search finishes with the panel closed.
func (a *app) batchSearchSettled(b *batchMigration) {
	if !b.open && !b.searching() {
		a.done(a.messages().MigrationBatchSearchDone(b.fromName))
	}
}

func (a *app) pickBatchTarget(it *batchItem, to *manga) {
	if b := a.batchMig; b == nil || b.running() || !slices.Contains(b.items, it) || it.pinned() {
		return
	}
	it.to, it.picking = to, false
	it.state, it.err = batchReady, nil
	if to == nil {
		it.state = batchSkipped
	}
}

// batchJob snapshots one title on the UI thread. The worker records reconciliation in the copied migration state.
type batchJob struct {
	it *batchItem
	m  migrationState
	// A pinned title's destination source can differ from the batch's current selection.
	to string
	// Restore the prior state if the batch stops before this queued title runs.
	state batchItemState
	err   migrationText
	// sendUnsent saves the title's reading progress the server is missing; see unsentProgress.
	sendUnsent func() error
}

// runBatchJob rereads the result before doing further writes if only the result is unconfirmed or removal was attempted.
// Return after a result-only reread; for an attempted removal, do cleanup if it is confirmed, retry the move if it did not happen, or surface a still-unconfirmed result.
// Other failed moves run again so their failed steps can be retried. preview reports an error reading or validating the pair before the move.
func runBatchJob(ctx context.Context, s backend.Conn, m *migrationState, unconfirmed, removeOld bool, lost int, sendUnsent func() error) (result migrationResult, _ int, preview error) {
	pair := m.pair
	if unconfirmed || m.removeAttempted {
		result = migrationResult{plannedRead: m.pendingRead, plannedBookmarks: m.pendingBookmarks, removeAttempted: m.removeAttempted}
		result.refresh(ctx, s, pair)
		switch {
		case result.removalNeedsRead():
			result.err = result.refreshErr
			return result, lost, nil
		case !m.removeAttempted:
			return result, lost, nil
		}
		m.removeAttempted = false
		m.sourceRemoved = m.sourceRemoved || result.removed
	}
	if m.sourceRemoved {
		return executeMigrationCleanup(ctx, s, pair, m.cleanupKeys, func(migrationText) {}), lost, nil
	}
	// Before reading the old entry, so progress with no match in the destination also counts as lost.
	if err := sendUnsent(); err != nil {
		return migrationResult{}, 0, err
	}
	// Refresh the destination chapters from its source; a title search alone does not populate them for chapter-number matching.
	from, to, fromErr, toErr := readMigrationPair(ctx, s, pair, true)
	err := fromErr
	if err == nil {
		err = toErr
	}
	if err == nil {
		err = validateMigrationPair(from, to, false)
	}
	if err != nil {
		return migrationResult{}, 0, err
	}
	// Keep the old library entry if removing it would lose read flags or bookmarks with no chapter-number match.
	lost = migration.Unmatched(chapterPlan(from), chapterPlan(to))
	opts := defaultMigrationOptions()
	opts.keepOld = !removeOld || lost > 0
	return executeMigrationBooks(ctx, s, pair, from, to, opts, func(migrationText) {}, false), lost, nil
}

func (a *app) startBatch() {
	b := a.batchMig
	if b == nil {
		return
	}
	var items []*batchItem
	for _, it := range b.items {
		if it.runnable() {
			items = append(items, it)
		}
	}
	a.startBatchItems(items)
}

func (a *app) retryBatchItem(it *batchItem) {
	if it == nil || (it.state != batchFailed && it.state != batchUnconfirmed) {
		return
	}
	a.startBatchItems([]*batchItem{it})
}

func (a *app) startBatchItems(items []*batchItem) {
	b := a.batchMig
	if b == nil || b.running() || b.searching() || len(items) == 0 || a.conn == nil || a.quitting != quitRunning || a.migrationActive() {
		return
	}
	var jobs []batchJob
	targets := map[int]bool{}
	for _, it := range items {
		if !it.runnable() {
			continue
		}
		// Reject a shared destination: a later queued job would block tracking sync for the earlier one, and merging titles is not the usual workflow.
		if targets[it.to.id] {
			title := it.to.title
			b.problem = func(m locales.Messages) string { return m.MigrationBatchSameTarget(title) }
			return
		}
		targets[it.to.id] = true
		pair := migrationPair{it.from.id, it.to.id}
		if conflict := a.migrationConflict(pair); conflict != nil {
			b.problem = conflict
			return
		}
		if it.mig == nil || it.mig.pair != pair {
			it.mig = &migrationState{pair: pair}
		}
		m := *it.mig
		m.cleanupKeys = slices.Clone(m.cleanupKeys)
		jobs = append(jobs, batchJob{it: it, m: m, to: it.to.source, state: it.state, err: it.err})
	}
	if len(jobs) == 0 {
		return
	}
	if !a.startLibraryWrite() {
		b.problem = locales.Messages.MigrationBusy
		return
	}
	for _, j := range jobs {
		j.it.state, j.it.err, j.it.picking = batchQueued, nil, false
	}
	b.phase, b.stopping, b.problem = batchRunning, false, nil
	b.stop.Store(false)
	s, ctx, gen, removeOld, from := a.conn, a.sessionCtx, a.gen, b.removeOld, b.fromID
	dl, progress := a.downloadSnapshot(), a.progressSnapshot()
	for i := range jobs {
		jobs[i].sendUnsent = a.unsentProgress(jobs[i].m.pair.from)
	}
	a.later(func() func() {
		var moved []string // Destination sources that received a title in the library.
		var deferredItems []*batchItem
		for _, j := range jobs {
			if b.stop.Load() || ctx.Err() != nil {
				break
			}
			it, m := j.it, j.m
			a.post(func() {
				if gen == a.gen && a.batchMig == b {
					it.state = batchMigrating
				}
			})
			result, lost, err := runBatchJob(ctx, s, &m, j.state == batchUnconfirmed, removeOld, it.lost, j.sendUnsent)
			if err == nil {
				if result.library != nil {
					deferredItems = nil
				} else if result.attempted && result.err == nil && result.refreshErr == nil {
					deferredItems = append(deferredItems, it)
				}
			}
			// Count the destination if its entry is in the library, even if cleanup failed or the add response was lost.
			if err == nil && result.targetInLibrary(m.pair.to) && !slices.Contains(moved, j.to) {
				moved = append(moved, j.to)
			}
			a.post(func() {
				if gen != a.gen || a.batchMig != b {
					return
				}
				if err != nil {
					it.state = batchFailed
					it.err = func(msg locales.Messages) string { return msg.MigrationPreviewError(errorDetail(msg, err)) }
					return
				}
				// Release this entry's ownership before settling so the follow-up tracking sync can write it.
				it.state, it.lost = batchReady, lost
				it.mig.migrationRecovery = m.migrationRecovery
				a.settleMigration(it.mig, result, dl, progress)
				switch {
				case result.err != nil:
					it.state = batchFailed
					it.err = func(msg locales.Messages) string { return errorDetail(msg, result.err) }
				case it.mig.refreshError != nil:
					it.state, it.err = batchUnconfirmed, it.mig.refreshError
				case removeOld && lost > 0:
					it.state = batchKept
					it.err = func(msg locales.Messages) string { return msg.MigrationBatchKeptOld(lost) }
				default:
					it.state = batchMigrated
				}
			})
		}
		var nsfwErr error
		if len(moved) > 0 {
			nsfwErr = carryNSFWSource(ctx, s, from, moved)
		}
		var (
			finalLib *backend.Library
			libErr   error
		)
		if len(deferredItems) > 0 && ctx.Err() == nil {
			if lib, err := s.Library(ctx); err == nil {
				finalLib = &lib
			} else if ctx.Err() == nil {
				libErr = incomplete(err, locales.Messages.MigrationErrorIncompleteLibrary)
			}
		}
		return func() {
			if finalLib != nil {
				cats, books := libraryOf(*finalLib)
				a.acceptLibrarySnapshot(books, cats, finalLib.AdultSources, dl, progress)
				a.libraryRev++
				a.startCoverWorkers()
				if u := a.updates; u != nil {
					u.invalidate()
				}
			}
			a.endLibraryWrite()
			if len(moved) > 0 {
				a.loadMarks(marks.NSFW)
			}
			if a.batchMig == b {
				b.phase, b.stopping = batchDone, false
				if !a.busy { // A pending library reload will confirm the new bindings itself.
					a.loadSimilarLinks()
				}
				if libErr != nil {
					refreshErr := func(msg locales.Messages) string {
						return msg.MigrationRefreshError(errorDetail(msg, libErr))
					}
					for _, it := range deferredItems {
						if it.mig == nil || it.state != batchMigrated && it.state != batchKept {
							continue
						}
						it.mig.refreshError = refreshErr
						it.state, it.err = batchUnconfirmed, refreshErr
					}
					b.problem = refreshErr
				}
				if nsfwErr != nil {
					nsfwProblem := func(m locales.Messages) string { return m.MigrationBatchNSFWSourceFailed(errorDetail(m, nsfwErr)) }
					if b.problem == nil {
						b.problem = nsfwProblem
					} else {
						prev := b.problem
						b.problem = func(m locales.Messages) string {
							return prev(m) + m.BrowseListSeparator() + nsfwProblem(m)
						}
					}
				}
				for _, j := range jobs {
					if j.it.state == batchQueued || j.it.state == batchMigrating {
						j.it.state, j.it.err = j.state, j.err
					}
				}
			}
			a.settleQuit()
		}
	})
}

// carryNSFWSource copies only an explicit NSFW-on override to destinations with no explicit setting. An off override applies only to its own source.
func carryNSFWSource(ctx context.Context, s backend.Conn, from string, to []string) error {
	old := marks.NSFWSourceKey(from)
	keys := []string{old}
	for _, id := range to {
		keys = append(keys, marks.NSFWSourceKey(id))
	}
	got, err := s.GlobalMetaKeys(ctx, keys)
	if err != nil {
		return markError(err, locales.Messages.MigrationErrorMissingMarks)
	}
	if got[old] != "1" {
		return nil
	}
	var set []backend.MetaEntry
	for _, k := range keys[1:] {
		if v := got[k]; v != "0" && v != "1" {
			set = append(set, backend.MetaEntry{Key: k, Value: "1"})
		}
	}
	if len(set) == 0 {
		return nil
	}
	return markError(s.SetGlobalMeta(ctx, set), locales.Messages.MigrationErrorAllMarksUnconfirmed)
}

func (a *app) stopBatch() {
	if b := a.batchMig; b.running() {
		b.stopping = true
		b.stop.Store(true)
	}
}

// stopBatchForQuit lets the current title finish, regardless of its outcome, but starts no further titles.
func (a *app) stopBatchForQuit() {
	if b := a.batchMig; b.running() {
		b.stop.Store(true)
	}
}
