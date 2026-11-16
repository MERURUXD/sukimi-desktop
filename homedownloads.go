package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

const homeDownloads = 3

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
	// 任务数不涉及作品，照算全部
	if key := a.homeHideKey(); q.homeHide == nil || q.homeHideKey != key {
		q.homeHide, q.homeHideKey = map[int]bool{}, key
	}
	var shown []download
	for _, d := range rows {
		if len(shown) == homeDownloads {
			break
		}
		hidden, ok := q.homeHide[d.manga]
		if !ok {
			hidden = a.homeHidden(a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source))
			q.homeHide[d.manga] = hidden
		}
		if !hidden {
			shown = append(shown, d)
		}
	}
	if len(shown) == 0 {
		return homeBlock{}, false
	}
	rows = shown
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

// 文案对齐下载页 note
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

func (a *app) homeDownloadRow(c *ui.Context, q *downloads, d download) {
	t := c.Theme()
	m := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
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

// 首页下载模块和更新页的行尾进度用。与 openDownloads 不同，此处失败后下次切回仍会自动重取：
// 这两处都没有手动重试入口，避免数字与进度永久停在旧状态。
func (a *app) watchQueue() {
	if a.downloads == nil {
		a.downloads = &downloads{}
	}
	if q := a.downloads; !q.polling && !q.loading && q.command == nil {
		a.loadDownloads()
	}
}

// 仅在首页下载模块实际可见时轮询；窗口最小化或隐入托盘期间暂停。
func (a *app) homeWantsQueue() bool {
	return a.section == sectionHome && a.reader == nil && !a.awayState.away && a.homeShows("downloads")
}

func (a *app) updatesWantQueue() bool {
	return a.section == sectionUpdate && a.reader == nil && !a.awayState.away
}
