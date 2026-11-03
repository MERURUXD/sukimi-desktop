package main

import (
	"strconv"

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

var navItems = []navItem{
	{sectionLib, "书库", lucide(`<rect width="8" height="18" x="3" y="3" rx="1"/><path d="M7 3v18"/><path d="M20.4 18.9c.2.5-.1 1.1-.6 1.3l-1.9.7c-.5.2-1.1-.1-1.3-.6L11.1 5.1c-.2-.5.1-1.1.6-1.3l1.9-.7c.5-.2 1.1.1 1.3.6Z"/>`)},
	{sectionUpdate, "更新", lucide(`<path d="M10.268 21a2 2 0 0 0 3.464 0"/><path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326"/>`)},
	{sectionSettings, "设置", lucide(`<path d="M9.671 4.136a2.34 2.34 0 0 1 4.659 0 2.34 2.34 0 0 0 3.319 1.915 2.34 2.34 0 0 1 2.33 4.033 2.34 2.34 0 0 0 0 3.831 2.34 2.34 0 0 1-2.33 4.033 2.34 2.34 0 0 0-3.319 1.915 2.34 2.34 0 0 1-4.659 0 2.34 2.34 0 0 0-3.32-1.915 2.34 2.34 0 0 1-2.33-4.033 2.34 2.34 0 0 0 0-3.831A2.34 2.34 0 0 1 6.35 6.051a2.34 2.34 0 0 0 3.319-1.915"/><circle cx="12" cy="12" r="3"/>`)},
}

// navThemes 是侧栏局部用的主题。自带侧栏有焦点时选中项铺强调色，图标和字用 AccentText；
// 强调色深色模式是白，整行白底太跳。这里让 AccentText 跟正文同色，选中项的底色在 nav 里改回浅灰。
var navThemes = map[bool]*ui.Theme{false: navTheme(lightTheme), true: navTheme(darkTheme)}

func navTheme(t *ui.Theme) *ui.Theme {
	n := *t
	n.AccentText = t.Text
	return &n
}

// nav 是侧栏的导航，三项在同一个侧栏里，方向键能走到放在最底下的设置。
// 侧栏会滚动，里面的 Spacer 撑不开；按上一帧侧栏的高度给内容定最小高度，设置才落到底。
func (a *app) nav(c *ui.Context) {
	t := navThemes[c.Theme().Dark]
	box := ui.Themed(c, t).Background(ui.Transparent).Grow(1)
	tall := box.LayoutBounds().H - 2*t.Space(2.5) // 减去侧栏自带的上下内边距
	box.Children(func() {
		ui.Sidebar(c, &a.section, func() {
			ui.Column(c).MinHeight(max(tall, 0)).Gap(t.Space(0.5)).Children(func() { a.navList(c, t) })
		}).Grow(1).Label("导航")
	})
}

func (a *app) navList(c *ui.Context, t *ui.Theme) {
	for _, n := range navItems {
		if n.section == sectionSettings {
			ui.Spacer(c)
		}
		item := ui.SidebarItem(c, n.section, n.icon, n.label)
		if n.section == a.section {
			item.Background(t.SurfacePressed)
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
}
