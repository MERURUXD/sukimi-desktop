package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
)

const defaultTimelineLimit = 50

// timelineStatus models the explicit lifecycle state of the reading timeline coordinator.
type timelineStatus uint8

const (
	timelineUnloaded timelineStatus = iota
	timelineLoading
	timelineLoadingMore
	timelineReady
	timelineEmpty
	timelineUnsupported
	timelineFailed
)

func (s timelineStatus) String() string {
	switch s {
	case timelineUnloaded:
		return "unloaded"
	case timelineLoading:
		return "loading"
	case timelineLoadingMore:
		return "loadingMore"
	case timelineReady:
		return "ready"
	case timelineEmpty:
		return "empty"
	case timelineUnsupported:
		return "unsupported"
	case timelineFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// timelineScope identifies either a unified work (API 7+) or a single manga
// edition (API 5+). Keeping both fields typed prevents WorkID/MangaID collisions.
type timelineScope struct {
	WorkID  int64
	MangaID int
}

func timelineScopeWork(id int64) timelineScope { return timelineScope{WorkID: id} }
func timelineScopeManga(id int) timelineScope  { return timelineScope{MangaID: id} }

func (s timelineScope) valid() bool  { return (s.WorkID > 0) != (s.MangaID > 0) }
func (s timelineScope) isWork() bool { return s.WorkID > 0 }

// timelineRange is an inclusive-start, exclusive-end [Since, Until) filter on
// visit start time. Zero bounds are open.
type timelineRange struct {
	Since time.Time
	Until time.Time
}

func (r timelineRange) unbounded() bool { return r.Since.IsZero() && r.Until.IsZero() }

func timelineLocalDayRange(start, end time.Time, loc *time.Location) timelineRange {
	since, until := timeline.RangeBounds(start, end, loc)
	return timelineRange{Since: since, Until: until}
}

// readingTimelineState coordinates fetching, pagination, API-level degradation,
// invalidation, and jump-to-visit for the reading timeline.
type readingTimelineState struct {
	status timelineStatus
	err    catalogError

	supported          bool
	supportKnown       bool
	workQuerySupported bool
	workQueryKnown     bool
	degradedToManga    bool

	requestedScope  timelineScope
	activeScope     timelineScope
	fallbackMangaID int
	dateRange       timelineRange
	limit           int

	visits      []backend.ReadingVisit
	timeline    timeline.Timeline
	next        string
	seenCursors map[string]struct{}
	stale       bool

	seq    uint64
	cancel context.CancelFunc
}

func (a *app) readingTimeline() *readingTimelineState {
	if a.timeline == nil {
		a.timeline = &readingTimelineState{limit: defaultTimelineLimit}
	}
	return a.timeline
}

func (t *readingTimelineState) cancelInFlight() {
	if t == nil {
		return
	}
	t.seq++
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
}

func (t *readingTimelineState) rebuild(loc *time.Location, complete bool) {
	t.timeline = timeline.Build(t.visits, timeline.Options{
		Location: loc,
		Complete: complete,
	})
}

func (a *app) timelineLocation() *time.Location {
	if !a.now.IsZero() && a.now.Location() != nil {
		return a.now.Location()
	}
	return time.Local
}

// loadTimeline loads the first page of a reading timeline for scope and range.
// When scope targets a WorkID on a server at API level 5-6 (where work queries
// return ErrNotSupported), fallbackMangaID lets the coordinator degrade cleanly
// to single-manga mode while reporting WorkQuerySupported == false.
func (a *app) loadTimeline(scope timelineScope, r timelineRange, fallbackMangaID int) {
	t := a.readingTimeline()
	t.cancelInFlight()
	t.requestedScope = scope
	t.activeScope = scope
	t.fallbackMangaID = fallbackMangaID
	t.dateRange = r
	if t.limit <= 0 {
		t.limit = defaultTimelineLimit
	}
	t.visits = nil
	t.timeline = timeline.Timeline{}
	t.next = ""
	t.seenCursors = nil
	t.err = nil
	t.stale = false
	t.degradedToManga = false

	if !scope.valid() {
		t.status = timelineFailed
		t.err = detailOf(backend.ErrRejected)
		return
	}
	if a.conn == nil || a.sessionCtx == nil {
		t.status = timelineFailed
		t.err = detailOf(backend.ErrNoToken)
		return
	}
	src, ok := a.conn.(backend.ReadingTimeline)
	if !ok {
		t.supported, t.supportKnown = false, true
		t.workQuerySupported, t.workQueryKnown = false, true
		t.status = timelineUnsupported
		return
	}

	// Skip a guaranteed-unsupported WorkID call when we already know the server
	// is at API level 5-6 and a fallback manga edition was supplied.
	queryScope := scope
	degraded := false
	if scope.isWork() && t.workQueryKnown && !t.workQuerySupported {
		if fallbackMangaID > 0 {
			queryScope = timelineScopeManga(fallbackMangaID)
			t.activeScope = queryScope
			degraded = true
		} else {
			t.status = timelineUnsupported
			return
		}
	}

	t.status = timelineLoading
	seq := t.seq
	gen := a.gen
	needProbe := !t.supportKnown
	initWorkKnown := t.workQueryKnown
	initWorkSupported := t.workQuerySupported
	limit := t.limit
	reqCtx, cancel := context.WithCancel(a.sessionCtx)
	t.cancel = cancel
	loc := a.timelineLocation()

	a.later(func() func() {
		defer cancel()
		if needProbe {
			ok, err := src.ReadingTimelineSupported(reqCtx)
			if err != nil {
				if errors.Is(err, context.Canceled) || reqCtx.Err() != nil {
					return nil
				}
				if errors.Is(err, backend.ErrNotSupported) {
					return func() {
						if gen != a.gen || a.timeline != t || seq != t.seq {
							return
						}
						t.cancel = nil
						t.supported, t.supportKnown = false, true
						t.workQuerySupported, t.workQueryKnown = false, true
						t.status = timelineUnsupported
					}
				}
				return func() {
					if gen != a.gen || a.timeline != t || seq != t.seq {
						return
					}
					t.cancel = nil
					t.status = timelineFailed
					t.err = detailOf(err)
				}
			}
			if !ok {
				return func() {
					if gen != a.gen || a.timeline != t || seq != t.seq {
						return
					}
					t.cancel = nil
					t.supported, t.supportKnown = false, true
					t.workQuerySupported, t.workQueryKnown = false, true
					t.status = timelineUnsupported
				}
			}
		}

		q := backend.ReadingTimelineQuery{
			WorkID:  queryScope.WorkID,
			MangaID: queryScope.MangaID,
			Since:   r.Since,
			Until:   r.Until,
			Limit:   limit,
		}
		page, err := src.ReadingTimeline(reqCtx, q)
		supported := true
		workKnown := initWorkKnown
		workSupported := initWorkSupported
		effectiveScope := queryScope
		degradedNow := degraded

		if queryScope.isWork() {
			if errors.Is(err, backend.ErrNotSupported) {
				workKnown, workSupported = true, false
				if fallbackMangaID > 0 {
					effectiveScope = timelineScopeManga(fallbackMangaID)
					degradedNow = true
					q.WorkID, q.MangaID = 0, fallbackMangaID
					page, err = src.ReadingTimeline(reqCtx, q)
					if errors.Is(err, backend.ErrNotSupported) {
						supported = false
					}
				}
			} else if err == nil {
				workKnown, workSupported = true, true
			}
		} else if errors.Is(err, backend.ErrNotSupported) {
			supported = false
		}
		if err != nil && (errors.Is(err, context.Canceled) || reqCtx.Err() != nil) {
			return nil
		}

		return func() {
			if gen != a.gen || a.timeline != t || seq != t.seq {
				return
			}
			t.cancel = nil
			t.supported, t.supportKnown = supported, true
			t.workQuerySupported, t.workQueryKnown = workSupported, workKnown
			t.activeScope = effectiveScope
			t.degradedToManga = degradedNow
			if err != nil {
				if errors.Is(err, backend.ErrNotSupported) {
					t.status = timelineUnsupported
					t.err = nil
					return
				}
				t.status = timelineFailed
				t.err = detailOf(err)
				return
			}
			t.err = nil
			t.visits = timeline.MergeVisits(nil, page.Items)
			t.next = page.Next
			if page.Next != "" {
				t.seenCursors = map[string]struct{}{page.Next: {}}
			} else {
				t.seenCursors = nil
			}
			complete := r.unbounded() && t.next == ""
			t.rebuild(loc, complete)
			if len(t.visits) == 0 {
				t.status = timelineEmpty
			} else {
				t.status = timelineReady
			}
		}
	})
}

// loadMoreTimeline fetches the next cursor page using the active scope and
// original [Since, Until) bounds. When stale, it restarts from page 1 instead
// of continuing a stale cursor stream. Existing visits are preserved on failure
// so the caller can retry.
func (a *app) loadMoreTimeline() {
	t := a.timeline
	if t == nil {
		return
	}
	if t.stale {
		if t.requestedScope.valid() {
			a.loadTimeline(t.requestedScope, t.dateRange, t.fallbackMangaID)
		}
		return
	}
	if t.next == "" {
		return
	}
	if t.status != timelineReady && !(t.status == timelineFailed && len(t.visits) > 0) {
		return
	}
	src, ok := a.conn.(backend.ReadingTimeline)
	if !ok || a.sessionCtx == nil || !t.activeScope.valid() {
		return
	}

	t.cancelInFlight()
	t.status = timelineLoadingMore
	t.err = nil
	seq := t.seq
	gen := a.gen
	cursor := t.next
	q := backend.ReadingTimelineQuery{
		WorkID:  t.activeScope.WorkID,
		MangaID: t.activeScope.MangaID,
		Since:   t.dateRange.Since,
		Until:   t.dateRange.Until,
		Cursor:  cursor,
		Limit:   t.limit,
	}
	r := t.dateRange
	reqCtx, cancel := context.WithCancel(a.sessionCtx)
	t.cancel = cancel
	loc := a.timelineLocation()

	a.later(func() func() {
		defer cancel()
		page, err := src.ReadingTimeline(reqCtx, q)
		if err != nil && (errors.Is(err, context.Canceled) || reqCtx.Err() != nil) {
			return nil
		}
		return func() {
			if gen != a.gen || a.timeline != t || seq != t.seq {
				return
			}
			t.cancel = nil
			if err != nil {
				if errors.Is(err, backend.ErrNotSupported) {
					t.status = timelineUnsupported
					t.err = nil
					return
				}
				t.status = timelineFailed
				t.err = detailOf(err)
				t.rebuild(loc, false)
				return
			}
			t.err = nil
			t.visits = timeline.MergeVisits(t.visits, page.Items)
			next := page.Next
			if next != "" {
				_, seen := t.seenCursors[next]
				if next == cursor || seen {
					// A repeated cursor would page forever, but it is not exhaustion:
					// older records may never have been fetched. Stop paging, keep the
					// aggregate incomplete, and report a failure so a retry reloads
					// from the first page.
					t.next = ""
					t.status = timelineFailed
					t.err = detailOf(backend.ErrIncomplete)
					t.rebuild(loc, false)
					return
				}
				if t.seenCursors == nil {
					t.seenCursors = map[string]struct{}{}
				}
				t.seenCursors[next] = struct{}{}
			}
			t.next = next
			complete := r.unbounded() && t.next == ""
			t.rebuild(loc, complete)
			if len(t.visits) == 0 {
				t.status = timelineEmpty
			} else {
				t.status = timelineReady
			}
		}
	})
}

// setTimelineRange updates the [Since, Until) filter and reloads from the first page.
func (a *app) setTimelineRange(r timelineRange) {
	t := a.readingTimeline()
	t.dateRange = r
	if t.requestedScope.valid() {
		a.loadTimeline(t.requestedScope, r, t.fallbackMangaID)
	}
}

// retryTimeline retries a failed page fetch in place when earlier pages are
// already loaded and fresh, or reloads from page 1 otherwise (including when stale).
func (a *app) retryTimeline() {
	t := a.timeline
	if t == nil {
		return
	}
	if !t.stale && t.status == timelineFailed && t.next != "" && len(t.visits) > 0 {
		a.loadMoreTimeline()
		return
	}
	if t.requestedScope.valid() {
		a.loadTimeline(t.requestedScope, t.dateRange, t.fallbackMangaID)
	}
}

// cancelTimeline aborts any in-flight request without leaving the coordinator
// stuck in a loading state.
func (a *app) cancelTimeline() {
	t := a.timeline
	if t == nil {
		return
	}
	wasLoading := t.status == timelineLoading || t.status == timelineLoadingMore
	t.cancelInFlight()
	if wasLoading {
		if len(t.visits) > 0 {
			t.status = timelineReady
		} else {
			t.status = timelineUnloaded
		}
	}
}

// markTimelineStale is called from applyChanges when manga or chapter state changes.
// An in-flight request may predate the change, so cancel it and revert to a non-loading state.
func (a *app) markTimelineStale() {
	t := a.timeline
	if t == nil {
		return
	}
	t.stale = true
	if t.status == timelineLoading || t.status == timelineLoadingMore {
		t.cancelInFlight()
		if len(t.visits) > 0 {
			t.status = timelineReady
		} else {
			t.status = timelineUnloaded
		}
	}
}

// refreshTimelineIfStale reloads the current scope when invalidated by server changes.
func (a *app) refreshTimelineIfStale() {
	t := a.timeline
	if t == nil || !t.stale || t.status == timelineLoading || t.status == timelineLoadingMore {
		return
	}
	if t.requestedScope.valid() {
		a.loadTimeline(t.requestedScope, t.dateRange, t.fallbackMangaID)
	}
}

// openTimelineVisit opens the exact original edition and optional recorded page
// for a timeline visit without mutating chapter lastPage. When jumping back to
// an earlier chapter, it reuses #394's rewind look-back protection so the saved
// reading place is preserved.
func (a *app) openTimelineVisit(target timeline.Target, from string, done func()) {
	a.openTimelineVisitWith(target, from, nil, func(bool) {
		if done != nil {
			done()
		}
	})
}

// openTimelineVisitWith also shows the reader at once with lead, if there is one. done learns whether the work was loaded.
func (a *app) openTimelineVisitWith(target timeline.Target, from string, lead *readerLead, done func(loaded bool)) {
	var opening *reader
	finish := func() {
		done(opening == nil || !opening.d.loading)
	}
	failed := func() {
		a.failOpening(opening)
		finish()
	}
	if target.MangaID <= 0 || target.ChapterID <= 0 || a.conn == nil {
		finish()
		return
	}

	// If the reader is already open, either jump in place (when target belongs to
	// this manga or work) or leave the current reader cleanly before opening another manga.
	if r := a.reader; r != nil && a.screen == screenReader && r.d != nil {
		sp := rewind.Spot{Manga: target.MangaID, Chapter: target.ChapterID, Page: target.Page}
		if to, ok := r.rewindStep(sp); ok {
			sp.Name = to.chapter().name
			if r.here().id == to.id {
				if target.HasPage && target.Page >= 0 {
					if slices.ContainsFunc(r.pages, func(p page) bool { return r.stepOf(p).id == to.id && p.num == target.Page }) {
						r.landingOnly = true
						r.openedPage, r.openedHalf = target.Page, 0
						r.turned = false
						r.tracked = spot{num: -1}
						var none *rewind.Spot
						a.goSpot(sp, &none)
					}
				}
				finish()
				return
			}
			// Hold the look-back apart until chapter replacement succeeds, so a
			// failed load never leaves a stale entry in rewindStore and reading on
			// in this chapter meanwhile is not taken for looking back.
			r.rewindPending = nil
			if r.rewind == nil && r.ahead(to, r.here()) {
				at := rewind.Spot{Manga: to.d.m.id, Chapter: to.id, Name: to.chapter().name}
				if target.HasPage && target.Page >= 0 {
					at.Page = target.Page
				}
				r.rewindPending = &rewind.Entry{Origin: r.rewindSpot(), At: at}
			}
			if target.HasPage && target.Page >= 0 {
				// Carry the read-only landing through the replacement: the chapter
				// change clears landingOnly, and a later chapter gets no look-back
				// to keep its saved place.
				landing := sp
				r.landing = &landing
				a.goSpot(sp, &r.continuing)
			} else {
				a.pickChapter(to)
			}
			finish()
			return
		}
		if a.libraryWriting {
			a.say(a.messages().UpdatesBusy())
			finish()
			return
		}
		a.leaveReader()
	}

	m := a.strayFrom(a.mangaRef(target.MangaID, "", ""), target.SourceID)
	gen := a.gen
	var begun func(d *detail)
	if lead != nil {
		begun = func(d *detail) { opening = a.enterWithLead(d, lead) }
	}
	a.detailForReadingWith(m, target.ChapterID, from, begun, failed, func(d *detail) {
		if gen != a.gen {
			failed()
			return
		}
		idx := d.indexOf(target.ChapterID)
		if idx < 0 {
			failed()
			return
		}
		st := readerStart{
			alone:          true,
			landingPage:    target.Page,
			hasLandingPage: target.HasPage && target.Page >= 0,
			opening:        opening,
		}
		if _, exists := a.rewindStore().Get(a.rewindKey(), d.m.id); !exists {
			st.lookBack = timelineLookBackOrigin(d, d, idx, target.Page, target.HasPage)
			// The fresh detail holds only this edition; the saved place may be in a
			// sibling edition whose chapters load after the reader opens.
			st.lookBackLater = st.lookBack == nil
		}
		a.openReaderAt(d, idx, from, st)
		finish()
	})
}

// timelineLookBackOrigin builds a #394 look-back entry when jumping to a chapter
// earlier than the most recently read or furthest progressed chapter across the
// target edition d and the other loaded editions of home's work.
func timelineLookBackOrigin(d, home *detail, targetIdx, targetPage int, hasPage bool) *rewind.Entry {
	if d == nil || targetIdx < 0 || targetIdx >= len(d.chapters) {
		return nil
	}
	atCh := d.chapters[targetIdx]
	bestManga := 0
	var bestCh chapter
	consider := func(mangaID int, c chapter, requireLater bool) {
		if !c.inProgress() && !c.read && c.lastReadAt <= 0 {
			return
		}
		if requireLater {
			switch {
			case c.number >= 0 && atCh.number >= 0:
				if c.number <= atCh.number {
					return
				}
			case c.lastReadAt > 0:
				if c.lastReadAt <= atCh.lastReadAt {
					return
				}
			default:
				return
			}
		}
		if bestManga == 0 || c.lastReadAt > bestCh.lastReadAt {
			bestManga = mangaID
			bestCh = c
		}
	}
	for i := len(d.chapters) - 1; i > targetIdx; i-- {
		consider(d.m.id, d.chapters[i], false)
	}
	for _, sib := range timelineSiblings(d, home) {
		for i := len(sib.chapters) - 1; i >= 0; i-- {
			consider(sib.m.id, sib.chapters[i], true)
		}
	}
	if bestManga == 0 {
		return nil
	}
	origPage := bestCh.lastPage
	if origPage < 0 {
		origPage = 0
	}
	atPage := 0
	if hasPage && targetPage >= 0 {
		atPage = targetPage
	}
	return &rewind.Entry{
		Origin: rewind.Spot{Manga: bestManga, Chapter: bestCh.id, Page: origPage, Name: bestCh.name},
		At:     rewind.Spot{Manga: d.m.id, Chapter: atCh.id, Page: atPage, Name: atCh.name},
	}
}

// timelineSiblings lists the loaded editions of home's work other than d, in
// manga ID order so the chosen origin does not depend on map iteration.
func timelineSiblings(d, home *detail) []*detail {
	if home == nil {
		return nil
	}
	var out []*detail
	if home != d && home.m != nil {
		out = append(out, home)
	}
	if home.work != nil {
		for _, sib := range home.work.others {
			if sib != nil && sib != d && sib.m != nil {
				out = append(out, sib)
			}
		}
	}
	slices.SortFunc(out, func(x, y *detail) int { return cmp.Compare(x.m.id, y.m.id) })
	return out
}

// settleTimelineLookBack finishes a timeline jump that opened before its work's
// sibling editions were known: once their chapter lists settle, it installs the
// look-back to a saved place found there. It gives up as soon as the reader has
// moved on from the landing, since the user is then reading rather than looking.
func (a *app) settleTimelineLookBack() {
	r := a.reader
	if r == nil || r.lookBackAt == nil || len(r.pages) == 0 {
		return
	}
	at, h, here := *r.lookBackAt, r.home, r.here()
	if r.rewind != nil || r.turned || here.d.m.id != at.Manga || here.id != at.Chapter || h == nil || h.work == nil {
		r.lookBackAt = nil
		return
	}
	switch h.work.sources() {
	case sourcesPending:
		return
	case sourcesOne, sourcesUnknown:
		r.lookBackAt = nil
		return
	}
	for _, id := range h.work.work.MangaIDs {
		md := h.member(id)
		if md == here.d {
			continue
		}
		// A failed member counts as settled, so one broken source cannot hold the look-back forever.
		if md == nil || md.refreshing || !md.fresh && md.err == nil {
			return
		}
	}
	r.lookBackAt = nil
	e := timelineLookBackOrigin(here.d, h, here.d.indexOf(here.id), r.pages[r.index].num, true)
	if e == nil {
		return
	}
	r.rewind = e
	a.saveRewind()
	a.note(resumeStarted)
}
