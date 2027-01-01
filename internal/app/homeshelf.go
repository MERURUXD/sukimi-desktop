package app

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Every shelf can be a Home widget, hidden until the user adds it. Read later
// keeps the ID it had before shelves, which is visible by default.
const (
	// weekChipW keeps a long shelf name from crowding out the other filters.
	weekChipW       = 96
	weekChipMinW    = 48
	homeLaterID     = "later"
	homeShelfPrefix = "shelf:"
)

// homeShelfScope tells accounts apart, since the layout is shared by all of
// them and shelf IDs are only unique within one.
func (a *app) homeShelfScope() string {
	account := a.cfg.lastAccount() // Its Key is empty until the user is known.
	h := fnv.New32a()
	fmt.Fprintf(h, "%s\n%d", account.Instance.Key(), account.User)
	return fmt.Sprintf("%08x", h.Sum32())
}

func (a *app) homeShelfID(key shelfKey) string {
	if key.kind == shelfLater {
		return homeLaterID
	}
	return homeShelfPrefix + a.homeShelfScope() + ":" + key.String()
}

// homeShelves returns the shelves Home can show.
func (a *app) homeShelves() []bookshelf {
	return slices.DeleteFunc(a.bookshelves(), func(b bookshelf) bool {
		if b.system {
			return a.nsfwHides()
		}
		return b.policy[backend.ShelfPolicyHideFromHome]
	})
}

func (a *app) homeShelf(id string) (bookshelf, bool) {
	for _, b := range a.homeShelves() {
		if a.homeShelfID(b.key) == id {
			return b, true
		}
	}
	return bookshelf{}, false
}

// homeDefaults adds the shelves to the built-in widgets. Shelves of another
// account, or not read yet, stay in the layout so that they return to their place.
func (a *app) homeDefaults() home.Default {
	d := homeDefaults()
	add := func(id string) {
		if !slices.Contains(d.Order, id) {
			d.Order = append(d.Order, id)
			d.Hidden = append(d.Hidden, id)
		}
	}
	for _, b := range a.homeShelves() {
		add(a.homeShelfID(b.key))
	}
	for _, id := range a.cfg.Home.Order {
		if strings.HasPrefix(id, homeShelfPrefix) {
			add(id)
		}
	}
	return d
}

// homeModule returns the widget with id. It reports false for a shelf that Home
// cannot show now.
func (a *app) homeModule(id string) (homeModule, bool) {
	static := !strings.HasPrefix(id, homeShelfPrefix)
	if static && (id != homeLaterID || !a.managesShelves()) {
		return homeModuleByID(id), true
	}
	b, ok := a.homeShelf(id)
	m := homeModule{id: id, span: home.Half}
	if static {
		m = homeModuleByID(id)
	} else if ok {
		m.block = func(a *app, p *homePage, w float32) (homeBlock, bool) { return a.shelfBlock(p, b, w) }
		m.form = tileForm
	}
	if ok {
		m.title = b.label(a.messages())
	}
	return m, ok
}

func (m homeModule) name(msgs locales.Messages) string {
	if m.title != "" {
		return m.title
	}
	return homeModuleTitle(msgs, m.id)
}

func (m homeModule) emptyHint(msgs locales.Messages) string {
	if m.title != "" && m.title != homeModuleTitle(msgs, m.id) {
		return msgs.HomeEmptyShelf()
	}
	return homeEmptyHintText(msgs, m.id)
}

// moveHome puts a widget at an index among those on screen. The layout also
// holds widgets that are not, such as shelves of another account.
func (a *app) moveHome(id string, at int) {
	rest := slices.DeleteFunc(slices.Clone(a.homePage.shown), func(x string) bool { return x == id })
	all := slices.DeleteFunc(a.homeLayout().Visible(), func(x string) bool { return x == id })
	to := len(all)
	if at < len(rest) {
		to = slices.Index(all, rest[max(at, 0)])
	} else if len(rest) > 0 {
		to = slices.Index(all, rest[len(rest)-1]) + 1
	}
	a.setHomeLayout(home.MoveTo(a.cfg.Home, a.homeDefaults(), id, to))
}

// homeShelfWorks returns the works of a shelf that Home may show, those with unread
// chapters first and then by the latest chapter.
func (a *app) homeShelfWorks(b bookshelf) (works []*manga, unread int) {
	if a.homeHidePending() {
		return nil, 0
	}
	works = slices.DeleteFunc(slices.Clone(a.shelfCards(b.key)), a.homeHidden)
	slices.SortStableFunc(works, func(x, y *manga) int {
		return cmp.Or(cmp.Compare(boolF(y.unread > 0), boolF(x.unread > 0)), cmp.Compare(y.fetched, x.fetched))
	})
	for _, m := range works {
		if m.unread > 0 {
			unread++
		}
	}
	return works, unread
}

func shelfWorksMeta(m locales.Messages, works, unread int) string {
	if unread == 0 {
		return m.HomeWorks(works)
	}
	return joinDot(m.HomeWorks(works), m.HomeWorksUnread(unread))
}

func (a *app) shelfBlock(p *homePage, b bookshelf, w float32) (homeBlock, bool) {
	works, unread := a.homeShelfWorks(b)
	if len(works) == 0 {
		return homeBlock{}, false
	}
	msgs := a.messages()
	n := homeTileCount(w)
	tiles := make([]homeTile, 0, n)
	for _, m := range works[:min(n, len(works))] {
		sub := ""
		switch {
		case m.unread > 0:
			sub = msgs.HomeUnreadShort(m.unread)
		case m.total > 0:
			sub = msgs.HomeFinishedReading()
		}
		tiles = append(tiles, homeTile{m: m, sub: sub})
	}
	label := msgs.HomeShelfAll(b.label(msgs))
	return homeBlock{
		meta:   shelfWorksMeta(msgs, len(works), unread),
		action: func() { homeAllButton("shelfAll", label, func() { a.openShelf(b.key) }) },
		body:   func() { a.homeTileRow(p, a.homeShelfID(b.key), tiles, n, w, 0) },
		sig:    homeTilesSig(tiles, n, label),
	}, true
}

// openShelf shows a shelf in the library.
func (a *app) openShelf(key shelfKey) {
	// Close the retained detail view so it cannot cover the library after switching sections.
	a.section, a.detail, a.picking, a.shelf.key = sectionLib, nil, false, key
	a.shelfList.ScrollTo(0, style.Start)
}

// homeAdd is a row of the panel that adds widgets.
type homeAdd struct {
	id, title, hint string
	shelf           bool
}

func (a *app) homeAdds() []homeAdd {
	msgs := a.messages()
	// Share grouped sources across shelf counts. Only the actual Home
	// cards need to sort the works for display.
	var books []*manga
	counts := func(key shelfKey) (works, unread int) {
		if a.homeHidePending() {
			return 0, 0
		}
		if books == nil {
			books = a.libraryShelfManga()
		}
		for _, m := range a.shelfCardsOf(books, key) {
			if a.homeHidden(m) {
				continue
			}
			works++
			if m.unread > 0 {
				unread++
			}
		}
		// favoriteItems can recount shared cards in personal group order.
		// Restore library order for ties before counting another shelf.
		if key.kind == shelfFavorite && len(a.marks.personal.groups) > 0 {
			books = nil
		}
		return works, unread
	}
	var out []homeAdd
	for _, id := range a.homeLayout().Hidden {
		m, ok := a.homeModule(id)
		if !ok {
			continue
		}
		x := homeAdd{id: id, title: m.name(msgs), hint: m.emptyHint(msgs)}
		if b, ok := a.homeShelf(id); ok && id != homeLaterID {
			x.shelf = true
			if works, unread := counts(b.key); works > 0 {
				x.hint = shelfWorksMeta(msgs, works, unread)
			}
		}
		out = append(out, x)
	}
	// Built-in widgets come first, whenever each was removed.
	slices.SortStableFunc(out, func(x, y homeAdd) int { return cmp.Compare(boolF(x.shelf), boolF(y.shelf)) })
	return out
}

// weekShelves returns the shelves whose updates the week view can set apart.
func (a *app) weekShelves() []bookshelf {
	return slices.DeleteFunc(a.homeShelves(), func(b bookshelf) bool { return b.key.kind == shelfDiscarded })
}

// weekShelf returns the shelf whose updates the week view sets apart: the one
// picked for this account, or Favorites.
func (a *app) weekShelf() (bookshelf, bool) {
	list := a.weekShelves()
	want := a.cfg.WeekShelf[a.homeShelfScope()]
	for _, name := range []string{want, shelfKey{kind: shelfFavorite}.String()} {
		if i := slices.IndexFunc(list, func(b bookshelf) bool { return b.key.String() == name }); i >= 0 {
			return list[i], true
		}
	}
	// Favorites shows from its snapshot before the shelves load.
	return bookshelf{key: shelfKey{kind: shelfFavorite}, icon: "heart"}, !a.shelfDefs.loaded
}

// weekShelfOpen reports whether there is another shelf to pick. One is enough
// when none is set apart, as after deleting Favorites.
func (a *app) weekShelfOpen() bool {
	now, ok := a.weekShelf()
	return slices.ContainsFunc(a.weekShelves(), func(b bookshelf) bool { return !ok || b.key != now.key })
}

func (a *app) openWeekShelf() {
	if b, ok := a.weekShelf(); ok {
		a.openShelf(b.key)
	}
}

func (a *app) setWeekShelf(key shelfKey) {
	if a.cfg.WeekShelf == nil {
		a.cfg.WeekShelf = map[string]string{}
	}
	a.cfg.WeekShelf[a.homeShelfScope()] = key.String()
	a.saveConfig()
	touch()
}

// weekPicked returns what tells whether an update belongs to the picked shelf.
func (a *app) weekPicked() func(id int) bool {
	b, ok := a.weekShelf()
	switch {
	case !ok:
		return func(int) bool { return false }
	case b.key.kind == shelfFavorite:
		fav := a.markTimes(marks.Favorite)
		return func(id int) bool { _, ok := fav[id]; return ok }
	}
	return func(id int) bool { return a.onShelf(b, id) == shelves.MatchYes }
}

// weekShelfNamed returns the picked shelf unless its lane goes by the usual
// copy for Favorites.
func (a *app) weekShelfNamed(lane string) (bookshelf, bool) {
	b, ok := a.weekShelf()
	return b, ok && lane == home.LaneFavorite && (b.key.kind != shelfFavorite || b.name != "")
}

func (a *app) weekLaneShort(m locales.Messages, lane string) string {
	if b, ok := a.weekShelfNamed(lane); ok {
		return b.label(m)
	}
	return homeWeekFilterShort(m, lane)
}

func (a *app) weekLaneFull(m locales.Messages, lane string) string {
	if b, ok := a.weekShelfNamed(lane); ok {
		return b.label(m)
	}
	return homeWeekFilterFull(m, lane)
}

func (a *app) weekLaneAction(m locales.Messages, lane string) string {
	if b, ok := a.weekShelfNamed(lane); ok {
		return m.HomeGoShelf(b.label(m))
	}
	return homeLaneAction(m, lane)
}

func (a *app) weekLaneEmpty(m locales.Messages, lane string) string {
	if b, ok := a.weekShelfNamed(lane); ok {
		return m.HomeWeekFilterEmptyShelf(b.label(m))
	}
	return homeWeekEmptyFilter(m, lane)
}

func (a *app) weekShelfPickerName(m locales.Messages) string {
	if _, ok := a.weekShelf(); ok {
		return a.weekLaneShort(m, home.LaneFavorite)
	}
	return m.ShelfTabs()
}

// weekShelfPicker is the arrow next to the shelf's filter. A shelf without
// updates this week has no filter, so the picker then names it when space allows.
func (a *app) weekShelfPicker(h float32, named bool, nameMaxW float32, compactGap bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	hov := ui.NewSignal(false)
	var hovBool bool
	open := live(func() bool {
		cm := a.menus["weekShelf"]
		return cm != nil && cm.open
	})
	showName := named && nameMaxW > 0
	aria := live(func() string { return m.SettingsPickerAria(m.HomeWeekPickShelf(), a.weekShelfPickerName(m)) })
	btn := ui.ButtonBase().Key("weekShelf").Label(aria).Tooltip(aria).Style(
		style.MinWidth(24), style.Height(h), style.Radius(h/2), style.Gap(4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
		style.Hover(style.Background(weekHover)),
	)
	btn.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	if showName {
		padL, padR := weekPickerPad(compactGap)
		btn.Style(style.Padding(0, padR, 0, padL))
	}
	name := func() {
		if !showName {
			return
		}
		ui.Text(a.weekShelfPickerName(m)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MaxWidth(nameMaxW))
	}
	btn.Children(func() {
		name()
		animIcon(iconChevronDown, 12, iconAnimOpts{Hovered: hov.Get, Active: open, Color: style.Palette.TextMuted})
	})
	glyph := func() {
		ui.Row().Style(style.Width(glyphWidth(btn)), style.Height(h), style.Gap(4), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			name()
			ui.Icon(iconChevronDown).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted))
		})
	}
	a.choiceMenuLive("weekShelf", btn, style.AnchorTopEnd, m.HomeWeekPickShelf(), popSource{hovered: &hovBool, glyph: glyph}, func() []menuChoice {
		now, picked := a.weekShelf()
		var out []menuChoice
		for _, b := range a.weekShelves() {
			out = append(out, menuChoice{label: b.label(m), icon: shelfSVG(b.icon, false), checkable: true, on: picked && b.key == now.key, do: func() { a.setWeekShelf(b.key) }})
		}
		return out
	})
}
