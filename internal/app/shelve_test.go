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
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.LibraryShelve())
	h.until("搁置", func() bool { return h.a.isShelved(1) && !h.a.libraryWriting })
	shelf := shelfCategories(h.fake)
	if len(shelf) != 1 || shelf[0].IncludeInUpdate != "EXCLUDE" || shelf[0].IncludeInDownload != "EXCLUDE" {
		t.Fatalf("搁置分类不对：%+v", shelf)
	}
	if got := h.fake.MangaCategories(1); !slices.Equal(got, []int{1, shelf[0].ID}) {
		t.Fatalf("作品 1 的分类：%v", got)
	}
	if m := h.a.mangaByID(1); !slices.Equal(m.categories, []int{1}) {
		t.Fatalf("本机作品的分类里混进了搁置分类：%v", m.categories)
	}
	if slices.ContainsFunc(h.a.categories, func(c category) bool { return c.id == shelf[0].ID }) {
		t.Fatal("搁置分类出现在分类列表里")
	}
	h.click(zh.DetailMoreActions())
	if !h.tt.Checked(zh.LibraryShelve()) {
		t.Fatal("已搁置，菜单里没打勾")
	}
	h.click(zh.LibraryShelve())
	h.until("取消搁置", func() bool { return !h.a.isShelved(1) && !h.a.libraryWriting })
	if got := h.fake.MangaCategories(1); !slices.Equal(got, []int{1}) {
		t.Fatalf("取消后作品 1 的分类：%v", got)
	}
	if len(shelfCategories(h.fake)) != 1 {
		t.Fatal("取消搁置不该删分类")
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
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	act(func() { h.a.setShelved([]int{3, 999}, true) })()
	h.until("搁置", func() bool { return h.a.isShelved(3) && !h.a.libraryWriting })
	if len(shelfCategories(h.fake)) != 1 || !slices.Equal(h.fake.MangaCategories(3), []int{7}) {
		t.Fatalf("没用已有的搁置分类：%v %v", shelfCategories(h.fake), h.fake.MangaCategories(3))
	}
	h.tt.Frame()
	if h.tt.HasText("别的名字") {
		t.Fatal("搁置分类出现在书库标签里")
	}
	if !h.a.mangaByID(3).inCategory(h.a.defaultCategory(), h.a.defaultCategory()) {
		t.Fatal("只在搁置分类里的作品不算默认分类了")
	}
	act(func() { h.a.shelf.filter = shelfFilter{shelved: triOnly} })()
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{3}) {
		t.Fatalf("只看搁置：%v", got)
	}
	act(func() { h.a.shelf.filter = shelfFilter{shelved: triExclude} })()
	h.tt.Frame()
	if got := visibleIDs(h); slices.Contains(got, 3) || len(got) != 2 {
		t.Fatalf("排除搁置：%v", got)
	}
}

func TestShelveRollsBackUntaggedCategory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailShelfTags = 2
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	before := len(h.fake.CategoryList())
	h.a.setShelved([]int{1}, true)
	h.until("失败", func() bool { return !h.a.libraryWriting && h.failures() == 1 })
	if s := h.shownText("首次打标失败"); !strings.Contains(s, "重试失败") {
		t.Fatalf("提示：%q", s)
	}
	if n := len(h.fake.CategoryList()); n != before {
		t.Fatalf("没打上标记的新分类没清掉：%d → %d", before, n)
	}
	if h.a.isShelved(1) {
		t.Fatal("失败了还算搁置")
	}
}

func TestShelveRetriesTagOnce(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailShelfTags = 1
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.a.setShelved([]int{2}, true)
	h.until("搁置", func() bool { return h.a.isShelved(2) && !h.a.libraryWriting })
	if h.failures() != 0 || len(shelfCategories(h.fake)) != 1 {
		t.Fatalf("重试后：%d 条失败提示，%v", h.failures(), shelfCategories(h.fake))
	}
}

func TestShelveFromLibraryPickBar(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1600), float32(900))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	act(func() { h.a.togglePicking() })()
	act(func() { h.a.picked = map[int]bool{1: true, 2: true} })()
	h.tt.Frame()
	h.click(zh.LibraryShelve())
	h.until("搁置", func() bool { return h.a.isShelved(1) && h.a.isShelved(2) && !h.a.libraryWriting })
	// 按钮文案要等书库重载回来的下一帧才换：再等一帧状态，而不是手写一次 Frame
	h.until("按钮变成取消搁置", func() bool { return h.tt.HasText(zh.LibraryUnshelve()) })
}
