package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func libraryUIHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") && len(h.a.categories) > 1 })
	return h
}

func TestCategorySheetWritesEachClickAndClosesOnDone(t *testing.T) {
	h := libraryUIHarness(t)
	m := h.a.mangaByID(1)
	in := slices.Contains(m.categories, 2)
	act(func() { h.a.openCategorySheet([]int{1}) })()
	h.until("面板", func() bool {
		return h.tt.HasText(zh.LibraryCategoriesForTitle("虚构作品 1")) && h.tt.HasText("完结")
	})
	h.click("完结")
	h.until("写入", func() bool { return !h.a.libraryWriting && slices.Contains(m.categories, 2) != in })
	if h.a.catSheet == nil {
		t.Fatal("点一行后面板关掉了")
	}
	h.click("完结")
	h.until("再点改回", func() bool { return !h.a.libraryWriting && slices.Contains(m.categories, 2) == in })
	h.click(zh.LibraryDone())
	h.until("关面板", func() bool {
		return h.a.catSheet == nil && !h.tt.HasText(zh.LibraryCategoriesForTitle("虚构作品 1"))
	})
}

func TestCategorySheetFailureRetriesSameWrite(t *testing.T) {
	h := libraryUIHarness(t)
	m := h.a.mangaByID(1)
	in := slices.Contains(m.categories, 1)
	act(func() { h.a.openCategorySheet([]int{1}) })()
	h.until("面板", func() bool {
		return h.tt.HasText(zh.LibraryCategoriesForTitle("虚构作品 1")) && h.tt.HasExactText("在追")
	})
	h.fake.SetFailWrites(true)
	h.click("在追")
	h.until("失败", func() bool { return h.tt.HasText(zh.LibraryCategoryChangeFailed("在追")) })
	if n := h.failures(); n != 0 {
		t.Fatalf("面板开着时失败又在底部说了一遍：%d 条", n)
	}
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryRetry())
	h.until("重试成功", func() bool {
		return slices.Contains(m.categories, 1) != in && !h.tt.HasText(zh.LibraryCategoryChangeFailed("在追"))
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc 关面板", func() bool { return h.a.catSheet == nil })
}

func TestCategorySheetFromPickBarCoversSeveral(t *testing.T) {
	h := libraryUIHarness(t)
	act(func() { h.a.togglePicking() })()
	act(func() { h.a.picked = map[int]bool{1: true, 2: true} })()
	h.tt.Frame()
	h.click(zh.LibraryBulkEditCategories())
	h.until("多部面板", func() bool { return h.tt.HasText(zh.LibraryEditCategoriesCount(2)) })
}

func TestFirstCloseAsksOnceAndRemembers(t *testing.T) {
	h := libraryUIHarness(t)
	f := &fakeShell{}
	f.install(h.a)
	h.a.cfg.OnClose = ""
	if h.a.allowClose() {
		t.Fatal("没问过就关了窗口")
	}
	h.until("问", func() bool { return h.tt.HasText(zh.CloseWindowPrompt()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc 不选", func() bool { return h.a.closeAsk == nil })
	if h.a.cfg.OnClose != "" || f.hidden != 0 || f.quits != 0 {
		t.Fatal("Esc 应当等于没关窗口")
	}
	h.a.allowClose()
	h.until("再问", func() bool { return h.tt.HasText(zh.CloseQuitSukimi()) })
	// 问着的时候又要关（Windows 反复发 WM_CLOSE）：取消后还能再问
	h.a.allowClose()
	h.click(zh.CommonCancel())
	h.until("取消", func() bool { return h.a.closeAsk == nil && !h.tt.HasText(zh.CloseWindowPrompt()) })
	h.a.allowClose()
	h.until("取消后再问", func() bool { return h.tt.HasText(zh.CloseQuitSukimi()) })
	h.click(zh.CloseQuitSukimi())
	h.tt.Frame()
	h.click(zh.AppTrayQuit())
	h.until("退出", func() bool { return f.quits == 1 })
	if h.a.cfg.OnClose != "quit" || loadConfig(filepath.Dir(h.a.cfg.path)).OnClose != "quit" {
		t.Fatal("选的关闭方式没记下来")
	}
	if !h.a.allowClose() {
		t.Fatal("记下退出后关窗口不该再问")
	}
}

func TestCategorySheetVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := libraryUIHarness(t)
	h.a.mangaByID(2).categories = []int{1}
	h.a.openCategorySheet([]int{1, 2})
	h.until("面板", func() bool { return h.tt.HasText("完结") })
	saveShot(t, h, "category-sheet.png")
	h.a.catSheet = nil
	h.a.cfg.OnClose = ""
	h.a.allowClose()
	h.until("问", func() bool { return h.tt.HasText(zh.CloseQuitSukimi()) })
	saveShot(t, h, "close-prompt.png")
}
