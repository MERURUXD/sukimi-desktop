package main

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// 更新和历史两页同一种排法（11-10 用户定方案 A，格子照网页版宽屏的样子）：
// 按天分组，每组几列等高的格子。左右边和其他页一样，不限宽居中；窗口宽了加列（最多三列），
// 窄了退成一列。点封面进详情，点格子别处读。
const (
	feedCoverW  = 80                     // 封面宽，2:3
	feedCoverH  = 120                    //
	feedPad     = 10                     // 格子的内边距，封面上下各留这么多
	feedRowH    = feedCoverH + 2*feedPad // 一格的高
	feedCoverR  = 8                      // 封面圆角
	feedItemR   = feedCoverR + feedPad   // 格子圆角，和封面同心
	feedGapX    = 24                     // 左右两格之间
	feedGapY    = 4                      // 上下两排之间
	feedStackUp = 8                      // 几话的组，封面上面给叠层留的
	feedCellMin = 396                    // 格子最窄：放不下就少排一列（默认窗口正好两列）
	feedColsMax = 3                      // 最多三列：再多一屏太碎（11-10 用户定）
)

// feedLine 是整页列表里的一行：第 day 天的日期标题（from 为 -1），或这天第 from 到 to 项（不含 to）排成的一排。
type feedLine struct{ day, from, to int }

// feedLayout 按每天几项、一排几列把各项排成列表行。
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

// feedColsFor：内容区宽 w 时排几列：每格不窄过 feedCellMin，最多 feedColsMax 列。
func feedColsFor(w float32) int {
	return min(feedColsMax, max(1, int((w+feedGapX)/(feedCellMin+feedGapX))))
}

// feedCols 按 box 上一帧的宽度定列数，还没排过版时按两列。
func feedCols(box ui.Element) int {
	if w := box.LayoutBounds().W - pageLeft - shelfRight; w > 0 {
		return feedColsFor(w)
	}
	return 2
}

// feedDayHead 是日期标题，后面跟一个淡的数字（更新是几话，历史是几部）。
func feedDayHead(c *ui.Context, label, count string) {
	t := c.Theme()
	ui.Row(c).Gap(10).AlignItems(ui.Baseline).Padding(30, shelfRight, 10, pageLeft+feedPad).Children(func() {
		ui.Text(c, label).FontSize(17).FontWeight(600).LineHeight(24.0 / 17)
		ui.Text(c, count).FontSize(13).TextColor(t.TextMuted)
	})
}

// feedRow 是一排：cols 格，每格画 cell(i)；最后一排空着的格子留出同样的宽。
// 顶端对齐：几话的组展开时只撑高自己那一格，旁边的不跟着拉高。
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

// feedCell 是一格的外框，各格等宽；里面是 feedHead 那一行，几话的组下面还挂着展开的各话。
// 内边距放在里面那行上，外框不带，空格子才和有内容的一样宽。
func feedCell(c *ui.Context, key any) ui.Element {
	return ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(0)
}

// feedHead 给一格的那一行套上样式：封面在左，右边几行字；所有格子一样高。
func feedHead(e ui.Element) ui.Element {
	return e.Height(feedRowH).Padding(0, 14, 0, feedPad).Gap(18).Radius(feedItemR).AlignItems(ui.Center)
}

// feedCover 是一格左边的封面，点了进详情页（照网页版：点封面看详情，点别处读）。
// 封面从这一格飞进详情，返回时飞回来；slot 认是哪一格，同一部可能在几天里都有。
func (a *app) feedCover(c *ui.Context, m *manga, section, slot string) {
	cover := ui.ButtonBase(c.Key("cover")).Label("查看《"+m.title+"》的详情").Tooltip("查看详情").
		Size(feedCoverW, feedCoverH).Shrink(0).Radius(feedCoverR).Clip().Background(c.Theme().Surface)
	a.wantCover(m)
	cover.Children(func() {
		if m.image != nil {
			ui.Image(c, m.image).Fill().Fit(ui.Cover)
		}
	})
	from := cover.Bounds()
	a.flyingTo(m, false, slot, cover)
	cover.OnClick(func() { a.openDetailFromCover(m, section, feedFlight{slot: slot, from: from}) })
}

// feedStack 是几话合成一组时的封面：后面露出两层，像叠在一起的几话，右下角的数字是话数（照网页版）。
func (a *app) feedStack(c *ui.Context, m *manga, n int, section, slot string) {
	t := c.Theme()
	layer := func(inset, up float32, alpha float32) {
		fill := t.Text
		fill.A = uint8(float32(fill.A) * alpha)
		ui.Box(c).Absolute().Left(inset).Top(-up).Size(feedCoverW-2*inset, feedCoverH).Radius(feedCoverR).Background(fill).
			IgnoreInput(true)
	}
	// 上面空出叠层露出来的那一截，封面往下挪一点，整组还在格子里居中
	ui.Box(c).Size(feedCoverW, feedCoverH).Shrink(0).Margin(feedStackUp, 0, 0, 0).Children(func() {
		layer(12, 10, 0.15)
		layer(6, 5, 0.3)
		// 绝对定位的叠层默认画在封面上面，封面和角标要抬上来
		ui.Box(c).ZIndex(1).Children(func() { a.feedCover(c, m, section, slot) })
		ui.Box(c).Absolute().Right(-8).Bottom(-8).Height(22).MinWidth(22).Padding(0, 6).Radius(11).Center().
			Background(t.Accent).IgnoreInput(true).ZIndex(2).Children(func() {
			ui.Text(c, strconv.Itoa(n)).FontSize(12).FontWeight(700).TextColor(t.AccentText).FontFeatures("tnum")
		})
	})
}

// feedTitle 是格子里第一行的书名：18 号、500，读过的淡一档。
// 网页版没读的加粗，这里不加粗（11-10 用户嫌更新页字重太重），靠圆点和字色分。
func feedTitle(c *ui.Context, title string, muted bool) {
	name := ui.Text(c, title).FontSize(18).FontWeight(500).SingleLine().MinWidth(0)
	if muted {
		name.TextColor(c.Theme().TextMuted)
	}
}

// feedLine2 是第二行：章节名之类，15 号；没读的用正文色，读过的淡一档。
func feedLine2(c *ui.Context, s string, strong bool) {
	t := c.Theme()
	line := ui.Text(c, s).FontSize(15).TextColor(t.TextMuted).SingleLine().MinWidth(0)
	if strong {
		line.TextColor(t.Text)
	}
}

// feedMeta 是格子里最后一行的小字：图源和时间。
func feedMeta(c *ui.Context, s string) {
	ui.Text(c, s).FontSize(14).TextColor(faintText(c.Theme())).FontFeatures("tnum").SingleLine().MinWidth(0)
}

// joinDot 用「 · 」连起不空的几段。
func joinDot(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}
