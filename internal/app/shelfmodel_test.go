package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

func TestBookshelvesUnifyServerShelves(t *testing.T) {
	s := newShelfServer()
	// An older client on another device tagged a second category as shelved.
	s.defs = append(s.defs,
		backend.CategoryDetail{Category: backend.Category{ID: 30, Name: "搁置", Meta: map[string]string{marks.ShelfKey: "1"}}, Order: 0},
		backend.CategoryDetail{Category: backend.Category{ID: 1, Name: "默认", Default: true}})
	a, q := newSmartShelfTestApp(t, s)
	a.loadLibrary()
	a.loadSmartShelves()
	q.drainAll(t, a)

	type row struct {
		key        shelfKey
		name, icon string
	}
	var got []row
	for _, b := range a.bookshelves() {
		got = append(got, row{b.key, b.label(zh), b.icon})
	}
	want := []row{
		{onFavorite, "特别关心", "heart"},
		{onLater, "稍后再看", "hourglass"},
		{onDiscarded, "弃置", "archive-x"},
		{onWeekly, "周更", "calendar-heart"},
		{onShort, "短篇", "coffee"},
		{onSmart, "快追平", "flame"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("shelves = %+v\nwant %+v", got, want)
	}
	if b, _ := a.bookshelf(onDiscarded); !slices.Equal(b.categories, []int{testDiscardedShelf, 30}) {
		t.Fatalf("discarded categories = %v; the preset must come first", b.categories)
	}

	// Restoring a deleted preset gives it a new category, not a new identity.
	s.mu.Lock()
	s.defs = slices.DeleteFunc(s.defs, func(c backend.CategoryDetail) bool { return c.Preset == backend.PresetLater })
	s.mu.Unlock()
	a.loadLibrary()
	q.drainAll(t, a)
	if _, ok := a.bookshelf(onLater); ok {
		t.Fatal("a deleted preset is still listed")
	}
	if err := a.putOnShelf(onLater, []int{1}, true, false, nil); err == nil {
		t.Fatal("wrote to a deleted preset")
	}
}

func TestBookshelvesOnServersWithoutShelves(t *testing.T) {
	a := &app{cfg: &config{}, categories: []category{{id: 0, name: "默认", isDefault: true}, {id: 4, name: "周更"}}}
	if got := a.bookshelves(); got != nil {
		t.Fatalf("shelves before the library loaded: %+v", got)
	}
	a.mangas = []*manga{{id: 1, shelved: true}, {id: 2, categories: []int{4}}}
	a.acceptShelfDefs(nil)
	var keys []shelfKey
	for _, b := range a.bookshelves() {
		keys = append(keys, b.key)
		if b.label(zh) == "" || lineicon.Get(b.icon) == nil {
			t.Errorf("shelf %+v has no label or icon", b)
		}
	}
	if want := []shelfKey{onFavorite, onLater, onDiscarded, {shelfCategory, 4}}; !slices.Equal(keys, want) {
		t.Fatalf("shelves = %+v, want %+v", keys, want)
	}
	if on := a.shelvesOf(1); len(on) != 1 || on[0].key != onDiscarded {
		t.Fatalf("shelves of 1 = %+v", on)
	}
	if on := a.shelvesOf(2); len(on) != 1 || on[0].key.id != 4 {
		t.Fatalf("shelves of 2 = %+v", on)
	}
	if b, _ := a.bookshelf(onFavorite); a.onShelf(b, 1) != shelves.MatchUnknown {
		t.Fatal("marks that have not loaded should be unknown")
	}
}

// Shiki offered smart shelves several versions before manual ones.
func TestBookshelvesKeepSmartShelvesWithLegacyCategories(t *testing.T) {
	s := newShelfServer()
	s.defs = nil
	f := newShelfFixtureWith(t, s, 4)
	f.put(onSmart, true, noShelfFailure(t), 1)
	f.next("include [1]").answer <- nil
	f.idle()
	if on := f.a.shelvesOf(1); len(on) != 1 || on[0].key != onSmart {
		t.Fatalf("shelves = %+v, want the smart shelf", on)
	}
}

func TestShelfIconsExistAndStayDistinct(t *testing.T) {
	other := map[string]string{}
	for _, g := range appIconGroups {
		if g.id != "shelf" {
			for _, name := range g.icons {
				other[name] = g.id
			}
		}
	}
	for _, name := range shelfIconNames {
		if lineicon.Get(name) == nil {
			t.Errorf("icon %q is missing", name)
		}
		if g := other[name]; g != "" {
			t.Errorf("icon %q is also used by group %s", name, g)
		}
	}
	for name, want := range map[string]string{"star": "heart", "eye-off": "adult-content", "flame": "flame", "": "library", "added-later": "library"} {
		if got := shelfIcon(name); got != want || lineicon.Get(got) == nil {
			t.Errorf("shelfIcon(%q) = %q, want %q", name, got, want)
		}
	}
}
