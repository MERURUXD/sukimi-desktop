package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type navItem struct {
	section string
	label   func(locales.Messages) string
	motion  *navMotion
}

var navItems = []navItem{
	{sectionHome, locales.Messages.NavHome, motionHome},
	{sectionLib, locales.Messages.NavLibrary, motionLibrary},
	{sectionUpdate, locales.Messages.NavUpdates, motionUpdates},
	{sectionHistory, locales.Messages.NavHistory, motionHistory},
	{sectionBrowse, locales.Messages.NavBrowse, motionBrowse},
	{sectionDownload, locales.Messages.NavDownloads, motionDownloads},
}

// 半透明底色以适应玻璃下方各异的内容背景（深色玻璃上实色浅灰对比不足）
func navSelected(t *ui.Theme) style.Color {
	return style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.3, 0.16))
}

// 覆盖 AccentText 为正文色：mygo 默认侧栏聚焦时会用 AccentText 配合浅色强调底色（深色模式下为白底黑字）。
var navThemes = map[*ui.Theme]*ui.Theme{
	lightTheme: navTheme(lightTheme), darkTheme: navTheme(darkTheme),
	lightThemeHC: navTheme(lightThemeHC), darkThemeHC: navTheme(darkThemeHC),
}

func navTheme(t *ui.Theme) *ui.Theme {
	n := *t
	n.AccentText = t.Text
	return &n
}

// 固定 key：前面详情背景和飞行封面进出时不能顶掉侧栏（以及内部算高度的 box）的状态。
func (a *app) sidebar() {
	// 有红绿灯时顶行提上去与它同高，左边让给它
	c := ui.Current()
	lights := c.TitleBar().Left > 0
	top := float32(12)
	if lights {
		top = barH/2 - 16
	}
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	side := ui.Column().Key("sidebar").Style(style.Position(style.Absolute), style.Top(edge), style.Left(edge), style.Bottom(edge), style.Width(sideW), style.Radius(chromeR)).Padding(top, 0, 0).
		DragWindow()
	sideH := side.LayoutBounds().H
	sidebarGlass(side).Children(func() {
		if a.section == sectionSettings {
			head := float32(46)
			if lights {
				a.sideTopRow("")
				head += 32
			}
			a.settingsHead(!lights)
			a.nav(&a.settingsTab, "settings-nav", locales.In(c.Locale()).NavSettingsTabs(), max(sideH-head, 0), a.settingsNav)
			return
		}
		title := "Sukimi"
		if lights {
			title = ""
		}
		a.sideTopRow(title)
		a.globalSearch()
		a.nav(&a.section, "main-nav", locales.In(c.Locale()).NavNavigation(), max(sideH-92, 0), a.navList)
	})
}

func (a *app) sideTopRow(title string) {
	ui.Row().Style(style.Height(32), style.Padding(0, 10, 0, 18), style.Align(style.Center)).Children(func() {
		if title != "" {
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Height(32)).Padding(6, 0, 0)
		}
		ui.Spacer()
		a.themeToggle()
	})
}

func (a *app) globalSearch() {
	c := ui.Current()
	t := c.Theme()
	here := a.section == sectionSearch
	o := kitInputOpts{Search: true, Size: sizeSM, Label: locales.In(c.Locale()).NavSearchAll(), Placeholder: locales.In(c.Locale()).NavSearch(), OnClear: a.clearSearch}
	if here {
		o.Fill = navSelected(t)
	}
	// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
	row, in := kitTextInput(&a.searchInput, o)
	row.Margin(10, navInset-1, 4)
	if in.Submitted() {
		a.startSearch()
	}
}

// ui.Sidebar 会滚动，内部 Spacer 撑不开，按上一帧高度定 MinHeight 让底行落到底部；
// 不同 key 隔离主导航与设置分栏状态，切换首帧旧 box 尚未构建时用 fallbackH 兜底。
func (a *app) nav(selected *string, key, label string, fallbackH float32, list func(*ui.Context, *ui.Theme)) {
	c := ui.Current()
	t := navThemes[c.Theme()]
	if t == nil { // 测试等直接用 mygo 主题时
		t = navTheme(c.Theme())
	}
	box := ui.Themed(t).Key(key).Style(style.Background(style.Transparent), style.Grow(1))
	h := box.LayoutBounds().H
	if h <= 0 {
		h = fallbackH
	}
	tall := h - 2*t.Space(2.5) // 减去侧栏自带的上下内边距
	box.Children(func() {
		// TODO(mygo 1.0): .Padding(t.Space(2.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		sb := ui.Sidebar(selected, func() {
			// TODO(mygo 1.0): .MinHeight(max(tall, 0)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Gap(t.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.MinHeight(max(tall, 0)), style.Gap(t.Space(0.5))).Children(func() { list(t) })
		}).Style(style.Grow(1), style.Padding(t.Space(2.5), navInset-1), style.Background(style.Transparent)).Label(label)
		if selected == &a.section {
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			sb.Bind(&a.mainNav) // 图标动效按侧栏焦点取色
		}
	})
}

// 设置按钮使用 SidebarItem 以纳入侧栏方向键导航。
func (a *app) serverStatus(t *ui.Theme, gear bool) {
	c := ui.Current()
	dot, live := t.TextMuted, locales.In(c.Locale()).NavLiveOffline()
	if a.live {
		dot, live = t.Success, locales.In(c.Locale()).NavLiveOnline()
	}
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(8, 0, 0, 4)).Children(func() {
		srvBox := ui.Box().Key("nav-server").Size(30, 30).Style(style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(fillColor(t)))
		srvBox.Children(func() {
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			animIcon(iconServer, 15, iconAnimOpts{Hovered: srvBox.Hovered()})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			ui.Text(serverHost(locales.In(c.Locale()), a.server)).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .Background(dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Size(6, 6).Style(style.Radius(3), style.Background(dot))
				// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(live).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.SingleLine(true))
			})
		})
		if !gear {
			return
		}
		item := ui.SidebarItem(sectionSettings, nil, "").Label(locales.In(c.Locale()).NavSettings()).Tooltip(locales.In(c.Locale()).NavSettings()).
			Size(32, 32).Style(style.Padding(0, 0, 0, 8), style.Gap(0), style.Radius(16))
		on := a.section == sectionSettings
		if on {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			item.Background(navSelected(t))
		}
		item.Children(func() { navGlyph(t, item, motionSettings, 8, (32-navGlyphSize)/2, on, a.mainNav.Focused()) })
	})
}

// serverHost 是给人看的服务端地址：去掉协议，内置的说本机。
func serverHost(m locales.Messages, addr string) string {
	if addr == connect.LocalAddr {
		return m.ServerLocal()
	}
	return strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "http://")
}

func (a *app) navList(t *ui.Theme) {
	// 点击在 SidebarItem 建好时就已改了 section，先记下点击前显示的详情
	c := ui.Current()
	shown := a.shownDetail()
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, n := range navItems {
		switch n.section {
		case sectionHome:
			navGroup(t, locales.In(c.Locale()).NavReadingGroup())
		case sectionBrowse:
			navGroup(t, locales.In(c.Locale()).NavDiscoverGroup())
		}
		// 图标由 navGlyph 绝对定位画在左内边距里，文字从图标右边起，位置和自带图标时一样
		item := ui.SidebarItem(n.section, nil, n.label(locales.In(c.Locale()))).Style(style.Height(34), style.Padding(0, 12, 0, 12+navGlyphSize+navGlyphGap), style.Gap(navGlyphGap), style.Radius(itemR))
		on := n.section == a.section
		if on {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			item.Background(style.Transparent)
		}
		// 再点详情所在的那一栏回到该栏本身（Sidebar 只在换栏时写入 section）
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if shown != nil && n.section == shown.host() && item.Clicked() {
			a.closeDetail()
		}
		item.Children(func() {
			navGlyph(t, item, n.motion, 12, (34-navGlyphSize)/2, on, a.mainNav.Focused())
			if on {
				rowSlide("主导航", navSelected(t), itemR)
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
					ui.Badge(s).Label(label)
				}
			}
			// 用灰字而非角标，区分非待办信息
			if n.section == sectionDownload && a.downloads != nil {
				if k := a.downloads.pending(); k > 0 {
					s := strconv.Itoa(k)
					// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(s).Label(locales.In(c.Locale()).NavPendingDownloads(k)).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.FontFeatures("tnum"))
				}
			}
		})
	}
	ui.Spacer()
	a.serverStatus(t, true)
}

// 读屏标签加「分组」后缀，避免与同名侧栏项（如设置里的「服务端」）混淆。
func navGroup(t *ui.Theme, s string) ui.Element {
	c := ui.Current()
	// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	return ui.Text(s).Label(locales.In(c.Locale()).CommonSectionGroup(s)).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(kitTokens().InkSecondary)).Padding(10, 12, 4)
}
