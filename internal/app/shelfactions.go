package app

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

const (
	maxQuickShelves  = 3
	maxRecentShelves = 3
)

// shelfRecents remembers the shelves an account used last, newest first. IDs
// mean nothing on another account, so a different one starts over.
type shelfRecents struct {
	Account backend.Account `json:"account"`
	Shelves []string        `json:"shelves"`
}

// String is the form saved in the config.
func (k shelfKey) String() string {
	switch k.kind {
	case shelfFavorite:
		return "favorite"
	case shelfLater:
		return "later"
	case shelfDiscarded:
		return "discarded"
	case shelfSmart:
		return fmt.Sprintf("smart:%d", k.id)
	}
	return fmt.Sprintf("category:%d", k.id)
}

// parseShelfKeys reads what String wrote, leaving out what it does not know.
func parseShelfKeys(names []string) (out []shelfKey) {
	for _, name := range names {
		kind, id, _ := strings.Cut(name, ":")
		n, err := strconv.ParseInt(id, 10, 64)
		switch {
		case name == "favorite":
			out = append(out, shelfKey{kind: shelfFavorite})
		case name == "later":
			out = append(out, shelfKey{kind: shelfLater})
		case name == "discarded":
			out = append(out, shelfKey{kind: shelfDiscarded})
		case kind == "smart" && err == nil:
			out = append(out, shelfKey{shelfSmart, n})
		case kind == "category" && err == nil:
			out = append(out, shelfKey{shelfCategory, n})
		}
	}
	return out
}

func (a *app) recentShelves() []shelfKey {
	r := a.cfg.ShelfRecents
	if r == nil || r.Account != a.cfg.lastAccount() {
		return nil
	}
	var out []shelfKey
	for _, b := range a.bookshelves() {
		if slices.Contains(r.Shelves, b.key.String()) {
			out = append(out, b.key)
		}
	}
	slices.SortFunc(out, func(x, y shelfKey) int {
		return slices.Index(r.Shelves, x.String()) - slices.Index(r.Shelves, y.String())
	})
	return out
}

func (a *app) useShelf(key shelfKey) {
	names := []string{key.String()}
	for _, k := range a.recentShelves() {
		if k != key && len(names) < maxRecentShelves {
			names = append(names, k.String())
		}
	}
	next := &shelfRecents{a.cfg.lastAccount(), names}
	if r := a.cfg.ShelfRecents; r != nil && r.Account == next.Account && slices.Equal(r.Shelves, next.Shelves) {
		return
	}
	a.cfg.ShelfRecents = next
	a.saveConfig()
}

// shelfTargets is what a shelf menu acts on.
type shelfTargets struct {
	ids []int
	// marksOnly leaves out shelves stored as categories. Older servers file each
	// source on its own, so changing one would look like changing the whole work.
	marksOnly bool
}

// cardShelfTargets returns the targets of a library card, which stands for all its sources.
func (a *app) cardShelfTargets(m *manga) shelfTargets {
	return shelfTargets{ids: []int{m.id}, marksOnly: m.work.multi() && a.workEditor == nil}
}

// offersNewShelf reports whether t can go on a shelf yet to be created.
func (a *app) offersNewShelf(t shelfTargets) bool {
	return a.offersShelf(bookshelf{key: shelfKey{kind: shelfCategory}, categories: []int{0}}, t)
}

// offersShelf reports whether t can go on b.
func (a *app) offersShelf(b bookshelf, t shelfTargets) bool {
	if t.marksOnly && b.key.kind != shelfFavorite && b.key.kind != shelfLater && b.key.kind != shelfSmart {
		return false
	}
	if !b.needsLibrary() || !a.shelfTargetsOutside(b, t) {
		return true
	}
	return b.key.kind != shelfSmart && len(b.categories) > 0 && a.workEditor != nil
}

func (a *app) shelfTargetsOutside(b bookshelf, t shelfTargets) bool {
	return slices.ContainsFunc(t.ids, func(id int) bool { return !a.inLibraryFor(b, id) })
}

func (a *app) offeredShelves(t shelfTargets) []bookshelf {
	return slices.DeleteFunc(a.bookshelves(), func(b bookshelf) bool { return !a.offersShelf(b, t) })
}

// quickShelves returns the shelves with their own button. More than fit stay in the menu.
func (a *app) quickShelves(t shelfTargets) []bookshelf {
	list := slices.DeleteFunc(a.offeredShelves(t), func(b bookshelf) bool { return !b.policy[backend.ShelfPolicyQuickButton] })
	return list[:min(len(list), maxQuickShelves)]
}

// onShelfCount returns how many of the targets are on b.
func (a *app) onShelfCount(b bookshelf, t shelfTargets) int {
	n := 0
	for _, id := range t.ids {
		if a.onShelf(b, id) == shelves.MatchYes {
			n++
		}
	}
	return n
}

func (a *app) allOnShelf(b bookshelf, t shelfTargets) bool {
	return len(t.ids) > 0 && a.onShelfCount(b, t) == len(t.ids)
}

// shelfTap is a user's change to one shelf.
type shelfTap struct {
	key    shelfKey
	name   actionMessage
	ids    []int
	on     bool
	joined []int          // Works the change adds to the library.
	priors map[int]string // The marks it removes, so undoing it keeps their times.
	viewed bool           // The shelf is the library view on screen, so its covers leave without other feedback.
	moves  int            // The migrations already reflected in ids.
}

// followMoves retargets a tap at the entries that replaced its manga since. A
// migration already took the old entry out of the library, so undoing the tap
// leaves the new one there.
func (a *app) followMoves(tap shelfTap) shelfTap {
	all := a.shelfWrites.moves
	if tap.moves >= len(all) {
		return tap
	}
	tap.ids, tap.joined, tap.priors = slices.Clone(tap.ids), slices.Clone(tap.joined), maps.Clone(tap.priors)
	for _, m := range all[tap.moves:] {
		i := slices.Index(tap.ids, m.from)
		if i < 0 {
			continue
		}
		if slices.Contains(tap.ids, m.to) {
			tap.ids = slices.Delete(tap.ids, i, i+1)
		} else {
			tap.ids[i] = m.to
		}
		if v := tap.priors[m.from]; v != "" && tap.priors[m.to] == "" {
			tap.priors[m.to] = v
		}
		tap.joined = slices.DeleteFunc(tap.joined, func(id int) bool { return id == m.from })
	}
	tap.moves = len(all)
	return tap
}

// tapShelf puts the targets on a shelf, or takes them off when all are on it.
// done, when non-nil, receives the completed tap (and whether sayShelfTap
// already queued a toast for it) on success, or the error on failure instead of
// showing a failure notice.
func (a *app) tapShelf(key shelfKey, t shelfTargets, done func(tap shelfTap, said bool, err error)) {
	b, ok := a.bookshelf(key)
	if !ok {
		return
	}
	tap := shelfTap{key: key, name: func(m locales.Messages) string { return b.label(m) }, on: !a.allOnShelf(b, t), viewed: a.viewsShelf(key), priors: map[int]string{}, moves: len(a.shelfWrites.moves)}
	for _, id := range t.ids {
		if (a.onShelf(b, id) == shelves.MatchYes) != tap.on {
			tap.ids = append(tap.ids, id)
			if feature := key.kind.markFeature(); feature != "" && !tap.on {
				tap.priors[id] = a.personalMarkValue(feature, id)
			}
			if tap.on && b.needsLibrary() && !a.inLibraryFor(b, id) {
				tap.joined = append(tap.joined, id)
			}
		}
	}
	a.useShelf(key)
	a.sendShelfTap(tap, func(err error) {
		if err == nil {
			said := a.sayShelfTap(tap)
			if done != nil {
				done(tap, said, nil)
			}
			return
		}
		if done != nil {
			done(tap, false, err)
			return
		}
		a.failShelfTap(tap, err)
	})
}

func (a *app) sendShelfTap(tap shelfTap, done func(error)) {
	if err := a.putBackOnShelf(tap.key, tap.ids, tap.priors, tap.on, len(tap.joined) > 0, done); err != nil {
		done(err)
	}
}

func (a *app) failShelfTap(tap shelfTap, err error) {
	m := a.messages()
	name := tap.name.text(m)
	if tap.on {
		a.fail(m.ShelfPutFailed(name, errorDetail(m, err)))
	} else {
		a.fail(m.ShelfTakeFailed(name, errorDetail(m, err)))
	}
}

// sayShelfTap reports what the menu itself does not show: other effects of the
// change, and covers that leave the view. It reports whether a notice was queued.
func (a *app) sayShelfTap(tap shelfTap) bool {
	tap = a.followMoves(tap)
	m, n := a.messages(), len(tap.ids)
	name := tap.name.text(m)
	var text string
	switch {
	case len(tap.joined) > 0:
		text = m.ShelfJoined(len(tap.joined), name)
	case tap.key.kind == shelfDiscarded && tap.on:
		text = m.ShelfDiscarded(n, name)
	case tap.key.kind == shelfDiscarded:
		text = m.ShelfRestored(n, name)
	case !tap.on && tap.viewed:
		text = m.ShelfTaken(n, name)
	default:
		return false
	}
	a.sayAction(text, m.SettingsUndo(), undoLife, func() { a.undoShelfTap(tap) })
	return true
}

func (a *app) undoShelfTap(tap shelfTap) {
	tap = a.followMoves(tap)
	back := tap
	back.on, back.joined = !tap.on, nil
	a.sendShelfTap(back, func(err error) {
		if err != nil {
			a.failShelfTap(back, err)
		}
	})
	if len(tap.joined) > 0 {
		a.leaveLibrary(tap.joined)
	}
}

// leaveLibrary takes works back out of the library once their shelf changes are
// saved. One put on another shelf meanwhile stays, or it would leave that too.
// The queue sends this itself: what holds up a removal the user starts, such as
// chapters still loading, must not drop an undo. The library shown may be older
// than the addition, so it does not decide which works are in.
func (a *app) leaveLibrary(ids []int) {
	a.addShelfChore(ids, func() {
		in := slices.DeleteFunc(slices.Clone(ids), func(id int) bool {
			return slices.ContainsFunc(a.shelvesOf(id), func(b bookshelf) bool {
				return b.key.kind != shelfSmart && b.needsLibrary()
			})
		})
		if len(in) == 0 {
			return
		}
		q := &a.shelfWrites
		q.busy[shelfLaneLibrary] = true
		s, ctx := a.conn, a.sessionCtx
		selection := a.shelfSelection(in)
		a.later(func() func() {
			err := selection.edit(ctx, s, backend.WorkLibraryEdit{Action: "remove", Targets: selection.targets})
			return func() {
				q.busy[shelfLaneLibrary] = false
				if err != nil {
					m := a.messages()
					a.fail(m.LibraryRemoveFailed(errorDetail(m, err)))
				} else {
					a.droppedWorks(in, selection.targets)
				}
				a.runShelfWrites()
				a.refreshLibraryEdit(selection.targets)
				a.finishTrackingQuit()
			}
		})
	})
}

// viewsShelf reports whether the library page on screen lists just this shelf.
func (a *app) viewsShelf(key shelfKey) bool {
	return a.section == sectionLib && a.shownDetail() == nil && a.shelf.key == key
}

// createShelf creates a manual shelf and puts the targets on it. done runs once
// the shelf exists, or with the reason it does not.
func (a *app) createShelf(name string, t shelfTargets, done func(error)) {
	name = strings.TrimSpace(name)
	a.addShelfChore(t.ids, func() {
		q := &a.shelfWrites
		q.busy[shelfLaneLibrary] = true
		s, ctx := a.conn, a.sessionCtx
		a.later(func() func() {
			id, err := s.CreateCategory(ctx, name, false)
			return func() {
				q.busy[shelfLaneLibrary] = false
				if err != nil {
					// The shelf may exist even so. Reading the list again shows it.
					a.loadLibrary()
					done(err)
				} else {
					a.fillNewShelf(id, name, t, done)
				}
				a.runShelfWrites()
				a.finishTrackingQuit()
			}
		})
	})
}

func (a *app) fillNewShelf(id int, name string, t shelfTargets, done func(error)) {
	// List the shelf now, and reload so that a library read that predates it cannot drop it.
	cat := backend.Category{ID: id, Name: name}
	if d := &a.shelfDefs; d.list != nil {
		order := 0
		for _, c := range d.list {
			order = max(order, c.Order+1)
		}
		d.list = append(slices.Clone(d.list), backend.CategoryDetail{Category: cat, Order: order})
	}
	a.categories = append(slices.Clone(a.categories), category{id: id, name: name})
	a.libraryRev++
	a.loadLibrary()
	done(nil)

	tap := shelfTap{key: shelfKey{shelfCategory, int64(id)}, name: func(locales.Messages) string { return name }, ids: t.ids, on: true, moves: len(a.shelfWrites.moves)}
	if b, ok := a.bookshelf(tap.key); ok {
		tap.joined = slices.DeleteFunc(slices.Clone(t.ids), func(id int) bool { return a.inLibraryFor(b, id) })
	}
	a.useShelf(tap.key)
	a.sendShelfTap(tap, func(err error) {
		if err != nil {
			a.failShelfTap(tap, err)
			return
		}
		m := a.messages()
		a.sayAction(m.ShelfCreated(name), m.SettingsUndo(), undoLife, func() {
			tap := a.followMoves(tap)
			a.dropNewShelf(id, name, tap.ids)
			if len(tap.joined) > 0 {
				a.leaveLibrary(tap.joined)
			}
		})
	})
}

// dropNewShelf deletes a shelf the user just created.
func (a *app) dropNewShelf(id int, name string, ids []int) {
	a.addShelfChore(ids, func() {
		q := &a.shelfWrites
		q.busy[shelfLaneLibrary] = true
		s, ctx := a.conn, a.sessionCtx
		a.later(func() func() {
			err := s.DeleteCategory(ctx, id)
			return func() {
				q.busy[shelfLaneLibrary] = false
				if err != nil && !errors.Is(err, backend.ErrNotFound) {
					m := a.messages()
					a.fail(m.ShelfDeleteFailed(name, errorDetail(m, err)))
				} else {
					// Forget it now: what waits its turn must not find works on it.
					if d := &a.shelfDefs; d.list != nil {
						d.list = slices.DeleteFunc(slices.Clone(d.list), func(c backend.CategoryDetail) bool { return c.ID == id })
					}
					a.categories = slices.DeleteFunc(slices.Clone(a.categories), func(c category) bool { return c.id == id })
					a.pruneCategoryRefs()
					a.validateShelfKey()
					a.libraryRev++
				}
				a.loadLibrary()
				a.runShelfWrites()
				a.finishTrackingQuit()
			}
		})
	})
}
