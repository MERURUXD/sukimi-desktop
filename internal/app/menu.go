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

// Draw our own Overlay to support glass; MyGo's standard PopoverMenu cannot switch materials.
type popMenu struct {
	key        any // Identifies the trigger row that remains highlighted.
	x, y       float32
	label      string
	items      []menuItem
	hi         int
	ox, oy     float32 // Scale-animation origin in window coordinates.
	width      float32
	alignRight bool
	// Highlight the first item immediately for keyboard opening; pointer opening starts without a highlight to avoid an unsolicited icon animation.
	keyboard bool
	trigger  ui.Element // Trigger control to restore focus to when dismissed via Escape.
	child    *popMenu   // Open child submenu.
	childOf  int        // Parent item that opened child.
	leave    uint64     // Delay submenu dismissal when crossing another item. Invalidate stale timers by sequence number.
	// highlight updates item i including its presentation after mount. Restore the parent highlight when the pointer enters the child.
	highlight func(i int)
	shelves   *shelfPicker // This submenu is the shelf menu.
}

// separator adds space only, with no divider line.
type menuItem struct {
	label     string
	hint      string // Muted right-side annotation.
	danger    bool
	separator bool
	checkable bool          // True for toggle/selection items exposed as RoleMenuItemCheckBox.
	on        bool          // A checked toggle displays a tick on the right.
	icon      *ui.SVG       // Reserve an icon slot for every item if any item has an icon.
	sub       []menuItem    // Use the child submenu instead of do when present.
	shelves   *shelfTargets // Use the shelf menu as the child submenu.
	do        func()
	// armed makes this a two-step item: choosing it runs do, and while armed reports true the menu stays open
	// with the item reading confirm and confirmHint.
	armed       func() bool
	confirm     string
	confirmHint string
}

func (it menuItem) opens() bool { return it.sub != nil || it.shelves != nil }

// Share web .opt geometry across context, choice, and reader menus: outer radius 24, inset 12, and row radius 12.
// Keep padding close to the outer radius. Too little padding forces tighter corners and a cramped menu.
const (
	menuR       = 24
	menuPad     = 12
	menuItemR   = menuR - menuPad
	menuItemH   = 36
	menuRowX    = 12 // Horizontal item padding and icon-label gap.
	menuIconW   = 15
	menuMarkW   = 13 // Trailing check and submenu-arrow size.
	menuMaxH    = 360
	popMenuW    = 220
	popMenuMaxW = 340
	// subLeave keeps a submenu open briefly while the pointer crosses intervening items diagonally.
	subLeave = 300 * time.Millisecond
)

// setMenu opens a context menu only when it has choices. An open menu suppresses toasts,
// and an empty one has no panel for outside clicks or Escape to dismiss.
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

// confirmItem makes it ask to be chosen twice without closing its menu: the first choice turns it into
// confirm and hint, the second runs it. A second choice that lands like a double click asks again.
func (a *app) confirmItem(it menuItem, confirm, hint string) menuItem {
	var asked time.Time
	do := it.do
	it.confirm, it.confirmHint = confirm, hint
	it.armed = func() bool { return !asked.IsZero() }
	it.do = func() {
		if asked.IsZero() || a.now.Sub(asked) < repeatClickTime {
			asked = a.now
			return
		}
		asked = time.Time{}
		do()
	}
	return it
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
	a.setMenu(&popMenu{key: key, x: x, y: y, label: label, items: items, ox: x, oy: y, keyboard: byKey, trigger: e})
}

func (a *app) openMenuBelow(e ui.Element, key any, label string, items []menuItem) {
	b := e.Bounds()
	a.setMenu(&popMenu{key: key, x: b.X + b.W, y: b.Y + b.H + 4, alignRight: true, label: label, items: items,
		ox: b.X + b.W, oy: b.Y + b.H, trigger: e})
}

// anyMenuOpen reports whether a context or dropdown menu is open.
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

// anyOverlayMenuOpen reports whether a context menu, dropdown menu, or open popMorph popover is active in this window.
func (a *app) anyOverlayMenuOpen() bool {
	return a.anyMenuOpen() || hasOpenPopPane(a.win)
}

func (a *app) rowMenuOpen(key any) func() bool {
	return live(func() bool { return a.menu != nil && a.menu.key == key })
}

// A retained row can be renamed. Read its label when opening the menu,
// keeping ordinary rows free of a label callback.
type rowMenuLabel interface {
	string | func() string
}

func rowMenuName[L rowMenuLabel](label L) string {
	if s, ok := any(label).(string); ok {
		return s
	}
	return any(label).(func() string)()
}

func (a *app) rowMenu[L rowMenuLabel](e ui.Element, key any, label L, items func() []menuItem) bool {
	e.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 1 {
			a.openMenuAtPoint(ev.Window, key, rowMenuName(label), items())
			if a.menu != nil {
				a.menu.trigger = e
			}
			touch()
		}
	})
	a.rowMenuKeys(e, e, key, label, items)
	return a.menu != nil && a.menu.key == key
}

// rowMenuKeys binds only keyboard context-menu shortcuts (Menu / Shift+F10) on e,
// anchoring the menu to focus and restoring focus there on close.
func (a *app) rowMenuKeys[L rowMenuLabel](e, focus ui.Element, key any, label L, items func() []menuItem) {
	openKey := act(func() { a.openMenuAt(focus, key, rowMenuName(label), items(), true) })
	e.OnShortcut(0, ui.KeyContextMenu, openKey)
	e.OnShortcut(ui.Shift, ui.KeyF10, openKey)
}

func (a *app) menuView(w, h float32) {
	c := ui.Current()
	winSize := c.Size()
	// Recompute edge avoidance when the window shrinks with the menu open.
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
		ui.Overlay(func() {
			a.popPanel(m, nil, bounds)
		})
	})
}

// popPanel renders one level. Attach a submenu to the parent panel so clicking it does not count as an outside click.
func (a *app) popPanel(m, parent *popMenu, bounds func() (float32, float32)) {
	if m.shelves != nil {
		a.shelfPanel(m, parent)
		return
	}
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	closeAll := act(func() { a.menu = nil })
	closeSelf := act(func() {
		a.menu = nil
		if m.trigger.Valid() {
			m.trigger.Focus(ui.FocusOptions{PreventScroll: true})
		}
	})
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
	items := make([]ui.Element, len(m.items))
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
				if items[i].Valid() {
					items[i].Focus(ui.FocusOptions{FocusVisible: true})
				}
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
	// openSub opens item i's submenu and anchors it beside that row through AttachTo.
	openSub := func(i int, byKey bool) {
		if m.child != nil && m.childOf == i {
			return
		}
		sub := &popMenu{label: m.items[i].label, items: m.items[i].sub, childOf: -1, hi: -1, keyboard: byKey}
		if byKey {
			sub.hi = firstChoosable(sub.items)
		}
		if t := m.items[i].shelves; t != nil {
			sub.shelves = a.newShelfPicker(*t)
			sub.shelves.isOpen = func() bool { return a.menu != nil && a.menu.child == sub }
		}
		m.child, m.childOf = sub, i
		m.leave++
	}
	runItem := act1(func(it menuItem) {
		if it.armed == nil {
			a.menu = nil
		}
		if it.do != nil {
			it.do()
		}
		if it.armed != nil && !it.armed() {
			a.menu = nil
		}
	})
	key := "popmenu"
	if parent != nil {
		key = "popmenu-sub"
	}
	panel := ui.Column().Key(key).Role(ui.RoleMenu).Label(m.label).TabStop(false).FocusGroup(ui.Vertical).Style(style.Padding(menuPad-1), style.Radius(menuR))
	if !m.keyboard {
		panel.AutoFocus()
	}
	if parent == nil {
		panel.Style(style.Position(style.Absolute), style.Dynamic(place))
	} else {
		// Offset by one inset so the first child item aligns with its parent trigger.
		panel.Style(style.Width(m.width), style.Margin(-menuPad, 0, 0, 0))
	}
	panelGlass(panel)
	popIn(panel, menuEnterScale, 0, menuExit)
	panel.OverlayShortcut(0, ui.KeyEscape, closeSelf)
	stayInMenu := func(back bool) {
		if cur := hi.Peek(); choosable(cur) && items[cur].Valid() {
			items[cur].Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			return
		}
		if back {
			step(-1)
		} else {
			step(1)
		}
	}
	panel.OverlayShortcut(0, ui.KeyTab, func() { stayInMenu(false) })
	panel.OverlayShortcut(ui.Shift, ui.KeyTab, func() { stayInMenu(true) })
	// FocusGroup handles Up/Down once an item has focus; OverlayShortcut catches the first arrow press from a pointer-opened panel.
	panel.OverlayShortcut(0, ui.KeyDown, func() { step(1) })
	panel.OverlayShortcut(0, ui.KeyUp, func() { step(-1) })
	if parent != nil {
		panel.OnShortcut(0, ui.KeyLeft, closeSelf)
		a.keepParentMenu(panel, parent)
	} else {
		panel.OnPressOutside(closeAll)
	}
	enter := func(byKey bool) {
		idx := hi.Peek()
		switch {
		case !choosable(idx):
		case m.items[idx].opens():
			openSub(idx, byKey)
		default:
			runItem(m.items[idx])
		}
	}
	panel.OverlayShortcut(0, ui.KeyEnter, act(func() { enter(true) }))
	panel.OnShortcut(0, ui.KeyRight, act(func() {
		if idx := hi.Peek(); choosable(idx) && m.items[idx].opens() {
			openSub(idx, true)
		}
	}))
	press := &menuPress{
		rowAt: func(at ui.Point) int { return menuRowAt(items, panel, at) },
		open:  func() bool { return a.menu != nil && (parent == nil || parent.child == m) },
		// A submenu hangs off one of the rows and would be dragged along.
		elastic:   func() bool { return m.child == nil },
		highlight: setHi,
		choose: func(i int, _ ui.Point) {
			setHi(i)
			act(func() { enter(false) })()
		},
	}
	press.mount(panel, nil)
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
			role := ui.RoleMenuItem
			if it.checkable {
				role = ui.RoleMenuItemCheckBox
			}
			text, hint := it.label, it.hint
			label := func() string { return text }
			note := func() string { return hint }
			if it.armed != nil {
				label = live(func() string {
					if it.armed() {
						return it.confirm
					}
					return text
				})
				note = live(func() string {
					if it.armed() {
						return it.confirmHint
					}
					return hint
				})
			}
			item := ui.ButtonBase().Key(i).Role(role).Label(label).Checked(it.on).Style(
				style.Height(menuItemH), style.Padding(0, menuRowX), style.Gap(menuRowX),
				style.Radius(menuItemR), style.Align(style.Center), style.Justify(style.Start),
			)
			if it.opens() {
				item.HasPopup(ui.PopupMenu).Expanded(live(func() bool { return m.child != nil && m.childOf == i }))
			}
			if m.keyboard && i == m.hi {
				item.AutoFocus(ui.FocusOptions{FocusVisible: true})
			}
			items[i] = item
			item.OnFocus(func(in bool) {
				if in {
					setHi(i)
				}
			})
			item.OnHover(func(in bool) {
				hov.Set(in)
				if !in {
					return
				}
				setHi(i)
				if !it.opens() && m.child == nil {
					item.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
				}
				switch {
				case it.opens():
					openSub(i, false)
					touch()
				case m.child != nil:
					m.leave++
					seq := m.leave
					c.After(subLeave, act(func() {
						if m.leave == seq && m.child != nil && m.hi != m.childOf {
							if choosable(m.hi) && items[m.hi].Valid() {
								items[m.hi].Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
							}
							m.child, m.childOf = nil, -1
						}
					}))
				}
			})
			var byPtr bool
			item.OnPointer(func(e ui.PointerEvent) {
				switch e.Kind {
				case ui.PointerPress:
					if e.Button == 0 {
						byPtr = true
					}
				case ui.PointerCancel:
					byPtr = false
				case ui.PointerRelease:
					b := item.Bounds()
					if e.X < 0 || e.Y < 0 || e.X > b.W || e.Y > b.H {
						byPtr = false
					}
				}
			})
			press.row(i, item)
			item.OnKey(func(ui.KeyEvent) bool {
				byPtr = false
				return false
			})
			item.OnClick(act(func() {
				setHi(i)
				ptr := byPtr
				byPtr = false
				enter(!ptr)
			}))
			item.Children(func() {
				ui.Show(func() bool { return hi.Get() == i }, func() {
					rowSlide(m, style.RGBA(128, 128, 128, 0.16), menuItemR)
				})
				if iconed {
					menuIconLive(hov.Get, it.icon, fg, func() bool { return hi.Get() == i })
				}
				labelStyle := style.Of(style.FontSize(fontBody), style.TextColor(fg), style.SingleLine(true), style.MinWidth(0), style.Grow(1))
				if it.danger {
					ui.Text(label).Style(labelStyle)
				} else {
					ui.Text(label).Style(labelStyle)
				}
				ui.Show(func() bool { return note() != "" }, func() {
					ui.Text(note).Style(style.FontSize(fontBody), style.TextColor(panelMuted()), style.SingleLine(true), style.NoShrink(true))
				})
				switch {
				case it.opens():
					ui.Icon(iconChevron).Style(style.Width(menuMarkW), style.Height(menuMarkW), style.NoShrink(true), style.TextColor(panelMuted()))
				case it.on:
					ui.Icon(iconCheck).Style(style.Width(menuMarkW), style.Height(menuMarkW), style.NoShrink(true))
				}
			})
		}
		// Anchor to the triggering item so clicks stay inside the menu hierarchy; flip to the left if there is no room on the right.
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

// keepParentMenu cancels dismissal on entry to a submenu and keeps its trigger highlighted.
func (a *app) keepParentMenu(panel ui.Element, parent *popMenu) {
	panel.OnHover(func(in bool) {
		if in {
			parent.leave++
			if parent.childOf >= 0 && parent.highlight != nil {
				parent.highlight(parent.childOf)
			}
		}
	})
}

// menuWidth fits the longest item plus its trailing note, tick, or arrow, and is at least popMenuW.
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
		if it.on || it.opens() {
			w += menuRowX + menuMarkW
		}
		if it.armed != nil {
			// The panel keeps its width when the item turns into its confirmation.
			w = max(w, padding+shapeText(it.confirm, attr, 0).Width+menuRowX+shapeText(it.confirmHint, attr, 0).Width)
		}
		width = max(width, w)
	}
	return width
}

// choiceWidth fits the longest item plus its trailing note or tick, bounded between popMenuW and popMenuMaxW.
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
	return min(width, popMenuMaxW)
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

// Use a softer color than t.Danger to avoid glare on glass.
func dangerText(t *ui.Theme) style.Color {
	if t.Dark {
		return style.Hex("#f0a79c")
	}
	return style.Hex("#9a3a31")
}

// menuSearch focuses a scrollable menu's search input on open. Enter selects the highlighted item; match the row corner radius.
func menuSearch(query *string, submit func()) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	var input ui.Element
	ui.Column().Style(style.Padding(menuPad-1, menuPad-1, 0, menuPad-1), style.NoShrink(true)).Children(func() {
		row, in := kitTextInput(query, kitInputOpts{Search: true, Label: m.CommonSearch(), Placeholder: m.CommonSearch()})
		row.Style(style.Radius(menuItemR))
		in.AutoFocus()
		in.OnSubmit(act(submit))
		input = in.Element
	})
	return input
}

func menuNoMatch(query string) {
	c := ui.Current()
	ui.Text(locales.In(c.Locale()).CommonNoMatch(strings.TrimSpace(query))).Style(style.FontSize(fontBody), style.TextColor(panelMuted()), style.Padding(8, menuRowX))
}

// menuMatches returns original indices, or all indices for an empty query. Word-prefix matches rank first
// (for example, 「8」 puts 8 and 80–89 before 18 and 28), preserving input order within each tier.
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

// wordPrefix groups runs of digits and letters separately for matching.
// Han characters and punctuation break those runs, so 12 in 「第12话」 counts as a word start.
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
