package app

import (
	"slices"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// allShelves selects the whole library in the library view.
var allShelves = shelfKey{}

// shelfRev changes whenever the works on a shelf, or their order, may have.
type shelfRev struct {
	library, marks int
	writes, smart  uint64
}

func (a *app) shelfRev() shelfRev {
	r := shelfRev{library: a.libraryRev, marks: a.marks.rev, writes: a.shelfWrites.rev}
	if a.smartShelves != nil {
		r.smart = a.smartShelves.rev
	}
	return r
}

// viewShelves returns the shelves the library view can show. A saved library
// snapshot has no shelf definitions, so until the server answers its categories
// stand in for them.
func (a *app) viewShelves() []bookshelf {
	if a.shelfDefs.loaded {
		return a.bookshelves()
	}
	return a.legacyBookshelves()
}

// defaultShelf is the view of works without a category.
func (a *app) defaultShelf() shelfKey { return shelfKey{shelfCategory, int64(a.defaultCategory())} }

// shelfAsked returns what the user last asked for while that is still being saved.
func (a *app) shelfAsked(b bookshelf, id int) (on, asked bool) {
	if len(a.shelfWrites.entries) == 0 {
		return false, false
	}
	w := a.shelfWrites.entries[shelfWriteKey{b.key, a.shelfRef(b, id)}]
	return w != nil && w.want, w != nil
}

// cardOnShelf is onShelf for a card or source in the library view, which on
// older servers can stand for a source that is not in the library itself.
func (a *app) cardOnShelf(b bookshelf, m *manga) bool {
	if on, asked := a.shelfAsked(b, m.id); asked {
		return on
	}
	switch b.key.kind {
	case shelfCategory:
		return slices.Contains(m.categories, int(b.key.id))
	case shelfDiscarded:
		return m.shelved
	}
	return a.shelfConfirmed(b, m.id) == shelves.MatchYes
}

// shelfCards returns the works on a shelf, in no particular order.
func (a *app) shelfCards(key shelfKey) []*manga {
	return a.shelfCardsOf(a.libraryShelfManga(), key)
}

// shelfCardsOf is shelfCards over books already taken from libraryShelfManga,
// for callers that go through several shelves: grouping a large library costs
// more than sorting it onto a shelf.
func (a *app) shelfCardsOf(books []*manga, key shelfKey) []*manga {
	b := bookshelf{key: key}
	switch {
	case key == allShelves:
		return books
	case key == a.defaultShelf():
		def := int(key.id)
		if len(a.shelfWrites.entries) == 0 {
			return keepManga(books, func(m *manga) bool { return m.inCategory(def, def) })
		}
		// A work leaves the default category with its first category and returns
		// after its last. Presets do not count, as in a loaded library.
		filing := slices.DeleteFunc(a.viewShelves(), func(b bookshelf) bool { return b.key.kind != shelfCategory })
		return keepManga(books, func(m *manga) bool {
			asked := false
			for _, b := range filing {
				if on, ok := a.shelfAsked(b, m.id); ok && on {
					return false
				} else if ok {
					asked = true
				}
			}
			if !asked {
				return m.inCategory(def, def)
			}
			return !slices.ContainsFunc(filing, func(b bookshelf) bool { return a.cardOnShelf(b, m) })
		})
	case key.kind == shelfFavorite, key.kind == shelfLater:
		// These lists also know works outside the library, but take a moment to
		// learn of one that was just put on the shelf.
		list := a.favoriteItems()
		if key.kind == shelfLater {
			list = a.laterItems()
		}
		cards := make(map[int]*manga, len(books))
		for _, m := range books {
			cards[m.id] = m
		}
		var out []*manga
		listed := make(map[int]bool, len(list))
		for _, m := range list {
			if on, asked := a.shelfAsked(b, m.id); asked && !on {
				continue
			}
			if card := cards[m.id]; card != nil {
				m = card
			} else {
				a.projectDownloads(m, a.downloadAlignmentMembers(m.id))
			}
			listed[m.id] = true
			out = append(out, m)
		}
		for _, m := range books {
			if !listed[m.id] && a.cardOnShelf(b, m) {
				out = append(out, m)
			}
		}
		return out
	}
	return keepManga(books, func(m *manga) bool { return a.cardOnShelf(b, m) })
}

func keepManga(list []*manga, keep func(*manga) bool) []*manga {
	var out []*manga
	for _, m := range list {
		if keep(m) {
			out = append(out, m)
		}
	}
	return out
}

// pinFirst moves the works on pinned shelves to the front, keeping the order otherwise.
func (a *app) pinFirst(list []*manga) []*manga {
	pins := slices.DeleteFunc(a.viewShelves(), func(b bookshelf) bool {
		return !b.policy[backend.ShelfPolicyPinFirst] || b.key.kind == shelfFavorite && !a.cfg.favoriteFirst()
	})
	if len(pins) == 0 {
		return list
	}
	var top, rest []*manga
	for _, m := range list {
		if slices.ContainsFunc(pins, func(b bookshelf) bool { return a.cardOnShelf(b, m) }) {
			top = append(top, m)
		} else {
			rest = append(rest, m)
		}
	}
	return append(top, rest...)
}

// tab is a shelf the user can switch the library to.
type tab struct {
	shelf   bookshelf // The zero shelf stands for the whole library.
	def     bool      // Works without a category.
	count   int
	partial bool // Device-dependent membership could not be verified.
}

// name is the shelf's name, and the library's for the whole of it.
func (t tab) name(m locales.Messages) string {
	switch {
	case t.def:
		return m.LibraryDefaultCategory()
	case t.shelf.key == allShelves:
		return m.LibraryTitle()
	}
	return t.shelf.label(m)
}

func (t tab) icon() string {
	if t.shelf.icon == "" {
		return shelfIcon("")
	}
	return t.shelf.icon
}

func (a *app) shelfDownloadProblem(key shelfKey) error {
	if s := a.smartShelves; key.kind == shelfSmart && s != nil {
		if s.deviceUnavailable(key.id) {
			return s.deviceErr
		}
		if len(s.volumeUnknown[key.id]) > 0 {
			return catalogError(locales.Messages.ShelfDownloadsUnverified)
		}
	}
	return nil
}

// label is the shelf's name with its count.
func (t tab) label(m locales.Messages) string {
	if t.partial {
		return joinNonEmpty(" · ", t.name(m), m.ShelfConfirmedCount(t.count))
	}
	switch {
	case t.def:
		return m.LibraryCategoryTab(t.count, m.LibraryDefaultCategory())
	case t.shelf.key == allShelves:
		return m.LibraryAllTab(t.count)
	case t.shelf.name == "" && t.shelf.key.kind == shelfFavorite:
		return m.LibraryFavoriteTab(t.count)
	case t.shelf.name == "" && t.shelf.key.kind == shelfLater:
		return m.LibraryLaterTab(t.count)
	}
	return m.LibraryCategoryTab(t.count, t.shelf.label(m))
}

// tabs lists the shelves that hold something, and the selected one even when it
// has just run empty, so that taking the last work off does not change the view.
func (a *app) tabs() []tab {
	books := a.libraryShelfManga()
	out := []tab{{count: len(books)}}
	def, filed, hides := a.defaultShelf(), false, a.hidesNSFW()
	for _, b := range a.viewShelves() {
		n := len(a.shelfCardsOf(books, b.key))
		partial := a.shelfDownloadProblem(b.key) != nil
		if (n == 0 && !partial || b.system && hides) && a.shelf.key != b.key {
			continue
		}
		filed = filed || b.key.kind == shelfCategory
		out = append(out, tab{shelf: b, count: n, partial: partial})
	}
	// Without other categories this would repeat the first tab.
	filed = filed && slices.ContainsFunc(a.categories, func(c category) bool { return c.isDefault })
	// Do not reuse books: listing favorites may have recounted grouped cards,
	// and grouping the library once more restores its own counts.
	if n := len(a.shelfCards(def)); filed && n > 0 || a.shelf.key == def {
		out = slices.Insert(out, 1, tab{shelf: bookshelf{key: def}, def: true, count: n})
	}
	if len(out) == 1 {
		return nil
	}
	return out
}

// hidesNSFW reports whether the NSFW shelf stays out of the lists of shelves.
func (a *app) hidesNSFW() bool { return a.nsfwHides() && !a.nsfwRevealed }

// validateShelfKey returns to the whole library when the selected shelf is gone.
func (a *app) validateShelfKey() {
	key := a.shelf.key
	gone := false
	switch key.kind {
	case shelfCategory:
		gone = !slices.ContainsFunc(a.categories, func(c category) bool { return int64(c.id) == key.id })
	case shelfSmart:
		s := a.smartShelves
		_, known := a.smartShelfMembership(key.id)
		gone = !known && (s == nil || s.state != smartShelvesLoading)
	case shelfFavorite, shelfLater, shelfDiscarded:
		_, known := a.bookshelf(key)
		gone = a.shelfDefs.loaded && !known
	}
	if gone {
		a.shelf.key = allShelves
	}
}

// shelfCache reuses results across frames. Bump libraryRev when changing manga data that affects them.
type shelfCache struct {
	rev     shelfRev
	shelf   shelf
	picking bool
	held    bool
	visible []*manga
}

// tabCache keeps the shelves for the sidebar, which shows them on every page.
type tabCache struct {
	rev     shelfRev
	sel     shelfKey
	picking bool // Selecting can take grouped works apart (libraryShelfManga).
	hides   bool // The NSFW shelf is hidden.
	list    []tab
}

// shelfTabs lists the shelves to switch between, the whole library first, or nothing without any.
func (a *app) shelfTabs() []tab {
	now := tabCache{rev: a.shelfRev(), sel: a.shelf.key, picking: a.picking, hides: a.hidesNSFW()}
	if old := a.tabCache; now.rev.library != 0 && old.rev == now.rev && old.sel == now.sel && old.picking == now.picking && old.hides == now.hides {
		return old.list
	}
	a.validateShelfKey()
	now.sel, now.list = a.shelf.key, a.tabs()
	a.tabCache = now
	return now.list
}

func (a *app) refreshShelf() {
	rev, held, old := a.shelfRev(), a.shelfHeld(), a.cache
	if rev.library != 0 && old.rev == rev && old.shelf == a.shelf && old.picking == a.picking && old.held == held {
		return
	}
	a.validateShelfKey()
	sameShelf := old.rev.library != 0 && old.shelf.key == a.shelf.key && old.picking == a.picking
	next := shelfCache{rev: rev, shelf: a.shelf, picking: a.picking, held: held}
	if sameShelf && held && old.shelf == a.shelf {
		next.visible = a.heldCovers(old.visible)
	} else {
		next.visible = a.shelfVisible()
	}
	a.moveCovers(old.visible, next.visible, sameShelf)
	a.cache, a.visible = next, next.visible
}

func (a *app) shelfVisible() []*manga {
	var added func(*manga) int64
	if a.shelf.key.kind == shelfLater {
		times := a.markTimes(shelfLater.markFeature())
		added = func(m *manga) int64 { return times[m.id] }
	}
	visible := a.shelf.applyBy(a.shelfPool(), added)
	if f := a.shelf.filter; f.nsfw != triAny {
		visible = slices.DeleteFunc(visible, func(m *manga) bool { return !f.passNSFW(a, m) })
	}
	return a.pinFirst(visible)
}

func (a *app) shelfPool() []*manga { return a.shelfCards(a.shelf.key) }

// shelfHeld reports whether covers keep their places: while a menu that acts on
// them is open, moving them would take away what the user is pointing at.
func (a *app) shelfHeld() bool {
	if a.menu != nil {
		return true
	}
	m := a.menus["pick-shelves"]
	return m != nil && m.open
}

// heldCovers returns the covers of list with their current data, without those
// that left the library.
func (a *app) heldCovers(list []*manga) []*manga {
	now := map[int]*manga{}
	for _, m := range a.libraryShelfManga() {
		now[m.id] = m
	}
	var out []*manga
	for _, m := range list {
		if cur := now[m.id]; cur != nil {
			out = append(out, cur)
		} else if !a.removedLibrary[m.id] {
			out = append(out, m)
		}
	}
	return out
}

// Match covers across changes to the current shelf, including sort and filter.
const (
	coverComeFor = 300 * time.Millisecond // How long a tile made for a new cover may still fade in.
	coverGoFor   = 180 * time.Millisecond
	coverSmall   = 0.92
)

var coverMoveSpring = ui.SpringOptions{Duration: 380 * time.Millisecond, Bounce: 0.08}

// coverMoves drives the motion of the library's covers.
type coverMoves struct {
	gen    int // Tiles made in the same generation slide from their former place.
	came   map[int]bool
	cameAt time.Time
	tiles  map[int]ui.Element // The covers on screen.
	gone   []*goneCover
	room   float32 // The width of the grid.
	cols   int
	dealt  bool // The last motion is from another number of columns, not another list of covers.
}

// goneCover fades out where it was, over the covers closing the gap.
type goneCover struct {
	m    *manga
	rect ui.Rect
}

type tileMark struct{ id, gen int }

func (a *app) moveCovers(from, to []*manga, same bool) {
	v := &a.coverMoves
	v.came, v.dealt = nil, false
	if !same || a.reduceMotion || a.section != sectionLib || a.shownDetail() != nil {
		v.gone = nil
		v.gen++
		return
	}
	was, is := coverIDs(from), coverIDs(to)
	for id := range is {
		if !was[id] {
			if v.came == nil {
				tick()
				v.came, v.cameAt = map[int]bool{}, a.now
			}
			v.came[id] = true
		}
	}
	// A quick reversal must not leave a second copy over the returning tile.
	v.gone = slices.DeleteFunc(v.gone, func(g *goneCover) bool { return is[g.m.id] })
	for _, m := range from {
		// A cover still flying back fades where it is instead.
		if f := a.flight; f != nil && !f.toDetail && f.slot == "" && f.m.id == m.id {
			continue
		}
		if cover, ok := v.tiles[m.id]; ok && !is[m.id] {
			v.gone = append(v.gone, &goneCover{m, cover.Bounds()})
		}
	}
}

func coverIDs(list []*manga) map[int]bool {
	out := make(map[int]bool, len(list))
	for _, m := range list {
		out[m.id] = true
	}
	return out
}

// resizeCovers is called with the width of the grid and its number of columns. Covers dealt out over other columns glide
// there, and those that get room fade in. A list just made, without a width before, shows its covers at once.
func (a *app) resizeCovers(room float32, cols int) {
	v := &a.coverMoves
	if v.room == room && v.cols == cols {
		return
	}
	fresh, dealt := v.room <= 0, v.cols != cols
	v.room, v.cols = room, cols
	v.gone, v.came = nil, nil
	switch {
	case !dealt:
		// The tiles stay and only change their size. A new generation would reach them late, and part them from those of
		// the next change.
	case fresh || a.reduceMotion:
		v.gen++
	default:
		v.dealt = true
		tick() // app.now rests while a window is only resized or scrolled.
		v.came, v.cameAt = map[int]bool{}, a.now
		for _, m := range a.visible {
			if _, ok := v.tiles[m.id]; !ok {
				v.came[m.id] = true
			}
		}
	}
}

// slideCover gives the tile of m its motion. cover is noted so it can fade out in place.
func (a *app) slideCover(tile, cover ui.Element, m *manga) {
	v := &a.coverMoves
	if v.tiles == nil {
		v.tiles = map[int]ui.Element{}
	}
	v.tiles[m.id] = cover
	ui.OnCleanup(func() {
		if v.tiles[m.id] == cover {
			delete(v.tiles, m.id)
		}
	})
	comes := v.came[m.id]
	if comes {
		tick() // Or covers scrolled to long after a resize would fade in too.
		comes = a.now.Sub(v.cameAt) < coverComeFor
	}
	if comes {
		tile.Style(style.Enter(style.Opacity(0), style.Scale(coverSmall)))
	}
	motion := a.dealMotion()
	if !v.dealt && !a.sideMoving() {
		motion = ui.Animation{Spring: coverMoveSpring}
	}
	// MyGo keeps the pointer in the style. Replace it only for a new match,
	// leaving the previous frame's identity intact.
	var transition *ui.Transition
	tile.Style(style.Dynamic(func() style.Attr {
		contentEpoch.Get()
		mark := tileMark{m.id, v.gen}
		if transition == nil || transition.Match != mark {
			transition = &ui.Transition{Match: mark, Opacity: comes, Pose: comes, Animation: motion}
		}
		return ui.Animate(transition)
	}))
}

// goneCovers draws the covers that are leaving.
func (a *app) goneCovers() {
	ui.For(live(func() []*goneCover { return slices.Clone(a.coverMoves.gone) }), func(g *goneCover) *goneCover { return g }, func(g *goneCover) {
		left := ui.NewAnimated(1, ui.Animation{Duration: coverGoFor, Ease: kitEaseOut})
		left.Set(0)
		cover := ui.Box().IgnoreInput(true).AccessHidden(true).Style(
			style.Position(style.Absolute), style.Left(g.rect.X), style.Top(g.rect.Y), style.Width(g.rect.W), style.Height(g.rect.H),
			style.Radius(coverR), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
			style.Opacity(left.Get), style.Scale(func() float32 { return coverSmall + (1-coverSmall)*left.Get() }),
		)
		cover.Children(func() { a.coverArtLive(cover, g.m, func() bool { return false }, "") })
		ui.Watch(func() bool { return left.Get() <= 0 }, func(done, _ bool) {
			if done {
				a.coverMoves.gone = slices.DeleteFunc(a.coverMoves.gone, func(x *goneCover) bool { return x == g })
				touch()
			}
		})
	})
}
