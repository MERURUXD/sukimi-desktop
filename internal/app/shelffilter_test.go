package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

func TestFilterShelfConditions(t *testing.T) {
	f, _ := manageFixture(t)
	a := f.a
	a.section = sectionLib
	works := a.mangas
	works[0].genre, works[0].source, works[0].sourceName = []string{"Action", "恋爱"}, "11", "竹林书屋"
	works[1].genre, works[1].source, works[1].sourceName = []string{"动作"}, "12", "星火书社"
	is := func(field string) backend.SmartShelfRule {
		return backend.SmartShelfRule{Field: field, Op: shelves.OpIs}
	}
	num := func(field, op string, n int64) backend.SmartShelfRule {
		return backend.SmartShelfRule{Field: field, Op: op, Number: n}
	}
	genre := func(op, s string) backend.SmartShelfRule {
		return backend.SmartShelfRule{Field: shelves.FieldGenre, Op: op, Text: s}
	}
	started := is(shelves.FieldStarted)
	discarded, _ := a.bookshelf(shelfKey{kind: shelfDiscarded})
	keptOff, ok := shelfRuleOn(discarded)
	if !ok {
		t.Fatal("no discarded shelf")
	}
	keptOff.Op = shelves.OpIsNot
	source := func(n int64) backend.SmartShelfRule { return num(shelves.FieldSource, shelves.OpIs, n) }
	either := zh.ShelfFilterEither("竹林书屋", "星火书社")
	stored, _ := a.storedSmartShelf(onSmart.id)

	for name, tc := range map[string]struct {
		on     shelfKey
		filter shelfFilter
		match  string
		rules  []backend.SmartShelfRule
		left   []string
	}{
		"unread":           {filter: shelfFilter{read: 2, shelved: triExclude}, rules: []backend.SmartShelfRule{started, num(shelves.FieldUnread, shelves.OpGte, 1), keptOff}},
		"caught up":        {filter: shelfFilter{read: 3, dl: triExclude}, rules: []backend.SmartShelfRule{started, num(shelves.FieldUnread, shelves.OpEq, 0), num(shelves.FieldDownloaded, shelves.OpEq, 0)}},
		"completed":        {filter: shelfFilter{done: triExclude, nsfw: triOnly}, rules: []backend.SmartShelfRule{is(shelves.FieldNSFW)}, left: []string{zh.ShelfFilterCompleted(shelves.OpIsNot)}},
		"one source":       {filter: shelfFilter{sources: "11", dl: triOnly}, rules: []backend.SmartShelfRule{num(shelves.FieldDownloaded, shelves.OpGte, 1), source(11)}},
		"sources":          {filter: shelfFilter{sources: "11,12"}, match: shelves.MatchAny, rules: []backend.SmartShelfRule{source(11), source(12)}},
		"sources and more": {filter: shelfFilter{sources: "11,12", dl: triOnly}, rules: []backend.SmartShelfRule{num(shelves.FieldDownloaded, shelves.OpGte, 1)}, left: []string{either}},
		// The panel shows both spellings as one tag.
		"tag":              {filter: shelfFilter{tags: "1 动作"}, match: shelves.MatchAny, rules: []backend.SmartShelfRule{genre(shelves.OpIs, "Action"), genre(shelves.OpIs, "动作")}},
		"tag excluded":     {filter: shelfFilter{tags: "1 恋爱\n2 动作"}, rules: []backend.SmartShelfRule{genre(shelves.OpIsNot, "Action"), genre(shelves.OpIsNot, "动作"), genre(shelves.OpIs, "恋爱")}},
		"on a shelf":       {on: shelfKey{kind: shelfFavorite}, filter: shelfFilter{nsfw: triExclude}, rules: []backend.SmartShelfRule{is(shelves.FieldFavorite), {Field: shelves.FieldNSFW, Op: shelves.OpIsNot}}},
		"on a smart shelf": {on: onSmart, filter: shelfFilter{nsfw: triOnly}, rules: append(slices.Clone(stored.Rules), is(shelves.FieldNSFW))},
		"without category": {on: a.defaultShelf(), filter: shelfFilter{nsfw: triOnly}, rules: []backend.SmartShelfRule{is(shelves.FieldNSFW)}, left: []string{zh.LibraryDefaultCategory()}},
	} {
		if tc.match == "" {
			tc.match = shelves.MatchAll
		}
		a.shelf.key = tc.on
		got := a.filterShelf(tc.filter)
		var left []string
		for _, name := range got.left {
			left = append(left, name(zh))
		}
		if got.match != tc.match || !slices.Equal(got.rules, tc.rules) || !slices.Equal(left, tc.left) {
			t.Errorf("%s: %s %+v, left %q\nwant %s %+v, left %q", name, got.match, got.rules, left, tc.match, tc.rules, tc.left)
		}
		if slices.ContainsFunc(got.rules, func(r backend.SmartShelfRule) bool { return shelves.ValidateRule(r) != nil }) {
			t.Errorf("%s: the server would not take %+v", name, got)
		}
	}
}

// Older clients can leave several categories behind the discarded shelf, and a
// smart shelf can hold works added or removed by hand.
func TestFilterShelfKeepsWholeShelves(t *testing.T) {
	s := newShelfServer()
	s.defs = append(s.defs, backend.CategoryDetail{Category: backend.Category{ID: 30, Name: "搁置", Meta: map[string]string{marks.ShelfKey: "1"}}})
	s.excluded = []int{2}
	f := newShelfFixtureWith(t, s, len(s.defs))
	a := f.a
	on := func(op string, id int64) backend.SmartShelfRule {
		return backend.SmartShelfRule{Field: shelves.FieldCategory, Op: op, Number: id}
	}
	discarded := func(op string) []backend.SmartShelfRule {
		return []backend.SmartShelfRule{on(op, testDiscardedShelf), on(op, 30)}
	}
	check := func(name string, got filterShelf, match string, rules []backend.SmartShelfRule, left ...string) {
		t.Helper()
		var names []string
		for _, l := range got.left {
			names = append(names, l(zh))
		}
		if got.match != match || !slices.Equal(got.rules, rules) || !slices.Equal(names, left) {
			t.Errorf("%s: %s %+v, left %q", name, got.match, got.rules, names)
		}
	}
	check("not discarded", a.filterShelf(shelfFilter{shelved: triExclude}), shelves.MatchAll, discarded(shelves.OpIsNot))
	check("only discarded", a.filterShelf(shelfFilter{shelved: triOnly}), shelves.MatchAny, discarded(shelves.OpIs))
	nsfw := []backend.SmartShelfRule{{Field: shelves.FieldNSFW, Op: shelves.OpIs}}
	check("discarded and more", a.filterShelf(shelfFilter{shelved: triOnly, nsfw: triOnly}), shelves.MatchAll, nsfw, zh.LibraryFilterShelved())
	a.shelf.key = shelfKey{kind: shelfDiscarded}
	check("on the discarded shelf", a.filterShelf(shelfFilter{}), shelves.MatchAny, discarded(shelves.OpIs))
	if got := a.shelfRuleValue(zh, on(shelves.OpIs, 30)); got != "弃置" {
		t.Errorf("the older category is worded %q", got)
	}
	a.shelf.key = onSmart
	stored, _ := a.storedSmartShelf(onSmart.id)
	check("overrides", a.filterShelf(shelfFilter{nsfw: triOnly}), shelves.MatchAll, append(slices.Clone(stored.Rules), nsfw...), zh.ShelfFilterByHand("快追平"))
}

// The new shelf holds what the filter showed, and takes its place in the library.
func TestSaveFilterAsShelf(t *testing.T) {
	w := manageShelves(t)
	act(func() { w.a.section, w.a.shelf.key = sectionLib, allShelves })()
	w.settle()
	w.click(zh.LibraryFilter())
	w.settle()
	w.click(zh.LibraryFilterHasUnread())
	w.click(zh.LibraryFilterCompleted())
	w.click(zh.LibraryFilterCompleted()) // Now excluded.
	w.settle()
	w.click(zh.ShelfFilterSave())
	w.settle()
	e := w.a.shelfEditor
	if e == nil || w.a.filterOpen || w.a.shelf.filter.active() != 2 || !w.tt.HasText(zh.ShelfFilterLeft(zh.ShelfFilterCompleted(shelves.OpIsNot))) {
		t.Fatalf("editor %+v, filter %+v: %q", e, w.a.shelf.filter, w.tt.Texts())
	}
	if e.dirty() || !w.a.shelfEditorOff() {
		t.Fatal("nothing was entered yet, but the dialog would ask before closing or save without a name")
	}
	var want []int
	for _, m := range w.a.libraryShelfManga() {
		if (shelfFilter{read: 2}).pass(m) {
			want = append(want, m.id)
		}
	}
	w.tt.Type("在看")
	w.waitShelfPreview()
	// The first work mixes volumes and chapters. Only the other work has
	// a known unread count, even though both pass the library filter.
	slices.Sort(want)
	if !slices.Equal(want, []int{w.ids[0], w.ids[3]}) || !slices.Equal(mangaIDs(e.preview.covers), []int{w.ids[3]}) ||
		!slices.Equal(mangaIDs(e.preview.undecided), []int{w.ids[0]}) {
		t.Fatalf("filter %v, preview %+v", want, e.preview)
	}
	w.click(zh.SettingsCategoryCreate())
	w.until("the new shelf", func() bool {
		return w.a.shelfEditor == nil && w.a.shelf.key.kind == shelfSmart && w.a.inflight.Load() == 0
	})
	if w.a.shelfViewName(zh) != "在看" || w.a.shelf.filter != (shelfFilter{}) || w.a.section != sectionLib {
		t.Fatalf("showing %q with filter %+v", w.a.shelfViewName(zh), w.a.shelf.filter)
	}
	stored, _ := w.a.storedSmartShelf(w.a.shelf.key.id)
	if !slices.Equal(stored.Matched, []int{w.ids[3]}) || !slices.Equal(stored.Unknown, []int{w.ids[0]}) {
		t.Fatalf("saved matches %v, unknown %v, filter %v", stored.Matched, stored.Unknown, want)
	}
	if n := w.failures(); n != 0 {
		t.Fatalf("%d failures: %q", n, w.tt.Texts())
	}
}

// Servers without smart shelves do not offer to make one.
func TestFilterSaveNeedsSmartShelves(t *testing.T) {
	w := manageShelves(t)
	act(func() { w.a.section, w.a.shelf.key = sectionLib, allShelves })()
	w.settle()
	w.click(zh.LibraryFilter())
	w.settle()
	if e, ok := w.tt.AccessNamed(zh.ShelfFilterSave()); !ok || !e.Disabled {
		t.Fatalf("with nothing chosen: %+v, %v", e, ok)
	}
	act(func() { w.a.smartShelves.supported = false })()
	w.settle()
	if w.tt.HasText(zh.ShelfFilterSave()) || !w.tt.HasText(zh.LibraryReset()) {
		t.Fatalf("still offered: %q", w.tt.Texts())
	}
}

// Reading the shelves again keeps the action, with or without shelves. Before the first read nothing is known about them.
func TestFilterSaveStaysWhileShelvesReload(t *testing.T) {
	f, _, _ := smartFixture(t)
	for _, empty := range []bool{false, true} {
		if empty {
			f.a.smartShelves.raw = nil
			f.a.smartShelves.rebuildViews()
		}
		f.a.smartShelves.state = smartShelvesLoading
		if !f.a.savesFilter() {
			t.Errorf("withdrawn while shelves are read again, empty %v", empty)
		}
	}
	f.a.smartShelves.rev = 0
	if f.a.savesFilter() {
		t.Error("offered before the first read")
	}
}

// The library stays where the user went while the shelf was being made.
func TestSavedFilterDoesNotPullBack(t *testing.T) {
	f, _, _ := smartFixture(t)
	f.a.section = sectionLib
	f.a.saveFilterAsShelf(shelfFilter{read: 1})
	f.a.shelfEditor.draft.name = "没开始"
	f.a.saveShelfEditor()
	req := f.next("create 没开始")
	f.a.section = sectionHome
	req.answer <- nil
	f.idle()
	if f.a.shelfEditor.open || f.a.section != sectionHome || f.a.shelf.key != allShelves || f.a.smartShelves.made.id != 0 {
		t.Fatalf("section %q, shelf %+v, made %+v", f.a.section, f.a.shelf.key, f.a.smartShelves.made)
	}
}

// Changing the filter while the new shelf's works are read keeps the new filter.
func TestSavedFilterKeepsLaterFilter(t *testing.T) {
	f, _, _ := smartFixture(t)
	f.a.section = sectionLib
	f.a.saveFilterAsShelf(shelfFilter{read: 1})
	f.a.shelfEditor.draft.name = "没开始"
	f.a.saveShelfEditor()
	req := f.next("create 没开始")
	req.answer <- nil
	// Draining the whole queue could also apply the reload before we change the filter.
	for f.a.shelfEditor.open {
		f.q.drainOne(t)
	}
	if f.a.smartShelves.made.id == 0 {
		t.Fatal("the shelf was shown before its works were read")
	}
	f.a.shelf.filter = shelfFilter{read: 2}
	f.idle()
	if f.a.shelf.key != allShelves || f.a.shelf.filter != (shelfFilter{read: 2}) {
		t.Fatalf("shelf %+v, filter %+v", f.a.shelf.key, f.a.shelf.filter)
	}
}

// Conditions past what the server takes are named, not sent.
func TestFilterShelfRuleLimit(t *testing.T) {
	f, _ := manageFixture(t)
	var tags []string
	for i := range shelfRuleLimit + 1 {
		tags = append(tags, fmt.Sprintf("2 虚构标签%02d", i))
	}
	got := f.a.filterShelf(shelfFilter{tags: strings.Join(tags, "\n")})
	if len(got.rules) != shelfRuleLimit || len(got.left) != 1 || got.left[0](zh) != "-虚构标签32" {
		t.Fatalf("%d rules, %d left", len(got.rules), len(got.left))
	}
	got = f.a.filterShelf(shelfFilter{tags: strings.ReplaceAll(strings.Join(tags, "\n"), "2 ", "1 ")})
	if len(got.rules) != 0 || len(got.left) != 1 {
		t.Fatalf("%d rules, %d left", len(got.rules), len(got.left))
	}
}

// A create whose answer was lost still leads to the shelf.
func TestSavedFilterLostCreateShowsShelf(t *testing.T) {
	f, _, _ := smartFixture(t)
	f.a.section = sectionLib
	f.a.saveFilterAsShelf(shelfFilter{read: 1})
	f.a.shelfEditor.draft.name = "没开始"
	f.a.saveShelfEditor()
	req := f.next("create 没开始")
	req.lost = true
	req.answer <- backend.ErrServerBusy
	f.reread()
	if f.a.shelfEditor.open || f.a.shelfViewName(zh) != "没开始" || f.a.shelf.filter != (shelfFilter{}) {
		t.Fatalf("open %v, showing %q", f.a.shelfEditor.open, f.a.shelfViewName(zh))
	}
}
