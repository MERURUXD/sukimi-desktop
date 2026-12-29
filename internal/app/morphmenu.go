package app

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Track open menus by key in app.menus and retain them through exit, allowing the old menu to contract while another opens.
type choiceMenu struct {
	press  func() // Click handler for the trigger.
	open   bool
	motion popMotion
	hi     int          // Highlighted index within filtered items; -1 means none.
	binds  int          // Number of mounted triggers. sweepMenus cleans up after it reaches zero.
	items  []menuChoice // Action list captured when the menu opens.
	width  float32      // Menu width measured from labels at open time.
	// Search input and its last value used to reset the highlight.
	query, matched string
	// Pointer opening time and window position; zero values for keyboard opening.
	pressAt        time.Time
	pressX, pressY float32
	lastPtr        ui.Point
	hasPtr         bool
	keyboard       bool
	shelves        *shelfPicker // This button opens the shelf menu.
}

// System default double-click limits for time and movement; MyGo's DefaultDoubleClick is not exported.
const (
	repeatClickTime = 500 * time.Millisecond
	repeatClickSlop = 5
)

// An opening panel covers its trigger, so the second click can hit a menu item and MyGo's click count resets on the element change.
// Use the original click's time and position to suppress the second click. Extend the window on a match to suppress rapid repeats too.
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

// gap adds whitespace before an item; menus use no separator rule.
type menuChoice struct {
	label     string
	hint      string  // Muted trailing annotation, such as a count.
	icon      *ui.SVG // Reserve icon width for all items whenever any item has an icon.
	danger    bool
	checkable bool
	on        bool
	gap       bool
	do        func()
	// As menuItem's two-step fields.
	armed       func() bool
	confirm     string
	confirmHint string
}

// shown returns the item as it reads now.
func (it menuChoice) shown() menuChoice {
	if it.armed != nil && it.armed() {
		it.label, it.hint = it.confirm, it.confirmHint
	}
	return it
}

// menuItemKey captures all visible fields of menuChoice, excluding the do callback.
type menuItemKey struct {
	label     string
	hint      string
	icon      *ui.SVG
	danger    bool
	checkable bool
	on        bool
	gap       bool
}

func menuItemsMatch(prev []menuItemKey, cur []menuChoice) bool {
	if len(prev) != len(cur) {
		return false
	}
	for i, it := range cur {
		p := prev[i]
		if p.label != it.label || p.hint != it.hint || p.icon != it.icon || p.danger != it.danger || p.checkable != it.checkable || p.on != it.on || p.gap != it.gap {
			return false
		}
	}
	return true
}

const menuGap = 8

// morphPlacement lays the panel over its trigger b, growing from the corner at.
func morphPlacement(m *popMotion, b ui.Element, at s.Anchor) ui.Placement {
	m.sawButton(b)
	h := m.buttonH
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

// actionMenu morphs the trigger into a drop-shaped menu using the same items as the context menu.
// Capture items only at open time so a selection does not replace text or icons during contraction.
func (a *app) actionMenu(key string, b ui.Element, at s.Anchor, label string, src popSource, items func() []menuItem) {
	m := a.bindMenuButton(key, b, func(m *choiceMenu) {
		list := items()
		m.items, m.width = menuChoices(list), menuWidth(list)
	})
	a.menuPanelLive(m, key, b, at, label, src, func() float32 { return m.width }, func() []menuChoice { return m.items })
}

func (a *app) bindMenuButton(key string, b ui.Element, onOpen func(*choiceMenu)) *choiceMenu {
	c := ui.Current()
	// Reconnect a trigger rebuilt while its menu is open to the same menu state.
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
		m.motion.sawButton(b)
		m.open, m.hi, m.query, m.matched = !m.open, -1, "", ""
		a.menu = nil
		m.pressAt = time.Time{}
		if m.open {
			if a.menus == nil {
				a.menus = map[string]*choiceMenu{}
			}
			a.menus[key] = m
			m.keyboard = !m.hasPtr
			if m.hasPtr {
				m.pressAt, m.pressX, m.pressY = c.Now(), m.lastPtr.X, m.lastPtr.Y
				m.hasPtr = false
			}
			if onOpen != nil {
				onOpen(m)
			}
		}
	})
	b.HasPopup(ui.PopupMenu).Expanded(live(func() bool { return m.open }))
	b.OnClick(m.press)
	return m
}

// Turn a separator into leading space on the next item.
func menuChoices(items []menuItem) []menuChoice {
	out := make([]menuChoice, 0, len(items))
	gap := false
	for _, it := range items {
		if it.separator {
			gap = true
			continue
		}
		out = append(out, menuChoice{label: it.label, hint: it.hint, icon: it.icon, danger: it.danger, checkable: it.checkable, on: it.on, gap: gap, do: it.do, armed: it.armed, confirm: it.confirm, confirmHint: it.confirmHint})
		gap = false
	}
	return out
}

func (a *app) menuPanelLive(m *choiceMenu, key string, b ui.Element, at s.Anchor, label string, src popSource, width func() float32, getItems func() []menuChoice) {
	raw := getItems
	getItems = func() []menuChoice {
		list := raw()
		if !slices.ContainsFunc(list, func(it menuChoice) bool { return it.armed != nil }) {
			return list
		}
		out := make([]menuChoice, len(list))
		for i, it := range list {
			out[i] = it.shown()
		}
		return out
	}
	c := ui.Current()
	src.reopen = m.press
	src.modal = true
	press := &menuPress{
		open:    func() bool { return m.open },
		elastic: func() bool { return m.motion.phase == popOpen },
	}
	src.press = press
	var onTab func(back bool)
	src.onTab = func(back bool) {
		if onTab != nil {
			onTab(back)
		}
	}
	popMorph(b, &m.open, &m.motion, src, menuR, func() ui.Placement { return morphPlacement(&m.motion, b, at) }, func(p ui.Element) {
		p.Label(label).Style(
			s.Width(func() s.Length { return s.Px(max(width(), b.LayoutBounds().W)) }),
			s.MaxHeight(menuMaxH),
		)
		// Delete the menu on panel cleanup after contraction. With reduced motion, content may unmount before the panel.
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
		if !search && m.keyboard && m.hi < 0 && len(items) > 0 {
			m.hi = 0
		}
		hi := ui.NewSignal(m.hi)
		hiRing := ui.NewSignal(false)
		var itemEls []ui.Element
		var searchIn ui.Element
		shownOf := func() []int {
			cur := getItems()
			return menuMatches(len(cur), func(i int) string { return cur[i].label }, m.query)
		}
		choose := act1(func(it menuChoice) {
			if it.armed == nil {
				m.open = false
			}
			if it.do != nil {
				it.do()
			}
			if it.armed != nil && !it.armed() {
				m.open = false
			}
		})
		focusItem := func(idx int, opts ui.FocusOptions) {
			if idx >= 0 && idx < len(itemEls) && itemEls[idx].Valid() {
				itemEls[idx].Focus(opts)
			}
		}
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
			if search {
				hiRing.Set(true)
			} else {
				focusItem(cur, ui.FocusOptions{FocusVisible: true})
			}
		}
		press.highlight = func(k int) {
			m.hi = k
			hi.Set(k)
			switch {
			case search:
				hiRing.Set(false)
			case k >= 0:
				focusItem(k, ui.FocusOptions{PreventScroll: true, NoRing: true})
			}
		}
		press.choose = func(k int, at ui.Point) {
			shown := shownOf()
			list := getItems()
			// A jittery repeat of the opening click can end on a neighboring row.
			if k < len(shown) && shown[k] < len(list) && !m.repeatsOpening(c.Now(), at, true) {
				choose(list[shown[k]])
			}
		}
		enter := func() {
			shown := shownOf()
			cur := hi.Peek()
			list := getItems()
			if cur >= 0 && cur < len(shown) && shown[cur] < len(list) {
				choose(list[shown[cur]])
			}
		}
		onTab = func(back bool) {
			if search {
				if searchIn.Valid() {
					searchIn.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
				}
				return
			}
			if cur := hi.Peek(); cur >= 0 && cur < len(itemEls) && itemEls[cur].Valid() {
				itemEls[cur].Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
				return
			}
			if len(itemEls) > 0 {
				idx := 0
				if back {
					idx = len(itemEls) - 1
				}
				m.hi = idx
				hi.Set(idx)
				focusItem(idx, ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			}
		}
		// Keep FocusRing off the host container so rings draw on individual menu items.
		host := ui.Column().FocusRing(false).TabStop(false).Style(s.Shrink(1), s.MinHeight(0))
		// Close on Escape before an open item tooltip's layerEscape intercepts the key.
		// Search inputs handle Escape first to clear a non-empty query before bubbling here.
		closeMenu := act(func() { m.open = false })
		host.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 && m.open {
				closeMenu()
				return true
			}
			return false
		})
		if !search {
			if !m.keyboard {
				host.AutoFocus()
			}
			// On reopening during collapse, the existing panel will not run AutoFocus again.
			ui.Watch(live(func() bool { return m.open }), func(open, was bool) {
				if open && !was {
					if m.keyboard && len(itemEls) > 0 && itemEls[0].Valid() {
						m.hi = 0
						hi.Set(0)
						itemEls[0].Focus(ui.FocusOptions{FocusVisible: true})
					} else {
						host.Focus()
					}
				}
			})
		} else {
			ui.Watch(live(func() bool { return m.open }), func(open, was bool) {
				if open && !was {
					hiRing.Set(false)
					if searchIn.Valid() {
						searchIn.Focus(ui.FocusOptions{PreventScroll: true})
					}
				}
			})
			host.OnShortcut(0, ui.KeyDown, func() { step(1) })
			host.OnShortcut(0, ui.KeyUp, func() { step(-1) })
			host.OnShortcut(0, ui.KeyEnter, enter)
		}
		host.Children(func() {
			if search {
				searchIn = menuSearch(&m.query, enter)
			} else {
				// FocusGroup handles Up/Down once an item has focus; OverlayShortcut catches the first arrow press from a pointer-opened menu.
				// Unregister them while closing: Enter after Escape must not run the highlighted item.
				ui.Show(live(func() bool { return m.open }), func() {
					ui.Box().AccessHidden(true).Style(s.Position(s.Absolute)).
						OverlayShortcut(0, ui.KeyDown, func() { step(1) }).
						OverlayShortcut(0, ui.KeyUp, func() { step(-1) }).
						OverlayShortcut(0, ui.KeyEnter, enter)
				})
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
					hiRing.Set(next >= 0)
				}
			})
			scroll := ui.ScrollView().Style(s.Shrink(1))
			press.rowAt = func(at ui.Point) int { return menuRowAt(itemEls, scroll, at) }
			menuScrollbar(scroll, menuPad-1).Children(func() {
				list := ui.Column().Role(ui.RoleMenu).Label(label).Style(s.Padding(menuPad - 1))
				if !search {
					list.FocusGroup(ui.Vertical)
				}
				var (
					latestItems []menuChoice
					prevQuery   string
					prevLocale  string
					prevItems   []menuItemKey
					snapRev     uint64
					snapInit    bool
				)
				// Key list rebuilds by query, locale, and visible item fields so unrelated touch() ticks keep
				// existing rows, hover state, and focus intact while still refreshing latestItems for clicks.
				snapKey := live(func() uint64 {
					curItems := getItems()
					latestItems = curItems
					q := m.query
					loc := c.Locale()
					if snapInit && q == prevQuery && loc == prevLocale && menuItemsMatch(prevItems, curItems) {
						return snapRev
					}
					snapInit = true
					prevQuery = q
					prevLocale = loc
					if cap(prevItems) < len(curItems) {
						prevItems = make([]menuItemKey, len(curItems))
					} else {
						prevItems = prevItems[:len(curItems)]
					}
					for i, it := range curItems {
						prevItems[i] = menuItemKey{
							label:     it.label,
							hint:      it.hint,
							icon:      it.icon,
							danger:    it.danger,
							checkable: it.checkable,
							on:        it.on,
							gap:       it.gap,
						}
					}
					snapRev++
					return snapRev
				})
				list.Children(func() {
					ui.DynamicOn(snapKey, func(uint64) {
						curItems := latestItems
						shown := menuMatches(len(curItems), func(i int) string { return curItems[i].label }, m.query)
						itemEls = nil
						if len(shown) == 0 {
							menuNoMatch(m.query)
							return
						}
						itemEls = make([]ui.Element, len(shown))
						iconed := slices.ContainsFunc(curItems, func(it menuChoice) bool { return it.icon != nil })
						for k, i := range shown {
							k, i, it := k, i, curItems[i]
							if it.gap && m.query == "" {
								ui.Box().Style(s.Height(menuGap))
							}
							hov := ui.NewSignal(false)
							var clickAt ui.Point
							var hasClick bool
							role := ui.RoleMenuItem
							if it.checkable {
								role = ui.RoleMenuItemCheckBox
							}
							item := ui.ButtonBase().Key(i).Role(role).Label(it.label).Checked(it.on).Style(
								s.Height(menuItemH), s.Padding(0, menuRowX), s.Gap(menuRowX),
								s.Radius(menuItemR), s.Align(s.Center),
							)
							if search {
								item.TabStop(false)
							} else if m.keyboard && k == m.hi {
								item.AutoFocus(ui.FocusOptions{FocusVisible: true})
							}
							itemEls[k] = item
							fill := s.RGBA(128, 128, 128, 0.16)
							if !slide {
								item.Style(s.Background(func() s.Color {
									if hi.Get() == k {
										return fill
									}
									return s.Transparent
								}))
							}
							item.OnFocus(func(in bool) {
								if in {
									m.hi = k
									hi.Set(k)
								}
							})
							item.OnHover(func(in bool) {
								hov.Set(in)
								if in {
									m.hi = k
									hi.Set(k)
									if search {
										hiRing.Set(false)
									} else {
										item.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
									}
								}
							})
							item.OnPointer(func(e ui.PointerEvent) {
								if e.Kind == ui.PointerPress && e.Button == 0 {
									clickAt, hasClick = e.Window, true
								}
							})
							press.row(k, item)
							item.OnClick(func() {
								if !m.repeatsOpening(c.Now(), clickAt, hasClick) {
									if i >= 0 && i < len(latestItems) {
										choose(latestItems[i])
									} else {
										choose(it)
									}
								}
								hasClick = false
							})
							item.Children(func() {
								if slide {
									ui.Show(func() bool { return hi.Get() == k }, func() {
										rowSlide(m, fill, menuItemR)
									})
								}
								if search {
									ui.Show(func() bool { return hi.Get() == k && hiRing.Get() }, func() {
										ui.Box().IgnoreInput(true).Style(
											s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
										).Draw(func(p *ui.Painter, r ui.Rect) {
											p.FocusRing(r, menuItemR)
										})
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
								ui.Text(it.label).TooltipTruncated().Style(s.FontSize(fontBody), s.FontWeight(weight), s.TextColor(fg), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Shrink(1), s.MinWidth(0))
								if it.hint != "" {
									ui.Text(it.hint).Style(s.FontSize(fontBody), s.TextColor(panelMuted()), s.SingleLine(true), s.NoShrink(true))
								}
								if it.on {
									ui.Icon(iconCheck).Style(s.Width(13), s.Height(13), s.NoShrink(true))
								}
							})
						}
					})
				})
			})
		})
	})
}

// sweepMenus removes menus whose triggers unmounted so they do not reopen unexpectedly. Wait for the same-frame rebuild to finish first.
func (a *app) sweepMenus() {
	for k, m := range a.menus {
		if m.binds == 0 {
			delete(a.menus, k)
		}
	}
}
