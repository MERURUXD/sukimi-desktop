package app

import (
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
)

type downloadedChapter struct {
	value    bool
	revision uint64
}

type downloadedManga struct {
	count    int
	revision uint64
}

type downloadChanges struct {
	revision uint64
	chapters map[int]downloadedChapter
	mangas   map[int]downloadedManga
}

// chapterFiles captures the current store and immutable inventory for a
// single choice, including work lookups that run off the UI thread.
type chapterFiles struct {
	device      *offline.Store
	missing     bool
	unavailable map[int]int
}

func (a *app) chapterFiles() chapterFiles {
	f := chapterFiles{device: a.offStore()}
	if q := a.downloads; q != nil {
		f.missing, f.unavailable = q.serverFilesBlocked(), q.collection.unavailable
	}
	return f
}

// An offline disk is not a successful deletion. Keep the server's last
// known state but do not advertise chapters as available while it is away.
func (f chapterFiles) server(id int) bool {
	return !f.missing && f.unavailable[id] == 0
}

func (f chapterFiles) saved(c *chapter) bool {
	return c.downloaded && f.server(c.id) || f.device != nil && f.device.Has(c.id)
}

func (a *app) serverFileAvailable(id int) bool { return a.chapterFiles().server(id) }

func (a *app) downloadSnapshot() uint64 { return a.downloadChanges.revision }

func (a *app) savedDownloads(r []backend.Downloaded) {
	if r == nil {
		return
	}
	a.applySavedDownloads(r, nil)
	// Deletion has already updated the inventory before its next refresh.
	if len(r) > 0 {
		a.shelfDownloadsChanged(shelfServerChange)
	}
}

func (a *app) applySavedDownloads(r []backend.Downloaded, counts map[int]int) {
	d := &a.downloadChanges
	if d.chapters == nil {
		d.chapters = map[int]downloadedChapter{}
		d.mangas = map[int]downloadedManga{}
	}
	since := d.revision
	d.revision++
	for manga, count := range counts {
		d.mangas[manga] = downloadedManga{count, d.revision}
	}
	for _, ch := range r {
		d.chapters[ch.Chapter] = downloadedChapter{ch.Downloaded, d.revision}
		d.mangas[ch.Manga] = downloadedManga{ch.MangaDownloaded, d.revision}
	}
	a.restoreLibraryDownloads(a.mangas, since)
	if u := a.updates; u != nil {
		a.restoreUpdateDownloads(u.rows, since)
	}
	for _, d := range a.liveDetails() {
		a.restoreDetailDownloads(d, since)
	}
	a.libraryRev++
}

// Suwayomi can change outside this client without a queue transition.
// Only facts newer than the page request may override its download flags.
func (a *app) restoreUpdateDownloads(rows []update, since uint64) {
	if a.downloadSnapshot() == since || a.kind() != backend.Suwayomi {
		return
	}
	for i := range rows {
		if saved := a.downloadChanges.chapters[rows[i].id]; saved.revision > since {
			rows[i].downloaded = saved.value
		}
	}
}

func (a *app) restoreLibraryDownloads(mangas []*manga, since uint64) {
	for _, m := range mangas {
		if saved := a.downloadChanges.mangas[m.id]; saved.revision > since {
			m.downloaded = saved.count
		}
	}
}

func (a *app) restoreDetailDownloads(d *detail, since uint64) {
	if d == nil {
		return
	}
	a.restoreLibraryDownloads([]*manga{d.m}, since)
	for i := range d.chapters {
		if saved := a.downloadChanges.chapters[d.chapters[i].id]; saved.revision > since {
			d.chapters[i].downloaded = saved.value
		}
	}
}
