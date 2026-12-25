package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func (f *shelfFixture) tabs() []string {
	f.a.refreshShelf()
	var out []string
	for _, t := range f.a.shelfTabs() {
		out = append(out, t.label(zh))
	}
	return out
}

func (f *shelfFixture) covers() []int {
	f.a.refreshShelf()
	var out []int
	for _, m := range f.a.visible {
		out = append(out, m.id)
	}
	return out
}

func wantList[T comparable](t *testing.T, what string, got, want []T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
}

func TestTabsFollowTapsBeforeTheServer(t *testing.T) {
	s := newShelfServer()
	s.matched = []int{2}
	f := newShelfFixture(t, s)
	f.a.shelf.sort = "title"
	wantList(t, "tabs", f.tabs(), []string{"全部 3", "快追平 1"})
	f.tap(onWeekly, 1, 2)
	f.tap(onLater, 3)
	wantList(t, "tabs after taps", f.tabs(), []string{"全部 3", "稍后再看 1", "周更 2", "快追平 1"})
	// Presets, such as the discarded shelf, leave a work in the default category.
	f.tap(onDiscarded, 3)
	if rest := f.a.shelfCards(f.a.defaultShelf()); len(rest) != 1 || rest[0].id != 3 {
		t.Fatalf("works without a category: %v", rest)
	}
	f.tap(onDiscarded, 3)

	f.a.selectShelf(onWeekly)
	f.tap(onWeekly, 1)
	wantList(t, "covers", f.covers(), []int{2})
	f.tap(onWeekly, 2)
	wantList(t, "covers of the emptied shelf", f.covers(), nil)
	wantList(t, "tabs with the emptied shelf", f.tabs(), []string{"全部 3", "稍后再看 1", "周更 0", "快追平 1"})
	f.a.selectShelf(onSmart)
	wantList(t, "covers of the smart shelf", f.covers(), []int{2})
	wantList(t, "tabs after leaving", f.tabs(), []string{"全部 3", "稍后再看 1", "快追平 1"})
}

// groupedShelfApp has works of two sources each, filed evenly on the given number of shelves.
func groupedShelfApp(works, shelves int) *app {
	a := &app{cfg: &config{}, shelfWorks: map[int]*manga{}, libraryRev: 1}
	for i := range shelves {
		a.categories = append(a.categories, category{id: i + 1, name: fmt.Sprintf("虚构书架 %d", i+1)})
	}
	for i := range works {
		id := 2*i + 1
		members := []*manga{
			{id: id, title: fmt.Sprintf("虚构作品 %d", i), categories: []int{i%shelves + 1}, unread: 1, total: 10, read: 5},
			{id: id + 1, title: fmt.Sprintf("虚构作品 %d", i), unread: 2, total: 10},
		}
		card := *members[0]
		card.work = &shelfWork{Work: backend.Work{ID: int64(id), Revision: 1, PrimaryMangaID: id, MangaIDs: []int{id, id + 1}}}
		for _, m := range members {
			a.shelfWorks[m.id] = &card
		}
		a.mangas = append(a.mangas, members...)
	}
	return a
}

// The sidebar counts every shelf after each library change, so another shelf must not group the whole library again.
func TestTabsGroupLibraryOnceForAllShelves(t *testing.T) {
	const works = 400
	allocs := func(shelves int) float64 {
		a := groupedShelfApp(works, shelves)
		if got := a.tabs(); len(got) != shelves+1 || got[0].count != works || got[1].count != works/shelves {
			t.Fatalf("%d shelves: unexpected tabs %v", shelves, got)
		}
		return testing.AllocsPerRun(5, func() { a.tabs() })
	}
	// Grouping allocates at least once per work; listing one shelf only grows a slice.
	if few, many := allocs(2), allocs(20); (many-few)/18 > works/10 {
		t.Fatalf("each additional shelf costs %.0f allocations for %d works", (many-few)/18, works)
	}
}

func BenchmarkTabs(b *testing.B) {
	for _, shelves := range []int{2, 15} {
		b.Run(fmt.Sprintf("1000works_%dshelves", shelves), func(b *testing.B) {
			a := groupedShelfApp(1000, shelves)
			b.ReportAllocs()
			for b.Loop() {
				a.tabs()
			}
		})
	}
}

// Without work-level edits, selecting takes grouped works apart, and the sidebar with them.
func TestTabsFollowSelectingOnOlderServers(t *testing.T) {
	s := newShelfServer()
	s.members[testWeeklyShelf] = []int{1, 2}
	f := newShelfFixture(t, s)
	a := f.a
	a.workEditor = nil
	if i := slices.IndexFunc(a.categories, func(c category) bool { return c.isDefault }); i < 0 {
		a.categories = append(a.categories, category{id: a.defaultCategory(), isDefault: true})
	}
	card := *a.mangaByID(1)
	card.work = &shelfWork{Work: backend.Work{ID: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 3}}, primary: countOf(&card)}
	a.shelfWorks = map[int]*manga{1: &card, 3: &card}
	a.libraryRev++
	grouped := []string{"全部 2", "周更 2"}
	wantList(t, "grouped", f.tabs(), grouped)
	a.togglePicking()
	wantList(t, "selecting", f.tabs(), []string{"全部 3", "默认 1", "周更 2"})
	a.togglePicking()
	wantList(t, "after selecting", f.tabs(), grouped)
}

// Hiding NSFW works also keeps their shelf out of the tab bar until they are revealed.
func TestNSFWTabFollowsHiding(t *testing.T) {
	s := newShelfServer()
	s.matched = []int{2}
	f := newShelfFixture(t, s)
	f.a.smartShelves.raw[0].System = "nsfw"
	f.a.smartShelves.rebuildViews()
	wantList(t, "hidden", f.tabs(), nil)
	f.a.nsfwRevealed = true
	if got := f.tabs(); len(got) != 2 {
		t.Fatalf("tabs while revealed: %v", got)
	}
	f.a.nsfwRevealed, f.a.cfg.NSFWHide = false, "off"
	if got := f.tabs(); len(got) != 2 {
		t.Fatalf("tabs without hiding: %v", got)
	}
}

// A write that fails puts the cover and the count back.
func TestTabsReturnAfterFailure(t *testing.T) {
	s := newShelfServer()
	s.members[testWeeklyShelf] = []int{1, 2}
	f := newShelfFixture(t, s)
	f.a.shelf.sort = "title"
	f.a.selectShelf(onWeekly)
	f.tap(onWeekly, 1)
	wantList(t, "covers", f.covers(), []int{2})
	f.next("change [1] +[] -[21]").answer <- backend.ErrServerBusy
	f.idle()
	wantList(t, "covers after the failure", f.covers(), []int{1, 2})
}

func TestDeletedShelfReturnsToAll(t *testing.T) {
	s := newShelfServer()
	s.members[testWeeklyShelf] = []int{1}
	s.matched = []int{2}
	for _, key := range []shelfKey{onWeekly, onSmart, onDiscarded} {
		f := newShelfFixture(t, s)
		f.a.selectShelf(key)
		f.covers()
		switch key.kind {
		case shelfCategory:
			f.a.categories = nil
		case shelfDiscarded:
			f.a.shelfDefs.list = []backend.CategoryDetail{}
		case shelfSmart:
			f.a.smartShelves.raw = nil
			f.a.smartShelves.rebuildViews()
		}
		f.a.libraryRev++
		if f.covers(); f.a.shelf.key != allShelves {
			t.Errorf("still on the deleted shelf %v", key)
		}
	}
}

func TestPinnedShelvesComeFirst(t *testing.T) {
	s := newShelfServer()
	s.library = []int{1, 2, 3, 4}
	pin := map[string]bool{backend.ShelfPolicyPinFirst: true}
	for i, d := range s.defs {
		if d.ID == testWeeklyShelf || d.ID == testFavoriteShelf {
			s.defs[i].Policy = pin
		}
	}
	s.members[testWeeklyShelf] = []int{3}
	f := newShelfFixture(t, s)
	f.a.shelf.sort = "title"
	wantList(t, "pinned", f.covers(), []int{3, 1, 2, 4})
	f.tap(onFavorite, 2)
	wantList(t, "two pinned shelves", f.covers(), []int{2, 3, 1, 4})
	// Those who turned pinning of favorites off on this device keep it off.
	f.a.cfg.FavoriteFirst = "off"
	f.a.libraryRev++
	wantList(t, "favorites not pinned", f.covers(), []int{3, 1, 2, 4})
}

// Covers stay put while a menu acts on them, and move once it closes.
func TestCoversHoldStillUnderMenu(t *testing.T) {
	s := newShelfServer()
	s.members[testWeeklyShelf] = []int{1, 2, 3}
	f := newShelfFixture(t, s)
	f.a.shelf.sort = "title"
	f.a.selectShelf(onWeekly)
	wantList(t, "covers", f.covers(), []int{1, 2, 3})
	f.a.menu = &popMenu{}
	f.tap(onWeekly, 2)
	f.next("change [2] +[] -[21]").answer <- nil
	f.idle()
	wantList(t, "covers under the menu", f.covers(), []int{1, 2, 3})
	if !slices.Contains(f.tabs(), "周更 2") {
		t.Fatalf("the count waits for the menu: %v", f.tabs())
	}
	f.a.menu = nil
	wantList(t, "covers after it closed", f.covers(), []int{1, 3})

	// Another shelf is what the user asked to see, menu or not.
	f.a.menu = &popMenu{}
	f.a.selectShelf(allShelves)
	wantList(t, "all covers", f.covers(), []int{1, 2, 3})
}

// newCoverHarness opens a library of many works, sorted by title.
func newCoverHarness(t *testing.T) *workShelf {
	var srcs []unifiedSource
	for i := range 14 {
		srcs = append(srcs, unifiedSource{source: "竹林书屋", title: fmt.Sprintf("虚构作品 %02d", i+1), chapters: numbered("第%d话", 1, 3)})
	}
	w := newWorkShelf(t, unifiedBook(srcs...), []int{0, 1})
	w.tt.Resize(1000, 1400)
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	act(func() { w.a.shelf.sort, w.a.shelf.desc = "title", false })()
	w.until("shelves", func() bool {
		return w.a.shelfMarksLoaded("favorite") && w.shelf("特别关心").key.kind == shelfFavorite && !w.a.busy
	})
	w.settle()
	return w
}

func (w *workShelf) at(title string) ui.Rect {
	w.t.Helper()
	i := slices.IndexFunc(w.a.visible, func(m *manga) bool { return m.title == title })
	if i < 0 {
		w.t.Fatalf("%s is not in view", title)
	}
	cover, ok := w.a.coverMoves.tiles[w.a.visible[i].id]
	if !ok {
		w.t.Fatalf("%s has no cover on screen", title)
	}
	return cover.Bounds()
}

// step passes one frame after a change.
func (w *workShelf) step() {
	w.tt.Advance(time.Second / 60)
	w.tt.Frame()
}

func TestPinnedCoverSlidesAcrossRows(t *testing.T) {
	w := newCoverHarness(t)
	from, first := w.at("虚构作品 12"), w.at(w.a.visible[0].title)
	if from.Y <= first.Y {
		t.Fatal("the cover does not start on a later row")
	}
	w.setShelf(shelfKey{kind: shelfFavorite}, true, w.a.visible[slices.IndexFunc(w.a.visible, func(m *manga) bool { return m.title == "虚构作品 12" })].id)
	w.step()
	if y := w.at("虚构作品 12").Y; y < from.Y-(from.Y-first.Y)/2 {
		t.Fatalf("the cover jumped from %v to %v", from.Y, y)
	}
	w.shelvesIdle()
	w.settle()
	if got := w.at("虚构作品 12"); got.X != first.X || got.Y != first.Y {
		t.Fatalf("the cover ended at %+v, want %+v", got, first)
	}

	before := w.at("虚构作品 14")
	act(func() { w.a.shelf.desc = true })()
	w.step()
	start := w.at("虚构作品 14")
	w.settle()
	if end := w.at("虚构作品 14"); end.Y >= before.Y || start.Y < (before.Y+end.Y)/2 {
		t.Fatalf("sort jumped: %v -> %v -> %v", before, start, end)
	}
	// A resize still lays out the new grid immediately.
	w.tt.Resize(1200, 1400)
	w.step()
	wide := w.at("虚构作品 09")
	w.settle()
	if got := w.at("虚构作品 09"); got != wide {
		t.Fatalf("resizing moved a cover from %+v to %+v", wide, got)
	}
}

func TestCoverLeavesShelfWhereItWas(t *testing.T) {
	w := newCoverHarness(t)
	later := shelfKey{kind: shelfLater}
	ids := []int{w.a.visible[2].id, w.a.visible[3].id, w.a.visible[4].id}
	act(func() { w.a.selectShelf(later) })()
	w.setShelf(later, true, ids...)
	w.until("the works to be filed", func() bool {
		if n := len(w.a.visible); n != 3 {
			t.Fatalf("%d covers while saving, want 3", n)
		}
		q := &w.a.shelfWrites
		return !q.unsent() && len(q.entries) == 0 && !w.a.busy && !w.a.laterList.busy
	})
	w.settle()
	// Filing a grouped work reloads the marks, which must not empty the shelf meanwhile.
	grouped := slices.IndexFunc(w.a.mangas, func(m *manga) bool { return w.a.shelfWorks[m.id] != nil && w.a.shelfWorks[m.id].work.multi() })
	w.setShelf(shelfKey{kind: shelfDiscarded}, true, w.a.mangas[grouped].id)
	w.until("the grouped work to be filed", func() bool {
		if n := len(w.a.visible); n != 3 {
			t.Fatalf("%d covers while the marks reload, want 3", n)
		}
		q := &w.a.shelfWrites
		return !q.unsent() && len(q.entries) == 0 && !w.a.busy && w.a.marksReady("later")
	})
	w.settle()
	was := w.at(w.a.visible[0].title)
	w.setShelf(later, false, w.a.visible[0].id)
	w.step()
	if gone := w.a.coverMoves.gone; len(gone) != 1 || gone[0].rect != was {
		t.Fatalf("the cover does not fade out at %+v: %+v", was, gone)
	}
	w.until("the change to be saved", func() bool {
		if n := len(w.a.visible); n != 2 {
			t.Fatalf("%d covers while saving, want 2", n)
		}
		q := &w.a.shelfWrites
		return !q.unsent() && len(q.entries) == 0 && !w.a.busy
	})
	w.settle()
	if len(w.a.coverMoves.gone) != 0 || len(w.a.visible) != 2 {
		t.Fatalf("left behind %+v, showing %d", w.a.coverMoves.gone, len(w.a.visible))
	}
}

func TestShelfQueryReversal(t *testing.T) {
	w := newCoverHarness(t)
	before := w.at("虚构作品 12")
	act(func() { w.a.shelf.query = "作品 1" })()
	w.step()
	if len(w.a.coverMoves.gone) == 0 || w.at("虚构作品 12").Y < before.Y/2 {
		t.Fatal("query replaced the grid immediately")
	}
	act(func() { w.a.shelf.query = "" })()
	w.step()
	if len(w.a.coverMoves.gone) != 0 {
		t.Fatal("stale covers after reversal")
	}
	w.settle()
	if got := w.at("虚构作品 12"); got != before {
		t.Fatalf("cover landed at %v, want %v", got, before)
	}
	setPrefs(w.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	w.settle()
	act(func() { w.a.shelf.query = "作品 1" })()
	w.step()
	first := w.at("虚构作品 12")
	w.settle()
	if first.Y >= before.Y || first != w.at("虚构作品 12") || len(w.a.coverMoves.gone) != 0 {
		t.Fatal("reduced motion did not settle immediately")
	}
}
