package app

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// changeDelay is the coalescing window after the first change: an operation may emit several events, such as manga and history changes when marking read.
// Batch operations emit more, so wait briefly and reload once. Tests shorten the window.
var changeDelay = time.Second

// pendingChanges holds the coalesced changes until they are applied.
type pendingChanges struct {
	backend.Change
	armed bool
	// Meta remains queued for other views until the reader closes.
	readerMeta bool
	// policy holds the Settings and Library changes not yet passed to the
	// download policy, which applies them while reading as well.
	policy backend.Change
}

// changed queues server change notifications, including echoes of writes from this client.
// Reloads pick up saved changes; revision snapshots such as progressSnapshot protect in-flight writes from stale data.
func (a *app) changed(ch backend.Change) {
	p := &a.changes
	p.Library = p.Library || ch.Library
	p.Downloads = p.Downloads || ch.Downloads
	p.AllManga = p.AllManga || ch.AllManga
	p.Meta = p.Meta || ch.Meta
	if ch.Meta {
		// Chapter metadata is replaced as a whole. Block edits even during the
		// coalescing window. Manga events alone include ordinary progress echoes.
		p.readerMeta = true
		a.pageMetaChanged()
	}
	p.Settings = p.Settings || ch.Settings
	p.Trackers = p.Trackers || ch.Trackers
	p.Sources = p.Sources || ch.Sources
	p.policy.Settings = p.policy.Settings || ch.Settings
	p.policy.Library = p.policy.Library || ch.Library
	for _, id := range ch.Manga {
		if !slices.Contains(p.Manga, id) {
			p.Manga = append(p.Manga, id)
		}
	}
	if p.armed {
		return
	}
	p.armed = true
	gen := a.gen
	time.AfterFunc(changeDelay, func() {
		a.post(func() {
			if gen == a.gen {
				a.changes.armed = false
				a.applyChanges()
			}
		})
	})
}

// applyChanges refreshes changed data in use and marks other views stale for their next open.
// In-flight reads may predate the change: invalidate or repeat them using the view's generation or retry flag.
// Defer while reading, when each page turn can produce its own echoed progress event. leaveReader applies the backlog.
func (a *app) applyChanges() {
	if a.screen == screenReader {
		if a.changes.readerMeta {
			a.changes.readerMeta = false
			a.refreshStalePageMarks()
		}
		// Read-ahead decisions follow the download scope, so refresh it now
		// rather than with the backlog.
		if pc := a.changes.policy; pc.Settings || pc.Library {
			a.changes.policy = backend.Change{}
			a.invalidateDownloadPolicy(pc)
		}
		return
	}
	if a.changes.Change.IsZero() {
		return
	}
	a.changes.readerMeta = false
	ch := a.changes.Change
	a.changes.Change, a.changes.policy = backend.Change{}, backend.Change{}
	if ch.Downloads {
		a.refreshDownloadCollection(a.downloads)
	}
	manga := ch.AllManga || len(ch.Manga) > 0
	if manga {
		changed := func(id int) bool { return ch.AllManga || slices.Contains(ch.Manga, id) }
		a.dropTallies(changed)
		for _, d := range a.liveDetails() {
			if changed(d.m.id) {
				d.stale = true
			}
		}
	}
	if ch.Library || manga || ch.Meta || ch.Settings {
		// Library rows include unread counts, categories and their defaults, and category marks.
		a.loadLibrary()
		a.homeStale()
		if ch.Library || manga {
			a.markReadTimeStale()
		}
		if a.categoryManager != nil {
			a.loadCategoryManager()
		}
	}
	if ch.Library || manga || ch.Meta {
		// ChangedAll follows a stream reconnect. It may have coalesced with
		// individual manga events while the reader was open.
		catchUp := ch.AllManga && ch.Library && ch.Downloads && ch.Meta && ch.Settings && ch.Trackers && ch.Sources
		if ch.Downloads && !catchUp {
			a.invalidateShelfDownloads(shelfServerChange)
		}
		a.refreshSmartShelves(catchUp)
	} else if ch.Downloads && a.downloads == nil {
		// There is no inventory to report the changed chapters yet.
		a.shelfDownloadsChanged(shelfServerChange)
	}
	if ch.Meta {
		a.loadLibraryMarks(false)
	}
	if manga || ch.Meta {
		a.markTimelineStale()
		a.refreshVisibleTimeline()
		// History visibility depends on chapter marks, and Updates shows chapter read state.
		if h := a.history; h != nil {
			h.invalidate()
		}
		if u := a.updates; u != nil {
			u.invalidate()
		}
		a.markBookmarkGalleryStale()
	}
	// Retained details do not reload just because the user returns to their section, so refresh them even when not visible.
	if d := a.detail; d != nil && (ch.AllManga || ch.Meta || slices.Contains(ch.Manga, d.m.id)) {
		// Page bookmarks are part of chapter metadata.
		a.detailChanged(d)
		if t := a.trackingData().mangas[d.m.id]; t != nil && (t.loaded || t.loading) {
			a.reloadMangaTracks(d.m.id)
		}
	}
	if d := a.detail; d != nil && d.work != nil && (ch.Library || ch.AllManga ||
		slices.Contains(ch.Manga, d.m.id) || slices.ContainsFunc(ch.Manga, func(id int) bool {
		return slices.Contains(d.work.work.MangaIDs, id)
	})) {
		a.refreshWorkDetail(d)
	}
	// Refresh loaded alternate members of a unified work when their chapters or progress change, and on metadata-only events for page bookmarks.
	// Otherwise, a later bookmark write could overwrite a bookmark added elsewhere.
	if d := a.detail; d != nil && d.work != nil && (manga || ch.Meta) {
		a.membersChanged(d, func(id int) bool { return ch.AllManga || ch.Meta || slices.Contains(ch.Manga, id) })
	}
	if ch.Settings {
		a.loadAccountSettings()
	}
	if ch.Settings || ch.Library {
		a.invalidateDownloadPolicy(ch)
	}
	a.invalidateUpdateForecasts(ch)
	if tr := a.trackingData(); ch.Trackers && (tr.loaded || tr.loading) {
		a.loadTrackers()
	}
	// The Browse page stays mounted after creation. Reload its sources and extensions after changes elsewhere instead of leaving the initial lists stale.
	if ch.Sources && a.browse != nil {
		a.loadSources()
		if a.admin() {
			a.loadExtensions()
		}
	}
	if ch.Sources {
		if q := a.downloads; q != nil {
			q.sourceRev++
		}
		a.invalidateLocalRoots()
	}
}
