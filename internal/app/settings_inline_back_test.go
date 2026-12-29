package app

import (
	"net/url"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func shikiSettingsHarness(t *testing.T) *harness {
	t.Helper()
	s := shikitest.Start(t)
	s.AddUser("读者丁", "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(2200))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("server tab loaded", func() bool {
		return h.tt.HasText(zh.SettingsServerSignOut()) && h.tt.HasText("读者丁")
	})
	return h
}

func pressEscapeSettings(h *harness) {
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
}

func assertTwoStepEsc(t *testing.T, h *harness, wantTab, wantPage string, isOpen func() bool, checkDrafts func()) {
	t.Helper()
	if !isOpen() {
		t.Fatal("precondition failed: inline state is not open")
	}
	// First Escape must dismiss only the inline confirmation/form and keep the current route.
	pressEscapeSettings(h)
	if isOpen() {
		t.Fatalf("first Escape left inline state open (section=%q tab=%q page=%q)", h.a.section, h.a.settingsTab, h.a.settingsPage)
	}
	if h.a.section != sectionSettings || h.a.settingsTab != wantTab || h.a.settingsPage != wantPage {
		t.Fatalf("first Escape navigated away: got section=%q tab=%q page=%q, want settings/%q/%q",
			h.a.section, h.a.settingsTab, h.a.settingsPage, wantTab, wantPage)
	}
	if checkDrafts != nil {
		checkDrafts()
	}

	// Second Escape must pop subpage or leave Settings.
	pressEscapeSettings(h)
	// A focused button tooltip can consume one Escape; press once more if nothing moved yet.
	if wantPage != "" && h.a.settingsPage == wantPage || wantPage == "" && h.a.section == sectionSettings {
		pressEscapeSettings(h)
	}
	if wantPage != "" {
		if h.a.section != sectionSettings || h.a.settingsTab != wantTab || h.a.settingsPage != "" {
			t.Fatalf("second Escape did not pop subpage: section=%q tab=%q page=%q", h.a.section, h.a.settingsTab, h.a.settingsPage)
		}
	} else {
		if h.a.section == sectionSettings {
			t.Fatalf("second Escape did not leave Settings: section=%q tab=%q", h.a.section, h.a.settingsTab)
		}
	}
}

func TestSettingsInlineEscBack(t *testing.T) {
	// 1. Server tab: askOut, accounts.changing (with focus moved out of TextInput),
	// accounts.deleteFor, accounts.resetFor (with focus moved out of TextInput).
	t.Run("server", func(t *testing.T) {
		h := shikiSettingsHarness(t)

		t.Run("askOut", func(t *testing.T) {
			openSettingsTab(h, tabServer)
			h.click(zh.SettingsServerSignOut())
			h.until("sign out confirm open", func() bool { return h.a.askOut && h.tt.HasText(zh.SettingsServerConfirmSignOut()) })
			assertTwoStepEsc(t, h, tabServer, "", func() bool { return h.a.askOut }, nil)
		})

		t.Run("changePassword_focusOnButton", func(t *testing.T) {
			openSettingsTab(h, tabServer)
			h.click(zh.SettingsChangePasswordAction())
			h.until("change password form open", func() bool { return h.a.accounts != nil && h.a.accounts.changing })
			act(func() {
				h.a.accounts.current = "old-pass-1"
				h.a.accounts.next = "new-pass-1"
				h.a.accounts.again = "new-pass-1"
				h.a.accounts.changeErr = localesTestError
			})()
			h.tt.Frame()
			// Move focus from TextInput to the Save button (tabbing past inputs and Cancel), then press Esc.
			for range 4 {
				h.tt.Key(0, ui.KeyTab)
				h.tt.Frame()
			}
			assertTwoStepEsc(t, h, tabServer, "", func() bool { return h.a.accounts.changing }, func() {
				v := h.a.accounts
				if v.current != "" || v.next != "" || v.again != "" || v.changeErr != nil {
					t.Fatalf("change password draft/error not cleared: current=%q next=%q again=%q err=%v",
						v.current, v.next, v.again, v.changeErr != nil)
				}
			})
		})

		t.Run("changePassword_preservesOtherPasswords", func(t *testing.T) {
			openSettingsTab(h, tabServer)
			h.until("server users ready", func() bool {
				return h.a.accounts != nil && h.a.accounts.loaded && !h.a.accounts.loading && h.tt.HasText("读者丁")
			})
			v := h.a.accounts
			act(func() {
				v.changing, v.current, v.next, v.again, v.changeErr = true, "old-1", "new-1", "new-1", localesTestError
				v.resetFor, v.resetPassword = 2, "keep-reset"
				v.newPassword = "keep-new"
			})()
			h.tt.Frame()
			// Escape while focused on Save button clears only change-password fields.
			for range 4 {
				h.tt.Key(0, ui.KeyTab)
				h.tt.Frame()
			}
			pressEscapeSettings(h)
			if v.changing || v.current != "" || v.next != "" || v.again != "" || v.changeErr != nil {
				t.Fatalf("Esc did not clear change-password fields: changing=%v current=%q next=%q again=%q err=%v",
					v.changing, v.current, v.next, v.again, v.changeErr != nil)
			}
			if v.resetFor != 2 || v.resetPassword != "keep-reset" || v.newPassword != "keep-new" {
				t.Fatalf("Esc cleared unrelated password drafts: resetFor=%d resetPassword=%q newPassword=%q",
					v.resetFor, v.resetPassword, v.newPassword)
			}

			// Clicking Cancel in changePasswordRow also clears only its own three fields.
			act(func() {
				v.changing, v.current, v.next, v.again = true, "old-2", "new-2", "new-2"
			})()
			h.tt.Frame()
			h.click(zh.CommonCancel())
			h.tt.Frame()
			if v.changing || v.current != "" || v.next != "" || v.again != "" {
				t.Fatalf("Cancel button did not clear change-password fields: changing=%v current=%q next=%q again=%q",
					v.changing, v.current, v.next, v.again)
			}
			if v.resetFor != 2 || v.resetPassword != "keep-reset" || v.newPassword != "keep-new" {
				t.Fatalf("Cancel button cleared unrelated password drafts: resetFor=%d resetPassword=%q newPassword=%q",
					v.resetFor, v.resetPassword, v.newPassword)
			}
			act(func() { v.resetFor, v.resetPassword, v.newPassword = 0, "", "" })()
			h.tt.Frame()
		})

		t.Run("userDelete", func(t *testing.T) {
			openSettingsTab(h, tabServer)
			h.until("server users ready", func() bool {
				return h.a.accounts != nil && h.a.accounts.loaded && !h.a.accounts.loading && h.tt.HasText("读者丁")
			})
			hoverRow(h, "读者丁")
			h.click(zh.SettingsDeleteUser("读者丁"))
			h.until("user delete confirm", func() bool { return h.a.accounts.deleteFor != 0 })
			assertTwoStepEsc(t, h, tabServer, "", func() bool { return h.a.accounts.deleteFor != 0 }, nil)
		})

		t.Run("userResetPassword_focusOnButton", func(t *testing.T) {
			openSettingsTab(h, tabServer)
			h.until("server users ready", func() bool {
				return h.a.accounts != nil && h.a.accounts.loaded && !h.a.accounts.loading && h.tt.HasText("读者丁")
			})
			hoverRow(h, "读者丁")
			h.click(zh.SettingsResetPassword())
			h.until("user reset form", func() bool { return h.a.accounts.resetFor != 0 })
			act(func() { h.a.accounts.resetPassword = "temp-reset-1" })()
			h.tt.Frame()
			// Move focus out of the TextInput onto the Cancel button.
			h.tt.Key(0, ui.KeyTab)
			h.tt.Frame()
			assertTwoStepEsc(t, h, tabServer, "", func() bool { return h.a.accounts.resetFor != 0 }, func() {
				if h.a.accounts.resetPassword != "" {
					t.Fatalf("resetPassword draft not cleared: %q", h.a.accounts.resetPassword)
				}
			})
		})
	})

	// 2. Library, Sources, Storage/pageOfflineStorage.
	t.Run("library_sources_storage", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.tt.Resize(float32(testerW), float32(1600))

		t.Run("categoryDelete", func(t *testing.T) {
			openSettingsTab(h, "library")
			h.until("category list ready", func() bool {
				return h.a.categoryManager != nil && h.a.categoryManager.state.loaded && !h.a.categoryRowBusy() && h.tt.HasText("完结")
			})
			hoverRow(h, "完结")
			h.click(zh.SettingsDeleteCategory("完结"))
			h.until("category delete confirm", func() bool { return h.a.categoryManager.remove != nil })
			assertTwoStepEsc(t, h, "library", "", func() bool { return h.a.categoryManager.remove != nil }, nil)
		})

		t.Run("categoryRename_focusOnButton", func(t *testing.T) {
			openSettingsTab(h, "library")
			h.until("category list ready", func() bool {
				return h.a.categoryManager != nil && h.a.categoryManager.state.loaded && !h.a.categoryRowBusy() && h.tt.HasText("完结")
			})
			hoverRow(h, "完结")
			h.click(zh.SettingsRenameCategory("完结"))
			h.until("category rename open", func() bool { return h.a.drafts.renameID != 0 })
			act(func() {
				h.a.drafts.rename = "已修改草稿"
				h.a.drafts.renameSent = true
			})()
			h.tt.Frame()
			// Move focus out of the TextInput onto the Cancel button.
			h.tt.Key(0, ui.KeyTab)
			h.tt.Frame()
			assertTwoStepEsc(t, h, "library", "", func() bool { return h.a.drafts.renameID != 0 }, func() {
				if h.a.drafts.renameSent || h.a.drafts.rename != "" {
					t.Fatalf("rename draft not cleared: rename=%q sent=%v", h.a.drafts.rename, h.a.drafts.renameSent)
				}
			})
		})

		t.Run("storeRemove", func(t *testing.T) {
			openSettingsTab(h, "sources")
			h.until("extension stores ready", func() bool {
				return h.a.extensionStores != nil && h.a.extensionStores.state.loaded && !h.a.extensionStores.state.loading && h.tt.HasText("虚构旧仓库")
			})
			h.click(zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
			h.until("store remove confirm", func() bool { return h.a.extensionStores.remove != nil })
			assertTwoStepEsc(t, h, "sources", "", func() bool { return h.a.extensionStores.remove != nil }, nil)
		})

		t.Run("storeKeyChange", func(t *testing.T) {
			openSettingsTab(h, "sources")
			h.until("extension stores ready", func() bool {
				return h.a.extensionStores != nil && h.a.extensionStores.state.loaded && !h.a.extensionStores.state.loading && len(h.a.extensionStores.items) > 0
			})
			first := h.a.extensionStores.items[0]
			act(func() {
				h.a.noteStoreKeyChange(&backend.StoreKeyChangedError{Change: backend.StoreKeyChange{
					Store: first.id, Fingerprint: first.fingerprint, NewFingerprint: "new-fp",
				}})
			})()
			h.until("store key trust confirm", func() bool { return h.tt.HasText(zh.SettingsExtensionKeyTrust()) })
			assertTwoStepEsc(t, h, "sources", "", func() bool { return h.a.extensionStores.change != nil }, nil)
		})

		t.Run("storeKeyChange_preservedAcrossNav", func(t *testing.T) {
			openSettingsTab(h, "sources")
			h.until("extension stores ready", func() bool {
				return h.a.extensionStores != nil && h.a.extensionStores.state.loaded && !h.a.extensionStores.state.loading && len(h.a.extensionStores.items) > 0
			})
			first := h.a.extensionStores.items[0]
			// Simulate encountering a key rotation from Browse, then opening Settings and switching to Sources.
			act(func() {
				h.a.goTo(sectionBrowse)
				h.a.noteStoreKeyChange(&backend.StoreKeyChangedError{Change: backend.StoreKeyChange{
					Store: first.id, Fingerprint: first.fingerprint, NewFingerprint: "new-fp",
				}})
			})()
			h.tt.Frame()
			openSettingsTab(h, tabGeneral)
			h.click(zh.SettingsNavSources())
			h.until("sources ready with key trust prompt", func() bool {
				return h.a.settingsTab == "sources" && h.a.extensionStores != nil && !h.a.extensionStores.state.loading && h.tt.HasText(zh.SettingsExtensionKeyTrust())
			})
			if h.a.extensionStores.change == nil {
				t.Fatal("extensionStores.change was cleared before showing Sources tab")
			}
			// Switching tabs or leaving Settings must keep extensionStores.change intact.
			h.click(zh.SettingsTabGeneral())
			h.until("switched to general", func() bool { return h.a.settingsTab == tabGeneral })
			if h.a.extensionStores.change == nil {
				t.Fatal("switching tabs cleared extensionStores.change")
			}
			act(h.a.leaveSettings)()
			h.tt.Frame()
			if h.a.extensionStores.change == nil {
				t.Fatal("leaving Settings cleared extensionStores.change")
			}
			// Returning to Sources and pressing Esc clears it.
			openSettingsTab(h, "sources")
			h.until("sources ready", func() bool {
				return !h.a.extensionStores.state.loading && h.tt.HasText(zh.SettingsExtensionKeyTrust())
			})
			assertTwoStepEsc(t, h, "sources", "", func() bool { return h.a.extensionStores.change != nil }, nil)
		})

		t.Run("offlineOrphans", func(t *testing.T) {
			openSettingsTab(h, "storage")
			act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
			h.until("offline page settled", func() bool {
				return h.tt.HasText(zh.SettingsOfflineReading()) && !h.a.offlineOrphans.busy
			})
			owner := backend.Account{Instance: backend.Instance{Kind: backend.Suwayomi, ID: "old-instance"}}
			act(func() {
				h.a.offlineOrphans.items = []offline.Orphan{{Owner: owner, Chapters: 2, Bytes: 4096}}
			})()
			h.until("orphan row visible", func() bool { return h.tt.HasText(zh.SettingsOfflineOrphan("Suwayomi")) })
			h.click(zh.SettingsDelete())
			h.until("orphan confirm open", func() bool { return h.a.offlineOrphans.confirm != nil })
			assertTwoStepEsc(t, h, "storage", pageOfflineStorage, func() bool { return h.a.offlineOrphans.confirm != nil }, nil)
		})

		t.Run("offlineOrphans_backArrow", func(t *testing.T) {
			openSettingsTab(h, "storage")
			act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
			h.until("offline page settled", func() bool {
				return h.tt.HasText(zh.SettingsOfflineReading()) && !h.a.offlineOrphans.busy
			})
			owner := backend.Account{Instance: backend.Instance{Kind: backend.Suwayomi, ID: "old-instance"}}
			act(func() {
				h.a.offlineOrphans.items = []offline.Orphan{{Owner: owner, Chapters: 2, Bytes: 4096}}
			})()
			h.until("orphan row visible", func() bool { return h.tt.HasText(zh.SettingsOfflineOrphan("Suwayomi")) })
			h.click(zh.SettingsDelete())
			h.until("orphan confirm open", func() bool { return h.a.offlineOrphans.confirm != nil })
			h.click(zh.SettingsBackTo(zh.SettingsTabStorage()))
			h.until("returned to storage tab", func() bool { return h.a.settingsPage == "" })
			if h.a.offlineOrphans.confirm != nil {
				t.Fatal("subpage back arrow left offlineOrphans.confirm open")
			}
		})

		t.Run("reclick_current_tab", func(t *testing.T) {
			// Re-clicking the already-selected tab on a top-level tab must NOT clear drafts.
			openSettingsTab(h, "library")
			h.until("category list ready", func() bool {
				return h.a.categoryManager != nil && h.a.categoryManager.state.loaded && !h.a.categoryRowBusy() && h.tt.HasText("完结")
			})
			hoverRow(h, "完结")
			h.click(zh.SettingsRenameCategory("完结"))
			h.until("category rename open", func() bool { return h.a.drafts.renameID != 0 })
			act(func() {
				h.a.drafts.rename = "保留中的草稿"
				h.a.tagManage = tagManage{editing: "热血", text: "标签草稿", confirm: "恋爱"}
			})()
			h.tt.Frame()
			h.click(zh.SettingsTabLibrary())
			h.tt.Frame()
			if h.a.drafts.renameID == 0 || h.a.drafts.rename != "保留中的草稿" {
				t.Fatalf("re-clicking current tab cleared category rename draft: id=%d rename=%q", h.a.drafts.renameID, h.a.drafts.rename)
			}
			if h.a.tagManage.editing != "热血" || h.a.tagManage.text != "标签草稿" || h.a.tagManage.confirm != "恋爱" {
				t.Fatalf("re-clicking current tab cleared tagManage: %+v", h.a.tagManage)
			}

			// Clicking the current tab from a subpage must still return to the parent tab and clear subpage confirm.
			openSettingsTab(h, "storage")
			act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
			h.until("offline page settled", func() bool {
				return h.tt.HasText(zh.SettingsOfflineReading()) && !h.a.offlineOrphans.busy
			})
			owner := backend.Account{Instance: backend.Instance{Kind: backend.Suwayomi, ID: "old-instance"}}
			act(func() {
				h.a.offlineOrphans.items = []offline.Orphan{{Owner: owner, Chapters: 2, Bytes: 4096}}
			})()
			h.until("orphan row visible", func() bool { return h.tt.HasText(zh.SettingsOfflineOrphan("Suwayomi")) })
			h.click(zh.SettingsDelete())
			h.until("orphan confirm open", func() bool { return h.a.offlineOrphans.confirm != nil })
			h.click(zh.SettingsTabStorage())
			h.until("returned to storage tab", func() bool { return h.a.settingsTab == "storage" && h.a.settingsPage == "" })
			if h.a.offlineOrphans.confirm != nil {
				t.Fatal("clicking current tab from subpage left offlineOrphans.confirm open")
			}
		})
	})

	// 2b. Library tab: tagManage rename (focus outside TextInput) and delete confirm.
	t.Run("library_tags", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.tt.Resize(float32(testerW), float32(1600))
		h.fake.SetGlobalMeta(tagsKey(1), `{"add":["热血"]}`)
		h.connect()
		h.until("library and tags ready", func() bool {
			return len(h.a.mangas) == 3 && h.a.marksReady(marks.Tags)
		})

		t.Run("tagRename_focusOnButton", func(t *testing.T) {
			openSettingsTab(h, "library")
			h.until("tag row visible", func() bool { return h.a.marksReady(marks.Tags) && h.tt.HasText("热血") })
			hoverRow(h, "热血")
			h.click(zh.LibraryRenameTag("热血"))
			h.until("tag rename open", func() bool { return h.a.tagManage.editing == "热血" })
			act(func() { h.a.tagManage.text = "热血草稿" })()
			h.tt.Frame()
			// Move focus out of the TextInput onto the Save button.
			h.tt.Key(0, ui.KeyTab)
			h.tt.Frame()
			assertTwoStepEsc(t, h, "library", "", func() bool { return h.a.tagManage.editing != "" }, func() {
				if h.a.tagManage.text != "" {
					t.Fatalf("tag rename draft not cleared: %q", h.a.tagManage.text)
				}
			})
		})

		t.Run("tagDeleteConfirm", func(t *testing.T) {
			openSettingsTab(h, "library")
			h.until("tag row visible", func() bool { return h.a.marksReady(marks.Tags) && h.tt.HasText("热血") })
			hoverRow(h, "热血")
			h.click(zh.LibraryDeleteTagEverywhere("热血"))
			h.until("tag delete confirm open", func() bool {
				return h.a.tagManage.confirm == "热血" && h.tt.HasText(zh.LibraryDeleteTagPrompt("热血"))
			})
			assertTwoStepEsc(t, h, "library", "", func() bool { return h.a.tagManage.confirm != "" }, nil)
		})
	})

	// 3. Read tab: layoutIndex.confirm.
	t.Run("read_layoutIndex", func(t *testing.T) {
		h := layoutSettings(t)
		h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
		clickRowButton(h, zh.ReaderClear())
		h.until("clear confirm open", func() bool { return h.a.layoutIndex != nil && h.a.layoutIndex.confirm })
		assertTwoStepEsc(t, h, "read", "", func() bool { return h.a.layoutIndex.confirm }, nil)
	})

	// 4. Sync tab: localSync.phase == syncConsent.
	t.Run("sync_localSyncConsent", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.a.keys = &backend.MemoryKeyring{}
		h.a.dial = connect.NewDialer(t.TempDir())
		t.Cleanup(func() { stopLocal(h.a.dial) })
		act(func() {})()
		h.tt.Frame()
		h.click(zh.AuthRunLocal())
		h.until("embedded library", func() bool { return h.a.screen == screenMain && !h.a.busy })
		openSettingsTab(h, "sync")
		h.until("sync form", func() bool { return h.tt.HasText(zh.SettingsSyncYomiSave()) })
		s := h.a.localSync
		f := &fictionalSync{calls: make(chan connect.SyncYomiConfig, 4)}
		s.host, h.a.syncAuto.host = f, f
		h.typeInto(zh.SettingsSyncServerAddress(), "https://fictional.invalid/library")
		h.typeInto(zh.SettingsSyncAPIKey(), "fictional")
		h.click(zh.SettingsSyncYomiSave())
		h.until("sync ready", func() bool { return h.tt.HasText(zh.SettingsSyncNever()) })
		clickControl(h, zh.SettingsSyncNow())
		h.until("sync consent open", func() bool { return s.phase == syncConsent && h.tt.HasText(zh.SettingsSyncYomiConfirm()) })
		assertTwoStepEsc(t, h, "sync", "", func() bool { return s.phase == syncConsent }, func() {
			if s.phase != syncReady {
				t.Fatalf("after Escape: sync phase = %v, want syncReady", s.phase)
			}
		})
	})

	// 4b. Tracking tab: trackerLogin Esc (focus outside TextInput) and token-only cleanup on tab switch / leave.
	t.Run("tracking_login", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
		callback := "http://127.0.0.1:" + freePort(t) + "/tracker/bangumi"
		f := &fakeTrackerLogins{Conn: h.a.conn, trackers: []backend.Tracker{
			{ID: 2, Name: "Bangumi", AuthURL: "https://bangumi.example/oauth/authorize?client_id=2&redirect_uri=" + url.QueryEscape(callback)},
		}}
		h.a.conn, h.a.tracking = f, nil
		t.Cleanup(func() { act(h.a.closeTrackerLogin)() })

		openSettingsTab(h, "tracking")
		h.until("tracking list", func() bool { return h.tt.HasText("Bangumi") })
		h.click(zh.TrackingLoginTo("Bangumi"))
		h.until("tracker login listening", func() bool { return h.a.trackerLogin != nil && h.a.trackerLogin.listening })
		act(func() { h.a.trackerLogin.token = "pasted-token-1" })()
		h.tt.Frame()

		// Switching tabs or leaving Settings must keep the callback listener alive while clearing the pasted token.
		h.click(zh.SettingsTabGeneral())
		h.until("switched to general", func() bool { return h.a.settingsTab == tabGeneral })
		if h.a.trackerLogin == nil || !h.a.trackerLogin.listening {
			t.Fatal("switching tabs closed trackerLogin waiting for browser callback")
		}
		if h.a.trackerLogin.token != "" {
			t.Fatalf("switching tabs did not clear pasted token: %q", h.a.trackerLogin.token)
		}

		openSettingsTab(h, "tracking")
		h.until("tracking back", func() bool { return h.tt.HasText(zh.CommonCancel()) })
		act(func() { h.a.trackerLogin.token = "pasted-token-2" })()
		h.tt.Frame()
		act(h.a.leaveSettings)()
		h.tt.Frame()
		if h.a.trackerLogin == nil || !h.a.trackerLogin.listening {
			t.Fatal("leaving Settings closed trackerLogin waiting for browser callback")
		}
		if h.a.trackerLogin.token != "" {
			t.Fatalf("leaving Settings did not clear pasted token: %q", h.a.trackerLogin.token)
		}

		// Re-entering Tracking, moving focus onto Cancel button, and pressing Esc closes trackerLogin.
		openSettingsTab(h, "tracking")
		h.until("tracking form visible", func() bool { return h.tt.HasText(zh.CommonCancel()) })
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		assertTwoStepEsc(t, h, "tracking", "", func() bool { return h.a.trackerLogin != nil }, nil)
	})

	// 5. Control case: pageShelves keeps shelfRowOpen -> pageShelves -> library priority.
	t.Run("pageShelves_control", func(t *testing.T) {
		w := manageShelves(t)
		w.click(zh.ShelfEdit("周更"))
		w.settle()
		if !w.a.shelfRowOpen() {
			t.Fatal("shelf row did not open")
		}
		w.tt.Key(0, ui.KeyEscape)
		w.tt.Frame()
		if w.a.shelfRowOpen() || w.a.settingsPage != pageShelves || w.a.section != sectionSettings {
			t.Fatalf("first Escape on pageShelves: open=%v page=%q section=%q", w.a.shelfRowOpen(), w.a.settingsPage, w.a.section)
		}
	})

	// 6. Busy-state guards: Escape must NOT dismiss busy inline states or navigate away.
	t.Run("busy_guards", func(t *testing.T) {
		t.Run("server_busy", func(t *testing.T) {
			h := shikiSettingsHarness(t)
			v := h.a.accounts

			// changeBusy
			act(func() {
				v.changing, v.changeBusy = true, true
				v.current = "secret-1"
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if !v.changing || h.a.section != sectionSettings || h.a.settingsTab != tabServer {
				t.Fatalf("Esc bypassed changeBusy: changing=%v section=%q tab=%q", v.changing, h.a.section, h.a.settingsTab)
			}
			act(func() { v.changing, v.changeBusy, v.current = false, false, "" })()

			// user delete busy
			act(func() { v.deleteFor, v.busy = 2, true })()
			h.tt.Frame()
			pressEscapeSettings(h)
			if v.deleteFor != 2 || h.a.section != sectionSettings {
				t.Fatalf("Esc bypassed deleteFor busy: deleteFor=%d section=%q", v.deleteFor, h.a.section)
			}
			act(func() { v.deleteFor, v.busy = 0, false })()

			// user reset busy
			act(func() { v.resetFor, v.busy, v.resetPassword = 2, true, "pw-1" })()
			h.tt.Frame()
			pressEscapeSettings(h)
			if v.resetFor != 2 || h.a.section != sectionSettings {
				t.Fatalf("Esc bypassed resetFor busy: resetFor=%d section=%q", v.resetFor, h.a.section)
			}
			act(func() { v.resetFor, v.busy, v.resetPassword = 0, false, "" })()
		})

		t.Run("library_sources_storage_busy", func(t *testing.T) {
			h := libraryUIHarness(t)
			h.tt.Resize(float32(testerW), float32(1600))

			// categoryDelete busy
			openSettingsTab(h, "library")
			h.until("category list ready", func() bool {
				return h.a.categoryManager != nil && h.a.categoryManager.state.loaded && !h.a.categoryRowBusy() && len(h.a.categoryManager.visibleItems()) > 0
			})
			cat := h.a.categoryManager.visibleItems()[0]
			act(func() {
				h.a.categoryManager.remove = &cat
				h.a.categoryManager.action = categoryDelete
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if h.a.categoryManager.remove == nil || h.a.section != sectionSettings {
				t.Fatalf("Esc bypassed category delete busy: remove=%v section=%q", h.a.categoryManager.remove, h.a.section)
			}
			act(func() { h.a.categoryManager.remove, h.a.categoryManager.action = nil, categoryIdle })()

			// categoryRename busy (action and loading)
			act(func() {
				h.a.drafts.renameID = cat.id
				h.a.categoryManager.action = categoryRename
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if h.a.drafts.renameID != cat.id || h.a.section != sectionSettings {
				t.Fatalf("Esc bypassed category rename busy: renameID=%d section=%q", h.a.drafts.renameID, h.a.section)
			}
			act(func() {
				h.a.categoryManager.action = categoryIdle
				h.a.categoryManager.state.loading = true
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if h.a.drafts.renameID != cat.id || h.a.section != sectionSettings {
				t.Fatalf("Esc bypassed categoryManager.state.loading: renameID=%d section=%q", h.a.drafts.renameID, h.a.section)
			}
			act(func() {
				h.a.drafts.renameID = 0
				h.a.categoryManager.state.loading = false
			})()

			// storeRemove busy
			openSettingsTab(h, "sources")
			h.until("extension stores ready", func() bool {
				return h.a.extensionStores != nil && h.a.extensionStores.state.loaded && !h.a.extensionStores.state.loading && len(h.a.extensionStores.items) > 0
			})
			store := h.a.extensionStores.items[0]
			act(func() {
				h.a.extensionStores.remove = &store
				h.a.extensionStores.action = extensionStoreRemove
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if h.a.extensionStores.remove == nil || h.a.section != sectionSettings {
				t.Fatalf("Esc bypassed store remove busy: remove=%v section=%q", h.a.extensionStores.remove, h.a.section)
			}
			act(func() { h.a.extensionStores.remove, h.a.extensionStores.action = nil, extensionStoreIdle })()

			// storeKeyChange busy
			act(func() {
				h.a.extensionStores.change = &backend.StoreKeyChange{Store: store.id, Fingerprint: store.fingerprint, NewFingerprint: "new"}
				h.a.extensionStores.action = extensionStoreTrust
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if h.a.extensionStores.change == nil || h.a.section != sectionSettings {
				t.Fatalf("Esc bypassed store key change busy: change=%v section=%q", h.a.extensionStores.change, h.a.section)
			}
			act(func() { h.a.extensionStores.change, h.a.extensionStores.action = nil, extensionStoreIdle })()

			// offlineOrphans busy & offlineMoving
			openSettingsTab(h, "storage")
			act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
			h.until("offline page", func() bool { return !h.a.offlineOrphans.busy })
			owner := backend.Account{Instance: backend.Instance{Kind: backend.Suwayomi, ID: "old-instance"}}
			act(func() {
				h.a.offlineOrphans.confirm = &owner
				h.a.offlineOrphans.busy = true
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if h.a.offlineOrphans.confirm == nil || h.a.settingsPage != pageOfflineStorage {
				t.Fatalf("Esc bypassed offlineOrphans.busy: confirm=%v page=%q", h.a.offlineOrphans.confirm, h.a.settingsPage)
			}
			act(func() {
				h.a.offlineOrphans.busy = false
				h.a.offlineMoving = true
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if h.a.offlineOrphans.confirm == nil || h.a.settingsPage != pageOfflineStorage {
				t.Fatalf("Esc bypassed offlineMoving: confirm=%v page=%q", h.a.offlineOrphans.confirm, h.a.settingsPage)
			}
			act(func() { h.a.offlineOrphans.confirm, h.a.offlineMoving = nil, false })()
		})

		t.Run("read_clearing_busy", func(t *testing.T) {
			h := layoutSettings(t)
			h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
			act(func() {
				h.a.openLayoutIndex().confirm = true
				h.a.metaWrites.clearing = true
			})()
			h.tt.Frame()
			pressEscapeSettings(h)
			if !h.a.layoutIndex.confirm || h.a.section != sectionSettings {
				t.Fatalf("Esc bypassed metaWrites.clearing: confirm=%v section=%q", h.a.layoutIndex.confirm, h.a.section)
			}
			act(func() { h.a.layoutIndex.confirm, h.a.metaWrites.clearing = false, false })()
		})
	})

	// 7. Cleanup on leaveSettings(), goTo(), sidebar click, and sidebar arrow keys.
	t.Run("cleanup_on_leave_and_tab_switch", func(t *testing.T) {
		h := shikiSettingsHarness(t)
		v := h.a.accounts
		owner := backend.Account{Instance: backend.Instance{Kind: backend.Suwayomi, ID: "old-instance"}}
		cat := managedCategory{category: category{id: 99, name: "虚构分类"}}
		store := extensionStore{id: "st-1", indexURL: "https://fictional.invalid/index.json"}

		act(func() {
			h.a.openCategoryManager()
			h.a.openExtensionStores()
		})()
		h.until("managers settled", func() bool {
			return !h.a.categoryManager.state.loading && !h.a.extensionStores.state.loading
		})

		seedAll := func() {
			act(func() {
				h.a.askOut = true
				v.changing, v.current, v.next, v.again, v.changeErr = true, "cur", "nxt", "nxt", localesTestError
				v.deleteFor, v.resetFor, v.resetPassword, v.newPassword = 2, 3, "reset-pw", "new-pw"
				h.a.tagManage = tagManage{editing: "热血", text: "草稿", confirm: "恋爱"}
				h.a.categoryManager.remove = &cat
				h.a.drafts.renameID, h.a.drafts.rename, h.a.drafts.renameSent = 99, "草稿", true
				h.a.extensionStores.remove = &store
				h.a.extensionStores.change = &backend.StoreKeyChange{Store: "st-1", Fingerprint: "a", NewFingerprint: "b"}
				h.a.offlineOrphans.confirm = &owner
				h.a.openLayoutIndex().confirm = true
				h.a.localSync = &localSyncView{phase: syncConsent}
			})()
			h.tt.Frame()
		}

		assertAllCleared := func(where string) {
			t.Helper()
			if h.a.askOut || v.changing || v.current != "" || v.next != "" || v.again != "" || v.changeErr != nil ||
				v.deleteFor != 0 || v.resetFor != 0 || v.resetPassword != "" || v.newPassword != "" ||
				h.a.tagManage != (tagManage{}) ||
				h.a.categoryManager.remove != nil || h.a.drafts.renameID != 0 || h.a.drafts.rename != "" || h.a.drafts.renameSent ||
				h.a.extensionStores.remove != nil ||
				h.a.offlineOrphans.confirm != nil || h.a.layoutIndex.confirm || h.a.localSync.phase != syncReady {
				t.Fatalf("%s left inline state behind: askOut=%v changing=%v del=%d reset=%d newPw=%q tag=%+v catRem=%v ren=%d storeRem=%v orphan=%v layout=%v sync=%v",
					where, h.a.askOut, v.changing, v.deleteFor, v.resetFor, v.newPassword, h.a.tagManage,
					h.a.categoryManager.remove != nil, h.a.drafts.renameID,
					h.a.extensionStores.remove != nil,
					h.a.offlineOrphans.confirm != nil, h.a.layoutIndex.confirm, h.a.localSync.phase)
			}
			if h.a.extensionStores.change == nil {
				t.Fatalf("%s unexpectedly cleared extensionStores.change", where)
			}
		}

		// Leaving Settings via leaveSettings() clears all non-busy inline states.
		seedAll()
		act(h.a.leaveSettings)()
		h.tt.Frame()
		assertAllCleared("leaveSettings")

		// Leaving Settings via a.goTo(...) clears all non-busy inline states.
		openSettingsTab(h, tabServer)
		seedAll()
		act(func() { h.a.goTo(sectionDownload) })()
		h.tt.Frame()
		assertAllCleared("goTo")

		// Switching tabs via sidebar click clears all non-busy inline states.
		openSettingsTab(h, tabServer)
		seedAll()
		h.click(zh.SettingsTabGeneral())
		h.until("switched to general", func() bool { return h.a.settingsTab == tabGeneral })
		assertAllCleared("tab switch click")

		// Switching tabs via sidebar arrow keys clears all non-busy inline states.
		h.click(zh.SettingsNavServer())
		h.until("switched to server", func() bool { return h.a.settingsTab == tabServer })
		seedAll()
		// Re-focus the already-selected sidebar item (AutoFocus moved focus into the password input).
		h.click(zh.SettingsNavServer())
		h.tt.Frame()
		h.tt.Key(0, ui.KeyUp)
		h.until("arrow switched away from server", func() bool { return h.a.settingsTab != tabServer })
		assertAllCleared("tab switch arrow")
	})
}

func localesTestError(m locales.Messages) string { return m.SettingsCurrentPasswordRequired() }
