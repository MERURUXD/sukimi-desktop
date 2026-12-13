package main

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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

// setMenu 打开右键菜单。没有可选项时不开：开着的菜单会压住提示条，
// 而空菜单没有面板，点外面和 Esc 都关不掉它。
func (a *app) setMenu(m *popMenu) {
	if len(m.items) > 0 {
		a.menu = m
	}
}

func (a *app) openMenuAtPoint(at ui.Point, key any, label string, items []menuItem) {
	a.setMenu(&popMenu{key: key, x: at.X, y: at.Y, label: label, items: items, ox: at.X, oy: at.Y})
}

func (a *app) openMenuAt(e ui.Element, key any, label string, items []menuItem, byKey bool) {
	b := e.Bounds()
	x, y := b.X+60, b.Y+b.H-8
	a.setMenu(&popMenu{key: key, x: x, y: y, label: label, items: items, ox: x, oy: y})
}

func (a *app) openMenuBelow(e ui.Element, key any, label string, items []menuItem) {
	b := e.Bounds()
	a.setMenu(&popMenu{key: key, x: b.X + b.W, y: b.Y + b.H + 4, alignRight: true, label: label, items: items,
		ox: b.X + b.W, oy: b.Y + b.H})
}

// anyMenuOpen 报告是否开着右键菜单或下拉菜单。
func (a *app) anyMenuOpen() bool {
	if a.menu != nil {
		return true
	}
	for _, m := range a.menus {
		if m.open {
			return true
		}
	}
	return false
}

func (a *app) rowMenuOpen(key any) func() bool {
	return live(func() bool { return a.menu != nil && a.menu.key == key })
}

func (a *app) rowMenu(e ui.Element, key any, label string, items func() []menuItem) bool {
	e.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 1 {
			a.openMenuAtPoint(ev.Window, key, label, items())
			touch()
		}
	})
	openKey := act(func() { a.openMenuAt(e, key, label, items(), true) })
	e.OnShortcut(0, ui.KeyContextMenu, openKey)
	e.OnShortcut(ui.Shift, ui.KeyF10, openKey)
	return a.menu != nil && a.menu.key == key
}

func (a *app) menuView(w, h float32) {
	c := ui.Current()
	winSize := c.Size()
	ui.DynamicOn(live(func() *popMenu { return a.menu }), func(m *popMenu) {
		if m == nil {
			return
		}
		t := ui.Untrack(c.Theme)
		closeMenu := act(func() { a.menu = nil })
		choosable := func(i int) bool { return i >= 0 && i < len(m.items) && !m.items[i].separator }
		initHi := m.hi
		if !choosable(initHi) {
			initHi = -1
			for i := range m.items {
				if choosable(i) {
					initHi = i
					break
				}
			}
		}
		m.hi = initHi
		hi := ui.NewSignal(initHi)
		step := func(d int) {
			cur := hi.Peek()
			for k := 1; k <= len(m.items); k++ {
				i := ((cur+d*k)%len(m.items) + len(m.items)) % len(m.items)
				if choosable(i) {
					m.hi = i
					hi.Set(i)
					return
				}
			}
		}
		runItem := act1(func(it menuItem) {
			a.menu = nil
			if it.do != nil {
				it.do()
			}
		})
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
			m.width = menuWidth(m.items)
		}
		// 开着的时候窗口可能缩小，避让边缘要跟着窗口尺寸重算
		place := func() style.Attr {
			bw, bh := w, h
			if sz := winSize.Get(); sz.Width > 0 && sz.Height > 0 {
				bw, bh = sz.Width, sz.Height
			}
			width := m.width
			if bw > 2*edge {
				width = min(width, bw-2*edge)
			}
			x, y := m.x, m.y
			if m.alignRight {
				x -= width
			}
			if bw > 0 {
				x = max(edge, min(x, bw-width-edge))
			}
			if bh > 0 {
				y = max(edge, min(y, bh-tall-edge))
			}
			return style.Of(style.Left(x), style.Top(y), style.Width(width), style.Origin(clamp01((m.ox-x)/width), clamp01((m.oy-y)/tall)))
		}
		ui.Overlay(func() {
			panel := ui.Column().Key("popmenu").Label(m.label).AutoFocus().Style(
				style.Position(style.Absolute), style.Padding(menuPad-1), style.Radius(menuR), style.Dynamic(place),
			)
			panelGlass(panel)
			popIn(panel, menuEnterScale, 0, menuExit)
			panel.OnShortcut(0, ui.KeyEscape, closeMenu)
			panel.OnShortcut(0, ui.KeyDown, func() { step(1) })
			panel.OnShortcut(0, ui.KeyUp, func() { step(-1) })
			panel.OnShortcut(0, ui.KeyEnter, func() {
				if idx := hi.Peek(); choosable(idx) {
					runItem(m.items[idx])
				}
			})
			panel.OnPressOutside(closeMenu)
			panel.Children(func() {
				for i, it := range m.items {
					i, it := i, it
					if it.separator {
						ui.Box().Style(style.Height(8))
						continue
					}
					fg := style.Palette.Text
					if it.danger {
						fg = dangerText(t)
					}
					hov := ui.NewSignal(false)
					item := ui.ButtonBase().Key(i).Label(it.label).Style(
						style.Height(menuItemH), style.Padding(0, menuRowX), style.Gap(menuRowX),
						style.Radius(menuItemR), style.Align(style.Center), style.Justify(style.Start),
					)
					item.OnHover(func(in bool) {
						hov.Set(in)
						if in {
							m.hi = i
							hi.Set(i)
						}
					})
					item.OnClick(func() { runItem(it) })
					item.Children(func() {
						ui.Show(func() bool { return hi.Get() == i }, func() {
							rowSlide(m, style.RGBA(128, 128, 128, 0.16), menuItemR)
						})
						if iconed {
							menuIconLive(hov.Get, it.icon, fg, func() bool { return hi.Get() == i })
						}
						if it.danger {
							ui.Text(it.label).Style(style.FontSize(fontBody), style.TextColor(fg), style.SingleLine(true), style.MinWidth(0))
						} else {
							glassText(it.label).Style(style.FontSize(fontBody), style.TextColor(fg), style.SingleLine(true), style.MinWidth(0))
						}
					})
				}
			})
		})
	})
}

// menuWidth 取能放下最长一项的宽度，不小于 popMenuW。
func menuWidth(items []menuItem) float32 {
	padding := float32(2*menuPad + 2*menuRowX)
	if slices.ContainsFunc(items, func(it menuItem) bool { return it.icon != nil }) {
		padding += menuIconW + menuRowX
	}
	width := float32(popMenuW)
	attr := style.FontSize(fontBody)
	for _, it := range items {
		if it.separator {
			continue
		}
		textWidth := shapeText(it.label, attr, 0).Width
		width = max(width, textWidth+padding)
	}
	return width
}

// choiceWidth 取能放下最长一项（连同右侧的小注与勾）的宽度，不小于 popMenuW。
func choiceWidth(items []menuChoice) float32 {
	padding := float32(2*menuPad + 2*menuRowX)
	if slices.ContainsFunc(items, func(it menuChoice) bool { return it.icon != nil }) {
		padding += menuIconW + menuRowX
	}
	width := float32(popMenuW)
	for _, it := range items {
		w := shapeText(it.label, style.Of(style.FontSize(fontBody), style.FontWeight(600)), 0).Width + padding
		if it.hint != "" {
			w += menuRowX + shapeText(it.hint, style.FontSize(fontBody), 0).Width
		}
		if it.on {
			w += menuRowX + 13
		}
		width = max(width, w)
	}
	return width
}

// 带图标菜单的图标列；icon 为 nil 时只占位；悬停或键盘高亮该项时播放图标动效。
func menuIcon(host ui.Element, icon *ui.SVG, fg style.Color, active bool) {
	menuIconLive(nil, icon, fg, func() bool { return active })
}

func menuIconLive(hovered func() bool, icon *ui.SVG, fg style.Color, active func() bool) {
	if icon == nil {
		ui.Box().Style(style.Width(menuIconW), style.Height(menuIconW), style.NoShrink(true))
		return
	}
	animIcon(icon, menuIconW, iconAnimOpts{
		Hovered: hovered,
		Active:  active,
		Color:   fg,
	})
}

// 比 t.Danger 柔和，避免在玻璃底上过刺眼。
func dangerText(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#f0a79c")
	}
	return style.Hex("#9a3a31")
}

// menuSearch 是要滚的菜单顶上的搜索框，菜单一开就聚焦，回车选高亮的项。同层的菜单项圆角一致。
func menuSearch(query *string, submit func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(style.Padding(menuPad-1, menuPad-1, 0, menuPad-1), style.NoShrink(true)).Children(func() {
		row, in := kitTextInput(query, kitInputOpts{Search: true, Label: m.CommonSearch(), Placeholder: m.CommonSearch()})
		row.Style(style.Radius(menuItemR))
		in.AutoFocus()
		in.OnSubmit(act(submit))
	})
}

func menuNoMatch(query string) {
	c := ui.Current()
	ui.Text(locales.In(c.Locale()).CommonNoMatch(strings.TrimSpace(query))).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(8, menuRowX))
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
