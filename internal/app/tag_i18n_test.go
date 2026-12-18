package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestShelfTagLabelsFollowLanguageWithoutChangingFilter(t *testing.T) {
	a := &app{
		shelf: shelf{category: allCategories},
		mangas: []*manga{
			{id: 1, title: "虚构作品 1", genre: []string{"Romance", "School Life", "sci-fi", "Mystery", "悬疑", "  奇幻　"}},
			{id: 2, title: "虚构作品 2", genre: []string{"恋爱", "Fantasy"}},
			{id: 3, title: "虚构作品 3", genre: []string{"原创标签"}},
		},
		marks: markState{tags: map[int]marks.TagEdit{
			1: {Hide: []string{"悬疑"}},
			2: {Add: []string{"校园", "drama"}},
		}},
	}
	a.laterList.items = []*manga{{id: 4, title: "虚构作品 4", genre: []string{"科幻", "剧情"}}}
	a.indexTags()
	tt := newTester(a.filterPanel)
	tt.SetLocale("en")
	en := locales.In("en")
	if err := tt.Click(en.FilterOpenRow(en.LibraryTags(), en.BrowseFilterAny())); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"Science Fiction", "Mystery", "Drama", "恋爱", "校园", "奇幻", "原创标签"} {
		if !tt.HasText(label) {
			t.Errorf("English filters are missing %q; got %q", label, tt.Texts())
		}
	}
	for _, label := range []string{"科幻", "悬疑", "剧情", "Romance", "School Life", "Fantasy"} {
		if tt.HasText(label) {
			t.Errorf("English filters unexpectedly show %q", label)
		}
	}
	if err := tt.Click("Science Fiction"); err != nil {
		t.Fatal(err)
	}
	tt.SetLocale("zh-Hans")
	if !tt.HasText("科幻") {
		t.Errorf("Science Fiction is missing after switching to Chinese; got %q", tt.Texts())
	}
	if err := tt.Click("显示 1 部"); err != nil {
		t.Fatal(err)
	}
	if got := titles(a.shelf.apply(a.mangas, a.defaultCategory())); len(got) != 1 || got[0] != "虚构作品 1" {
		t.Fatalf("applying the filter after changing languages shows unexpected results: %v", got)
	}
	a.mangas = append(a.mangas[:1], a.mangas[2:]...)
	a.indexTags()
	tt.SetLocale("en")
	// Switching languages rebuilds the panel and returns to its first level.
	if err := tt.Click(en.FilterOpenRow(en.LibraryTags(), "Science Fiction")); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"Romance", "School Life", "奇幻"} {
		if !tt.HasText(label) {
			t.Errorf("after removing the title with the matching raw label, %q is missing; got %q", label, tt.Texts())
		}
	}
}
