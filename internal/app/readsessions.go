package app

import (
	"errors"
	"log"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/readsession"
	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
)

// Record time spent, pages shown, and whether the end was reached for each reader visit. Shiki uses these reports
// for reading statistics. Suwayomi does not support this API, so do not record visits for it.
//
// There is no separate reporting timer. Input or reader updates can trigger a report once readingReportEvery has elapsed.
// Also report on loss of focus, chapter changes, reader close, and quit. Persist unsent reports when the account's offline store is available,
// without replacing unreadable files. Reconnect to the same account to resume sending them.

// Minimum interval between periodic reports during an active visit.
var readingReportEvery = 2 * time.Minute

type readingState struct {
	visit    *readsession.Visit
	reported time.Time // Last report attempt, or the start of this visit if none has been attempted.
	outbox   []readingEntry
	rev      int
	sending  bool
	// synced identifies the store already checked against the outbox. It does not guarantee that all writes succeeded.
	// Reconcile again if the store is attached late or replaced after a migration.
	synced *offline.Store
	// Stop recording for this connection session once the server reports that it does not support reading sessions.
	unsupported bool
	// Callbacks waiting for the current send sequence to settle (see afterReading).
	settled []func(sent bool)
}

type readingEntry struct {
	s   backend.ReadingSession
	rev int // Each new cumulative report gets a revision. A reply must not remove a newer report of the same visit.
}

// readingTarget requires a connected backend that supports reading sessions or a resolved Shiki account on the offline shelf.
func (a *app) readingTarget() bool {
	if a.reading.unsupported {
		return false
	}
	if a.conn != nil {
		_, ok := a.conn.(backend.ReadingSessions)
		return ok
	}
	o := a.readingOwner()
	return o.Kind == backend.Shiki && o.Resolved()
}

// readingOwner uses the connection's account when online and the offline shelf's owner when offline, even before a connection sets a.account.
func (a *app) readingOwner() backend.Account { return a.offlineOwner() }

// readingSeen tracks the visible pages and starts a new visit after a chapter or page-count change or a long enough gap.
// With input false, layout changes and loaded images can add visible pages without counting as input
// or extending the idle cutoff. Do not create a visit after the user goes idle, or record pages under the completion screen.
func (a *app) readingSeen(input bool) {
	r := a.reader
	if r != nil && input && r.mode == "strip" {
		r.scrolled = true
	}
	if r == nil || r.end != nil || len(r.pages) == 0 || r.index < 0 || r.index >= len(r.pages) || !a.readingTarget() {
		return
	}
	tick()
	now := a.now
	p := r.pages[r.index]
	id := r.stepOf(p).id
	if id <= 0 {
		return
	}
	st := &a.reading
	var prev *readsession.Visit
	if v := st.visit; v != nil && (v.Chapter() != id || v.PageCount() != readingPageCount(p.total) || readspeed.ModeOf(v.ID()) != readerMode(r) || v.Stale(now)) {
		if !v.Stale(now) {
			prev = v
		}
		a.endVisit(now)
	}
	v := st.visit
	if v == nil {
		// Without input, start a replacement visit only if the previous visit is neither stale nor idle, and inherit its last input time.
		if !input && (prev == nil || prev.Idle(now)) {
			return
		}
		a.loadReading()
		// The ID records the mode so pace estimates can tell paged from strip reading.
		v = readsession.Start(readspeed.SessionID(readerMode(r)), id, p.total, now, a.readingActive())
		if !input {
			v.Continue(prev)
		}
		st.visit, st.reported = v, now
	}
	if input {
		v.Touch(now)
	}
	// Count only visible pages from the current chapter, not prefetched pages. An unloaded spread may split once image widths are known,
	// so count only the current page until layout is recomputed.
	first, last := r.shownRange()
	if r.mode != "strip" && first != last && slices.ContainsFunc(r.spread(), func(i int) bool { return r.pages[i].orig == 0 }) {
		first, last = r.index, r.index
	}
	// A strip viewport can show the next chapter below this one. A visible final page of the current chapter still counts as reaching its end.
	end := r.atEnd()
	for i := max(first, 0); i <= last && i < len(r.pages); i++ {
		if q := r.pages[i]; q.step == p.step {
			v.Show(q.num, now)
			end = end || r.mode == "strip" && q.num == q.total-1
		}
	}
	if end {
		v.ReachEnd(now)
	}
	if now.Sub(st.reported) >= readingReportEvery {
		a.reportVisit(now, false)
	}
}

func readingPageCount(n int) int {
	if n < 1 || n > readsession.MaxPages {
		return 0
	}
	return n
}

func (a *app) readingActive() bool { return a.front && !a.systemAway() }

// readingFront pauses and reports when the window loses focus, and resumes on return.
func (a *app) readingFront(front bool) {
	a.front = front
	if front && a.systemSuspended && a.quitting == quitRunning {
		a.onSystemResume()
		return
	}
	if a.readingActive() {
		a.readingResume()
	} else {
		a.readingPause()
	}
}

// readingPause pauses the visit and reports when the window loses focus, the screen locks, the system suspends, or the completion screen opens.
func (a *app) readingPause() {
	v := a.reading.visit
	if v == nil {
		return
	}
	tick()
	v.Pause(a.now)
	a.reportVisit(a.now, false)
}

// readingResume resumes on return to a page in the foreground. Do not run the clock behind the completion screen.
// If the gap made the old visit stale, end it and start a new one.
func (a *app) readingResume() {
	v := a.reading.visit
	if v == nil || !a.readingActive() || a.reader != nil && a.reader.end != nil {
		return
	}
	tick()
	if v.Stale(a.now) {
		a.endVisit(a.now)
		a.readingSeen(true)
		return
	}
	v.Resume(a.now)
}

// endVisit reports and clears the visit when changing chapters, closing the reader, quitting, or switching connection sessions.
func (a *app) endVisit(now time.Time) {
	a.reportVisit(now, true)
	a.reading.visit = nil
}

func (a *app) reportVisit(now time.Time, end bool) {
	st := &a.reading
	v := st.visit
	if v == nil {
		return
	}
	st.reported = now
	s := v.Report(now, end)
	// Do not send a visit with no active time, visible pages, or completion.
	if s.Active <= 0 && len(s.Pages) == 0 && s.Completed.IsZero() {
		return
	}
	st.rev++
	e := readingEntry{s: s, rev: st.rev}
	if i := slices.IndexFunc(st.outbox, func(o readingEntry) bool { return o.s.ID == s.ID }); i >= 0 {
		st.outbox[i] = e
	} else {
		st.outbox = append(st.outbox, e)
	}
	if store := a.readingStore(); store != nil {
		if err := store.KeepReading(s); err != nil {
			log.Printf("Could not save the reading session: %v", err)
		}
	}
	a.sendReading()
}

// readingStore returns only the offline store belonging to this reading account, not another account on the same server.
func (a *app) readingStore() *offline.Store {
	st := a.offStore()
	if st == nil || st.Owner() != a.readingOwner() {
		return nil
	}
	return st
}

// loadReading merges persisted unsent reports into the outbox when entering the app, attaching the store, or starting to read offline.
// A report already in memory takes precedence. If the store is not ready, send what we can and keep unsent reports in memory.
// Reconcile and persist them when the store becomes available.
func (a *app) loadReading() {
	st := &a.reading
	if !a.readingTarget() {
		return
	}
	store := a.readingStore()
	if store == nil || store == st.synced {
		a.sendReading()
		return
	}
	st.synced = store
	stored := store.Reading()
	for _, s := range stored {
		if s.ID == "" || slices.ContainsFunc(st.outbox, func(o readingEntry) bool { return o.s.ID == s.ID }) {
			continue
		}
		st.rev++
		st.outbox = append(st.outbox, readingEntry{s: s, rev: st.rev})
	}
	for _, e := range st.outbox {
		if slices.ContainsFunc(stored, func(s backend.ReadingSession) bool { return offline.SameReading(s, e.s) }) {
			continue
		}
		if err := store.KeepReading(e.s); err != nil {
			log.Printf("Could not save the reading session: %v", err)
		}
	}
	a.sendReading()
}

// afterReading waits for an in-flight send sequence before fetching reading statistics; without an active send it calls fn immediately.
// sent indicates an empty outbox, not that every report was accepted. Queued reports may be missing from statistics.
func (a *app) afterReading(fn func(sent bool)) {
	st := &a.reading
	if st.sending {
		st.settled = append(st.settled, fn)
		return
	}
	fn(len(st.outbox) == 0)
}

// sendReading sends one queued report at a time, in outbox order.
func (a *app) sendReading() {
	st := &a.reading
	rs, ok := a.conn.(backend.ReadingSessions)
	if !ok || a.systemSuspended || st.sending || st.unsupported || len(st.outbox) == 0 {
		return
	}
	e, ctx := st.outbox[0], a.sessionCtx
	st.sending = true
	a.later(func() func() {
		err := rs.RecordReading(ctx, e.s)
		return func() { a.readingSent(e, err) }
	})
}

func (a *app) readingSent(e readingEntry, err error) {
	st := &a.reading
	st.sending = false
	switch {
	case errors.Is(err, backend.ErrNotSupported):
		st.unsupported, st.outbox, st.visit = true, nil, nil
		if store := a.readingStore(); store != nil {
			if err := store.ClearReading(); err != nil {
				log.Printf("Could not remove the saved reading session: %v", err)
			}
		}
	case err == nil || errors.Is(err, backend.ErrRejected) || errors.Is(err, backend.ErrNotFound) || errors.Is(err, backend.ErrForbidden):
		// Settle accepted and permanently rejected reports. Keep newer revisions in memory and remove a stored report only if its contents still match.
		if err != nil {
			log.Printf("The server rejected the reading session; dropping the report: %v", err)
		} else {
			a.markReadTimeStale()
			a.markTimelineStale()
			a.markStatsStale()
		}
		if i := slices.IndexFunc(st.outbox, func(o readingEntry) bool { return o.s.ID == e.s.ID }); i >= 0 && st.outbox[i].rev == e.rev {
			st.outbox = slices.Delete(st.outbox, i, i+1)
		}
		if store := a.readingStore(); store != nil {
			if err := store.SettleReading(e.s); err != nil {
				log.Printf("Could not remove the saved reading session: %v", err)
			}
		}
		a.sendReading()
	default:
		// Keep the report queued on transient failures. Try again when reporting or reconnecting.
		log.Printf("Could not send the reading session: %v", err)
	}
	if !st.sending {
		// A later transient failure does not undo earlier confirmations in this batch.
		if a.quitting == quitRunning {
			a.refreshVisibleTimeline()
			if p := a.stats; p != nil && p.stale && a.statsVisible() {
				a.loadStatsBook(p)
			}
		}
		settled := st.settled
		st.settled = nil
		for _, fn := range settled {
			fn(len(st.outbox) == 0)
		}
	}
	if a.quitting == quitFlushing && !a.quitPending() {
		a.finishQuit()
	}
}

// resetReading finishes the active visit while the old account and offline store are still selected.
func (a *app) resetReading() {
	if a.reading.visit != nil {
		tick()
		// Persist without starting a send on the outgoing connection. Replay when the same account reconnects.
		a.reading.sending = true
		a.endVisit(a.now)
	}
	a.reading = readingState{}
	a.pace = paceState{}
}
