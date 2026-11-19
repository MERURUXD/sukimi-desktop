package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 一列 4 行正好占满正文 250 高；卡片够宽就分几列，先竖着排满一列再排下一列。
const (
	homeDLRowH   = 59
	homeDLRowGap = 4
	homeDLPerCol = 4
	homeDLColGap = 24
	homeDLColMin = 340
	homeDLColMax = 480
	homeDLPadX   = 10 // 行的悬停底伸出内容区，文字仍和标题对齐
)

// 宽 w 的内容区最多能分几列。
func homeDLFit(w float32) int {
	return max(1, int((w+homeDLColGap)/(homeDLColMin+homeDLColGap)))
}

// 不多于 rows 行需要的列数，列宽平分但不超过 homeDLColMax，靠左排。
func homeDLCols(w float32, rows int) (int, float32) {
	n := min(homeDLFit(w), max(1, (rows+homeDLPerCol-1)/homeDLPerCol))
	return n, min(homeDLColMax, (w-homeDLColGap*float32(n-1))/float32(n))
}

func (a *app) downloadsBlock(_ *homePage, w float32) (homeBlock, bool) {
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
		if len(shown) == homeDLFit(w)*homeDLPerCol {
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
	cols, colW := homeDLCols(w, len(shown))
	m := a.messages()
	meta := m.HomeDownloadTasks(open)
	if !q.running {
		meta += " · " + m.HomeDownloadPaused()
	}
	return homeBlock{
		meta: meta,
		action: func(c *ui.Context) {
			homeAllButton(c, "dlAll", m.HomeGoDownloads(), func() { a.section = sectionDownload })
		},
		body: func(c *ui.Context) {
			ui.Row(c).Gap(homeDLColGap-2*homeDLPadX).Margin(0, -homeDLPadX).AlignItems(ui.Start).Children(func() {
				for k := range cols {
					ui.Column(c).Width(colW + 2*homeDLPadX).Gap(homeDLRowGap).Children(func() {
						for _, d := range shown[k*homeDLPerCol : min((k+1)*homeDLPerCol, len(shown))] {
							a.homeDownloadRow(c, q, d)
						}
					})
				}
			})
		},
	}, true
}

// 文案对齐下载页 note
func homeDownloadState(m locales.Messages, q *downloads, d download) (string, float32) {
	pct := float32(min(max(d.progress, 0), 1))
	switch d.state {
	case api.DownloadStateDownloading:
		if !q.running {
			return m.HomeDownloadPaused(), pct
		}
		return strconv.Itoa(int(pct*100)) + "%", pct
	case api.DownloadStateFinished:
		return m.HomeDownloadJustFinished(), 1
	case api.DownloadStateError:
		return m.HomeDownloadFailed(), 0
	}
	return m.HomeDownloadQueued(), 0
}

func (a *app) homeDownloadRow(c *ui.Context, q *downloads, d download) {
	t := c.Theme()
	msgs := locales.In(c.Locale())
	m := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
	state, pct := homeDownloadState(msgs, q, d)
	sub := d.name
	if d.state == api.DownloadStateDownloading && d.pages > 0 {
		sub += msgs.HomeDownloadProgress(int(float64(pct)*float64(d.pages)), d.pages)
	}
	slot := "dl:" + strconv.Itoa(d.chapter)
	row := ui.Row(c.Key(slot)).Height(homeDLRowH).Padding(6, homeDLPadX).Gap(12).Radius(rowR).AlignItems(ui.Center).Focusable().
		Label(msgs.HomeDownloadRowLabel(d.title, d.name, state))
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
		a.flyingTo(m, false, slot, cover, coverShadow{})
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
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
