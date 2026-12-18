package app

import (
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// labHomeData supplies a fictional library with in-progress, stale, and unstarted works, plus Read Later marks and a download queue.
// Anchor fixtures to the day the lab opens, with separate Home state for each Continue Reading empty state.
type labHomeData struct {
	day, year int
	works     []*manga

	page   *homePage // Active reading shared by Continue Reading, Stale, and Random Picks.
	start  *homePage // No works started.
	caught *homePage // All previously read works are complete.
	wait   *homePage // Recent Reads has not loaded yet.

	contStyle int // 0 for the default style, 1 for the ticket.
	contWidth int // 0 for half width, 1 for full width, and 2 for widescreen.
	contState int // 0 for reading, 1 for not started, 2 for all finished, and 3 for loading.
	staleIdx  int // 0 for half width, 1 for full width.
	laterIdx  int
	randomIdx int
	dlIdx     int // 0 for half width, 1 for full width, and 2 for paused.
}

const labHomeBaseID = 991001

// labHomeWorks creates five in-progress, seven stale, and nine unstarted fictional works.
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
		case i < 5: // In progress: read within the last few days.
			m.read, m.everRead, m.unread = ts-int64(i)*day/2-3600, true, 3+i*2
			m.readName = "第 " + strconv.Itoa(12+i*3) + " 话"
		case i < 12: // Stale: last read at least two weeks ago.
			m.read, m.everRead, m.unread = ts-int64(18+(i-5)*23)*day, true, 2+(i-5)*3
			m.readName = "第 " + strconv.Itoa(5+(i-5)*4) + " 话"
		default: // Not started.
			m.unread = m.total
		}
		h.works = append(h.works, m)
	}
	a.mangas = h.works

	h.page = labHomePage(now, h.works[:5])
	h.start = &homePage{seed: "lab", loaded: true}
	h.caught = &homePage{seed: "lab", loaded: true, anyRead: true}
	h.wait = &homePage{seed: "lab"}

	// Read Later mixes stale and unstarted works in reverse order of when they were added.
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

// labHomePage runs fixture Recent Reads through fill so Continue Reading, other works, and Week use the production rules.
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
		case 0: // Mid-chapter.
			ch.LastPage = 6 + i*2
		case 1: // Completed this chapter; resume at the next.
			ch.Read, ch.LastPage = true, ch.Pages-1
			next = &backend.Chapter{ID: ch.ID + 1, Name: "第 " + strconv.Itoa(13+i*3) + " 话", Number: float64(13 + i*3), Pages: 22}
		default: // Page count is unknown.
			ch.Pages, ch.LastPage = 0, 9
		}
		nodes = append(nodes, backend.Read{
			Chapter: ch, FirstUnread: next,
			Manga: backend.Manga{ID: m.id, Title: m.title, Author: m.author, SourceID: m.source, SourceName: m.sourceName,
				Status: m.status, Unread: m.unread, InLibrary: true},
		})
	}
	p.recent = nodes
	p.fill(nodes, false, ts, func(id int) int { return id })
	return p
}

// labDownloadQueue creates failed, active, queued, and recently completed entries.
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

// homeCardsPage shows the remaining Home widgets, with Continue Reading styles, widths, and empty and loading cases.
// Use production card builders but ignore pointer input like Home editing because cover clicks require a connected backend.
func (l *labState) homeCardsPage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	h := l.homeCards()
	a := l.host
	canvas := kitTokens().Canvas
	// Tabs call touch; this page is not inside the Dynamic that reads epoch.
	ui.Dynamic(func() {
		epoch.Get()
		l.homeCardsBody(m, h, a, canvas)
	})
}

func (l *labState) homeCardsBody(m locales.Messages, h *labHomeData, a *app, canvas s.Color) {
	l.labSpecimenOn(canvas, homeModuleTitle(m, "continue"), "continueBlock · contCard · contTicket · contEmpty", func() {
		ui.Row().Style(s.Gap(12), s.Wrap(true), s.Align(s.Center)).Children(func() {
			capsuleTabs(&h.contStyle, m.LabHomeStylePlain(), m.LabHomeStyleTicket())
			capsuleTabs(&h.contWidth, m.LabChartsHalf(), m.LabChartsFull(), m.LabChartsWide())
			capsuleTabs(&h.contState, m.LabHomeReading(), m.LabHomeNotStarted(), m.LabHomeCaughtUp(), m.LabChartsLoading())
			softButton(m.LabHomeNextWork()).Disabled(h.contState != 0).OnClick(act(func() {
				h.page.cur = (h.page.cur + 1) % max(len(h.page.reads), 1)
				l.logEvent(m.LabHomeNextWork())
			}))
		})
		// Style lives in the Home layout. The lab host does not save preferences, so update the selected style directly.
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
			capsuleTabs(&h.staleIdx, m.LabChartsHalf(), m.LabChartsFull())
		})
		l.labHomeCard("stale", h.page, h.staleIdx, true)
	})

	l.labSpecimenOn(canvas, homeModuleTitle(m, "later"), "laterBlock · markTimes · homeAllButton", func() {
		ui.Row().Children(func() {
			capsuleTabs(&h.laterIdx, m.LabChartsHalf(), m.LabChartsFull())
		})
		l.labHomeCard("later", h.page, h.laterIdx, true)
	})

	l.labSpecimenOn(canvas, homeModuleTitle(m, "random"), "randomBlock · PickBatch · homeSwapAnim", func() {
		ui.Row().Style(s.Gap(12), s.Wrap(true), s.Align(s.Center)).Children(func() {
			capsuleTabs(&h.randomIdx, m.LabChartsHalf(), m.LabChartsFull())
			// The heading's reshuffle action is inert with the rest of the card; offer a separate button that increments the same batch counter.
			softButton(m.HomeRandomNewBatchShort()).OnClick(act(func() {
				h.page.batch++
				l.logEvent(m.HomeRandomNewBatch())
			}))
		})
		l.labHomeCard("random", h.page, h.randomIdx, true)
	})

	l.labSpecimenOn(canvas, homeModuleTitle(m, "downloads"), "downloadsBlock · homeDownloadRow · homeDownloadState", func() {
		ui.Row().Children(func() {
			capsuleTabs(&h.dlIdx, m.LabChartsHalf(), m.LabChartsFull(), m.LabHomePaused())
		})
		a.downloads.running = h.dlIdx != 2
		l.labHomeCard("downloads", h.page, min(h.dlIdx, 1), true)
	})
}
