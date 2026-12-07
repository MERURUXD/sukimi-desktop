package main

import (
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
	unported("nav.go:app.sidebar")
}

func (a *app) sideTopRow(title string) {
	unported("nav.go:app.sideTopRow")
}

func (a *app) globalSearch() {
	unported("nav.go:app.globalSearch")
}

// ui.Sidebar 会滚动，内部 Spacer 撑不开，按上一帧高度定 MinHeight 让底行落到底部；
// 不同 key 隔离主导航与设置分栏状态，切换首帧旧 box 尚未构建时用 fallbackH 兜底。
func (a *app) nav(selected *string, key, label string, fallbackH float32, list func(*ui.Context, *ui.Theme)) {
	unported("nav.go:app.nav")
}

// 设置按钮使用 SidebarItem 以纳入侧栏方向键导航。
func (a *app) serverStatus(t *ui.Theme, gear bool) {
	unported("nav.go:app.serverStatus")
}

// serverHost 是给人看的服务端地址：去掉协议，内置的说本机。
func serverHost(m locales.Messages, addr string) string {
	if addr == connect.LocalAddr {
		return m.ServerLocal()
	}
	return strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "http://")
}

func (a *app) navList(t *ui.Theme) {
	unported("nav.go:app.navList")
}

// 读屏标签加「分组」后缀，避免与同名侧栏项（如设置里的「服务端」）混淆。
func navGroup(t *ui.Theme, s string) ui.Element {
	panic(unported("nav.go:navGroup"))
}
