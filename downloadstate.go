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

// chapterDownload 是服务端回报的一话下载状态，连同那部作品已下载几话。
type chapterDownload struct {
	chapter, manga int
	downloaded     bool
	count          int
}

func deletedDownloads(r *api.DeleteDownloadsResponse) []chapterDownload {
	if r == nil || r.DeleteDownloadedChapters == nil {
		return nil
	}
	var out []chapterDownload
	for _, ch := range r.DeleteDownloadedChapters.Chapters {
		out = append(out, chapterDownload{ch.Id, ch.Manga.Id, ch.User.IsDownloaded, ch.Manga.User.DownloadCount})
	}
	return out
}

func (a *app) savedDownloads(states []chapterDownload) {
	a.savedDownloadsAsOf(states, a.downloadSnapshot())
}

// savedDownloadsAsOf 记下 asOf 那一刻发出的查询结果：之后本机又记过的章节和作品不被这份旧结果盖掉。
func (a *app) savedDownloadsAsOf(states []chapterDownload, asOf uint64) {
	if len(states) == 0 {
		return
	}
	d := &a.downloadChanges
	if d.chapters == nil {
		d.chapters = map[int]downloadedChapter{}
		d.mangas = map[int]downloadedManga{}
	}
	since := d.revision
	d.revision++
	for _, ch := range states {
		if d.chapters[ch.chapter].revision <= asOf {
			d.chapters[ch.chapter] = downloadedChapter{ch.downloaded, d.revision}
		}
		if d.mangas[ch.manga].revision <= asOf {
			d.mangas[ch.manga] = downloadedManga{ch.count, d.revision}
		}
	}
	a.restoreLibraryDownloads(a.mangas, since)
	a.restoreDetailDownloads(a.detail, since)
	if a.reader != nil {
		a.restoreDetailDownloads(a.reader.d, since)
	}
	a.restoreUpdateDownloads(a.updates, since)
	a.libraryRev++
}

// settleDownloads 查下完或离开队列的那些话：下完了还是被移出了，各处的已下载标记跟着改。
func (a *app) settleDownloads(q *downloads, ids []int) {
	s, ctx, asOf := a.session, a.sessionCtx, a.downloadSnapshot()
	a.later(func() func() {
		r, err := api.ChapterDownloads(ctx, s, ids)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return func() {
				if q.settling == nil {
					q.settling = map[int]bool{}
				}
				for _, id := range ids {
					q.settling[id] = true
				}
			}
		}
		var states []chapterDownload
		for _, ch := range r.Chapters.Nodes {
			states = append(states, chapterDownload{ch.Id, ch.Manga.Id, ch.User.IsDownloaded, ch.Manga.User.DownloadCount})
		}
		return func() { a.savedDownloadsAsOf(states, asOf) }
	})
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

func (a *app) restoreUpdateDownloads(u *updates, since uint64) {
	if u == nil {
		return
	}
	for i := range u.rows {
		if saved := a.downloadChanges.chapters[u.rows[i].id]; saved.revision > since {
			u.rows[i].downloaded = saved.value
			u.rev++
		}
	}
}
