//go:build mygo1pending

package main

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
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") && h.a.mangaByID(1) != nil })
	return h
}

func openMigrationPreview(t *testing.T, h *harness) *migrationSheet {
	t.Helper()
	h.a.openMigration(h.a.mangaByID(1))
	h.until("找候选", func() bool {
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
	h.until("迁移预览", func() bool { return h.tt.HasText(zh.MigrationUiTransfer()) || h.tt.HasText(zh.MigrationUiOriginal()) })
	return s
}

func TestMigrationSheetPreviewAndMigrate(t *testing.T) {
	h := migrationSheetHarness(t)
	s := openMigrationPreview(t, h)
	if s.to == nil || h.a.migration == nil || h.a.migration.phase != migrationReady {
		t.Fatal("选中一部后没有读出预览")
	}
	h.click(zh.MigrationUiKeepBoth())
	if !s.options.keepOld {
		t.Fatal("没有选上保留旧的那部")
	}
	h.click(zh.MigrationUiStart())
	h.until("迁移完成", func() bool { return h.a.migration.phase == migrationDone && h.tt.HasText(zh.MigrationUiOpenTarget()) })
	if h.a.mangaByID(1) == nil {
		t.Fatal("选了两部都留着，旧的却被移出书库")
	}
	h.click(zh.MigrationUiOpenTarget())
	h.until("打开新的", func() bool { return h.a.migSheet == nil && h.a.detail != nil && h.a.detail.m.id == 4 })
}

func TestMigrationSheetCancelDropsPreview(t *testing.T) {
	h := migrationSheetHarness(t)
	openMigrationPreview(t, h)
	h.click(zh.MigrationUiChooseDifferent())
	h.until("回到候选", func() bool {
		return h.a.migSheet.to == nil && h.a.migration == nil && h.tt.HasText(zh.MigrationUiIncludeLanguages())
	})
	h.click(zh.MigrationUiClosePanel())
	h.until("关掉", func() bool { return h.a.migSheet == nil && h.a.migrationSearch == nil })
}

func TestMigrationSheetFromSameTitle(t *testing.T) {
	h := migrationSheetHarness(t)
	h.a.openMigrationTo(h.a.mangaByID(1), h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("迁移预览", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
	if h.tt.HasText(zh.MigrationUiIncludeLanguages()) || hasLabel(h, zh.MigrationUiChooseDifferent()) || h.a.migrationSearch != nil {
		t.Fatal("同名提示进来的应直接看预览，不能换一部")
	}
}

func TestMigrationSheetDeleteDownloadsIsCheckbox(t *testing.T) {
	h := migrationSheetHarness(t)
	h.fake.SetDownloaded(1001, true)
	s := openMigrationPreview(t, h)
	label := zh.MigrationUiDeleteDownloads(1)
	h.until("删下载选项", func() bool { return h.tt.HasText(label) })
	if _, ok := h.tt.AccessByRole(ui.RoleCheckBox, label); !ok {
		t.Fatalf("「%s」应是勾选框", label)
	}
	h.click(label)
	if !s.options.deleteDownloads {
		t.Fatal("勾上后没有记下要删下载")
	}
	if h.fake.Requests("DeleteDownloads") != 0 {
		t.Fatal("还没点迁移就删了下载")
	}
	saveShot(t, h, "migrate-delete-downloads.png")
	h.click(label)
	if s.options.deleteDownloads {
		t.Fatal("再点一下没有取消")
	}
}

func TestMigrationSheetVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := migrationSheetHarness(t)
	h.tt.SetDark(true)
	h.a.openMigration(h.a.mangaByID(1))
	h.until("找候选", func() bool { s := h.a.migrationSearch; return s != nil && !s.srcState.loading })
	saveShot(t, h, "migrate-search.png")
	h.a.pickMigrationTarget(h.a.migSheet, h.a.mangaRef(4, "虚构作品 4", ""))
	h.until("迁移预览", func() bool { return h.tt.HasText(zh.MigrationUiOriginal()) })
	saveShot(t, h, "migrate-preview.png")
}

func TestMigrationRunningStepFollowsLanguage(t *testing.T) {
	a := &app{}
	state := &migrationState{phase: migrationRunning, step: locales.Messages.MigrationCopyBookmarks}
	sheet := &migrationSheet{from: &manga{}, to: &manga{}}
	tt := newTester(func() { a.migrationFooter(sheet, state) })
	if !tt.HasText(zh.MigrationCopyBookmarks()) {
		t.Fatalf("中文步骤未显示：%q", tt.Texts())
	}
	tt.SetLocale("en")
	if !tt.HasText("Copy bookmarks") || tt.HasText(zh.MigrationCopyBookmarks()) {
		t.Fatalf("切换语言后迁移步骤未刷新：%q", tt.Texts())
	}
}
