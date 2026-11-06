package main

import "github.com/MERURUXD/sukimi-desktop/internal/api"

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

func (a *app) downloadSnapshot() uint64 { return a.downloadChanges.revision }

func (a *app) savedDownloads(r *api.DeleteDownloadsResponse) {
	if r == nil || r.DeleteDownloadedChapters == nil {
		return
	}
	d := &a.downloadChanges
	if d.chapters == nil {
		d.chapters = map[int]downloadedChapter{}
		d.mangas = map[int]downloadedManga{}
	}
	since := d.revision
	d.revision++
	for _, ch := range r.DeleteDownloadedChapters.Chapters {
		d.chapters[ch.Id] = downloadedChapter{ch.User.IsDownloaded, d.revision}
		d.mangas[ch.Manga.Id] = downloadedManga{ch.Manga.User.DownloadCount, d.revision}
	}
	a.restoreLibraryDownloads(a.mangas, since)
	a.restoreDetailDownloads(a.detail, since)
	if a.reader != nil {
		a.restoreDetailDownloads(a.reader.d, since)
	}
	a.libraryRev++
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
