package app

import (
	"errors"
	"log"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readsession"
)

// 阅读会话：阅读器按话记下这一次读了多久、看过哪些页、读没读到最后一页，攒着报给 Shiki，
// 阅读统计的时长、页数和读完次数都从这里来。Suwayomi 没有这个接口，不记。
//
// 不另起定时器：读着的时候有输入或翻页，离上次报过了 readingReportEvery 就报一次；
// 切走窗口、换一话、关阅读器、退出时再报。没发出去的存在本机，下次连上接着发。
const (
	readingSnapName   = "reading"
	readingSnapFormat = "1"
)

// readingReportEvery 是读着的时候隔多久报一次。
var readingReportEvery = 2 * time.Minute

type readingState struct {
	visit    *readsession.Visit
	reported time.Time // 这一次访问上次报的时刻
	outbox   []readingEntry
	rev      int
	sending  bool
	// loaded：本机快照里上次没发完的已经并进 outbox。并进来之前不能拿 outbox 覆盖或删掉快照
	loaded, loading bool
	// unsupported：这台服务端太旧，收不了阅读会话，这个会话里不再记
	unsupported bool
}

type readingEntry struct {
	s   backend.ReadingSession
	rev int // 同一次访问报了新的累计就换一个号，发出去的那份回来时据此判断能不能删
}

// readingTarget 是这时读的能不能记：连着支持阅读会话的后端，或在 Shiki 账号的离线书架上（连上后再发）。
func (a *app) readingTarget() bool {
	if a.reading.unsupported {
		return false
	}
	if a.conn != nil {
		_, ok := a.conn.(backend.ReadingSessions)
		return ok
	}
	o := a.readingOwner()
	return o.Kind == backend.Shiki && o.Resolved()
}

// readingOwner 是阅读记录属于的账号：连着时是会话的，离线书架上是书架所属的（没连上过时 a.account 还是空的）。
func (a *app) readingOwner() backend.Account { return a.offlineOwner() }

// readingSeen 跟着阅读器的位置和输入走：换了一话或隔了太久就另起一次，记下这一屏看到的页。
func (a *app) readingSeen() {
	r := a.reader
	if r == nil || len(r.pages) == 0 || r.index < 0 || r.index >= len(r.pages) || !a.readingTarget() {
		return
	}
	tick()
	now := a.now
	p := r.pages[r.index]
	id := r.stepOf(p).id
	if id <= 0 {
		return
	}
	st := &a.reading
	if v := st.visit; v != nil && (v.Chapter() != id || v.PageCount() != readingPageCount(p.total) || v.Stale(now)) {
		a.endVisit(now)
	}
	v := st.visit
	if v == nil {
		a.loadReading()
		v = readsession.Start(readsession.NewID(), id, p.total, now, a.front)
		st.visit, st.reported = v, now
	}
	v.Touch(now)
	// 只记这一屏里属于当前这一话的页；预加载的不算。双页时图没载完不知道宽窄，配对只是暂定，
	// 载完可能拆开（跨页大图独占一屏），这时只记当前页，载完后会再走到这里
	first, last := r.shownRange()
	if r.mode != "strip" && first != last && slices.ContainsFunc(r.spread(), func(i int) bool { return r.pages[i].orig == 0 }) {
		first, last = r.index, r.index
	}
	for i := max(first, 0); i <= last && i < len(r.pages); i++ {
		if q := r.pages[i]; q.step == p.step {
			v.See(q.num, now)
		}
	}
	if r.atEnd() {
		v.Complete(now)
	}
	if now.Sub(st.reported) >= readingReportEvery {
		a.reportVisit(now, false)
	}
}

func readingPageCount(n int) int {
	if n < 1 || n > readsession.MaxPages {
		return 0
	}
	return n
}

// readingFront 跟着窗口在不在前台：切走时停表并报一次，回来接着记；离开太久回来算新的一次。
func (a *app) readingFront(front bool) {
	a.front = front
	v := a.reading.visit
	if v == nil {
		return
	}
	tick()
	now := a.now
	if !front {
		v.Pause(now)
		a.reportVisit(now, false)
		return
	}
	if v.Stale(now) {
		a.endVisit(now)
		a.readingSeen()
		return
	}
	v.Resume(now)
}

// endVisit 结束这一次访问并报上去：离开阅读器、换一话、退出、换会话时调用。
func (a *app) endVisit(now time.Time) {
	a.reportVisit(now, true)
	a.reading.visit = nil
}

func (a *app) reportVisit(now time.Time, end bool) {
	st := &a.reading
	v := st.visit
	if v == nil {
		return
	}
	st.reported = now
	s := v.Report(now, end)
	// 打开就走、一页都没看到的不报
	if s.Active <= 0 && len(s.Pages) == 0 && s.Completed.IsZero() {
		return
	}
	st.rev++
	e := readingEntry{s: s, rev: st.rev}
	if i := slices.IndexFunc(st.outbox, func(o readingEntry) bool { return o.s.ID == s.ID }); i >= 0 {
		st.outbox[i] = e
	} else {
		st.outbox = append(st.outbox, e)
	}
	a.saveReading()
	a.sendReading()
}

func (st *readingState) sessions() []backend.ReadingSession {
	out := make([]backend.ReadingSession, len(st.outbox))
	for i, e := range st.outbox {
		out[i] = e.s
	}
	return out
}

func readingSnapVersion() string { return snapVersion(backend.Shiki, readingSnapFormat) }

// mergeSaved 把快照里读出的并进 outbox；这次又报过的以新的为准。
func (st *readingState) mergeSaved(saved []backend.ReadingSession) {
	for _, s := range saved {
		if s.ID == "" || slices.ContainsFunc(st.outbox, func(o readingEntry) bool { return o.s.ID == s.ID }) {
			continue
		}
		st.rev++
		st.outbox = append(st.outbox, readingEntry{s: s, rev: st.rev})
	}
}

// saveReading 把没发出去的排进后台存进本机快照；发完了就删掉。
// 快照还没读进来时不存：读进来并上以后会存一次。
func (a *app) saveReading() {
	st := &a.reading
	if a.snaps == nil || !st.loaded {
		return
	}
	snaps, t, owner, sessions := a.snaps, a.snaps.Ticket(), a.readingOwner(), st.sessions()
	snaps.Go(func() {
		if len(sessions) == 0 {
			snaps.Remove(t, readingSnapName)
			return
		}
		if err := snaps.Save(t, readingSnapName, owner, readingSnapVersion(), sessions); err != nil {
			log.Printf("阅读记录存不了：%v", err)
		}
	})
}

// persistReading 在退出、换会话前同步落盘，不等后台队列。快照还没读进来时先读出来并上，
// 免得把上次没发完的覆盖掉；这时才在界面线程上等一下读盘。
func (a *app) persistReading() {
	st := &a.reading
	if a.snaps == nil {
		return
	}
	owner := a.readingOwner()
	if !st.loaded {
		if len(st.outbox) == 0 {
			return
		}
		var saved []backend.ReadingSession
		if a.snaps.Load(readingSnapName, owner, readingSnapVersion(), &saved) {
			st.mergeSaved(saved)
		}
		st.loaded = true
	}
	t := a.snaps.Ticket()
	if len(st.outbox) == 0 {
		a.snaps.Remove(t, readingSnapName)
		return
	}
	if err := a.snaps.Save(t, readingSnapName, owner, readingSnapVersion(), st.sessions()); err != nil {
		log.Printf("阅读记录存不了：%v", err)
	}
}

// loadReading 读出上次没发完的，并上这次的再发：进主界面时，或在离线书架上开始读时。
func (a *app) loadReading() {
	st := &a.reading
	if st.loaded || st.loading || !a.readingTarget() {
		return
	}
	if a.snaps == nil {
		st.loaded = true
		return
	}
	st.loading = true
	snaps, owner := a.snaps, a.readingOwner()
	a.later(func() func() {
		var saved []backend.ReadingSession
		ok := snaps.Load(readingSnapName, owner, readingSnapVersion(), &saved)
		return func() {
			st := &a.reading
			st.loading, st.loaded = false, true
			if ok {
				st.mergeSaved(saved)
			}
			if ok || len(st.outbox) > 0 {
				a.saveReading()
			}
			a.sendReading()
		}
	})
}

// sendReading 一次发一条，按记下的先后发。
func (a *app) sendReading() {
	st := &a.reading
	rs, ok := a.conn.(backend.ReadingSessions)
	if !ok || st.sending || st.unsupported || len(st.outbox) == 0 {
		return
	}
	e, ctx := st.outbox[0], a.sessionCtx
	st.sending = true
	a.later(func() func() {
		err := rs.RecordReading(ctx, e.s)
		return func() { a.readingSent(e, err) }
	})
}

func (a *app) readingSent(e readingEntry, err error) {
	st := &a.reading
	st.sending = false
	switch {
	case errors.Is(err, backend.ErrNotSupported):
		st.unsupported, st.outbox, st.visit = true, nil, nil
		a.saveReading()
	case err == nil || errors.Is(err, backend.ErrRejected) || errors.Is(err, backend.ErrNotFound) || errors.Is(err, backend.ErrForbidden):
		// 服务端不收的（章节没了、页数对不上）再发也一样，丢掉；同一次访问发出后又报了新的就留着新的
		if err != nil {
			log.Printf("阅读记录服务端不收，丢掉：%v", err)
		}
		if i := slices.IndexFunc(st.outbox, func(o readingEntry) bool { return o.s.ID == e.s.ID }); i >= 0 && st.outbox[i].rev == e.rev {
			st.outbox = slices.Delete(st.outbox, i, i+1)
			a.saveReading()
		}
		a.sendReading()
	default:
		// 断网、服务端忙：留着，下次报的时候或下次连上再发
		log.Printf("阅读记录没发出去：%v", err)
	}
	if a.quitting == quitFlushing && !a.quitPending() {
		a.finishQuit()
	}
}

// resetReading 在换会话前收尾：这时账号还是旧的，正读的这一次存进旧账号的待发里。
func (a *app) resetReading() {
	if a.reading.visit != nil {
		tick()
		// 只存不发：旧会话的连接马上作废，下次连上同一个账号时再发
		a.reading.sending = true
		a.endVisit(a.now)
		if !a.reading.loaded {
			a.persistReading()
		}
	}
	a.reading = readingState{}
}
