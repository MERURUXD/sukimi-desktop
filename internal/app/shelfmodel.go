package app

import (
	"cmp"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// shelfKind says where a shelf's membership is stored.
type shelfKind uint8

const (
	shelfCategory  shelfKind = iota + 1 // An ordinary category.
	shelfFavorite                       // The favorite marks.
	shelfLater                          // The read-later marks.
	shelfDiscarded                      // The categories tagged with marks.ShelfKey.
	shelfSmart                          // A smart shelf's rules and manual overrides.
)

// shelfKey identifies a shelf for the session. Presets have no ID: restoring a
// deleted preset gives it a new category but not a new identity.
type shelfKey struct {
	kind shelfKind
	id   int64
}

// bookshelf is one entry of the unified shelf list. Servers with shelf support
// provide the definitions; for others the old states are presented as shelves.
type bookshelf struct {
	key        shelfKey
	name       string // Empty for the presets of servers without shelf support; use label.
	icon       string // A lineicon name, resolved by shelfIcon.
	policy     map[string]bool
	categories []int // Storage of category and discarded shelves. New members go into the first.
	revision   int64
	outside    bool // The shelf may hold manga outside the library.
	system     bool // Only name, icon, position and policy can be edited.
}

func (b bookshelf) label(m locales.Messages) string {
	switch {
	case b.name != "":
		return b.name
	case b.key.kind == shelfFavorite:
		return m.LibraryFavorite()
	case b.key.kind == shelfLater:
		return m.LibraryReadLater()
	case b.key.kind == shelfDiscarded:
		return m.LibraryShelve()
	}
	return ""
}

// markFeature returns the marks feature behind favorite and read-later shelves.
func (k shelfKind) markFeature() string {
	switch k {
	case shelfFavorite:
		return marks.Favorite
	case shelfLater:
		return marks.Later
	}
	return ""
}

// shelfIconNames lists the icons a shelf can use, in picker order. They do not
// appear anywhere else in the app, so a shelf is never mistaken for an action.
var shelfIconNames = []string{
	"heart", "hourglass", "archive-x", "adult-content", "wand-sparkles", "flame", "calendar-heart",
	"flag", "zap", "trophy", "gem", "crown", "coffee", "rocket", "gift", "target", "feather", "ghost",
	"cat", "music", "cake", "umbrella", "snowflake", "film", "castle", "package", "mountain", "clover",
}

// serverShelfIcons maps the icons Shiki gives its default shelves, which the
// app already uses for actions, to their shelf counterparts.
var serverShelfIcons = map[string]string{
	"star": "heart", "clock-plus": "hourglass", "archive": "archive-x", "eye-off": "adult-content",
}

// shelfIcon resolves a stored icon name to one this version can draw.
func shelfIcon(name string) string {
	if icon, ok := serverShelfIcons[name]; ok {
		return icon
	}
	if lineicon.Get(name) == nil {
		return "library"
	}
	return name
}

// shelfDefs holds the category shelf definitions read with the library, so
// they always match its membership.
type shelfDefs struct {
	loaded bool
	rev    int
	list   []backend.CategoryDetail // Nil on servers without shelf support.
}

func (a *app) acceptShelfDefs(list []backend.CategoryDetail) {
	d := &a.shelfDefs
	d.loaded = true
	d.rev++
	// A failed capability probe falls back to the plain library. Keep the
	// definitions already known rather than renaming every preset meanwhile.
	if list != nil {
		d.list = list
	}
	a.rememberShelves()
}

// bookshelves returns every shelf: manual ones in server order, then smart ones.
// It is empty until the library has loaded, when it is unknown whether the
// server supports shelves. Smart shelves appear once loadSmartShelves has run.
func (a *app) bookshelves() []bookshelf {
	if !a.shelfDefs.loaded {
		return nil
	}
	// Servers gained smart shelves before manual ones, so neither implies the other.
	var out []bookshelf
	if a.shelfDefs.list == nil {
		out = a.legacyBookshelves()
	} else {
		out = categoryBookshelves(a.shelfDefs.list)
	}
	if a.smartShelves == nil {
		return out
	}
	for _, v := range a.smartShelves.views {
		out = append(out, bookshelf{
			key: shelfKey{shelfSmart, v.ID}, name: v.Name, icon: shelfIcon(v.Icon), policy: v.Policy,
			revision: v.Revision, system: v.System != "",
		})
	}
	return out
}

func categoryBookshelves(list []backend.CategoryDetail) []bookshelf {
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b backend.CategoryDetail) int { return cmp.Compare(a.Order, b.Order) })
	// Older clients can leave several tagged categories. They stay one shelf,
	// defined by the preset when it exists.
	discarded := -1
	var tagged []int
	for i, c := range list {
		if c.Preset != backend.PresetDiscarded && !isShelf(c.Category) {
			continue
		}
		if discarded < 0 || c.Preset == backend.PresetDiscarded {
			discarded = i
		}
		tagged = append(tagged, c.ID)
	}
	var out []bookshelf
	for i, c := range list {
		if c.Default || i != discarded && slices.Contains(tagged, c.ID) {
			continue
		}
		b := bookshelf{
			key: shelfKey{shelfCategory, int64(c.ID)}, name: c.Name, icon: shelfIcon(c.Icon), policy: c.Policy,
			categories: []int{c.ID}, revision: c.Revision, outside: c.AllowOutsideLibrary,
		}
		switch {
		case i == discarded:
			b.key = shelfKey{kind: shelfDiscarded}
			for _, id := range tagged {
				if id != c.ID {
					b.categories = append(b.categories, id)
				}
			}
		case c.Preset == backend.PresetFavorite:
			b.key = shelfKey{kind: shelfFavorite}
		case c.Preset == backend.PresetLater:
			b.key = shelfKey{kind: shelfLater}
		}
		out = append(out, b)
	}
	return out
}

// legacyBookshelves maps the states of servers without shelf support. Their
// behavior comes from the preferences that controlled it before shelves.
func (a *app) legacyBookshelves() []bookshelf {
	out := []bookshelf{
		{key: shelfKey{kind: shelfFavorite}, icon: "heart", policy: map[string]bool{
			backend.ShelfPolicyQuickButton:        true,
			backend.ShelfPolicyUpdateNotification: true,
			backend.ShelfPolicyPinFirst:           a.cfg.favoriteFirst(),
		}},
		{key: shelfKey{kind: shelfLater}, icon: "hourglass", outside: true, policy: map[string]bool{
			backend.ShelfPolicyRemoveAfterRead: a.cfg.laterAutoRemove(),
		}},
		{key: shelfKey{kind: shelfDiscarded}, icon: "archive-x"},
	}
	for _, c := range a.categories {
		if !c.isDefault {
			out = append(out, bookshelf{key: shelfKey{shelfCategory, int64(c.id)}, name: c.name, icon: shelfIcon(""), categories: []int{c.id}})
		}
	}
	return out
}

func (a *app) bookshelf(key shelfKey) (bookshelf, bool) {
	list := a.bookshelves()
	i := slices.IndexFunc(list, func(b bookshelf) bool { return b.key == key })
	if i < 0 {
		return bookshelf{}, false
	}
	return list[i], true
}

// needsLibrary reports whether a manga must be in the library to join b.
// Favorites list only library titles, and the server does not report the
// outside members of other categories, so they could not be shown again.
func (b bookshelf) needsLibrary() bool { return b.key.kind != shelfLater }

// inLibraryFor reports whether id, or its work where b covers whole works, is
// in the library.
func (a *app) inLibraryFor(b bookshelf, id int) bool {
	if b.key.kind.markFeature() != "" {
		return a.favoriteInLibrary(id)
	}
	return a.libraryCard(id) != nil
}

// shelfRef identifies what b stores for id. Grouped entries share one state.
func (a *app) shelfRef(b bookshelf, id int) workMarkRef {
	switch b.key.kind {
	case shelfFavorite, shelfLater:
		return a.personalRef(id)
	case shelfSmart:
		if w := a.statsWorkGroup(id); w != nil {
			return workMarkRef{workID: w.ID}
		}
		return workMarkRef{mangaID: id}
	}
	if a.workEditor == nil {
		return workMarkRef{mangaID: id} // Older servers file each source entry on its own.
	}
	if card := a.shelfWorks[id]; card != nil {
		return workMarkRef{workID: card.work.ID}
	}
	return a.personalRef(id)
}

func triOf(on bool) shelves.TriState {
	if on {
		return shelves.MatchYes
	}
	return shelves.MatchNo
}

// shelfConfirmed returns the membership last read from the server.
func (a *app) shelfConfirmed(b bookshelf, id int) shelves.TriState {
	switch b.key.kind {
	case shelfFavorite, shelfLater:
		// Removing a title from the library keeps its favorite mark, but takes it off the shelf.
		if b.needsLibrary() && !a.inLibraryFor(b, id) {
			return shelves.MatchNo
		}
		feature := b.key.kind.markFeature()
		// A work edit makes the marks unready until they reload. The last values stay good enough to show.
		if !a.marksShown(feature) && !a.shelfMarksLoaded(feature) {
			return shelves.MatchUnknown
		}
		_, on := a.markTimes(feature)[id]
		return triOf(on)
	case shelfSmart:
		return a.mangaSmartShelfStatus(b.key.id, id)
	}
	card := a.libraryCard(id)
	switch {
	case card == nil && b.outside:
		return shelves.MatchUnknown
	case card == nil:
		return shelves.MatchNo
	case b.key.kind == shelfDiscarded:
		return triOf(card.shelved)
	}
	return triOf(slices.Contains(card.categories, int(b.key.id)))
}

// onShelf returns the membership to show: what the user last asked for while a
// write is outstanding, and the confirmed state otherwise.
func (a *app) onShelf(b bookshelf, id int) shelves.TriState {
	if on, asked := a.shelfAsked(b, id); asked {
		return triOf(on)
	}
	return a.shelfConfirmed(b, id)
}

// shelvesOf returns the shelves that hold id.
func (a *app) shelvesOf(id int) []bookshelf {
	return slices.DeleteFunc(a.bookshelves(), func(b bookshelf) bool { return a.onShelf(b, id) != shelves.MatchYes })
}
