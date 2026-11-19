package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

const (
	feedCoverW  = 80
	feedQueueW  = 84 // 行尾下载那一格：放得下「下载中 100%」
	feedCoverH  = 120
	feedPad     = 10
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
func feedRow(c *ui.Context, line feedLine, cols int, cell func(i int)) {
	ui.Row(c).Gap(feedGapX).Padding(0, shelfRight, feedGapY, pageLeft).AlignItems(ui.Start).Children(func() {
		for k := 0; k < cols; k++ {
			if i := line.from + k; i < line.to {
				cell(i)
			} else {
				ui.Box(c).Grow(1).Basis(0).MinWidth(0)
			}
		}
	})
}

// 外框不设内边距而放到 feedHead 上，确保空占位格与内容格等宽。
func feedCell(c *ui.Context, key any) ui.Element {
	return ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(0)
}

func feedHead(e ui.Element) ui.Element {
	return e.Height(feedRowH).Padding(0, 14, 0, feedPad).Gap(18).Radius(feedItemR).AlignItems(ui.Center)
}

// slot 区分同一作品出现在不同天时的具体格子，用于封面飞行动画定位。
func (a *app) feedCover(c *ui.Context, m *manga, section, slot string) {
	cover := ui.ButtonBase(c.Key("cover")).Label(locales.In(c.Locale()).FeedDetailsFor(m.title)).Tooltip(locales.In(c.Locale()).CommonViewDetails()).
		Size(feedCoverW, feedCoverH).Shrink(0).Radius(feedCoverR).Clip().Background(c.Theme().Surface)
	img := a.cover(m)
	show := cover.Hovered() || cover.Focused()
	cover.Children(func() {
		if img != nil {
			a.nsfwImage(ui.Image(c, img).Fill().Fit(ui.Cover), m, show)
		}
	})
	from := cover.Bounds()
	a.flyingTo(m, false, slot, cover, coverShadow{})
	cover.OnClick(func() { a.openDetailFromCover(m, section, feedFlight{slot: slot, from: from, r: feedCoverR}) })
}

func (a *app) feedStack(c *ui.Context, m *manga, n int, section, slot string) {
	t := c.Theme()
	layer := func(inset, up float32, alpha float32) {
		fill := t.Text
		fill.A = uint8(float32(fill.A) * alpha)
		ui.Box(c).Absolute().Left(inset).Top(-up).Size(feedCoverW-2*inset, feedCoverH).Radius(feedCoverR).Background(fill).
			IgnoreInput(true)
	}
	ui.Box(c).Size(feedCoverW, feedCoverH).Shrink(0).Margin(feedStackUp, 0, 0, 0).Children(func() {
		layer(12, 10, 0.15)
		layer(6, 5, 0.3)
		// 绝对定位的叠层默认画在封面上面，封面和角标要抬上来
		ui.Box(c).ZIndex(1).Children(func() { a.feedCover(c, m, section, slot) })
		ui.Box(c).Absolute().Right(-8).Bottom(-8).Height(22).MinWidth(22).Padding(0, 6).Radius(11).Center().
			Background(t.Accent).IgnoreInput(true).ZIndex(2).Children(func() {
			ui.Text(c, strconv.Itoa(n)).FontSize(fontSmall).FontWeight(700).TextColor(t.AccentText).FontFeatures("tnum")
		})
	})
}

// 未读项不加粗（与网页版不同），靠圆点和字色区分。
func feedTitle(c *ui.Context, title string, muted bool) {
	name := ui.Text(c, title).FontSize(fontTitle).FontWeight(500).SingleLine().MinWidth(0)
	if muted {
		name.TextColor(c.Theme().TextMuted)
	}
}

func feedLine2(c *ui.Context, s string, strong bool) {
	t := c.Theme()
	line := ui.Text(c, s).FontSize(fontBody).TextColor(t.TextMuted).SingleLine().MinWidth(0)
	if strong {
		line.TextColor(t.Text)
	}
}

func feedMeta(c *ui.Context, s string) {
	ui.Text(c, s).FontSize(fontSmall).TextColor(faintText(c.Theme())).FontFeatures("tnum").SingleLine().MinWidth(0)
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
