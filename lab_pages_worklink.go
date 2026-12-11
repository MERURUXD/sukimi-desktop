package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 作品来源与关联：来源列表、单来源时的同名候选、跨图源搜索的结果，以及加入书库时的同名面板。
// 用虚构作品在内存里搭，画法与详情页、同名面板同一套；这些作品不在宿主的书库里，点了不会写服务端。
type labWorkLinkData struct {
	multi, single, search *detail
	same                  *libraryAddition
}

const labWorkLinkBaseID = 993001

func (l *labState) workLinkData() *labWorkLinkData {
	if l.workLinks != nil {
		return l.workLinks
	}
	a := l.host
	ref := func(k int, title, source string, total int) *manga {
		// 带上虚构的封面路径：来源行按服务端成员重建条目时，有路径才沿用这张封面
		m := &manga{id: labWorkLinkBaseID + k, title: title, sourceName: source, total: total, path: "/lab/work/" + strconv.Itoa(k), requested: true,
			hue: labChartWorks[k%len(labChartWorks)].hue, sat: 0.6, tinted: true, image: l.sampleCovers[k%len(l.sampleCovers)]}
		if a.strays == nil {
			a.strays = map[int]*manga{}
		}
		a.strays[m.id] = m
		return m
	}
	sum := func(m *manga, unread int) backend.Manga {
		return backend.Manga{ID: m.id, Title: m.title, SourceName: m.sourceName, Cover: m.path, Chapters: m.total, Unread: unread}
	}
	ld := &labWorkLinkData{}

	// 三个来源的作品：正在看的是第二个，首选是第一个
	sea, sky, moon := ref(0, "星海旅团", "青空漫画", 96), ref(1, "星海旅團", "竹林书屋", 88), ref(2, "星海旅团（全彩版）", "月見書房", 40)
	ld.multi = &detail{m: sky}
	ld.multi.work = &workDetail{supported: true, checked: true, others: map[int]*detail{}, linked: map[int]bool{},
		work: backend.Work{ID: 1, PrimaryMangaID: sea.id, MangaIDs: []int{sea.id, sky.id, moon.id}}}
	ld.multi.work.members = []backend.Manga{sum(sea, 12), sum(sky, 4), sum(moon, 0)}

	// 只有一个来源：书库里有一部繁简同名的
	rain := ref(3, "雨夜邮差", "青空漫画", 52)
	ld.single = &detail{m: rain, source: rain.sourceName}
	ld.single.work = &workDetail{supported: true, checked: true, others: map[int]*detail{}, linked: map[int]bool{}}

	// 跨图源搜索：同名的排最前，其余按图源分组；有一部刚关联上，一个图源没搜成
	ld.search = &detail{m: rain, source: rain.sourceName}
	found := []*manga{ref(4, "雨夜郵差", "竹林书屋", 50), ref(5, "雨夜邮差！", "MangaHarbor", 0), ref(6, "雨夜邮差 外传", "竹林书屋", 6), ref(7, "雨夜的邮差先生", "竹林书屋", 0)}
	ld.search.work = &workDetail{supported: true, checked: true, others: map[int]*detail{}, linked: map[int]bool{found[1].id: true}}
	ld.search.work.link = &workLinkSearch{q: rain.title, spellings: []string{rain.title, "雨夜郵差"}, currentID: "1", hits: []*searchHit{
		{src: source{id: "2", name: "竹林书屋"}, state: searchOK, items: []*manga{found[0], found[2], found[3]}, inLib: map[int]bool{found[0].id: true}},
		{src: source{id: "3", name: "MangaHarbor"}, state: searchOK, items: []*manga{found[1]}, inLib: map[int]bool{}},
		{src: source{id: "5", name: "月見書房"}, state: searchFail, inLib: map[int]bool{}},
		{src: source{id: "1", name: "青空漫画"}, state: searchNone, inLib: map[int]bool{}},
	}}

	// 加入书库时遇到书库里繁简同名的一部
	fresh := ref(8, "鐘樓之海", "竹林书屋", 30)
	ld.same = &libraryAddition{target: fresh, phase: libraryAddConfirm, matches: []*manga{ref(9, "钟楼之海", "青空漫画", 64)}, works: true}
	ld.same.pick = ld.same.matches[0].id

	l.workLinks = ld
	return ld
}

func (l *labState) workLinkSpecimens() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a, ld := l.host, l.workLinkData()
	panel := func(body func()) {
		ui.Column().Style(s.Width(460), s.AlignSelf(s.Start), s.Gap(8)).Children(body)
	}
	l.labSpecimen(m.LabWorkSourcesMulti(), "workSourcesView · workSourceRow", func() {
		panel(func() { a.workSourcesView(ld.multi, m) })
	})
	l.labSpecimen(m.LabWorkSourcesSingle(), "workSourceRow · workCandidateRow · workAddRow", func() {
		d := ld.single
		panel(func() {
			workList(func() {
				a.workSourceRow(d, a.workCurrentSummary(d), m)
				workLinkLabel(m.WorkMaybeSame())
				a.workCandidateRow(d, ld.search.work.link.hits[0].items[0], m)
			})
			workAddRow(m.WorkSearchAll(), m.WorkSearchAllHint(), func() { l.logEvent("Work → " + m.WorkSearchAll()) })
		})
	})
	l.labSpecimen(m.LabWorkLinkResults(), "workLinkResults · workLinkRowView", func() {
		panel(func() {
			ui.Dynamic(func() {
				epoch.Get()
				a.workLinkResultsView(ld.search, m)
			})
		})
	})
	l.labSpecimen(m.LabSameTitleLink(), "sameTitleLinkBody · sameTitleChoiceRow", func() {
		t := ui.Untrack(c.Theme)
		panel(func() { a.sameTitleLinkBody(ld.same, m, t) })
	})
}
