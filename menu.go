package main

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// popMenu 是自绘的玻璃右键菜单。mygo 自己画的菜单（PopoverMenu）样子跟主题走、换不了材质，
// 设计约定里右键菜单属于导航层要用玻璃，所以自己画在 Overlay 里。开着时只有一个，记在 app.menu。
type popMenu struct {
	key   any     // 哪一行开的，那一行开着菜单时保持悬停的底色
	x, y  float32 // 打开的位置，窗口坐标
	label string  // 读屏用：「…的操作」
	items []menuItem
	hi    int // 方向键高亮的那一项
	// ox、oy 是菜单从哪里长出来（窗口坐标）：右键的那一点，或按钮靠菜单的那个角
	ox, oy float32
}

// menuItem 是菜单里的一项。separator 为真时是一条分隔（只占位置，不画线：设计约定不用分隔线）。
type menuItem struct {
	label     string
	danger    bool
	separator bool
	icon      *ui.SVG // 可选；一份菜单里有一项带图标，没带的也空出图标位，字才对齐
	do        func()
}

// withoutIcons 去掉图标：同一项放进不带图标的菜单（封面右键）时，别让整份菜单空出图标位。
func withoutIcons(items []menuItem) []menuItem {
	for i := range items {
		items[i].icon = nil
	}
	return items
}

// 菜单的圆角和内边距和阅读器的换话菜单共用（menuR、menuPad）
const (
	popMenuW  = 188
	menuItemH = 32
	menuItemR = menuR - menuPad
)

// openMenuAt 在行 e 上被右键时打开菜单，位置是鼠标所在处；键盘打开（菜单键、Shift+F10）时在行的左下。
func (a *app) openMenuAt(e ui.Element, key any, label string, items []menuItem, byKey bool) {
	b := e.Bounds()
	x, y := b.X+60, b.Y+b.H-8
	if !byKey {
		if px, py, over := e.PointerPosition(); over {
			x, y = b.X+px, b.Y+py
		}
	}
	a.menu = &popMenu{key: key, x: x, y: y, label: label, items: items, ox: x, oy: y}
}

// openMenuBelow 在按钮 e 下面打开菜单，右边和按钮对齐（「⋯」「更多」这类按钮用）。
func (a *app) openMenuBelow(e ui.Element, key any, label string, items []menuItem) {
	b := e.Bounds()
	a.menu = &popMenu{key: key, x: b.X + b.W - popMenuW, y: b.Y + b.H + 4, label: label, items: items,
		ox: b.X + b.W, oy: b.Y + b.H}
}

// rowMenu 给一行接上右键、菜单键和 Shift+F10，打开 items 那份菜单；返回这一行的菜单是不是开着。
func (a *app) rowMenu(e ui.Element, key any, label string, items func() []menuItem) bool {
	switch {
	case e.RightClicked():
		a.openMenuAt(e, key, label, items(), false)
	case e.Shortcut(0, ui.KeyContextMenu), e.Shortcut(ui.Shift, ui.KeyF10):
		a.openMenuAt(e, key, label, items(), true)
	}
	return a.menu != nil && a.menu.key == key
}

// menuView 画开着的菜单，w、h 是窗口内容上一帧的大小，菜单放不下时往左、往上让。
// Esc、点菜单外面都关掉；方向键换项，回车选中。
func (a *app) menuView(c *ui.Context, w, h float32) {
	m := a.menu
	if m == nil {
		return
	}
	t := c.Theme()
	close := func() { a.menu = nil }
	choosable := func(i int) bool { return !m.items[i].separator }
	step := func(d int) {
		for k := 1; k <= len(m.items); k++ {
			i := ((m.hi+d*k)%len(m.items) + len(m.items)) % len(m.items)
			if choosable(i) {
				m.hi = i
				return
			}
		}
	}
	run := func(it menuItem) {
		a.menu = nil
		if it.do != nil {
			it.do()
		}
	}
	tall := float32(2 * menuPad)
	iconed := slices.ContainsFunc(m.items, func(it menuItem) bool { return it.icon != nil })
	for _, it := range m.items {
		if it.separator {
			tall += 8
		} else {
			tall += menuItemH
		}
	}
	x, y := m.x, m.y
	if w > 0 {
		x = max(edge, min(x, w-popMenuW-edge))
	}
	if h > 0 {
		y = max(edge, min(y, h-tall-edge))
	}
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("popmenu")).Absolute().Left(x).Top(y).Width(popMenuW).Padding(menuPad - 1).Radius(menuR).Label(m.label)
		navGlass(panel).Focus()
		// 从 ox、oy 那一点放大淡入（菜单碰到窗口边让开后，那一点不一定在角上），关上时淡出。
		popIn(c, panel.TransformOrigin(clamp01((m.ox-x)/popMenuW), clamp01((m.oy-y)/tall)), menuEnterScale, 0, menuExit)
		panel.OnShortcut(0, ui.KeyEscape, close)
		panel.OnShortcut(0, ui.KeyDown, func() { step(1) })
		panel.OnShortcut(0, ui.KeyUp, func() { step(-1) })
		panel.OnShortcut(0, ui.KeyEnter, func() { run(m.items[m.hi]) })
		if panel.PressedOutside() {
			close()
		}
		panel.Children(func() {
			// 先把所有项建出来、读完悬停，再建内容：边建边改 hi 的话，指针折返那一帧
			// 新旧两项会同时亮着，飞到一半的底色就被抢走而瞬移。
			rows := make([]ui.Element, len(m.items))
			for i, it := range m.items {
				if it.separator {
					ui.Box(c).Height(8)
					continue
				}
				rows[i] = ui.ButtonBase(c.Key(i)).Label(it.label).Height(menuItemH).Padding(0, 10).Gap(10).Radius(menuItemR).
					AlignItems(ui.Center).Justify(ui.Start)
				if rows[i].Hovered() {
					m.hi = i
				}
			}
			for i, it := range m.items {
				if it.separator {
					continue
				}
				fg := t.Text
				if it.danger {
					fg = dangerText(t)
				}
				item := rows[i]
				item.Children(func() {
					if m.hi == i {
						rowSlide(c, m, ui.RGBA(128, 128, 128, 0.16), menuItemR)
					}
					switch {
					case it.icon != nil:
						ui.Icon(c, it.icon).Size(15, 15).Shrink(0).TextColor(fg)
					case iconed:
						ui.Box(c).Size(15, 15).Shrink(0)
					}
					ui.Text(c, it.label).FontSize(fontBody).TextColor(fg).SingleLine()
				})
				item.OnClick(func() { run(it) })
			}
		})
	})
	if !choosable(m.hi) {
		step(1)
	}
}

// dangerText 是删除这类操作的字色：比主题的红淡一些，玻璃上不刺眼（照设计稿）。
func dangerText(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#f0a79c")
	}
	return ui.Hex("#9a3a31")
}
