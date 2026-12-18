package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func shelfCategories(f *apitest.Server) []apitest.Category {
	var out []apitest.Category
	for _, c := range f.CategoryList() {
		if c.Meta[marks.ShelfKey] != "" {
			out = append(out, c)
		}
	}
	return out
}

func TestShelveFromDetailCreatesHiddenCategory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.LibraryShelve())
	h.until("put on hold", func() bool { return h.a.isShelved(1) && !h.a.libraryWriting })
	shelf := shelfCategories(h.fake)
	if len(shelf) != 1 || shelf[0].IncludeInUpdate != "EXCLUDE" || shelf[0].IncludeInDownload != "EXCLUDE" {
		t.Fatalf("Incorrect shelved category: %+v", shelf)
	}
	if got := h.fake.MangaCategories(1); !slices.Equal(got, []int{1, shelf[0].ID}) {
		t.Fatalf("Unexpected categories for title 1: %v", got)
	}
	if m := h.a.mangaByID(1); !slices.Equal(m.categories, []int{1}) {
		t.Fatalf("The shelved category leaked into the local title's categories: %v", m.categories)
	}
	if slices.ContainsFunc(h.a.categories, func(c category) bool { return c.id == shelf[0].ID }) {
		t.Fatal("The shelved category appeared in the category list")
	}
	h.click(zh.DetailMoreActions())
	if !h.tt.Checked(zh.LibraryShelve()) {
		t.Fatal("The menu item was not checked for a shelved title")
	}
	h.click(zh.LibraryShelve())
	h.until("remove hold", func() bool { return !h.a.isShelved(1) && !h.a.libraryWriting })
	if got := h.fake.MangaCategories(1); !slices.Equal(got, []int{1}) {
		t.Fatalf("Unexpected categories for title 1 after unshelving: %v", got)
	}
	if len(shelfCategories(h.fake)) != 1 {
		t.Fatal("Unshelving should not delete the category")
	}
}

func TestShelveReusesExistingCategoryAndKeepsDefaultTab(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetCategories([]apitest.Category{
		{ID: 0, Name: "Default", Default: true},
		{ID: 1, Name: "在追", Order: 1},
		{ID: 2, Name: "完结", Order: 2},
		{ID: 7, Name: "别的名字", Order: 3, Meta: map[string]string{marks.ShelfKey: "1"}},
	})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	act(func() { h.a.setShelved([]int{3, 999}, true) })()
	h.until("put on hold", func() bool { return h.a.isShelved(3) && !h.a.libraryWriting })
	if len(shelfCategories(h.fake)) != 1 || !slices.Equal(h.fake.MangaCategories(3), []int{7}) {
		t.Fatalf("The existing shelved category was not reused: %v %v", shelfCategories(h.fake), h.fake.MangaCategories(3))
	}
	h.tt.Frame()
	if h.tt.HasText("别的名字") {
		t.Fatal("The shelved category appeared among Library tabs")
	}
	if !h.a.mangaByID(3).inCategory(h.a.defaultCategory(), h.a.defaultCategory()) {
		t.Fatal("A title that belongs only to the shelved category no longer counted as Default")
	}
	act(func() { h.a.shelf.filter = shelfFilter{shelved: triOnly} })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{3}) {
		t.Fatalf("Unexpected results when showing only shelved titles: %v", got)
	}
	act(func() { h.a.shelf.filter = shelfFilter{shelved: triExclude} })()
	h.tt.Frame()
	if got := visibleIDs(h); slices.Contains(got, 3) || len(got) != 2 {
		t.Fatalf("Unexpected results when excluding shelved titles: %v", got)
	}
}

func TestShelveRollsBackUntaggedCategory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailShelfTags = 2
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	before := len(h.fake.CategoryList())
	h.a.setShelved([]int{1}, true)
	h.until("failure", func() bool { return !h.a.libraryWriting && h.failures() == 1 })
	if s := h.shownText("首次打标失败"); !strings.Contains(s, "重试失败") {
		t.Fatalf("Unexpected notice: %q", s)
	}
	if n := len(h.fake.CategoryList()); n != before {
		t.Fatalf("The new category without the required marker was not cleaned up: %d to %d", before, n)
	}
	if h.a.isShelved(1) {
		t.Fatal("The title was counted as shelved after the operation failed")
	}
}

func TestShelveRetriesTagOnce(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailShelfTags = 1
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.a.setShelved([]int{2}, true)
	h.until("put on hold", func() bool { return h.a.isShelved(2) && !h.a.libraryWriting })
	if h.failures() != 0 || len(shelfCategories(h.fake)) != 1 {
		t.Fatalf("After retry: %d failure notices, %v", h.failures(), shelfCategories(h.fake))
	}
}

func TestShelveFromLibraryPickBar(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1600), float32(900))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	act(func() { h.a.togglePicking() })()
	act(func() { h.a.picked = map[int]bool{1: true, 2: true} })()
	h.tt.Frame()
	h.click(zh.LibraryShelve())
	h.until("put on hold", func() bool { return h.a.isShelved(1) && h.a.isShelved(2) && !h.a.libraryWriting })
	// The label changes a frame after the library reload. Wait for the resulting state rather than advancing a single frame manually.
	h.until("button changed to Unshelve", func() bool { return h.tt.HasText(zh.LibraryUnshelve()) })
}
