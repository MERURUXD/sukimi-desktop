package app

import (
	"testing"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo/ui"
)

func TestCategoryRenameAndDeleteMutualExclusionAndEscape(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "library")
	h.until("category list", func() bool { return h.tt.HasText("在追") && h.tt.HasText("完结") })

	// Start renaming "在追", then click delete on "完结".
	hoverRow(h, "在追")
	h.click(zh.SettingsRenameCategory("在追"))
	h.until("rename open", func() bool { return h.a.drafts.renameID == 1 })

	hoverRow(h, "完结")
	h.click(zh.SettingsDeleteCategory("完结"))
	h.until("delete confirm open", func() bool {
		return h.a.categoryManager.remove != nil && h.a.categoryManager.remove.id == 2 &&
			h.tt.HasText(zh.SettingsCategoryDeletePrompt("完结"))
	})
	if h.a.drafts.renameID != 0 {
		t.Fatalf("expected requestCategoryDeletion to clear renameID, got %d", h.a.drafts.renameID)
	}

	// Esc cancels only the delete confirmation and keeps Settings open.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.categoryManager.remove != nil {
		t.Fatalf("expected Esc to cancel category deletion, still removing %+v", h.a.categoryManager.remove)
	}
	if h.a.section != sectionSettings {
		t.Fatalf("expected Esc on inline confirm to keep Settings open, got section %v", h.a.section)
	}
}

func TestCategoryAndExtensionProblemsAppearAtSectionTop(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.Resize(float32(testerW), float32(1600))
	openSettingsTab(h, "library")
	h.until("category list", func() bool { return h.tt.HasText("在追") && h.tt.HasText(zh.SettingsNewCategoryName()) })

	h.fake.SetFailWrites(true)
	h.click(zh.SettingsCheckCategoryUpdates("在追"))
	h.until("category failure", func() bool { return h.a.categoryManager.action == categoryIdle && h.a.categoryManager.actionProblem })
	h.tt.Frame()
	probText := h.a.categoryManager.actionStatus.text(zh)
	probRect, ok := h.tt.Find(probText)
	if !ok {
		t.Fatalf("category problem %q not visible; texts: %q", probText, h.tt.Texts())
	}
	rowRect, ok := h.tt.Find("在追")
	if !ok {
		t.Fatalf("category row not found")
	}
	if probRect.Y >= rowRect.Y {
		t.Fatalf("expected category settingsProblem (Y=%.1f) above first row (Y=%.1f)", probRect.Y, rowRect.Y)
	}

	openSettingsTab(h, "sources")
	h.until("extension stores", func() bool { return h.tt.HasText("虚构主仓库") })
	h.typeInto(zh.SettingsExtensionStoreAddress(), "not-a-url")
	h.click(zh.SettingsActionAdd())
	h.until("extension invalid URL", func() bool { return h.tt.HasText(zh.SettingsExtensionInvalidURL()) })
	extProbRect, ok := h.tt.Find(zh.SettingsExtensionInvalidURL())
	if !ok {
		t.Fatalf("extension problem not visible")
	}
	storeRect, ok := h.tt.Find("虚构主仓库")
	if !ok {
		t.Fatalf("extension store row not found")
	}
	if extProbRect.Y >= storeRect.Y {
		t.Fatalf("expected extension settingsProblem (Y=%.1f) above first store row (Y=%.1f)", extProbRect.Y, storeRect.Y)
	}
}

func TestExtensionStoreConfirmEscapeAndSinglePrimary(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.Resize(float32(testerW), float32(1600))
	openSettingsTab(h, "sources")
	h.until("extension stores", func() bool { return h.tt.HasText("虚构主仓库") && h.tt.HasText("虚构旧仓库") })

	// Remove confirmation + Esc.
	h.click(zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
	h.until("remove confirm", func() bool { return h.tt.HasText(zh.SettingsRemoveExtensionPrompt("虚构旧仓库")) })
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.extensionStores.remove != nil {
		t.Fatalf("expected Esc to cancel store removal")
	}
	if h.a.section != sectionSettings {
		t.Fatalf("expected Esc to keep Settings open, got %v", h.a.section)
	}

	// Key change trust confirmation: bottom add button is disabled, Esc cancels key change.
	e := h.a.extensionStores
	first := e.items[0]
	act(func() {
		h.a.drafts.repo = "https://extensions.example.test/another/index.min.json"
		e.change = &backend.StoreKeyChange{Store: first.id, Fingerprint: "old-fp", NewFingerprint: "new-fp"}
	})()
	h.until("key trust confirm", func() bool { return h.tt.HasText(zh.SettingsExtensionKeyTrust()) })

	var addBtn *ui.AccessInfo
	for _, n := range h.tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == zh.SettingsActionAdd() {
			n := n
			addBtn = &n
		}
	}
	if addBtn == nil || !addBtn.Disabled {
		t.Fatalf("expected bottom Add button to be disabled while key-trust confirm is open, got %+v", addBtn)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if e.change != nil {
		t.Fatalf("expected Esc to cancel store key change confirmation")
	}
	if h.a.section != sectionSettings {
		t.Fatalf("expected Esc to keep Settings open, got %v", h.a.section)
	}
}

func TestSettingsAccountMutualExclusionSignOutEscapeAndServerScope(t *testing.T) {
	s := shikitest.Start(t)
	s.AddUser("读者丁", "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(2200))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("server tab loaded", func() bool {
		return h.tt.HasText(zh.SettingsChangePasswordAction()) &&
			h.tt.HasText(zh.SettingsUsers()) &&
			h.tt.HasText("读者丁") &&
			h.a.serverConf != nil && h.a.serverConf.loaded
	})

	// Admin view of Server Settings shows shared-by-all-users scope note, not read-only.
	if !h.tt.HasText(zh.SettingsSharedLegacy()) {
		t.Fatalf("admin should see shared scope note %q; texts: %q", zh.SettingsSharedLegacy(), h.tt.Texts())
	}
	if h.tt.HasText(zh.SettingsSharedReadOnly()) {
		t.Fatalf("admin should not see read-only note %q; texts: %q", zh.SettingsSharedReadOnly(), h.tt.Texts())
	}

	// Mutual exclusion: open change password, then click sign out -> change password collapses.
	h.click(zh.SettingsChangePasswordAction())
	h.until("change password open", func() bool { return h.a.accounts.changing })
	h.click(zh.SettingsServerSignOut())
	h.until("sign out confirm open", func() bool { return h.a.askOut && h.tt.HasText(zh.SettingsServerConfirmSignOut()) })
	if h.a.accounts.changing {
		t.Fatal("expected opening sign-out confirmation to collapse changePasswordRow")
	}

	// Esc cancels sign-out confirmation without leaving Settings.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.askOut {
		t.Fatal("expected Esc to cancel sign-out confirmation")
	}
	if h.a.section != sectionSettings {
		t.Fatalf("expected Esc to keep Settings open, got %v", h.a.section)
	}

	// Mutual exclusion reverse: open sign out, then click change password -> askOut clears.
	h.click(zh.SettingsServerSignOut())
	h.until("sign out open again", func() bool { return h.a.askOut })
	h.click(zh.SettingsChangePasswordAction())
	h.until("change password reopened", func() bool { return h.a.accounts.changing })
	if h.a.askOut {
		t.Fatal("expected opening changePasswordRow to clear askOut")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("change password closed", func() bool { return !h.a.accounts.changing })

	// New user admin option uses checkRow (RoleCheckBox, not RoleSwitch).
	var adminCheck *ui.AccessInfo
	for _, n := range h.tt.AccessAll() {
		if n.Name == zh.SettingsUserAdmin() && (n.Role == ui.RoleCheckBox || n.Role == ui.RoleSwitch) {
			n := n
			adminCheck = &n
			break
		}
	}
	if adminCheck == nil || adminCheck.Role != ui.RoleCheckBox {
		t.Fatalf("expected SettingsUserAdmin to use checkRow (RoleCheckBox), got %+v", adminCheck)
	}
	h.tt.ClickAt(ui.Point{X: adminCheck.Bounds.X + adminCheck.Bounds.W/2, Y: adminCheck.Bounds.Y + adminCheck.Bounds.H/2})
	h.tt.Frame()
	if !h.a.accounts.newAdmin {
		t.Fatal("clicking admin checkRow did not toggle v.newAdmin")
	}

	// User delete confirmation supports Esc cancellation.
	hoverRow(h, "读者丁")
	h.click(zh.SettingsDeleteUser("读者丁"))
	h.until("user delete confirm", func() bool {
		return h.a.accounts.deleteFor != 0 && h.tt.HasText(zh.SettingsDeleteUserPrompt("读者丁"))
	})
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.accounts.deleteFor != 0 {
		t.Fatal("expected Esc to cancel user deletion confirmation")
	}
	if h.a.section != sectionSettings {
		t.Fatalf("expected Esc to keep Settings open, got %v", h.a.section)
	}

	// Expanding inline reset password disables bottom Create User button (no dual primary).
	act(func() {
		h.a.accounts.newName = "读者戊"
		h.a.accounts.newPassword = "reader-pass-1"
	})()
	hoverRow(h, "读者丁")
	h.click(zh.SettingsResetPassword())
	h.until("reset password open", func() bool { return h.a.accounts.resetFor != 0 })
	var createBtn *ui.AccessInfo
	for _, n := range h.tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == zh.SettingsCreateUser() {
			n := n
			createBtn = &n
		}
	}
	if createBtn == nil || !createBtn.Disabled {
		t.Fatalf("expected Create User button to be disabled while inline reset password is open, got %+v", createBtn)
	}
}

func TestTagDeleteMutualExclusionAndEscape(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.SetGlobalMeta(tagsKey(1), `{"add":["热血","日常"]}`)
	h.connect()
	h.until("tags loaded", func() bool { return h.a.marksReady(marks.Tags) })
	openSettingsTab(h, "library")
	h.until("tag rows visible", func() bool { return h.tt.HasText("热血") && h.tt.HasText("日常") })

	// Open rename on "热血", then click Delete on "日常".
	h.click(zh.LibraryRenameTag("热血"))
	h.until("tag rename open", func() bool { return h.a.tagManage.editing == "热血" })
	h.click(zh.LibraryDeleteTagEverywhere("日常"))
	h.until("tag delete confirm open", func() bool {
		return h.a.tagManage.confirm == "日常" && h.tt.HasText(zh.LibraryDeleteAgain())
	})
	if h.a.tagManage.editing != "" {
		t.Fatalf("expected clicking tag delete to clear tm.editing, got %q", h.a.tagManage.editing)
	}

	// Esc cancels tag deletion confirmation without leaving Settings.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.tagManage.confirm != "" {
		t.Fatalf("expected Esc to cancel tag deletion confirmation, got %q", h.a.tagManage.confirm)
	}
	if h.a.section != sectionSettings {
		t.Fatalf("expected Esc to keep Settings open, got %v", h.a.section)
	}
}

func TestOfflineOrphanAndReaderMetaClearConfirmEscape(t *testing.T) {
	// 1. Reader layout clear confirmation + Esc.
	h := layoutSettings(t)
	h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
	clickRowButton(h, zh.ReaderClear())
	h.until("clear confirm open", func() bool { return h.tt.HasText(zh.ReaderClearAll()) })
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.layoutIndex.confirm {
		t.Fatal("expected Esc to cancel reader layout clear confirmation")
	}
	if h.a.section != sectionSettings {
		t.Fatalf("expected Esc to keep Settings open, got %v", h.a.section)
	}

	// 2. Offline orphan deletion confirmation + Esc.
	act(func() {
		h.a.settingsTab = "storage"
		h.a.settingsPage = pageOfflineStorage
	})()
	h.until("offline page settled", func() bool {
		return h.tt.HasText(zh.SettingsOfflineReading()) && !h.a.offlineOrphans.busy
	})
	owner := backend.Account{Instance: backend.Instance{Kind: backend.Suwayomi, ID: "old-instance"}}
	act(func() {
		h.a.offlineOrphans.items = []offline.Orphan{{Owner: owner, Chapters: 2, Bytes: 4096}}
	})()
	h.until("orphan row visible", func() bool { return h.tt.HasText(zh.SettingsOfflineOrphan("Suwayomi")) })
	h.click(zh.SettingsDelete())
	h.until("orphan confirm open", func() bool { return h.tt.HasText(zh.SettingsOfflineOrphanPrompt()) })
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.offlineOrphans.confirm != nil {
		t.Fatal("expected Esc to cancel offline orphan confirmation")
	}
	if h.a.section != sectionSettings || h.a.settingsPage != pageOfflineStorage {
		t.Fatalf("expected Esc to keep offline settings page open, got section=%v page=%q", h.a.section, h.a.settingsPage)
	}
}

func TestBatchMigrationRemoveOldUsesCheckRow(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library loaded", func() bool { return len(h.a.mangas) == 3 })
	act(func() {
		h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	})()
	h.until("batch migration open", func() bool { return h.a.batchMig != nil && h.tt.HasText(zh.MigrationBatchRemoveOld()) })
	var removeOld *ui.AccessInfo
	for _, n := range h.tt.AccessAll() {
		if n.Name == zh.MigrationBatchRemoveOld() && (n.Role == ui.RoleCheckBox || n.Role == ui.RoleSwitch) {
			n := n
			removeOld = &n
			break
		}
	}
	if removeOld == nil || removeOld.Role != ui.RoleCheckBox {
		t.Fatalf("expected MigrationBatchRemoveOld to use checkRow (RoleCheckBox), got %+v", removeOld)
	}
	before := h.a.batchMig.removeOld
	h.tt.ClickAt(ui.Point{X: removeOld.Bounds.X + removeOld.Bounds.W/2, Y: removeOld.Bounds.Y + removeOld.Bounds.H/2})
	h.tt.Frame()
	if h.a.batchMig.removeOld == before {
		t.Fatalf("clicking removeOld checkRow did not toggle b.removeOld (stayed %v)", before)
	}
}
