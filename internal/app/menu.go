package app

import (
	"slices"
	"strings"
	"time"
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
	// keyboard：用键盘打开，一开就高亮第一项；用鼠标打开时不预先高亮，免得第一项的图标一开就播动效
	keyboard bool
	child    *popMenu // 开着的二级菜单
	childOf  int      // child 由哪一项展开
	leave    uint64   // 指针移到别的项后延迟收起二级菜单，序号变了就作废
	// highlight 高亮第 i 项（含画面），菜单画出来后才有：指针移进二级菜单时父菜单要回到展开它的那一项
	highlight func(i int)
}

// separator 仅占位留白，按设计约定不画分隔线。
type menuItem struct {
	label     string
	hint      string // 右侧的弱化小注
	danger    bool
	separator bool
	on        bool       // 开关类操作此刻是开着的：右侧打勾
	icon      *ui.SVG    // 若同菜单任一项有图标，其余项也保留图标占位以对齐文字
	sub       []menuItem // 二级菜单；有它时 do 不用
	do        func()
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
	menuMarkW = 13 // 右侧的勾与二级菜单箭头
	menuMaxH  = 360
	popMenuW  = 220
	// subLeave 是指针移到别的项后二级菜单还留多久：斜着移向二级菜单时会擦过下面的项
	subLeave = 300 * time.Millisecond
)

// setMenu 打开右键菜单。没有可选项时不开：开着的菜单会压住提示条，
// 而空菜单没有面板，点外面和 Esc 都关不掉它。
func (a *app) setMenu(m *popMenu) {
	if len(m.items) > 0 {
		m.childOf = -1
		m.hi = -1
		if m.keyboard {
			m.hi = firstChoosable(m.items)
		}
		a.menu = m
	}
}

func firstChoosable(items []menuItem) int {
	return slices.IndexFunc(items, func(it menuItem) bool { return !it.separator })
}

func (a *app) openMenuAtPoint(at ui.Point, key any, label string, items []menuItem) {
	a.setMenu(&popMenu{key: key, x: at.X, y: at.Y, label: label, items: items, ox: at.X, oy: at.Y})
}

func (a *app) openMenuAt(e ui.Element, key any, label string, items []menuItem, byKey bool) {
	b := e.Bounds()
	x, y := b.X+60, b.Y+b.H-8
	a.setMenu(&popMenu{key: key, x: x, y: y, label: label, items: items, ox: x, oy: y, keyboard: byKey})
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
	// 开着的时候窗口可能缩小，避让边缘要跟着窗口尺寸重算
	bounds := func() (float32, float32) {
		if sz := winSize.Get(); sz.Width > 0 && sz.Height > 0 {
			return sz.Width, sz.Height
		}
		return w, h
	}
	ui.DynamicOn(live(func() *popMenu { return a.menu }), func(m *popMenu) {
		if m == nil {
			return
		}
		ui.Overlay(func() { a.popPanel(m, nil, bounds) })
	})
}

// popPanel 画一层菜单。二级菜单作为附着在父面板里的浮层画：在它上面按下不算按在父面板外面。
func (a *app) popPanel(m, parent *popMenu, bounds func() (float32, float32)) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	closeAll := act(func() { a.menu = nil })
	closeSelf := closeAll
	if parent != nil {
		closeSelf = act(func() {
			if parent.child == m {
				parent.child, parent.childOf = nil, -1
			}
		})
	}
	choosable := func(i int) bool { return i >= 0 && i < len(m.items) && !m.items[i].separator }
	hi := ui.NewSignal(m.hi)
	setHi := func(i int) {
		m.hi = i
		hi.Set(i)
	}
	m.highlight = setHi
	step := func(d int) {
		n := len(m.items)
		cur := hi.Peek()
		if cur < 0 && d < 0 {
			cur = n
		}
		for k := 1; k <= n; k++ {
			i := ((cur+d*k)%n + n) % n
			if choosable(i) {
				setHi(i)
				return
			}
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
		m.width = menuWidth(m.items)
	}
	place := func() style.Attr {
		bw, bh := bounds()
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
	// openSub 展开第 i 项的二级菜单，挂在这一项旁边（见下面的 AttachTo）。
	openSub := func(i int, byKey bool) {
		if m.child != nil && m.childOf == i {
			return
		}
		sub := &popMenu{label: m.items[i].label, items: m.items[i].sub, childOf: -1, hi: -1, keyboard: byKey}
		if byKey {
			sub.hi = firstChoosable(sub.items)
		}
		m.child, m.childOf = sub, i
		m.leave++
	}
	runItem := act1(func(it menuItem) {
		a.menu = nil
		if it.do != nil {
			it.do()
		}
	})
	key := "popmenu"
	if parent != nil {
		key = "popmenu-sub"
	}
	panel := ui.Column().Key(key).Label(m.label).AutoFocus().Style(style.Padding(menuPad-1), style.Radius(menuR))
	if parent == nil {
		panel.Style(style.Position(style.Absolute), style.Dynamic(place))
	} else {
		// 上移一个内边距，第一项与展开它的那一项对齐
		panel.Style(style.Width(m.width), style.Margin(-menuPad, 0, 0, 0))
	}
	panelGlass(panel)
	popIn(panel, menuEnterScale, 0, menuExit)
	panel.OnShortcut(0, ui.KeyEscape, closeSelf)
	panel.OnShortcut(0, ui.KeyDown, func() { step(1) })
	panel.OnShortcut(0, ui.KeyUp, func() { step(-1) })
	if parent != nil {
		panel.OnShortcut(0, ui.KeyLeft, closeSelf)
		// 指针回到二级菜单上：取消收起，父菜单仍高亮展开它的那一项
		panel.OnHover(func(in bool) {
			if in {
				parent.leave++
				if parent.childOf >= 0 && parent.highlight != nil {
					parent.highlight(parent.childOf)
				}
			}
		})
	} else {
		panel.OnPressOutside(closeAll)
	}
	items := make([]ui.Element, len(m.items))
	enter := func(byKey bool) {
		idx := hi.Peek()
		switch {
		case !choosable(idx):
		case m.items[idx].sub != nil:
			openSub(idx, byKey)
		default:
			runItem(m.items[idx])
		}
	}
	panel.OnShortcut(0, ui.KeyEnter, act(func() { enter(true) }))
	panel.OnShortcut(0, ui.KeyRight, act(func() {
		if idx := hi.Peek(); choosable(idx) && m.items[idx].sub != nil {
			openSub(idx, true)
		}
	}))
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
			item := ui.ButtonBase().Key(i).Label(it.label).Checked(it.on).Style(
				style.Height(menuItemH), style.Padding(0, menuRowX), style.Gap(menuRowX),
				style.Radius(menuItemR), style.Align(style.Center), style.Justify(style.Start),
			)
			items[i] = item
			item.OnHover(func(in bool) {
				hov.Set(in)
				if !in {
					return
				}
				setHi(i)
				switch {
				case it.sub != nil:
					openSub(i, false)
					touch()
				case m.child != nil:
					m.leave++
					seq := m.leave
					c.After(subLeave, act(func() {
						if m.leave == seq && m.child != nil && m.hi != m.childOf {
							m.child, m.childOf = nil, -1
						}
					}))
				}
			})
			item.OnClick(act(func() {
				setHi(i)
				enter(false)
			}))
			item.Children(func() {
				ui.Show(func() bool { return hi.Get() == i }, func() {
					rowSlide(m, style.RGBA(128, 128, 128, 0.16), menuItemR)
				})
				if iconed {
					menuIconLive(hov.Get, it.icon, fg, func() bool { return hi.Get() == i })
				}
				label := style.Of(style.FontSize(fontBody), style.TextColor(fg), style.SingleLine(true), style.MinWidth(0), style.Grow(1))
				if it.danger {
					ui.Text(it.label).Style(label)
				} else {
					glassText(it.label).Style(label)
				}
				if it.hint != "" {
					glassText(it.hint).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				}
				switch {
				case it.sub != nil:
					mark := ui.Icon(iconChevron).Style(style.Width(menuMarkW), style.Height(menuMarkW), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
					applyGlassInk(mark)
				case it.on:
					mark := ui.Icon(iconCheck).Style(style.Width(menuMarkW), style.Height(menuMarkW), style.NoShrink(true))
					applyGlassInk(mark)
				}
			})
		}
		// 挂在展开它的那一项上：在二级菜单里按下不算按在父菜单外面；右边放不下时框架翻到左边
		ui.DynamicOn(live(func() *popMenu { return m.child }), func(sub *popMenu) {
			if sub == nil || m.childOf < 0 || m.childOf >= len(items) {
				return
			}
			ui.AttachTo(items[m.childOf], ui.Placement{Side: ui.SideRight, Offset: menuPad, EdgeMargin: edge}, func(ui.Element) {
				a.popPanel(sub, m, bounds)
			})
		})
	})
}

// menuWidth 取能放下最长一项（连同右侧的小注、勾或箭头）的宽度，不小于 popMenuW。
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
		w := shapeText(it.label, attr, 0).Width + padding
		if it.hint != "" {
			w += menuRowX + shapeText(it.hint, attr, 0).Width
		}
		if it.on || it.sub != nil {
			w += menuRowX + menuMarkW
		}
		width = max(width, w)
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
	glassGlyph(icon, menuIconW, iconAnimOpts{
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
	glassText(locales.In(c.Locale()).CommonNoMatch(strings.TrimSpace(query))).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.Padding(8, menuRowX))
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
