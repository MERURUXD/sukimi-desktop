package main

import (
	"slices"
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

// nav 是侧栏的导航。不用 ui.Sidebar：它选中时铺满强调色（深色模式是整行白底），不合中性灰的设计；
// 而且设置要放到最底下，拆成两个 Sidebar 的话方向键跨不过去。改用 TabsBase，三项是一组，
// Tab 键停一次，上下键、Home、End 在组里换项。
func (a *app) nav(c *ui.Context) {
	t := c.Theme()
	at := max(0, slices.IndexFunc(navItems, func(n navItem) bool { return n.section == a.section }))
	tabs := ui.TabsBase(c, &at, len(navItems))
	tabs.List.Column().Grow(1).Gap(2).Label("导航").Children(func() {
		for i, n := range navItems {
			if n.section == sectionSettings {
				ui.Spacer(c)
			}
			tab := tabs.Tab(i).AlignItems(ui.Center).Gap(10).Padding(6, 10).Radius(t.Radius)
			color := t.TextMuted
			switch {
			case i == at:
				tab.Background(t.SurfacePressed)
				color = t.Text
			case tab.Hovered():
				tab.Background(t.SurfaceHover)
				color = t.Text
			}
			tab.Children(func() {
				ui.Icon(c, n.icon).FontSize(18).TextColor(color)
				label := ui.Text(c, n.label).Grow(1).SingleLine().TextColor(color)
				if i == at {
					label.FontWeight(600)
				}
				if n.section == sectionUpdate && a.updates != nil {
					if k, more := a.updates.unread(); k > 0 {
						s := strconv.Itoa(k)
						if more {
							s += "+"
						}
						ui.Badge(c, s).Label(s + " 话更新没读")
					}
				}
			})
		}
	})
	if tabs.List.Changed() {
		a.section = navItems[at].section
	}
}
