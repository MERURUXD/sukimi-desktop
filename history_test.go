package main

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/egoist/mygo/ui"
)

// historyHarness：3 部、每部 3 话，进到历史页。假书库里第 1 部读完第 1 话、第 2 话读到第 3 页；
// 第 2 部读完前两话；第 3 部第 1 话读到第 3 页。
func historyHarness(t *testing.T, setup func(f *apitest.Server)) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 3, 3
	h.fake.Now = h.tt.Now()
	h.a.cfg.Reading = "ltr"
	if setup != nil {
		setup(h.fake)
	}
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("历史")
	h.until("历史列表", func() bool { return h.a.history != nil && !h.a.history.loading })
	return h
}

// historyShown 是列表里的作品行，写成「m1:1002」（作品:留下的那一话）。
func historyShown(h *harness) []string {
	var out []string
	for _, r := range h.a.history.build(h.tt.Now()).rows {
		if r.entry != nil {
			out = append(out, "m"+itoa(r.entry.manga)+":"+itoa(r.entry.id))
		}
	}
	return out
}

func TestHistoryOneRowPerMangaPerDay(t *testing.T) {
	h := historyHarness(t, nil)
	want := []string{"m1:1002", "m2:2002", "m3:3001"}
	if got := historyShown(h); !slices.Equal(got, want) {
		t.Errorf("历史 %q，应为 %q", got, want)
	}
	for _, s := range []string{"读到第 3 页", "已读完"} {
		if !h.tt.HasText(s) {
			t.Errorf("没有显示「%s」；界面文字 %q", s, h.tt.Texts())
		}
	}
	h.tt.Click("未读完")
	if got := historyShown(h); !slices.Equal(got, []string{"m1:1002", "m3:3001"}) {
		t.Errorf("未读完 %q", got)
	}
	h.tt.Click("全部")
	h.typeInto("在历史里找", "作品 3")
	h.tt.Frame()
	if got := historyShown(h); !slices.Equal(got, []string{"m3:3001"}) {
		t.Errorf("搜索后 %q", got)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.history.query != "" {
		t.Error("Esc 没有清除搜索")
	}
}

// 网页版「从历史记录移除」留下的标记要认：移除之后没再读就不显示
func TestHistoryRespectsWebHidden(t *testing.T) {
	far := int64(4_000_000_000)
	h := historyHarness(t, func(f *apitest.Server) {
		f.Hidden = map[int]int64{apitest.ChapterID(2, 1): far, apitest.ChapterID(2, 2): far}
	})
	if got := historyShown(h); !slices.Equal(got, []string{"m1:1002", "m3:3001"}) {
		t.Errorf("移除过的还在：%q", got)
	}
	// 查不到账号时不知道是谁移除的，全都显示
	h = historyHarness(t, func(f *apitest.Server) {
		f.Hidden = map[int]int64{apitest.ChapterID(2, 2): far}
		f.NoUser = true
	})
	if got := historyShown(h); len(got) != 3 {
		t.Errorf("查不到账号时 %q", got)
	}
}

func TestHistoryContinueAndBack(t *testing.T) {
	h := historyHarness(t, nil)
	h.click("虚构作品 1")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 2 话") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到历史", func() bool { return h.a.screen == screenMain && h.a.section == sectionHistory })
}

func TestHistoryMenuOpensDetailAndReturns(t *testing.T) {
	h := historyHarness(t, nil)
	if err := h.tt.RightClick("虚构作品 3"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !h.tt.HasText("从历史记录移除") {
		t.Fatalf("菜单没开；界面文字 %q", h.tt.Texts())
	}
	h.click("查看详情")
	h.until("详情页", func() bool { return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText("返回历史") })
	if h.a.menu != nil {
		t.Error("选了一项菜单还开着")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到历史", func() bool { return h.a.section == sectionHistory && h.a.detail == nil })
}

func TestHistoryMenuClosesOnEscape(t *testing.T) {
	h := historyHarness(t, nil)
	if err := h.tt.RightClick("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.menu != nil {
		t.Error("Esc 没有关掉菜单")
	}
}
