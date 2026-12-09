package main

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

func TestReaderEnglishLocale(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.tt.SetLocale("en")
	h.until("英文阅读器文字", func() bool {
		return h.tt.HasText("Back") &&
			h.tt.HasText("Chapters") &&
			h.tt.HasText("Previous chapter") &&
			h.tt.HasText("Next chapter") &&
			h.tt.HasText("Preload 3 pages")
	})
	if !h.tt.HasText("虚构作品 2") || !h.tt.HasText("第 1 话") {
		t.Fatalf("书名或章节名被翻译了：%q", h.tt.Texts())
	}

	h.click("Reader settings")
	h.until("英文阅读设置", func() bool {
		return h.tt.HasText("Reader settings") &&
			h.tt.HasText("Save this page") &&
			h.tt.HasText("Two-page view") &&
			h.tt.HasText("Zoom fit") &&
			h.tt.HasText("Page processing")
	})
}

func TestReaderEnglishPluralsAndErrors(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.shell.locale = func() string { return "en" }
	m := h.a.messages()

	if got := m.ReaderPreload(1); got != "Preload 1 page" {
		t.Fatalf("预加载单数：%q", got)
	}
	if got := m.ReaderPreload(3); got != "Preload 3 pages" {
		t.Fatalf("预加载复数：%q", got)
	}
	if got := m.ReaderPagesSaved(2); got != "Saved 2 pages" {
		t.Fatalf("保存页数复数：%q", got)
	}
	if got := m.ReaderMetaRemembered(2); got != "Remembered settings for 2 manga" {
		t.Fatalf("记住作品数：%q", got)
	}
	if got := m.ReaderProgressSaveFailed("timeout"); got != "Could not save progress: timeout" {
		t.Fatalf("进度错误：%q", got)
	}
	if got := readerLoadMessage(m, errReaderNoPages); got != "This chapter has no pages." {
		t.Fatalf("空章节错误：%q", got)
	}
	if got := readerLoadMessage(m, errors.New("boom")); got != "Could not load pages: boom" {
		t.Fatalf("页面错误：%q", got)
	}
	if got := m.ReaderSaveName("Example Manga", "Chapter 2", 7); got != "Example Manga Chapter 2 page 7" {
		t.Fatalf("保存文件名：%q", got)
	}
	iso := make([]byte, 12)
	copy(iso[4:], "ftypavif")
	if got := readerMediaFormat(m, sniff(iso)); got != "ISO media, brand avif" {
		t.Fatalf("图片格式：%q", got)
	}
}

func TestReaderEnglishSaveDialog(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.tt.SetLocale("en")
	h.a.shell.locale = func() string { return "en" }
	// 对话框在后台协程里调，选项经通道交回
	opened := make(chan mygo.SaveDialogOptions, 1)
	h.a.shell.saveCover = func(o mygo.SaveDialogOptions) (string, error) {
		opened <- o
		return "", nil
	}

	h.click("Reader settings")
	h.click("Save this page")
	var asked mygo.SaveDialogOptions
	h.until("英文保存对话框", func() bool {
		select {
		case asked = <-opened:
		default:
		}
		return asked.Title != ""
	})

	if asked.Title != "Save page 1 to computer" || asked.ButtonLabel != "Save" {
		t.Fatalf("保存对话框文字：%q, %q", asked.Title, asked.ButtonLabel)
	}
	if len(asked.Filters) != 1 || asked.Filters[0].Name != "Images" {
		t.Fatalf("图片筛选文字：%+v", asked.Filters)
	}
	if filepath.Base(asked.DefaultPath) != "虚构作品 2 第 1 话 page 1.png" {
		t.Fatalf("默认文件名：%q", asked.DefaultPath)
	}
}

func TestReaderEnglishEmptyError(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, 0
	h.connect()
	h.tt.SetLocale("en")
	h.a.shell.locale = func() string { return "en" }
	h.openReader("虚构作品 2", "第 1 话 · Read")
	h.until("英文空章节提示", func() bool { return h.tt.HasText(h.a.messages().ReaderNoPages()) })
	if !h.tt.HasText("This chapter has no pages.") {
		t.Fatalf("空章节没有英文提示：%q", h.tt.Texts())
	}
}
