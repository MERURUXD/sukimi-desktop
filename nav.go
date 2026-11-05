package main

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// 图标取自 Lucide（ISC 许可），和网页版导航用的同一套。
func lucide(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

type navItem struct {
	section, label string
	icon           *ui.SVG
}

// 侧栏照设计稿分两组；历史、浏览、下载还没做，先是占位页。设置不在这里，在底部服务端那一行。
var navItems = []navItem{
	{sectionLib, "书库", lucide(`<rect width="8" height="18" x="3" y="3" rx="1"/><path d="M7 3v18"/><path d="M20.4 18.9c.2.5-.1 1.1-.6 1.3l-1.9.7c-.5.2-1.1-.1-1.3-.6L11.1 5.1c-.2-.5.1-1.1.6-1.3l1.9-.7c.5-.2 1.1.1 1.3.6Z"/>`)},
	{sectionUpdate, "更新", lucide(`<path d="M10.268 21a2 2 0 0 0 3.464 0"/><path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`)},
	{sectionHistory, "历史", lucide(`<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l3 2"/>`)},
	{sectionBrowse, "浏览", lucide(`<circle cx="12" cy="12" r="9"/><path d="m15.5 8.5-2 5-5 2 2-5z"/>`)},
	{sectionDownload, "下载", lucide(`<path d="M12 4v11"/><path d="m7 10 5 5 5-5"/><path d="M5 20h14"/>`)},
}

var (
	iconSettings = lucide(`<path d="M9.671 4.136a2.34 2.34 0 0 1 4.659 0 2.34 2.34 0 0 0 3.319 1.915 2.34 2.34 0 0 1 2.33 4.033 2.34 2.34 0 0 0 0 3.831 2.34 2.34 0 0 1-2.33 4.033 2.34 2.34 0 0 0-3.319 1.915 2.34 2.34 0 0 1-4.659 0 2.34 2.34 0 0 0-3.32-1.915 2.34 2.34 0 0 1-2.33-4.033 2.34 2.34 0 0 0 0-3.831A2.34 2.34 0 0 1 6.35 6.051a2.34 2.34 0 0 0 3.319-1.915"/><circle cx="12" cy="12" r="3"/>`)
	iconSearch   = lucide(`<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>`)
	iconServer   = lucide(`<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5h.01"/><path d="M7 16.5h.01"/>`)
)

// 选中项、悬停的底：半透明，玻璃底下颜色各不相同，实色的浅灰在深色玻璃上几乎看不出
func navSelected(t *ui.Theme) ui.Color { return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.16)) }

// navThemes 是侧栏局部用的主题。自带侧栏有焦点时选中项铺强调色，图标和字用 AccentText；
// 强调色深色模式是白，整行白底太跳。这里让 AccentText 跟正文同色，选中项的底色在 nav 里改回浅灰。
var navThemes = map[bool]*ui.Theme{false: navTheme(lightTheme), true: navTheme(darkTheme)}

func navTheme(t *ui.Theme) *ui.Theme {
	n := *t
	n.AccentText = t.Text
	return &n
}

// sidebar 是浮在左边的玻璃侧栏，离窗口边 edge。空白处能拖窗口，和标题栏一样。
func (a *app) sidebar(c *ui.Context) {
	t := c.Theme()
	side := ui.Column(c).Absolute().Top(edge).Left(edge).Bottom(edge).Width(sideW).Padding(12, 0, 0).
		Radius(chromeR).DragWindow()
	navGlass(side, t, true).Children(func() {
		// 设置页里侧栏换成分栏列表，同一块玻璃
		if a.section == sectionSettings {
			a.settingsHead(c)
			a.nav(c, &a.settingsTab, "设置分栏", a.settingsNav)
			return
		}
		ui.Text(c, "Sukimi").FontSize(16).Bold().Height(32).Padding(6, 18, 0)
		a.globalSearch(c)
		a.nav(c, &a.section, "导航", a.navList)
	})
}

// globalSearch 是侧栏顶上搜所有图源的入口，还没做，先画成搜索框的样子，点了提示。
func (a *app) globalSearch(c *ui.Context) {
	t := c.Theme()
	box := ui.ButtonBase(c).Label("搜索漫画（所有图源）").Height(32).Margin(10, 10, 4).Padding(0, 10).Gap(8).Radius(16).
		AlignItems(ui.Center).Justify(ui.Start).Background(fillColor(t)).Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6)
		ui.Text(c, "搜索漫画").FontSize(13).TextColor(t.TextMuted)
	})
	if box.Clicked() {
		todo(c, "全局搜索")
	}
}

// nav 是侧栏里的一个 ui.Sidebar：选中项绑在 selected 上，list 画里面的项，方向键能走到最底下那一行。
// 侧栏会滚动，里面的 Spacer 撑不开；按上一帧侧栏的高度给内容定最小高度，最底下那一行才落到底。
// 主导航和设置分栏各用一个，label 不同，各自的状态不串。
func (a *app) nav(c *ui.Context, selected *string, label string, list func(*ui.Context, *ui.Theme)) {
	t := navThemes[c.Theme().Dark]
	box := ui.Themed(c.Key(label), t).Background(ui.Transparent).Grow(1)
	tall := box.LayoutBounds().H - 2*t.Space(2.5) // 减去侧栏自带的上下内边距
	box.Children(func() {
		ui.Sidebar(c, selected, func() {
			ui.Column(c).MinHeight(max(tall, 0)).Gap(t.Space(0.5)).Children(func() { list(c, t) })
		}).Grow(1).Background(ui.Transparent).Label(label)
	})
}

// serverStatus 是侧栏最底下一行：连着哪台服务端、实时推送通没通。gear 时右边是设置，
// 设置也是侧栏的一项（只有图标），方向键照样走得到；设置页里已经在设置了，不带。
func (a *app) serverStatus(c *ui.Context, t *ui.Theme, gear bool) {
	dot, live := t.TextMuted, "实时推送未连接"
	if a.live {
		dot, live = t.Success, "实时推送已连接"
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(8, 0, 0, 2).Children(func() {
		ui.Box(c).Size(30, 30).Radius(15).Center().Shrink(0).Background(fillColor(t)).Children(func() {
			ui.Icon(c, iconServer).Size(15, 15)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, serverHost(a.server)).FontSize(13).FontWeight(600).SingleLine()
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(dot)
				ui.Text(c, live).FontSize(11).TextColor(t.TextMuted).SingleLine()
			})
		})
		if !gear {
			return
		}
		// 字是空的，图标靠左内边距居中
		item := ui.SidebarItem(c, sectionSettings, iconSettings, "").Label("设置").Tooltip("设置").
			Size(32, 32).Padding(0, 0, 0, 8).Gap(0).Radius(16)
		if a.section == sectionSettings {
			item.Background(navSelected(t))
		}
	})
}

// serverHost 是地址去掉开头的协议，界面上显示用。
func serverHost(addr string) string {
	return strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "http://")
}

func (a *app) navList(c *ui.Context, t *ui.Theme) {
	for _, n := range navItems {
		switch n.section {
		case sectionLib:
			navGroup(c, t, "阅读")
		case sectionBrowse:
			navGroup(c, t, "发现")
		}
		item := ui.SidebarItem(c, n.section, n.icon, n.label).Height(34).Padding(0, 10).Gap(12).Radius(itemR)
		if n.section == a.section {
			item.Background(navSelected(t))
		}
		if n.section == sectionUpdate && a.updates != nil {
			if k, more := a.updates.unread(); k > 0 {
				s := strconv.Itoa(k)
				if more {
					s += "+"
				}
				item.Children(func() { ui.Badge(c, s).Label(s + " 话更新没读") })
			}
		}
	}
	ui.Spacer(c)
	a.serverStatus(c, t, true)
}

// navGroup 是侧栏里的分组标题。分组可能和其中一项同名（设置里的「服务端」），读屏时说「…分组」好区分。
func navGroup(c *ui.Context, t *ui.Theme, s string) {
	ui.Text(c, s).Label(s+"分组").FontSize(11).FontWeight(600).TextColor(t.TextMuted).Padding(10, 10, 4)
}

// placeholderView 是侧栏里还没做的几栏：先有个标题，说明之后补上。
func (a *app) placeholderView(c *ui.Context) {
	t := c.Theme()
	for _, n := range navItems {
		if n.section != a.section {
			continue
		}
		ui.Text(c, n.label).FontSize(30).Bold().Margin(6, 0, 0, 0)
		ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
			ui.Icon(c, n.icon).Size(36, 36).Opacity(0.35)
			ui.Text(c, n.label+"还没做，之后补上").FontSize(14).TextColor(t.TextMuted)
		})
	}
}
