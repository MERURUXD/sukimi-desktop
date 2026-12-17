package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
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
	s, ctx, gen := a.conn, a.sessionCtx, a.gen
	a.syncer = &progress.Syncer{
		Delay: progressDelay,
		Post:  a.post,
		Save: func(w progress.Write) (any, error) {
			if s == nil {
				return nil, catalogError(locales.Messages.ReaderNotConnected)
			}
			u, err := s.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: time.Now().Unix()})
			if err != nil {
				return nil, err
			}
			return u, nil
		},
		Done: func(w progress.Write, res any, err error) {
			if gen == a.gen {
				st := a.offStore()
				switch {
				case err == nil:
					a.progressSaved(w.Chapter)
					at := a.now.Unix()
					a.saved(res.(backend.Unread), []int{w.Chapter}, func(c *chapter) {
						c.lastPage, c.lastReadAt = w.Page, at
						c.read = c.read || w.Read
					})
					if w.Read {
						a.syncTrackProgressMany([]int{res.(backend.Unread).Manga})
					}
					// 阅读器里只在读完一话时跟上；离开或从阅读器退出时补写的进度落盘后再跟一次
					if w.Read || a.screen != screenReader || a.quitting == quitFlushing {
						a.syncWidgets()
					}
					if st != nil {
						// 若章节已存本机则同步记录离线进度
						st.Record(offline.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: time.Now().Unix()}, false)
					}
				case st != nil && st.Has(w.Chapter):
					// 本机副本写服务端失败时先记离线进度，待连上后回传
					a.keepProgress(st, w)
				default:
					a.progressFailed(w, err)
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

// progressFailed 是 w 没写成（服务端没写成，本机也没存下）。这一话之后又记了进度、还没发出时，w 已经过时：已读并过去，
// 成败等那一次再说。否则阅读器开着时在顶栏说，也记下来留给完成界面（unsavedProgress）；关着时在底部提示。
func (a *app) progressFailed(w progress.Write, err error) {
	if a.progress().Absorb(w) {
		return
	}
	msg := a.messages().ReaderProgressSaveFailed(errorDetail(a.messages(), err))
	if r := a.reader; r != nil {
		r.notice = msg
		r.unsaved.add(w, err)
		return
	}
	a.fail(msg)
}

// progressSaved 是这一话的进度写成了（服务端，或本机副本）：之前没写成的作废。
func (a *app) progressSaved(chapter int) {
	if r := a.reader; r != nil {
		r.unsaved.take(chapter)
	}
}

// setProgress 把这一话最新的进度 w 交给 Syncer：之前没写成的就此过时，不再留着重试，它的已读并进 w（只增不减）。
func (a *app) setProgress(w progress.Write) {
	if old, ok := a.reader.unsaved.take(w.Chapter); ok {
		w.Read = w.Read || old.Read
	}
	a.progress().Set(w)
}

// unsavedProgress 是这次阅读里没写成的进度，每话至多一条，是那一话最新的进度：这一话又记了进度（setProgress）、
// 写成了就去掉，没写成的那次之后已记了新的也不留（progressFailed），所以 Syncer 里没有这一话的写入。顶栏上的报错
// 一翻页就清掉，完成界面又盖住了顶栏：完成界面据此说进度没保存、给重试，没写成的那一话也不算读过。
type unsavedProgress struct {
	writes []progress.Write
	err    error // 最近一次没写成的原因
}

func (u *unsavedProgress) add(w progress.Write, err error) {
	u.err = err
	u.writes = append(u.writes, w)
}

func (u *unsavedProgress) take(chapter int) (progress.Write, bool) {
	i := slices.IndexFunc(u.writes, func(w progress.Write) bool { return w.Chapter == chapter })
	if i < 0 {
		return progress.Write{}, false
	}
	w := u.writes[i]
	u.writes = slices.Delete(u.writes, i, i+1)
	return w, true
}

func (u *unsavedProgress) has(chapter int) bool {
	return slices.ContainsFunc(u.writes, func(w progress.Write) bool { return w.Chapter == chapter })
}

// retryProgress 把没写成的进度原样再写一次（都是各话最新的，Syncer 里没有更新的）；又没写成的照旧记回来。
func (a *app) retryProgress() {
	r, sync := a.reader, a.progress()
	ws := r.unsaved.writes
	r.unsaved = unsavedProgress{}
	for _, w := range ws {
		sync.Set(w)
	}
	sync.Flush()
}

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
func (a *app) saved(u backend.Unread, ids []int, change func(*chapter)) {
	changes := &a.progressChanges
	changes.revision++
	if changes.mangas == nil {
		changes.mangas = map[int]progressManga{}
	}
	changes.mangas[u.Manga] = progressManga{unread: u.Count, revision: changes.revision}
	// 用空白 chapter 探测此次变更类型，同步更新书库条目的 everRead/read，避免为首页推荐重拉全量书库。
	probe := chapter{}
	change(&probe)
	touched := probe.read || probe.lastPage > 0
	for _, m := range a.mangas {
		if m.id == u.Manga {
			m.unread = u.Count
			if touched {
				m.everRead, m.read = true, a.now.Unix()
			}
		}
	}
	a.libraryRev++
	open := false
	for _, d := range a.liveDetails() {
		if d.m.id != u.Manga {
			continue
		}
		open = true
		d.m.unread = u.Count
		applyChapterChange(d, ids, change)
		// 阅读器开着时每翻几页就写一次进度，不逐次落盘，离开阅读器时再存
		if a.readerDetail() != d {
			a.persistDetail(d)
		}
	}
	if !open {
		a.patchDetailSnap(u.Manga, ids, change)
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

// trackProgress 在位置或排版变了时记进度；input 为假时是图载完这类不是人动的变化，阅读会话不当它是操作。
// 完成界面盖着页面时不记：底下的长条随窗口重排、图载完挪了可见的页，都不是人在页上读（进去前已记到末页，finish）。
func (a *app) trackProgress(input bool) {
	a.readingSeen(input)
	r := a.reader
	if a.libraryWriting || r.end != nil {
		return
	}
	p := r.pages[r.index]
	if s := r.stepOf(p); s != r.cur {
		if r.cur.d != nil {
			a.leaveChapter(r.cur, s)
		}
		r.unfinished = step{}
		r.back = r.cur.d != nil && r.ahead(s, r.cur)
		r.cur, r.openedPage, r.turned = s, p.num, false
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
	ch := r.cur.chapter()
	sync := a.progress()
	if r.justLooking(ch) || r.duplicate(ch.id) {
		sync.Clear(ch.id)
		return
	}
	// 跨话的胶囊和长条的分隔说「已读完」认的就是这里：读到末页、进度也按读完记的才算
	if at.end {
		if r.ended == nil {
			r.ended = map[step]bool{}
		}
		r.ended[r.cur] = true
	}
	w, ok := progress.At(progress.Chapter{Page: ch.lastPage, Read: ch.read}, p.num, at.end)
	if !ok {
		sync.Clear(ch.id)
		return
	}
	w.Chapter = ch.id
	a.setProgress(w)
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
			if q := r.pages[i]; q.step == p.step && q.num == q.total-1 {
				// 末页拆成两半时读到后一半才算；宽窄未知时可能要拆，先不算
				return r.mode == "strip" || r.half == 1 || !r.maySplit() || q.orig != 0 && !pageWide(q)
			}
		}
	}
	// 长条是这一话的末页在可见范围里：可见的最后一行是它，或下面已露出后面的一话
	if r.mode == "strip" && r.lastVisible < len(r.pages) {
		q := r.pages[r.lastVisible]
		return q.step > p.step || q.step == p.step && q.num == q.total-1
	}
	return false
}

// stripEnds 记长条里最上面一行那一话之后、末页的底也露在屏上的几话：最上面一行还在前一话时，短短的一话可能整个露在
// 下面、从没当过当前这一话（到了底的最后一话就是这样）。底露在屏上同 seesEnd：下面还露着别的行，或是页表最后一页、
// 滚到了底；从最上面一行到它的比例都要已知，按占位排的位置不作数。照读到末页记，读过的不动页码，跳过的重复不写。
// 返回记没记新的一话。
func (a *app) stripEnds() bool {
	r := a.reader
	if r.mode != "strip" || a.libraryWriting || r.end != nil {
		return false
	}
	top, added := r.pages[r.index].step, false
	for i := r.index; i <= r.lastVisible && i < len(r.pages); i++ {
		p := r.pages[i]
		if p.aspect == 0 {
			break
		}
		s := r.stepOf(p)
		if p.step == top || p.num != p.total-1 || r.ended[s] || s.chapter().read || r.duplicate(s.id) {
			continue
		}
		if i == r.lastVisible && (i < len(r.pages)-1 || !r.atBottom()) {
			break // 只露出了末页的上面一截
		}
		if r.ended == nil {
			r.ended = map[step]bool{}
		}
		r.ended[s], added = true, true
		a.setProgress(progress.Write{Chapter: s.id, Page: p.num, Read: true})
	}
	return added
}

func (a *app) leaveChapter(from, to step) {
	if a.libraryWriting {
		return
	}
	r, sync := a.reader, a.progress()
	c := from.chapter()
	if r.justLooking(c) || r.duplicate(from.id) {
		sync.Flush()
		return
	}
	// 换话可能已经把 from 的页换掉了，页数用跟踪时记下的
	forward := r.ahead(from, to) && from != r.unfinished
	if w, ok := progress.OnLeave(progress.Chapter{Page: c.lastPage, Read: c.read}, forward, r.curTotal-1); ok {
		w.Chapter = from.id
		a.setProgress(w)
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
		if a.shows(d) {
			a.fail(a.messages().ReaderMarkFailed(errorDetail(a.messages(), err)))
		}
	})
}

// markChapterIDs 把章节标为已读或未读（未读同时清掉读到的页），成功后同步各处缓存和追踪进度。
func (a *app) markChapterIDs(ids []int, read bool, failed func(error)) {
	if len(ids) == 0 || !a.startLibraryWrite() {
		return
	}
	s, ctx, gen := a.conn, a.sessionCtx, a.gen
	a.later(func() func() {
		unread, err := s.MarkChapters(ctx, ids, read)
		return func() {
			if gen != a.gen {
				return
			}
			a.endLibraryWrite()
			if err != nil {
				failed(err)
				return
			}
			// 统一视图一次能标几个来源的章节，每部各回一条未读数
			var mangas []int
			for _, u := range unread {
				a.saved(u, ids, func(c *chapter) {
					c.read = read
					if !read {
						c.lastPage = 0
					}
				})
				mangas = append(mangas, u.Manga)
			}
			if read && len(mangas) > 0 {
				a.syncTrackProgressMany(mangas)
			}
		}
	})
}
