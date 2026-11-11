package main

import (
	"github.com/egoist/mygo/ui"
)

// 内容层的圆角，各页引用（导航层的在 chrome.go）。按钮、输入框、分段控件都是胶囊，圆角 = 高的一半。
const (
	coverR = 10 // 书库网格和详情页的封面
	rowR   = 10 // 章节行
	miniR  = 5  // 迷你封面
	sheetR = 20 // 弹出面板
)

// 全应用字号只取这五档（见 CLAUDE.md「字号与分组标题」）：
// 正文与辅助之间、正文与小标题之间至少拉开 2 像素，分组标题统领组内卡片与列表行。
const (
	fontSmall = 12 // 辅助说明、角标、时间戳、分组计数、快捷键、表格次要列
	fontBody  = 14 // 正文、按钮、输入框、胶囊分段、列表与设置项主文字
	fontTitle = 16 // 卡片标题、弹出面板标题、空状态标题、侧栏大标题
	fontHead  = 20 // 页面分组标题（sectionHead）、次级大数字与引导卡片标题
	fontPage  = 30 // 页面大标题（pageTitle）、详情页主书名、统计主数字
)

// sectionHead 是全应用唯一的页面分组标题：主标题用 fontHead 加粗，后面可跟计数或副文，右边可放操作。
// 外边距或内边距由调用方在返回的 Element 上设置。
func sectionHead(c *ui.Context, title, meta string, right func()) ui.Element {
	t := c.Theme()
	return ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).Label(title + "分组").FontSize(fontHead).FontWeight(600).SingleLine().Shrink(0)
		if meta != "" {
			ui.Text(c, meta).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().MinWidth(0)
		}
		if right != nil {
			ui.Spacer(c)
			right()
		}
	})
}

// countDot 是筛选按钮右上角的已选数量角标。
func countDot(c *ui.Context, s string) {
	t := c.Theme()
	ui.Box(c).Absolute().Top(-3).Right(-3).MinWidth(16).Height(16).Padding(0, 4).Radius(8).Center().Background(t.Text).
		Children(func() { ui.Text(c, s).FontSize(fontSmall).FontWeight(600).TextColor(t.Background) })
}

// fillColor 是胶囊控件的底：半透明灰，铺在封面取色的背景上也不发脏。
func fillColor(t *ui.Theme) ui.Color {
	return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.22, 0.12))
}

// glassButton 是胶囊按钮的底：一小块玻璃（11-09 起全应用的胶囊按钮都用，像 FlClash 的按钮），
// 跟导航层玻璃同一种材质和亮边，按钮弹出的面板变形时就是同一块玻璃长大，不用另装底色。
// 悬停、按下由玻璃自己亮边、微微胀大（禁用的按钮不算悬停，也就不亮）；on 是选中（如已设筛选、正在多选、
// 菜单开着），玻璃染一层灰。
func glassButton(b ui.Element, t *ui.Theme, on bool) ui.Element {
	g := liquid{interactive: true}
	if on {
		g.tint = glassOnTint(t)
	}
	return b.Background(ui.Transparent).Material(g).Border(1, ui.Transparent)
}

// glassOnTint 是选中的玻璃按钮染的灰。
func glassOnTint(t *ui.Theme) ui.Color { return navSelected(t) }

// trackColor 是进度条、评分柱这类的空槽。
func trackColor(t *ui.Theme) ui.Color {
	return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.2))
}

// capsuleTabs 是胶囊形的分段控件：自带的 Segmented 圆角跟主题走，改不成胶囊，这里用 SegmentedBase 自己画。
func capsuleTabs(c *ui.Context, selected *int, labels ...string) ui.Element {
	t := c.Theme()
	p := ui.SegmentedBase(c, selected, len(labels))
	return p.Track.Height(ctrlH).Padding(3).Gap(2).Radius(ctrlR).AlignItems(ui.Stretch).Background(fillColor(t)).Children(func() {
		for i, s := range labels {
			seg := p.Segment(i).Padding(0, 12).Radius(ctrlR - 3)
			on := i == *selected
			switch {
			case on && t.Dark:
				seg.Background(ui.RGBA(255, 255, 255, 0.18))
			case on:
				seg.Background(ui.Hex("#ffffff")).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.12))
			case seg.Hovered():
				seg.Background(ui.RGBA(128, 128, 128, 0.12))
			}
			seg.Children(func() {
				label := ui.Text(c, s).FontSize(fontBody).SingleLine()
				if on {
					label.FontWeight(600)
				}
			})
		}
	})
}

// pill 是带图标和字的胶囊按钮，次要操作用。
func pill(c *ui.Context, label string, icon *ui.SVG) ui.Element {
	return glassButton(ui.ButtonBase(c).Height(36).Padding(0, 16, 0, 14).Gap(7).Radius(18), c.Theme(), false).
		Children(func() {
			ui.Icon(c, icon).Size(14, 14)
			ui.Text(c, label).FontSize(fontBody).FontWeight(500).SingleLine()
		})
}

// softButton 是只有字的次要按钮，设置页一行右边用。
func softButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	return glassButton(ui.ButtonBase(c.Key(label)).Label(label).Height(32).Padding(0, 16).Radius(16), t, false).
		Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() })
}

// iconPill 是只有图标的圆按钮，悬停显示 label。
func iconPill(c *ui.Context, label string, icon *ui.SVG) ui.Element {
	return glassButton(ui.ButtonBase(c).Label(label).Tooltip(label).Size(ctrlH, ctrlH).Radius(ctrlR).Center(), c.Theme(), false).
		Children(func() { ui.Icon(c, icon).Size(15, 15) })
}

// todo 是还没做的功能点了之后的提示：界面先照设计稿画出来，功能之后补。
func todo(c *ui.Context, what string) {
	c.Toast(what + "还没做，之后补上")
}

// todoLink 是一个小字链接，点了提示 what 还没做。
func todoLink(c *ui.Context, text, what string) {
	l := ui.ButtonBase(c).Label(what).Height(24).Padding(0, 4).Radius(12).Children(func() {
		ui.Text(c, text).FontSize(fontSmall).TextColor(c.Theme().TextMuted).SingleLine()
	})
	if l.Clicked() {
		todo(c, what)
	}
}
