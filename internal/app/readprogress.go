package app

import (
	"context"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"log"
	"slices"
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

// progress captures the connection and context for this session. After a
// reset, old completions cannot update progress in the new session.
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
			u, err := s.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: time.Now().Unix()})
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
			if gen == a.gen {
				st := a.offStore()
				switch {
				case err == nil:
					a.progressSaved(w.Chapter)
					at := a.now.Unix()
					a.saved(res.(backend.Unread), []int{w.Chapter}, func(c *chapter) {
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
						st.Record(offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: time.Now().Unix()}, false)
					}
				case st != nil && st.Has(w.Chapter):
					// Queue progress for this offline copy to replay after reconnecting.
					a.keepProgress(st, w)
				default:
					a.progressFailed(w, err)
				}
			}
			// While quitting, flush progress recorded during the wait as well. Failed writes must not leave shutdown waiting for its timeout.
			if a.quitting == quitFlushing {
				if a.syncer != nil {
					a.syncer.Flush()
				}
				if !a.quitPending() {
					a.finishQuit()
				}
			}
		},
	}
	return a.syncer
}

// keepUnsentProgress queues writes the ending session has not finished, so chapters with a local copy keep them for replay.
// A write that did reach the server is harmless to replay: replay only moves progress forward.
func (a *app) keepUnsentProgress() {
	st := a.offStore()
	if a.syncer == nil || st == nil {
		return
	}
	for _, w := range a.syncer.Unsent() {
		if !st.Has(w.Chapter) {
			continue
		}
		if err := st.Record(offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: time.Now().Unix()}, true); err != nil {
			log.Printf("Could not keep unsent reading progress: %v", err)
		}
	}
}

// progressFailed handles a write that neither the server nor a local copy
// saved. If a newer write is still unsent, fold the read flag into it and
// wait for that result. Otherwise retain the failure in the open reader, or
// report it in a toast when the reader is closed.
func (a *app) progressFailed(w progress.Write, err error) {
	if a.progress().Absorb(w) {
		return
	}
	msg := a.messages().ReaderProgressSaveFailed(errorDetail(a.messages(), err))
	if r := a.reader; r != nil {
		r.notice = msg
		r.unsaved.add(w, err)
		return
	}
	a.fail(msg)
}

// progressSaved discards a previous write failure for this chapter after the server or the offline copy saves its progress.
func (a *app) progressSaved(chapter int) {
	if r := a.reader; r != nil {
		r.unsaved.take(chapter)
	}
}

// setProgress supersedes an older failed write for the same chapter, but
// preserves its read flag in the new write.
func (a *app) setProgress(w progress.Write) {
	if old, ok := a.reader.unsaved.take(w.Chapter); ok {
		w.Read = w.Read || old.Read
	}
	a.progress().Set(w)
}

// unsavedProgress keeps at most one failed, still-current write per chapter.
// A newer pending write or successful save removes the failure. The completion
// screen uses this state to offer retry and avoid counting an unsaved finish
// as read, even if a page turn already cleared the top-bar notice.
type unsavedProgress struct {
	writes []progress.Write
	err    error // Most recent write error.
}

func (u *unsavedProgress) add(w progress.Write, err error) {
	u.err = err
	u.writes = append(u.writes, w)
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

func (u *unsavedProgress) has(chapter int) bool {
	return slices.ContainsFunc(u.writes, func(w progress.Write) bool { return w.Chapter == chapter })
}

// retryProgress resends the latest failed writes as-is. If they fail again,
// progressFailed puts them back unless a newer write supersedes them.
func (a *app) retryProgress() {
	r, sync := a.reader, a.progress()
	ws := r.unsaved.writes
	r.unsaved = unsavedProgress{}
	for _, w := range ws {
		sync.Set(w)
	}
	sync.Flush()
}

type progressManga struct {
	unread   int
	revision uint64
}

type progressChanges struct {
	revision uint64
	mangas   map[int]progressManga
}

func (a *app) progressSnapshot() uint64 { return a.progressChanges.revision }

func (a *app) restoreLibraryProgress(mangas []*manga, since uint64) {
	for _, m := range mangas {
		if saved := a.progressChanges.mangas[m.id]; saved.revision > since {
			m.unread = saved.unread
		}
	}
}

// saved updates the library, live details (including ones owned by the reader), updates, and history after a successful write.
func (a *app) saved(u backend.Unread, ids []int, change func(*chapter)) {
	changes := &a.progressChanges
	changes.revision++
	if changes.mangas == nil {
		changes.mangas = map[int]progressManga{}
	}
	changes.mangas[u.Manga] = progressManga{unread: u.Count, revision: changes.revision}
	// Probe the change on an empty chapter to update the library's reading markers without reloading the full library for Home recommendations.
	probe := chapter{}
	change(&probe)
	touched := probe.read || probe.lastPage > 0
	for _, m := range a.mangas {
		if m.id == u.Manga {
			m.unread = u.Count
			if touched {
				m.everRead, m.read = true, a.now.Unix()
			}
		}
	}
	a.libraryRev++
	open := false
	for _, d := range a.liveDetails() {
		if d.m.id != u.Manga {
			continue
		}
		open = true
		d.m.unread = u.Count
		applyChapterChange(d, ids, change)
		// Page turns save progress periodically. Defer persisting the active reader's detail snapshot until the reader closes.
		if a.readerDetail() != d {
			a.persistDetail(d)
		}
	}
	if !open {
		a.patchDetailSnap(u.Manga, ids, change)
	}
	if up := a.updates; up != nil {
		for i := range up.rows {
			if slices.Contains(ids, up.rows[i].id) {
				c := chapter{read: up.rows[i].read}
				change(&c)
				up.rows[i].read = c.read
				up.rev++
			}
		}
		up.stale = true
		if up.loading {
			up.gen++
			up.loading = false
		}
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
		h.stale = true
		if h.loading {
			h.gen++
			h.loading = false
		}
	}
	a.homeStale()
}

// homeStale invalidates in-flight Home requests so stale snapshots cannot
// overwrite newer progress.
func (a *app) homeStale() {
	if p := a.homePage; p != nil {
		p.stale = true
		if p.loading || p.week.loading {
			p.gen++
			p.loading, p.week.loading = false, false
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
				if origin, ok := r.rewindStep(e.Origin); ok && r.cur == origin && r.ahead(origin, s) {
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
	w, ok := progress.At(progress.Chapter{Page: ch.lastPage, Read: ch.read}, p.num, at.end)
	if !ok {
		sync.Clear(ch.id)
		return
	}
	w.Chapter = ch.id
	a.setProgress(w)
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
		a.setProgress(progress.Write{Chapter: s.id, Page: p.num, Read: true})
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
		w.Chapter = from.id
		a.setProgress(w)
	}
	sync.Flush()
}

func (a *app) markChapters(d *detail, idx []int, read bool) {
	// The chapter snapshot may not contain every index requested by the UI.
	var ids []int
	for _, i := range idx {
		if i < 0 || i >= len(d.chapters) {
			continue
		}
		if d.chapters[i].read != read || !read && d.chapters[i].lastPage > 0 {
			ids = append(ids, d.chapters[i].id)
		}
	}
	a.markChapterIDs(ids, read, func(err error) {
		if a.shows(d) {
			a.fail(a.messages().ReaderMarkFailed(errorDetail(a.messages(), err)))
		}
	})
}

// markChapterIDs marks chapters read or unread, clearing page positions when marking unread. Update caches on success, and sync trackers when marking read.
func (a *app) markChapterIDs(ids []int, read bool, failed func(error)) {
	if len(ids) == 0 || !a.startLibraryWrite() {
		return
	}
	s, ctx, gen, turn, store := a.conn, a.sessionCtx, a.gen, a.progressLock(), a.offStore()
	a.later(func() func() {
		var unread []backend.Unread
		err := turn.take(ctx)
		if err == nil {
			unread, err = s.MarkChapters(ctx, ids, read)
			if err == nil && store != nil {
				if err := store.Forget(ids...); err != nil {
					log.Printf("Could not drop superseded offline progress: %v", err)
				}
			}
			turn.release()
		}
		return func() {
			if gen != a.gen {
				return
			}
			a.endLibraryWrite()
			if err != nil {
				failed(err)
				return
			}
			// A selection in the unified view can span sources. The server returns an unread count for each affected manga.
			var mangas []int
			for _, u := range unread {
				a.saved(u, ids, func(c *chapter) {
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
