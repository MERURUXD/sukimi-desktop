package main

import (
	"os"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/egoist/mygo/ui"
)

func openSettingsTab(h *harness, id string) {
	h.t.Helper()
	h.a.section, h.a.settingsTab = sectionSettings, id
	h.tt.Frame()
}

func hoverRow(h *harness, text string) {
	h.t.Helper()
	r, ok := h.tt.Find(text)
	if !ok {
		h.t.Fatalf("没有 %q；界面文字 %q", text, h.tt.Texts())
	}
	h.tt.Move(r.X+r.W/2, r.Y+r.H/2)
	h.tt.Frame()
}

func TestCategorySettingsCreateRenameMoveToggleDelete(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "library")
	h.until("分类列表", func() bool {
		return h.tt.HasText("默认") && h.tt.HasText("在追") && h.tt.HasText("完结") && h.tt.HasText("新分类名")
	})
	h.typeInto("新分类名", "稍后读")
	h.click("新建")
	h.until("新建", func() bool { return h.tt.HasText("稍后读") && h.a.drafts.newCat == "" })

	hoverRow(h, "稍后读")
	h.click("给「稍后读」改名")
	h.until("改名框", func() bool { return h.a.drafts.renameID != 0 })
	h.a.drafts.rename = "以后再读"
	h.click("保存")
	h.until("改名", func() bool { return h.tt.HasText("以后再读") && h.a.drafts.renameID == 0 })

	hoverRow(h, "完结")
	h.click("把「完结」往上挪")
	h.until("上挪", func() bool {
		ids := categoryVisibleIDs(h.a.categoryManager)
		return slices.Index(ids, 2) < slices.Index(ids, 1)
	})

	h.click("「在追」检查更新")
	h.until("不检查更新", func() bool {
		k := h.a.categoryManager.find(1)
		return k.includeInUpdate == api.IncludeOrExcludeExclude && h.tt.HasText("不检查更新")
	})

	hoverRow(h, "以后再读")
	h.click("删除「以后再读」")
	h.until("确认", func() bool { return h.tt.HasText("删除「以后再读」？") })
	h.click("删除")
	h.until("删除", func() bool { return !h.tt.HasText("以后再读") && h.a.categoryManager.action == categoryIdle })
	if h.a.message != "" {
		t.Fatalf("分栏里做的事又在页顶说了：%q", h.a.message)
	}
}

func TestCategorySettingsFailureStaysInline(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.SetLocale("en")
	openSettingsTab(h, "library")
	h.until("分类列表", func() bool { return h.tt.HasText("在追") })
	h.fake.SetFailWrites(true)
	h.click("Check “在追” for updates")
	h.until("失败", func() bool {
		return h.a.categoryManager.action == categoryIdle && h.a.categoryManager.actionProblem
	})
	h.tt.Frame()
	if !h.tt.HasText(h.a.categoryManager.actionText) || h.a.message != "" {
		t.Fatalf("失败应当只在分栏里说；页顶 %q，界面 %q", h.a.message, h.tt.Texts())
	}
	h.fake.SetFailWrites(false)
	h.click("Check “在追” for updates")
	h.until("重试成功", func() bool {
		k := h.a.categoryManager.find(1)
		return h.a.categoryManager.action == categoryIdle && k.includeInUpdate == api.IncludeOrExcludeExclude
	})
	m := h.a.categoryManager
	if m.actionProblem || m.actionText == "" || h.tt.HasText(m.actionText) || h.a.message != "" {
		t.Fatalf("英文成功提示不应显示为错误；页顶 %q，界面 %q", h.a.message, h.tt.Texts())
	}
	hoverRow(h, "完结")
	h.click("Rename “完结”")
	h.until("改名框", func() bool { return h.a.drafts.renameID == 2 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc 取消改名", func() bool { return h.a.drafts.renameID == 0 && h.a.section == sectionSettings })
}

func TestExtensionSettingsAddAndRemove(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "sources")
	h.until("仓库列表", func() bool { return h.tt.HasText("虚构主仓库") && h.tt.HasText("旧格式") })
	h.typeInto("扩展仓库地址", "不是地址")
	h.click("添加")
	h.until("地址不对", func() bool { return h.tt.HasText("请输入有效的 HTTP 或 HTTPS 扩展仓库地址") })
	h.a.drafts.repo = ""
	h.typeInto("扩展仓库地址", "https://extensions.example.test/new/index.min.json")
	h.click("添加")
	h.until("添加", func() bool { return h.tt.HasText("虚构新仓库") && h.a.drafts.repo == "" })
	h.click("移除仓库「虚构旧仓库」")
	h.until("确认", func() bool {
		return h.tt.HasText("移除「虚构旧仓库」？") && h.tt.HasText("已安装的扩展不会被卸载")
	})
	h.click("移除")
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
		return h.tt.HasText("Bangumi") && h.tt.HasText("AniList") && h.tt.HasText("登录已过期，到网页版重新登录")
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
	h.click("给「完结」改名")
	h.until("改名框", func() bool { return h.a.drafts.renameID == 2 })
	saveShot(t, h, "settings-library-rename.png")
	h.click("取消")
	hoverRow(h, "在追")
	h.click("删除「在追」")
	h.until("确认", func() bool { return h.tt.HasText("删除「在追」？") })
	saveShot(t, h, "settings-library-delete.png")
	h.click("取消")
	openSettingsTab(h, "sources")
	h.until("仓库列表", func() bool { return h.tt.HasText("虚构主仓库") })
	saveShot(t, h, "settings-sources.png")
	h.click("移除仓库「虚构旧仓库」")
	h.until("确认", func() bool { return h.tt.HasText("移除「虚构旧仓库」？") })
	saveShot(t, h, "settings-sources-remove.png")
	openSettingsTab(h, "tracking")
	h.until("追踪网站", func() bool { return h.tt.HasText("AniList") })
	saveShot(t, h, "settings-tracking.png")
}
