package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	feedCoverW  = 80
	feedQueueW  = 84 // 行尾下载那一格：放得下「下载中 100%」
	feedCoverH  = 120
	feedPad     = 12
	feedRowH    = feedCoverH + 2*feedPad
	feedCoverR  = 8
	feedItemR   = feedCoverR + feedPad
	feedGapX    = 24
	feedGapY    = 4
	feedStackUp = 8   // 多话叠层顶部预留高度
	feedCellMin = 396 // 保证默认窗口排两列
	feedColsMax = 3   // 上限三列，避免大屏过碎
)

// from == -1 表示第 day 天的日期标题；否则为该天 [from, to) 项组成的一排。
type feedLine struct{ day, from, to int }

func feedLayout(sizes []int, cols int) []feedLine {
	var out []feedLine
	for d, n := range sizes {
		out = append(out, feedLine{day: d, from: -1})
		for i := 0; i < n; i += cols {
			out = append(out, feedLine{day: d, from: i, to: min(i+cols, n)})
		}
	}
	return out
}

func feedColsFor(w float32) int {
	return min(feedColsMax, max(1, int((w+feedGapX)/(feedCellMin+feedGapX))))
}

func feedCols(box ui.Element) int {
	if w := box.LayoutBounds().W - pageLeft - shelfRight; w > 0 {
		return feedColsFor(w)
	}
	return 2
}

// 顶端对齐，避免同排展开多话时牵连邻格拉高；末排不足补齐占位以保持等宽。
func feedRow(line feedLine, cols int, cell func(i int)) {
	ui.Row().Style(style.Gap(feedGapX), style.Padding(0, shelfRight, feedGapY, pageLeft), style.Align(style.Start)).Children(func() {
		for k := 0; k < cols; k++ {
			if i := line.from + k; i < line.to {
				cell(i)
			} else {
				ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
			}
		}
	})
}

// 外框不设内边距而放到 feedHead 上，确保空占位格与内容格等宽。
func feedCell(key any) ui.Element {
	return ui.Column().Key(key).Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
}

func feedHead(e ui.Element) ui.Element {
	panic(unported("feed.go:feedHead"))
}

// slot 区分同一作品出现在不同天时的具体格子，用于封面飞行动画定位。
func (a *app) feedCover(m *manga, section, slot string) {
	unported("feed.go:app.feedCover")
}

func (a *app) feedStack(m *manga, n int, section, slot string) {
	unported("feed.go:app.feedStack")
}

// 未读项不加粗（与网页版不同），靠圆点和字色区分。
func feedTitle(title string, muted bool) {
	unported("feed.go:feedTitle")
}

func feedLine2(s string, strong bool) {
	unported("feed.go:feedLine2")
}

func feedMeta(s string) {
	c := ui.Current()
	// TODO(mygo 1.0): .TextColor(faintText(c.Theme())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(faintText(c.Theme())), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
}

func joinDot(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}
