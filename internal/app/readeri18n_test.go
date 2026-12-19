package app

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
)

func TestReaderEnglishLocale(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.SetLocale("en")
	h.until("English reader toolbar", func() bool {
		return h.tt.HasText("Back") &&
			h.tt.HasText("Chapters") &&
			h.tt.HasText("Previous chapter") &&
			h.tt.HasText("Next chapter") &&
			h.tt.HasText("Preload 3 pages")
	})
	if !h.tt.HasText("虚构作品 2") || !h.tt.HasText("第 1 话") {
		t.Fatalf("fixture title or chapter was translated: %q", h.tt.Texts())
	}

	h.click(locales.In("en").ReaderSettings())
	h.until("English reader settings", func() bool {
		return h.tt.HasText("Reader settings") &&
			h.tt.HasText("Save this page") &&
			h.tt.HasText("Two-page view") &&
			h.tt.HasText("Zoom fit") &&
			h.tt.HasText("Picture")
	})
}

func TestReaderEnglishPluralsAndErrors(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.shell.locale = func() string { return "en" }
	m := h.a.messages()

	if got := m.ReaderPreload(1); got != "Preload 1 page" {
		t.Fatalf("singular preload: %q", got)
	}
	if got := m.ReaderPreload(3); got != "Preload 3 pages" {
		t.Fatalf("plural preload: %q", got)
	}
	if got := m.ReaderPagesSaved(2); got != "Saved 2 pages" {
		t.Fatalf("plural saved-page count: %q", got)
	}
	if got := m.ReaderMetaRemembered(2); got != "2 titles have their own settings" {
		t.Fatalf("remembered manga count: %q", got)
	}
	if got := m.ReaderProgressSaveFailed("timeout"); got != "Could not save progress: timeout" {
		t.Fatalf("save-progress error: %q", got)
	}
	if got := readerLoadMessage(m, errReaderNoPages); got != "This chapter has no pages." {
		t.Fatalf("empty chapter error: %q", got)
	}
	if got := readerLoadMessage(m, errors.New("boom")); got != "Could not load pages: boom" {
		t.Fatalf("page-loading error: %q", got)
	}
	if got := m.ReaderSaveName("Example Manga", "Chapter 2", 7); got != "Example Manga Chapter 2 page 7" {
		t.Fatalf("suggested filename: %q", got)
	}
	iso := make([]byte, 12)
	copy(iso[4:], "ftypavif")
	if got := readerMediaFormat(m, sniff(iso)); got != "ISO media, brand avif" {
		t.Fatalf("image format: %q", got)
	}
}

func TestReaderEnglishSaveDialog(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.SetLocale("en")
	h.a.shell.locale = func() string { return "en" }
	// The background dialog callback returns its options over this channel.
	opened := make(chan mygo.SaveDialogOptions, 1)
	h.a.shell.saveCover = func(o mygo.SaveDialogOptions) (string, error) {
		opened <- o
		return "", nil
	}

	en := locales.In("en")
	h.click(en.ReaderSettings())
	h.click(en.ReaderSavePage())
	var asked mygo.SaveDialogOptions
	h.until("English save dialog", func() bool {
		select {
		case asked = <-opened:
		default:
		}
		return asked.Title != ""
	})

	if asked.Title != "Save page 1 to computer" || asked.ButtonLabel != "Save" {
		t.Fatalf("save dialog title and button: %q, %q", asked.Title, asked.ButtonLabel)
	}
	if len(asked.Filters) != 1 || asked.Filters[0].Name != "Images" {
		t.Fatalf("image filter label: %+v", asked.Filters)
	}
	if filepath.Base(asked.DefaultPath) != "虚构作品 2 第 1 话 page 1.png" {
		t.Fatalf("default filename: %q", asked.DefaultPath)
	}
}

func TestReaderEnglishEmptyError(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 1, 0
	h.connect()
	h.tt.SetLocale("en")
	h.a.shell.locale = func() string { return "en" }
	en := locales.In("en")
	h.openReader("虚构作品 2", en.DetailChapterRowProgress("第 1 话", en.DetailRead()))
	h.until("English empty-chapter notice", func() bool { return h.tt.HasText("This chapter has no pages.") })
}
