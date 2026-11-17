package main

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

func homeEditHarness(t *testing.T) *harness {
	t.Helper()
	h := homeHarness(t)
	h.tt.SetSize(1280, 3200)
	return h
}

func (h *harness) enterHomeEdit() {
	h.t.Helper()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("好久没看分组") })
	h.click("编辑首页")
	h.until("编辑首页", func() bool { _, ok := h.tt.Access("完成编辑首页"); return ok })
}

func (h *harness) homeOrder() []string { return h.a.homeLayout().Visible() }

func TestHomeEditEntersAndExits(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("好久没看分组") })
	if _, ok := h.tt.Access("从首页移除「好久没看」"); ok {
		t.Fatal("没进编辑就有移除按钮")
	}
	h.a.homePage.week.tray = weekCell{"read", 0}
	h.enterHomeEdit()
	if h.a.homePage.week.trayOpen() {
		t.Error("进编辑没收起这一周的托盘")
	}
	for _, m := range homeModules {
		if m.off {
			continue
		}
		want := map[string]bool{
			"从首页移除「" + m.title + "」": true,
			"「" + m.title + "」改成整宽":  m.span == home.Half,
			"「" + m.title + "」改成半宽":  m.span == home.Full,
		}
		for label, on := range want {
			if _, ok := h.tt.Access(label); ok != on {
				t.Errorf("编辑时 %q 出现 %v，想要 %v", label, ok, on)
			}
		}
	}
	if !h.tt.HasText("现在没有内容") || !h.tt.HasText(homeEmptyHint["later"]) {
		t.Errorf("编辑时空着的稍后再看没露出来：%q", h.tt.Texts())
	}
	h.click("完成编辑首页")
	h.tt.Frame()
	if h.tt.HasText("现在没有内容") {
		t.Errorf("点完成还在编辑：%q", h.tt.Texts())
	}

	h.enterHomeEdit()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Error("Esc 没退出编辑")
	}

	h.enterHomeEdit()
	h.a.section = sectionLib
	h.tt.Frame()
	h.a.section = sectionHome
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Error("离开首页再回来还在编辑")
	}

	h.enterHomeEdit()
	h.click("继续阅读《虚构作品 1》第 2 话")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到首页", func() bool { return h.a.screen == screenMain && h.a.section == sectionHome })
	if h.a.homePage.editing {
		t.Error("读完回到首页还在编辑")
	}
}

func TestHomeEditMovesResizesAndPersists(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("好久没看分组") })
	stale, _ := h.tt.Find("好久没看分组")
	stats, _ := h.tt.Find("阅读统计分组")
	if stale.Y != stats.Y || stale.X <= stats.X {
		t.Fatalf("默认时好久没看应在阅读统计右边：%+v %+v", stale, stats)
	}
	// 不进编辑也能右键挪
	h.rowMenu("好久没看", "往前挪")
	h.tt.Frame()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("右键往前挪后 %v", got)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); !slices.Equal(b.Home.Visible(), h.homeOrder()) {
		t.Errorf("挪动没存进文件：%+v", b.Home)
	}
	// Ctrl + → 挪回去
	h.click("好久没看")
	h.tt.Key(ui.Ctrl, ui.KeyRight)
	h.tt.Frame()
	if got := h.homeOrder(); slices.Index(got, "stale") < slices.Index(got, "stats") {
		t.Errorf("Ctrl+→ 后 %v", got)
	}

	h.enterHomeEdit()
	h.click("「好久没看」改成整宽")
	h.tt.Frame()
	h.tt.Frame()
	if h.a.homeSpan("stale") != home.Full {
		t.Fatal("点把手没改成整宽")
	}
	stale, _ = h.tt.Find("好久没看分组")
	stats, _ = h.tt.Find("阅读统计分组")
	if stale.Y <= stats.Y || stale.X != stats.X {
		t.Errorf("改成整宽后好久没看应另起一行：%+v %+v", stale, stats)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); b.Home.Size["stale"] != home.Full {
		t.Errorf("宽度没存进文件：%+v", b.Home)
	}
	h.rowMenu("好久没看", "改成半宽")
	h.tt.Frame()
	if h.a.homeSpan("stale") != home.Half || h.a.cfg.Home.Size != nil {
		t.Errorf("改回默认宽度后 %+v", h.a.cfg.Home)
	}
}

// 编辑模式外空模块不画：往前挪要越过它，和屏幕上相邻的那张换位。
func TestHomeMoveSkipsEmptyModules(t *testing.T) {
	h := homeEditHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "虚构作品 4", Author: "甲作者", Unread: 2, Source: 1, Status: "ONGOING", InLibraryAt: 1_700_004_000})
	h.fake.SetChapter(apitest.ChapterID(4, 1), apitest.Chapter{Order: 1, Name: "第 1 话"})
	h.onlyShelves()
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("随机推荐分组") })
	if h.tt.HasText("稍后再看分组") {
		t.Fatal("稍后再看该是空的")
	}
	h.rowMenu("随机推荐", "往前挪")
	h.tt.Frame()
	got := h.homeOrder()
	if slices.Index(got, "random") > slices.Index(got, "stale") {
		t.Errorf("随机推荐没越过空着的稍后再看挪到好久没看前面：%v", got)
	}
	random, _ := h.tt.Find("随机推荐分组")
	stale, _ := h.tt.Find("好久没看分组")
	if !(random.Y < stale.Y || (random.Y == stale.Y && random.X < stale.X)) {
		t.Errorf("屏幕上随机推荐 %v 没排到好久没看 %v 前面", random, stale)
	}
}

func TestHomeEditRemovesRestoresAndResets(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	h.click("从首页移除「好久没看」")
	h.tt.Frame()
	if l := h.a.cfg.Home; !slices.Equal(l.Hidden, []string{"month", "stale"}) {
		t.Fatalf("移除后存下 %+v", l)
	}
	if h.tt.HasText("好久没看分组") {
		t.Errorf("移除后还在：%q", h.tt.Texts())
	}
	if _, ok := h.tt.Access("完成编辑首页"); !ok {
		t.Fatal("移除一个后退出了编辑")
	}
	h.click("添加小组件")
	h.tt.Frame()
	h.click("添加「好久没看」")
	h.tt.Frame()
	if got := h.homeOrder(); got[len(got)-1] != "stale" || slices.Contains(h.a.cfg.Home.Hidden, "stale") {
		t.Errorf("加回的应接在最后：%v", got)
	}
	if !h.tt.HasText("好久没看分组") {
		t.Error("加回后没出现")
	}
	h.click("添加小组件")
	h.tt.Frame()
	h.click("恢复默认排列")
	h.tt.Frame()
	if l := h.a.cfg.Home; l.Order != nil || l.Hidden != nil {
		t.Errorf("恢复默认后存下 %+v", l)
	}
	if got := h.homeOrder(); !slices.Equal(got, home.Normalize(home.Layout{}, homeDefaults()).Visible()) {
		t.Errorf("恢复默认后顺序 %v", got)
	}
}

func TestHomeEditRemoveAllKeepsWayBack(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	for _, id := range h.homeOrder() {
		h.click("从首页移除「" + homeModuleByID(id).title + "」")
		h.tt.Frame()
	}
	if got := h.homeOrder(); len(got) != 0 {
		t.Fatalf("全移除后还有 %v", got)
	}
	h.click("完成编辑首页")
	h.tt.Frame()
	h.click("编辑首页")
	h.tt.Frame()
	h.click("添加小组件")
	h.tt.Frame()
	h.click("添加「下载」")
	h.tt.Frame()
	if got := h.homeOrder(); !slices.Equal(got, []string{"downloads"}) {
		t.Errorf("加回一个后 %v", got)
	}
}

// 最小窗口高 480、模块全移除时，添加面板不伸出窗口，底部的恢复默认还点得到。
func TestHomeEditAddPanelFitsShortWindow(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	for _, id := range h.homeOrder() {
		h.click("从首页移除「" + homeModuleByID(id).title + "」")
		h.tt.Frame()
	}
	h.tt.SetSize(860, 480)
	h.tt.Frame()
	h.click("添加小组件")
	h.tt.Frame()
	h.tt.Frame()
	if r, ok := h.tt.Find("恢复默认排列"); !ok || r.Y+r.H > 480 {
		t.Fatalf("恢复默认排列在 %v，伸出了 480 高的窗口", r)
	}
	h.click("恢复默认排列")
	h.tt.Frame()
	if l := h.a.cfg.Home; l.Order != nil || l.Hidden != nil {
		t.Errorf("恢复默认后存下 %+v", l)
	}
}

func TestHomeEditRestoringDownloadsPollsThem(t *testing.T) {
	h := homeEditHarness(t)
	h.a.cfg.Home.Hidden = []string{"downloads"}
	h.connect()
	h.enterHomeEdit()
	if n := h.fake.Requests("Downloads"); n != 0 {
		t.Fatalf("藏着还取了 %d 次下载队列", n)
	}
	h.click("添加小组件")
	h.tt.Frame()
	h.click("添加「下载」")
	h.until("加回的下载", func() bool { return h.tt.HasText("6 个任务") })
	if n := h.fake.Requests("Downloads"); n == 0 {
		t.Error("加回下载没去取队列")
	}
}

func TestHomeEditRestoringStatsFetchesThem(t *testing.T) {
	h, _ := statsHarness(t)
	h.tt.SetSize(1280, 3200)
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "stats")
	h.connect()
	h.enterHomeEdit()
	if n := h.fake.Requests("ReadStats"); n != 0 {
		t.Fatalf("藏着还取了 %d 次", n)
	}
	h.click("添加小组件")
	h.tt.Frame()
	h.click("添加「阅读统计」")
	h.until("加回的阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText("本周读完 3 话") })
	if n := h.fake.Requests("ReadStats"); n != 1 {
		t.Errorf("加回来取了 %d 次，想要 1", n)
	}
	if got := h.homeOrder(); got[len(got)-1] != "stats" {
		t.Errorf("加回的阅读统计应排在最后：%v", got)
	}
}
