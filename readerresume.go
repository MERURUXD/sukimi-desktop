package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// 「继续阅读」上一话已读完时，服务端给的下一话是按那一个来源算的：多来源作品里它可能越过只有别的来源才有的那一话。
// 这时先等作品各成员的章节到齐，按会话路径从读完的那一话规划下一话再打开；规划不出可靠的下一话就不猜，
// 交给章节列表。上一话没读完时照旧打开它（实际读的那一版、那一页）。

// resume 是一次在打开前规划下一话的续读。
type resume struct {
	home  *detail     // 规划用的作品详情：详情页上的那份，或为此单独取的（关掉或打开阅读器前由它载入成员）
	last  workch.Ref  // 读完的那一话
	from  string      // 入场动画锚点键
	valid func() bool // 发起时的情形还在：没有换页、没有别的打开顶替
	done  func()      // 有了结果（打开、退回或作废）时叫一次
	// single 是作品其实只有一个来源时照旧的打开；unsure 是规划不出可靠的下一话时退回章节列表
	single func(done func())
	unsure func()
	// open 打开定下的那一话；为空时直接开
	open func(to step, st readerStart)
}

// multiWork 说 id 在书库里的多来源作品里：只看手上的分组投影，不发请求。
func (a *app) multiWork(id int) bool {
	card := a.shelfWorks[id]
	return card != nil && card.work.multi()
}

// resumeAlone 从首页续读 m：读完的是 last，服务端给的下一话是 next。作品详情为此单独取。
func (a *app) resumeAlone(m *manga, last, next int, from string, done func()) {
	a.detailForReading(m, last, from, done, func(d *detail) {
		request, origin := a.readerRequest, a.readerOrigin()
		a.resumeWork(&resume{
			home: d, last: workch.Ref{Manga: m.id, Chapter: last}, from: from, done: done,
			valid:  func() bool { return a.readerRequest == request && a.readerOrigin() == origin },
			single: func(done func()) { a.readChapterByID(m, next, from, done) },
			unsure: func() {
				a.openDetailFrom(m, sectionHome)
				a.say(a.messages().WorkResumeUnsure())
			},
		})
	})
}

// resumeWork 开始一次续读：作品详情不是详情页上的那份时，由它自己查归属、取成员。
func (a *app) resumeWork(rs *resume) {
	if old := a.resuming; old != nil {
		a.dropResume(old)
	}
	a.resuming = rs
	if rs.home != a.detail {
		a.initWorkDetail(rs.home)
	}
	a.resumeCheck()
}

// endResume 收起一次续读，作品详情留着交给阅读器。
func (a *app) endResume(rs *resume) {
	if a.resuming == rs {
		a.resuming = nil
	}
	rs.done()
}

// dropResume 收起一次续读；为此单独取的作品详情作废。
func (a *app) dropResume(rs *resume) {
	a.endResume(rs)
	if rs.home != a.detail {
		rs.home.cancelWorkDetail()
	}
}

// settled 说各成员（含发起的这部）的章节都已从服务端取过：取到了（不是快照），或取不到（规划时算缺）。
// 快照里可能还没有刚出的那一话，按它规划会说定不下来，或越过它。
func (rs *resume) settled() bool {
	for _, id := range rs.home.work.work.MangaIDs {
		md := rs.home.member(id)
		if md == nil || md.refreshing || !md.fresh && md.err == nil {
			return false
		}
	}
	return true
}

// resumeCheck 在归属、成员的章节到了时看能不能规划了。
func (a *app) resumeCheck() {
	rs := a.resuming
	if rs == nil {
		return
	}
	drop := func() { a.dropResume(rs) }
	if !rs.valid() {
		drop()
		return
	}
	w := rs.home.work
	switch {
	case w == nil || !w.loading && w.loadErr == nil && w.checked && !w.multi():
		// 照旧打开的那一路自己管 done
		done := rs.done
		rs.done = func() {}
		drop()
		rs.single(done)
		return
	case w.loading || !w.checked && w.loadErr == nil:
		return
	case w.loadErr != nil:
		drop()
		rs.unsure()
		return
	}
	if !rs.settled() {
		return
	}
	rt := &route{home: rs.home}
	at, ok := rt.at(rs.last)
	if !ok {
		drop()
		rs.unsure()
		return
	}
	u := rt.unified()
	p := workch.Start(u, rs.last)
	o := rt.plan(p, at)
	if o.kind != onGo {
		drop()
		rs.unsure()
		return
	}
	// 作品详情交给阅读器（打开没成时由 openReaderAt 作废），这里只收起
	a.endResume(rs)
	st := readerStart{home: rs.home, path: p.Enter(u, o.next.Step), hint: hintOf(o.to, o.next)}
	if rs.open != nil {
		rs.open(o.to, st)
		return
	}
	a.openReaderAt(o.to.d, o.to.d.indexOf(o.to.id), rs.from, st)
}
