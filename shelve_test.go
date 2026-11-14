package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

func shelfCategories(f *apitest.Server) []apitest.Category {
	var out []apitest.Category
	for _, c := range f.CategoryList() {
		if c.Meta[shelfMetaKey] != "" {
			out = append(out, c)
		}
	}
	return out
}

// 第一次搁置时建隐藏分类（排除更新和下载、打上 sukimi.shelf），作品原来的分类不动；
// 书库标签和分类菜单里看不到它，取消时只从它里面拿出来。
func TestShelveFromDetailCreatesHiddenCategory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click("更多操作")
	h.click("搁置")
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
	h.click("更多操作")
	h.click("取消搁置")
	h.until("取消搁置", func() bool { return !h.a.isShelved(1) && !h.a.libraryWriting })
	if got := h.fake.MangaCategories(1); !slices.Equal(got, []int{1}) {
		t.Fatalf("取消后作品 1 的分类：%v", got)
	}
	if len(shelfCategories(h.fake)) != 1 {
		t.Fatal("取消搁置不该删分类")
	}
}

// 别的设备建过搁置分类就直接用（只认元数据不认名称）；只在搁置分类里的作品仍归默认分类。
func TestShelveReusesExistingCategoryAndKeepsDefaultTab(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetCategories([]apitest.Category{
		{ID: 0, Name: "Default", Default: true},
		{ID: 1, Name: "在追", Order: 1},
		{ID: 2, Name: "完结", Order: 2},
		{ID: 7, Name: "别的名字", Order: 3, Meta: map[string]string{shelfMetaKey: "1"}},
	})
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.a.setShelved([]int{3, 999}, true) // 999 不在书库，跳过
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
	// 筛选里可以只看搁置的
	h.a.shelf.filter = shelfFilter{shelved: 1}
	h.tt.Frame()
	if got := visibleIDs(h); !slices.Equal(got, []int{3}) {
		t.Fatalf("只看搁置：%v", got)
	}
	h.a.shelf.filter = shelfFilter{shelved: 2}
	h.tt.Frame()
	if got := visibleIDs(h); slices.Contains(got, 3) || len(got) != 2 {
		t.Fatalf("排除搁置：%v", got)
	}
}

// 新分类两次都没打上标记就成了普通分类：确认还是空的再删掉，提示里说清两次的原因。
func TestShelveRollsBackUntaggedCategory(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailShelfTags = 2
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	before := len(h.fake.CategoryList())
	h.a.setShelved([]int{1}, true)
	h.until("失败", func() bool { return !h.a.libraryWriting && h.a.message != "" })
	if !strings.Contains(h.a.message, "首次打标失败") || !strings.Contains(h.a.message, "重试失败") {
		t.Fatalf("提示：%q", h.a.message)
	}
	if n := len(h.fake.CategoryList()); n != before {
		t.Fatalf("没打上标记的新分类没清掉：%d → %d", before, n)
	}
	if h.a.isShelved(1) {
		t.Fatal("失败了还算搁置")
	}
}

// 第一次没打上、重试打上了就照常搁置。
func TestShelveRetriesTagOnce(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailShelfTags = 1
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.a.setShelved([]int{2}, true)
	h.until("搁置", func() bool { return h.a.isShelved(2) && !h.a.libraryWriting })
	if h.a.message != "" || len(shelfCategories(h.fake)) != 1 {
		t.Fatalf("重试后：%q %v", h.a.message, shelfCategories(h.fake))
	}
}

// 书库多选栏：都已搁置时按钮变成取消。
func TestShelveFromLibraryPickBar(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.SetSize(1600, 900)
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.a.togglePicking()
	h.a.picked = map[int]bool{1: true, 2: true}
	h.tt.Frame()
	h.click("搁置")
	h.until("搁置", func() bool { return h.a.isShelved(1) && h.a.isShelved(2) && !h.a.libraryWriting })
	h.tt.Frame()
	if !h.tt.HasText("取消搁置") {
		t.Fatalf("都搁置后按钮没变：%q", h.tt.Texts())
	}
}
