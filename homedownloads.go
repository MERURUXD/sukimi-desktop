package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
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
	panic(unported("homedownloads.go:app.downloadsBlock"))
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
	unported("homedownloads.go:app.homeDownloadRow")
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
