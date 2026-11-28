package main

import (
	"log"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/localsnap"
)

// 详情快照：书库里的作品每部存一份上次看到的详情（含本机改过的进度、书签），打开时先显示它，
// 同时取最新的，到了再换。不在书库的作品不存。存的是 detail 本身而不是服务端的原始结果，
// 这样在阅读器里读到哪、标了哪些已读，下次打开立刻就对，「继续阅读」按它开。
const (
	detailSnapDir = "detail"
	// 详情快照合计上限（压缩后）。按一部 100 话约 28 KB 未压缩算，上限前能存两千多部；
	// 每次取到最新书库时把已不在书库的删掉，超出时按最久没打开的删。
	detailSnapLimit = 64 << 20
	// detailSnap 的字段改了就加一；查询改了由摘要自动区分
	detailSnapFormat = "1"
)

type detailSnap struct {
	RealURL  string          `json:"realUrl,omitempty"`
	Author   string          `json:"author,omitempty"`
	Status   api.MangaStatus `json:"status,omitempty"`
	Source   string          `json:"source,omitempty"`
	SourceID string          `json:"sourceId,omitempty"`
	Desc     string          `json:"desc,omitempty"`
	Genres   []string        `json:"genres,omitempty"`
	LastRead int             `json:"lastRead,omitempty"`
	Chapters []chapterSnap   `json:"chapters"`
}

type chapterSnap struct {
	ID         int               `json:"id"`
	Order      int               `json:"order"`
	Name       string            `json:"name"`
	Scanlator  string            `json:"scanlator,omitempty"`
	Uploaded   int64             `json:"uploaded,omitempty"`
	Pages      int               `json:"pages,omitempty"`
	LastPage   int               `json:"lastPage,omitempty"`
	Read       bool              `json:"read,omitempty"`
	Downloaded bool              `json:"downloaded,omitempty"`
	Bookmarked bool              `json:"bookmarked,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`
	LastReadAt int64             `json:"lastReadAt,omitempty"`
}

func detailSnapName(id int) string { return detailSnapDir + "/" + strconv.Itoa(id) }

func detailSnapVersion() string {
	return queryVersion(api.MangaDetail_Operation) + "." + detailSnapFormat
}

func snapOfDetail(d *detail) detailSnap {
	s := detailSnap{
		RealURL: d.realURL, Author: d.author, Status: d.status, Source: d.source, SourceID: d.sourceID,
		Desc: d.desc, Genres: d.genres, LastRead: d.lastRead, Chapters: make([]chapterSnap, len(d.chapters)),
	}
	for i, c := range d.chapters {
		s.Chapters[i] = chapterSnap{
			ID: c.id, Order: c.order, Name: c.name, Scanlator: c.scanlator, Uploaded: c.uploaded, Pages: c.pages,
			LastPage: c.lastPage, Read: c.read, Downloaded: c.downloaded, Bookmarked: c.bookmarked,
			Meta: c.meta, LastReadAt: c.lastReadAt,
		}
	}
	return s
}

func (s detailSnap) fill(d *detail) {
	d.realURL, d.author, d.status, d.source, d.sourceID = s.RealURL, s.Author, s.Status, s.Source, s.SourceID
	d.desc, d.genres, d.lastRead = s.Desc, s.Genres, s.LastRead
	d.chapters = make([]chapter, len(s.Chapters))
	for i, c := range s.Chapters {
		meta := c.Meta
		if meta == nil {
			meta = map[string]string{}
		}
		d.chapters[i] = chapter{
			id: c.ID, order: c.Order, name: c.Name, scanlator: c.Scanlator, uploaded: c.Uploaded, pages: c.Pages,
			lastPage: c.LastPage, read: c.Read, downloaded: c.Downloaded, bookmarked: c.Bookmarked,
			meta: meta, lastReadAt: c.LastReadAt,
		}
	}
}

func loadDetailSnap(snaps *localsnap.Store, server string, id int) (detailSnap, bool) {
	var s detailSnap
	ok := snaps.Load(detailSnapName(id), server, detailSnapVersion(), &s) && s.Chapters != nil
	return s, ok
}

// persistDetail 把详情此刻的样子存下来：书库外的作品、还没有内容的详情不存。
func (a *app) persistDetail(d *detail) {
	if d == nil || a.snaps == nil || d.loading || !a.inLibrary(d.m) {
		return
	}
	a.saveSnap(detailSnapName(d.m.id), detailSnapVersion(), snapOfDetail(d))
}

// persistOpenDetails 在退出前、进度冲洗完后同步存下开着的详情和阅读器读到的位置：
// 后台的存可能来不及跑完进程就退出了。
func (a *app) persistOpenDetails() {
	ds := []*detail{a.detail}
	if rd := a.readerDetail(); rd != a.detail {
		ds = append(ds, rd)
	}
	for _, d := range ds {
		if d == nil || a.snaps == nil || d.loading || !a.inLibrary(d.m) {
			continue
		}
		if err := a.snaps.Save(a.snaps.Ticket(), detailSnapName(d.m.id), a.server, detailSnapVersion(), snapOfDetail(d)); err != nil {
			log.Printf("详情快照存不了：%v", err)
		}
	}
}

// trimDetailSnaps 在取到最新书库后调用：删掉已不在书库的，超出上限时删最久没打开的。
func (a *app) trimDetailSnaps() {
	if a.snaps == nil {
		return
	}
	ids := make(map[string]bool, len(a.mangas))
	for _, m := range a.mangas {
		ids[strconv.Itoa(m.id)] = true
	}
	snaps := a.snaps
	go snaps.Trim(detailSnapDir, detailSnapLimit, func(name string) bool { return ids[name] })
}

// showDetailSnap 在后台读快照；最新的详情先到了就不用。
func (a *app) showDetailSnap(d *detail) {
	if a.snaps == nil || !a.inLibrary(d.m) {
		return
	}
	snaps, server, id := a.snaps, a.server, d.m.id
	a.later(func() func() {
		s, ok := loadDetailSnap(snaps, server, id)
		if !ok {
			return nil
		}
		return func() {
			if a.detail != d || !d.loading {
				return
			}
			d.loading = false
			s.fill(d)
			// 本次运行里已经改过的书签、下载状态不在快照里（快照可能存在改动之前）
			a.restoreBookmarks(d, 0)
			a.restoreDetailDownloads(d, 0)
			a.resumeDetail(d)
		}
	})
}

// resumeDetail 在详情第一次有内容时（快照或最新的）按「继续阅读」打开要读的那一话，只开一次。
func (a *app) resumeDetail(d *detail) {
	if !d.resume {
		return
	}
	d.resume = false
	if i, _ := nextToReadAction(d.chapters, d.lastRead); i >= 0 {
		a.openChapter(d, i, entryHero)
	}
}

// refreshDetail 取最新的详情。阅读器正开着这部时不换（阅读器按章节下标翻页），关掉阅读器后再取；
// 途中写过这部的阅读进度，取回来的可能是写之前的，再取一次。
func (a *app) refreshDetail(d *detail) {
	d.refreshing, d.refetch, d.err = true, false, ""
	bookmarkRevision := a.bookmarkSnapshot()
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		r, err := api.MangaDetail(ctx, s, d.m.id)
		return func() {
			if a.detail != d {
				return
			}
			d.refreshing = false
			if err != nil {
				d.err = a.messages().DetailLoadFailed(errorDetail(a.messages(), err))
				return
			}
			if a.readerDetail() == d {
				d.refetch = true
				return
			}
			if a.progressChanges.mangas[d.m.id].revision > progressRevision {
				a.refreshDetail(d)
				return
			}
			a.applyDetail(d, r, bookmarkRevision, downloadRevision)
		}
	})
}

func (a *app) applyDetail(d *detail, r *api.MangaDetailResponse, bookmarkRevision, downloadRevision uint64) {
	var picked []int
	anchor := -1
	if d.picking {
		for i := range d.picked {
			if d.picked[i] && i < len(d.chapters) {
				picked = append(picked, d.chapters[i].id)
			}
		}
		if d.anchor >= 0 && d.anchor < len(d.chapters) {
			anchor = d.chapters[d.anchor].id
		}
	}
	d.loading = false
	d.fill(r)
	a.restoreBookmarks(d, bookmarkRevision)
	a.restoreDetailDownloads(d, downloadRevision)
	if d.picking {
		// 多选按章节下标记，换了列表按章节 id 找回原来选的
		d.picked, d.anchor = map[int]bool{}, -1
		for i, c := range d.chapters {
			if slices.Contains(picked, c.id) {
				d.picked[i] = true
			}
			if c.id == anchor {
				d.anchor = i
			}
		}
	}
	a.offlineSeen(d)
	a.persistDetail(d)
	a.resumeDetail(d)
}
