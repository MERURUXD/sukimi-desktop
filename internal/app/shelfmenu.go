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
	failed map[shelfKey]func(locales.Messages) string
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

func (a *app) tapPickedShelf(p *shelfPicker, key shelfKey) {
	delete(p.failed, key)
	picked, _ := a.bookshelf(key)
	name := picked.label(a.messages())
	a.tapShelf(key, p.shelfTargets, func(on bool, err error) {
		_, ok := a.bookshelf(key)
		if !ok || !p.isOpen() {
			a.failShelfTap(shelfTap{key: key, name: name, on: on}, err)
			return
		}
		p.failed[key] = func(m locales.Messages) string {
			return errorDetail(m, err)
		}
	})
}

func (a *app) createPickedShelf(p *shelfPicker) {
	name := strings.TrimSpace(p.query)
	if name == "" {
		p.naming = true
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
	input ui.Element // The search field, which has the focus.
}

// shelfMenuBody fills a menu panel. dismiss closes the menu, and repeats
// reports a click that only repeats the one that opened it.
func (a *app) shelfMenuBody(p *shelfPicker, dismiss func(), repeats func(ui.Point, bool) bool) shelfMenuKeys {
	c := ui.Current()
	m := locales.In(c.Locale())
	hi := ui.NewSignal(p.hi)
	ring := ui.NewSignal(false) // Focus stays in the search field, so keyboard moves draw their own ring.
	setHi := func(i int, byKey bool) {
		p.hi = i
		hi.Set(i)
		ring.Set(byKey && i >= 0)
	}
	var rows []ui.Element
	var taps []func()
	var search ui.Element
	keys := shelfMenuKeys{
		step: func(d int) {
			n, i := len(taps), hi.Peek()
			if n == 0 {
				return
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
			if i := hi.Peek(); i >= 0 && i < len(taps) {
				taps[i]()
			}
		},
		focus: func() {
			if search.Valid() {
				search.Focus(ui.FocusOptions{PreventScroll: true})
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
			in.AutoFocus()
			in.OnSubmit(func() { keys.enter() })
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
		ui.ScrollView().Style(s.Shrink(1)).Children(func() {
			ui.Column().Role(ui.RoleMenu).Label(m.ShelfPutOn()).Style(s.Padding(menuPad - 1)).Children(func() {
				ui.Show(live(func() bool { return len(p.recent) > 0 && strings.TrimSpace(p.query) == "" }), func() {
					a.recentShelfChips(p, keys.focus)
				})
				ui.DynamicOn(live(func() string { return fmt.Sprintf("%#v", a.shelfMenuItems(m, p)) }), func(string) {
					rows, taps = nil, nil
					add := func(key, label string, tap func(), fill func(hot func() bool)) ui.Element {
						i := len(taps)
						hot := func() bool { return hi.Get() == i }
						var at ui.Point
						var pressed bool
						tap = act(tap)
						taps = append(taps, tap)
						row := ui.ButtonBase().Key(key).Label(label).TabStop(false).Style(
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
					for _, it := range a.shelfMenuItems(m, p) {
						switch it.kind {
						case shelfMenuCaption:
							shelfMenuNote(it.label).Style(s.Padding(8, menuRowX, 4, menuRowX))
						case shelfMenuEmpty:
							shelfMenuNote(it.label).Style(s.FontSize(fontBody), s.Padding(8, menuRowX))
						case shelfMenuGap:
							ui.Box().Style(s.Height(menuGap))
						case shelfMenuShelf:
							state := live(func() shelfRow { return a.shelfRow(m, p, it.key) })
							add(it.key.String(), it.label, func() { a.tapPickedShelf(p, it.key) }, func(hot func() bool) { shelfMenuRowBody(p, it, state, hot) }).
								Checked(func() bool { return state().on }).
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
							}, func(hot func() bool) { shelfMenuLabel(iconSettings2, hot, it.label, 400, nil) })
						}
					}
					if hi.Peek() >= len(taps) {
						setHi(-1, false)
					}
				})
			})
		})
	})
	keys.input = search
	return keys
}

func shelfMenuNote[V ui.StringValue](text V) ui.Element {
	return glassText(text).Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted))
}

// recentShelfChips offers the shelves used last as a shortcut to rows further down.
func (a *app) recentShelfChips(p *shelfPicker, done func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	shelfMenuNote(m.ShelfRecent()).Style(s.Padding(6, menuRowX, 6, menuRowX))
	ui.Row().Style(s.Gap(6), s.Wrap(true), s.Padding(0, menuRowX, 4, menuRowX)).Children(func() {
		for _, key := range p.recent {
			b, ok := a.bookshelf(key)
			if !ok || !a.offersShelf(b, p.shelfTargets) {
				continue
			}
			on := live(func() bool { return a.shelfRow(m, p, key).on })
			chip := filterChip(b.label(m), func() chipState { return chipIs(on())() }, chipOpts{})
			chip.TabStop(false).OnClick(act(func() {
				a.tapPickedShelf(p, key)
				done()
			}))
		}
	})
}

// shelfMenuLabel draws the icon and name of a row, and its note underneath.
func shelfMenuLabel(icon *ui.SVG, hot func() bool, label string, weight s.Weight, note func()) {
	glassGlyph(icon, menuIconW, iconAnimOpts{Hovered: hot, Color: s.Palette.Text})
	ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
		glassText(label).Style(s.FontSize(fontBody), s.FontWeight(weight), s.SingleLine(true))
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
	mark := ui.Icon(iconCheck).Style(
		s.Width(menuMarkW), s.Height(menuMarkW), s.NoShrink(true),
		s.Scale(func() float32 { return 0.6 + 0.4*max(tick.Get(), 0) }),
		s.Opacity(func() float32 { return clamp01(tick.Get()) }),
	)
	applyGlassInk(mark)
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
			glassText(func() string { return state().action }).Style(s.FontSize(fontSmall), s.FontWeight(500), s.SingleLine(true))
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
	}).Description(note)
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
	src.onTab = func(bool) { keys.focus() }
	popMorph(b, &m.open, &m.motion, src, menuR, func() ui.Placement { return morphPlacement(b, at) }, func(p ui.Element) {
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
		panel.OverlayShortcut(0, ui.KeyTab, keys.focus)
		panel.OverlayShortcut(ui.Shift, ui.KeyTab, keys.focus)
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
		out = append(out, menuItem{label: b.label(m), icon: shelfSVG(b.icon, on), on: on, do: func() { a.tapShelf(b.key, t, nil) }})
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
	return 14 + 14 + 7 + shapeText(text, s.Of(s.FontSize(fontBody), s.FontWeight(500)), 0).Width + 16
}

// heroActionLayout holds the progressive folding state for the detail hero
// action row so the primary read button keeps its verb readable without
// overlapping adjacent pills or overflowing the row.
type heroActionLayout struct {
	quickCompact bool
	shelfCompact bool
	addCompact   bool
	quickLimit   int
	quickTotal   int
	sideW        float32
}

func (a *app) heroSideWidthFor(h heroShelves, addLabel string, quickCompact, shelfCompact, addCompact bool, quickLimit int, hasRead bool, m locales.Messages) float32 {
	var w float32
	n := 0
	add := func(bw float32) {
		w += bw
		n++
	}
	if addLabel != "" {
		if addCompact {
			add(36)
		} else {
			add(heroAddPillWidth(addLabel))
		}
	}
	for i := 0; i < min(quickLimit, len(h.quick)); i++ {
		name := ""
		if !quickCompact {
			name = h.quick[i].label(m)
		}
		add(heroPillWidth(name))
	}
	if h.offer {
		text := ""
		if !shelfCompact {
			text = shelfButtonText(m, h.count)
		}
		add(heroPillWidth(text))
	}
	add(36)
	if hasRead {
		w += float32(n) * 8
	} else if n > 1 {
		w += float32(n-1) * 8
	}
	return w
}

// heroLayout chooses the least-degraded tier that keeps the read button's verb
// readable inside rowW:
//  0. Full labels on all side pills (when chapter title also fits).
//  1. Quick shelf pills drop their names to 36px icons.
//  2. Shelf pill (and uncollected add pill if needed) drops its text to a 36px icon.
//  3. Extra quick shelf icons fold into the shelf menu so the rest fits.
func (a *app) heroLayout(d *detail, m locales.Messages, rowW, readMinW, readWithChapterW float32, hasRead bool) heroActionLayout {
	h := a.heroShelves(d)
	addLabel := ""
	if a.libraryCard(d.m.id) == nil {
		addLabel = a.addPillLabel(d.m, m)
	}
	lay := heroActionLayout{
		quickLimit: len(h.quick),
		quickTotal: len(h.quick),
	}
	lay.sideW = a.heroSideWidthFor(h, addLabel, false, false, false, lay.quickLimit, hasRead, m)
	if rowW <= 0 || readWithChapterW+lay.sideW <= rowW {
		return lay
	}
	lay.quickCompact = true
	lay.sideW = a.heroSideWidthFor(h, addLabel, true, false, false, lay.quickLimit, hasRead, m)
	if readMinW+lay.sideW <= rowW {
		return lay
	}
	if h.offer {
		lay.shelfCompact = true
		lay.sideW = a.heroSideWidthFor(h, addLabel, true, true, false, lay.quickLimit, hasRead, m)
		if readMinW+lay.sideW <= rowW {
			return lay
		}
	}
	if addLabel != "" {
		lay.addCompact = true
		lay.sideW = a.heroSideWidthFor(h, addLabel, true, lay.shelfCompact, true, lay.quickLimit, hasRead, m)
		if readMinW+lay.sideW <= rowW {
			return lay
		}
	}
	baseSide := a.heroSideWidthFor(h, addLabel, true, lay.shelfCompact, lay.addCompact, 0, hasRead, m)
	rem := rowW - readMinW - baseSide
	fit := 0
	if rem > 0 {
		fit = min(len(h.quick), int(rem/(36+8)))
	}
	lay.quickLimit = fit
	lay.sideW = a.heroSideWidthFor(h, addLabel, true, lay.shelfCompact, lay.addCompact, lay.quickLimit, hasRead, m)
	return lay
}

func shelfButtonText(m locales.Messages, n int) string {
	if n == 0 {
		return m.ShelfButton()
	}
	return fmt.Sprintf("%s %d", m.ShelfButton(), n)
}

// heroPill is a labeled glass button beside "continue reading". on may be nil.
func heroPill(key string, on func() bool, body func(hov func() bool)) ui.Element {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	hov := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).Style(
		s.Height(36), s.MinWidth(36), s.Radius(18), s.Gap(heroPillGap), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	)
	if on == nil {
		tintedGlassButton(b, s.Color{})
	} else {
		ui.Effect(func() {
			var tint s.Color
			if on() {
				tint = heroOnTint(t)
			}
			tintedGlassButton(b, tint)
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
		for _, b := range a.quickShelves(t()) {
			fmt.Fprintf(&sig, "%s %q %s\n", b.key, b.label(m), b.icon)
		}
		return sig.String()
	}), func(string) {
		for i, b := range a.quickShelves(t()) {
			i, b := i, b
			ui.Show(func() bool { return i < layout().quickLimit }, func() {
				on := live(func() bool { return a.allOnShelf(b, t()) })
				name := b.label(m)
				text := func() string { return quickShelfText(m, name, on()) }
				pill := heroPill("quick-"+b.key.String(), on, func(hov func() bool) {
					ui.DynamicOn(on, func(on bool) { glassGlyph(shelfSVG(b.icon, on), 15, iconAnimOpts{Hovered: hov}) })
					ui.Show(func() bool { return !compact() }, func() {
						glassText(name).Style(s.FontSize(fontBody), s.FontWeight(500), s.SingleLine(true))
					})
				})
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

// shelfPill opens the menu with every shelf.
func (a *app) shelfPill(d *detail, compact func() bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Show(live(func() bool { return a.heroShelves(d).offer }), func() {
		count := live(func() int { return a.heroShelves(d).count })
		var hovered bool
		b := heroPill("shelves", nil, func(hov func() bool) {
			glassGlyph(iconShelves, 15, iconAnimOpts{Hovered: hov})
			ui.Show(func() bool { return !compact() }, func() {
				glassText(func() string { return shelfButtonText(m, count()) }).Style(s.FontSize(fontBody), s.FontWeight(500), s.FontFeatures("tnum"), s.SingleLine(true))
			})
		})
		b.Label(func() string { return m.ShelfButtonCount(count()) }).Style(s.Dynamic(func() s.Attr {
			if compact() {
				return s.Padding(0)
			}
			return s.Padding(0, heroPillPadR, 0, heroPillPadL)
		}))
		b.Tooltip(func() string {
			if compact() {
				return m.ShelfButtonCount(count())
			}
			return ""
		})
		b.OnHover(func(in bool) { hovered = in })
		src := popSource{glass: true, hovered: &hovered, glyph: func() { ui.Icon(iconShelves).Style(s.Width(15), s.Height(15)) }}
		a.shelfMenuButton("shelves", b, s.AnchorTopEnd, src, func() shelfTargets { return shelfTargets{ids: []int{d.m.id}} })
	})
}
