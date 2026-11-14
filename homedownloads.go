package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

// 首页「下载」：服务端下载队列的前几话，有没下完的才出现。数据就是下载页那份（a.downloads），
// 首页露着这个模块时也接着轮询（scheduleDownloads）。
const homeDownloads = 3 // 最多几行，同设计稿

// downloadsBlock：没下完的（下载中、排队、失败）在前，按下载页的分组顺序；还有空行再放服务端还留在队列里的已下完。
func (a *app) downloadsBlock(_ *homePage, _ float32) (homeBlock, bool) {
	q := a.downloads
	if q == nil || !q.loaded {
		return homeBlock{}, false
	}
	rank := map[api.DownloadState]int{}
	for i, g := range downloadGroups {
		rank[g.state] = i
	}
	rows := slices.Clone(q.queue)
	slices.SortStableFunc(rows, func(x, y download) int { return cmp.Compare(rank[x.state], rank[y.state]) })
	open := len(rows) - q.counts()[api.DownloadStateFinished]
	if open == 0 {
		return homeBlock{}, false
	}
	rows = rows[:min(homeDownloads, len(rows))]
	return homeBlock{
		meta: strconv.Itoa(open) + " 个任务",
		action: func(c *ui.Context) {
			homeAllButton(c, "dlAll", "去下载页", func() { a.section = sectionDownload })
		},
		body: func(c *ui.Context) {
			ui.Column(c).Gap(4).Margin(-4, -10, 0, -10).Children(func() {
				for _, d := range rows {
					a.homeDownloadRow(c, q, d)
				}
			})
		},
	}, true
}

// homeDownloadState 是一行右边的字和进度条填到哪：措辞同下载页（note）。
func homeDownloadState(q *downloads, d download) (string, float32) {
	pct := float32(min(max(d.progress, 0), 1))
	switch d.state {
	case api.DownloadStateDownloading:
		if !q.running {
			return "已暂停", pct
		}
		return strconv.Itoa(int(pct*100)) + "%", pct
	case api.DownloadStateFinished:
		return "刚下完", 1
	case api.DownloadStateError:
		return "下载失败", 0
	}
	return "排队中", 0
}

// homeDownloadRow 是一话：迷你封面、书名和状态、话名（下载中带页数）、进度条。只有悬停底色，不加框。
// 点了进那部的详情，封面从这里飞进去。
func (a *app) homeDownloadRow(c *ui.Context, q *downloads, d download) {
	t := c.Theme()
	m := a.mangaRef(d.manga, d.title, d.cover)
	state, pct := homeDownloadState(q, d)
	sub := d.name
	if d.state == api.DownloadStateDownloading && d.pages > 0 {
		sub += " · " + strconv.Itoa(int(float64(pct)*float64(d.pages))) + " / " + strconv.Itoa(d.pages) + " 页"
	}
	slot := "dl:" + strconv.Itoa(d.chapter)
	row := ui.Row(c.Key(slot)).Padding(8, 10).Gap(12).Radius(10).AlignItems(ui.Center).Focusable().
		Label(d.title + "，" + d.name + "，" + state)
	if row.Hovered() || row.FocusWithin() {
		row.Background(rowHover)
	}
	var from ui.Rect
	row.Children(func() {
		cover := ui.Box(c).Size(33, 44).Shrink(0).Radius(miniR).Clip().Background(t.Surface).Children(func() {
			if img := a.cover(m); img != nil {
				a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, row.Hovered())
			}
		})
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover)
		ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, d.title).FontSize(fontBody).FontWeight(600).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, state).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Shrink(0)
			})
			ui.Text(c, sub).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
			fill := t.Text
			if d.state == api.DownloadStateDownloading && !q.running {
				fill = t.TextMuted
			}
			ui.Row(c).Height(3).Radius(1.5).Clip().Background(trackColor(t)).Children(func() {
				ui.Box(c).Grow(pct).Basis(0).Height(3).Background(fill)
				ui.Box(c).Grow(1 - pct).Basis(0)
			})
		})
	})
	row.OnClick(func() { a.openDetailFromCover(m, sectionHome, feedFlight{slot: slot, from: from, r: miniR}) })
}

// homeQueue 在首页露着下载模块时取队列。和 openDownloads 不同，上次取坏了也照样再取：
// 首页没有「重试载入」，不重取的话模块和侧栏的数字就一直停在取坏之前。
func (a *app) homeQueue() {
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	if q := a.downloads; !q.polling && !q.loading && q.command == nil {
		a.loadDownloads()
	}
}

// homeWantsQueue：首页正露着下载模块，下载队列要接着轮询。窗口藏到托盘、最小化时不算露着，回来那一帧再取。
func (a *app) homeWantsQueue() bool {
	return a.section == sectionHome && a.reader == nil && !a.awayState.away && a.homeShows("downloads")
}
