package main

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func nsfwHarness(t *testing.T, metas map[string]string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	for k, v := range metas {
		h.fake.SetGlobalMeta(k, v)
	}
	h.connect()
	h.until("书库和标记", func() bool { return len(h.a.mangas) == 3 && h.a.marksReady(marks.NSFW) })
	return h
}

// 假作品 1 在分类 1、图源 2；2 在分类 2、图源 3；3 在默认分类、图源 1。
func TestNSFWMarksFromWebDecideBlur(t *testing.T) {
	heavyTest(t)
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(u, marks.NSFWCategoryKey(1)): "1", apitest. // 作品 1 因分类算
														AccountKey(u, marks.NSFWMangaKey(1)): "0", apitest.    // 但单独放行
														AccountKey(u, marks.NSFWSourceKey("3")): "1", apitest. // 作品 2 因来源算
														AccountKey(u, marks.NSFWMangaKey(3)): "1",             // 作品 3 手动标记
		"sukimi.nsfw.99.m.1": "1", // 别的账号
	})
	m1, m2, m3 := h.a.mangaByID(1), h.a.mangaByID(2), h.a.mangaByID(3)
	if h.a.isNSFW(m1) || h.a.nsfwReason(m2) != marks.NSFWSource || h.a.nsfwReason(m3) != marks.NSFWManual {
		t.Fatalf("判定不对：%v %v %v", h.a.nsfwReason(m1), h.a.nsfwReason(m2), h.a.nsfwReason(m3))
	}
	if !h.a.nsfwBlurred(m2) || h.a.nsfwBlurred(m1) {
		t.Fatal("模糊的不对")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Frame()
	if !h.a.nsfwRevealed || h.a.nsfwBlurred(m2) {
		t.Fatal("Shift + H 没有临时显示")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	h.tt.Frame()
	if h.a.nsfwRevealed {
		t.Fatal("再按 Shift + H 没恢复")
	}
	h.a.cfg.setNSFWBlur(false)
	if h.a.nsfwBlurred(m2) {
		t.Fatal("关了模糊还模糊")
	}
}

func TestNSFWSetMangaWritesOnlyWhatDiffers(t *testing.T) {
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(u, marks.NSFWSourceKey("3")): "1", apitest.AccountKey(u, marks.NSFWMangaKey(3)): "1"})
	m1, m2, m3 := h.a.mangaByID(1), h.a.mangaByID(2), h.a.mangaByID(3)
	h.a.setNSFW([]*manga{m1, m2}, true)
	h.until("标上", func() bool { return h.a.isNSFW(m1) })
	if v, _ := h.fake.GlobalMeta(apitest.AccountKey(u, marks.NSFWMangaKey(1))); v != "1" {
		t.Fatalf("作品 1 写成了 %q", v)
	}
	if _, ok := h.fake.GlobalMeta(apitest.AccountKey(u, marks.NSFWMangaKey(2))); ok {
		t.Fatal("已经因来源算的也写了手动键")
	}
	h.a.setNSFW([]*manga{m2, m3}, false)
	h.until("取消", func() bool { return !h.a.isNSFW(m2) && !h.a.isNSFW(m3) })
	if v, _ := h.fake.GlobalMeta(apitest.AccountKey(u, marks.NSFWMangaKey(2))); v != "0" {
		t.Fatalf("作品 2 放行写成了 %q", v)
	}
	if _, ok := h.fake.GlobalMeta(apitest.AccountKey(u, marks.NSFWMangaKey(3))); ok {
		t.Fatal("作品 3 的手动键没删")
	}
}

func TestNSFWFromDetailMoreMenuShowsReason(t *testing.T) {
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(apitest.UserID, marks.NSFWCategoryKey(1)): "1"})
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	h.click(zh.LibraryUnmarkNSFWCategory())
	h.until("单独放行", func() bool {
		v, _ := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(1)))
		return v == "0" && !h.a.isNSFW(h.a.mangaByID(1))
	})
	h.click(zh.DetailMoreActions())
	if !h.tt.HasText(zh.LibraryMarkNSFW()) {
		t.Fatalf("放行后菜单不对：%q", h.tt.Texts())
	}
}

func TestNSFWSettingsToggleCategoryAndSource(t *testing.T) {
	h := nsfwHarness(t, nil)
	h.openSettings(zh.SettingsTabLook())
	h.until("标记入口", func() bool { return h.tt.HasText(zh.SettingsNSFWMarks()) })
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 300, false, 0)
	h.tt.Frame()
	h.clickSettingControl(zh.LibraryBlurNSFWCovers())
	if h.a.cfg.nsfwBlur() {
		t.Fatal("模糊开关没关上")
	}
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	h.click(zh.SettingsNSFWMarks())
	h.until("来源列表", func() bool { return h.tt.HasText(zh.LibraryAllSourceNSFW()) })
	h.clickSettingControl("在追")
	h.until("分类标上", func() bool {
		v, _ := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWCategoryKey(1)))
		return v == "1" && h.a.isNSFW(h.a.mangaByID(1))
	})
	pickMenu(h, zh.SettingsPickerAria("MangaHarbor", zh.SettingsSourceFollowDefault()), zh.SettingsSourceMark())
	h.until("来源标上", func() bool {
		v, _ := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("3")))
		return v == "1" && h.a.isNSFW(h.a.mangaByID(2))
	})
	h.clickSettingControl("在追")
	h.until("分类取消", func() bool {
		_, ok := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWCategoryKey(1)))
		return !ok
	})
}

func TestNSFWSourceOverrideAndReset(t *testing.T) {
	h := nsfwHarness(t, nil)
	h.openSettings(zh.SettingsTabLook())
	h.until("标记入口", func() bool { return h.tt.HasText(zh.SettingsNSFWMarks()) && h.a.nsfwMarks().SourceMarked("4") })
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	h.click(zh.SettingsNSFWMarks())
	hint := joinDot(zh.BrowseLanguageEnglish(), zh.BrowseRatingAdult(), zh.SettingsSourceDefaultOn())
	h.until("来源默认策略", func() bool { return h.tt.HasText(hint) })
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.tt.Frame()
	key := marks.NSFWSourceKey("4")
	pick := func(from, to, want string, marked bool) {
		t.Helper()
		pickMenu(h, zh.SettingsPickerAria("Comic Atlas", from), to)
		h.until(to, func() bool {
			v, ok := h.fake.GlobalMeta(apitest.AccountKey(apitest.UserID, key))
			return !h.a.nsfwKeyPending(key) && ok == (want != "") && v == want && h.a.nsfwMarks().SourceMarked("4") == marked && h.tt.HasText(hint)
		})
	}
	pick(zh.SettingsSourceFollowDefault(), zh.SettingsSourceUnmark(), "0", false)
	pick(zh.SettingsSourceUnmark(), zh.SettingsSourceFollowDefault(), "", true)
}

func TestNSFWWholeSourceCoversStrays(t *testing.T) {
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("5")): "1"})
	m := h.a.strayFrom(h.a.mangaRef(777, "图源里的作品", ""), "5")
	if !h.a.nsfwBlurred(m) {
		t.Fatal("整个图源标了，图源里的作品没模糊")
	}
}

func TestNSFWHistoryStrayFollowsSource(t *testing.T) {
	h := historyHarness(t, func(f *apitest.Server) {
		f.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("3")), "1")
	})
	h.until("标记", func() bool { return h.a.marksReady(marks.NSFW) })
	// 假作品 2 属于图源 3
	h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 2 })
	for _, r := range h.a.history.rows {
		if r.manga != 2 {
			continue
		}
		if r.source != "3" {
			t.Fatalf("历史没带上图源：%q", r.source)
		}
		if !h.a.nsfwBlurred(h.a.strayFrom(h.a.mangaRef(r.manga, r.title, r.cover), r.source)) {
			t.Fatal("整个图源标了，历史里的作品没模糊")
		}
		return
	}
	t.Fatal("历史里没有作品 2")
}

func TestNSFWBlursEverythingUntilMarksLoad(t *testing.T) {
	h := nsfwHarness(t, nil)
	m1 := h.a.mangaByID(1)
	if h.a.nsfwBlurred(m1) {
		t.Fatal("读到标记后没标的也模糊了")
	}
	h.a.marks.loads[marks.NSFW].ok = false
	if !h.a.nsfwBlurred(m1) {
		t.Fatal("没读到标记时封面露出来了")
	}
	h.a.nsfwRevealed = true
	if h.a.nsfwBlurred(m1) {
		t.Fatal("临时全显时还模糊")
	}
	h.a.nsfwRevealed, h.a.marks.noUser = false, true
	adult := &manga{id: 4444, source: "4"}
	if !h.a.homeHidden(adult) || !h.a.nsfwBlurred(adult) {
		t.Fatal("取不到账号仍应保护已知的成人来源")
	}
	if h.a.nsfwBlurred(m1) {
		t.Fatal("取不到账号、标记用不了时不该全部模糊")
	}
}

func TestNSFWLibraryFilter(t *testing.T) {
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(u, marks.NSFWSourceKey("3")): "1", apitest.AccountKey(u, marks.NSFWMangaKey(3)): "1"})
	ids := func(nsfw tri) []int {
		h.a.shelf.filter.nsfw = nsfw
		h.a.refreshShelf()
		var out []int
		for _, m := range h.a.visible {
			out = append(out, m.id)
		}
		slices.Sort(out)
		return out
	}
	if got := ids(1); !slices.Equal(got, []int{2, 3}) {
		t.Errorf("只看 NSFW：%v", got)
	}
	if got := ids(2); !slices.Equal(got, []int{1}) {
		t.Errorf("排除 NSFW：%v", got)
	}
	if got := ids(0); len(got) != 3 {
		t.Errorf("全部：%v", got)
	}
}

// NSFW 标记读不到时，设置页说清没读到并给重试，而不是把分类与来源的开关整段藏起来。
func TestNSFWSettingsShowsLoadFailureAndRetries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.FailDownload("GlobalMetas", 1000)
	h.connect()
	h.until("标记读取失败", func() bool {
		l := h.a.marks.loads[marks.NSFW]
		return len(h.a.mangas) == 3 && l != nil && l.err != nil && !l.busy
	})
	h.openSettings(zh.SettingsTabLook())
	h.tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 2000, false, 0)
	h.until("失败说明", func() bool { return h.hasTextLike(zh.LibraryNSFWLoadFailed(""), "") })
	h.fake.FailDownload("GlobalMetas", 0)
	h.click(zh.CommonRetry())
	h.until("标记入口", func() bool { return h.a.marksReady(marks.NSFW) && h.tt.HasText(zh.SettingsNSFWMarks()) })
	h.click(zh.SettingsNSFWMarks())
	h.until("来源列表", func() bool { return h.tt.HasText(zh.LibraryAllSourceNSFW()) })
}

// 看清和重新模糊都要渐变；同一个元素换成另一部 NSFW 作品时第一帧就得全模糊，不能从上一部的清晰状态渐变过去。
func TestNSFWBlurFadesAndSwappedCoverStartsBlurred(t *testing.T) {
	h := nsfwHarness(t, map[string]string{apitest.AccountKey(apitest.UserID, marks.NSFWMangaKey(3)): "1"})
	cur, show := ui.NewSignal(h.a.mangaByID(1)), ui.NewSignal(false)
	var level *ui.Animated
	tt := ui.NewTester(func() {
		ui.DynamicOn(cur.Get, func(m *manga) { level = h.a.nsfwBlurLevel(m, show.Get) })
	}, float32(100), float32(100))
	k := func() float32 { return level.Peek() }
	tt.Frame()
	if k() != 0 {
		t.Fatalf("非 NSFW 作品不该模糊：%v", k())
	}
	cur.Set(h.a.mangaByID(3))
	tt.Frame()
	if k() != 1 {
		t.Fatalf("换进来的 NSFW 封面第一帧没有全模糊：%v", k())
	}
	show.Set(true)
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	if k() <= 0 || k() >= 1 {
		t.Fatalf("悬停看清没有渐变：%v", k())
	}
	tt.Advance(time.Second)
	if k() != 0 {
		t.Fatalf("悬停后没有完全看清：%v", k())
	}
	show.Set(false)
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	if k() <= 0 || k() >= 1 {
		t.Fatalf("移开后重新模糊没有渐变：%v", k())
	}
	tt.Advance(time.Second)
	if k() != 1 {
		t.Fatalf("移开后没有回到全模糊：%v", k())
	}
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	show.Set(true)
	tt.Frame()
	if k() != 0 {
		t.Fatalf("减少动画时应立即看清：%v", k())
	}
}

// 点过侧栏后焦点留在侧栏上，Shift + H 仍要临时显示，不能被侧栏的输入跳转吃掉。
func TestNSFWRevealShortcutWithSidebarFocus(t *testing.T) {
	h := nsfwHarness(t, nil)
	h.click(zh.NavDownloads())
	if !h.tt.Focused(zh.NavDownloads()) {
		t.Fatal("前提不成立：点过侧栏后焦点应在侧栏")
	}
	h.tt.Key(ui.Shift, ui.KeyH)
	if !h.a.nsfwRevealed {
		t.Fatal("侧栏有焦点时 Shift + H 没有临时显示")
	}
	if h.a.section != sectionDownload {
		t.Fatalf("Shift + H 不该让侧栏跳到别的页面：%v", h.a.section)
	}
}
