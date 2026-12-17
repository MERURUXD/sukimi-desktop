package app

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
	"os"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func migrationSheetHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	target := apitest.FakeManga(4)
	target.Source, target.Category = 3, 2
	h.fake.SetManga(4, target)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") && h.a.mangaByID(1) != nil })
	return h
}

func openMigrationPreview(t *testing.T, h *harness) *migrationSheet {
	t.Helper()
	h.a.openMigration(h.a.mangaByID(1))
	h.until("find candidates", func() bool {
		s := h.a.migrationSearch
		if s == nil || s.srcState.loading || !h.tt.HasText(zh.MigrationUiIncludeLanguages()) {
			return false
		}
		for _, hit := range s.hits {
			if hit.state == searchWait {
				return false
			}
		}
		return true
	})
	s := h.a.migSheet
	h.a.pickMigrationTarget(s, h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiTransfer()) || h.tt.HasText(zh.MigrationUiOriginal()) })
	return s
}

func TestMigrationSheetPreviewAndMigrate(t *testing.T) {
	h := migrationSheetHarness(t)
	s := openMigrationPreview(t, h)
	if s.to == nil || h.a.migration == nil || h.a.migration.phase != migrationReady {
		t.Fatal("preview did not load after choosing a title")
	}
	h.click(zh.MigrationUiKeepBoth())
	if !s.options.keepOld {
		t.Fatal("the option to keep the original was not selected")
	}
	h.click(zh.MigrationUiStart())
	h.until("migration completed", func() bool { return h.a.migration.phase == migrationDone && h.tt.HasText(zh.MigrationUiOpenTarget()) })
	if h.a.mangaByID(1) == nil {
		t.Fatal("the original left the library even though both titles were to be kept")
	}
	h.click(zh.MigrationUiOpenTarget())
	h.until("open the new item", func() bool { return h.a.migSheet == nil && h.a.detail != nil && h.a.detail.m.id == 4 })
}

func TestMigrationSheetCancelDropsPreview(t *testing.T) {
	h := migrationSheetHarness(t)
	openMigrationPreview(t, h)
	h.click(zh.MigrationUiChooseDifferent())
	h.until("return to candidates", func() bool {
		return h.a.migSheet.to == nil && h.a.migration == nil && h.tt.HasText(zh.MigrationUiIncludeLanguages())
	})
	h.click(zh.MigrationUiClosePanel())
	h.until("closed state", func() bool { return h.a.migSheet == nil && h.a.migrationSearch == nil })
}

func TestMigrationSheetFromSameTitle(t *testing.T) {
	h := migrationSheetHarness(t)
	h.a.openMigrationTo(h.a.mangaByID(1), h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
	if h.tt.HasText(zh.MigrationUiIncludeLanguages()) || hasLabel(h, zh.MigrationUiChooseDifferent()) || h.a.migrationSearch != nil {
		t.Fatal("opening from the duplicate-title prompt should go straight to preview, without choosing another title")
	}
}

func TestMigrationSheetDeleteDownloadsIsCheckbox(t *testing.T) {
	h := migrationSheetHarness(t)
	h.fake.SetDownloaded(1001, true)
	s := openMigrationPreview(t, h)
	label := zh.MigrationUiDeleteDownloads(1)
	h.until("delete downloads option", func() bool { return h.tt.HasText(label) })
	if _, ok := h.tt.AccessByRole(ui.RoleCheckBox, label); !ok {
		t.Fatalf("%s should be a checkbox", label)
	}
	h.click(label)
	if !s.options.deleteDownloads {
		t.Fatal("checking the box did not record that downloads should be deleted")
	}
	if h.fake.Requests("DeleteDownloads") != 0 {
		t.Fatal("downloads were deleted before clicking Migrate")
	}
	saveShot(t, h, "migrate-delete-downloads.png")
	h.click(label)
	if s.options.deleteDownloads {
		t.Fatal("clicking again did not clear the selection")
	}
}

func TestMigrationSheetVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := migrationSheetHarness(t)
	h.tt.SetDark(true)
	h.a.openMigration(h.a.mangaByID(1))
	h.until("find candidates", func() bool { s := h.a.migrationSearch; return s != nil && !s.srcState.loading })
	saveShot(t, h, "migrate-search.png")
	h.a.pickMigrationTarget(h.a.migSheet, h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("migration preview", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
	saveShot(t, h, "migrate-preview.png")
}

func TestMigrationRunningStepFollowsLanguage(t *testing.T) {
	a := &app{}
	state := &migrationState{phase: migrationRunning, step: locales.Messages.MigrationCopyBookmarks}
	sheet := &migrationSheet{from: &manga{}, to: &manga{}}
	tt := newTester(func() { a.migrationFooter(sheet, state) })
	if !tt.HasText(zh.MigrationCopyBookmarks()) {
		t.Fatalf("Chinese migration step was not displayed: %q", tt.Texts())
	}
	tt.SetLocale("en")
	if !tt.HasText("Copy bookmarks") || tt.HasText(zh.MigrationCopyBookmarks()) {
		t.Fatalf("migration step did not refresh after switching languages: %q", tt.Texts())
	}
}
