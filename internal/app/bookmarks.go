package app

import (
	"errors"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type chapterBookmarkState struct {
	pending    bool
	bookmarked bool
	revision   uint64
}

type pageBookmarkState struct {
	pending  bool
	pages    []int
	revision uint64
}

// Capture the revision when a detail fetch starts and replay only bookmarks saved after it, so an older response cannot overwrite newer confirmations.
type bookmarkState struct {
	gen      int
	revision uint64
	chapters map[int]chapterBookmarkState
	pages    map[int]pageBookmarkState // Keyed by chapter ID.
	// pagesDistrusted records the last failed write per title.
	// A fetch that started before that revision may contain the pre-write list, so its page bookmarks cannot be trusted.
	pagesDistrusted map[int]uint64
	// Meta notifications carry no chapter IDs. Also fence reads for titles
	// outside liveDetails, including transient gallery removal reads.
	metaRevision uint64
	// allPagesDistrusted applies the same fence to every title after a backup restore finishes.
	allPagesDistrusted uint64
	// restoreUnknown means the server may be running a restore the app cannot follow (see blockPageMarkEdits).
	restoreUnknown bool
	// pagesIdle holds callbacks waiting for already-issued page-bookmark writes to settle (see afterPageWrites).
	pagesIdle []func()
	// A metadata notification may precede the acknowledgement of our own write.
	waitingForPageWrites bool
}

func (a *app) bookmarkSnapshot() uint64 {
	if a.bookmarks.gen != a.gen || a.bookmarks.chapters == nil {
		a.bookmarks = bookmarkState{gen: a.gen, chapters: map[int]chapterBookmarkState{}, pages: map[int]pageBookmarkState{}, pagesDistrusted: map[int]uint64{}}
	}
	return a.bookmarks.revision
}

func (b *bookmarkState) pagesInvalidatedSince(id int, since uint64) bool {
	return max(b.pagesDistrusted[id], b.metaRevision, b.allPagesDistrusted) > since
}

func (a *app) restoreBookmarks(d *detail, since uint64) {
	a.bookmarkSnapshot()
	for i := range d.chapters {
		ch := &d.chapters[i]
		if saved := a.bookmarks.chapters[ch.id]; saved.revision > since {
			ch.bookmarked = saved.bookmarked
		}
		if saved := a.bookmarks.pages[ch.id]; saved.revision > since {
			ch.pageMarks = slices.Clone(saved.pages)
		}
	}
	if d.m != nil && a.bookmarks.pagesInvalidatedSince(d.m.id, since) {
		d.pageMarksStale = true
	}
}

func (d *detail) allBookmarked(idx []int) bool {
	if len(idx) == 0 {
		return false
	}
	for _, i := range idx {
		if i < 0 || i >= len(d.chapters) || !d.chapters[i].bookmarked {
			return false
		}
	}
	return true
}

func (a *app) bookmarksPending(d *detail, idx []int) bool {
	return a.bookmarkIDsPending(d.chapterIDs(idx))
}

func (a *app) bookmarkIDsPending(ids []int) bool {
	a.bookmarkSnapshot()
	return slices.ContainsFunc(ids, func(id int) bool { return a.bookmarks.chapters[id].pending })
}

// chapterIDs maps valid list indices to chapter IDs. Ignore out-of-range indices because the snapshot can contain fewer chapters than the UI expected.
func (d *detail) chapterIDs(idx []int) []int {
	ids := make([]int, 0, len(idx))
	for _, i := range idx {
		if i >= 0 && i < len(d.chapters) {
			ids = append(ids, d.chapters[i].id)
		}
	}
	return ids
}

func (a *app) bookmarkNotice(d *detail, msg catalogError) {
	sameManga := func(other *detail) bool {
		return other != nil && (other == d || other.m != nil && d.m != nil && other.m.id == d.m.id)
	}
	// If the reader for this title is open, report the notice only there rather than leaving a duplicate below after it closes.
	if r := a.reader; r != nil && sameManga(r.d) {
		r.bookmarkError = msg
		if msg != nil {
			r.barSince = a.now // Show the bar for the error without pinning it; the next page turn clears the message.
		}
	} else if msg != nil {
		a.fail(msg.text(a.messages()))
	}
}

func (a *app) syncBookmarks(origin *detail, since uint64) {
	ds := a.liveDetails()
	if origin != nil && !slices.Contains(ds, origin) {
		ds = append(ds, origin)
	}
	for _, d := range ds {
		a.restoreBookmarks(d, since)
	}
}

// setBookmarks updates chapter flags only. Reading progress and page bookmarks are written separately.
func (a *app) setBookmarks(d *detail, idx []int, bookmarked bool) {
	var locs []chapterLoc
	for _, i := range idx {
		if i >= 0 && i < len(d.chapters) {
			locs = append(locs, chapterLoc{d, i})
		}
	}
	a.setChapterBookmarks(d, locs, bookmarked)
}

// setChapterBookmarks changes bookmarks on selected chapters, which can belong to different sources in the unified list. Show notices on d.
func (a *app) setChapterBookmarks(d *detail, locs []chapterLoc, bookmarked bool) {
	for _, l := range locs {
		if l.d.m != nil && a.migrationOwns(l.d.m.id) {
			a.bookmarkNotice(d, locales.Messages.DetailBookmarkMigrationBusy)
			return
		}
	}
	ids := []int{}
	for _, l := range locs {
		if ch := l.ch(); ch.bookmarked != bookmarked && !slices.Contains(ids, ch.id) {
			ids = append(ids, ch.id)
		}
	}
	if a.bookmarkIDsPending(ids) || len(ids) == 0 {
		return
	}
	for _, id := range ids {
		state := a.bookmarks.chapters[id]
		state.pending = true
		a.bookmarks.chapters[id] = state
	}
	a.bookmarkNotice(d, nil)
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		err := s.SetBookmarks(ctx, ids, bookmarked)
		if errors.Is(err, backend.ErrBookmarkUnconfirmed) {
			err = catalogError(locales.Messages.DetailBookmarkConfirmAllFailed)
		}
		return func() {
			since := a.bookmarks.revision
			for _, id := range ids {
				state := a.bookmarks.chapters[id]
				state.pending = false
				if err == nil {
					a.bookmarks.revision++
					state.bookmarked, state.revision = bookmarked, a.bookmarks.revision
				}
				a.bookmarks.chapters[id] = state
			}
			if err != nil {
				a.bookmarkNotice(d, func(m locales.Messages) string {
					return m.DetailBookmarkChapterSaveFailed(strings.TrimSpace(errorDetail(m, err)))
				})
				return
			}
			a.syncBookmarks(d, since)
		}
	})
}

func (a *app) togglePageBookmark(d *detail, id, page int) {
	ch := d.indexOf(id)
	if ch < 0 || page < 0 {
		return
	}
	// A page-bookmark write replaces the entire list. Editing a snapshot or fallback list could drop bookmarks added elsewhere.
	if !a.pageMarksWritable(d) {
		a.bookmarkNotice(d, a.untrustedPageMarksError(d))
		// Do not refresh solely because a restore is running: that result may precede the restore's writes. Refresh live details when the restore finishes.
		if !d.pageMarksTrusted() {
			a.syncPageBookmarks(d)
		}
		return
	}
	a.bookmarkSnapshot()
	state := a.bookmarks.pages[id]
	if state.pending {
		return
	}
	pages := slices.Clone(d.chapters[ch].pageMarks)
	added := false
	if i := slices.Index(pages, page); i >= 0 {
		pages = slices.Delete(pages, i, i+1)
	} else {
		added = true
		pages = append(pages, page)
		slices.Sort(pages)
	}
	state.pending = true
	a.bookmarks.pages[id] = state
	a.bookmarkNotice(d, nil)
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		err := s.SetPageBookmarks(ctx, id, pages)
		return func() {
			state := a.bookmarks.pages[id]
			state.pending = false
			since := a.bookmarks.revision
			if err == nil {
				a.bookmarks.revision++
				state.pages, state.revision = pages, a.bookmarks.revision
			}
			a.bookmarks.pages[id] = state
			defer a.pageWritesSettled()
			if err != nil {
				a.distrustPageMarks(d, errors.Is(err, backend.ErrAccountUnknown))
				a.bookmarkNotice(d, func(m locales.Messages) string { return pageBookmarkError(m, err) })
				return
			}
			a.syncBookmarks(d, since)
			a.markBookmarkGalleryStale()
			if added {
				a.ensureBookmarkOriginalSaved(d, id, page)
			} else if d.m != nil {
				a.deleteBookmarkMediaForPages(d.m.id, id, page)
			}
		}
	})
}

func (b *bookmarkState) pageWritesPending() bool {
	for _, st := range b.pages {
		if st.pending {
			return true
		}
	}
	return false
}

// afterPageWrites runs fn when issued page-bookmark writes have settled, or immediately if none are pending.
// A backup restore waits for these writes because a full-list replacement arriving after import could erase restored bookmarks.
func (a *app) afterPageWrites(fn func()) {
	a.bookmarkSnapshot()
	if a.bookmarks.pageWritesPending() {
		a.bookmarks.pagesIdle = append(a.bookmarks.pagesIdle, fn)
		return
	}
	fn()
}

// pageWritesSettled runs the waiting callbacks only when the last pending page-bookmark write returns.
func (a *app) pageWritesSettled() {
	if a.bookmarks.pageWritesPending() {
		return
	}
	idle := a.bookmarks.pagesIdle
	a.bookmarks.pagesIdle = nil
	for _, fn := range idle {
		fn()
	}
}

func pageBookmarkError(m locales.Messages, err error) string {
	switch {
	case errors.Is(err, backend.ErrAccountUnknown):
		return m.DetailBookmarkAccountUnavailable()
	case errors.Is(err, backend.ErrBookmarkUnconfirmed):
		return m.DetailBookmarkConfirmPageFailed()
	}
	return m.DetailBookmarkPageSaveFailed(strings.TrimSpace(errorDetail(m, err)))
}

// distrustPageMarks marks all open details for the same manga stale after a failed or unconfirmed write and requests a fresh list for the originating detail.
// Even an error can follow a committed write; replacing the full list from a stale copy could overwrite it.
// Treat older in-flight responses as stale too (see restoreBookmarks), then refetch when they finish.
func (a *app) distrustPageMarks(origin *detail, accountUnknown bool) {
	if origin.m != nil {
		a.bookmarkSnapshot()
		a.bookmarks.revision++
		a.bookmarks.pagesDistrusted[origin.m.id] = a.bookmarks.revision
	}
	for _, d := range append(a.liveDetails(), origin) {
		if d != origin && (d.m == nil || origin.m == nil || d.m.id != origin.m.id) {
			continue
		}
		d.pageMarksStale = true
		d.pageMarksUnknown = d.pageMarksUnknown || accountUnknown
	}
	a.syncPageBookmarks(origin)
}

// distrustAllPageMarks invalidates and refreshes all live detail lists, including the reader's, after a restore.
// The restore may have changed server bookmarks, and applyChanges normally defers those updates while reading.
// A stale replacement would erase restored bookmarks. Do not trust responses from requests issued before the restore finished.
func (a *app) distrustAllPageMarks() {
	a.bookmarkSnapshot()
	a.bookmarks.revision++
	a.bookmarks.allPagesDistrusted = a.bookmarks.revision
	a.refetchLivePageMarks()
	a.markBookmarkGalleryStale()
}

// blockPageMarkEdits stops page-bookmark edits for the rest of the session. The app cannot tell when a restore whose
// start was not confirmed ends, and a list read while it runs may lack bookmarks it has yet to import.
func (a *app) blockPageMarkEdits() {
	a.distrustAllPageMarks()
	a.bookmarks.restoreUnknown = true
}

// restoreMayWrite reports whether a restore could be changing page bookmarks on the server.
func (a *app) restoreMayWrite() bool {
	a.bookmarkSnapshot()
	return a.restoreRunning() || a.bookmarks.restoreUnknown
}

// restoredSince reports whether a restore has finished since the marker captured by restoreMark.
func (a *app) restoredSince(mark uint64) bool {
	a.bookmarkSnapshot()
	return a.bookmarks.allPagesDistrusted != mark
}

func (a *app) restoreMark() uint64 {
	a.bookmarkSnapshot()
	return a.bookmarks.allPagesDistrusted
}

func (a *app) invalidatePageMarks() {
	a.bookmarkSnapshot()
	a.bookmarks.revision++
	a.bookmarks.metaRevision = a.bookmarks.revision
	for _, d := range a.liveDetails() {
		d.pageMarksStale = true
	}
}

func (a *app) pageMetaChanged() {
	a.invalidatePageMarks()
	if a.bookmarks.waitingForPageWrites || !a.bookmarks.pageWritesPending() {
		return
	}
	// A read started before acknowledgement could replay our confirmation
	// over a later remote edit. Fence such reads again when writes settle.
	a.bookmarks.waitingForPageWrites = true
	a.afterPageWrites(func() {
		a.bookmarks.waitingForPageWrites = false
		a.invalidatePageMarks()
		if !a.changes.readerMeta {
			a.refreshStalePageMarks()
		}
	})
}

func (a *app) refreshStalePageMarks() {
	if a.conn == nil || a.bookmarks.waitingForPageWrites || a.restoreMayWrite() {
		return
	}
	for _, h := range a.workHomes() {
		if h.pageMarksStale {
			a.syncPageBookmarks(h)
		}
		// Use the member queue's concurrency cap. An older in-flight read will
		// repeat itself when it sees the invalidation revision.
		a.membersChanged(h, func(id int) bool {
			d := h.member(id)
			return d != nil && d.pageMarksStale && !d.refreshing
		})
	}
	if d := a.readerDetail(); d != nil && d.pageMarksStale && !a.shows(d) {
		a.syncPageBookmarks(d)
	}
}

// refetchLivePageMarks marks all live details stale and requests fresh lists.
func (a *app) refetchLivePageMarks() {
	for _, d := range a.liveDetails() {
		d.pageMarksStale = true
		a.syncPageBookmarks(d)
	}
}

// pageMarksWritable requires a trusted list and no possibly active restore, which could write server bookmarks at any time.
// Block full-list edits during the restore, then let distrustAllPageMarks refresh live details afterward.
func (a *app) pageMarksWritable(d *detail) bool {
	return d.pageMarksTrusted() && !a.bookmarks.waitingForPageWrites && !a.restoreMayWrite()
}

// untrustedPageMarksError returns a deferred error explaining why the list is not writable.
func (a *app) untrustedPageMarksError(d *detail) catalogError {
	if a.bookmarks.restoreUnknown {
		return locales.Messages.DetailBookmarkRestoreUnknown
	}
	if d.pageMarksUnknown {
		return locales.Messages.DetailBookmarkAccountUnavailable
	}
	return locales.Messages.DetailBookmarkSyncing
}

// untrustedPageMarks explains why the list is not writable.
func (a *app) untrustedPageMarks(m locales.Messages, d *detail) string {
	return a.untrustedPageMarksError(d).text(m)
}

func pageBookmarkBarButton(key, label string, icon *ui.SVG, size float32, on, disabled bool) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
		style.Width(barBtn), style.Height(barBtn), style.Radius(barBtn/2),
		style.Align(style.Center), style.Justify(style.Center),
	)
	if on {
		b.Style(style.Background(navSelected(t)))
	} else {
		b.Style(style.Hover(style.Background(rowHover)))
	}
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.Children(func() {
		barGlyph(icon, size, iconAnimOpts{Hovered: hovered.Get, Active: func() bool { return on }, Disabled: disabled})
	})
	return b
}

// pageBookmark describes a page's current bookmark presentation for the reader bar and page menu.
type pageBookmark struct {
	d               *detail
	id              int
	label           string
	icon            *ui.SVG
	marked, pending bool
}

func (a *app) pageBookmarkState(m locales.Messages, r *reader, p page) pageBookmark {
	s := r.stepOf(p)
	b := pageBookmark{d: s.d, id: s.id, label: m.DetailAddPageBookmark(), icon: iconBookmarkOutline}
	a.bookmarkSnapshot()
	b.marked = slices.Contains(s.chapter().pageMarks, p.num)
	if b.marked {
		b.label, b.icon = m.DetailRemovePageBookmark(), iconBookmark
	}
	// Keep showing the last known mark when the list is untrusted, but replace the add/remove label with the reason writes are blocked.
	if !a.pageMarksWritable(s.d) {
		b.label = a.untrustedPageMarks(m, s.d)
	}
	if b.pending = a.bookmarks.pages[s.id].pending; b.pending {
		b.label = m.DetailBookmarkSavingPage()
	}
	return b
}

func (a *app) pageBookmarkButton(r *reader, p page) {
	c := ui.Current()
	b := a.pageBookmarkState(locales.In(c.Locale()), r, p)
	pageBookmarkBarButton("page-bookmark", b.label, b.icon, 20, b.marked, b.pending).Checked(b.marked).Disabled(b.pending).
		OnClick(act(func() { a.togglePageBookmark(b.d, b.id, p.num) }))
}
