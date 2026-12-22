package app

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
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	m := h.a.mangaRef(602, title, "")
	h.a.openDetailFrom(m, sectionLib)
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h, m
}

func TestDetailAddWithoutSameTitleWritesDirectly(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.click(zh.LibraryAddToLibrary())
	h.until("add to library completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	h.settle()
	if h.tt.HasText(zh.LibraryAddToLibrary()) || h.tt.HasText(zh.LibrarySameTitleTitle()) || h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatalf("without a duplicate title, expected one direct write and the In Library state; visible text: %q", h.tt.Texts())
	}
}

func TestDetailAddSameTitleSheetConfirmAndCancel(t *testing.T) {
	h, m := addHarness(t, "虚构作品１")
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate title panel", func() bool { return h.tt.HasText(zh.LibrarySameTitleTitle()) })
	if h.fake.Requests("AddLibraryManga") != 0 || !h.tt.HasText("虚构作品 1") {
		t.Fatal("the server was written before the duplicate-title sheet opened, or the existing title was not listed")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("panel closed", func() bool { return h.a.libraryAdd == nil && !h.tt.HasText(zh.LibrarySameTitleTitle()) })
	if h.fake.Requests("AddLibraryManga") != 0 || h.a.inLibrary(m) {
		t.Fatal("closing the duplicate-title sheet with Esc still added the title to the library")
	}
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate-title sheet to reopen", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) })
	h.click(zh.LibraryOnlyAddToLibrary())
	h.until("add to library completed", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	if h.fake.Requests("AddLibraryManga") != 1 || h.a.mangaByID(1) == nil {
		t.Fatal("Add to Library alone should write once and keep the existing version")
	}
}

func TestDetailAddFailureShowsRetryUnderButton(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryAddToLibrary())
	h.until("failed row", func() bool { return h.tt.HasText(zh.LibraryRetry()) && h.tt.HasText(zh.LibraryCancel()) })
	h.fake.SetFailWrites(false)
	h.click(zh.LibraryRetry())
	h.until("retry success", func() bool { return h.a.inLibrary(m) && h.a.libraryAdd == nil })
	if h.tt.HasText(zh.LibraryCancel()) {
		t.Fatal("failure row remained after success")
	}
}

func TestDetailAddFailureCanBeDismissed(t *testing.T) {
	h, m := addHarness(t, "虚构新作")
	h.fake.SetFailWrites(true)
	h.click(zh.LibraryAddToLibrary())
	h.until("failed row", func() bool { return h.tt.HasText(zh.LibraryCancel()) })
	h.click(zh.LibraryCancel())
	h.until("drop", func() bool { return h.a.libraryAdd == nil && !h.tt.HasText(zh.LibraryCancel()) })
	if h.a.inLibrary(m) {
		t.Fatal("dismissing the failure showed the title as in the library")
	}
}

// Export screenshots for design comparison: SUKIMI_UI_ARTIFACTS=/path/to/output go test ./internal/app -run Visual
func saveShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("run only when exporting UI screenshots")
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
		t.Skip("run only when exporting UI screenshots")
	}
	h, _ := addHarness(t, "虚构作品１")
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate title panel", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) })
	saveShot(t, h, "library-add-same-title.png")
	h.tt.Key(0, ui.KeyEscape)
	h.until("panel closed", func() bool { return h.a.libraryAdd == nil })
	h.fake.SetFailWrites(true)
	h.a.detail.m.title = "虚构新作"
	h.fake.SetManga(1, apitest.FakeManga(1))
	h.click(zh.LibraryAddToLibrary())
	h.until("panel or failure notice", func() bool { return h.tt.HasText(zh.LibraryOnlyAddToLibrary()) || h.tt.HasText(zh.LibraryCancel()) })
	if h.tt.HasText(zh.LibraryOnlyAddToLibrary()) {
		h.click(zh.LibraryOnlyAddToLibrary())
		h.until("failure on the panel", func() bool { return h.tt.HasText(zh.LibraryRetry()) })
	}
	saveShot(t, h, "library-add-failed.png")
}
