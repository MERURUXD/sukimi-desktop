package main

import (
	"errors"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
)

// progressDelay 是翻页后等多久再写进度，和网页版一样；测试里调短。
var progressDelay = 600 * time.Millisecond

// progress 返回这个会话的进度写入器，换会话时 resetSession 丢掉它，没写完的跟着作废。
func (a *app) progress() *progress.Syncer {
	if a.syncer != nil {
		return a.syncer
	}
	s, ctx, gen := a.session, a.sessionCtx, a.gen
	// 写的时候要把结果记回本地，按章节 id 找回所在的作品和那一话
	a.syncer = &progress.Syncer{
		Delay: progressDelay,
		Post:  a.post,
		Save: func(w progress.Write) (any, error) {
			if s == nil {
				return nil, errors.New("没连着服务端")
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
					a.saved(res.(unreadCount), []int{w.Chapter}, func(c *chapter) {
						c.lastPage = w.Page
						c.read = c.read || w.Read
					})
					if w.Read {
						a.syncTrackProgressMany([]int{res.(unreadCount).manga})
					}
					if st != nil {
						// 清单里的进度跟着走，断网时接得上；清单里没有的话它自己不管
						st.Record(offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: time.Now().Unix()}, false)
					}
				case st != nil && st.Has(w.Chapter):
					// 读的是本机副本：断网或没写上都先记在本机，连上后回传
					a.keepProgress(st, w)
				default:
					a.progressFailed(err)
				}
			}
			// 等着退出时，期间新记下的（如接上下一话后又记了一次）也马上写；写失败也算写完了，别干等到超时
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
	msg := "进度没存上：" + err.Error()
	if a.reader != nil {
		a.reader.notice = msg
	} else {
		a.message = msg
	}
}

// unreadCount 是服务端写完后回的那部作品的未读话数。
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

// saved 把写上了的结果记下：未读数按服务端回的记进书库（详情页可能已经关了、书库也可能重新载入过，
// 所以按 id 找）；详情页、阅读器（从更新页打开时不经过详情页）、更新页各有一份章节状态，都改掉。
func (a *app) saved(u unreadCount, ids []int, change func(*chapter)) {
	changes := &a.progressChanges
	changes.revision++
	if changes.mangas == nil {
		changes.mangas = map[int]progressManga{}
	}
	changes.mangas[u.manga] = progressManga{unread: u.n, revision: changes.revision}
	// 拿一话空白的试一下这次写的是什么：读了（翻过页或标了已读）就算这部读过、刚读过；
	// 首页的随机推荐、好久没看看的是书库里这两项，书库不会因为读了一页重读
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
	a.libraryRev++ // 未读数变了，书库要重排、重新筛选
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
			if slices.Contains(ids, d.chapters[i].id) {
				change(&d.chapters[i])
			}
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

// homeStale：阅读记录变了，首页下次显示时重取；在路上的那次作废，免得拿写之前的结果盖掉。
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

// trackProgress 在阅读器换了页后调用，按 progress 的规则决定写不写。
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
	// 位置没变就不再记：接上下一话等也会走到这里，那时服务端可能还没回，
	// 拿它记着的页码比会把在路上的那条再写一遍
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

// spot 是跟踪到的位置：这一话的第几页、是不是读到了结尾。
type spot struct {
	num int
	end bool
}

// justLooking：进到这一话后还没翻页，又是重看已读的（不把上次的页码盖成第 1 页）
// 或往回翻进来的（停在末页不算读完），这时什么都不写。
func (r *reader) justLooking(c chapter) bool {
	return !r.turned && (c.read || r.back)
}

// atEnd：读到了当前这一话的最后一页。长条里最后一页露出来就算。
func (r *reader) atEnd() bool {
	p := r.pages[r.index]
	if p.num == p.total-1 {
		return true
	}
	if r.mode == "strip" && r.lastVisible < len(r.pages) {
		q := r.pages[r.lastVisible]
		return q.ch == p.ch && q.num == q.total-1
	}
	return false
}

// leaveChapter：从第 from 话换到第 to 话。往后换等于 from 读完了；换话时马上写。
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

// markChapters 把详情页里这些话标为已读或未读。标未读时页码一起清零，和网页版一样。
func (a *app) markChapters(d *detail, idx []int, read bool) {
	var ids []int
	for _, i := range idx {
		if d.chapters[i].read != read || !read && d.chapters[i].lastPage > 0 {
			ids = append(ids, d.chapters[i].id)
		}
	}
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
			a.libraryWriting = false
			if err != nil {
				if a.detail == d {
					a.message = "没标上：" + err.Error()
				}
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
