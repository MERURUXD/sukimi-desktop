package main

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// labHomeData 是「首页小组件」页的示例数据：一份虚构书库（在读、好久没看、还没开始三组），
// 稍后再看的标记与一份下载队列，都按打开 Lab 当天生成。继续阅读的几种空状态各用一份首页状态。
type labHomeData struct {
	day, year int
	works     []*manga

	page   *homePage // 在读：继续阅读、好久没看、随便看看共用
	start  *homePage // 一部都还没读
	caught *homePage // 读过，但都读完了
	wait   *homePage // 最近阅读还没到

	contStyle int // 0 默认、1 票根
	contWidth int // 0 半宽、1 整宽、2 宽屏
	contState int // 0 在读、1 还没开始、2 都读完了、3 加载中
	staleIdx  int // 0 半宽、1 整宽
	laterIdx  int
	randomIdx int
	dlIdx     int // 0 半宽、1 整宽、2 已暂停
}

const labHomeBaseID = 991001

// labHomeWorks：前 5 部在读，接着 7 部好久没看，最后 9 部还没开始；标题都是虚构的。
var labHomeWorks = []struct {
	title, author string
	hue           float32
}{
	{"葬送的上下文", "山野 灯", 214}, {"星屑食堂", "早川 汐", 28}, {"雨夜邮差", "桐生 遥", 196},
	{"钟楼之海", "白石 凪", 168}, {"白昼观测员", "森 真昼", 48},
	{"猫町物语", "七海 栞", 330}, {"第七书房", "朝雾 圭", 262}, {"逆光少年", "久远 光", 8},
	{"旧港灯塔", "柚木 澪", 190}, {"纸飞机与夏天", "日向 葵", 120}, {"银河铁道修理工", "星野 卓", 240}, {"深夜便利店", "宫下 律", 300},
	{"风铃坂", "千早 歌", 150}, {"潮汐图书馆", "水无月 渚", 182}, {"橘子汽水", "夏目 柑", 34}, {"迷途的人偶师", "雾岛 雫", 280},
	{"晴空邮局", "青井 空", 205}, {"花见小路", "樱庭 雅", 345}, {"极光之下", "北原 曙", 160}, {"栗子林", "秋山 实", 22},
	{"月读书店", "月岛 静", 250},
}

func (l *labState) homeCards() *labHomeData {
	a := l.host
	now := a.now
	if h := l.homeData; h != nil && h.day == now.YearDay() && h.year == now.Year() {
		return h
	}
	h := &labHomeData{day: now.YearDay(), year: now.Year()}
	if old := l.homeData; old != nil {
		h.contStyle, h.contWidth, h.contState = old.contStyle, old.contWidth, old.contState
		h.staleIdx, h.laterIdx, h.randomIdx, h.dlIdx = old.staleIdx, old.laterIdx, old.randomIdx, old.dlIdx
	}
	day := int64(86400)
	ts := now.Unix()
	for i, w := range labHomeWorks {
		m := &manga{id: labHomeBaseID + i, title: w.title, author: w.author, hue: w.hue, sat: 0.6, tinted: true,
			image: l.sampleCovers[i%len(l.sampleCovers)], source: "Sukimi Lab", sourceName: "Sukimi Lab",
			total: 24 + i*7%40, status: backend.StatusOngoing}
		switch {
		case i < 5: // 在读：最近几天读过
			m.read, m.everRead, m.unread = ts-int64(i)*day/2-3600, true, 3+i*2
			m.readName = "第 " + strconv.Itoa(12+i*3) + " 话"
		case i < 12: // 好久没看：最后一次读在两周以前
			m.read, m.everRead, m.unread = ts-int64(18+(i-5)*23)*day, true, 2+(i-5)*3
			m.readName = "第 " + strconv.Itoa(5+(i-5)*4) + " 话"
		default: // 还没开始
			m.unread = m.total
		}
		h.works = append(h.works, m)
	}
	a.mangas = h.works

	h.page = labHomePage(now, h.works[:5])
	h.start = &homePage{seed: "lab", loaded: true}
	h.caught = &homePage{seed: "lab", loaded: true, anyRead: true}
	h.wait = &homePage{seed: "lab"}

	// 稍后再看：混着好久没看和还没开始的，按加入时间倒序排
	user := 0
	a.marks.user = &user
	if a.marks.values == nil {
		a.marks.values = map[string]string{}
	}
	if a.marks.loads == nil {
		a.marks.loads = map[string]*markLoad{}
	}
	a.marks.loads[marks.Later] = &markLoad{ok: true}
	a.laterList.items = nil
	for k, i := range []int{13, 7, 16, 9, 19, 14, 11, 20} {
		m := h.works[i]
		a.marks.values[marks.Key(marks.Later, m.id)] = strconv.FormatInt(ts-int64(k*k+1)*day/2, 10)
		a.laterList.items = append(a.laterList.items, m)
	}
	a.marks.rev++

	a.downloads = &downloads{queue: labDownloadQueue(h.works), running: true, loaded: true}
	l.homeData = h
	return h
}

// labHomePage 用最近阅读的原始结果走一遍 fill，继续阅读、也在读、这一周的阅读都按真实规则排出来。
func labHomePage(now time.Time, reading []*manga) *homePage {
	p := &homePage{seed: "lab", loaded: true}
	ts := now.Unix()
	var nodes []backend.Read
	for i, m := range reading {
		read := m.read
		ch := backend.Chapter{ID: m.id*100 + 12 + i*3, Name: m.readName, Number: float64(12 + i*3), Pages: 18 + i*4}
		ch.LastReadAt = read
		var next *backend.Chapter
		switch i % 3 {
		case 0: // 读到一半
			ch.LastPage = 6 + i*2
		case 1: // 读完这一话，接下一话
			ch.Read, ch.LastPage = true, ch.Pages-1
			next = &backend.Chapter{ID: ch.ID + 1, Name: "第 " + strconv.Itoa(13+i*3) + " 话", Number: float64(13 + i*3), Pages: 22}
		default: // 页数还不知道
			ch.Pages, ch.LastPage = 0, 9
		}
		nodes = append(nodes, backend.Read{
			Chapter: ch, FirstUnread: next,
			Manga: backend.Manga{ID: m.id, Title: m.title, Author: m.author, SourceID: m.source, SourceName: m.sourceName,
				Status: m.status, Unread: m.unread, InLibrary: true},
		})
	}
	p.recent = nodes
	p.fill(nodes, false, ts)
	return p
}

// labDownloadQueue 排出下载队列的四种状态：失败、下载中、排队、刚下完。
func labDownloadQueue(works []*manga) []download {
	var q []download
	add := func(i int, n int, state backend.DownloadState, progress float64) {
		m := works[i]
		q = append(q, download{chapter: m.id*100 + n, manga: m.id, title: m.title, source: m.source,
			name: "第 " + strconv.Itoa(n) + " 话", pages: 20 + n%9, progress: progress, state: state})
	}
	add(2, 31, backend.DownloadDownloading, 0.62)
	add(0, 48, backend.DownloadDownloading, 0.18)
	add(6, 9, backend.DownloadFailed, 0)
	add(3, 27, backend.DownloadQueued, 0)
	add(3, 28, backend.DownloadQueued, 0)
	add(14, 1, backend.DownloadQueued, 0)
	add(14, 2, backend.DownloadQueued, 0)
	add(1, 22, backend.DownloadFinished, 1)
	add(9, 6, backend.DownloadQueued, 0)
	return q
}

// homeCardsPage 展示首页的其余小组件：继续阅读（两种样式、三档宽度、空和载入状态）、好久没看、稍后再看、随便看看、下载。
// 卡片都调业务里的同一批函数，封面会打开详情，Lab 没连服务端，卡片内容按首页编辑模式的做法不接指针。
func (l *labState) homeCardsPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	h := l.homeCards()
	a := l.host
	canvas := kitTokens().Canvas

	l.labSpecimenOn(canvas, homeModuleTitle(m, "continue"), "continueBlock · contCard · contTicket · contEmpty", func() {
		ui.Row().Style(s.Gap(12), s.Wrap(true), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&h.contStyle, m.LabHomeStylePlain(), m.LabHomeStyleTicket())
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&h.contWidth, m.LabChartsHalf(), m.LabChartsFull(), m.LabChartsWide())
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&h.contState, m.LabHomeReading(), m.LabHomeNotStarted(), m.LabHomeCaughtUp(), m.LabChartsLoading())
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.LabHomeNextWork()).Disabled(h.contState != 0).OnClick(func() {
				h.page.cur = (h.page.cur + 1) % max(len(h.page.reads), 1)
				l.logEvent(m.LabHomeNextWork())
			})
		})
		// 样式存在首页布局里；Lab 的宿主不保存配置，按选中的样式改就行
		if a.cfg.Home.Style == nil {
			a.cfg.Home.Style = map[string]string{}
		}
		a.cfg.Home.Style["continue"] = contStyles[h.contStyle].id
		p := [...]*homePage{h.page, h.start, h.caught, h.wait}[h.contState]
		l.labHomeCard("continue", p, h.contWidth, true)
		l.chartsInertNote()
	})

	l.labSpecimenOn(canvas, homeModuleTitle(m, "stale"), "staleBlock · homeTileRow · homeCoverTile", func() {
		ui.Row().Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&h.staleIdx, m.LabChartsHalf(), m.LabChartsFull())
		})
		l.labHomeCard("stale", h.page, h.staleIdx, true)
	})

	l.labSpecimenOn(canvas, homeModuleTitle(m, "later"), "laterBlock · markTimes · homeAllButton", func() {
		ui.Row().Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&h.laterIdx, m.LabChartsHalf(), m.LabChartsFull())
		})
		l.labHomeCard("later", h.page, h.laterIdx, true)
	})

	l.labSpecimenOn(canvas, homeModuleTitle(m, "random"), "randomBlock · PickBatch · homeSwapAnim", func() {
		ui.Row().Style(s.Gap(12), s.Wrap(true), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&h.randomIdx, m.LabChartsHalf(), m.LabChartsFull())
			// 卡片标题行里的「换一批」跟着内容不接指针，这里放一个同样只加批次号的按钮
			// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
			softButton(m.HomeRandomNewBatchShort()).OnClick(func() {
				h.page.batch++
				l.logEvent(m.HomeRandomNewBatch())
			})
		})
		l.labHomeCard("random", h.page, h.randomIdx, true)
	})

	l.labSpecimenOn(canvas, homeModuleTitle(m, "downloads"), "downloadsBlock · homeDownloadRow · homeDownloadState", func() {
		ui.Row().Children(func() {
			// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
			capsuleTabs(&h.dlIdx, m.LabChartsHalf(), m.LabChartsFull(), m.LabHomePaused())
		})
		a.downloads.running = h.dlIdx != 2
		l.labHomeCard("downloads", h.page, min(h.dlIdx, 1), true)
	})
}
