package main

import (
	"slices"
	"strings"
	"testing"
	"time"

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
	for _, g := range h.a.history.build(h.tt.Now()).days {
		for _, r := range g.entries {
			out = append(out, "m"+itoa(r.r.manga)+":"+itoa(r.r.id))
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
	for _, s := range []string{"第 2 话 · 读到第 3 页 · ", "第 2 话 · 已读完 · ", "这天还读了 1 话"} {
		if !slices.ContainsFunc(h.tt.Texts(), func(x string) bool { return strings.HasPrefix(x, s) }) {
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

// 点封面进详情页，返回历史时封面飞回那一格；没读完的有继续阅读按钮
func TestHistoryCoverOpensDetailAndFliesBack(t *testing.T) {
	h := historyHarness(t, nil)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1}) // 测试默认减少动画，这里要看封面飞
	if _, ok := h.tt.Find("继续阅读《虚构作品 1》"); !ok {
		t.Error("没读完的没有继续阅读按钮")
	}
	if _, ok := h.tt.Find("继续阅读《虚构作品 2》"); ok {
		t.Error("读完的也有继续阅读按钮")
	}
	h.click("查看《虚构作品 3》的详情")
	h.until("详情页", func() bool { return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText("返回历史") })
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if f := h.a.flight; h.a.section != sectionHistory || f == nil || f.section != sectionHistory || f.to.W != feedCoverW {
		t.Fatalf("封面没飞回历史：%v %+v", h.a.section, f)
	}
	h.tt.Advance(time.Second)
	h.tt.Frame()
	if h.a.flight != nil {
		t.Error("飞完了还留着")
	}
}

// 悬停时露出的移除按钮把这一项从历史里拿掉
func TestHistoryHoverRemove(t *testing.T) {
	h := historyHarness(t, nil)
	h.click("移除《虚构作品 3》这条记录")
	h.until("移除", func() bool { return !slices.Contains(historyShown(h), "m3:3001") })
}
