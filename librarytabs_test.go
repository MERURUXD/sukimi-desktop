package main

import (
	"github.com/egoist/mygo/ui"
	"strconv"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// 分类多到控件行放不下时横向滚动：最右边的一开始在可见范围外，滚过去就点得到。
func TestLibraryCategoryTabsScroll(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(860), float32(700))
	cats := []apitest.Category{{ID: 0, Name: "Default", Default: true}}
	h.fake.Mangas = 8
	for i := 1; i <= 8; i++ {
		cats = append(cats, apitest.Category{ID: i, Name: "很长的虚构分类名 " + strconv.Itoa(i), Order: i})
		m := apitest.FakeManga(i)
		m.Category = i
		h.fake.SetManga(i, m)
	}
	h.fake.SetCategories(cats)
	h.connect()
	h.until("书库分类", func() bool { return len(h.a.cache.tabs) == 9 && h.tt.HasText("很长的虚构分类名 8") })
	h.tt.Advance(1000)
	label := func(i int) string { return zh.LibraryCategoryTab(1, "很长的虚构分类名 "+strconv.Itoa(i)) }
	last, ok := h.tt.Find(label(8))
	first, _ := h.tt.Find(label(1))
	if !ok || last.X+last.W/2 < 860 {
		t.Fatalf("窗口这么窄，最后一个分类不该在可见范围内：%+v", last)
	}
	h.tt.Wheel(ui.Point{X: first.X + first.W/2, Y: first.Y + first.H/2}, 4000, 0, false, 0)
	h.tt.Advance(1000)
	last, _ = h.tt.Find(label(8))
	if last.X+last.W > 860 {
		t.Fatalf("横向滚过去后最后一个分类还在窗外：%+v", last)
	}
	h.click(label(8))
	h.until("选中最后一个分类", func() bool { return h.a.shelf.category == 8 })
}
