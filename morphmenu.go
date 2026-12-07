package main

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 开着的菜单按 key 记在 app.menus 里，退场动画放完才删，以便切开另一个菜单时上一个还能缩回。
type choiceMenu struct {
	open   bool
	motion popMotion
	hi     int          // 高亮项在筛出的项里的位置，-1 为无
	seen   bool         // 帧存活标记，按钮未绘制时由 sweepMenus 清理
	items  []menuChoice // 动作菜单点开时定下的项
	width  float32      // 动作菜单点开时按文字量出的宽
	// 搜索框的文字和高亮最后一次按它重置时的值
	query, matched string
	// 指针点开菜单的时刻和落点（相对按钮），键盘点开时为零值。
	pressAt        time.Time
	pressX, pressY float32
}

// 系统默认的连击时限与位移（mygo 的 DefaultDoubleClick 不导出）。
const (
	repeatClickTime = 500 * time.Millisecond
	repeatClickSlop = 5
)

// 面板盖住触发按钮，双击按钮的第二下会落在指针下那一项上。mygo 的连击计数换了元素就归零，
// 这里按开菜单那一下的时刻和落点认连击；认出后顺延时限，接着连点也不算。
func (m *choiceMenu) repeatsOpening(now time.Time, b ui.Element) bool {
	if m.pressAt.IsZero() || now.Sub(m.pressAt) >= repeatClickTime {
		return false
	}
	x, y, _ := b.PointerPosition()
	if max(x-m.pressX, m.pressX-x) > repeatClickSlop || max(y-m.pressY, m.pressY-y) > repeatClickSlop {
		return false
	}
	m.pressAt = now
	return true
}

// gap 为真时在项前留白（设计约定不用分隔线）。
type menuChoice struct {
	label  string
	icon   *ui.SVG // 若同菜单任一项有图标，其余项也保留图标占位以对齐文字
	danger bool
	on     bool
	gap    bool
	do     func()
}

const menuGap = 8

func (a *app) choiceMenu(key string, b ui.Element, at s.Anchor, label string, src popSource, items []menuChoice) {
	if m, _ := a.toggleMenu(key, b); m != nil {
		a.menuPanel(m, key, b, at, label, src, popMenuW, items)
	}
}

// actionMenu 让按钮上的动作菜单（右键菜单同款的项）从按钮水滴变形展开。
// items 只在点开时取一次：选中后状态当场改变，缩回途中的文字与图标不跟着翻。
func (a *app) actionMenu(key string, b ui.Element, at s.Anchor, label string, src popSource, items func() []menuItem) {
	m, opened := a.toggleMenu(key, b)
	if m == nil {
		return
	}
	if opened {
		list := items()
		m.items, m.width = menuChoices(list), menuWidth(list)
	}
	a.menuPanel(m, key, b, at, label, src, m.width, m.items)
}

// 分隔项转成下一项前的留白。
func menuChoices(items []menuItem) []menuChoice {
	out := make([]menuChoice, 0, len(items))
	gap := false
	for _, it := range items {
		if it.separator {
			gap = true
			continue
		}
		out = append(out, menuChoice{label: it.label, icon: it.icon, danger: it.danger, gap: gap, do: it.do})
		gap = false
	}
	return out
}

// toggleMenu 处理按钮点击的开合；返回该按钮的菜单（没开着也不在收起时为 nil）和本帧是否刚点开。
func (a *app) toggleMenu(key string, b ui.Element) (m *choiceMenu, opened bool) {
	c := ui.Current()
	m = a.menus[key]
	if b.Clicked() {
		if m == nil {
			m = &choiceMenu{}
			if a.menus == nil {
				a.menus = map[string]*choiceMenu{}
			}
			a.menus[key] = m
		}
		m.open, m.hi, m.query, m.matched = !m.open, -1, "", ""
		opened = m.open
		a.menu = nil
		m.pressAt = time.Time{}
		if x, y, over := b.PointerPosition(); opened && over {
			m.pressAt, m.pressX, m.pressY = c.Now(), x, y
		}
	}
	return m, opened
}

func (a *app) menuPanel(m *choiceMenu, key string, b ui.Element, at s.Anchor, label string, src popSource, width float32, items []menuChoice) {
	c := ui.Current()
	m.seen = true
	choose := func(it menuChoice) {
		m.open = false
		if it.do != nil {
			it.do()
		}
	}
	// 选项多到要滚时底色不滑：滚动时悬停的项一直在换，滑着的底会拖在后面（阅读器换话菜单也是这样）。
	// 要滚的菜单顶上带搜索框，按项名筛。
	tall := float32(2 * menuPad)
	for _, it := range items {
		tall += menuItemH
		if it.gap {
			tall += menuGap
		}
	}
	slide := tall <= menuMaxH
	search := !slide
	shown := menuMatches(len(items), func(i int) string { return items[i].label }, m.query)
	if m.query != m.matched {
		// 打字时高亮第一项，回车就选它
		m.matched, m.hi = m.query, -1
		if m.query != "" && len(shown) > 0 {
			m.hi = 0
		}
	}
	step := func(d int) {
		if len(shown) == 0 {
			return
		}
		if m.hi < 0 {
			m.hi = len(shown)
			if d > 0 {
				m.hi = -1
			}
		}
		m.hi = ((m.hi+d)%len(shown) + len(shown)) % len(shown)
	}
	enter := func() {
		if m.hi >= 0 && m.hi < len(shown) {
			choose(items[shown[m.hi]])
		}
	}
	iconed := slices.ContainsFunc(items, func(it menuChoice) bool { return it.icon != nil })
	popMorph(b, &m.open, &m.motion, src, menuR, func(p ui.Element) {
		p.AttachTo(b, at, at).Width(max(width, b.Bounds().W)).MaxHeight(menuMaxH).Label(label)
		if !search {
			p.AutoFocus()
		}
		p.OnShortcut(0, ui.KeyDown, func() { step(1) })
		p.OnShortcut(0, ui.KeyUp, func() { step(-1) })
		p.OnShortcut(0, ui.KeyEnter, enter)
	}, func() {
		if search {
			menuSearch(&m.query, enter)
		}
		ui.ScrollView().Style(s.Shrink(1)).Children(func() {
			ui.Column().Style(s.Padding(menuPad - 1)).Children(func() {
				if len(shown) == 0 {
					menuNoMatch(m.query)
					return
				}
				// 先建出所有项、读完悬停再上底色：边建边改 hi，指针折返那一帧新旧两项会同时亮着，底色瞬移。
				// 按原下标定键，筛选时各项的悬停与动画状态跟着项走。
				rows := make([]ui.Element, len(shown))
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for k, i := range shown {
					it := items[i]
					if it.gap && m.query == "" {
						ui.Box().Style(s.Height(menuGap))
					}
					rows[k] = ui.ButtonBase().Key(i).Label(it.label).Checked(it.on).Style(s.Height(menuItemH), s.Padding(0, menuRowX), s.Gap(menuRowX), s.Radius(menuItemR), s.Align(s.Center))
					if rows[k].Hovered() {
						m.hi = k
					}
				}
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for k, i := range shown {
					it, item := items[i], rows[k]
					fill := s.RGBA(128, 128, 128, 0.16)
					if m.hi == k && !slide {
						item.Background(fill)
					}
					now := c.Now()
					item.OnClick(func() {
						if !m.repeatsOpening(now, b) {
							choose(it)
						}
					}).Children(func() {
						if m.hi == k && slide {
							rowSlide(m, fill, menuItemR)
						}
						fg := s.Palette.Text
						if it.danger {
							fg = dangerText(c.Theme())
						}
						if iconed {
							menuIcon(item, it.icon, fg, m.hi == k)
						}
						name := ui.Text(it.label).Style(s.FontSize(fontBody), s.TextColor(fg), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						if it.on {
							// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
							name.FontWeight(600)
							ui.Icon(iconCheck).Size(13, 13).Style(s.NoShrink(true))
						}
					})
				}
			})
		})
	})
	if !m.open && m.motion.closed() {
		delete(a.menus, key)
	}
}

// 每帧末清理未绘制按钮对应的菜单，防止按钮重新出现时误保留或补播退场动画。
func (a *app) sweepMenus() {
	for k, m := range a.menus {
		if !m.seen {
			delete(a.menus, k)
		}
		m.seen = false
	}
}
