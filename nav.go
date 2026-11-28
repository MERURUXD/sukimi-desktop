package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 图标取自 Lucide（ISC 许可）。
func lucide(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

type navItem struct {
	section string
	label   func(locales.Messages) string
	icon    *ui.SVG
}

var navItems = []navItem{
	{sectionHome, locales.Messages.NavHome, lucide(`<path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`)},
	{sectionLib, locales.Messages.NavLibrary, lucide(`<rect width="8" height="18" x="3" y="3" rx="1"/><path d="M7 3v18"/><path d="M20.4 18.9c.2.5-.1 1.1-.6 1.3l-1.9.7c-.5.2-1.1-.1-1.3-.6L11.1 5.1c-.2-.5.1-1.1.6-1.3l1.9-.7c.5-.2 1.1.1 1.3.6Z"/>`)},
	{sectionUpdate, locales.Messages.NavUpdates, lucide(`<path d="M10.268 21a2 2 0 0 0 3.464 0"/><path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`)},
	{sectionHistory, locales.Messages.NavHistory, lucide(`<path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l3 2"/>`)},
	{sectionBrowse, locales.Messages.NavBrowse, lucide(`<circle cx="12" cy="12" r="9"/><path d="m15.5 8.5-2 5-5 2 2-5z"/>`)},
	{sectionDownload, locales.Messages.NavDownloads, lucide(`<path d="M12 4v11"/><path d="m7 10 5 5 5-5"/><path d="M5 20h14"/>`)},
}

var (
	iconSettings = lucide(`<path d="M9.671 4.136a2.34 2.34 0 0 1 4.659 0 2.34 2.34 0 0 0 3.319 1.915 2.34 2.34 0 0 1 2.33 4.033 2.34 2.34 0 0 0 0 3.831 2.34 2.34 0 0 1-2.33 4.033 2.34 2.34 0 0 0-3.319 1.915 2.34 2.34 0 0 1-4.659 0 2.34 2.34 0 0 0-3.32-1.915 2.34 2.34 0 0 1-2.33-4.033 2.34 2.34 0 0 0 0-3.831A2.34 2.34 0 0 1 6.35 6.051a2.34 2.34 0 0 0 3.319-1.915"/><circle cx="12" cy="12" r="3"/>`)
	iconSearch   = lucide(`<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>`)
	iconServer   = lucide(`<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5h.01"/><path d="M7 16.5h.01"/>`)
)

// 半透明底色以适应玻璃下方各异的内容背景（深色玻璃上实色浅灰对比不足）
func navSelected(t *ui.Theme) ui.Color { return ui.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.16)) }

// 覆盖 AccentText 为正文色：mygo 默认侧栏聚焦时会用 AccentText 配合浅色强调底色（深色模式下为白底黑字）。
var navThemes = map[bool]*ui.Theme{false: navTheme(lightTheme), true: navTheme(darkTheme)}

func navTheme(t *ui.Theme) *ui.Theme {
	n := *t
	n.AccentText = t.Text
	return &n
}

// 固定 key：前面详情背景和飞行封面进出时不能顶掉侧栏（以及内部算高度的 box）的状态。
func (a *app) sidebar(c *ui.Context) {
	side := ui.Column(c.Key("sidebar")).Absolute().Top(edge).Left(edge).Bottom(edge).Width(sideW).Padding(12, 0, 0).
		Radius(chromeR).DragWindow()
	sideH := side.LayoutBounds().H
	navGlass(side).Children(func() {
		if a.section == sectionSettings {
			a.settingsHead(c)
			a.nav(c, &a.settingsTab, "settings-nav", locales.In(c.Locale()).NavSettingsTabs(), max(sideH-46, 0), a.settingsNav)
			return
		}
		ui.Row(c).Height(32).Padding(0, 10, 0, 18).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Sukimi").FontSize(fontTitle).Bold().Height(32).Padding(6, 0, 0)
			ui.Spacer(c)
			a.themeToggle(c)
		})
		a.globalSearch(c)
		a.nav(c, &a.section, "main-nav", locales.In(c.Locale()).NavNavigation(), max(sideH-92, 0), a.navList)
	})
}

func (a *app) globalSearch(c *ui.Context) {
	t := c.Theme()
	here := a.section == sectionSearch
	box := ui.Row(c).Height(32).Margin(10, navInset-1, 4).Padding(0, 6, 0, 12).Gap(8).Radius(16).AlignItems(ui.Center).Background(fillColor(t))
	if here {
		box.Background(navSelected(t))
	}
	box.Children(func() {
		ui.Icon(c, iconSearch).Size(14, 14).Opacity(0.6).Shrink(0)
		in := ui.TextInput(c.Key("global"), &a.searchInput).Label(locales.In(c.Locale()).NavSearchAll()).Placeholder(locales.In(c.Locale()).NavSearch()).
			Grow(1).MinWidth(0).Padding(0).Background(ui.Transparent).Border(0, ui.Transparent).FontSize(fontBody)
		if in.Submitted() {
			a.startSearch()
		}
		if a.searchInput == "" {
			return
		}
		in.OnShortcut(0, ui.KeyEscape, a.clearSearch)
		clear := ui.ButtonBase(c).Label(locales.In(c.Locale()).CommonClearSearch()).Tooltip(locales.In(c.Locale()).CommonClearSearchShortcut()).Size(22, 22).Radius(11).Center().Shrink(0).
			Background(fillColor(t)).Children(func() { ui.Icon(c, iconClose).Size(10, 10) })
		clear.OnClick(a.clearSearch)
	})
}

// ui.Sidebar 会滚动，内部 Spacer 撑不开，按上一帧高度定 MinHeight 让底行落到底部；
// 不同 key 隔离主导航与设置分栏状态，切换首帧旧 box 尚未构建时用 fallbackH 兜底。
func (a *app) nav(c *ui.Context, selected *string, key, label string, fallbackH float32, list func(*ui.Context, *ui.Theme)) {
	t := navThemes[c.Theme().Dark]
	box := ui.Themed(c.Key(key), t).Background(ui.Transparent).Grow(1)
	h := box.LayoutBounds().H
	if h <= 0 {
		h = fallbackH
	}
	tall := h - 2*t.Space(2.5) // 减去侧栏自带的上下内边距
	box.Children(func() {
		ui.Sidebar(c, selected, func() {
			ui.Column(c).MinHeight(max(tall, 0)).Gap(t.Space(0.5)).Children(func() { list(c, t) })
		}).Grow(1).Padding(t.Space(2.5), navInset-1).Background(ui.Transparent).Label(label)
	})
}

// 设置按钮使用 SidebarItem 以纳入侧栏方向键导航。
func (a *app) serverStatus(c *ui.Context, t *ui.Theme, gear bool) {
	dot, live := t.TextMuted, locales.In(c.Locale()).NavLiveOffline()
	if a.live {
		dot, live = t.Success, locales.In(c.Locale()).NavLiveOnline()
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Padding(8, 0, 0, 4).Children(func() {
		ui.Box(c).Size(30, 30).Radius(15).Center().Shrink(0).Background(fillColor(t)).Children(func() {
			ui.Icon(c, iconServer).Size(15, 15)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, serverHost(a.server)).FontSize(fontBody).FontWeight(600).SingleLine()
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(dot)
				ui.Text(c, live).FontSize(fontSmall).TextColor(t.TextMuted).SingleLine()
			})
		})
		if !gear {
			return
		}
		item := ui.SidebarItem(c, sectionSettings, iconSettings, "").Label(locales.In(c.Locale()).NavSettings()).Tooltip(locales.In(c.Locale()).NavSettings()).
			Size(32, 32).Padding(0, 0, 0, 8).Gap(0).Radius(16)
		if a.section == sectionSettings {
			item.Background(navSelected(t))
		}
	})
}

func serverHost(addr string) string {
	return strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "http://")
}

func (a *app) navList(c *ui.Context, t *ui.Theme) {
	// 点击在 SidebarItem 建好时就已改了 section，先记下点击前显示的详情
	shown := a.shownDetail()
	for _, n := range navItems {
		switch n.section {
		case sectionHome:
			navGroup(c, t, locales.In(c.Locale()).NavReadingGroup())
		case sectionBrowse:
			navGroup(c, t, locales.In(c.Locale()).NavDiscoverGroup())
		}
		item := ui.SidebarItem(c, n.section, n.icon, n.label(locales.In(c.Locale()))).Height(34).Padding(0, 12).Gap(12).Radius(itemR)
		on := n.section == a.section
		if on {
			item.Background(ui.Transparent)
		}
		// 再点详情所在的那一栏回到该栏本身（Sidebar 只在换栏时写入 section）
		if shown != nil && n.section == shown.host() && item.Clicked() {
			a.closeDetail()
		}
		item.Children(func() {
			if on {
				rowSlide(c, "主导航", navSelected(t), itemR)
			}
			if n.section == sectionUpdate && a.updates != nil {
				if k, more := a.updates.unread(); k > 0 {
					s := strconv.Itoa(k)
					if more {
						s += "+"
					}
					m := locales.In(c.Locale())
					label := m.NavUnreadUpdates(k)
					if more {
						label = m.NavUnreadUpdatesMore(k)
					}
					ui.Badge(c, s).Label(label)
				}
			}
			// 用灰字而非角标，区分非待办信息
			if n.section == sectionDownload && a.downloads != nil {
				if k := a.downloads.pending(); k > 0 {
					s := strconv.Itoa(k)
					ui.Text(c, s).Label(locales.In(c.Locale()).NavPendingDownloads(k)).FontSize(fontSmall).TextColor(t.TextMuted).FontFeatures("tnum")
				}
			}
		})
	}
	ui.Spacer(c)
	a.serverStatus(c, t, true)
}

// 读屏标签加「分组」后缀，避免与同名侧栏项（如设置里的「服务端」）混淆。
func navGroup(c *ui.Context, t *ui.Theme, s string) ui.Element {
	return ui.Text(c, s).Label(locales.In(c.Locale()).CommonSectionGroup(s)).FontSize(fontSmall).FontWeight(600).TextColor(t.TextMuted).Padding(10, 12, 4)
}
