package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// The unified chapter view needs chapters from every source entry in the work. Use the open detail for its own chapters,
// and keep chapter-only detail instances for other members in workDetail.others. They share the normal fetch, snapshot, progress, and bookmark paths.
// Apply confirmed progress to all open detail instances (liveDetails), but keep a member's chapter list stable while its reader is active.

// memberLoads caps concurrent member fetches so large groups cannot launch every request at once.
const memberLoads = 3

// multi reports a grouped work with multiple members, which defaults to the unified chapter view.
func (w *workDetail) multi() bool {
	return w != nil && w.work.ID != 0 && len(w.work.MangaIDs) > 1
}

// sourcesState distinguishes known source membership from a pending or failed lookup.
type sourcesState uint8

const (
	sourcesOne     sourcesState = iota // One source: grouping is unsupported, the entry is ungrouped, or its group has only one member.
	sourcesMany                        // Known to have multiple sources.
	sourcesPending                     // Looking up work membership.
	sourcesUnknown                     // Work membership could not be determined.
)

func (w *workDetail) sources() sourcesState {
	switch {
	case w == nil || !w.loading && w.loadErr == nil && w.checked && !w.multi():
		return sourcesOne
	case w.loading || !w.checked && w.loadErr == nil:
		return sourcesPending
	case w.loadErr != nil:
		return sourcesUnknown
	}
	return sourcesMany
}

// member returns the detail holding the requested member's chapters: d itself for its own entry, otherwise the corresponding cached instance in others, if any.
func (d *detail) member(id int) *detail {
	if d.m != nil && d.m.id == id {
		return d
	}
	if d.work == nil {
		return nil
	}
	return d.work.others[id]
}

// workHomes returns the active hosting details: the detail page, the reader's home, and any home waiting for cross-source resume planning.
// A reader opened directly from Home, History, or Updates gets its own home in openChapterAlone and loads other members the same way.
// That detached home is discarded when the reader closes.
func (a *app) workHomes() []*detail {
	var hs []*detail
	if a.detail != nil {
		hs = append(hs, a.detail)
	}
	if r := a.reader; r != nil && r.home != nil && r.home != a.detail {
		hs = append(hs, r.home)
	}
	if rs := a.resuming; rs != nil && !slices.Contains(hs, rs.home) {
		hs = append(hs, rs.home)
	}
	return hs
}

// hosts reports whether this detail is an active home responsible for loading its work members.
func (a *app) hosts(d *detail) bool { return d != nil && slices.Contains(a.workHomes(), d) }

// shows reports whether d is an active home or a member of one of their unified views.
func (a *app) shows(d *detail) bool {
	if d == nil {
		return false
	}
	return slices.ContainsFunc(a.workHomes(), func(h *detail) bool { return h == d || d.m != nil && h.member(d.m.id) == d })
}

// liveDetails returns unique detail instances from the detail page, unified member views, and reader.
// Confirmed progress, bookmark, and download updates need to reach every applicable instance.
func (a *app) liveDetails() []*detail {
	var ds []*detail
	add := func(d *detail) {
		if d != nil && !slices.Contains(ds, d) {
			ds = append(ds, d)
		}
	}
	for _, h := range a.workHomes() {
		add(h)
		if h.work != nil {
			for _, id := range h.work.work.MangaIDs {
				add(h.work.others[id])
			}
		}
	}
	add(a.readerDetail())
	return ds
}

// loadMembers queues other members whose details have not loaded, including previous failures, but does not duplicate active or queued fetches.
// Discard removed member details and their queue entries when grouping changes.
func (a *app) loadMembers(d *detail) {
	w := d.work
	if !w.multi() || !a.hosts(d) {
		return
	}
	for id := range w.others {
		if !slices.Contains(w.work.MangaIDs, id) {
			delete(w.others, id)
		}
	}
	w.pending = slices.DeleteFunc(w.pending, func(id int) bool { return w.others[id] == nil })
	for _, id := range w.work.MangaIDs {
		if id == d.m.id {
			continue
		}
		md := w.others[id]
		if md == nil {
			md = &detail{m: a.workManga(memberSummary(w, id)), loading: true}
			if w.others == nil {
				w.others = map[int]*detail{}
			}
			w.others[id] = md
			a.showDetailSnap(md)
		}
		if md.refreshing || slices.Contains(w.pending, id) || !md.loading {
			continue
		}
		w.pending = append(w.pending, id)
	}
	a.pumpMembers(d)
}

// reloadMembers refreshes the detail page's other members even if they already have chapters.
func (a *app) reloadMembers(d *detail) {
	w := d.work
	if !w.multi() {
		return
	}
	for _, id := range w.work.MangaIDs {
		md := w.others[id]
		switch {
		case md == nil || slices.Contains(w.pending, id):
		case md.refreshing:
			md.again = true
		default:
			w.pending = append(w.pending, id)
		}
	}
	a.loadMembers(d)
}

// membersChanged queues affected loaded members again after a server event, under the same concurrency limit.
// An in-flight response may predate the event, so request another fetch after it finishes. loadMembers handles the rest.
func (a *app) membersChanged(d *detail, changed func(id int) bool) {
	w := d.work
	if !w.multi() || !a.hosts(d) {
		return
	}
	for _, id := range w.work.MangaIDs {
		md := w.others[id]
		switch {
		case md == nil || md.loading || !changed(id) || slices.Contains(w.pending, id):
		case md.refreshing:
			md.again = true
		default:
			w.pending = append(w.pending, id)
		}
	}
	a.pumpMembers(d)
}

// pumpMembers starts queued requests within the concurrency cap; loadDetail releases each finished slot through memberLoaded.
func (a *app) pumpMembers(d *detail) {
	w := d.work
	if w == nil || !a.hosts(d) {
		return
	}
	busy := 0
	for _, md := range w.others {
		if md.refreshing {
			busy++
		}
	}
	for busy < memberLoads && len(w.pending) > 0 {
		md := w.others[w.pending[0]]
		w.pending = w.pending[1:]
		if md == nil || md.refreshing {
			continue
		}
		a.loadDetail(md, false)
		busy++
	}
}

// memberLoaded frees capacity for the next member on both success and failure.
func (a *app) memberLoaded(md *detail) {
	for _, h := range a.workHomes() {
		if h != md && h.member(md.m.id) == md {
			a.pumpMembers(h)
		}
	}
	// When a member finishes loading, let the reader build a path if needed and reconsider prefetching against the new unified view.
	// After reloading the chapter list, also revisit a cross-chapter decision waiting at the end of the current chapter (settleCross).
	if r := a.reader; r != nil && len(r.pages) > 0 &&
		(r.home != nil && r.home.member(md.m.id) == md || slices.ContainsFunc(r.path, func(s step) bool { return s.d == md })) {
		a.readerSettled()
	}
	a.resumeCheck()
	a.settleTimelineLookBack()
}

// memberSummary returns a member's summary from the membership lookup, or just its ID if no summary was returned.
func memberSummary(w *workDetail, id int) backend.Manga {
	if i := slices.IndexFunc(w.members, func(m backend.Manga) bool { return m.ID == id }); i >= 0 {
		return w.members[i]
	}
	return backend.Manga{ID: id}
}

// membersPending counts missing members still awaiting chapters. A failed load for the open detail is shown by its summary, so it counts as neither a failed member nor a pending one here.
func (d *detail) membersPending(missing, failed []int) int {
	n := len(missing) - len(failed)
	if d.loading && d.err != nil && !d.refreshing {
		n--
	}
	return n
}

// membersMissing separates all members without loaded chapters from the subset whose load failed.
func (d *detail) membersMissing() (missing, failed []int) {
	w := d.work
	if !w.multi() {
		return nil, nil
	}
	for _, id := range w.work.MangaIDs {
		md := d.member(id)
		switch {
		case md == nil:
			missing = append(missing, id)
		case md.loading:
			missing = append(missing, id)
			// A failure for the open detail is shown in its summary, not counted among the other members' failures.
			if md != d && md.err != nil && !md.refreshing {
				failed = append(failed, id)
			}
		}
	}
	return missing, failed
}
