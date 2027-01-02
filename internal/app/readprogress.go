package app

import (
	"context"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
)

// Debounce page-turn progress writes, matching the web app. Tests can shorten this delay.
var progressDelay = 600 * time.Millisecond

// progressTurn serializes this session's progress writes: reader saves, offline replay, and explicit marks.
// Hold it until the offline queue reflects the result, so replay never sends an entry that a newer write has superseded.
type progressTurn chan struct{}

func (t progressTurn) take(ctx context.Context) error {
	select {
	case t <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t progressTurn) release() { <-t }

func (a *app) progressLock() progressTurn {
	if a.progressTurn == nil {
		a.progressTurn = make(progressTurn, 1)
	}
	return a.progressTurn
}

// replayTracker records offline replay writes per chapter so explicit marks can detect when a concurrent
// replay updated (or is updating) the server ahead of the UI snapshot.
type replayTracker struct {
	mu       sync.Mutex
	inFlight map[int]int
	saved    map[int]uint64
	applied  map[int]uint64
}

func (a *app) replayState() *replayTracker {
	if a.replayTrack == nil {
		a.replayTrack = &replayTracker{}
	}
	return a.replayTrack
}

func (r *replayTracker) begin(chapter int) {
	r.mu.Lock()
	if r.inFlight == nil {
		r.inFlight = map[int]int{}
	}
	r.inFlight[chapter]++
	r.mu.Unlock()
}

func (r *replayTracker) abort(chapter int) {
	r.mu.Lock()
	if n := r.inFlight[chapter]; n <= 1 {
		delete(r.inFlight, chapter)
	} else {
		r.inFlight[chapter] = n - 1
	}
	r.mu.Unlock()
}

func (r *replayTracker) savedWrite(chapter int) uint64 {
	r.mu.Lock()
	if n := r.inFlight[chapter]; n <= 1 {
		delete(r.inFlight, chapter)
	} else {
		r.inFlight[chapter] = n - 1
	}
	if r.saved == nil {
		r.saved = map[int]uint64{}
	}
	r.saved[chapter]++
	seq := r.saved[chapter]
	r.mu.Unlock()
	return seq
}

func (r *replayTracker) markApplied(chapter int, seq uint64) {
	r.mu.Lock()
	if r.applied == nil {
		r.applied = map[int]uint64{}
	}
	if seq > r.applied[chapter] {
		r.applied[chapter] = seq
	}
	r.mu.Unlock()
}

func (r *replayTracker) pending(chapter int) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inFlight[chapter] > 0 || r.saved[chapter] > r.applied[chapter]
}

func (r *replayTracker) snapshotApplied(chapters []int) map[int]uint64 {
	if r == nil || len(chapters) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.applied) == 0 && len(r.saved) == 0 && len(r.inFlight) == 0 {
		return nil
	}
	snap := make(map[int]uint64, len(chapters))
	for _, id := range chapters {
		snap[id] = r.applied[id]
	}
	return snap
}

func (r *replayTracker) savedAfter(chapter int, applied uint64) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.saved[chapter] > applied
}

// progress captures the connection and context for this session. After a
// reset or finished quit, old completions cannot update progress or offline state.
func (a *app) progress() *progress.Syncer {
	if a.syncer != nil {
		return a.syncer
	}
	s, ctx, gen, turn := a.conn, a.sessionCtx, a.gen, a.progressLock()
	held := false // Save sets it before posting Done, and only one write is in flight.
	a.syncer = &progress.Syncer{
		Delay: progressDelay,
		Post:  a.post,
		Save: func(w progress.Write) (any, error) {
			if s == nil {
				return nil, catalogError(locales.Messages.ReaderNotConnected)
			}
			if err := turn.take(ctx); err != nil {
				return nil, err
			}
			held = true
			if w.Verify {
				// A timed-out direct open must not overwrite a later position
				// just because the connection recovered before the next turn.
				r, err := backend.DownloadDetail(ctx, s, w.Manga)
				if err != nil {
					return nil, err
				}
				i := slices.IndexFunc(r.Chapters, func(c backend.Chapter) bool { return c.ID == w.Chapter })
				if i < 0 {
					return nil, backend.ErrIncomplete
				}
				c := r.Chapters[i]
				if _, ok := replay(offline.Progress{Page: w.Page, Read: w.Read}, c.Read, c.LastPage); !ok {
					return c, nil
				}
			}
			at := w.At
			if at == 0 {
				at = time.Now().Unix()
			}
			u, err := s.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: at})
			if err != nil {
				return nil, err
			}
			return u, nil
		},
		Done: func(w progress.Write, res any, err error) {
			if held {
				held = false
				defer turn.release()
			}
			if gen == a.gen && a.quitting != quitDone {
				st := a.offStore()
				// A deletion can checkpoint a newer turn while this request
				// is in flight. Only the last queued write may retire it.
				newer := slices.ContainsFunc(a.syncer.Queued(), func(next progress.Write) bool { return next.Chapter == w.Chapter })
				if newer && st != nil && a.pendingOfflineSet()[w.Chapter] {
					// The checkpoint already folded in the previous read flag.
					a.syncer.Absorb(w)
					st = nil
				}
				current, alreadySaved := res.(backend.Chapter)
				switch {
				case alreadySaved:
					a.progressSaved(w.Chapter)
					if st != nil {
						st.Record(offline.Progress{Chapter: w.Chapter, Page: current.LastPage, Read: current.Read, At: current.LastReadAt}, false)
					}
				case err == nil:
					a.progressSaved(w.Chapter)
					a.resendProgress(false) // The server is taking writes again.
					at := w.At
					if at == 0 {
						at = a.now.Unix()
					}
					a.savedAt(res.(backend.Unread), []int{w.Chapter}, w.At, func(c *chapter) {
						c.lastPage, c.lastReadAt = w.Page, at
						c.read = c.read || w.Read
					})
					if w.Read {
						a.syncTrackProgressMany([]int{res.(backend.Unread).Manga})
					}
					// While reading, refresh widgets only after saving a completed chapter. Also refresh after writes saved outside the reader or while quitting.
					if w.Read || a.screen != screenReader || a.quitting == quitFlushing {
						a.syncWidgets()
					}
					if st != nil {
						// Mirror the confirmed progress to the offline chapter record, if present, without queuing another server write.
						st.Record(offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: at}, false)
					}
				case st != nil && (st.Has(w.Chapter) || a.pendingOfflineSet()[w.Chapter]):
					// Queue progress for this offline copy to replay after reconnecting.
					a.keepProgress(st, w)
				default:
					a.progressFailed(w, err)
				}
				a.holdOpenChapters()
				a.resumeDeferredResend()
			}
			// While quitting, flush progress recorded during the wait as well. Failed writes must not leave shutdown waiting for its timeout.
			if a.quitting == quitFlushing {
				if a.syncer != nil {
					a.syncer.Flush()
				}
				a.settleQuit()
			}
		},
	}
	return a.syncer
}

// Failed and queued turns are disjoint: setProgress supersedes a failure
// when a new turn is queued for the same chapter.
func (a *app) outstandingProgress() []progress.Write {
	var writes []progress.Write
	if a.syncer != nil {
		writes = a.syncer.Queued()
	}
	return append(writes, a.unsaved.writes...)
}

// Flush before a deletion or session change so pending turns are final
// and earlier completion flags are included. A nil filter keeps all turns.
func (a *app) keepUnsentCopies(st *offline.Store, ids []int) error {
	if a.syncer != nil {
		a.syncer.Flush()
	}
	var err error
	for _, w := range a.outstandingProgress() {
		if ids != nil && !slices.Contains(ids, w.Chapter) || !st.Has(w.Chapter) {
			continue
		}
		if e := st.Record(a.offlineProgress(w), true); e != nil {
			err = e
			continue
		}
		a.progressSaved(w.Chapter)
	}
	return err
}

// keepUnsentProgress queues writes the ending session has not finished, so chapters with a local copy keep them for replay.
// A write that did reach the server is harmless to replay: replay only moves progress forward.
func (a *app) keepUnsentProgress() {
	st := a.offStore()
	if st == nil {
		return
	}
	if err := a.keepUnsentCopies(st, nil); err != nil {
		log.Printf("Could not keep unsent reading progress: %v", err)
	}
}

// progressFailed handles a write that neither the server nor a local copy
// saved. If a newer write is still unsent, fold the read flag into it and
// wait for that result. Otherwise keep the write for resendProgress and report
// it in the open reader, or in a toast when the reader is closed.
func (a *app) progressFailed(w progress.Write, err error) {
	if a.progress().Absorb(w) {
		return
	}
	msg := actionMessage(func(m locales.Messages) string {
		return m.ReaderProgressSaveFailed(errorDetail(m, err))
	})
	if w.At == 0 {
		w.At = time.Now().Unix()
	}
	a.unsaved.add(w, err)
	if r := a.reader; r != nil {
		r.notice = msg
		return
	}
	a.fail(msg.text(a.messages()))
}

// progressSaved discards a previous write failure for this chapter after the server or the offline copy saves its progress.
func (a *app) progressSaved(chapter int) {
	a.unsaved.take(chapter)
}

// setProgress supersedes an older failed write for the same chapter, but
// preserves its read flag in the new write.
func (a *app) setProgress(s step, w progress.Write) {
	w.Manga, w.Chapter = s.d.m.id, s.id
	// A stale listing also supplies the position for adjacent online chapters.
	w.Verify = a.reader != nil && a.reader.unverifiedDownload == s.d
	if old, ok := a.unsaved.take(w.Chapter); ok {
		w.Read = w.Read || old.Read
	}
	a.progress().Set(w)
}

// unsavedProgress keeps at most one failed, still-current write per chapter.
// A newer pending write or successful save removes the failure. The completion
// screen uses this state to offer retry and avoid counting an unsaved finish
// as read, even if a page turn already cleared the top-bar notice.
// It outlives the reader but not the session: chapter IDs belong to the account.
type unsavedProgress struct {
	writes        []progress.Write
	err           error // Most recent write error.
	sending       bool  // resendProgress is reading the server's state.
	pendingResend bool  // A library write, a progress check or a replay is still in flight.
	pendingAgain  bool  // A deferred resend requested a fresh attempt (again == true).
	// resent lists chapters already resent after another write succeeded. If that failed too, the next reconnect
	// or an explicit retry tries again, not every page turn.
	resent map[int]bool
}

func (u *unsavedProgress) add(w progress.Write, err error) {
	u.err = err
	u.writes = append(u.writes, w)
}

// settle drops w once it is saved, unless a newer failure replaced it.
func (u *unsavedProgress) settle(w progress.Write) {
	u.writes = slices.DeleteFunc(u.writes, func(o progress.Write) bool { return o == w })
}

func (u *unsavedProgress) take(chapter int) (progress.Write, bool) {
	i := slices.IndexFunc(u.writes, func(w progress.Write) bool { return w.Chapter == chapter })
	if i < 0 {
		return progress.Write{}, false
	}
	w := u.writes[i]
	u.writes = slices.Delete(u.writes, i, i+1)
	return w, true
}

// forgetManga drops the failures of whole titles that an explicit mark has superseded.
func (u *unsavedProgress) forgetManga(mangas []int) {
	u.writes = slices.DeleteFunc(u.writes, func(w progress.Write) bool { return slices.Contains(mangas, w.Manga) })
}

// forget drops failures that an explicit mark has superseded.
func (u *unsavedProgress) forget(chapters []int) {
	u.writes = slices.DeleteFunc(u.writes, func(w progress.Write) bool { return slices.Contains(chapters, w.Chapter) })
}

func (u *unsavedProgress) has(chapter int) bool {
	return slices.ContainsFunc(u.writes, func(w progress.Write) bool { return w.Chapter == chapter })
}

// retryProgress is the completion view's Retry. The failures can come from readers closed long ago, so it also only moves progress forward.
func (a *app) retryProgress() { a.resendProgress(true) }

// resendProgress saves writes that failed earlier in the session, including those of chapters the reader has moved past.
// Like offline replay, it reads the server's state first and only moves progress forward: another device may have read on.
// It runs when the event stream reconnects or the reader asks (again) and, once per failed chapter, after another write succeeds.
func (a *app) resendProgress(again bool) {
	u := &a.unsaved
	if a.conn == nil {
		return
	}
	if again {
		// A replay in the write queue has left u.writes, but may still fail.
		// Keep the retry until its result is known, even during the save itself.
		if a.syncer != nil && slices.ContainsFunc(a.syncer.Queued(), func(w progress.Write) bool { return u.resent[w.Chapter] }) {
			u.pendingResend, u.pendingAgain = true, true
			return
		}
		u.resent = nil
	}
	if !slices.ContainsFunc(u.writes, func(w progress.Write) bool { return !u.resent[w.Chapter] }) {
		return
	}
	if a.libraryWriting || u.sending || u.pendingResend {
		u.pendingResend = true
		u.pendingAgain = u.pendingAgain || again
		return
	}
	u.sending = true
	ws := slices.DeleteFunc(slices.Clone(u.writes), func(w progress.Write) bool { return u.resent[w.Chapter] })
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		type state struct {
			page int
			read bool
		}
		known, books := map[int]state{}, map[int]bool{}
		for _, w := range ws {
			if _, asked := books[w.Manga]; asked {
				continue
			}
			d, err := backend.DownloadDetail(ctx, s, w.Manga)
			books[w.Manga] = err == nil
			if err != nil {
				log.Printf("Could not check reading progress before resending it: %v", err)
				continue
			}
			for _, c := range d.Chapters {
				known[c.ID] = state{c.LastPage, c.Read}
			}
		}
		return func() {
			u.sending = false
			if a.quitting == quitDone {
				return
			}
			if a.libraryWriting {
				u.pendingResend = true
				u.pendingAgain = u.pendingAgain || again
				return // An explicit mark is in flight and decides these chapters.
			}
			for _, w := range ws {
				// Leave a write superseded meanwhile, or whose title could not be read, as it is.
				if !books[w.Manga] || !slices.Contains(u.writes, w) {
					continue
				}
				st, ok := known[w.Chapter]
				if ok {
					_, ok = replay(offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read}, st.read, st.page)
				}
				if !ok {
					a.progressSaved(w.Chapter) // The server is already at or past this point, or no longer has the chapter.
					continue
				}
				u.take(w.Chapter)
				if !a.progress().Resend(w) {
					continue
				}
				if u.resent == nil {
					u.resent = map[int]bool{}
				}
				u.resent[w.Chapter] = true
			}
			if u.pendingResend {
				a.resumeDeferredResend()
				return
			}
			a.settleQuit()
		}
	})
}

func (a *app) resumeDeferredResend() {
	u := &a.unsaved
	if !u.pendingResend || u.sending || a.libraryWriting {
		return
	}
	// A replay leaves unsaved.writes before SaveProgress can fail. Wait for
	// submitted writes to settle, but not for a still-cancelable page turn.
	if a.syncer != nil && len(a.syncer.Queued()) != 0 {
		return
	}
	again := u.pendingAgain
	u.pendingResend = false
	u.pendingAgain = false
	if a.quitting == quitDone {
		return
	}
	a.resendProgress(again)
	a.settleQuit()
}

type progressManga struct {
	unread   int
	read     int64
	everRead bool
	checked  bool // A current chapter list can rule out progress on other chapters.
	revision uint64
}

type progressChanges struct {
	revision uint64
	mangas   map[int]progressManga
}

func (a *app) progressSnapshot() uint64 { return a.progressChanges.revision }

func (saved progressManga) apply(c shelfCount) shelfCount {
	// An unread count cannot distinguish an untouched book from a page
	// position without a reading date. Preserve evidence on late snapshots.
	c.everRead = saved.everRead || !saved.checked && c.started()
	c.unread = saved.unread
	c.read = max(c.read, saved.read)
	c.everRead = c.started()
	return c
}

func (a *app) restoreLibraryProgress(mangas []*manga, since uint64) {
	for _, m := range mangas {
		if saved := a.progressChanges.mangas[m.id]; saved.revision > since {
			m.setReading(saved.apply(countOf(m)))
		}
	}
}

// saved updates the library, live details (including ones owned by the reader), updates, and history after a successful write.
func (a *app) saved(u backend.Unread, ids []int, change func(*chapter)) { a.savedAt(u, ids, 0, change) }

// savedAt is saved for a write resent after its reading time past, in Unix seconds; zero means the reading happened now.
// Past reading does not replace a chapter or title read since.
func (a *app) savedAt(u backend.Unread, ids []int, past int64, change func(*chapter)) {
	changes := &a.progressChanges
	changes.revision++
	if changes.mangas == nil {
		changes.mangas = map[int]progressManga{}
	}
	probe := chapter{}
	change(&probe)
	saved := progressManga{unread: u.Count, revision: changes.revision, read: probe.lastReadAt, everRead: probe.started()}
	m, prev := a.sourceSummary(u.Manga)
	a.libraryRev++
	open := false
	for _, d := range a.liveDetails() {
		if d.m.id != u.Manga {
			continue
		}
		open = true
		d.m.unread = u.Count
		touched := applyChapterChange(d, ids, past, change)
		if !saved.everRead && d.fresh && !d.stale && !d.loading && !d.refreshing && !d.refetch && d.err == nil {
			c := d.readingCount()
			saved.everRead = c.everRead
			saved.checked = saved.checked || touched && c.unread == u.Count && (m == nil || c.total == prev.total)
		}
		// Page turns save progress periodically. Defer persisting the active reader's detail snapshot until the reader closes.
		if a.readerDetail() != d {
			a.persistDetail(d)
		}
	}
	if m != nil {
		c := saved.apply(prev)
		if a.libraryWriting && !saved.checked && !saved.everRead && c.everRead && c.read == 0 && c.unread == c.total {
			// Reconcile one or many unread marks with a single library
			// refresh after the write. Keep the previous evidence on failure.
			a.libraryPending = true
		}
		saved.read, saved.everRead = c.read, c.everRead
		m.setSourceReading(c)
	}
	changes.mangas[u.Manga] = saved
	if !open {
		a.patchDetailSnap(u.Manga, ids, past, change)
	}
	if up := a.updates; up != nil {
		for i := range up.rows {
			if slices.Contains(ids, up.rows[i].id) {
				c := chapter{read: up.rows[i].read, lastPage: up.rows[i].lastPage}
				change(&c)
				up.rows[i].read, up.rows[i].lastPage = c.read, c.lastPage
				up.rev++
			}
		}
		up.invalidate()
	}
	if h := a.history; h != nil {
		for i := range h.rows {
			if slices.Contains(ids, h.rows[i].id) {
				c := chapter{read: h.rows[i].done, lastPage: h.rows[i].lastPage}
				change(&c)
				h.rows[i].done, h.rows[i].lastPage = c.read, c.lastPage
			}
		}
		h.rev++
		h.invalidate()
	}
	a.homeStale()
}

// homeStale invalidates in-flight Home requests so stale snapshots cannot
// overwrite newer progress.
func (a *app) homeStale() {
	if p := a.homePage; p != nil {
		p.stale = true
		p.cancelInFlight()
		if p.loading || p.week.loading || p.stats.loading {
			p.gen++
			p.stats.seq++
			p.loading, p.week.loading, p.stats.loading = false, false, false
		}
	}
}

func (a *app) readerDetail() *detail {
	if a.reader == nil {
		return nil
	}
	return a.reader.d
}

// trackProgress handles both reader input and layout changes. A layout change
// can expose a new page without counting as input or resetting the idle cutoff.
// Do not record page positions underneath the completion screen: the final
// page was recorded before it opened.
func (a *app) trackProgress(input bool) {
	a.readingSeen(input)
	r := a.reader
	if a.libraryWriting || r.end != nil {
		return
	}
	p := r.pages[r.index]
	changed := false
	if s := r.stepOf(p); s != r.cur {
		if r.cur.d != nil {
			if e := r.rewind; e != nil && (input || r.scrolled) && r.returning == nil {
				if origin, ok := r.rewindStep(e.Origin); ok && (r.cur == origin || r.sameRow(origin, r.cur)) && r.ahead(origin, s) {
					r.scrolled = false
					r.resume = resumeNote{}
					a.endRewind()
				}
			}
			a.leaveChapter(r.cur, s)
		}
		r.unfinished = step{}
		r.back = r.cur.d != nil && r.ahead(s, r.cur)
		changed = r.cur.d != nil
		r.cur, r.openedPage, r.openedHalf, r.turned = s, p.num, r.half, false
		if changed {
			r.landingOnly = false
			r.lookBackAt = nil
		}
		// A jump replacing the chapter lands read-only on the requested page; anything else entered first cancels it.
		if l := r.landing; l != nil {
			r.landing = nil
			if s.d.m.id == l.Manga && s.id == l.Chapter && p.num == l.Page {
				r.landingOnly = true
			}
		}
		r.tracked = spot{num: -1}
		a.scheduleReadAhead()
	}
	a.rewindMoved(input, changed)
	// Turning to the other half of a split page is a turn too: on a split last
	// page it is what reaches the end.
	if p.num != r.openedPage || r.halved() && r.half != r.openedHalf {
		r.turned = true
		r.landingOnly = false
		r.lookBackAt = nil
	}
	// A chapter being appended can call this without changing the position.
	// Do not enqueue it again against chapter state that an in-flight write
	// has not updated yet.
	at := spot{p.num, r.atEnd()}
	if at == r.tracked {
		return
	}
	r.tracked = at
	r.curTotal = p.total
	ch := r.cur.chapter()
	sync := a.progress()
	// A look-back or read-only timeline landing leaves the followed place where it was.
	if r.justLooking(ch) || r.duplicate(ch.id) || r.rewind != nil || r.landingOnly {
		sync.Clear(ch.id)
		return
	}
	// Mark the end for the transition notice and strip separator when progress tracking reaches a qualifying last page. This does not confirm a successful write.
	if at.end {
		if r.ended == nil {
			r.ended = map[step]bool{}
		}
		r.ended[r.cur] = true
	}
	// Reopening at the saved position is not a turn back. An earlier
	// session may still be saving its last page.
	if !r.turned && !at.end && p.num == ch.lastPage {
		sync.Clear(ch.id)
		return
	}
	w, ok := sync.At(ch.id, progress.Chapter{Page: ch.lastPage, Read: ch.read}, p.num, at.end)
	if !ok && r.turned && a.unsaved.has(ch.id) {
		// Supersede a failed write so a later retry cannot undo this turn.
		w, ok = progress.Write{Page: p.num}, true
	}
	if !ok {
		sync.Clear(ch.id)
		return
	}
	a.setProgress(r.cur, w)
}

type spot struct {
	num int
	end bool
}

// justLooking keeps a peek at an already-read or previous chapter from
// replacing its saved page or marking it read before the reader turns a page.
func (r *reader) justLooking(c chapter) bool {
	return !r.turned && (c.read || r.back)
}

func (r *reader) atEnd() bool {
	p := r.pages[r.index]
	// The final page in a two-page spread can count as the end, but an unloaded image makes the pairing provisional.
	// Once its dimensions are known, a wide page may need a spread of its own.
	if sp := r.spread(); len(sp) == 1 || !slices.ContainsFunc(sp, func(i int) bool { return r.pages[i].orig == 0 }) {
		for _, i := range sp {
			if q := r.pages[i]; q.step == p.step && q.num == q.total-1 {
				// If the last page is split, only its second half counts. Wait if unknown dimensions could still require a split.
				return r.mode == "strip" || r.half == 1 || !r.maySplit() || q.orig != 0 && !pageWide(q)
			}
		}
	}
	// In strip mode, the current chapter's final page can be the last visible row or appear above a visible row from the next chapter.
	if r.mode == "strip" && r.lastVisible >= r.index && r.lastVisible < len(r.pages) {
		q := r.pages[r.lastVisible]
		return q.step > p.step || q.step == p.step && q.num == q.total-1
	}
	return false
}

// stripEnds queues read progress for chapters below the current one in strip mode. A short chapter can be fully visible
// without ever becoming the current chapter. Count its last page only when another row is visible below it or
// it is the final row and the viewport is at the bottom. All aspect ratios from the top row through it must be known.
// Leave already-read chapters and skipped duplicates alone. Report whether any new completion was recorded.
func (a *app) stripEnds() bool {
	r := a.reader
	// A look-back or read-only landing marks nothing read.
	if r.mode != "strip" || a.libraryWriting || r.end != nil || r.rewind != nil || r.landingOnly {
		return false
	}
	top, added := r.pages[r.index].step, false
	for i := r.index; i <= r.lastVisible && i < len(r.pages); i++ {
		p := r.pages[i]
		if p.aspect == 0 {
			break
		}
		s := r.stepOf(p)
		if p.step == top || p.num != p.total-1 || r.ended[s] || s.chapter().read || r.duplicate(s.id) {
			continue
		}
		if i == r.lastVisible && (i < len(r.pages)-1 || !r.atBottom()) {
			break // Only the top of the chapter's last page is visible.
		}
		if r.ended == nil {
			r.ended = map[step]bool{}
		}
		r.ended[s], added = true, true
		a.setProgress(s, progress.Write{Page: p.num, Read: true})
	}
	return added
}

func (a *app) leaveChapter(from, to step) {
	if a.libraryWriting {
		return
	}
	r, sync := a.reader, a.progress()
	c := from.chapter()
	if r.justLooking(c) || r.duplicate(from.id) || r.rewind != nil || r.landingOnly {
		sync.Flush()
		return
	}
	// A chapter switch may already have replaced the old pages, so use the total saved during tracking.
	forward := r.ahead(from, to) && from != r.unfinished
	if w, ok := progress.OnLeave(progress.Chapter{Page: c.lastPage, Read: c.read}, forward, r.curTotal-1); ok {
		if w.Read {
			if r.ended == nil {
				r.ended = map[step]bool{}
			}
			r.ended[from] = true
		}
		a.setProgress(from, w)
	}
	sync.Flush()
}

func (a *app) markChapters(d *detail, idx []int, read bool) {
	// The chapter snapshot may not contain every index requested by the UI.
	var ids, same []int
	for _, i := range idx {
		if i < 0 || i >= len(d.chapters) {
			continue
		}
		if d.chapters[i].read != read || !read && d.chapters[i].lastPage > 0 {
			ids = append(ids, d.chapters[i].id)
		} else {
			same = append(same, d.chapters[i].id)
		}
	}
	a.markChapterIDsWithSame(ids, same, read, func(err error) {
		if a.shows(d) {
			a.fail(a.messages().ReaderMarkFailed(errorDetail(a.messages(), err)))
		}
	})
}

// markChapterIDs marks chapters read or unread, clearing page positions when marking unread. Update caches on success, and sync trackers when marking read.
func (a *app) markChapterIDs(ids []int, read bool, failed func(error)) {
	a.markChapterIDsWithSame(ids, nil, read, failed)
}

func (a *app) markChapterIDsWithSame(ids, same []int, read bool, failed func(error)) {
	replays, store := a.replayState(), a.offStore()
	pending := a.pendingOfflineSet()
	var writeSame map[int]bool
	if read {
		for _, id := range same {
			if pending[id] || a.unsaved.has(id) {
				if writeSame == nil {
					writeSame = make(map[int]bool)
				}
				writeSame[id] = true
			}
		}
	}
	if len(ids) == 0 {
		if len(same) == 0 {
			return
		}
		needWork := len(writeSame) > 0
		if !needWork {
			for _, id := range same {
				if pending[id] || replays.pending(id) || store != nil && store.MangaOf(id) != 0 {
					needWork = true
					break
				}
			}
		}
		if !needWork {
			if !read {
				a.unsaved.forget(same) // Already unread locally: nothing to write, but a failed write must not overwrite it later.
			}
			return
		}
	}
	if !a.startLibraryWrite() {
		return
	}
	if !read && len(same) > 0 {
		a.unsaved.forget(same) // Already unread locally: drop failed in-memory writes so resend will not overwrite it later.
	}
	appliedSnap := replays.snapshotApplied(same)
	s, ctx, turn := a.conn, a.sessionCtx, a.progressLock()
	ids, same = slices.Clone(ids), slices.Clone(same)
	a.later(func() func() {
		var unread []backend.Unread
		var writeIDs, sameOnly []int
		err := turn.take(ctx)
		if err == nil {
			writeIDs = ids
			for _, id := range same {
				// A chapter shown as read can lead the server solely through queued or unsaved progress:
				// write it to the server before forgetting its offline record, and retain the queue on failure.
				if replays.savedAfter(id, appliedSnap[id]) || writeSame[id] {
					writeIDs = append(writeIDs, id)
				} else {
					sameOnly = append(sameOnly, id)
				}
			}
			if len(writeIDs) > 0 {
				unread, err = s.MarkChapters(ctx, writeIDs, read)
			}
			if store != nil {
				var confirmed []int
				if err == nil {
					confirmed = slices.Concat(ids, same)
				} else if !read && ctx.Err() == nil {
					// Only already-unread chapters can discard queued progress after a failed mark.
					confirmed = sameOnly
				}
				if ferr := store.MarkChapters(confirmed, read, time.Now().Unix()); ferr != nil {
					log.Printf("Could not apply offline chapter marks: %v", ferr)
				}
			}
			turn.release()
		}
		return func() {
			defer a.endLibraryWrite()
			if err != nil {
				if failed != nil {
					failed(err)
				}
				return
			}
			if len(writeIDs) == 0 {
				return
			}
			a.unsaved.forget(writeIDs)
			// A selection in the unified view can span sources. The server returns an unread count for each affected manga.
			var mangas []int
			for _, u := range unread {
				a.saved(u, writeIDs, func(c *chapter) {
					c.read = read
					if !read {
						c.lastPage = 0
					}
				})
				mangas = append(mangas, u.Manga)
			}
			if read && len(mangas) > 0 {
				a.syncTrackProgressMany(mangas)
			}
		}
	})
}
