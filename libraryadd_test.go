//go:build mygo1pending

package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

func addHarness(t *testing.T, title string) (*harness, *manga) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	fresh := apitest.FakeManga(602)
	fresh.Title = title
	h.fake.SetManga(602, fresh)
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	m := h.a.mangaRef(602, title, "")
	h.a.openDetailFrom(m, sectionLib)
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h, m
}

func TestDetailAddWithoutSameTitleWritesDirectly(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.click(zh.LibraryAddToLibrary())
	h.until("入库完成", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	h.settle()
	if !h.tt.HasText(zh.DetailInLibrary()) || h.tt.HasText(zh.LibrarySameTitleTitle()) || h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatalf("没有同名时应直接写入一次并变成「在书库」；界面 %q", h.tt.Texts())
	}
}

func TestDetailAddSameTitleSheetConfirmAndCancel(t *testing.T) {
	h, m := addHarness(t, "虚构作品１")
	h.click(zh.LibraryAddToLibrary())
	h.until("同名面板", func() bool { return h.tt.HasText(zh.LibrarySameTitleTitle()) })
	if h.fake.Requests("AddLibraryManga") != 0 || !h.tt.HasText("虚构作品 1") {
		t.Fatal("同名面板弹出前就写了服务端，或没列出已有的那一部")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("关面板", func() bool { return h.a.libraryAdd == nil && !h.tt.HasText(zh.LibrarySameTitleTitle()) })
	if h.fake.Requests("AddLibraryManga") != 0 || h.a.inLibrary(m) {
		t.Fatal("Esc 关掉同名面板后仍加入了书库")
	}
	h.click(zh.LibraryAddToLibrary())
	h.until("再开同名面板", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) })
	h.click(zh.LibraryOnlyAddToLibrary())
	h.until("入库完成", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	if h.fake.Requests("AddLibraryManga") != 1 || h.a.mangaByID(1) == nil {
		t.Fatal("只加入书库应写入一次且保留旧版本")
	}
}

func TestDetailAddFailureShowsRetryUnderButton(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryAddToLibrary())
	h.until("失败行", func() bool { return h.tt.HasText(zh.LibraryRetry()) && h.tt.HasText(zh.LibraryCancel()) })
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryRetry())
	h.until("重试成功", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	if h.tt.HasText(zh.LibraryCancel()) {
		t.Fatal("成功后失败行还在")
	}
}

func TestDetailAddFailureCanBeDismissed(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryAddToLibrary())
	h.until("失败行", func() bool { return h.tt.HasText(zh.LibraryCancel()) })
	h.click(zh.LibraryCancel())
	h.until("放下", func() bool { return h.a.libraryAdd == nil && !h.tt.HasText(zh.LibraryCancel()) })
	if h.a.inLibrary(m) {
		t.Fatal("放下失败后却显示在书库")
	}
}

// 导出截图对照设计稿：SUKIMI_UI_ARTIFACTS=目录 go test -run Visual
func saveShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h.settle()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, h.tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestLibraryAddVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h, _ := addHarness(t, "虚构作品１")
	h.click(zh.LibraryAddToLibrary())
	h.until("同名面板", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) })
	saveShot(t, h, "library-add-same-title.png")
	h.tt.Key(0, ui.KeyEscape)
	h.until("关面板", func() bool { return h.a.libraryAdd == nil })
	h.fake.SetFailWrites(true)
	h.a.detail.m.title = "虚构新作"
	h.fake.SetManga(1, apitest.FakeManga(1))
	h.click(zh.LibraryAddToLibrary())
	h.until("面板或失败", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) || h.tt.HasText(zh.LibraryCancel()) })
	if h.tt.HasText(zh.LibraryOnlyAddToLibrary()) {
		h.click(zh.LibraryOnlyAddToLibrary())
		h.until("面板里失败", func() bool { return h.tt.HasText(zh.LibraryRetry()) })
	}
	saveShot(t, h, "library-add-failed.png")
}
