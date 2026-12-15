package app

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 开着的菜单按 key 记在 app.menus 里，退场动画放完才删，以便切开另一个菜单时上一个还能缩回。
type choiceMenu struct {
	press  func() // 触发按钮的点击
	open   bool
	motion popMotion
	hi     int          // 高亮项在筛出的项里的位置，-1 为无
	binds  int          // 挂着它的按钮数，归零后由 sweepMenus 清理
	items  []menuChoice // 动作菜单点开时定下的项
	width  float32      // 动作菜单点开时按文字量出的宽
	// 搜索框的文字和高亮最后一次按它重置时的值
	query, matched string
	// 指针点开菜单的时刻和落点（窗口坐标），键盘点开时为零值。
	pressAt        time.Time
	pressX, pressY float32
	lastPtr        ui.Point
	hasPtr         bool
}

// 系统默认的连击时限与位移（mygo 的 DefaultDoubleClick 不导出）。
const (
	repeatClickTime = 500 * time.Millisecond
	repeatClickSlop = 5
)

// 面板盖住触发按钮，双击按钮的第二下会落在指针下那一项上。mygo 的连击计数换了元素就归零，
// 这里按开菜单那一下的时刻和落点认连击；认出后顺延时限，接着连点也不算。
func (m *choiceMenu) repeatsOpening(now time.Time, at ui.Point, have bool) bool {
	if m.pressAt.IsZero() || now.Sub(m.pressAt) > repeatClickTime || !have {
		return false
	}
	if math.Abs(float64(at.X-m.pressX)) <= repeatClickSlop && math.Abs(float64(at.Y-m.pressY)) <= repeatClickSlop {
		m.pressAt = now
		return true
	}
	return false
}

// gap 为真时在项前留白（设计约定不用分隔线）。
type menuChoice struct {
	label  string
	hint   string  // 右侧的弱化小注，比如这一项的数量
	icon   *ui.SVG // 若同菜单任一项有图标，其余项也保留图标占位以对齐文字
	danger bool
	on     bool
	gap    bool
	do     func()
}

const menuGap = 8

func morphPlacement(b ui.Element, at s.Anchor) ui.Placement {
	h := b.Bounds().H
	switch at {
	case s.AnchorTopRight, s.AnchorTopEnd:
		return ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: -h}
	case s.AnchorTop:
		return ui.Placement{Side: ui.SideBottom, Align: s.Center, Offset: -h}
	case s.AnchorBottomLeft, s.AnchorBottomStart:
		return ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: -h}
	case s.AnchorBottomRight, s.AnchorBottomEnd:
		return ui.Placement{Side: ui.SideTop, Align: s.End, Offset: -h}
	case s.AnchorBottom:
		return ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: -h}
	default:
		return ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: -h}
	}
}

func (a *app) choiceMenu(key string, b ui.Element, at s.Anchor, label string, src popSource, items []menuChoice) {
	a.choiceMenuLive(key, b, at, label, src, func() []menuChoice { return items })
}

func (a *app) choiceMenuLive(key string, b ui.Element, at s.Anchor, label string, src popSource, items func() []menuChoice) {
	m := a.bindMenuButton(key, b, nil)
	a.menuPanelLive(m, key, b, at, label, src, func() float32 { return choiceWidth(items()) }, items)
}

// actionMenu 让按钮上的动作菜单（右键菜单同款的项）从按钮水滴变形展开。
// items 只在点开时取一次：选中后状态当场改变，缩回途中的文字与图标不跟着翻。
func (a *app) actionMenu(key string, b ui.Element, at s.Anchor, label string, src popSource, items func() []menuItem) {
	m := a.bindMenuButton(key, b, func(m *choiceMenu) {
		list := items()
		m.items, m.width = menuChoices(list), menuWidth(list)
	})
	a.menuPanelLive(m, key, b, at, label, src, func() float32 { return m.width }, func() []menuChoice { return m.items })
}

func (a *app) bindMenuButton(key string, b ui.Element, onOpen func(*choiceMenu)) *choiceMenu {
	c := ui.Current()
	// 开着时按钮被重建，接回原来的菜单
	m := a.menus[key]
	if m == nil {
		m = &choiceMenu{}
	}
	m.binds++
	ui.OnCleanup(func() {
		if m.binds--; m.binds == 0 && a.menuSweep != nil {
			a.menuSweep.Start()
		}
	})
	b.OnPointer(func(e ui.PointerEvent) {
		if e.Kind == ui.PointerPress && e.Button == 0 {
			m.lastPtr, m.hasPtr = e.Window, true
		}
	})
	m.press = act(func() {
		m.open, m.hi, m.query, m.matched = !m.open, -1, "", ""
		a.menu = nil
		m.pressAt = time.Time{}
		if m.open {
			if a.menus == nil {
				a.menus = map[string]*choiceMenu{}
			}
			a.menus[key] = m
			if m.hasPtr {
				m.pressAt, m.pressX, m.pressY = c.Now(), m.lastPtr.X, m.lastPtr.Y
				m.hasPtr = false
			}
			if onOpen != nil {
				onOpen(m)
			}
		}
	})
	b.OnClick(m.press)
	return m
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
		out = append(out, menuChoice{label: it.label, hint: it.hint, icon: it.icon, danger: it.danger, on: it.on, gap: gap, do: it.do})
		gap = false
	}
	return out
}

func (a *app) menuPanel(m *choiceMenu, key string, b ui.Element, at s.Anchor, label string, src popSource, width float32, items []menuChoice) {
	a.menuPanelLive(m, key, b, at, label, src, func() float32 { return width }, func() []menuChoice { return items })
}

func (a *app) menuPanelLive(m *choiceMenu, key string, b ui.Element, at s.Anchor, label string, src popSource, width func() float32, getItems func() []menuChoice) {
	c := ui.Current()
	src.reopen = m.press
	popMorph(b, &m.open, &m.motion, src, menuR, func() ui.Placement { return morphPlacement(b, at) }, func(p ui.Element) {
		p.Label(label).Style(
			s.Width(func() s.Length { return s.Px(max(width(), b.Bounds().W)) }),
			s.MaxHeight(menuMaxH),
		)
		// 面板撤掉时已经收完，菜单随之删掉。挂在面板上而不是内容上：减少动画时内容先撤。
		ui.OnCleanup(func() {
			if !m.open && m.motion.closed() && a.menus[key] == m {
				delete(a.menus, key)
			}
		})
	}, func() {
		items := ui.Untrack(getItems)
		tall := float32(2 * menuPad)
		for _, it := range items {
			tall += menuItemH
			if it.gap {
				tall += menuGap
			}
		}
		slide := tall <= menuMaxH
		search := !slide
		hi := ui.NewSignal(m.hi)
		shownOf := func() []int {
			cur := getItems()
			return menuMatches(len(cur), func(i int) string { return cur[i].label }, m.query)
		}
		choose := act1(func(it menuChoice) {
			m.open = false
			if it.do != nil {
				it.do()
			}
		})
		step := func(d int) {
			shown := shownOf()
			if len(shown) == 0 {
				return
			}
			cur := hi.Peek()
			if cur < 0 {
				cur = len(shown)
				if d > 0 {
					cur = -1
				}
			}
			cur = ((cur+d)%len(shown) + len(shown)) % len(shown)
			m.hi = cur
			hi.Set(cur)
		}
		enter := func() {
			shown := shownOf()
			cur := hi.Peek()
			list := getItems()
			if cur >= 0 && cur < len(shown) && shown[cur] < len(list) {
				choose(list[shown[cur]])
			}
		}
		// 焦点只用于接键盘，环留给菜单项，不围着整块菜单内容画。
		host := ui.Column().FocusRing(false).Style(s.Shrink(1), s.MinHeight(0))
		if !search {
			host.AutoFocus()
			// 收起途中重开时面板还在，AutoFocus 不会再生效。
			ui.Watch(live(func() bool { return m.open }), func(open, was bool) {
				if open && !was {
					host.Focus()
				}
			})
		}
		host.OnShortcut(0, ui.KeyDown, func() { step(1) })
		host.OnShortcut(0, ui.KeyUp, func() { step(-1) })
		host.OnShortcut(0, ui.KeyEnter, enter)
		host.Children(func() {
			if search {
				menuSearch(&m.query, enter)
			}
			ui.Watch(live(func() string { return m.query }), func(q, _ string) {
				if q != m.matched {
					m.matched = q
					next := -1
					if q != "" && len(shownOf()) > 0 {
						next = 0
					}
					m.hi = next
					hi.Set(next)
				}
			})
			ui.ScrollView().Style(s.Shrink(1)).Children(func() {
				ui.Column().Style(s.Padding(menuPad - 1)).Children(func() {
					ui.Dynamic(func() {
						epoch.Get()
						curItems := getItems()
						shown := menuMatches(len(curItems), func(i int) string { return curItems[i].label }, m.query)
						if len(shown) == 0 {
							menuNoMatch(m.query)
							return
						}
						iconed := slices.ContainsFunc(curItems, func(it menuChoice) bool { return it.icon != nil })
						for k, i := range shown {
							k, it := k, curItems[i]
							if it.gap && m.query == "" {
								ui.Box().Style(s.Height(menuGap))
							}
							hov := ui.NewSignal(false)
							var clickAt ui.Point
							var hasClick bool
							item := ui.ButtonBase().Key(i).Label(it.label).Checked(it.on).Style(
								s.Height(menuItemH), s.Padding(0, menuRowX), s.Gap(menuRowX),
								s.Radius(menuItemR), s.Align(s.Center),
							)
							fill := s.RGBA(128, 128, 128, 0.16)
							if !slide {
								item.Style(s.Background(func() s.Color {
									if hi.Get() == k {
										return fill
									}
									return s.Transparent
								}))
							}
							item.OnHover(func(in bool) {
								hov.Set(in)
								if in {
									m.hi = k
									hi.Set(k)
								}
							})
							item.OnPointer(func(e ui.PointerEvent) {
								if e.Kind == ui.PointerPress && e.Button == 0 {
									clickAt, hasClick = e.Window, true
								}
							})
							item.OnClick(func() {
								if !m.repeatsOpening(c.Now(), clickAt, hasClick) {
									choose(it)
								}
								hasClick = false
							})
							item.Children(func() {
								if slide {
									ui.Show(func() bool { return hi.Get() == k }, func() {
										rowSlide(m, fill, menuItemR)
									})
								}
								fg := s.Palette.Text
								if it.danger {
									fg = dangerText(ui.Untrack(c.Theme))
								}
								if iconed {
									menuIconLive(hov.Get, it.icon, fg, func() bool { return hi.Get() == k })
								}
								weight := s.Weight(400)
								if it.on {
									weight = 600
								}
								label := ui.Text(it.label).Style(s.FontSize(fontBody), s.FontWeight(weight), s.TextColor(fg), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
								if !it.danger {
									applyGlassInk(label)
								}
								if it.hint != "" {
									glassText(it.hint).Style(s.FontSize(fontBody), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
								}
								if it.on {
									mark := ui.Icon(iconCheck).Style(s.Width(13), s.Height(13), s.NoShrink(true))
									applyGlassInk(mark)
								}
							})
						}
					})
				})
			})
		})
	})
}

// sweepMenus 删掉按钮已经撤掉的菜单，防止按钮重新出现时仍开着。要等同一帧里的重建做完再扫。
func (a *app) sweepMenus() {
	for k, m := range a.menus {
		if m.binds == 0 {
			delete(a.menus, k)
		}
	}
}
