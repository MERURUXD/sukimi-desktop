package app

import (
	"os"
	"slices"
	"sync/atomic"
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
		h.t.Fatalf("Did not find %q; visible text %q", text, h.tt.Texts())
	}
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.tt.Frame()
}

func TestCategorySettingsCreateRenameMoveToggleDelete(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "library")
	h.until("category list", func() bool {
		return h.tt.HasText(zh.SettingsDefault()) && h.tt.HasText("在追") && h.tt.HasText("完结") && h.tt.HasText(zh.SettingsNewCategoryName())
	})
	h.typeInto(zh.SettingsNewCategoryName(), "稍后读")
	h.click(zh.SettingsCategoryCreate())
	h.until("create", func() bool { return h.tt.HasText("稍后读") && h.a.drafts.newCat == "" })

	hoverRow(h, "稍后读")
	h.click(zh.SettingsRenameCategory("稍后读"))
	h.until("rename dialog", func() bool { return h.a.drafts.renameID != 0 })
	h.a.drafts.rename = "以后再读"
	h.click(zh.SettingsActionSave())
	h.until("rename", func() bool { return h.tt.HasText("以后再读") && h.a.drafts.renameID == 0 })

	hoverRow(h, "完结")
	h.click(zh.SettingsMoveCategoryUp("完结"))
	h.until("move up", func() bool {
		ids := categoryVisibleIDs(h.a.categoryManager)
		return slices.Index(ids, 2) < slices.Index(ids, 1)
	})

	h.click(zh.SettingsCheckCategoryUpdates("在追"))
	h.until("exclude from update checks", func() bool {
		k := h.a.categoryManager.find(1)
		return k.includeInUpdate == backend.InclusionExclude && h.tt.HasText(zh.SettingsNoUpdateSuffix())
	})

	hoverRow(h, "以后再读")
	h.click(zh.SettingsDeleteCategory("以后再读"))
	h.until("confirmation", func() bool { return h.tt.HasText(zh.SettingsCategoryDeletePrompt("以后再读")) })
	h.settle() // Outlast the repeated-click guard.
	h.click(zh.SettingsActionDelete())
	h.until("delete", func() bool { return !h.tt.HasText("以后再读") && h.a.categoryManager.action == categoryIdle })
	if n := h.failures(); n != 0 || h.tt.HasText(h.a.categoryManager.actionStatus.text(zh)) {
		t.Fatalf("an action in the settings tab also showed a bottom notice: %d failures, visible text %q", n, h.tt.Texts())
	}
}

func TestCategorySettingsFailureStaysInline(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.SetLocale("en")
	en := locales.In("en")
	openSettingsTab(h, "library")
	h.until("category list", func() bool { return h.tt.HasText("在追") })
	h.fake.SetFailWrites(true)
	h.click(en.SettingsCheckCategoryUpdates("在追"))
	h.until("failure", func() bool {
		return h.a.categoryManager.action == categoryIdle && h.a.categoryManager.actionProblem
	})
	h.tt.Frame()
	if text := h.a.categoryManager.actionStatus.text(en); text == "" || !h.tt.HasExactText(text) || h.failuresIn(en) != 0 {
		t.Fatalf("failure should only appear inline in the tab; visible text: %q", h.tt.Texts())
	}
	h.fake.SetFailWrites(false)
	h.click(en.SettingsCheckCategoryUpdates("在追"))
	h.until("retry success", func() bool {
		k := h.a.categoryManager.find(1)
		return h.a.categoryManager.action == categoryIdle && k.includeInUpdate == backend.InclusionExclude
	})
	m := h.a.categoryManager
	if text := m.actionStatus.text(en); m.actionProblem || text == "" || h.tt.HasText(text) || h.failuresIn(en) != 0 {
		t.Fatalf("English success notice should not be displayed as an error; visible text: %q", h.tt.Texts())
	}
	hoverRow(h, "完结")
	h.click(en.SettingsRenameCategory("完结"))
	h.until("rename dialog", func() bool { return h.a.drafts.renameID == 2 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("Esc to cancel renaming", func() bool { return h.a.drafts.renameID == 0 && h.a.section == sectionSettings })
}

func TestExtensionSettingsAddAndRemove(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "sources")
	h.until("repository list", func() bool { return h.tt.HasText("虚构主仓库") && h.tt.HasText(zh.SettingsExtensionLegacy()) })
	if _, ok := h.tt.Find(zh.SettingsExtensionStoreKey()); ok {
		t.Fatal("repository public key field appeared for Suwayomi")
	}
	h.typeInto(zh.SettingsExtensionStoreAddress(), "不是地址")
	h.click(zh.SettingsActionAdd())
	h.until("invalid address notice", func() bool { return h.tt.HasText(zh.SettingsExtensionInvalidURL()) })
	act(func() { h.a.drafts.repo = "" })()
	h.typeInto(zh.SettingsExtensionStoreAddress(), "https://extensions.example.test/new/index.min.json")
	h.click(zh.SettingsActionAdd())
	h.until("add", func() bool { return h.tt.HasText("虚构新仓库") && h.a.drafts.repo == "" })
	h.click(zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
	h.until("confirmation", func() bool {
		return h.tt.HasText(zh.SettingsRemoveExtensionPrompt("虚构旧仓库")) && h.tt.HasText(zh.SettingsRemoveExtensionHint())
	})
	h.settle() // Outlast the repeated-click guard.
	h.click(zh.SettingsRemove())
	h.until("removal", func() bool {
		return !h.tt.HasText("虚构旧仓库") && h.a.extensionStores.action == extensionStoreIdle
	})
}

func TestSettingsTabReloadsWhenEnteredAgain(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "library")
	h.until("category list", func() bool { return h.tt.HasText("完结") })
	h.fake.SetCategories([]apitest.Category{{ID: 0, Name: "Default", Default: true}, {ID: 5, Name: "别处新建", Order: 1}})
	openSettingsTab(h, tabGeneral)
	openSettingsTab(h, "library")
	h.until("reload", func() bool { return h.tt.HasText("别处新建") })
}

func TestTrackingSettingsShowsLoginStates(t *testing.T) {
	h := libraryUIHarness(t)
	h.fake.SetTrackers(fakeTrackers)
	openSettingsTab(h, "tracking")
	h.until("tracking services", func() bool {
		return h.tt.HasText("Bangumi") && h.tt.HasText("AniList") && h.tt.HasText(zh.SettingsTrackingExpired())
	})
}

func TestTrackingSettingsRefreshFailureKeepsTrackersAndSessionIsolation(t *testing.T) {
	h := libraryUIHarness(t)
	h.fake.SetTrackers(fakeTrackers)

	var failTrackers atomic.Bool
	failTrackers.Store(true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "Trackers" && failTrackers.Load() {
			return []byte(`{"data":null,"errors":[{"message":"Temporary tracker outage"}]}`)
		}
		return body
	})

	// Initial load fails -> whole section shows error + retry.
	openSettingsTab(h, "tracking")
	h.until("tracking initial load failed", func() bool {
		tr := h.a.tracking
		return tr != nil && !tr.loading && tr.problem != nil && h.tt.HasText(zh.CommonRetry())
	})
	if h.tt.HasText("AniList") {
		t.Fatal("initial failed load should not display trackers")
	}

	// Retry succeeds.
	failTrackers.Store(false)
	h.click(zh.CommonRetry())
	h.until("tracking loaded", func() bool {
		tr := h.a.tracking
		return tr != nil && tr.loaded && h.tt.HasText("Bangumi") && h.tt.HasText("AniList")
	})

	// Refresh fails on revisit -> keeps tracker list alongside non-destructive retry.
	failTrackers.Store(true)
	openSettingsTab(h, tabGeneral)
	openSettingsTab(h, "tracking")
	h.until("tracking refresh failed", func() bool {
		tr := h.a.tracking
		return tr != nil && !tr.loading && tr.problem != nil
	})
	h.tt.Frame()
	if !h.tt.HasText("Bangumi") || !h.tt.HasText("AniList") || !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("tracking refresh failure wiped tracker list or missed retry; visible: %q", h.tt.Texts())
	}

	// Retry recovers.
	failTrackers.Store(false)
	h.click(zh.CommonRetry())
	h.until("tracking retry recovered", func() bool {
		tr := h.a.tracking
		return tr != nil && !tr.loading && tr.problem == nil && !h.tt.HasText(zh.CommonRetry()) && h.tt.HasText("AniList")
	})

	// Unchanged refresh must not rebuild tracking rows.
	h.tt.Frame()
	remakesBefore := len(h.tt.Remakes())
	h.a.loadTrackers()
	h.until("tracking unchanged refresh settled", func() bool {
		tr := h.a.tracking
		return tr != nil && !tr.loading && tr.problem == nil
	})
	h.tt.Frame()
	for _, r := range h.tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("unchanged tracking refresh rebuilt %d nodes at %s (%s)", r.Made, r.At, r.Cause)
		}
	}

	// Session reset clears tracking state.
	h.a.resetSession()
	if h.a.tracking != nil || h.a.trackerLogin != nil {
		t.Fatal("resetSession did not clear tracking state")
	}
}

func TestSettingsMoreVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := libraryUIHarness(t)
	h.fake.SetTrackers(fakeTrackers)
	openSettingsTab(h, "library")
	h.until("category list", func() bool { return h.tt.HasText("完结") })
	hoverRow(h, "完结")
	saveShot(t, h, "settings-library.png")
	h.click(zh.SettingsRenameCategory("完结"))
	h.until("rename dialog", func() bool { return h.a.drafts.renameID == 2 })
	saveShot(t, h, "settings-library-rename.png")
	h.click(zh.CommonCancel())
	hoverRow(h, "在追")
	h.click(zh.SettingsDeleteCategory("在追"))
	h.until("confirmation", func() bool { return h.tt.HasText(zh.SettingsCategoryDeletePrompt("在追")) })
	saveShot(t, h, "settings-library-delete.png")
	h.click(zh.CommonCancel())
	openSettingsTab(h, "sources")
	h.until("repository list", func() bool { return h.tt.HasText("虚构主仓库") })
	saveShot(t, h, "settings-sources.png")
	h.click(zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
	h.until("confirmation", func() bool { return h.tt.HasText(zh.SettingsRemoveExtensionPrompt("虚构旧仓库")) })
	saveShot(t, h, "settings-sources-remove.png")
	openSettingsTab(h, "tracking")
	h.until("tracking services", func() bool { return h.tt.HasText("AniList") })
	saveShot(t, h, "settings-tracking.png")
}
