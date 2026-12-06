package main

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 自绘在 Overlay 中以套用玻璃材质（mygo 自带 PopoverMenu 无法换材质）。
type popMenu struct {
	key        any // 触发行保持高亮的标识
	x, y       float32
	label      string
	items      []menuItem
	hi         int
	ox, oy     float32 // 缩放动画原点（窗口坐标）
	width      float32
	alignRight bool
}

// separator 仅占位留白，按设计约定不画分隔线。
type menuItem struct {
	label     string
	danger    bool
	separator bool
	icon      *ui.SVG // 若同菜单任一项有图标，其余项也保留图标占位以对齐文字
	do        func()
}

// 清除图标避免无图标菜单多出空白列。
func withoutIcons(items []menuItem) []menuItem {
	for i := range items {
		items[i].icon = nil
	}
	return items
}

// 右键菜单、选项菜单与阅读器换话菜单共用；比例照网页版 .opt 菜单（外 24、内边距 12、项 12）。
// 内边距须与外圆角同量级：内边距太小时外圆角只能跟着缩，菜单就显得局促。
const (
	menuR     = 24
	menuPad   = 12
	menuItemR = menuR - menuPad
	menuItemH = 36
	menuRowX  = 12 // 菜单项左右内边距与图标文字间距
	menuIconW = 15
	menuMaxH  = 360
	popMenuW  = 220
)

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

func (a *app) openMenuBelow(e ui.Element, key any, label string, items []menuItem) {
	b := e.Bounds()
	a.menu = &popMenu{key: key, x: b.X + b.W, y: b.Y + b.H + 4, alignRight: true, label: label, items: items,
		ox: b.X + b.W, oy: b.Y + b.H}
}

func (a *app) rowMenu(e ui.Element, key any, label string, items func() []menuItem) bool {
	switch {
	case e.RightClicked():
		a.openMenuAt(e, key, label, items(), false)
	case e.Shortcut(0, ui.KeyContextMenu), e.Shortcut(ui.Shift, ui.KeyF10):
		a.openMenuAt(e, key, label, items(), true)
	}
	return a.menu != nil && a.menu.key == key
}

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
	if m.width == 0 {
		m.width = menuWidth(c, m.items)
	}
	width := m.width
	if w > 2*edge {
		width = min(width, w-2*edge)
	}
	x, y := m.x, m.y
	if m.alignRight {
		x -= width
	}
	if w > 0 {
		x = max(edge, min(x, w-width-edge))
	}
	if h > 0 {
		y = max(edge, min(y, h-tall-edge))
	}
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("popmenu")).Absolute().Left(x).Top(y).Width(width).Padding(menuPad - 1).Radius(menuR).Label(m.label)
		navGlass(panel).Focus()
		// 菜单贴边避让后原点未必在角上，按相对坐标算 TransformOrigin
		popIn(c, panel.TransformOrigin(clamp01((m.ox-x)/width), clamp01((m.oy-y)/tall)), menuEnterScale, 0, menuExit)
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
				rows[i] = ui.ButtonBase(c.Key(i)).Label(it.label).Height(menuItemH).Padding(0, menuRowX).Gap(menuRowX).Radius(menuItemR).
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
					if iconed {
						menuIcon(c, item, it.icon, fg, m.hi == i)
					}
					ui.Text(c, it.label).FontSize(fontBody).TextColor(fg).SingleLine().MinWidth(0)
				})
				item.OnClick(func() { run(it) })
			}
		})
	})
	if !choosable(m.hi) {
		step(1)
	}
}

// menuWidth 取能放下最长一项的宽度，不小于 popMenuW。
func menuWidth(c *ui.Context, items []menuItem) float32 {
	padding := float32(2*menuPad + 2*menuRowX)
	if slices.ContainsFunc(items, func(it menuItem) bool { return it.icon != nil }) {
		padding += menuIconW + menuRowX
	}
	width := float32(popMenuW)
	for _, it := range items {
		if it.separator {
			continue
		}
		textWidth, _ := c.MeasureText(0, ui.Span{Text: it.label, Size: fontBody})
		width = max(width, textWidth+padding)
	}
	return width
}

// 带图标菜单的图标列；icon 为 nil 时只占位；悬停或键盘高亮该项时播放图标动效。
func menuIcon(c *ui.Context, host ui.Element, icon *ui.SVG, fg ui.Color, active bool) {
	if icon == nil {
		ui.Box(c).Size(menuIconW, menuIconW).Shrink(0)
		return
	}
	animIcon(c.Key("menu-icon"), icon, menuIconW, iconAnimOpts{
		Hovered: host.Hovered(),
		Active:  active,
		Color:   fg,
	})
}

// 比 t.Danger 柔和，避免在玻璃底上过刺眼。
func dangerText(t *ui.Theme) ui.Color {
	if t.Dark {
		return ui.Hex("#f0a79c")
	}
	return ui.Hex("#9a3a31")
}

// menuSearch 是要滚的菜单顶上的搜索框，菜单一开就聚焦，回车选高亮的项。同层的菜单项圆角一致。
func menuSearch(c *ui.Context, query *string, submit func()) {
	m := locales.In(c.Locale())
	ui.Column(c).Padding(menuPad-1, menuPad-1, 0, menuPad-1).Shrink(0).Children(func() {
		row, in := kitTextInput(c.Key("menu-search"), query, kitInputOpts{Search: true, Label: m.CommonSearch(), Placeholder: m.CommonSearch()})
		row.Radius(menuItemR)
		in.AutoFocus().OnSubmit(submit)
	})
}

func menuNoMatch(c *ui.Context, query string) {
	ui.Text(c, locales.In(c.Locale()).CommonNoMatch(strings.TrimSpace(query))).FontSize(fontBody).TextColor(c.Theme().TextMuted).
		Wrap().Padding(8, menuRowX)
}

// menuMatches 按 query 筛菜单项，返回命中项的原下标，空 query 时全部。从词首命中的排前面
// （「8」先出 8、80～89，再出 18、28），各档内保持原顺序。
func menuMatches(n int, label func(int) string, query string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]int, 0, n)
	var later []int
	for i := range n {
		s := strings.ToLower(label(i))
		switch {
		case q == "" || wordPrefix(s, q):
			out = append(out, i)
		case strings.Contains(s, q):
			later = append(later, i)
		}
	}
	return append(out, later...)
}

// wordPrefix 判断 q 是否出现在 s 的词首。词按字符类分：数字连成一词、字母连成一词，
// 汉字与标点各自断开，所以「第12话」里的 12 也算词首。
func wordPrefix(s, q string) bool {
	first, _ := utf8.DecodeRuneInString(q)
	for from := 0; from < len(s); {
		j := strings.Index(s[from:], q)
		if j < 0 {
			return false
		}
		j += from
		if prev, _ := utf8.DecodeLastRuneInString(s[:j]); j == 0 || runeClass(prev) == 2 || runeClass(prev) != runeClass(first) {
			return true
		}
		_, size := utf8.DecodeRuneInString(s[j:])
		from = j + size
	}
	return false
}

func runeClass(r rune) int {
	switch {
	case unicode.IsDigit(r):
		return 0
	case unicode.IsLetter(r) && !unicode.Is(unicode.Han, r):
		return 1
	}
	return 2
}
