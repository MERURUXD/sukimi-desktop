package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"log"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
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
	// detailSnap 的字段改了就加一
	detailSnapFormat = "4"
)

type detailSnap struct {
	RealURL  string              `json:"realUrl,omitempty"`
	Author   string              `json:"author,omitempty"`
	Status   backend.MangaStatus `json:"status,omitempty"`
	Source   string              `json:"source,omitempty"`
	SourceID string              `json:"sourceId,omitempty"`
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
	// 交给后台存，map 和切片都复制一份：界面线程之后还会改详情里的（如页书签写回来）
	s := detailSnap{
		RealURL: d.realURL, Author: d.author, Status: d.status, Source: d.source, SourceID: d.sourceID,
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

// patchDetailSnap 把写成的进度补进没打开的那部作品的快照：从更新、历史直接读完离开阅读器后，
// 最后一次进度写回来时详情已经不在了。
func (a *app) patchDetailSnap(manga int, ids []int, change func(*chapter)) {
	if a.snaps == nil || a.mangaByID(manga) == nil {
		return
	}
	var s detailSnap
	a.snaps.Update(a.snaps.Ticket(), detailSnapName(manga), a.account, detailSnapVersion(a.kind()), &s, func() bool {
		d := &detail{}
		s.fill(d)
		touched := applyChapterChange(d, ids, change)
		if touched {
			s = snapOfDetail(d)
		}
		return touched
	})
}

// applyChapterChange 把一次写成的进度改到详情的章节上，返回有没有改到。
func applyChapterChange(d *detail, ids []int, change func(*chapter)) bool {
	touched := false
	for i := range d.chapters {
		if c := &d.chapters[i]; slices.Contains(ids, c.id) {
			at := c.lastReadAt
			change(c)
			// 读过这一话（不是仅标已读）时它成了「上次读到」，详情主按钮和「下一话」跟着走
			if c.lastReadAt != at {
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
	d.desc, d.genres, d.lastRead = s.Desc, s.Genres, s.LastRead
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

// persistDetail 把详情此刻的样子存下来：书库外的作品、还没有内容的详情不存。
func (a *app) persistDetail(d *detail) {
	if d == nil || a.snaps == nil || d.loading || !a.inLibrary(d.m) {
		return
	}
	a.saveSnap(detailSnapName(d.m.id), detailSnapVersion(a.kind()), snapOfDetail(d))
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
		if err := a.snaps.Save(a.snaps.Ticket(), detailSnapName(d.m.id), a.account, detailSnapVersion(a.kind()), snapOfDetail(d)); err != nil {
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
	snaps.Go(func() { snaps.Trim(detailSnapDir, detailSnapLimit, func(name string) bool { return ids[name] }) })
}

// showDetailSnap 在后台读快照；最新的详情先到了就不用。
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

// refreshDetail 取最新的详情，到了按此刻的情形用：
//   - 阅读器正开着这部：章节列表不换（阅读器按章节下标翻页），只按章节 id 合进书签和下载状态，关掉阅读器后再取；
//   - 详情页开着：整份换上；途中写过这部的阅读进度，取回来的可能是写之前的，再取一次；
//   - 都没开（从更新、历史按快照进阅读器，还在取页）：整份换上，取页回来按章节 id 找那一话。
//
// 失败只在详情页上说；改页书签时发现还没同步会再取（syncPageBookmarks）。
func (a *app) refreshDetail(d *detail) {
	a.loadDetail(d, false)
}

// detailChanged 在服务端说这部变了时重取；正在取的那份可能是变之前的，取完再取一次。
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
	s, ctx, id := a.conn, a.sessionCtx, d.m.id
	a.later(func() func() {
		r, err := s.MangaDetail(ctx, id, fromSource)
		return func() {
			d.refreshing = false
			switch {
			case err != nil:
				if a.detail == d {
					msg := func(m locales.Messages) string { return m.DetailLoadFailed(errorDetail(m, err)) }
					if fromSource && !d.loading {
						a.fail(msg(a.messages()))
					} else {
						d.err = msg
					}
				}
			case d.again && (a.detail == d || a.readerDetail() == d):
				a.refreshDetail(d)
			case a.readerDetail() == d:
				a.mergeFreshChapters(d, r, bookmarkRevision, downloadRevision)
			case a.detail == d && a.progressChanges.mangas[d.m.id].revision > progressRevision:
				a.refreshDetail(d)
			case a.detail == d:
				a.applyDetail(d, r, bookmarkRevision, downloadRevision)
			case a.reader == nil:
				d.fill(r)
				a.restoreBookmarks(d, bookmarkRevision)
				a.restoreDetailDownloads(d, downloadRevision)
			}
			// 取的途中页书签没写成：取回来的可能是写之前的，再取一次
			if err == nil && d.pageMarksStale && (a.detail == d || a.readerDetail() == d) {
				a.syncPageBookmarks(d)
			}
		}
	})
}

// mergeFreshChapters 在阅读器开着、不能换章节列表时，按章节 id 把最新的书签、页书签和下载状态合进来，
// 页书签从此按服务端现有的改。进度不合：阅读器里一直在写，取回来的多半比本机旧。
func (a *app) mergeFreshChapters(d *detail, r backend.MangaDetail, bookmarkRevision, downloadRevision uint64) {
	fresh := &detail{}
	fresh.fill(r)
	for i := range d.chapters {
		c := &d.chapters[i]
		if k := fresh.indexOf(c.id); k >= 0 {
			f := fresh.chapters[k]
			c.bookmarked, c.downloaded = f.bookmarked, f.downloaded
			if !fresh.pageMarksUnknown {
				c.pageMarks = f.pageMarks
			}
		}
	}
	d.fresh, d.refetch, d.pageMarksUnknown, d.pageMarksStale = true, true, fresh.pageMarksUnknown, false
	a.restoreBookmarks(d, bookmarkRevision)
	a.restoreDetailDownloads(d, downloadRevision)
}

// syncPageBookmarks 在改页书签时发现章节还是快照里的：没在取就重取一次（上次可能失败了）。
func (a *app) syncPageBookmarks(d *detail) {
	if !d.refreshing {
		a.refreshDetail(d)
	}
}

// refreshDetailSnap 在后台取最新的详情直接存成快照。离开按快照直接开的阅读器后调用：
// 阅读期间章节列表没换，不取一次的话下次从更新、历史进来还是这份旧列表。
// 期间写过进度就再取，之后才写回来的进度由 saved 补进快照。
func (a *app) refreshDetailSnap(m *manga) {
	if a.snaps == nil || !a.inLibrary(m) {
		return
	}
	bookmarkRevision := a.bookmarkSnapshot()
	downloadRevision := a.downloadSnapshot()
	progressRevision := a.progressSnapshot()
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		r, err := s.MangaDetail(ctx, m.id, false)
		if err != nil {
			return nil
		}
		return func() {
			// 期间又打开了这部：开着的那份会自己存
			if open := a.readerDetail(); a.detail != nil && a.detail.m.id == m.id || open != nil && open.m.id == m.id {
				return
			}
			if a.progressChanges.mangas[m.id].revision > progressRevision {
				a.refreshDetailSnap(m)
				return
			}
			d := &detail{m: m}
			d.fill(r)
			a.restoreBookmarks(d, bookmarkRevision)
			a.restoreDetailDownloads(d, downloadRevision)
			a.persistDetail(d)
		}
	})
}

func (a *app) applyDetail(d *detail, r backend.MangaDetail, bookmarkRevision, downloadRevision uint64) {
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
