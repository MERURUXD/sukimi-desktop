package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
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
	return e.Height(feedRowH).Padding(0, 14, 0, feedPad).Gap(18).Radius(feedItemR).AlignItems(style.Center)
}

// slot 区分同一作品出现在不同天时的具体格子，用于封面飞行动画定位。
func (a *app) feedCover(m *manga, section, slot string) {
	c := ui.Current()
	cover := ui.ButtonBase().Key("cover").Label(locales.In(c.Locale()).FeedDetailsFor(m.title)).Tooltip(locales.In(c.Locale()).CommonViewDetails()).
		Size(feedCoverW, feedCoverH).Style(style.NoShrink(true), style.Radius(feedCoverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	show := cover.Hovered() || cover.Focused()
	cover.Children(func() { a.coverArt(cover, m, show) })
	from := cover.Bounds()
	a.flyingTo(m, false, slot, cover, coverShadow{})
	cover.OnClick(func() { a.openDetailFromCover(m, section, feedFlight{slot: slot, from: from, r: feedCoverR}) })
}

func (a *app) feedStack(m *manga, n int, section, slot string) {
	layer := func(inset, up float32, alpha float32) {
		fill := style.Palette.Text
		fill.A = uint8(float32(fill.A) * alpha)
		ui.Box().Style(style.Position(style.Absolute), style.Left(inset), style.Top(-up), style.Radius(feedCoverR), style.Background(fill)).Size(feedCoverW-2*inset, feedCoverH).
			IgnoreInput(true)
	}
	ui.Box().Size(feedCoverW, feedCoverH).Style(style.NoShrink(true), style.Margin(feedStackUp, 0, 0, 0)).Children(func() {
		layer(12, 10, 0.15)
		layer(6, 5, 0.3)
		// 绝对定位的叠层默认画在封面上面，封面和角标要抬上来
		ui.Box().Style(style.ZIndex(1)).Children(func() { a.feedCover(m, section, slot) })
		ui.Box().Style(style.Position(style.Absolute), style.Right(-8), style.Bottom(-8), style.Height(22), style.MinWidth(22), style.Padding(0, 6), style.Radius(11), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.
			Accent), style.ZIndex(2)).IgnoreInput(true).Children(func() {
			ui.Text(strconv.Itoa(n)).Style(style.FontSize(fontSmall), style.FontWeight(700), style.TextColor(style.Palette.AccentText), style.FontFeatures("tnum"))
		})
	})
}

// 未读项不加粗（与网页版不同），靠圆点和字色区分。
func feedTitle(title string, muted bool) {
	name := ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
	if muted {
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		name.TextColor(style.Palette.TextMuted)
	}
}

func feedLine2(s string, strong bool) {
	line := ui.Text(s).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	if strong {
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		line.TextColor(style.Palette.Text)
	}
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
