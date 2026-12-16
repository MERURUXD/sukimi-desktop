package app

import (
	"errors"
	"log"
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/readsession"
)

// 阅读会话：阅读器按话记下这一次读了多久、看过哪些页、读没读到最后一页，攒着报给 Shiki，
// 阅读统计的时长、页数和读完次数都从这里来。Suwayomi 没有这个接口，不记。
//
// 不另起定时器：读着的时候有输入或翻页，离上次报过了 readingReportEvery 就报一次；
// 切走窗口、换一话、关阅读器、退出时再报。没发出去的同待回传的进度一样存在这个账号的离线目录里
// （offline.Store），登录、换服务端时不删，读不出来时不覆盖，下次连上同一个账号接着发。

// readingReportEvery 是读着的时候隔多久报一次。
var readingReportEvery = 2 * time.Minute

type readingState struct {
	visit    *readsession.Visit
	reported time.Time // 这一次访问上次报的时刻
	outbox   []readingEntry
	rev      int
	sending  bool
	// synced 是 outbox 已经对过的离线目录：上次没发完的并了进来，这边有的也存了进去。
	// 目录换了（迁移后重新接上、晚接上）就要再对一次
	synced *offline.Store
	// unsupported：这台服务端太旧，收不了阅读会话，这个会话里不再记
	unsupported bool
	// settled 是等此刻报了的都发完再做的事（afterReading）
	settled []func(sent bool)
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
// input 为假时是图载完、排版定下来这类不是人动的变化：只补记这一屏的页，不算操作，
// 不把停手后的空闲往后推；停了手就不另起一次。完成界面开着时不记：它不是页。
func (a *app) readingSeen(input bool) {
	r := a.reader
	if r == nil || r.end != nil || len(r.pages) == 0 || r.index < 0 || r.index >= len(r.pages) || !a.readingTarget() {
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
	var prev *readsession.Visit
	if v := st.visit; v != nil && (v.Chapter() != id || v.PageCount() != readingPageCount(p.total) || v.Stale(now)) {
		if !v.Stale(now) {
			prev = v
		}
		a.endVisit(now)
	}
	v := st.visit
	if v == nil {
		// 不是人动的变化只在还读着时（长条图载完、可见的换到了下一话）接着记，沿用上一次的最后操作
		if !input && (prev == nil || prev.Idle(now)) {
			return
		}
		a.loadReading()
		v = readsession.Start(readsession.NewID(), id, p.total, now, a.front)
		if !input {
			v.Continue(prev)
		}
		st.visit, st.reported = v, now
	}
	if input {
		v.Touch(now)
	}
	// 只记这一屏里属于当前这一话的页；预加载的不算。双页时图没载完不知道宽窄，配对只是暂定，
	// 载完可能拆开（跨页大图独占一屏），这时只记当前页，载完后会再走到这里
	first, last := r.shownRange()
	if r.mode != "strip" && first != last && slices.ContainsFunc(r.spread(), func(i int) bool { return r.pages[i].orig == 0 }) {
		first, last = r.index, r.index
	}
	// 长条一屏里可能同时有这一话的末页和接上的下一话开头，末页在可见范围里就算读完
	end := r.atEnd()
	for i := max(first, 0); i <= last && i < len(r.pages); i++ {
		if q := r.pages[i]; q.step == p.step {
			v.Show(q.num, now)
			end = end || r.mode == "strip" && q.num == q.total-1
		}
	}
	if end {
		v.ReachEnd(now)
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

// readingFront 跟着窗口在不在前台：切走时停表并报一次，回来接着记。
func (a *app) readingFront(front bool) {
	a.front = front
	if front {
		a.readingResume()
	} else {
		a.readingPause()
	}
}

// readingPause 停表并报一次：窗口切走，或打开了完成界面。
func (a *app) readingPause() {
	v := a.reading.visit
	if v == nil {
		return
	}
	tick()
	v.Pause(a.now)
	a.reportVisit(a.now, false)
}

// readingResume 回到页上接着记：窗口回到前台，或从完成界面回到页上。窗口在后台、完成界面开着时不走表；
// 离开太久回来算新的一次。
func (a *app) readingResume() {
	v := a.reading.visit
	if v == nil || !a.front || a.reader != nil && a.reader.end != nil {
		return
	}
	tick()
	if v.Stale(a.now) {
		a.endVisit(a.now)
		a.readingSeen(true)
		return
	}
	v.Resume(a.now)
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
	if store := a.readingStore(); store != nil {
		if err := store.KeepReading(s); err != nil {
			log.Printf("阅读记录存不了：%v", err)
		}
	}
	a.sendReading()
}

func (st *readingState) sessions() []backend.ReadingSession {
	out := make([]backend.ReadingSession, len(st.outbox))
	for i, e := range st.outbox {
		out[i] = e.s
	}
	return out
}

// readingStore 是存没发完的阅读会话的离线目录；属于别的账号（同一地址换了人）时不用。
func (a *app) readingStore() *offline.Store {
	st := a.offStore()
	if st == nil || st.Owner() != a.readingOwner() {
		return nil
	}
	return st
}

// loadReading 把离线目录里上次没发完的并进来再发：进主界面时、离线目录接上时，或在离线书架上开始读时。
// 这次又报过的以新的为准。离线目录还没接上（正在迁移、还在打开）时先不对，接上后再来；
// 其间报的只在内存里，接上时补存进去。
func (a *app) loadReading() {
	st := &a.reading
	if !a.readingTarget() {
		return
	}
	store := a.readingStore()
	if store == nil || store == st.synced {
		a.sendReading()
		return
	}
	st.synced = store
	stored := store.Reading()
	for _, s := range stored {
		if s.ID == "" || slices.ContainsFunc(st.outbox, func(o readingEntry) bool { return o.s.ID == s.ID }) {
			continue
		}
		st.rev++
		st.outbox = append(st.outbox, readingEntry{s: s, rev: st.rev})
	}
	for _, e := range st.outbox {
		if slices.ContainsFunc(stored, func(s backend.ReadingSession) bool { return offline.SameReading(s, e.s) }) {
			continue
		}
		if err := store.KeepReading(e.s); err != nil {
			log.Printf("阅读记录存不了：%v", err)
		}
	}
	a.sendReading()
}

// afterReading 等此刻报了的阅读会话都发完再调 fn：服务端的阅读统计这才算上它们。sent 为假是有没发出去的
// （断网、服务端忙），这时取到的统计不全。
func (a *app) afterReading(fn func(sent bool)) {
	st := &a.reading
	if st.sending {
		st.settled = append(st.settled, fn)
		return
	}
	fn(len(st.outbox) == 0)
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
		if store := a.readingStore(); store != nil {
			if err := store.ClearReading(); err != nil {
				log.Printf("阅读记录删不掉：%v", err)
			}
		}
	case err == nil || errors.Is(err, backend.ErrRejected) || errors.Is(err, backend.ErrNotFound) || errors.Is(err, backend.ErrForbidden):
		// 服务端不收的（章节没了、页数对不上）再发也一样，丢掉；同一次访问发出后又报了新的就留着新的
		if err != nil {
			log.Printf("阅读记录服务端不收，丢掉：%v", err)
		}
		if i := slices.IndexFunc(st.outbox, func(o readingEntry) bool { return o.s.ID == e.s.ID }); i >= 0 && st.outbox[i].rev == e.rev {
			st.outbox = slices.Delete(st.outbox, i, i+1)
		}
		if store := a.readingStore(); store != nil {
			if err := store.SettleReading(e.s); err != nil {
				log.Printf("阅读记录删不掉：%v", err)
			}
		}
		a.sendReading()
	default:
		// 断网、服务端忙：留着，下次报的时候或下次连上再发
		log.Printf("阅读记录没发出去：%v", err)
	}
	if !st.sending {
		settled := st.settled
		st.settled = nil
		for _, fn := range settled {
			fn(len(st.outbox) == 0)
		}
	}
	if a.quitting == quitFlushing && !a.quitPending() {
		a.finishQuit()
	}
}

// resetReading 在换会话前收尾：这时账号和离线目录还是旧的，正读的这一次存进旧账号的离线目录。
func (a *app) resetReading() {
	if a.reading.visit != nil {
		tick()
		// 只存不发：旧会话的连接马上作废，下次连上同一个账号时再发
		a.reading.sending = true
		a.endVisit(a.now)
	}
	a.reading = readingState{}
}
