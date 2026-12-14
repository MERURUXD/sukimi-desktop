package app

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
	{sectionStats, locales.Messages.NavStats, motionStats},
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
	// 详情封面的颜色会透过侧栏，悬停层也要让这层底色透出来。
	n.SurfaceHover = style.RGBA(128, 128, 128, pickAlpha(t.Dark, 0.13, 0.08))
	return &n
}

// 固定 key：前面详情背景和飞行封面进出时不能顶掉侧栏的状态。
func (a *app) sidebar() {
	c := ui.Current()
	side, hasLights := sideFrame("sidebar")
	sideSize := side.Size()
	sidebarGlass(side).Children(func() {
		inSettings := live(func() bool { return a.section == sectionSettings })
		ui.Show(inSettings, func() {
			ui.Show(hasLights, func() { sideTopRow(nil, a.themeToggle) })
			a.settingsHead(!ui.Untrack(hasLights))
			head := float32(46)
			if ui.Untrack(hasLights) {
				head += 32
			}
			a.nav(&a.settingsTab, "settings-nav", locales.In(c.Locale()).NavSettingsTabs(), func() float32 { return max(sideSize.Get().Height-head, 0) }, a.settingsNav)
		})
		ui.Show(func() bool { return !inSettings() }, func() {
			ui.Show(hasLights, func() { sideTopRow(nil, a.themeToggle) })
			ui.Show(func() bool { return !hasLights() }, func() {
				sideTopRow(func() {
					glassText("Sukimi").Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.Height(32), style.PaddingTop(6))
				}, a.themeToggle)
			})
			a.globalSearch()
			a.nav(&a.section, "main-nav", locales.In(c.Locale()).NavNavigation(), func() float32 { return max(sideSize.Get().Height-92, 0) }, a.navList)
		})
	})
}

// sideFrame 是悬浮侧栏的外框。有红绿灯时上内边距收小，让首行的中线和它们对齐；全屏时红绿灯收起。
func sideFrame(key string) (side ui.Element, hasLights func() bool) {
	bar := ui.Current().TitleBar()
	hasLights = func() bool { return bar.Get().Left > 0 }
	side = ui.Column().Key(key).DragWindow().Style(
		style.Position(style.Absolute), style.Top(edge), style.Left(edge), style.Bottom(edge),
		style.Width(sideW), style.Radius(chromeR),
		style.PaddingTop(func() float32 {
			if hasLights() {
				return barH/2 - 16
			}
			return 12
		}),
	)
	return side, hasLights
}

// sideTopRow 是侧栏首行：左边 head，右边明暗开关。有红绿灯时左边留给它们，head 传 nil。
func sideTopRow(head, toggle func()) {
	ui.Row().Style(style.Height(32), style.Padding(0, 10, 0, 18), style.Align(style.Center)).Children(func() {
		if head != nil {
			head()
		}
		ui.Spacer()
		toggle()
	})
}

func (a *app) globalSearch() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	o := kitInputOpts{
		Search:      true,
		Size:        sizeSM,
		Label:       m.NavSearchAll(),
		Placeholder: m.NavSearch(),
		OnClear:     a.clearSearch,
		FillFn: live(func() style.Color {
			if a.section == sectionSearch {
				return navSelected(t)
			}
			return style.Color{}
		}),
	}
	row, in := kitTextInput(&a.searchInput, o)
	row.Style(style.Margin(10, navInset-1, 4, navInset-1))
	in.OnSubmit(act(a.startSearch))
	if a.barSearch != nil {
		ui.Watch(a.barSearch.Get, func(want, _ bool) {
			if want {
				a.barSearch.Set(false)
				in.Focus()
			}
		})
	}
}

// ui.Sidebar 会滚动，内部 Spacer 撑不开，按容器高度定 MinHeight 让底行落到底部；
// 不同 key 隔离主导航与设置分栏状态。
func (a *app) nav(selected *string, key, label string, fallbackH func() float32, list func(*ui.Theme)) {
	c := ui.Current()
	t := navThemes[ui.Untrack(c.Theme)]
	if t == nil {
		t = navTheme(ui.Untrack(c.Theme))
	}
	sig := bridge(selected)
	box := ui.Themed(t).Key(key).Style(style.Background(style.Transparent), style.Grow(1))
	boxSize := box.Size()
	box.Children(func() {
		// 焦点只用于接方向键与快捷键，环由侧栏项目身画，不围着整条侧栏画。
		sb := ui.Sidebar(sig, func() {
			ui.Column().Style(
				style.MinHeight(func() style.Length {
					h := boxSize.Get().Height
					if h <= 0 && fallbackH != nil {
						h = fallbackH()
					}
					return style.Px(max(h-2*t.Space(2.5), 0))
				}),
				style.Gap(t.Space(0.5)),
			).Children(func() { list(t) })
		}).Label(label).FocusRing(false).Style(style.Grow(1), style.Padding(t.Space(2.5), navInset-1), style.Background(style.Transparent))
		sb.OnShortcut(nsfwRevealMods, nsfwRevealKey, act(a.toggleNSFWReveal))
		if selected == &a.section {
			sb.Ref(&a.mainNav)
			if a.navFocused {
				a.navFocused = false
				sb.AutoFocus()
			}
		}
	})
}

// 设置按钮使用 SidebarItem 以纳入侧栏方向键导航。
func (a *app) serverStatus(t *ui.Theme, gear bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(8, 0, 0, 4)).Children(func() {
		srvHov := ui.NewSignal(false)
		srvBox := ui.Box().Key("nav-server").Style(
			style.Width(30), style.Height(30), style.Radius(15),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
			style.Background(fillColor(t)),
		)
		srvBox.OnHover(srvHov.Set)
		srvBox.Children(func() {
			animIcon(iconServer, 15, iconAnimOpts{Hovered: srvHov.Get})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			glassText(live(func() string { return serverHost(m, a.server) })).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(live(func() style.Color {
					if a.live {
						return t.Success
					}
					return t.TextMuted
				})))
				glassText(live(func() string {
					if a.live {
						return m.NavLiveOnline()
					}
					return m.NavLiveOffline()
				})).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.SingleLine(true))
			})
		})
		if !gear {
			return
		}
		gearHov := ui.NewSignal(false)
		on := live(func() bool { return a.section == sectionSettings })
		item := ui.SidebarItem(sectionSettings, nil, "").Label(m.NavSettings()).Tooltip(m.NavSettings()).Style(
			style.Width(32), style.Height(32), style.Padding(0, 0, 0, 8), style.Gap(0), style.Radius(16),
			style.Background(func() style.Color {
				if on() {
					return navSelected(t)
				}
				return style.Transparent
			}),
		)
		item.OnHover(gearHov.Set)
		item.Children(func() {
			navGlyphLive(t, gearHov.Get, motionSettings, 8, (32-navGlyphSize)/2, on, func() bool { return a.mainNav.Valid() && a.mainNav.Focused() })
		})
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
	c := ui.Current()
	m := locales.In(c.Locale())
	for _, n := range navItems {
		n := n
		switch n.section {
		case sectionHome:
			applyGlassInk(navGroup(t, m.NavReadingGroup()))
		case sectionBrowse:
			applyGlassInk(navGroup(t, m.NavDiscoverGroup()))
		}
		on := live(func() bool { return n.section == a.section })
		hov := ui.NewSignal(false)
		item := ui.SidebarItem(n.section, nil, n.label(m)).Style(
			style.Height(34), style.Padding(0, 12, 0, 12+navGlyphSize+navGlyphGap),
			style.Gap(navGlyphGap), style.Radius(itemR),
			style.Checked(style.Background(style.Transparent)),
		)
		item.OnHover(hov.Set)
		item.OnClick(act(func() {
			if shown := a.shownDetail(); shown != nil && n.section == shown.host() {
				a.closeDetail()
			}
			a.section = n.section
		}))
		item.Children(func() {
			navGlyphLive(t, hov.Get, n.motion, 12, (34-navGlyphSize)/2, on, func() bool { return a.mainNav.Valid() && a.mainNav.Focused() })
			ui.Show(on, func() {
				rowSlide("主导航", navSelected(t), itemR)
			})
			if n.section == sectionUpdate {
				ui.Show(live(func() bool {
					if a.updates == nil {
						return false
					}
					k, _ := a.updates.unread()
					return k > 0
				}), func() {
					ui.Badge(live(func() string {
						if a.updates == nil {
							return ""
						}
						k, more := a.updates.unread()
						s := strconv.Itoa(k)
						if more {
							s += "+"
						}
						return s
					})).Label(live(func() string {
						if a.updates == nil {
							return ""
						}
						k, more := a.updates.unread()
						if more {
							return m.NavUnreadUpdatesMore(k)
						}
						return m.NavUnreadUpdates(k)
					}))
				})
			}
			if n.section == sectionDownload {
				ui.Show(live(func() bool { return a.downloads != nil && a.downloads.pending() > 0 }), func() {
					glassText(live(func() string {
						if a.downloads == nil {
							return ""
						}
						return strconv.Itoa(a.downloads.pending())
					})).Label(live(func() string {
						if a.downloads == nil {
							return ""
						}
						return m.NavPendingDownloads(a.downloads.pending())
					})).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.FontFeatures("tnum"))
				})
			}
		})
	}
	ui.Spacer()
	a.serverStatus(t, true)
}

// 读屏标签加「分组」后缀，避免与同名侧栏项（如设置里的「服务端」）混淆。
func navGroup(t *ui.Theme, s string) ui.Element {
	c := ui.Current()
	return ui.Text(s).Label(locales.In(c.Locale()).CommonSectionGroup(s)).Style(
		style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(kitTokens().InkSecondary),
		style.Padding(10, 12, 4, 12),
	)
}
