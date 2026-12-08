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

// feedColsIn 按列表容器的宽度定列数；首帧还没排版时按窗口宽估计，免得先按别的列数排一帧再重建。
func feedColsIn(box, win ui.Reader[ui.Size]) int {
	w := box.Get().Width
	if w <= 0 {
		w = win.Get().Width
	}
	return feedColsFor(w - pageLeft - shelfRight)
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
	return e.Style(style.Height(feedRowH), style.Padding(0, 14, 0, feedPad), style.Gap(18), style.Radius(feedItemR), style.Align(style.Center))
}

// slot 区分同一作品出现在不同天时的具体格子，用于封面飞行动画定位。
func (a *app) feedCover(m *manga, section, slot string) {
	c := ui.Current()
	hov := ui.NewSignal(false)
	cover := ui.ButtonBase().Key("cover").Label(locales.In(c.Locale()).FeedDetailsFor(m.title)).Tooltip(locales.In(c.Locale()).CommonViewDetails()).Style(
		style.Width(feedCoverW), style.Height(feedCoverH), style.NoShrink(true), style.Radius(feedCoverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
	)
	cover.OnHover(hov.Set)
	show := func() bool { return hov.Get() || cover.Focused() }
	cover.Children(func() { a.coverArtLive(cover, m, show, "") })
	a.flyingTo(m, false, slot, cover, nil)
	cover.OnClick(act(func() {
		a.openDetailFromCover(m, section, feedFlight{slot: slot, from: cover.Bounds(), r: feedCoverR})
	}))
}

func (a *app) feedStack(m *manga, n int, section, slot string) {
	t := ui.Untrack(ui.Current().Theme)
	layer := func(inset, up float32, alpha float32) {
		fill := t.Text
		fill.A = uint8(float32(fill.A) * alpha)
		ui.Box().IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Left(inset), style.Top(-up),
			style.Width(feedCoverW-2*inset), style.Height(feedCoverH), style.Radius(feedCoverR), style.Background(fill),
		)
	}
	ui.Box().Style(style.Width(feedCoverW), style.Height(feedCoverH), style.NoShrink(true), style.Margin(feedStackUp, 0, 0, 0)).Children(func() {
		layer(12, 10, 0.15)
		layer(6, 5, 0.3)
		// 绝对定位的叠层默认画在封面上面，封面和角标要抬上来
		ui.Box().Style(style.ZIndex(1)).Children(func() { a.feedCover(m, section, slot) })
		ui.Box().IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Right(-8), style.Bottom(-8),
			style.Height(22), style.MinWidth(22), style.Padding(0, 6), style.Radius(11),
			style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Accent), style.ZIndex(2),
		).Children(func() {
			ui.Text(strconv.Itoa(n)).Style(style.FontSize(fontSmall), style.FontWeight(700), style.TextColor(style.Palette.AccentText), style.FontFeatures("tnum"))
		})
	})
}

// 未读项不加粗（与网页版不同），靠圆点和字色区分。
func feedTitle(title string, muted bool) {
	name := ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(500), style.SingleLine(true), style.MinWidth(0))
	if muted {
		name.Style(style.TextColor(style.Palette.TextMuted))
	}
}

func feedLine2(s string, strong bool) {
	line := ui.Text(s).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
	if strong {
		line.Style(style.TextColor(style.Palette.Text))
	}
}

func feedMeta(s string) {
	c := ui.Current()
	ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(func() style.Color {
		return faintText(c.Theme())
	}), style.FontFeatures("tnum"), style.SingleLine(true), style.MinWidth(0))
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
