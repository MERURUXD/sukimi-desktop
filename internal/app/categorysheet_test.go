package app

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
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && len(h.a.categories) > 1 })
	return h
}

func TestCategorySheetWritesEachClickAndClosesOnDone(t *testing.T) {
	h := libraryUIHarness(t)
	m := h.a.mangaByID(1)
	in := slices.Contains(m.categories, 2)
	act(func() { h.a.openCategorySheet([]int{1}) })()
	h.until("panel", func() bool {
		return h.tt.HasText(zh.LibraryCategoriesForTitle("虚构作品 1")) && h.tt.HasText("完结")
	})
	h.click("完结")
	h.until("write completion", func() bool { return !h.a.libraryWriting && slices.Contains(m.categories, 2) != in })
	if h.a.catSheet == nil {
		t.Fatal("Clicking a row closed the sheet")
	}
	h.click("完结")
	h.until("second click restores the original state", func() bool { return !h.a.libraryWriting && slices.Contains(m.categories, 2) == in })
	h.click(zh.LibraryDone())
	h.until("panel closed", func() bool {
		return h.a.catSheet == nil && !h.tt.HasText(zh.LibraryCategoriesForTitle("虚构作品 1"))
	})
}

func TestCategorySheetFailureRetriesSameWrite(t *testing.T) {
	h := libraryUIHarness(t)
	m := h.a.mangaByID(1)
	in := slices.Contains(m.categories, 1)
	act(func() { h.a.openCategorySheet([]int{1}) })()
	h.until("panel", func() bool {
		return h.tt.HasText(zh.LibraryCategoriesForTitle("虚构作品 1")) && h.tt.HasExactText("在追")
	})
	h.fake.SetFailWrites(true)
	h.click("在追")
	h.until("failure", func() bool { return h.tt.HasText(zh.LibraryCategoryChangeFailed("在追")) })
	if n := h.failures(); n != 0 {
		t.Fatalf("The failure was also reported in %d footer notifications while the sheet was open", n)
	}
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryRetry())
	h.until("retry success", func() bool {
		return slices.Contains(m.categories, 1) != in && !h.tt.HasText(zh.LibraryCategoryChangeFailed("在追"))
	})
	h.tt.Key(0, ui.KeyEscape)
	h.until("Sheet dismissed with Esc", func() bool { return h.a.catSheet == nil })
}

func TestCloseAsksInsideReader(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	f := &fakeShell{}
	f.install(h.a)
	h.a.cfg.OnClose = ""
	if h.a.allowClose() {
		t.Fatal("The window closed before asking what to do")
	}
	h.until("confirmation prompt over the reader", func() bool { return h.tt.HasText(zh.CloseWindowPrompt()) })
	if h.a.screen != screenReader {
		t.Fatal("Asking about the close behavior should not leave the reader")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("Escape dismisses the prompt", func() bool { return h.a.closeAsk == nil && !h.tt.HasText(zh.CloseWindowPrompt()) })
	if h.a.screen != screenReader {
		t.Fatal("Escape on the prompt should not also close the reader")
	}
}

func TestCategorySheetFromPickBarCoversSeveral(t *testing.T) {
	h := libraryUIHarness(t)
	act(func() { h.a.togglePicking() })()
	act(func() { h.a.picked = map[int]bool{1: true, 2: true} })()
	h.tt.Frame()
	h.click(zh.LibraryBulkEditCategories())
	h.until("multi-title panel", func() bool { return h.tt.HasText(zh.LibraryEditCategoriesCount(2)) })
}

func TestFirstCloseAsksOnceAndRemembers(t *testing.T) {
	h := libraryUIHarness(t)
	f := &fakeShell{}
	f.install(h.a)
	h.a.cfg.OnClose = ""
	if h.a.allowClose() {
		t.Fatal("The window closed before asking what to do")
	}
	h.until("confirmation prompt", func() bool { return h.tt.HasText(zh.CloseWindowPrompt()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Escape dismisses without a choice", func() bool { return h.a.closeAsk == nil })
	if h.a.cfg.OnClose != "" || f.hidden != 0 || f.quits != 0 {
		t.Fatal("Esc should leave the window open")
	}
	h.a.allowClose()
	h.until("confirmation opens again", func() bool { return h.tt.HasText(zh.CloseQuitSukimi()) })
	// A close request can recur while confirmation is open (repeated WM_CLOSE on Windows). After cancellation, a new request can prompt again.
	h.a.allowClose()
	h.click(zh.CommonCancel())
	h.until("cancellation", func() bool { return h.a.closeAsk == nil && !h.tt.HasText(zh.CloseWindowPrompt()) })
	h.a.allowClose()
	h.until("confirmation reopens after cancellation", func() bool { return h.tt.HasText(zh.CloseQuitSukimi()) })
	h.click(zh.CloseQuitSukimi())
	h.tt.Frame()
	h.click(zh.AppTrayQuit())
	h.until("exit", func() bool { return f.quits == 1 })
	if h.a.cfg.OnClose != "quit" || loadConfig(filepath.Dir(h.a.cfg.path)).OnClose != "quit" {
		t.Fatal("The chosen close behavior was not remembered")
	}
	if !h.a.allowClose() {
		t.Fatal("Closing the window should not ask again after remembering the quit choice")
	}
}

func TestCategorySheetVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := libraryUIHarness(t)
	h.a.mangaByID(2).categories = []int{1}
	h.a.openCategorySheet([]int{1, 2})
	h.until("panel", func() bool { return h.tt.HasText("完结") })
	saveShot(t, h, "category-sheet.png")
	h.a.catSheet = nil
	h.a.cfg.OnClose = ""
	h.a.allowClose()
	h.until("confirmation prompt", func() bool { return h.tt.HasText(zh.CloseQuitSukimi()) })
	saveShot(t, h, "close-prompt.png")
}
