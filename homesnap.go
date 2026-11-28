package main

import (
	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// 首页快照：继续阅读（最近阅读记录和账号 id）、本周更新、阅读统计各存一份，取到最新的就存。
// 首页第一次打开时先按它们显示，同时发出的查询取回后替换；三份各自独立，哪份最新的先到哪份就不用快照。
// 登录、退出登录、换服务端时整个快照目录删掉，读回来的一定是同一个账号的。
const (
	homeRecentSnapName = "home/recent"
	homeWeekSnapName   = "home/week"
	homeStatsSnapName  = "home/stats"
	homeSnapFormat     = "1"
)

func homeSnapVersion(op string) string { return queryVersion(op) + "." + homeSnapFormat }

type homeRecentSnap struct {
	User   *int                     `json:"user"` // nil：没查到账号，不按隐藏记录筛
	Recent *api.RecentReadsResponse `json:"recent"`
}

type homeWeekSnap struct {
	Start int64                `json:"start"`
	AsOf  int64                `json:"asOf"`
	Ups   []home.Update        `json:"ups"`
	Works map[int]weekWorkSnap `json:"works"`
}

type weekWorkSnap struct {
	Title  string `json:"title"`
	Cover  string `json:"cover"`
	Source string `json:"source"`
}

type homeStatsSnap struct {
	Reads []statReadSnap `json:"reads"`
}

type statReadSnap struct {
	home.StatRead
	Hides []hideSnap `json:"hides,omitempty"`
}

type hideSnap struct {
	Key string `json:"key"`
	At  int64  `json:"at"`
}

func (a *app) saveHomeRecent(user *int, r *api.RecentReadsResponse) {
	s := homeRecentSnap{Recent: r}
	if user != nil {
		id := *user
		s.User = &id
	}
	a.saveSnap(homeRecentSnapName, homeSnapVersion(api.RecentReads_Operation), s)
}

// works 是这次取到的作品资料，不是 homeWeek.works：后者界面线程还会往里加。
func (a *app) saveHomeWeek(start, asOf int64, ups []home.Update, works map[int]weekWork) {
	if ups == nil {
		ups = []home.Update{} // 本周没有更新也是取到了，nil 留给读不出的旧文件
	}
	s := homeWeekSnap{Start: start, AsOf: asOf, Ups: ups, Works: make(map[int]weekWorkSnap, len(works))}
	for id, x := range works {
		s.Works[id] = weekWorkSnap{x.title, x.cover, x.source}
	}
	a.saveSnap(homeWeekSnapName, homeSnapVersion(api.WeekUpdates_Operation), s)
}

func (a *app) saveHomeStats(reads []statRead) {
	s := homeStatsSnap{Reads: make([]statReadSnap, len(reads))}
	for i, r := range reads {
		s.Reads[i].StatRead = r.StatRead
		for _, h := range r.hides {
			s.Reads[i].Hides = append(s.Reads[i].Hides, hideSnap{h.key, h.at})
		}
	}
	a.saveSnap(homeStatsSnapName, homeSnapVersion(api.ReadStats_Operation), s)
}

// showHomeSnap 在首页刚建出来、查询已经发出后调用。
func (a *app) showHomeSnap(p *homePage) {
	if a.snaps == nil {
		return
	}
	snaps, server := a.snaps, a.server
	a.later(func() func() {
		var recent homeRecentSnap
		var week homeWeekSnap
		var stats homeStatsSnap
		hasRecent := snaps.Load(homeRecentSnapName, server, homeSnapVersion(api.RecentReads_Operation), &recent) &&
			recent.Recent != nil && recent.Recent.Chapters.Nodes != nil
		hasWeek := snaps.Load(homeWeekSnapName, server, homeSnapVersion(api.WeekUpdates_Operation), &week) && week.Ups != nil
		hasStats := snaps.Load(homeStatsSnapName, server, homeSnapVersion(api.ReadStats_Operation), &stats) && stats.Reads != nil
		return func() {
			if a.homePage != p {
				return
			}
			if hasRecent {
				a.applyHomeRecent(p, recent)
			}
			if hasWeek {
				a.applyHomeWeek(p, week)
			}
			if hasStats {
				a.applyHomeStats(p, stats)
			}
		}
	})
}

func (a *app) applyHomeRecent(p *homePage, s homeRecentSnap) {
	if p.recent != nil {
		return
	}
	if p.user == nil {
		p.user = s.User
	}
	p.recent, p.loaded = s.Recent, true
	a.fillHome(p)
}

// 起点（周或月初）对不上的不用：跨了周、或月历的开关变了，按它排出来的日子是错的。
func (a *app) applyHomeWeek(p *homePage, s homeWeekSnap) {
	w := &p.week
	if w.loaded || s.Start != w.want || s.AsOf != w.asOf {
		return
	}
	for id, x := range s.Works {
		if _, ok := w.works[id]; !ok {
			w.work(id, x.Title, x.Cover, x.Source)
		}
	}
	w.ups, w.start, w.loaded = s.Ups, s.Start, true
	w.rev++
}

// 不动 st.gen：homeLazy 照样发出最新的统计查询。
func (a *app) applyHomeStats(p *homePage, s homeStatsSnap) {
	st := &p.stats
	if st.loaded {
		return
	}
	reads := make([]statRead, len(s.Reads))
	for i, r := range s.Reads {
		reads[i].StatRead = r.StatRead
		for _, h := range r.Hides {
			reads[i].hides = append(reads[i].hides, hideMark{h.Key, h.At})
		}
	}
	st.reads, st.loaded, st.enterAt = reads, true, a.now
	st.rev++
}
