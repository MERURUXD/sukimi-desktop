package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	shelfMenuW    = 340
	shelfMenuMaxH = 436
	// With fewer shelves than this, all are in view and a list of recent ones only repeats them.
	recentShelvesFrom = 7
)

var shelfSVGs = map[string]*ui.SVG{}

// shelfSVG returns the drawing of an icon name resolved by shelfIcon. On the UI thread only.
func shelfSVG(name string, filled bool) *ui.SVG {
	key, variant := name, lineicon.VariantOutline
	if filled {
		key, variant = name+"/fill", lineicon.VariantFill
	}
	if shelfSVGs[key] == nil {
		shelfSVGs[key] = registerLineIcon(name, variant)
	}
	return shelfSVGs[key]
}

// shelfPicker is one opening of the shelf menu. The menu stays open while the
// user changes several shelves, so nothing in it moves until it opens again.
type shelfPicker struct {
	shelfTargets
	recent []shelfKey // In the order it had when the menu opened.
	query  string
	hi     int         // Highlighted entry, or -1.
	naming bool        // "New shelf" was chosen without a name.
	making string      // The shelf being created.
	isOpen func() bool // Failures are shown on their rows while this holds.

	tall map[shelfKey]bool // Rows that have had a note keep its room, so losing it moves nothing.

	// Reasons for failed changes, shown on their rows. Creating a shelf uses the zero key.
	failed   map[shelfKey]func(locales.Messages) string
	announce func(string)
}

func (p *shelfPicker) say(text string) {
	if p.announce != nil && text != "" {
		p.announce(text)
	}
}

func (a *app) newShelfPicker(t shelfTargets) *shelfPicker {
	p := &shelfPicker{shelfTargets: t, hi: -1, failed: map[shelfKey]func(locales.Messages) string{}, tall: map[shelfKey]bool{}}
	if len(a.offeredShelves(t)) >= recentShelvesFrom {
		p.recent = a.recentShelves()
	}
	if st := a.smartShelves; st == nil || st.state == smartShelvesFailed {
		a.loadSmartShelves()
	}
	return p
}

func shelfTapAnnouncement(m locales.Messages, tap shelfTap) string {
	n := len(tap.ids)
	if n == 0 {
		return ""
	}
	name := tap.name.text(m)
	if tap.on {
		return m.ShelfPut(n, name)
	}
	return m.ShelfTaken(n, name)
}

func (a *app) tapPickedShelf(p *shelfPicker, key shelfKey) {
	delete(p.failed, key)
	a.tapShelf(key, p.shelfTargets, func(tap shelfTap, said bool, err error) {
		if err == nil {
			if !said && p.isOpen() {
				p.say(shelfTapAnnouncement(a.messages(), tap))
			}
			return
		}
		_, ok := a.bookshelf(key)
		if !ok || !p.isOpen() {
			a.failShelfTap(tap, err)
			return
		}
		p.failed[key] = func(m locales.Messages) string {
			return errorDetail(m, err)
		}
		m := a.messages()
		name := tap.name.text(m)
		if tap.on {
			p.say(m.ShelfPutFailed(name, errorDetail(m, err)))
		} else {
			p.say(m.ShelfTakeFailed(name, errorDetail(m, err)))
		}
	})
}

func (a *app) createPickedShelf(p *shelfPicker) {
	name := strings.TrimSpace(p.query)
	if name == "" {
		p.naming = true
		p.say(a.messages().ShelfNewNeedsName())
		return
	}
	if p.making != "" {
		return
	}
	p.making = name
	delete(p.failed, shelfKey{})
	a.createShelf(name, p.shelfTargets, func(err error) {
		p.making = ""
		switch {
		case err == nil:
			if strings.TrimSpace(p.query) == name {
				p.query = ""
			}
		case !p.isOpen():
			m := a.messages()
			a.fail(m.ShelfNewFailed(errorDetail(m, err)))
		default:
			p.failed[shelfKey{}] = func(m locales.Messages) string { return m.ShelfNewFailed(errorDetail(m, err)) }
			m := a.messages()
			p.say(m.ShelfNewFailed(errorDetail(m, err)))
		}
	})
}

// openShelfSettings goes to the settings that manage shelves.
func (a *app) openShelfSettings() {
	if a.shownDetail() != nil {
		a.closeDetail()
	}
	a.section, a.settingsTab, a.settingsPage = sectionSettings, "library", ""
	if a.managesShelves() {
		a.openSettingsPage(pageShelves)
	}
}

// shelfRow is what a menu row shows besides the shelf's name and icon.
type shelfRow struct {
	on     bool
	mixed  bool
	note   string
	action string // What a tap does, where a tick alone does not tell.
	bad    bool
}

func (a *app) shelfRow(m locales.Messages, p *shelfPicker, key shelfKey) shelfRow {
	b, ok := a.bookshelf(key)
	if !ok {
		return shelfRow{}
	}
	n := a.onShelfCount(b, p.shelfTargets)
	row := shelfRow{on: len(p.ids) > 0 && n == len(p.ids)}
	row.mixed = n > 0 && !row.on
	switch {
	case n > 0 && !row.on:
		row.note = m.LibraryAlreadyInCategories(n)
	case key.kind == shelfSmart && len(p.ids) == 1:
		row.note, row.action = a.smartShelfNote(m, b, p.ids[0])
	case !row.on && b.needsLibrary() && a.shelfTargetsOutside(b, p.shelfTargets):
		row.note = m.ShelfJoinsLibrary()
	case key.kind == shelfDiscarded:
		row.note = m.ShelfDiscardedNote()
	}
	if why := p.failed[key]; why != nil {
		row.note, row.bad = why(m), true
	}
	return row
}

// smartShelfNote says why a work is on a smart shelf or not, and what a tap changes.
func (a *app) smartShelfNote(m locales.Messages, b bookshelf, id int) (note, action string) {
	on := a.onShelf(b, id)
	var included, excluded bool
	if i := slices.IndexFunc(a.smartShelves.raw, func(r backend.SmartShelfResult) bool { return r.ID == b.key.id }); i >= 0 {
		id := a.smartShelfPrimaryID(id)
		included = slices.Contains(a.smartShelves.raw[i].Included, id)
		excluded = slices.Contains(a.smartShelves.raw[i].Excluded, id)
	}
	// While a change is on its way, show what it leads to: undoing an override
	// returns to the rules, and anything else sets one.
	if on != a.shelfConfirmed(b, id) {
		included, excluded = on == shelves.MatchYes && !excluded, on == shelves.MatchNo && !included
	}
	switch {
	case included:
		note, action = m.ShelfSmartIncluded(), m.ShelfSmartRemove()
	case excluded:
		note, action = m.ShelfSmartExcluded(), m.ShelfSmartAdd()
	case on == shelves.MatchYes:
		note, action = m.ShelfSmartMatched(), m.ShelfSmartRemove()
	case on == shelves.MatchUnknown:
		note, action = m.ShelfSmartUnknown(), m.ShelfSmartAdd()
	default:
		note, action = m.ShelfSmartUnmatched(), m.ShelfSmartAdd()
	}
	if !b.system {
		return note, action
	}
	switch {
	case included:
		note = m.ShelfNSFWIncluded()
	case excluded:
		note = m.ShelfNSFWExcluded()
	case on != shelves.MatchYes:
		note = m.ShelfNSFWUnmatched()
	}
	if on == shelves.MatchYes {
		return note, m.ShelfNSFWRemove()
	}
	return note, m.ShelfNSFWAdd()
}

// shelfMenuItem is a row of the menu. Rows are rebuilt only when this list
// changes; what a tap changes is bound live, so it can animate in place.
type shelfMenuItem struct {
	kind  shelfMenuKind
	key   shelfKey
	label string
	icon  string
	sole  bool // Nothing matched, so creating is the likely intent.
}

type shelfMenuKind uint8

const (
	shelfMenuCaption shelfMenuKind = iota
	shelfMenuShelf
	shelfMenuEmpty
	shelfMenuGap
	shelfMenuCreate
	shelfMenuManage
)

func (a *app) shelfMenuItems(m locales.Messages, p *shelfPicker) []shelfMenuItem {
	var out []shelfMenuItem
	list := a.offeredShelves(p.shelfTargets)
	section := func(caption string, smart bool) {
		in := slices.DeleteFunc(slices.Clone(list), func(b bookshelf) bool { return (b.key.kind == shelfSmart) != smart })
		found := menuMatches(len(in), func(i int) string { return in[i].label(m) }, p.query)
		if len(found) == 0 {
			return
		}
		out = append(out, shelfMenuItem{kind: shelfMenuCaption, label: caption})
		for _, i := range found {
			out = append(out, shelfMenuItem{kind: shelfMenuShelf, key: in[i].key, label: in[i].label(m), icon: in[i].icon})
		}
	}
	section(m.ShelfManual(), false)
	section(m.ShelfSmart(), true)
	none := len(out) == 0
	if none {
		out = append(out, shelfMenuItem{kind: shelfMenuEmpty, label: m.ShelfNoMatch()})
	}
	out = append(out, shelfMenuItem{kind: shelfMenuGap})
	if name := strings.TrimSpace(p.query); a.offersNewShelf(p.shelfTargets) && !slices.ContainsFunc(a.bookshelves(), func(b bookshelf) bool { return b.label(m) == name }) {
		label := m.ShelfNew()
		if name != "" {
			label = m.ShelfNewNamed(name)
		}
		out = append(out, shelfMenuItem{kind: shelfMenuCreate, label: label, sole: none && name != ""})
	}
	return append(out, shelfMenuItem{kind: shelfMenuManage, label: m.ShelfManage()})
}

// shelfMenuKeys lets the panel around the menu handle keys while focus is elsewhere in it.
type shelfMenuKeys struct {
	step  func(d int)
	enter func()
	focus func()
	tab   func(back bool)
	input ui.Element // The search field, which has the focus.
}

type recentChip struct {
	el  ui.Element
	tap func()
}

// shelfMenuBody fills a menu panel. dismiss closes the menu, and repeats
// reports a click that only repeats the one that opened it.
func (a *app) shelfMenuBody(p *shelfPicker, dismiss func(), repeats func(ui.Point, bool) bool) shelfMenuKeys {
	c := ui.Current()
	m := locales.In(c.Locale())
	p.announce = c.Announce
	hi := ui.NewSignal(p.hi)
	ring := ui.NewSignal(false) // Focus stays in the search field, so keyboard moves draw their own ring.
	onChip := ui.NewSignal(false)
	var rows []ui.Element
	var taps []func()
	var chips []recentChip
	var search ui.Element
	chipFocused := func() bool {
		return slices.ContainsFunc(chips, func(ch recentChip) bool { return ch.el.Valid() && ch.el.Focused() })
	}
	syncActive := func() {
		if !search.Valid() {
			return
		}
		if i := hi.Peek(); i >= 0 && i < len(rows) && rows[i].Valid() && !onChip.Peek() && !chipFocused() {
			search.ActiveDescendant(rows[i])
		} else {
			search.ActiveDescendant(ui.Element{})
		}
	}
	setHi := func(i int, byKey bool) {
		p.hi = i
		hi.Set(i)
		ring.Set(byKey && i >= 0)
		syncActive()
	}
	clearActive := func() {
		onChip.Set(true)
		syncActive()
	}
	keys := shelfMenuKeys{
		step: func(d int) {
			n, i := len(taps), hi.Peek()
			if n == 0 {
				return
			}
			onChip.Set(false)
			if search.Valid() && !search.Focused() {
				search.Focus(ui.FocusOptions{PreventScroll: true})
			}
			if i < 0 && d < 0 {
				i = n
			}
			i = (i + d + n) % n
			setHi(i, true)
			if rows[i].Valid() {
				rows[i].ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
			}
		},
		enter: func() {
			for _, ch := range chips {
				if ch.el.Valid() && ch.el.Focused() {
					ch.tap()
					return
				}
			}
			if i := hi.Peek(); i >= 0 && i < len(taps) {
				taps[i]()
			}
		},
		focus: func() {
			if search.Valid() {
				search.Focus(ui.FocusOptions{PreventScroll: true})
			}
		},
		tab: func(back bool) {
			var order []ui.Element
			if search.Valid() {
				order = append(order, search)
			}
			for _, ch := range chips {
				if ch.el.Valid() {
					order = append(order, ch.el)
				}
			}
			if len(order) == 0 {
				return
			}
			cur := slices.IndexFunc(order, func(el ui.Element) bool { return el.Focused() })
			var next int
			switch {
			case cur < 0 && back:
				next = len(order) - 1
			case cur < 0:
				next = 0
			case back:
				next = (cur - 1 + len(order)) % len(order)
			default:
				next = (cur + 1) % len(order)
			}
			if next > 0 {
				clearActive()
				order[next].Focus(ui.FocusOptions{FocusVisible: true})
				order[next].ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
			} else {
				order[next].Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			}
		},
	}
	host := ui.Column().FocusRing(false).TabStop(false).Style(s.Shrink(1), s.MinHeight(0))
	host.OnShortcut(0, ui.KeyDown, func() { keys.step(1) })
	host.OnShortcut(0, ui.KeyUp, func() { keys.step(-1) })
	host.Children(func() {
		ui.Column().Style(s.Padding(menuPad-1, menuPad-1, 0, menuPad-1), s.NoShrink(true)).Children(func() {
			row, in := kitTextInput(&p.query, kitInputOpts{Search: true, Label: m.ShelfSearch(), Placeholder: m.ShelfSearch()})
			row.Style(s.Radius(menuItemR))
			in.Role(ui.RoleComboBox).HasPopup(ui.PopupMenu).Expanded(true)
			in.AutoComplete(ui.AutoCompleteList)
			in.AutoFocus()
			in.OnSubmit(func() { keys.enter() })
			in.OnFocus(func(focused bool) {
				if focused {
					onChip.Set(false)
					syncActive()
				}
			})
			search = in.Element
		})
		last := p.query
		ui.Watch(live(func() string { return p.query }), func(q, _ string) {
			if q == last {
				return
			}
			last = q
			p.naming = false
			delete(p.failed, shelfKey{})
			i := -1
			if strings.TrimSpace(q) != "" {
				i = 0
			}
			setHi(i, true)
		})
		noMatch := false
		menuScrollbar(ui.ScrollView().Style(s.Shrink(1)), menuPad-1).Children(func() {
			menuList := ui.Column().Role(ui.RoleMenu).Label(m.ShelfPutOn()).Style(s.Padding(menuPad - 1))
			search.Controls(menuList)
			menuList.Children(func() {
				ui.Show(live(func() bool { return len(p.recent) > 0 && strings.TrimSpace(p.query) == "" }), func() {
					chips = a.recentShelfChips(p, keys.focus, clearActive)
					ui.OnCleanup(func() {
						chips = nil
						onChip.Set(false)
						syncActive()
					})
				})
				ui.DynamicOn(live(func() string { return fmt.Sprintf("%#v", a.shelfMenuItems(m, p)) }), func(string) {
					rows, taps = nil, nil
					add := func(key, label string, tap func(), fill func(hot func() bool)) ui.Element {
						i := len(taps)
						hot := func() bool { return !onChip.Get() && hi.Get() == i }
						var at ui.Point
						var pressed bool
						tap = act(tap)
						taps = append(taps, tap)
						row := ui.ButtonBase().Key(key).Label(label).TabStop(false).AccessSelected(hot).Style(
							s.MinHeight(menuItemH), s.Padding(5, menuRowX), s.Gap(menuRowX), s.Radius(menuItemR), s.Align(s.Center), s.Justify(s.Start),
							s.Background(func() s.Color {
								if hot() {
									return s.RGBA(128, 128, 128, 0.16)
								}
								return s.Transparent
							}),
						)
						row.OnHover(func(in bool) {
							if in {
								setHi(i, false)
							}
						})
						row.OnPointer(func(e ui.PointerEvent) {
							if e.Kind == ui.PointerPress && e.Button == 0 {
								at, pressed = e.Window, true
							}
						})
						row.OnClick(func() {
							if !repeats(at, pressed) {
								tap()
							}
							pressed = false
							keys.focus()
						})
						row.Children(func() {
							ui.Show(func() bool { return hot() && ring.Get() }, func() {
								ui.Box().IgnoreInput(true).Style(
									s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
								).Draw(func(p *ui.Painter, r ui.Rect) { p.FocusRing(r, menuItemR) })
							})
							fill(hot)
						})
						rows = append(rows, row)
						return row
					}
					hasEmpty := false
					for _, it := range a.shelfMenuItems(m, p) {
						switch it.kind {
						case shelfMenuCaption:
							shelfMenuNote(it.label).Style(s.Padding(8, menuRowX, 4, menuRowX))
						case shelfMenuEmpty:
							hasEmpty = true
							shelfMenuNote(it.label).Role(ui.RoleStatus).Style(s.FontSize(fontBody), s.Padding(8, menuRowX))
						case shelfMenuGap:
							ui.Box().Style(s.Height(menuGap))
						case shelfMenuShelf:
							state := live(func() shelfRow { return a.shelfRow(m, p, it.key) })
							add(it.key.String(), it.label, func() { a.tapPickedShelf(p, it.key) }, func(hot func() bool) { shelfMenuRowBody(p, it, state, hot) }).
								Role(ui.RoleMenuItemCheckBox).
								Checked(func() bool { return state().on }).
								AccessMixed(func() bool { return state().mixed }).
								Description(func() string {
									st := state()
									return joinNonEmpty(m.LibraryListSeparator(), st.note, st.action)
								})
						case shelfMenuCreate:
							a.shelfMenuCreateRow(p, it, add)
						case shelfMenuManage:
							add("manage-shelves", it.label, func() {
								dismiss()
								a.openShelfSettings()
							}, func(hot func() bool) { shelfMenuLabel(iconSettings2, hot, it.label, 400, nil) }).Role(ui.RoleMenuItem)
						}
					}
					if hi.Peek() >= len(taps) {
						setHi(-1, false)
					} else {
						syncActive()
					}
					if hasEmpty && !noMatch && strings.TrimSpace(p.query) != "" {
						p.say(m.ShelfNoMatch())
					}
					noMatch = hasEmpty
				})
			})
		})
	})
	keys.input = search
	return keys
}

func shelfMenuNote[V ui.StringValue](text V) ui.Element {
	return ui.Text(text).Style(s.FontSize(fontSmall), s.TextColor(panelMuted()))
}

// recentShelfChips offers the shelves used last as a shortcut to rows further down.
func (a *app) recentShelfChips(p *shelfPicker, onPointerDone, onFocus func()) []recentChip {
	c := ui.Current()
	m := locales.In(c.Locale())
	var out []recentChip
	shelfMenuNote(m.ShelfRecent()).Style(s.Padding(6, menuRowX, 6, menuRowX))
	ui.Row().Style(s.Gap(6), s.Wrap(true), s.Padding(0, menuRowX, 4, menuRowX)).Children(func() {
		for _, key := range p.recent {
			b, ok := a.bookshelf(key)
			if !ok || !a.offersShelf(b, p.shelfTargets) {
				continue
			}
			on := live(func() bool { return a.shelfRow(m, p, key).on })
			chip := filterChip(b.label(m), func() chipState { return chipIs(on())() }, chipOpts{}).Style(s.MaxWidth(s.Percent(100)), s.MinWidth(0))
			var pressed bool
			tap := act(func() { a.tapPickedShelf(p, key) })
			chip.OnFocus(func(focused bool) {
				if focused {
					onFocus()
				}
			})
			chip.OnPointer(func(e ui.PointerEvent) {
				if e.Kind == ui.PointerPress && e.Button == 0 {
					pressed = true
				}
			})
			chip.OnClick(func() {
				tap()
				if pressed {
					pressed = false
					onPointerDone()
				}
			})
			out = append(out, recentChip{el: chip, tap: tap})
		}
	})
	return out
}

// shelfMenuLabel draws the icon and name of a row, and its note underneath.
func shelfMenuLabel(icon *ui.SVG, hot func() bool, label string, weight s.Weight, note func()) {
	animIcon(icon, menuIconW, iconAnimOpts{Hovered: hot, Color: s.Palette.Text})
	ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
		ui.Text(label).Style(s.FontSize(fontBody), s.FontWeight(weight), s.SingleLine(true))
		if note != nil {
			note()
		}
	})
}

func shelfMenuRowBody(p *shelfPicker, it shelfMenuItem, state func() shelfRow, hot func() bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	reduce := kitPrefs().ReduceMotion
	on := func() bool { return state().on }
	tick := ui.NewAnimated(float32(b2i(ui.Untrack(on))), ui.Animation{Spring: kitSpringSnappy})
	ui.Watch(on, func(v, _ bool) {
		if to := float32(b2i(v)); reduce {
			tick.Jump(to)
		} else {
			tick.Set(to)
		}
	})
	ui.Icon(iconCheck).Style(
		s.Width(menuMarkW), s.Height(menuMarkW), s.NoShrink(true),
		s.Scale(func() float32 { return 0.6 + 0.4*max(tick.Get(), 0) }),
		s.Opacity(func() float32 { return clamp01(tick.Get()) }),
	)
	shelfMenuLabel(shelfSVG(it.icon, false), hot, it.label, 400, func() {
		note := func() string { return state().note }
		ui.Show(func() bool {
			if note() != "" {
				p.tall[it.key] = true
			}
			return p.tall[it.key]
		}, func() {
			ui.DynamicOn(func() bool { return state().bad }, func(bad bool) {
				if bad {
					ui.Text(note).Style(s.FontSize(fontSmall), s.TextColor(errText(t)))
					return
				}
				shelfMenuNote(note).Style(s.SingleLine(true), s.MinHeight(fontSmall*1.4))
			})
		})
	})
	ui.Show(func() bool { return state().action != "" }, func() {
		ui.Box().Style(
			s.Height(24), s.Padding(0, 10), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Background(chipFill(t.Dark, false)),
		).Children(func() {
			ui.Text(func() string { return state().action }).Style(s.FontSize(fontSmall), s.FontWeight(500), s.SingleLine(true))
		})
	})
}

func (a *app) shelfMenuCreateRow(p *shelfPicker, it shelfMenuItem, add func(key, label string, tap func(), fill func(hot func() bool)) ui.Element) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	failed := live(func() bool { return p.failed[shelfKey{}] != nil })
	note := live(func() string {
		switch why := p.failed[shelfKey{}]; {
		case why != nil:
			return why(m)
		case p.making != "":
			return m.ShelfNewWorking(p.making)
		case p.naming:
			return m.ShelfNewNeedsName()
		}
		return ""
	})
	weight := s.Weight(400)
	if it.sole {
		weight = 600
	}
	add("new-shelf", it.label, func() { a.createPickedShelf(p) }, func(hot func() bool) {
		shelfMenuLabel(iconPlus, hot, it.label, weight, func() {
			ui.Show(func() bool { return note() != "" }, func() {
				ui.DynamicOn(failed, func(bad bool) {
					if bad {
						ui.Text(note).Style(s.FontSize(fontSmall), s.TextColor(errText(t)))
						return
					}
					shelfMenuNote(note).Style(s.SingleLine(true))
				})
			})
		})
	}).Role(ui.RoleMenuItem).Description(note)
}

// shelfMenuButton opens the shelf menu from b, which grows into it.
func (a *app) shelfMenuButton(key string, b ui.Element, at s.Anchor, src popSource, targets func() shelfTargets) {
	c := ui.Current()
	m := a.bindMenuButton(key, b, func(m *choiceMenu) {
		p := a.newShelfPicker(targets())
		p.isOpen = func() bool { return m.open && a.menus[key] == m && m.shelves == p }
		m.shelves = p
	})
	var keys shelfMenuKeys
	src.reopen, src.modal = m.press, true
	src.onTab = func(back bool) {
		if keys.tab != nil {
			keys.tab(back)
		}
	}
	popMorph(b, &m.open, &m.motion, src, menuR, func() ui.Placement { return morphPlacement(&m.motion, b, at) }, func(p ui.Element) {
		p.Label(locales.In(c.Locale()).ShelfPutOn()).Style(s.Width(shelfMenuW), s.MaxHeight(shelfMenuMaxH))
		ui.OnCleanup(func() {
			if !m.open && m.motion.closed() && a.menus[key] == m {
				delete(a.menus, key)
			}
		})
	}, func() {
		// Reopening during the exit starts a new menu in the same panel.
		ui.DynamicOn(live(func() *shelfPicker { return m.shelves }), func(p *shelfPicker) {
			keys = a.shelfMenuBody(p, func() { m.open = false }, func(at ui.Point, have bool) bool {
				return m.repeatsOpening(c.Now(), at, have)
			})
		})
	})
}

// shelfPanel is the shelf menu as a submenu of a context menu.
func (a *app) shelfPanel(m, parent *popMenu) {
	closeSelf := act(func() {
		if parent.child == m {
			parent.child, parent.childOf = nil, -1
		}
	})
	panel := ui.Column().Key("popmenu-sub").Label(m.label).TabStop(false).Style(
		s.Width(shelfMenuW), s.MaxHeight(shelfMenuMaxH), s.Margin(-menuPad, 0, 0, 0), s.Radius(menuR),
	)
	panelGlass(panel)
	popIn(panel, menuEnterScale, 0, menuExit)
	a.keepParentMenu(panel, parent)
	panel.OverlayShortcut(0, ui.KeyEscape, closeSelf)
	panel.Children(func() {
		keys := a.shelfMenuBody(m.shelves, func() { a.menu = nil }, func(ui.Point, bool) bool { return false })
		// In an empty search field Left has no caret to move.
		keys.input.OnKey(func(e ui.KeyEvent) bool {
			if e.Mods != 0 || e.Key != ui.KeyLeft || m.shelves.query != "" {
				return false
			}
			closeSelf()
			return true
		})
		// Without these the parent would act on keys pressed while nothing in the menu has focus.
		panel.OverlayShortcut(0, ui.KeyTab, func() { keys.tab(false) })
		panel.OverlayShortcut(ui.Shift, ui.KeyTab, func() { keys.tab(true) })
		panel.OverlayShortcut(0, ui.KeyDown, func() { keys.step(1) })
		panel.OverlayShortcut(0, ui.KeyUp, func() { keys.step(-1) })
		panel.OverlayShortcut(0, ui.KeyEnter, keys.enter)
	})
}

// shelfItems are the entries every work menu shares: a toggle for each shelf
// with its own button, and the full menu beside them.
func (a *app) shelfItems(t shelfTargets) []menuItem {
	if len(a.offeredShelves(t)) == 0 {
		return nil
	}
	m := a.messages()
	var out []menuItem
	for _, b := range a.quickShelves(t) {
		on := a.allOnShelf(b, t)
		out = append(out, menuItem{label: b.label(m), icon: shelfSVG(b.icon, on), checkable: true, on: on, do: func() { a.tapShelf(b.key, t, nil) }})
	}
	return append(out, menuItem{label: m.ShelfPutOn(), icon: iconShelves, shelves: &t})
}

// quickShelfText is the action a quick button offers.
func quickShelfText(m locales.Messages, name string, on bool) string {
	if on {
		return m.ShelfTakeOut(name)
	}
	return m.ShelfPutIn(name)
}

// heroShelves is what the shelf buttons on the detail page show.
type heroShelves struct {
	quick []bookshelf
	count int
	offer bool
}

func (a *app) heroShelves(d *detail) heroShelves {
	t := shelfTargets{ids: []int{d.m.id}}
	offered := a.offeredShelves(t)
	h := heroShelves{quick: a.quickShelves(t), offer: len(offered) > 0}
	if stage := a.shelveStage(d); stage != shelveNone && stage != shelveGone {
		h.quick = nil // Adding brings these, but they wait to take the place of the add pill's result.
	}
	for _, b := range offered {
		if a.allOnShelf(b, t) {
			h.count++
		}
	}
	return h
}

const (
	heroPillPadL = 13
	heroPillPadR = 15
	heroPillGap  = 7

	addPillGlyph = 16
	addPillPadL  = 14
	addPillPadR  = 16
)

func heroPillWidth(text string) float32 {
	if text == "" {
		return 36
	}
	return heroPillPadL + 15 + heroPillGap + shapeText(text, s.Of(s.FontSize(fontBody), s.FontWeight(500)), 0).Width + heroPillPadR
}

func heroAddPillWidth(text string) float32 {
	if text == "" {
		return 36
	}
	return addPillPadL + addPillGlyph + heroPillGap + shapeText(text, s.Of(s.FontSize(fontBody), s.FontWeight(500)), 0).Width + addPillPadR
}

// heroActionLayout is how the buttons beside "continue reading" fold to leave its verb readable.
type heroActionLayout struct {
	quickCompact bool // The quick shelf buttons are just icons.
	addCompact   bool // So is "add to library".
	quickLimit   int  // The quick shelf buttons shown; the rest stay in the shelf menu.
}

var heroUnfolded = heroActionLayout{quickLimit: maxQuickShelves}

// heroSideWidth is the room the buttons beside "continue reading" take, with the gap before each. "Add to library" counts
// with its resting text, so the row does not fold and unfold while the add runs; heroSideGrowth is what its other texts need.
func (a *app) heroSideWidth(d *detail, m locales.Messages, lay heroActionLayout) float32 {
	h := a.heroShelves(d)
	w := float32(36 + 8)
	if a.addPillShown(d) {
		label := ""
		if !lay.addCompact {
			label = m.LibraryAddToLibrary()
		}
		w += heroAddPillWidth(label) + 8
	}
	for _, b := range h.quick[:min(len(h.quick), lay.quickLimit)] {
		name := ""
		if !lay.quickCompact {
			name = b.label(m)
		}
		w += heroPillWidth(name) + 8
	}
	if h.offer {
		w += heroPillWidth("") + 8
	}
	return w
}

// heroLayout folds the buttons no more than needed to fit them in room, which
// is what "continue reading" leaves: quick shelves lose their names first, then
// leave the bar one by one, and only if it still does not fit does "add to
// library" drop its text.
func (a *app) heroLayout(d *detail, m locales.Messages, room float32) heroActionLayout {
	lay := heroUnfolded
	fits := func() bool { return a.heroSideWidth(d, m, lay) <= room }
	if fits() {
		return lay
	}
	if lay.quickCompact = true; fits() {
		return lay
	}
	for lay.quickLimit > 0 && !fits() {
		lay.quickLimit--
	}
	if !fits() {
		lay.addCompact = true
	}
	return lay
}

// heroPill is a glass button beside "continue reading". on may be nil.
func heroPill(key string, on func() bool, body func(hov func() bool)) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Style(
		s.Height(36), s.MinWidth(36), s.Radius(18), s.Gap(heroPillGap), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	)
	elasticButton(b)
	if on == nil {
		glassFace(b, s.Color{})
	} else {
		ui.Effect(func() {
			var tint s.Color
			if on() {
				tint = heroOnTint(t)
			}
			glassFace(b, tint)
		})
	}
	b.OnHover(hov.Set)
	return b.Children(func() { body(hov.Get) })
}

// quickShelfPills are the shelves the user gave their own button.
func (a *app) quickShelfPills(d *detail, layout func() heroActionLayout) {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := func() shelfTargets { return shelfTargets{ids: []int{d.m.id}} }
	compact := func() bool { return layout().quickCompact }
	ui.DynamicOn(live(func() string {
		var sig strings.Builder
		for _, b := range a.heroShelves(d).quick {
			fmt.Fprintf(&sig, "%s %q %s\n", b.key, b.label(m), b.icon)
		}
		return sig.String()
	}), func(string) {
		for i, b := range a.heroShelves(d).quick {
			ui.Show(func() bool { return i < layout().quickLimit }, func() {
				on := live(func() bool { return a.allOnShelf(b, t()) })
				name := b.label(m)
				text := func() string { return quickShelfText(m, name, on()) }
				pill := heroPill("quick-"+b.key.String(), on, func(hov func() bool) {
					ui.DynamicOn(on, func(on bool) { animIcon(shelfSVG(b.icon, on), 15, iconAnimOpts{Hovered: hov}) })
					ui.Show(func() bool { return !compact() }, func() {
						ui.Text(name).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true))
					})
				})
				a.shelveSuccessor(d, pill)
				pill.Label(text).Checked(on).Style(s.Dynamic(func() s.Attr {
					if compact() {
						return s.Padding(0)
					}
					return s.Padding(0, heroPillPadR, 0, heroPillPadL)
				}))
				pill.Tooltip(func() string {
					if compact() {
						return text()
					}
					return ""
				})
				pill.OnClick(act(func() { a.tapShelf(b.key, t(), nil) }))
			})
		}
	})
}

// shelfPill opens the menu with every shelf. It is always just an icon, leaving
// the room to the names of the quick shelf buttons.
func (a *app) shelfPill(d *detail) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Show(live(func() bool { return a.heroShelves(d).offer }), func() {
		count := live(func() int { return a.heroShelves(d).count })
		var hovered bool
		b := heroPill("shelves", nil, func(hov func() bool) {
			animIcon(iconShelves, 15, iconAnimOpts{Hovered: hov})
		})
		label := func() string { return m.ShelfButtonCount(count()) }
		b.Label(label).Tooltip(label)
		b.OnHover(func(in bool) { hovered = in })
		src := popSource{glass: true, hovered: &hovered, glyph: func() { ui.Icon(iconShelves).Style(s.Width(15), s.Height(15)) }}
		a.shelfMenuButton("shelves", b, s.AnchorTopEnd, src, func() shelfTargets { return shelfTargets{ids: []int{d.m.id}} })
	})
}
