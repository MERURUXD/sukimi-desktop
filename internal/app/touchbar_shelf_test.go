package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/style"
)

func TestLibraryTouchBarCategoryFilterSortSelection(t *testing.T) {
	a := &app{cfg: &config{}, libraryRev: 1, shelf: shelf{category: allCategories}, categories: []category{{id: 9, name: "Shelf"}}, mangas: []*manga{
		{id: 1, title: "One", categories: []int{9}, downloaded: 1},
		{id: 2, title: "Two", categories: []int{9}},
		{id: 3, title: "Three", downloaded: 1},
	}}
	a.shell.locale = func() string { return "zh-Hans" }
	build := func() *browseBar { b := &browseBar{}; a.libraryTouchBar(b); return b }
	panel := func(label string) *browseBar {
		b, p := build(), &browseBar{}
		b.panels[barControlIndex(t, b, label)](p)
		return p
	}
	click := func(b *browseBar, label string) { b.actions[barControlIndex(t, b, label)](0) }
	b := build()
	if c := b.controls[0]; c.Kind != "categories" || len(c.Labels) != 2 || c.Current != 0 {
		t.Fatalf("tabs = %+v", b.controls)
	}
	b.actions[0](1)
	if c := build().controls[0]; c.Current != 1 || c.Label != zh.LibraryCategoryTab(2, "Shelf") {
		t.Fatalf("The corresponding pill was not selected after switching categories: %+v", c)
	}
	click(panel(zh.LibrarySort()), zh.LibrarySortTitle())
	if a.cfg.LibrarySort != "title:asc" {
		t.Fatalf("sort = %q", a.cfg.LibrarySort)
	}
	click(panel(zh.LibraryFilter()), zh.LibraryFilterDownloaded())
	click(build(), zh.LibraryMultiSelect())
	click(build(), zh.LibrarySelectAll())
	if len(a.picked) != 1 || !a.picked[1] {
		t.Fatalf("picked = %v", a.picked)
	}
	a.libraryWriting = true
	b = build()
	if b.controls[barControlIndex(t, b, zh.LibraryBulkMarkRead())].Enabled {
		t.Fatal("enabled during write")
	}
	click(b, zh.LibraryExitSelection())
	click(panel(zh.LibraryFilter()), zh.LibraryReset())
	build()
	if len(a.visible) != 2 || a.picking || len(a.picked) != 0 {
		t.Fatalf("visible = %d, picking = %v, picked = %v", len(a.visible), a.picking, a.picked)
	}
}

type shelfNonAdmin struct{ backend.Conn }

func (shelfNonAdmin) Admin() bool { return false }

func TestSourcesTouchBarPermissionsAndListing(t *testing.T) {
	v := &browse{}
	a := &app{cfg: &config{}, browse: v, section: sectionBrowse, conn: shelfNonAdmin{}}
	a.shell.locale = func() string { return "zh-Hans" }
	b := &browseBar{}
	a.sourcesTouchBar(b)
	for _, c := range b.controls {
		if c.Label == zh.BrowseExtensionsTab(0) {
			t.Fatal("extension management visible")
		}
	}
	p := &sourcePage{src: source{id: "test"}, searched: "example"}
	v.open = p
	b = &browseBar{}
	a.sourcesTouchBar(b)
	for _, c := range b.controls {
		if c.Label == zh.BrowseActionLatest() || c.Label == zh.BrowseSourceSettings() || c.Label == "" {
			t.Fatalf("unexpected control %+v", c)
		}
	}
	a.conn = nil
	b.actions[barControlIndex(t, b, zh.BrowseSearchResultsTab())](0)
	if p.kind() != backend.Search || p.searched != "example" {
		t.Fatalf("listing = %v query = %q", p.kind(), p.searched)
	}
}

func TestSourcesTouchBarSearchRows(t *testing.T) {
	hit := func(id, lang string, state int) *searchHit {
		return &searchHit{src: source{id: id, name: id, lang: lang}, state: state}
	}
	s := &search{lang: langFilter{chosen: true, picked: []string{"zh"}}, order: []*searchHit{
		hit("failed", "zh", searchFail), hit("other", "en", searchOK), hit("empty", "zh", searchNone), hit("match", "zh", searchOK),
	}}
	s.hits = append(s.hits, hit("waiting", "zh", searchWait))
	row := -1
	s.list.jump = func(i int, _ style.Alignment) { row = i }
	a := &app{section: sectionSearch, search: s}
	a.shell.locale = func() string { return "zh-Hans" }
	b := &browseBar{}
	a.sourcesTouchBar(b)
	if got := b.controls[0].Labels; !slices.Equal(got, []string{zh.BrowseLibrary(), "match", "waiting"}) {
		t.Fatalf("groups = %v", got)
	}
	b.actions[0](2)
	if row != 3 {
		t.Fatalf("waiting row = %d", row)
	}
}

func TestSourcesTouchBarLanguageScope(t *testing.T) {
	v := &browse{sources: []source{{lang: "zh-Hans"}, {lang: "en"}}}
	a := &app{cfg: &config{}, section: sectionBrowse, browse: v}
	a.shell.locale = func() string { return "zh-Hans" }
	choose := func(label string) {
		b, p := &browseBar{}, &browseBar{}
		a.sourcesTouchBar(b)
		b.panels[barControlIndex(t, b, zh.BrowseChooseLanguage())](p)
		p.actions[barControlIndex(t, p, label)](0)
	}
	choose(zh.BrowseLanguageChinese())
	a.section, a.search = sectionSearch, &search{}
	choose(zh.BrowseLanguageEnglish())
	if a.cfg.SourceLangs == nil || !slices.Equal(*a.cfg.SourceLangs, []string{"zh"}) || !slices.Equal(a.search.lang.picked, []string{"en"}) {
		t.Fatal("search language changed browse preferences")
	}
}
