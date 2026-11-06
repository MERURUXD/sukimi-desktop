package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestGlobalSearchGroupsBySource(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("历史")
	h.typeInto("搜索漫画（所有图源）", "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("搜完", func() bool {
		s := h.a.search
		if s == nil || s.pending {
			return false
		}
		_, waiting, _ := s.shown()
		return waiting == 0
	})
	if h.a.section != sectionSearch {
		t.Fatalf("停在 %q", h.a.section)
	}
	groups, _, none := h.a.search.shown()
	var names []string
	for _, g := range groups {
		names = append(names, g.src.name)
	}
	// 本地图源只有书库外的作品，失败的图源成组带重试，搜不到的在页尾
	if !slices.Contains(names, "月見書房") || !slices.Contains(none, "Comic Atlas") {
		t.Errorf("分组 %q，没结果 %q", names, none)
	}
	h.a.search.list.ScrollToEnd()
	h.tt.Frame()
	h.tt.Frame()
	for _, s := range []string{"没有结果：", "重试"} {
		if !slices.ContainsFunc(h.tt.Texts(), func(x string) bool { return strings.Contains(x, s) }) {
			t.Errorf("没有「%s」；界面文字 %q", s, h.tt.Texts())
		}
	}
	for _, g := range groups {
		if g.src.id == "1" && (len(g.items) == 0 || !g.inLib[1]) {
			t.Errorf("青空漫画的结果 %d 部", len(g.items))
		}
	}
	h.tt.Key(0, ui.KeyEscape) // 焦点还在侧栏的框里
	h.tt.Frame()
	if h.a.section != sectionHistory || h.a.searchInput != "" {
		t.Errorf("清除后停在 %q，框里 %q", h.a.section, h.a.searchInput)
	}
}
