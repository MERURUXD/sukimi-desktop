package app

import (
	"os"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func openSettingsTab(h *harness, id string) {
	h.t.Helper()
	h.a.section, h.a.settingsTab = sectionSettings, id
	touch()
	h.tt.Frame()
}

func hoverRow(h *harness, text string) {
	h.t.Helper()
	r, ok := h.tt.Find(text)
	if !ok {
		h.t.Fatalf("没有 %q；界面文字 %q", text, h.tt.Texts())
	}
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.tt.Frame()
}

func TestCategorySettingsCreateRenameMoveToggleDelete(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "library")
	h.until("分类列表", func() bool {
		return h.tt.HasText(zh.SettingsDefault()) && h.tt.HasText("在追") && h.tt.HasText("完结") && h.tt.HasText(zh.SettingsNewCategoryName())
	})
	h.typeInto(zh.SettingsNewCategoryName(), "稍后读")
	h.click(zh.SettingsCategoryCreate())
	h.until("新建", func() bool { return h.tt.HasText("稍后读") && h.a.drafts.newCat == "" })

	hoverRow(h, "稍后读")
	h.click(zh.SettingsRenameCategory("稍后读"))
	h.until("改名框", func() bool { return h.a.drafts.renameID != 0 })
	h.a.drafts.rename = "以后再读"
	h.click(zh.SettingsActionSave())
	h.until("改名", func() bool { return h.tt.HasText("以后再读") && h.a.drafts.renameID == 0 })

	hoverRow(h, "完结")
	h.click(zh.SettingsMoveCategoryUp("完结"))
	h.until("上挪", func() bool {
		ids := categoryVisibleIDs(h.a.categoryManager)
		return slices.Index(ids, 2) < slices.Index(ids, 1)
	})

	h.click(zh.SettingsCheckCategoryUpdates("在追"))
	h.until("不检查更新", func() bool {
		k := h.a.categoryManager.find(1)
		return k.includeInUpdate == backend.InclusionExclude && h.tt.HasText(zh.SettingsNoUpdateSuffix())
	})

	hoverRow(h, "以后再读")
	h.click(zh.SettingsDeleteCategory("以后再读"))
	h.until("确认", func() bool { return h.tt.HasText(zh.SettingsCategoryDeletePrompt("以后再读")) })
	h.click(zh.SettingsActionDelete())
	h.until("删除", func() bool { return !h.tt.HasText("以后再读") && h.a.categoryManager.action == categoryIdle })
	if n := h.failures(); n != 0 || h.tt.HasText(h.a.categoryManager.actionStatus.text(zh)) {
		t.Fatalf("分栏里做的事又在底部说了：%d 条失败，界面 %q", n, h.tt.Texts())
	}
}

func TestCategorySettingsFailureStaysInline(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.SetLocale("en")
	en := locales.In("en")
	openSettingsTab(h, "library")
	h.until("分类列表", func() bool { return h.tt.HasText("在追") })
	h.fake.SetFailWrites(true)
	h.click(en.SettingsCheckCategoryUpdates("在追"))
	h.until("失败", func() bool {
		return h.a.categoryManager.action == categoryIdle && h.a.categoryManager.actionProblem
	})
	h.tt.Frame()
	if text := h.a.categoryManager.actionStatus.text(en); text == "" || !h.tt.HasExactText(text) || h.failuresIn(en) != 0 {
		t.Fatalf("失败应当只在分栏里说；界面 %q", h.tt.Texts())
	}
	h.fake.SetFailWrites(false)
	h.click(en.SettingsCheckCategoryUpdates("在追"))
	h.until("重试成功", func() bool {
		k := h.a.categoryManager.find(1)
		return h.a.categoryManager.action == categoryIdle && k.includeInUpdate == backend.InclusionExclude
	})
	m := h.a.categoryManager
	if text := m.actionStatus.text(en); m.actionProblem || text == "" || h.tt.HasText(text) || h.failuresIn(en) != 0 {
		t.Fatalf("英文成功提示不应显示为错误；界面 %q", h.tt.Texts())
	}
	hoverRow(h, "完结")
	h.click(en.SettingsRenameCategory("完结"))
	h.until("改名框", func() bool { return h.a.drafts.renameID == 2 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc 取消改名", func() bool { return h.a.drafts.renameID == 0 && h.a.section == sectionSettings })
}

func TestExtensionSettingsAddAndRemove(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "sources")
	h.until("仓库列表", func() bool { return h.tt.HasText("虚构主仓库") && h.tt.HasText(zh.SettingsExtensionLegacy()) })
	if _, ok := h.tt.Find(zh.SettingsExtensionStoreKey()); ok {
		t.Fatal("Suwayomi 下出现了仓库公钥输入框")
	}
	h.typeInto(zh.SettingsExtensionStoreAddress(), "不是地址")
	h.click(zh.SettingsActionAdd())
	h.until("地址不对", func() bool { return h.tt.HasText(zh.SettingsExtensionInvalidURL()) })
	act(func() { h.a.drafts.repo = "" })()
	h.typeInto(zh.SettingsExtensionStoreAddress(), "https://extensions.example.test/new/index.min.json")
	h.click(zh.SettingsActionAdd())
	h.until("添加", func() bool { return h.tt.HasText("虚构新仓库") && h.a.drafts.repo == "" })
	h.click(zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
	h.until("确认", func() bool {
		return h.tt.HasText(zh.SettingsRemoveExtensionPrompt("虚构旧仓库")) && h.tt.HasText(zh.SettingsRemoveExtensionHint())
	})
	h.click(zh.SettingsRemove())
	h.until("移除", func() bool {
		return !h.tt.HasText("虚构旧仓库") && h.a.extensionStores.action == extensionStoreIdle
	})
}

func TestSettingsTabReloadsWhenEnteredAgain(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "library")
	h.until("分类列表", func() bool { return h.tt.HasText("完结") })
	h.fake.SetCategories([]apitest.Category{{ID: 0, Name: "Default", Default: true}, {ID: 5, Name: "别处新建", Order: 1}})
	openSettingsTab(h, tabGeneral)
	openSettingsTab(h, "library")
	h.until("重读", func() bool { return h.tt.HasText("别处新建") })
}

func TestTrackingSettingsShowsLoginStates(t *testing.T) {
	h := libraryUIHarness(t)
	h.fake.SetTrackers(fakeTrackers)
	openSettingsTab(h, "tracking")
	h.until("追踪网站", func() bool {
		return h.tt.HasText("Bangumi") && h.tt.HasText("AniList") && h.tt.HasText(zh.SettingsTrackingExpired())
	})
}

func TestSettingsMoreVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h := libraryUIHarness(t)
	h.fake.SetTrackers(fakeTrackers)
	openSettingsTab(h, "library")
	h.until("分类列表", func() bool { return h.tt.HasText("完结") })
	hoverRow(h, "完结")
	saveShot(t, h, "settings-library.png")
	h.click(zh.SettingsRenameCategory("完结"))
	h.until("改名框", func() bool { return h.a.drafts.renameID == 2 })
	saveShot(t, h, "settings-library-rename.png")
	h.click(zh.CommonCancel())
	hoverRow(h, "在追")
	h.click(zh.SettingsDeleteCategory("在追"))
	h.until("确认", func() bool { return h.tt.HasText(zh.SettingsCategoryDeletePrompt("在追")) })
	saveShot(t, h, "settings-library-delete.png")
	h.click(zh.CommonCancel())
	openSettingsTab(h, "sources")
	h.until("仓库列表", func() bool { return h.tt.HasText("虚构主仓库") })
	saveShot(t, h, "settings-sources.png")
	h.click(zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
	h.until("确认", func() bool { return h.tt.HasText(zh.SettingsRemoveExtensionPrompt("虚构旧仓库")) })
	saveShot(t, h, "settings-sources-remove.png")
	openSettingsTab(h, "tracking")
	h.until("追踪网站", func() bool { return h.tt.HasText("AniList") })
	saveShot(t, h, "settings-tracking.png")
}
