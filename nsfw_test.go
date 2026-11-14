package main

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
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
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{
		marks.NSFWCategoryKey(u, 1): "1", // 作品 1 因分类算
		marks.NSFWMangaKey(u, 1):    "0", // 但单独放行
		marks.NSFWSourceKey(u, "3"): "1", // 作品 2 因来源算
		marks.NSFWMangaKey(u, 3):    "1", // 作品 3 手动标记
		"sukimi.nsfw.99.m.1":        "1", // 别的账号
	})
	m1, m2, m3 := h.a.mangaByID(1), h.a.mangaByID(2), h.a.mangaByID(3)
	if h.a.isNSFW(m1) || h.a.nsfwReason(m2) != marks.NSFWSource || h.a.nsfwReason(m3) != marks.NSFWManual {
		t.Fatalf("判定不对：%v %v %v", h.a.nsfwReason(m1), h.a.nsfwReason(m2), h.a.nsfwReason(m3))
	}
	if !h.a.nsfwBlurred(m2) || h.a.nsfwBlurred(m1) {
		t.Fatal("模糊的不对")
	}
	// Shift + H 临时全显，再按恢复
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

// 设单部：和分类、来源一致时删掉手动键，不一致时写手动标记，同网页版。
func TestNSFWSetMangaWritesOnlyWhatDiffers(t *testing.T) {
	u := apitest.UserID
	h := nsfwHarness(t, map[string]string{
		marks.NSFWSourceKey(u, "3"): "1",
		marks.NSFWMangaKey(u, 3):    "1",
	})
	m1, m2, m3 := h.a.mangaByID(1), h.a.mangaByID(2), h.a.mangaByID(3)
	h.a.setNSFW([]*manga{m1, m2}, true) // 1 要写 "1"；2 已经因来源算，不写
	h.until("标上", func() bool { return h.a.isNSFW(m1) })
	if v, _ := h.fake.GlobalMeta(marks.NSFWMangaKey(u, 1)); v != "1" {
		t.Fatalf("作品 1 写成了 %q", v)
	}
	if _, ok := h.fake.GlobalMeta(marks.NSFWMangaKey(u, 2)); ok {
		t.Fatal("已经因来源算的也写了手动键")
	}
	h.a.setNSFW([]*manga{m2, m3}, false) // 2 写 "0" 放行；3 跟着来源本来不算，删掉手动键
	h.until("取消", func() bool { return !h.a.isNSFW(m2) && !h.a.isNSFW(m3) })
	if v, _ := h.fake.GlobalMeta(marks.NSFWMangaKey(u, 2)); v != "0" {
		t.Fatalf("作品 2 放行写成了 %q", v)
	}
	if _, ok := h.fake.GlobalMeta(marks.NSFWMangaKey(u, 3)); ok {
		t.Fatal("作品 3 的手动键没删")
	}
}

func TestNSFWFromDetailMoreMenuShowsReason(t *testing.T) {
	h := nsfwHarness(t, map[string]string{marks.NSFWCategoryKey(apitest.UserID, 1): "1"})
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click("更多操作")
	h.click("取消 NSFW（来自分类）")
	h.until("单独放行", func() bool {
		v, _ := h.fake.GlobalMeta(marks.NSFWMangaKey(apitest.UserID, 1))
		return v == "0" && !h.a.isNSFW(h.a.mangaByID(1))
	})
	h.click("更多操作")
	if !h.tt.HasText("标为 NSFW") {
		t.Fatalf("放行后菜单不对：%q", h.tt.Texts())
	}
}

func TestNSFWSettingsToggleCategoryAndSource(t *testing.T) {
	h := nsfwHarness(t, nil)
	h.openSettings("外观")
	h.until("来源列表", func() bool { return h.tt.HasText("整个来源视为 NSFW") })
	h.tt.Wheel(600, 400, 0, 300) // 隐私在外观下面
	h.tt.Frame()
	h.clickSettingControl("列表里模糊 NSFW 封面")
	if h.a.cfg.nsfwBlur() {
		t.Fatal("模糊开关没关上")
	}
	h.tt.Wheel(600, 400, 0, 2000)
	h.tt.Frame()
	h.clickSettingControl("在追")
	h.until("分类标上", func() bool {
		v, _ := h.fake.GlobalMeta(marks.NSFWCategoryKey(apitest.UserID, 1))
		return v == "1" && h.a.isNSFW(h.a.mangaByID(1))
	})
	h.clickSettingControl("MangaHarbor")
	h.until("来源标上", func() bool {
		v, _ := h.fake.GlobalMeta(marks.NSFWSourceKey(apitest.UserID, "3"))
		return v == "1" && h.a.isNSFW(h.a.mangaByID(2))
	})
	h.clickSettingControl("在追")
	h.until("分类取消", func() bool {
		_, ok := h.fake.GlobalMeta(marks.NSFWCategoryKey(apitest.UserID, 1))
		return !ok
	})
}

// 图源里搜到的、不在书库的作品，整个图源标了 NSFW 也算。
func TestNSFWWholeSourceCoversStrays(t *testing.T) {
	h := nsfwHarness(t, map[string]string{marks.NSFWSourceKey(apitest.UserID, "5"): "1"})
	m := h.a.strayFrom(h.a.mangaRef(777, "图源里的作品", ""), "5")
	if !h.a.nsfwBlurred(m) {
		t.Fatal("整个图源标了，图源里的作品没模糊")
	}
}

// 书库底部「最近在读」条一直露着，NSFW 的封面也要模糊（Codex 审核指出）。
func TestNSFWBlursNowReadingThumbnail(t *testing.T) {
	// 假作品 3 是最近读的那部
	h := nsfwHarness(t, map[string]string{marks.NSFWMangaKey(apitest.UserID, 3): "1"})
	h.until("封面", h.coversLoaded)
	h.tt.Frame()
	if !h.tt.HasText("最近在读") || !h.a.nsfwBlurred(h.a.mangaByID(3)) {
		t.Fatal("最近在读条或判定不对")
	}
	// 渲染出来的缩略图要是模糊过的：比对开关前后同一块像素
	r, ok := h.tt.Find("打开 虚构作品 3 的详情")
	if !ok {
		t.Fatal("找不到最近在读条")
	}
	px := func() any { return h.tt.Image().At(int(r.X+20), int(r.Y+r.H/2)) }
	blurred := px()
	h.a.nsfwRevealed = true
	h.tt.Frame()
	if px() == blurred {
		t.Fatal("最近在读的缩略图没有模糊")
	}
}

// 历史里不在书库的作品，也要按图源判定（Codex 审核指出）。
func TestNSFWHistoryStrayFollowsSource(t *testing.T) {
	h := historyHarness(t, func(f *apitest.Server) { f.SetGlobalMeta(marks.NSFWSourceKey(apitest.UserID, "3"), "1") })
	h.until("标记", func() bool { return h.a.marksReady(marks.NSFW) })
	// 假作品 2 在图源 3；从书库里拿掉，只剩历史里的那份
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

// 标记还没读到时不知道哪部算，先全部模糊，不先露出来（Codex 审核指出）。
func TestNSFWBlursEverythingUntilMarksLoad(t *testing.T) {
	h := nsfwHarness(t, nil)
	m1 := h.a.mangaByID(1)
	if h.a.nsfwBlurred(m1) {
		t.Fatal("读到标记后没标的也模糊了")
	}
	h.a.marks.loads[marks.NSFW].ok = false // 当作还没读到或读失败
	if !h.a.nsfwBlurred(m1) {
		t.Fatal("没读到标记时封面露出来了")
	}
	h.a.nsfwRevealed = true
	if h.a.nsfwBlurred(m1) {
		t.Fatal("临时全显时还模糊")
	}
	h.a.nsfwRevealed, h.a.marks.noUser = false, true
	if h.a.nsfwBlurred(m1) {
		t.Fatal("取不到账号、标记用不了时不该全部模糊")
	}
}
