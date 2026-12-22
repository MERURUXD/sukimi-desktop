package app

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// Shelves with this option say which works the user wants to hear of: in
// notifications limited to them, in the notice after an absence and in the
// Updates widget. Servers without shelves have only Favorites.
func (a *app) remindShelves() []bookshelf {
	return slices.DeleteFunc(a.bookshelves(), func(b bookshelf) bool {
		return b.key.kind == shelfDiscarded || !b.policy[backend.ShelfPolicyUpdateNotification]
	})
}

// remindUnread reports whether the works of b are not known for certain. A
// saved snapshot does not count, as notifications cannot be taken back.
func (a *app) remindUnread(b bookshelf) bool {
	switch b.key.kind {
	case shelfFavorite, shelfLater:
		return !a.marksReady(b.key.kind.markFeature())
	case shelfSmart:
		return a.shelfUnread(b) || a.smartShelves.stale
	}
	return a.shelfUnread(b)
}

// remindListed reports whether it is known which shelves there are. One not
// listed yet may ask to be reminded of, too.
func (a *app) remindListed() bool {
	s := a.smartShelves
	return a.shelfDefs.loaded && s != nil && s.state != smartShelvesUnloaded && s.state != smartShelvesLoading
}

func (a *app) remindKnown() bool {
	return a.remindListed() && !slices.ContainsFunc(a.remindShelves(), a.remindUnread)
}

// remindLoading reports whether shelves or what is on them are on their way.
// Each of those answers ends in remindersChanged.
func (a *app) remindLoading() bool {
	if s := a.smartShelves; a.busy || s != nil && (s.saving || s.state == smartShelvesLoading) {
		return true
	}
	return slices.ContainsFunc(a.remindShelves(), func(b bookshelf) bool {
		switch b.key.kind {
		case shelfFavorite:
			return a.marksLoading(marks.Favorite)
		case shelfLater: // The works outside the library come after the marks.
			return a.marksLoading(marks.Later) || a.laterList.busy
		}
		return false
	})
}

// remindRows keeps the updates of works on those shelves. Shelves that could
// not be read add nothing, since a notification must not name the wrong work.
func (a *app) remindRows(rows []update) []update {
	list := slices.DeleteFunc(a.remindShelves(), a.remindUnread)
	var out []update
	for _, r := range rows {
		if a.onAnyShelf(list, r.manga) {
			out = append(out, r)
		}
	}
	return out
}

// remindWorks returns the works on those shelves, each once.
func (a *app) remindWorks() []*manga {
	var out []*manga
	seen := map[workMarkRef]bool{}
	for _, b := range a.remindShelves() {
		for _, m := range a.shelfCards(b.key) {
			if ref := a.homeWorkRef(m.id); !seen[ref] {
				seen[ref] = true
				out = append(out, m)
			}
		}
	}
	return out
}

// remindersChanged runs once the shelves have been read or cannot be.
func (a *app) remindersChanged() {
	a.checkAway()
	a.flushNotices()
}

// onlyFavorites reports whether list is just the Favorites of a server without
// manual shelves, which keep their usual copy.
func onlyFavorites(list []bookshelf) bool {
	return len(list) == 1 && list[0].key.kind == shelfFavorite && list[0].name == ""
}

// remindName names what the widget sets apart. Favorites alone goes by the
// widget's own copy.
func (a *app) remindName(m locales.Messages) string {
	list := a.remindShelves()
	switch {
	case onlyFavorites(list):
		return ""
	case len(list) == 1:
		return list[0].label(m)
	}
	return m.ShelfRemindGroup()
}

// awayTexts returns the notice after an absence and its label.
func (a *app) awayTexts(m locales.Messages) (text, open string) {
	n := a.awayState.shown
	if onlyFavorites(a.remindShelves()) {
		return m.LibraryFavoriteUpdates(n), m.LibraryFavoriteUpdatesOpen(n)
	}
	return m.LibraryShelfUpdates(n), m.LibraryShelfUpdatesOpen(n)
}

// openAway shows the shelf the notice counts, or all updates if there are several.
func (a *app) openAway() {
	a.awayState.shown = 0
	if a.reader != nil {
		return
	}
	if list := a.remindShelves(); len(list) == 1 {
		a.openShelf(list[0].key)
		return
	}
	a.detail = nil
	a.goTo(sectionUpdate)
}

func (a *app) awayIcon() *ui.SVG {
	if list := a.remindShelves(); len(list) == 1 {
		return shelfSVG(list[0].icon, false)
	}
	return iconUpdates
}
