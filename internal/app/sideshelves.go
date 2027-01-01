package app

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The sidebar lists the shelves under its sections and is the one place to
// switch them, also folded to a rail. With the list folded, or in a window too low for the list, the library's title
// and floating bar switch shelves instead, so there is always exactly one way.

const (
	navRowH        = 34
	navRowGap      = 2
	sideShelfPitch = navRowH + navRowGap
	sideShelfLeast = 3 // Rows to show before the list is worth its place.
	sideHeadH      = 32
	sideHeadBtn    = 28
	sideFadeH      = float32(28) // Rows fade out over this height where the list goes on.
)

// Unfolding, the rows slide out from under their heading one after another.
// Folding takes half as long and starts at the bottom.
const (
	sideStaggerRows = 6 // Rows further down move together with this one.
	sideOutStep     = 16 * time.Millisecond
	sideInStep      = 8 * time.Millisecond
	sideInFor       = 160 * time.Millisecond
	sideRowRise     = float32(8)
	sideRowSpread   = float32(4) // Each row comes from this much further than the one above.
	sideGlyphSmall  = float32(0.6)
)

var (
	sideOutPose  = ui.Animation{Spring: kitSpringFluid}
	sideOutFade  = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}
	sideOutGlyph = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.3}, Delay: 40 * time.Millisecond}
	sideInPose   = ui.Animation{Duration: sideInFor, Ease: kitEaseInOut}
	sideInFade   = ui.Animation{Duration: sideInFor, Ease: ui.CubicBezier(0.4, 0, 0.8, 0.6), NonMotion: true}
	sideInGlyph  = ui.Animation{Duration: sideInFor, Ease: ui.EaseOut}
	switchIn     = ui.Animation{Spring: kitSpringFluid, Delay: 90 * time.Millisecond}
	switchOut    = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}
)

// sideShelfState outlives the sidebar, which a theme change builds anew.
type sideShelfState struct {
	scroll     *ui.ScrollState
	toggled    time.Time // When the list was last folded or unfolded.
	base       int       // The first row in view then, which moves first.
	fold, more ui.Element
	list       ui.Element
}

func (s *sideShelfState) state() *ui.ScrollState {
	if s.scroll == nil {
		s.scroll = ui.NewScrollState()
	}
	return s.scroll
}

// sideShelf identifies a row of the list. A new icon makes a new row.
type sideShelf struct {
	key  shelfKey
	icon string
}

func (a *app) sideShelfRows() []sideShelf {
	tabs := a.shelfTabs()
	if len(tabs) == 0 {
		return nil
	}
	out := make([]sideShelf, 0, len(tabs)-1)
	for _, t := range tabs[1:] {
		out = append(out, sideShelf{t.shelf.key, t.icon()})
	}
	return out
}

// sideShelfRoom is about how high the list can be in the window of c. It is
// known before the first layout, so the page does not start with the wrong title.
func sideShelfRoom(c *ui.Context) float32 {
	top := float32(12 + 32)
	if c.TitleBar().Get().Left > 0 {
		top = barH/2 - 16 + 32
	}
	const (
		search   = 10 + 32 + 4
		groups   = 2 * (14 + 16)
		status   = 12 + 34
		gaps     = 12 * navRowGap
		paddings = 2*10 + 2
	)
	return c.Size().Get().Height - 2*edge - top - search - groups - float32(len(navItems)*navRowH) - sideHeadH - status - gaps - paddings
}

// sideShelves reports whether the sidebar of c shows the shelves' heading, and
// whether it lists the shelves under it.
func (a *app) sideShelves(c *ui.Context) (head, list bool) {
	n := len(a.sideShelfRows())
	if sideShelfRoom(c) < float32(min(n, sideShelfLeast)*sideShelfPitch) {
		return false, false
	}
	return n > 0 || a.managesShelves(), n > 0 && !a.cfg.ShelvesFolded
}

func shelfNavID(key shelfKey) string { return fmt.Sprintf("shelf/%v/%d", key.kind, key.id) }

// navID names the sidebar's entry for what the window shows.
func (a *app) navID(c *ui.Context) string {
	if a.section == sectionLib {
		if _, list := a.sideShelves(c); list && a.shelf.key != allShelves {
			return shelfNavID(a.shelf.key)
		}
	}
	return a.section
}

// openNav shows the page of a sidebar entry. Beside its shelves, the library's
// own entry means all of it, unless a detail page kept there is what returns.
func (a *app) openNav(c *ui.Context, id string) {
	if a.section == sectionStats && id != sectionStats && a.stats != nil {
		a.stats.cancelSlice()
	}
	if a.section == sectionSimilar && id != sectionSimilar {
		a.clearSimilar()
	}
	for _, r := range a.sideShelfRows() {
		if shelfNavID(r.key) == id {
			a.goTo(sectionLib)
			if a.shelf.key != r.key {
				a.selectShelf(r.key)
			}
			return
		}
	}
	kept := a.detail != nil && a.detail.host() == sectionLib
	if _, list := a.sideShelves(c); id == sectionLib && list && !kept && a.shelf.key != allShelves {
		a.selectShelf(allShelves)
	}
	if id == sectionHistory && a.section != id && (a.detail == nil || a.detail.host() != id) {
		a.arrangeBookmarkSpreads()
	}
	a.section = id
}

// clickNav is openNav for a click, which on the entry already shown goes back
// from a detail page to the list it was opened from.
func (a *app) clickNav(c *ui.Context, id string) {
	if a.shownDetail() != nil {
		if id == a.navID(c) {
			section := a.section
			a.closeDetail()
			a.section = section
			return
		}
		if id == a.section {
			a.dropDetail()
		}
	}
	a.openNav(c, id)
}

func (a *app) toggleSideShelves(c *ui.Context) {
	s, now := &a.sideShelf, c.Now()
	scroll := s.state()
	a.cfg.ShelvesFolded = !a.cfg.ShelvesFolded
	y := scroll.Y()
	rows := a.sideShelfRows()
	if i := slices.IndexFunc(rows, func(r sideShelf) bool { return r.key == a.shelf.key }); i >= 0 && !a.cfg.ShelvesFolded {
		view := min(sideShelfRoom(c), float32(len(rows)*sideShelfPitch-navRowGap))
		y = sideShelfReveal(y, i, len(rows), view)
		scroll.ScrollTo(0, y)
	}
	if now.Sub(s.toggled) > sideInFor+sideStaggerRows*sideInStep { // Turning back halfway keeps the order.
		s.base = int(y / sideShelfPitch)
	}
	s.toggled = now
	a.saveConfig()
}

// sideShelfReveal is the scroll position nearest to y at which row i of n is clear of the fades.
func sideShelfReveal(y float32, i, n int, view float32) float32 {
	top := float32(i * sideShelfPitch)
	y = min(max(y, top+navRowH+sideFadeH-view), max(top-sideFadeH, 0))
	return max(min(y, float32(n*sideShelfPitch-navRowGap)-view), 0)
}

type navRowOpts struct {
	id     string
	label  string // What the row shows.
	name   func() string
	more   func() string // What the row counts, for the rail's tooltip.
	cut    bool          // The label does not fit beside the count.
	motion *navMotion
	glyph  func(ui.Element)
	body   func()
}

// navRow is a sidebar entry. The thumb of the selected one slides between them all.
func (a *app) navRow(c *ui.Context, t *ui.Theme, sel *ui.Signal[string], o navRowOpts) ui.Element {
	on := func() bool { return sel.Get() == o.id }
	hov := ui.NewSignal(false)
	item := ui.SidebarItem(o.id, nil, o.label).Style(
		style.Width(a.sideRowW), style.Height(navRowH), style.Padding(func() style.Edges {
			const left = 12 + navGlyphSize + navGlyphGap
			return style.Pad(0, min(12, a.sideRowW()-left), 0, left)
		}),
		style.Gap(navGlyphGap), style.Radius(itemR),
		style.Checked(style.Background(style.Transparent)),
		style.TextColor(func() style.Color { return t.Text.Alpha(a.sideInk()) }),
	)
	item.Tooltip(live(func() string {
		more := ""
		if o.more != nil {
			more = o.more()
		}
		switch {
		case !a.sideOpen() && more != "":
			return locales.In(c.Locale()).NavRailTip(o.label, more)
		case !a.sideOpen() || o.cut:
			return o.label
		}
		return ""
	})).TooltipPlacement(railTip)
	if o.name != nil {
		item.Label(o.name)
	}
	item.OnHover(hov.Set)
	ui.Effect(func() {
		if on() {
			item.Current(ui.CurrentPage)
		} else {
			item.Current(ui.CurrentNone)
		}
	})
	item.OnClick(act(func() { a.clickNav(c, o.id) }))
	return item.Children(func() {
		g := navGlyphLive(t, hov.Get, o.motion, 12, (navRowH-navGlyphSize)/2, on, func() bool { return a.mainNav.Valid() && a.mainNav.Focused() })
		if o.glyph != nil {
			o.glyph(g)
		}
		ui.Show(on, func() { rowSlideAt("主导航", navSelected(t), itemR, false) })
		if o.body != nil {
			o.body()
		}
	})
}

// sideShelfGroup is the shelves' heading and list.
func (a *app) sideShelfGroup(t *ui.Theme, sel *ui.Signal[string]) {
	c := ui.Current()
	ui.Show(live(func() bool { head, _ := a.sideShelves(c); return head }), func() {
		a.railGroup(func() ui.Element { return a.sideShelfHead(c, t) })
		a.sideShelfList(c, t, sel)
	})
}

func (a *app) sideShelfHead(c *ui.Context, t *ui.Theme) ui.Element {
	m := locales.In(c.Locale())
	s := &a.sideShelf
	open := live(func() bool { return !a.cfg.ShelvesFolded })
	return ui.Row().Key("side-shelf-head").Style(style.Height(sideHeadH), style.NoShrink(true), style.Align(style.Center), style.Padding(4, 6, 0, 0), style.Opacity(a.sideInk)).IgnoreInput(live(func() bool { return !a.sideOpen() })).Children(func() {
		title := func() {
			ui.Text(m.ShelfTabs()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(kitTokens().InkSecondary), style.SingleLine(true))
		}
		foldable := live(func() bool { return a.sideTextShown() && len(a.sideShelfRows()) > 0 })
		ui.Show(func() bool { return !foldable() }, func() {
			ui.Show(live(a.sideTextShown), func() { ui.Box().Style(style.Padding(0, 12)).Children(title) })
		})
		ui.Show(foldable, func() {
			hov := ui.NewSignal(false)
			b := ui.ButtonBase().Label(m.CommonSectionGroup(m.ShelfTabs())).Expanded(open).Ref(&s.fold).Style(
				style.Height(sideHeadBtn), style.Padding(0, 8, 0, 12), style.Gap(6), style.Radius(itemR), style.Align(style.Center), style.NoShrink(true),
				style.Hover(style.Background(t.SurfaceHover)),
			)
			b.OnHover(hov.Set)
			b.OnClick(act(func() { a.toggleSideShelves(c) }))
			b.Children(func() {
				title()
				turn := ui.AnimateTo(func() float32 { return -90 * boolF(!open()) }, sideOutPose)
				ui.Icon(iconChevronDown).Style(style.Width(11), style.Height(11), style.TextColor(kitTokens().InkSecondary), style.Rotate(turn.Get))
			})
		})
		ui.Spacer()
		ui.Show(live(func() bool { return a.sideTextShown() && a.managesShelves() }), func() { a.sideShelfMore(t, m) })
	})
}

// sideShelfMore opens the actions on shelves. The menu grows from the button over the page and leaves the list in view.
func (a *app) sideShelfMore(t *ui.Theme, m locales.Messages) {
	const key = "library-shelves"
	hov := ui.NewSignal(false)
	var hovBool bool
	open := live(func() bool { cm := a.menus[key]; return cm != nil && cm.open })
	b := ui.ButtonBase().Label(m.ShelfMenuButton()).Tooltip(m.ShelfMenuButton()).Ref(&a.sideShelf.more).Style(
		style.Width(sideHeadBtn), style.Height(sideHeadBtn), style.Radius(sideHeadBtn/2), style.NoShrink(true),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(func() style.Color {
			if open() || hov.Get() {
				return t.SurfaceHover
			}
			return style.Transparent
		}),
	)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() { animIcon(iconMore, 15, iconAnimOpts{Hovered: hov.Get}) })
	src := popSource{hovered: &hovBool, glyph: func() { ui.Icon(iconMore).Style(style.Width(15), style.Height(15)) }}
	a.actionMenu(key, b, style.AnchorTopStart, m.ShelfMenuButton(), src, func() []menuItem { return a.libraryShelfItems(m) })
}

func (a *app) sideShelfList(c *ui.Context, t *ui.Theme, sel *ui.Signal[string]) {
	s := &a.sideShelf
	scroll := s.state()
	open := live(func() bool { return !a.cfg.ShelvesFolded })
	reduce := kitPrefs().ReduceMotion
	// The rows stay until the last of them has gone in.
	stay := ui.NewAnimated(boolF(ui.Untrack(open)), ui.Animation{})
	ui.Watch(open, func(on, _ bool) {
		if on || reduce {
			stay.Jump(boolF(on))
			return
		}
		last := min(max(len(a.sideShelfRows())-1, 0), sideStaggerRows)
		stay.Animate(0, ui.Animation{Duration: sideInFor + time.Duration(last)*sideInStep, Ease: ui.Linear, NonMotion: true})
	})
	ui.Show(func() bool { return open() || stay.Get() > 0 }, func() {
		list := ui.ScrollView().Key("side-shelves").Ref(&s.list).TrackScroll(scroll).IgnoreInput(func() bool { return !open() }).AccessHidden(func() bool { return !open() }).
			Style(style.Shrink(1), style.MinHeight(0), style.Gap(navRowGap), barLane(0, navInset-1))
		menuScrollbar(list, navInset-1)
		size := list.Size()
		fadeEdges(list, func() float32 { return size.Get().Height }, scroll)
		// The open sidebar has less room for the list than the rail. A selected row in view stays in view as it shrinks.
		ui.Watch(func() float32 { return size.Get().Height }, func(view, was float32) {
			if view <= 0 || view >= was {
				return
			}
			rows, id := a.sideShelfRows(), sel.Peek()
			i := slices.IndexFunc(rows, func(r sideShelf) bool { return shelfNavID(r.key) == id })
			y := scroll.Y()
			if i < 0 || float32(i*sideShelfPitch+navRowH) <= y || float32(i*sideShelfPitch) >= y+was {
				return
			}
			if to := sideShelfReveal(y, i, len(rows), view); to != y {
				scroll.ScrollTo(0, to)
			}
		})
		ui.Watch(sel.Get, func(id, _ string) {
			rows := a.sideShelfRows()
			i := slices.IndexFunc(rows, func(r sideShelf) bool { return shelfNavID(r.key) == id })
			view := size.Get().Height
			if i < 0 || view <= 0 {
				return
			}
			if y := sideShelfReveal(scroll.Y(), i, len(rows), view); y != scroll.Y() {
				if reduce {
					scroll.ScrollTo(0, y)
				} else {
					scroll.ScrollTo(0, y, ui.Smooth)
				}
			}
		})
		list.Children(func() {
			ui.For(live(a.sideShelfRows), func(r sideShelf) sideShelf { return r }, func(r sideShelf) {
				a.sideShelfRow(c, t, sel, r, open)
			})
		})
	})
}

func (a *app) sideShelfRow(c *ui.Context, t *ui.Theme, sel *ui.Signal[string], r sideShelf, open func() bool) {
	m := locales.In(c.Locale())
	s := &a.sideShelf
	// A name edited elsewhere keeps the row, and with it the focus and the hover.
	cur := func() tab {
		tabs := a.shelfTabs()
		if i := slices.IndexFunc(tabs, func(t tab) bool { return t.shelf.key == r.key }); i >= 0 {
			return tabs[i]
		}
		return tab{}
	}
	name := live(func() string { return cur().name(m) })
	plain := r.icon == shelfIcon("")
	reduce := kitPrefs().ReduceMotion
	place := func() (n, last int) {
		rows := a.sideShelfRows()
		last = min(max(len(rows)-1, 0), sideStaggerRows)
		return min(max(slices.Index(rows, r)-s.base, 0), last), last
	}
	n, _ := place()
	rise := sideRowRise + sideRowSpread*float32(n)
	pose, fade, glyph := ui.NewAnimated(1, sideOutPose), ui.NewAnimated(1, sideOutFade), ui.NewAnimated(1, sideOutGlyph)
	move := func(on bool) {
		n, last := place()
		if on {
			wait := time.Duration(n) * sideOutStep
			pose.Animate(1, delayed(sideOutPose, wait))
			fade.Animate(1, delayed(sideOutFade, wait))
			glyph.Animate(1, delayed(sideOutGlyph, wait))
			return
		}
		wait := time.Duration(last-n) * sideInStep
		pose.Animate(0, delayed(sideInPose, wait))
		fade.Animate(0, delayed(sideInFade, wait))
		glyph.Animate(0, delayed(sideInGlyph, wait))
	}
	// A row made as the list unfolds comes in with it. One added later, or by a theme change, is just there.
	if !reduce && !s.toggled.IsZero() && c.Now().Sub(s.toggled) < sideOutStep {
		pose.Jump(0)
		fade.Jump(0)
		glyph.Jump(0)
		move(true)
	}
	ui.Watch(open, func(on, _ bool) {
		if !reduce {
			move(on)
		}
	})
	ui.DynamicOn(name, func(label string) {
		row := a.navRow(c, t, sel, navRowOpts{
			id: shelfNavID(r.key), label: label, name: live(func() string { return cur().label(m) }),
			motion: &navMotion{whole: shelfSVG(r.icon, false)},
			glyph: func(g ui.Element) {
				g.Style(style.Scale(func() float32 { return lerp(sideGlyphSmall, 1, glyph.Get()) }))
				if plain {
					g.Style(style.Opacity(func() float32 { return 1 - a.railInk() }))
				}
			},
			more: live(func() string {
				if tb := cur(); tb.partial {
					return m.ShelfConfirmedCount(tb.count)
				}
				return m.LibraryResultCount(cur().count)
			}),
			cut: shapeText(label, style.FontSize(fontBody), 0).Width > sideShelfNameW,
			body: func() {
				ui.Text(live(func() string { return cur().badge() })).Style(
					style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.FontFeatures("tnum"), style.NoShrink(true), style.Opacity(a.sideInk))
				if plain {
					a.railInitial(t, label)
				}
			},
		})
		row.Style(
			style.Y(func() float32 { return -rise * (1 - pose.Get()) }),
			style.Opacity(func() float32 { return clamp01(fade.Get()) }),
		)
	})
}

// sideShelfNameW is the room for a name beside a count of two digits.
const sideShelfNameW = sideW - 2*navInset - 12 - navGlyphSize - navGlyphGap - navGlyphGap - 14 - 12

func delayed(a ui.Animation, by time.Duration) ui.Animation {
	a.Delay += by
	return a
}

// fadeEdges fades what a scroll view cuts off at its top and bottom, less the nearer its end is.
func fadeEdges(e ui.Element, height func() float32, scroll *ui.ScrollState) {
	type fades struct{ height, top, bottom float32 }
	now := ui.NewMemo(func() fades {
		y := scroll.Y()
		return fades{height(), min(max(y, 0), sideFadeH), min(max(scroll.MaxY()-y, 0), sideFadeH)}
	})
	ui.Effect(func() {
		f := now.Get()
		if f.height <= 0 || f.top < 0.5 && f.bottom < 0.5 {
			e.Mask()
			return
		}
		ink := style.RGB(0, 0, 0)
		end := func(cut float32) style.Color { return ink.Alpha(1 - cut/sideFadeH) }
		e.Mask(ui.Mask{Image: ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
			{Color: end(f.top), At: 0}, {Color: ink, At: f.top / f.height},
			{Color: ink, At: 1 - f.bottom/f.height}, {Color: end(f.bottom), At: 1},
		}}})
	})
}

// shelfSwitching reports whether the library's title and floating bar switch shelves, because the sidebar does not.
func (a *app) shelfSwitching(c *ui.Context) bool {
	head, list := a.sideShelves(c)
	return !list && (len(a.shelfTabs()) > 1 || a.managesShelves() && !head)
}

// shelfChoices are the shelves and, after them, the actions the sidebar's heading otherwise offers.
func (a *app) shelfChoices(m locales.Messages) []menuChoice {
	tabs := a.shelfTabs()
	if len(tabs) == 0 {
		tabs = []tab{{count: len(a.libraryShelfManga())}}
	}
	out := make([]menuChoice, 0, len(tabs)+3)
	for _, tb := range tabs {
		c := menuChoice{label: tb.name(m), hint: tb.badge(), icon: shelfSVG(tb.icon(), false), checkable: true, on: tb.shelf.key == a.shelf.key, do: func() {
			if a.shelf.key != tb.shelf.key {
				a.selectShelf(tb.shelf.key)
			}
		}}
		if tb.shelf.key == allShelves {
			c.label, c.icon = m.CommonAll(), iconLibrary
		}
		out = append(out, c)
	}
	if a.managesShelves() {
		acts := menuChoices(a.libraryShelfItems(m))
		acts[0].gap = true
		out = append(out, acts...)
	}
	return out
}

// libraryName is the library's title: the shelf in view, or the library itself.
func (a *app) libraryName(m locales.Messages) string {
	tabs := a.shelfTabs()
	if i := slices.IndexFunc(tabs, func(t tab) bool { return t.shelf.key == a.shelf.key }); i >= 0 {
		return tabs[i].name(m)
	}
	return m.LibraryTitle()
}

// libraryTitle names the shelf in view. While the sidebar does not list the shelves, a button beside it does.
func (a *app) libraryTitle() {
	c := ui.Current()
	m := locales.In(c.Locale())
	const key = "shelf-title"
	can := live(func() bool { return a.shelfSwitching(c) })
	show := ui.NewAnimated(boolF(ui.Untrack(can)), switchIn)
	ui.Watch(can, func(on, _ bool) {
		switch {
		case kitPrefs().ReduceMotion:
			show.Jump(boolF(on))
		case on:
			show.Animate(1, switchIn)
		default:
			show.Animate(0, switchOut)
		}
	})
	var menu *choiceMenu
	title := ui.Text(live(func() string { return a.libraryName(m) })).Style(
		style.FontSize(fontPage), style.FontWeight(style.Bold), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
	// The keyboard and screen readers use the button. A click on the name is a shortcut to it.
	title.OnPointer(func(e ui.PointerEvent) {
		if menu != nil && ui.Untrack(can) && e.Kind == ui.PointerPress && e.Button == 0 {
			menu.lastPtr, menu.hasPtr = e.Window, true
			menu.press()
		}
	})
	ui.Show(func() bool { return can() || show.Get() > 0.002 }, func() {
		size := kitSize(sizeSM).height()
		// The box takes its width as the button comes, so the count beside it moves over instead of jumping.
		ui.Row().Key("shelf-switch").IgnoreInput(func() bool { return !can() }).Style(
			style.AlignSelf(style.Center), style.NoShrink(true), style.Height(size),
			style.Width(func() float32 { return size * max(show.Get(), 0) }),
			style.Margin(func() style.Edges { return style.Pad(0, -4*(1-clamp01(show.Get())), 0, 0) }),
			style.Opacity(func() float32 { return clamp01(show.Get()) }),
			style.Scale(func() float32 { return lerp(sideGlyphSmall, 1, show.Get()) }),
		).Children(func() {
			var hov bool
			b := kitIconButton(m.ShelfTabs(), iconChevronDown, kitButtonOpts{Variant: btnGlass, Size: sizeSM})
			b.OnHover(func(in bool) { hov = in })
			menu = a.bindMenuButton(key, b, nil)
			items := func() []menuChoice { return a.shelfChoices(m) }
			src := popSource{glass: true, hovered: &hov, glyph: func() { ui.Icon(iconChevronDown).Style(style.Width(14), style.Height(14)) }}
			a.menuPanelLive(menu, key, b, style.AnchorTopStart, m.ShelfTabs(), src, func() float32 { return choiceWidth(items()) }, items)
		})
	})
}

func (t tab) badge() string {
	if t.partial {
		return "—"
	}
	return strconv.Itoa(t.count)
}

// libraryHead is the library's title row. Below window buttons at the top right, the tools take a second row.
func (a *app) libraryHead() {
	m := locales.In(ui.Current().Locale())
	a.shelfBar.run = shelfTop - edge
	count := live(func() string {
		if a.shelfDownloadProblem(a.shelf.key) != nil {
			return m.ShelfConfirmedCount(len(a.visible))
		}
		if a.shelf.query != "" {
			return m.LibrarySearchResultsCount(len(a.visible))
		}
		return m.LibraryResultCount(len(a.visible))
	})
	counted := func() {
		ui.Text(count).Style(style.FontSize(fontSmall), style.TextColor(func() style.Color { return kitTokens().InkSecondary }), style.SingleLine(true), style.NoShrink(true))
	}
	named := func(more func()) {
		ui.Row().Key("title").Style(style.Gap(10), style.Align(style.Baseline), style.MinWidth(0), style.Shrink(1)).Children(func() {
			onPage(a.libraryTitle)
			more()
		})
	}
	head := ui.Column().Key("shelf-ctrl")
	a.shelfBar.dock(&a.shelfList, head)
	head.Children(func() {
		ui.DynamicOn(live(func() float32 { return a.capsRoom() - shelfRight }), func(caps float32) {
			if caps <= 0 {
				ui.Row().Style(style.Height(libraryTitleH), style.Gap(stickyGap), style.Align(style.Center)).Children(func() {
					barSides(func() { named(counted) }, a.libraryTools)
				})
				return
			}
			ui.Row().Style(style.Height(libraryTitleH), style.Align(style.Center), style.Padding(0, caps, 0, 0)).Children(func() { named(func() {}) })
			ui.Row().Style(style.Height(ctrlH), style.Gap(stickyGap), style.Align(style.Center), style.Margin(-4, 0, 0, 0)).Children(func() {
				barSides(counted, a.libraryTools)
			})
		})
	})
}

const libraryTitleH = 40
