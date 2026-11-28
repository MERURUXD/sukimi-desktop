package main

import (
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
)

// 翻页防抖延迟（对齐网页版），测试中会调短。
var progressDelay = 600 * time.Millisecond

// 会话级进度同步器；resetSession 时丢弃以作废未完成写入。
func (a *app) progress() *progress.Syncer {
	if a.syncer != nil {
		return a.syncer
	}
	s, ctx, gen := a.session, a.sessionCtx, a.gen
	a.syncer = &progress.Syncer{
		Delay: progressDelay,
		Post:  a.post,
		Save: func(w progress.Write) (any, error) {
			if s == nil {
				return nil, errors.New(a.messages().ReaderNotConnected())
			}
			var read *bool
			if w.Read {
				read = &w.Read
			}
			r, err := api.SaveProgress(ctx, s, w.Chapter, w.Page, read)
			if err != nil {
				return nil, err
			}
			m := r.UpdateChapter.Chapter.Manga
			return unreadCount{m.Id, m.User.UnreadCount}, nil
		},
		Done: func(w progress.Write, res any, err error) {
			if gen == a.gen {
				st := a.offStore()
				switch {
				case err == nil:
					at := a.now.Unix()
					a.saved(res.(unreadCount), []int{w.Chapter}, func(c *chapter) {
						c.lastPage, c.lastReadAt = w.Page, at
						c.read = c.read || w.Read
					})
					if w.Read {
						a.syncTrackProgressMany([]int{res.(unreadCount).manga})
					}
					if st != nil {
						// 若章节已存本机则同步记录离线进度
						st.Record(offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: time.Now().Unix()}, false)
					}
				case st != nil && st.Has(w.Chapter):
					// 本机副本写服务端失败时先记离线进度，待连上后回传
					a.keepProgress(st, w)
				default:
					a.progressFailed(err)
				}
			}
			// 等待退出时，期间新记下的进度（如衔接下一话后产生的）也立即冲洗；失败也推进退出，避免干等超时
			if a.quitting == quitFlushing {
				if a.syncer != nil {
					a.syncer.Flush()
				}
				if !a.quitPending() {
					a.finishQuit()
				}
			}
		},
	}
	return a.syncer
}

func (a *app) progressFailed(err error) {
	msg := a.messages().ReaderProgressSaveFailed(errorDetail(a.messages(), err))
	if a.reader != nil {
		a.reader.notice = msg
	} else {
		a.fail(msg)
	}
}

type unreadCount struct{ manga, n int }

type progressManga struct {
	unread   int
	revision uint64
}

type progressChanges struct {
	revision uint64
	mangas   map[int]progressManga
}

func (a *app) progressSnapshot() uint64 { return a.progressChanges.revision }

func (a *app) restoreLibraryProgress(mangas []*manga, since uint64) {
	for _, m := range mangas {
		if saved := a.progressChanges.mangas[m.id]; saved.revision > since {
			m.unread = saved.unread
		}
	}
}

// 进度写成功后同步更新书库、详情、阅读器（从更新/历史进入时不经详情）、更新与历史各处缓存。
func (a *app) saved(u unreadCount, ids []int, change func(*chapter)) {
	changes := &a.progressChanges
	changes.revision++
	if changes.mangas == nil {
		changes.mangas = map[int]progressManga{}
	}
	changes.mangas[u.manga] = progressManga{unread: u.n, revision: changes.revision}
	// 用空白 chapter 探测此次变更类型，同步更新书库条目的 everRead/read，避免为首页推荐重拉全量书库。
	probe := chapter{}
	change(&probe)
	touched := probe.read || probe.lastPage > 0
	for _, m := range a.mangas {
		if m.id == u.manga {
			m.unread = u.n
			if touched {
				m.everRead, m.read = true, a.now.Unix()
			}
		}
	}
	a.libraryRev++
	ds := []*detail{a.detail}
	if rd := a.readerDetail(); rd != a.detail {
		ds = append(ds, rd)
	}
	for _, d := range ds {
		if d == nil || d.m.id != u.manga {
			continue
		}
		d.m.unread = u.n
		for i := range d.chapters {
			if c := &d.chapters[i]; slices.Contains(ids, c.id) {
				at := c.lastReadAt
				change(c)
				// 读过这一话（不是仅标已读）时它成了「上次读到」，详情主按钮和「下一话」跟着走
				if c.lastReadAt != at {
					d.lastRead = c.id
				}
			}
		}
		// 阅读器开着时每翻几页就写一次进度，不逐次落盘，离开阅读器时再存
		if a.readerDetail() != d {
			a.persistDetail(d)
		}
	}
	if up := a.updates; up != nil {
		for i := range up.rows {
			if slices.Contains(ids, up.rows[i].id) {
				c := chapter{read: up.rows[i].read}
				change(&c)
				up.rows[i].read = c.read
				up.rev++
			}
		}
		up.stale = true
		if up.loading {
			up.gen++
			up.loading = false
		}
	}
	if h := a.history; h != nil {
		for i := range h.rows {
			if slices.Contains(ids, h.rows[i].id) {
				c := chapter{read: h.rows[i].done, lastPage: h.rows[i].lastPage}
				change(&c)
				h.rows[i].done, h.rows[i].lastPage = c.read, c.lastPage
			}
		}
		h.rev++
		h.stale = true
		if h.loading {
			h.gen++
			h.loading = false
		}
	}
	a.homeStale()
}

// 标记首页陈旧并递增 gen 作废在途请求，防止旧快照覆盖新记录。
func (a *app) homeStale() {
	if p := a.homePage; p != nil {
		p.stale = true
		if p.loading || p.week.loading {
			p.gen++
			p.loading, p.week.loading = false, false
		}
	}
}

func (a *app) readerDetail() *detail {
	if a.reader == nil {
		return nil
	}
	return a.reader.d
}

func (a *app) trackProgress() {
	if a.libraryWriting {
		return
	}
	r := a.reader
	p := r.pages[r.index]
	if p.ch != r.cur {
		if r.cur >= 0 {
			a.leaveChapter(r.cur, p.ch)
		}
		r.back = r.cur >= 0 && p.ch < r.cur
		r.cur, r.openedPage, r.turned = p.ch, p.num, false
		r.tracked = spot{num: -1}
	}
	// 位置未变时跳过：衔接下一话等事件也会触发此处，此时前序写入可能尚在途，避免以旧章态重复写入
	at := spot{p.num, r.atEnd()}
	if at == r.tracked {
		return
	}
	r.tracked = at
	r.curTotal = p.total
	if p.num != r.openedPage {
		r.turned = true
	}
	ch := r.d.chapters[p.ch]
	sync := a.progress()
	if r.justLooking(ch) {
		sync.Clear(ch.id)
		return
	}
	w, ok := progress.At(progress.Chapter{Page: ch.lastPage, Read: ch.read}, p.num, at.end)
	if !ok {
		sync.Clear(ch.id)
		return
	}
	w.Chapter = ch.id
	sync.Set(w)
}

type spot struct {
	num int
	end bool
}

// 重看已读章节或回退到上一话时，未翻页前不写进度，防止覆盖原页码或误标已读。
func (r *reader) justLooking(c chapter) bool {
	return !r.turned && (c.read || r.back)
}

func (r *reader) atEnd() bool {
	p := r.pages[r.index]
	// 双页时末页在这一屏里也算读到底；但图没载完不知道宽窄时配对只是暂定，
	// 载完可能拆开（跨页大图独占一屏），这时还不能算末页看过了
	if sp := r.spread(); len(sp) == 1 || !slices.ContainsFunc(sp, func(i int) bool { return r.pages[i].orig == 0 }) {
		for _, i := range sp {
			if q := r.pages[i]; q.ch == p.ch && q.num == q.total-1 {
				// 末页拆成两半时读到后一半才算；宽窄未知时可能要拆，先不算
				return r.mode == "strip" || r.half == 1 || !r.maySplit() || q.orig != 0 && !pageWide(q)
			}
		}
	}
	if r.mode == "strip" && r.lastVisible < len(r.pages) {
		q := r.pages[r.lastVisible]
		return q.ch == p.ch && q.num == q.total-1
	}
	return false
}

func (a *app) leaveChapter(from, to int) {
	if a.libraryWriting {
		return
	}
	r, sync := a.reader, a.progress()
	c := r.d.chapters[from]
	if r.justLooking(c) {
		sync.Flush()
		return
	}
	// 换话可能已经把 from 的页换掉了，页数用跟踪时记下的
	if w, ok := progress.OnLeave(progress.Chapter{Page: c.lastPage, Read: c.read}, to > from, r.curTotal-1); ok {
		w.Chapter = c.id
		sync.Set(w)
	}
	sync.Flush()
}

func (a *app) markChapters(d *detail, idx []int, read bool) {
	// 章节快照可能比界面请求的编号短
	var ids []int
	for _, i := range idx {
		if i < 0 || i >= len(d.chapters) {
			continue
		}
		if d.chapters[i].read != read || !read && d.chapters[i].lastPage > 0 {
			ids = append(ids, d.chapters[i].id)
		}
	}
	a.markChapterIDs(ids, read, func(err error) {
		if a.detail == d {
			a.fail(a.messages().ReaderMarkFailed(errorDetail(a.messages(), err)))
		}
	})
}

// markChapterIDs 把章节标为已读或未读（未读同时清掉读到的页），成功后同步各处缓存和追踪进度。
func (a *app) markChapterIDs(ids []int, read bool, failed func(error)) {
	if len(ids) == 0 || !a.startLibraryWrite() {
		return
	}
	var page *int
	if !read {
		zero := 0
		page = &zero
	}
	s, ctx, gen := a.session, a.sessionCtx, a.gen
	a.later(func() func() {
		r, err := api.MarkChapters(ctx, s, ids, read, page)
		return func() {
			if gen != a.gen {
				return
			}
			a.endLibraryWrite()
			if err != nil {
				failed(err)
				return
			}
			cs := r.UpdateChapters.Chapters
			if len(cs) == 0 {
				return
			}
			m := cs[len(cs)-1].Manga
			a.saved(unreadCount{m.Id, m.User.UnreadCount}, ids, func(c *chapter) {
				c.read = read
				if !read {
					c.lastPage = 0
				}
			})
			if read {
				a.syncTrackProgressMany([]int{m.Id})
			}
		}
	})
}
