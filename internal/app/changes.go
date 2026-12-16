package app

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// changeDelay 是收到第一条变更后攒多久再重读：一次操作常连发几条（标已读同时改作品与历史），
// 批量操作更多，攒一下只重读一回。测试中会调短。
var changeDelay = time.Second

// pendingChanges 是攒着还没重读的变更。
type pendingChanges struct {
	backend.Change
	armed bool
}

// changed 收下服务端说的变更。变更也包括这台自己写的：重读拿到的就是刚写进去的，
// 写到一半的由各处的修订号挡住旧数据（progressSnapshot 等）。
func (a *app) changed(ch backend.Change) {
	p := &a.changes
	p.Library = p.Library || ch.Library
	p.AllManga = p.AllManga || ch.AllManga
	p.Meta = p.Meta || ch.Meta
	p.Settings = p.Settings || ch.Settings
	p.Trackers = p.Trackers || ch.Trackers
	p.Sources = p.Sources || ch.Sources
	for _, id := range ch.Manga {
		if !slices.Contains(p.Manga, id) {
			p.Manga = append(p.Manga, id)
		}
	}
	if p.armed {
		return
	}
	p.armed = true
	gen := a.gen
	time.AfterFunc(changeDelay, func() {
		a.post(func() {
			if gen == a.gen {
				a.changes.armed = false
				a.applyChanges()
			}
		})
	})
}

// applyChanges 重读变了的、正显示着的，别的标成陈旧等打开时再取。
// 正在取的也要重取：途中那份可能是变之前的，各处的重读都会让它作废（版本号、again）。
// 阅读器开着时先压着：读的时候每翻一页都写进度，自己写的变更会接连回来；退出阅读器时再重读（leaveReader）。
func (a *app) applyChanges() {
	if a.screen == screenReader || a.changes.Change.IsZero() {
		return
	}
	ch := a.changes.Change
	a.changes.Change = backend.Change{}
	manga := ch.AllManga || len(ch.Manga) > 0
	if manga {
		changed := func(id int) bool { return ch.AllManga || slices.Contains(ch.Manga, id) }
		a.dropTallies(changed)
		for _, d := range a.liveDetails() {
			if changed(d.m.id) {
				d.stale = true
			}
		}
	}
	if ch.Library || manga || ch.Meta || ch.Settings {
		// 书库带着未读数、分类（含默认分类的设置）和分类标记
		a.loadLibrary()
		a.homeStale()
		if a.categoryManager != nil {
			a.loadCategoryManager()
		}
	}
	if ch.Meta {
		a.loadLibraryMarks(false)
	}
	if manga || ch.Meta {
		// 历史按章节标记隐藏，更新带已读
		if h := a.history; h != nil {
			h.stale = true
			if h.loading {
				h.gen++
				h.loading = false
			}
		}
		if u := a.updates; u != nil {
			u.stale = true
			if u.loading {
				u.gen++
				u.loading = false
			}
		}
	}
	// 切到别栏时详情留在原栏，回来不会重取，所以不管显示没显示都重取
	if d := a.detail; d != nil && (ch.AllManga || ch.Meta || slices.Contains(ch.Manga, d.m.id)) {
		// 页书签在章节标记里
		a.detailChanged(d)
		if t := a.trackingData().mangas[d.m.id]; t != nil && (t.loaded || t.loading) {
			a.loadMangaTracks(d.m.id)
		}
	}
	if d := a.detail; d != nil && d.work != nil && (ch.Library || ch.AllManga ||
		slices.Contains(ch.Manga, d.m.id) || slices.ContainsFunc(ch.Manga, func(id int) bool {
		return slices.Contains(d.work.work.MangaIDs, id)
	})) {
		a.refreshWorkDetail(d)
	}
	// 统一视图里已载入的其他成员：章节、进度与页书签（只有 Meta 的变更）变了都重取，
	// 不然之后写页书签会把别处刚加的覆盖掉
	if d := a.detail; d != nil && d.work != nil && (manga || ch.Meta) {
		a.membersChanged(d, func(id int) bool { return ch.AllManga || ch.Meta || slices.Contains(ch.Manga, id) })
	}
	if ch.Settings {
		a.loadAccountSettings()
	}
	if tr := a.trackingData(); ch.Trackers && (tr.loaded || tr.loading) {
		a.loadTrackers()
	}
	// 浏览页建过就一直留着（切走也在），图源与扩展列表只在建时取过：别的设备装卸插件、改图源设置后要重取
	if ch.Sources && a.browse != nil {
		a.loadSources()
		if a.admin() {
			a.loadExtensions()
		}
	}
}
