package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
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
	rank := map[backend.DownloadState]int{}
	for i, g := range downloadGroups {
		rank[g.state] = i
	}
	rows := slices.Clone(q.queue)
	slices.SortStableFunc(rows, func(x, y download) int { return cmp.Compare(rank[x.state], rank[y.state]) })
	open := len(rows) - q.counts()[backend.DownloadFinished]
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
		action: func() {
			homeAllButton("dlAll", m.HomeGoDownloads(), func() { a.goTo(sectionDownload) })
		},
		body: func() {
			ui.Row().Style(s.Gap(homeDLColGap-2*homeDLPadX), s.Margin(0, -homeDLPadX), s.Align(s.Start)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for k := range cols {
					// TODO(mygo 1.0): .Width(colW + 2*homeDLPadX) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Column().Style(s.Width(colW+2*homeDLPadX), s.Gap(homeDLRowGap)).Children(func() {
						for _, d := range shown[k*homeDLPerCol : min((k+1)*homeDLPerCol, len(shown))] {
							a.homeDownloadRow(q, d)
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
	case backend.DownloadDownloading:
		if !q.running {
			return m.HomeDownloadPaused(), pct
		}
		return strconv.Itoa(int(pct*100)) + "%", pct
	case backend.DownloadFinished:
		return m.HomeDownloadJustFinished(), 1
	case backend.DownloadFailed:
		return m.HomeDownloadFailed(), 0
	}
	return m.HomeDownloadQueued(), 0
}

func (a *app) homeDownloadRow(q *downloads, d download) {
	c := ui.Current()
	t := c.Theme()
	msgs := locales.In(c.Locale())
	m := a.strayFrom(a.mangaRef(d.manga, d.title, d.cover), d.source)
	state, pct := homeDownloadState(msgs, q, d)
	sub := d.name
	if d.state == backend.DownloadDownloading && d.pages > 0 {
		sub += msgs.HomeDownloadProgress(int(float64(pct)*float64(d.pages)), d.pages)
	}
	slot := "dl:" + strconv.Itoa(d.chapter)
	row := ui.Row().Key(slot).Style(s.Height(homeDLRowH), s.Padding(6, homeDLPadX), s.Gap(12), s.Radius(rowR), s.Align(s.Center)).Focusable().
		Label(msgs.HomeDownloadRowLabel(d.title, d.name, state))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() || row.FocusWithin() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(rowHover)
	}
	var from ui.Rect
	row.Children(func() {
		cover := ui.Box().Size(33, 44).Style(s.NoShrink(true), s.Radius(miniR), s.Overflow(s.Clip), s.Background(s.Palette.Surface))
		cover.Children(func() {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			a.coverArt(cover, m, row.Hovered())
		})
		from = cover.Bounds()
		a.flyingTo(m, false, slot, cover, coverShadow{})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Baseline)).Children(func() {
				ui.Text(d.title).Style(s.FontSize(fontBody), s.FontWeight(600), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Text(state).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
			})
			ui.Text(sub).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true), s.MinWidth(0))
			fill := s.Palette.Text
			if d.state == backend.DownloadDownloading && !q.running {
				fill = s.Palette.TextMuted
			}
			ui.Row().Style(s.Height(3), s.Radius(1.5), s.Overflow(s.Clip), s.Background(trackColor(t))).Children(func() {
				// TODO(mygo 1.0): .Grow(pct) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Grow(pct), s.Basis(0), s.Height(3), s.Background(fill))
				// TODO(mygo 1.0): .Grow(1 - pct) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Grow(1-pct), s.Basis(0))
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
