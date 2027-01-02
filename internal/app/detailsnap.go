package app

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/localsnap"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// Snapshots show the last known details for library entries while a fresh response is in flight.
// Store snapshots only for library entries. Persist the client detail model so it includes progress and bookmarks from local edits.
// This immediately restores the reading position and read chapters and gives Continue Reading a starting point.
const (
	detailSnapDir = "detail"
	// Cap the total compressed size. As a rough guide, a 100-chapter title takes about 28 KB before compression.
	// After a fresh library load, remove entries that left the library; if over the limit, evict the least recently accessed snapshots.
	detailSnapLimit = 64 << 20
	// Bump the format when detailSnap fields change.
	detailSnapFormat = "5"
)

type detailSnap struct {
	RealURL  string              `json:"realUrl,omitempty"`
	Author   string              `json:"author,omitempty"`
	Status   backend.MangaStatus `json:"status,omitempty"`
	Source   string              `json:"source,omitempty"`
	SourceID string              `json:"sourceId,omitempty"`
	Managed  bool                `json:"managed,omitempty"`
	Desc     string              `json:"desc,omitempty"`
	Genres   []string            `json:"genres,omitempty"`
	LastRead int                 `json:"lastRead,omitempty"`
	Chapters []chapterSnap       `json:"chapters"`
}

type chapterSnap struct {
	ID         int     `json:"id"`
	Order      int     `json:"order"`
	Name       string  `json:"name"`
	Number     float64 `json:"number,omitempty"`
	Scanlator  string  `json:"scanlator,omitempty"`
	Uploaded   int64   `json:"uploaded,omitempty"`
	Pages      int     `json:"pages,omitempty"`
	LastPage   int     `json:"lastPage,omitempty"`
	Read       bool    `json:"read,omitempty"`
	Downloaded bool    `json:"downloaded,omitempty"`
	Bookmarked bool    `json:"bookmarked,omitempty"`
	PageMarks  []int   `json:"pageMarks,omitempty"`
	LastReadAt int64   `json:"lastReadAt,omitempty"`
	Missing    bool    `json:"missing,omitempty"`
}

func detailSnapName(id int) string { return detailSnapDir + "/" + strconv.Itoa(id) }

func detailSnapVersion(kind backend.Kind) string { return snapVersion(kind, detailSnapFormat) }

func snapOfDetail(d *detail) detailSnap {
	// Copy slices before handing the snapshot to the background writer; the UI can still update the original, for example when a page-bookmark write returns.
	s := detailSnap{
		RealURL: d.realURL, Author: d.author, Status: d.status, Source: d.source, SourceID: d.sourceID, Managed: d.managed,
		Desc: d.desc, Genres: slices.Clone(d.genres), LastRead: d.lastRead, Chapters: make([]chapterSnap, len(d.chapters)),
	}
	for i, c := range d.chapters {
		s.Chapters[i] = chapterSnap{
			ID: c.id, Order: c.order, Name: c.name, Number: c.number, Scanlator: c.scanlator, Uploaded: c.uploaded, Pages: c.pages,
			LastPage: c.lastPage, Read: c.read, Downloaded: c.downloaded, Bookmarked: c.bookmarked,
			PageMarks: slices.Clone(c.pageMarks), LastReadAt: c.lastReadAt, Missing: c.missing,
		}
	}
	return s
}

// patchDetailSnap applies confirmed changes to a snapshot when the title has no open detail.
// A final write can arrive after closing a reader opened directly from Updates or History.
func (a *app) patchDetailSnap(manga int, ids []int, past int64, change func(*chapter)) {
	if a.snaps == nil || a.mangaByID(manga) == nil {
		return
	}
	var s detailSnap
	a.snaps.Update(a.snaps.Ticket(), detailSnapName(manga), a.account, detailSnapVersion(a.kind()), &s, func() bool {
		d := &detail{}
		s.fill(d)
		touched := applyChapterChange(d, ids, past, change)
		if touched {
			s = snapOfDetail(d)
		}
		return touched
	})
}

// applyChapterChange applies a confirmed change to matching chapter IDs and reports whether any matched.
// A nonzero past is the time of a reading saved late: it does not displace a last-read chapter read after it.
func applyChapterChange(d *detail, ids []int, past int64, change func(*chapter)) bool {
	touched, latest := false, int64(0)
	if i := d.indexOf(d.lastRead); past != 0 && i >= 0 {
		latest = d.chapters[i].lastReadAt
	}
	for i := range d.chapters {
		if c := &d.chapters[i]; slices.Contains(ids, c.id) {
			at := c.lastReadAt
			change(c)
			// An updated reading timestamp, unlike a read flag alone, changes the last-read chapter used by the main detail action and Next Chapter.
			if c.lastReadAt != at && (past == 0 || past >= latest) {
				d.lastRead = c.id
			}
			touched = true
		}
	}
	return touched
}

func (s detailSnap) fill(d *detail) {
	d.fresh = false
	d.realURL, d.author, d.status, d.source, d.sourceID = s.RealURL, s.Author, s.Status, s.Source, s.SourceID
	d.desc, d.genres, d.lastRead, d.managed = s.Desc, s.Genres, s.LastRead, s.Managed
	d.chapters = make([]chapter, len(s.Chapters))
	for i, c := range s.Chapters {
		d.chapters[i] = chapter{
			id: c.ID, order: c.Order, name: c.Name, number: c.Number, scanlator: c.Scanlator, uploaded: c.Uploaded, pages: c.Pages,
			lastPage: c.LastPage, read: c.Read, downloaded: c.Downloaded, bookmarked: c.Bookmarked,
			pageMarks: c.PageMarks, lastReadAt: c.LastReadAt, missing: c.Missing,
		}
	}
}

func loadDetailSnap(snaps *localsnap.Store, owner backend.Account, kind backend.Kind, id int) (detailSnap, bool) {
	var s detailSnap
	ok := snaps.Load(detailSnapName(id), owner, detailSnapVersion(kind), &s) && s.Chapters != nil
	return s, ok
}

// persistDetail snapshots the current detail for a library title. Skip details still waiting for content.
func (a *app) persistDetail(d *detail) {
	if d == nil || a.snaps == nil || d.loading || !a.inLibrary(d.m) {
		return
	}
	a.saveSnap(detailSnapName(d.m.id), detailSnapVersion(a.kind()), snapOfDetail(d))
}

// persistOpenDetails saves open details and the reader's last known position synchronously during quit, after requesting a progress flush.
// A queued background save could otherwise outlive the process.
func (a *app) persistOpenDetails() {
	for _, d := range a.liveDetails() {
		if a.snaps == nil || d.loading || !a.inLibrary(d.m) {
			continue
		}
		if err := a.snaps.Save(a.snaps.Ticket(), detailSnapName(d.m.id), a.account, detailSnapVersion(a.kind()), snapOfDetail(d)); err != nil {
			log.Printf("Could not save the details snapshot: %v", err)
		}
	}
}

// trimDetailSnaps runs after a fresh library load, removing titles no longer present and evicting the oldest accesses if over the limit.
func (a *app) trimDetailSnaps() {
	if a.snaps == nil {
		return
	}
	ids := make(map[string]bool, len(a.mangas))
	for _, m := range a.mangas {
		ids[strconv.Itoa(m.id)] = true
	}
	snaps := a.snaps
	snaps.Go(func() { snaps.Trim(detailSnapDir, detailSnapLimit, func(name string) bool { return ids[name] }) })
}

// showDetailSnap loads a snapshot in the background and uses it only if the detail still needs its first content.
func (a *app) showDetailSnap(d *detail) {
	if a.snaps == nil || !a.inLibrary(d.m) {
		return
	}
	snaps, server, kind, id := a.snaps, a.account, a.kind(), d.m.id
	a.later(func() func() {
		s, ok := loadDetailSnap(snaps, server, kind, id)
		if !ok {
			return nil
		}
		return func() {
			if !a.shows(d) || !d.loading {
				return
			}
			d.loading = false
			s.fill(d)
			// The snapshot may predate bookmark writes or download updates from this session; reapply them before resuming.
			a.restoreBookmarks(d, 0)
			a.restoreDetailDownloads(d, 0)
			a.resumeDetail(d)
		}
	})
}

// resumeDetail uses the same action as Continue Reading once details and work membership allow it, and consumes the pending resume once.
// For a multi-source work, resume may cross sources rather than relying on the open title alone.
func (a *app) resumeDetail(d *detail) {
	if !d.resume || d.loading {
		return
	}
	_, _, click := a.detailReadTarget(d, a.messages(), entryHero)
	if click == nil && d.work != nil && !d.work.checked && d.work.loadErr == nil {
		return // Try again after work membership is resolved.
	}
	d.resume = false
	if click != nil {
		click()
	}
}

// refreshDetail fetches the latest details; loadDetail applies them according to what is open:
// Keep the chapter list stable in an active reader, which navigates by index. Merge bookmark and download state by chapter ID and refresh the list after leaving.
// Replace a visible detail, unless progress changed during the request and requires a fresh fetch.
// When opening a detached reader from an Updates or History snapshot, replace the list while pages load. The reader resolves the chapter by ID when pages arrive.
//
// Expose detail-load failures on the detail UI. Editing page bookmarks can request another refresh if their list is still untrusted.
func (a *app) refreshDetail(d *detail) {
	a.loadDetail(d, false)
}

// detailChanged reloads a title after a server event. If a fetch is in flight, repeat it because its response may predate the event.
func (a *app) detailChanged(d *detail) {
	if d.refreshing {
		d.again = true
		return
	}
	a.refreshDetail(d)
}

func (a *app) loadDetail(d *detail, fromSource bool) {
	if d.refreshing {
		return
	}
	d.refreshing, d.again, d.err = true, false, nil
	bookmarkRevision := a.bookmarkSnapshot()
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	d.cancelLoad()
	reqCtx, reqCancel := context.WithCancel(a.sessionCtx)
	d.loadCancel = reqCancel
	s, id, store := a.conn, d.m.id, a.offStore()
	a.later(func() func() {
		defer reqCancel()
		// Checking the store can wait for disk writes. Take the listing's
		// sequence off the UI thread, before the server reads progress.
		listing := beginOfflineListing(store)
		r, err := s.MangaDetail(reqCtx, id, fromSource)
		return func() {
			d.refreshing = false
			d.loadCancel = nil
			// Treat other members in the unified list as visible details too: use successful results and retain failure reasons.
			shown := a.shows(d)
			switch {
			case d.again && (shown || a.readerDetail() == d):
				a.refreshDetail(d)
			case err != nil:
				if shown && !errors.Is(err, context.Canceled) {
					msg := func(m locales.Messages) string { return m.DetailLoadFailed(errorDetail(m, err)) }
					if fromSource && !d.loading {
						a.fail(msg(a.messages()))
					} else {
						d.err = msg
					}
				}
			case a.readerDetail() == d:
				a.mergeFreshChapters(d, r, bookmarkRevision, downloadRevision)
			case shown && a.progressChanges.mangas[d.m.id].revision > progressRevision:
				a.refreshDetail(d)
			case shown:
				a.applyDetail(d, r, bookmarkRevision, downloadRevision, listing)
			case a.reader == nil:
				d.fill(r)
				a.restoreBookmarks(d, bookmarkRevision)
				a.restoreDetailDownloads(d, downloadRevision)
			}
			// A notification can arrive during a failing read. Retry only if
			// the failure predates invalidation, never on a fresh failure.
			superseded := a.bookmarks.pagesInvalidatedSince(id, bookmarkRevision)
			if (err == nil || superseded) && d.pageMarksStale && (shown || a.readerDetail() == d) {
				a.syncPageBookmarks(d)
			}
			if !d.refreshing {
				a.memberLoaded(d)
			}
		}
	})
}

// mergeFreshChapters updates bookmark and download state by chapter ID without changing the active reader's list.
// Merge trustworthy page bookmark data, then reapply newer edits. Leave progress alone because the response may be older than the reader's writes.
func (a *app) mergeFreshChapters(d *detail, r backend.MangaDetail, bookmarkRevision, downloadRevision uint64) {
	// Index just this response. Work backwards so the first entry for an ID wins, as in indexOf.
	fresh := make(map[int]*backend.Chapter, len(r.Chapters))
	for i := len(r.Chapters) - 1; i >= 0; i-- {
		fresh[r.Chapters[i].ID] = &r.Chapters[i]
	}
	for i := range d.chapters {
		c := &d.chapters[i]
		if f := fresh[c.id]; f != nil {
			c.bookmarked, c.downloaded = f.Bookmarked, f.Downloaded
			if !r.PageBookmarksUnknown {
				c.pageMarks = slices.Clone(f.PageBookmarks)
			}
		}
	}
	// Remove matches only after every retained row, including duplicate IDs, has been updated.
	if !d.newer {
		for i := range d.chapters {
			delete(fresh, d.chapters[i].id)
		}
		d.newer = len(fresh) > 0
	}
	d.fresh, d.refetch, d.pageMarksUnknown, d.pageMarksStale = true, true, r.PageBookmarksUnknown, false
	d.listed++
	a.restoreBookmarks(d, bookmarkRevision)
	a.restoreDetailDownloads(d, downloadRevision)
}

// syncPageBookmarks starts a refresh if none is in flight; an existing snapshot or a previously failed read may leave the list untrusted.
func (a *app) syncPageBookmarks(d *detail) {
	if !d.refreshing && !a.bookmarks.waitingForPageWrites {
		a.refreshDetail(d)
	}
}

type detailSnapRefresh struct {
	cancel context.CancelFunc
	m      *manga
	again  bool
}

func (a *app) cancelDetailSnapRefresh(id int) {
	if id <= 0 || a.detailSnapRefreshes == nil {
		return
	}
	if r := a.detailSnapRefreshes[id]; r != nil {
		delete(a.detailSnapRefreshes, id)
		if r.cancel != nil {
			r.cancel()
		}
	}
}

func (a *app) resetDetailSnapRefreshes() {
	for id, r := range a.detailSnapRefreshes {
		if r != nil && r.cancel != nil {
			r.cancel()
		}
		delete(a.detailSnapRefreshes, id)
	}
	a.detailSnapRefreshes = nil
}

// refreshDetailSnap refreshes the saved chapter list after leaving a reader that opened directly from a snapshot.
// The reader kept its list stable, so otherwise the next visit from Updates or History would still use that old list.
// Keep at most one refresh in flight per manga and coalesce re-entries or progress writes into a single retry.
func (a *app) refreshDetailSnap(m *manga) {
	if m == nil || a.snaps == nil || a.conn == nil || a.sessionCtx == nil || !a.inLibrary(m) {
		return
	}
	if cur := a.detailSnapRefreshes[m.id]; cur != nil {
		cur.m = m
		cur.again = true
		return
	}
	bookmarkRevision := a.bookmarkSnapshot()
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	reqCtx, reqCancel := context.WithCancel(a.sessionCtx)
	entry := &detailSnapRefresh{cancel: reqCancel, m: m}
	if a.detailSnapRefreshes == nil {
		a.detailSnapRefreshes = map[int]*detailSnapRefresh{}
	}
	a.detailSnapRefreshes[m.id] = entry
	s, id := a.conn, m.id
	a.later(func() func() {
		defer reqCancel()
		r, err := s.MangaDetail(reqCtx, id, false)
		return func() {
			if a.detailSnapRefreshes[id] != entry {
				return
			}
			delete(a.detailSnapRefreshes, id)
			if err != nil {
				return
			}
			// A detail or reader reopened this title while the fetch ran; let that instance handle its own snapshot.
			if open := a.readerDetail(); a.detail != nil && a.detail.member(id) != nil || open != nil && open.m != nil && open.m.id == id {
				return
			}
			if entry.again || a.progressChanges.mangas[id].revision > progressRevision {
				a.refreshDetailSnap(entry.m)
				return
			}
			d := &detail{m: entry.m}
			d.fill(r)
			a.restoreBookmarks(d, bookmarkRevision)
			a.restoreDetailDownloads(d, downloadRevision)
			a.persistDetail(d)
		}
	})
}

func (a *app) applyDetail(d *detail, r backend.MangaDetail, bookmarkRevision, downloadRevision uint64, listing offlineListing) {
	d.loading = false
	d.fill(r)
	if m, prev := a.sourceSummary(d.m.id); m != nil {
		c := d.readingCount()
		if c.read > prev.read {
			for _, ch := range r.Chapters {
				if !ch.Missing && ch.LastReadAt == c.read {
					m.readName, m.readHiddenAt = ch.Name, ch.HiddenAt
					break
				}
			}
		}
		c.read = max(c.read, prev.read)
		c.everRead = c.everRead || c.read > 0
		if c != prev {
			m.setSourceReading(c)
			a.libraryRev++
		}
	}
	a.restoreBookmarks(d, bookmarkRevision)
	a.restoreDetailDownloads(d, downloadRevision)
	a.offlineSeen(d, listing)
	a.persistDetail(d)
	a.resumeDetail(d)
}
