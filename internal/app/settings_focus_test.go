package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo/ui"
)

func settingsFocusedAccess(tt *ui.Tester) (ui.AccessInfo, bool) {
	for _, n := range tt.AccessAll() {
		if n.Focused {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

func focusedName(tt *ui.Tester) string {
	if n, ok := settingsFocusedAccess(tt); ok {
		return n.Name
	}
	return "<NONE>"
}

func assertFocusedName(t *testing.T, tt *ui.Tester, want, step string) {
	t.Helper()
	got := focusedName(tt)
	if got != want {
		t.Fatalf("%s: focused = %q, want %q", step, got, want)
	}
}

func focusButtonByName(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Focus(name); err != nil {
		t.Fatalf("Focus(%q): %v", name, err)
	}
	tt.Frame()
	assertFocusedName(t, tt, name, "precondition focus")
}

func pressKeySettings(h *harness, key ui.Key) {
	h.tt.Key(0, key)
	h.tt.Frame()
}

func TestSettingsFocus_InlineConfirm(t *testing.T) {
	t.Run("server_signOut_and_userDelete", func(t *testing.T) {
		h := shikiSettingsHarness(t)

		t.Run("signOut", func(t *testing.T) {
			openSettingsTab(h, tabServer)
			signOut := zh.SettingsServerSignOut()
			changeServer := zh.SettingsServerChange()

			// Keyboard Enter opens confirmation -> focus lands on Cancel.
			focusButtonByName(t, h.tt, signOut)
			pressKeySettings(h, ui.KeyEnter)
			h.until("sign out confirm open", func() bool { return h.a.askOut && h.tt.HasText(zh.SettingsServerConfirmSignOut()) })
			assertFocusedName(t, h.tt, zh.CommonCancel(), "open sign-out confirm")

			// Keyboard Enter on Cancel closes confirmation and returns focus to Sign Out.
			pressKeySettings(h, ui.KeyEnter)
			h.until("sign out confirm canceled by Enter", func() bool { return !h.a.askOut && h.tt.HasText(signOut) })
			assertFocusedName(t, h.tt, signOut, "after Enter on sign-out Cancel")

			// Subsequent Tab moves forward instead of jumping back to top "Change server".
			pressKeySettings(h, ui.KeyTab)
			if got := focusedName(h.tt); got == "<NONE>" || got == changeServer {
				t.Fatalf("Tab after sign-out cancel jumped to %q (top=%q)", got, changeServer)
			}

			// Repeat with Escape: focus returns to Sign Out and two-step Esc still leaves Settings.
			focusButtonByName(t, h.tt, signOut)
			pressKeySettings(h, ui.KeyEnter)
			h.until("sign out confirm reopened", func() bool { return h.a.askOut })
			assertFocusedName(t, h.tt, zh.CommonCancel(), "reopen sign-out confirm")

			pressEscapeSettings(h)
			if h.a.askOut || h.a.section != sectionSettings || h.a.settingsTab != tabServer {
				t.Fatalf("first Escape did not dismiss sign-out inline: askOut=%v section=%q tab=%q", h.a.askOut, h.a.section, h.a.settingsTab)
			}
			assertFocusedName(t, h.tt, signOut, "after Escape on sign-out confirm")

			pressEscapeSettings(h)
			if h.a.section == sectionSettings {
				t.Fatalf("second Escape did not leave Settings: section=%q", h.a.section)
			}
		})

		t.Run("userDelete", func(t *testing.T) {
			openSettingsTab(h, tabServer)
			h.until("server users ready", func() bool {
				return h.a.accounts != nil && h.a.accounts.loaded && !h.a.accounts.loading && h.tt.HasText("读者丁")
			})
			delLabel := zh.SettingsDeleteUser("读者丁")

			hoverRow(h, "读者丁")
			focusButtonByName(t, h.tt, delLabel)
			pressKeySettings(h, ui.KeyEnter)
			h.until("user delete confirm open", func() bool { return h.a.accounts.deleteFor != 0 })
			assertFocusedName(t, h.tt, zh.CommonCancel(), "open user delete confirm")

			// Enter on Cancel restores focus to the delete button.
			pressKeySettings(h, ui.KeyEnter)
			h.until("user delete canceled by Enter", func() bool { return h.a.accounts.deleteFor == 0 })
			assertFocusedName(t, h.tt, delLabel, "after Enter on user delete Cancel")

			// Escape restores focus to the delete button.
			pressKeySettings(h, ui.KeyEnter)
			h.until("user delete confirm reopened", func() bool { return h.a.accounts.deleteFor != 0 })
			assertFocusedName(t, h.tt, zh.CommonCancel(), "reopen user delete confirm")
			pressEscapeSettings(h)
			if h.a.accounts.deleteFor != 0 {
				t.Fatal("Escape did not dismiss user delete confirm")
			}
			assertFocusedName(t, h.tt, delLabel, "after Escape on user delete confirm")
		})
	})

	t.Run("category_store_orphan", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.tt.Resize(float32(testerW), float32(1600))

		t.Run("categoryDelete", func(t *testing.T) {
			openSettingsTab(h, "library")
			h.until("category list ready", func() bool {
				return h.a.categoryManager != nil && h.a.categoryManager.state.loaded && !h.a.categoryRowBusy() && h.tt.HasText("完结")
			})
			delLabel := zh.SettingsDeleteCategory("完结")

			hoverRow(h, "完结")
			focusButtonByName(t, h.tt, delLabel)
			beforeBounds, _ := settingsFocusedAccess(h.tt)

			pressKeySettings(h, ui.KeyEnter)
			h.until("category delete confirm open", func() bool { return h.a.categoryManager.remove != nil })
			assertFocusedName(t, h.tt, zh.CommonCancel(), "open category delete confirm")

			pressKeySettings(h, ui.KeyEnter)
			h.until("category delete canceled by Enter", func() bool { return h.a.categoryManager.remove == nil })
			assertFocusedName(t, h.tt, delLabel, "after Enter on category delete Cancel")

			// Tabbing from the restored delete button must stay near the row (not jump to top of tab).
			pressKeySettings(h, ui.KeyTab)
			afterTab, ok := settingsFocusedAccess(h.tt)
			if !ok {
				t.Fatal("Tab after category delete cancel lost focus")
			}
			if afterTab.Bounds.Y < beforeBounds.Bounds.Y-40 {
				t.Fatalf("Tab after category delete cancel jumped upward: from y=%.1f to y=%.1f (%q)", beforeBounds.Bounds.Y, afterTab.Bounds.Y, afterTab.Name)
			}

			// Escape restores focus to the category delete button.
			focusButtonByName(t, h.tt, delLabel)
			pressKeySettings(h, ui.KeyEnter)
			h.until("category delete confirm reopened", func() bool { return h.a.categoryManager.remove != nil })
			pressEscapeSettings(h)
			if h.a.categoryManager.remove != nil {
				t.Fatal("Escape did not dismiss category delete confirm")
			}
			assertFocusedName(t, h.tt, delLabel, "after Escape on category delete confirm")
		})

		t.Run("storeRemove", func(t *testing.T) {
			openSettingsTab(h, "sources")
			h.until("extension stores ready", func() bool {
				return h.a.extensionStores != nil && h.a.extensionStores.state.loaded && !h.a.extensionStores.state.loading && h.tt.HasText("虚构旧仓库")
			})
			rmLabel := zh.SettingsRemoveExtensionTooltip("虚构旧仓库")

			focusButtonByName(t, h.tt, rmLabel)
			pressKeySettings(h, ui.KeyEnter)
			h.until("store remove confirm open", func() bool { return h.a.extensionStores.remove != nil })
			assertFocusedName(t, h.tt, zh.CommonCancel(), "open store remove confirm")

			pressKeySettings(h, ui.KeyEnter)
			h.until("store remove canceled by Enter", func() bool { return h.a.extensionStores.remove == nil })
			assertFocusedName(t, h.tt, rmLabel, "after Enter on store remove Cancel")

			pressKeySettings(h, ui.KeyEnter)
			h.until("store remove confirm reopened", func() bool { return h.a.extensionStores.remove != nil })
			pressEscapeSettings(h)
			if h.a.extensionStores.remove != nil {
				t.Fatal("Escape did not dismiss store remove confirm")
			}
			assertFocusedName(t, h.tt, rmLabel, "after Escape on store remove confirm")
		})

		t.Run("offlineOrphan", func(t *testing.T) {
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
			delLabel := zh.SettingsDelete()

			focusButtonByName(t, h.tt, delLabel)
			pressKeySettings(h, ui.KeyEnter)
			h.until("orphan confirm open", func() bool { return h.a.offlineOrphans.confirm != nil })
			assertFocusedName(t, h.tt, zh.CommonCancel(), "open orphan delete confirm")

			pressKeySettings(h, ui.KeyEnter)
			h.until("orphan confirm canceled by Enter", func() bool { return h.a.offlineOrphans.confirm == nil })
			assertFocusedName(t, h.tt, delLabel, "after Enter on orphan delete Cancel")

			pressKeySettings(h, ui.KeyEnter)
			h.until("orphan confirm reopened", func() bool { return h.a.offlineOrphans.confirm != nil })
			pressEscapeSettings(h)
			if h.a.offlineOrphans.confirm != nil {
				t.Fatal("Escape did not dismiss orphan delete confirm")
			}
			assertFocusedName(t, h.tt, delLabel, "after Escape on orphan delete confirm")
		})
	})

	t.Run("tagDelete", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.tt.Resize(float32(testerW), float32(1600))
		h.fake.SetGlobalMeta(tagsKey(1), `{"add":["热血"]}`)
		h.connect()
		h.until("library and tags ready", func() bool {
			return len(h.a.mangas) == 3 && h.a.marksReady(marks.Tags)
		})
		openSettingsTab(h, "library")
		h.until("tag row visible", func() bool { return h.a.marksReady(marks.Tags) && h.tt.HasText("热血") })
		delLabel := zh.LibraryDeleteTagEverywhere("热血")

		hoverRow(h, "热血")
		focusButtonByName(t, h.tt, delLabel)
		pressKeySettings(h, ui.KeyEnter)
		h.until("tag delete confirm open", func() bool { return h.a.tagManage.confirm == "热血" })
		assertFocusedName(t, h.tt, zh.CommonCancel(), "open tag delete confirm")

		pressKeySettings(h, ui.KeyEnter)
		h.until("tag delete canceled by Enter", func() bool { return h.a.tagManage.confirm == "" })
		assertFocusedName(t, h.tt, delLabel, "after Enter on tag delete Cancel")

		pressKeySettings(h, ui.KeyEnter)
		h.until("tag delete confirm reopened", func() bool { return h.a.tagManage.confirm == "热血" })
		pressEscapeSettings(h)
		if h.a.tagManage.confirm != "" {
			t.Fatal("Escape did not dismiss tag delete confirm")
		}
		assertFocusedName(t, h.tt, delLabel, "after Escape on tag delete confirm")
	})

	t.Run("readerLayoutClear", func(t *testing.T) {
		h := layoutSettings(t)
		h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
		clearLabel := zh.ReaderClear()

		focusButtonByName(t, h.tt, clearLabel)
		pressKeySettings(h, ui.KeyEnter)
		h.until("layout clear confirm open", func() bool { return h.a.layoutIndex != nil && h.a.layoutIndex.confirm })
		assertFocusedName(t, h.tt, zh.ReaderCancel(), "open reader layout clear confirm")

		pressKeySettings(h, ui.KeyEnter)
		h.until("layout clear canceled by Enter", func() bool { return !h.a.layoutIndex.confirm })
		assertFocusedName(t, h.tt, clearLabel, "after Enter on reader layout clear Cancel")

		pressKeySettings(h, ui.KeyEnter)
		h.until("layout clear confirm reopened", func() bool { return h.a.layoutIndex.confirm })
		pressEscapeSettings(h)
		if h.a.layoutIndex.confirm {
			t.Fatal("Escape did not dismiss layout clear confirm")
		}
		assertFocusedName(t, h.tt, clearLabel, "after Escape on reader layout clear confirm")
	})

	t.Run("cancelDisabled_doesNotFocusDisabledCancel", func(t *testing.T) {
		h := shikiSettingsHarness(t)
		openSettingsTab(h, tabServer)
		h.until("server users ready", func() bool {
			return h.a.accounts != nil && h.a.accounts.loaded && !h.a.accounts.loading && h.tt.HasText("读者丁")
		})
		v := h.a.accounts
		act(func() {
			v.deleteFor, v.busy = 2, true
		})()
		h.tt.Frame()
		if h.tt.Focused(zh.CommonCancel()) {
			t.Fatalf("disabled Cancel must not receive AutoFocus while busy")
		}
		pressEscapeSettings(h)
		if v.deleteFor != 2 {
			t.Fatalf("Escape bypassed busy state")
		}
		act(func() { v.deleteFor, v.busy = 0, false })()
		h.tt.Frame()
	})
}

func TestSettingsFocus_SubpageEnterAndReturn(t *testing.T) {
	t.Run("about_licenses", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.tt.Resize(float32(testerW), float32(1400))
		h.connect()
		h.until("connected", func() bool { return h.a.screen == screenMain })
		openSettingsTab(h, "about")
		h.until("about tab ready", func() bool { return h.tt.HasText(zh.SettingsAboutLicensesTitle()) })

		opener := zh.SettingsAboutLicensesTitle()
		backLabel := zh.SettingsBackTo(zh.SettingsTabAbout())

		// Enter opens subpage -> focus lands on settings-page-back.
		focusButtonByName(t, h.tt, opener)
		pressKeySettings(h, ui.KeyEnter)
		h.until("licenses page open", func() bool { return h.a.settingsPage == pageLicenses })
		assertFocusedName(t, h.tt, backLabel, "enter licenses subpage")

		// Enter on back button returns to About with opener focused.
		pressKeySettings(h, ui.KeyEnter)
		h.until("returned to about by back button", func() bool { return h.a.settingsPage == "" })
		assertFocusedName(t, h.tt, opener, "return from licenses via back button")

		// Re-enter and return via Escape -> opener focused.
		pressKeySettings(h, ui.KeyEnter)
		h.until("licenses page reopened", func() bool { return h.a.settingsPage == pageLicenses })
		assertFocusedName(t, h.tt, backLabel, "re-enter licenses subpage")

		pressEscapeSettings(h)
		h.until("returned to about by Escape", func() bool { return h.a.settingsPage == "" })
		assertFocusedName(t, h.tt, opener, "return from licenses via Escape")
	})

	t.Run("downloads_scope_and_crossTab_offline", func(t *testing.T) {
		h := shikiSettingsHarness(t)
		openSettingsTab(h, "downloads")
		h.until("downloads tab ready", func() bool { return h.tt.HasText(zh.SettingsDownloadScope()) })

		opener := zh.SettingsDownloadScope()
		backLabel := zh.SettingsBackTo(zh.SettingsTabDownloads())

		focusButtonByName(t, h.tt, opener)
		pressKeySettings(h, ui.KeyEnter)
		h.until("download scope page open", func() bool { return h.a.settingsPage == pageDownloadScope })
		assertFocusedName(t, h.tt, backLabel, "enter download-scope subpage")

		pressKeySettings(h, ui.KeyEnter)
		h.until("returned to downloads via back button", func() bool { return h.a.settingsPage == "" })
		assertFocusedName(t, h.tt, opener, "return from download-scope via back button")

		pressKeySettings(h, ui.KeyEnter)
		h.until("download scope page reopened", func() bool { return h.a.settingsPage == pageDownloadScope })
		pressEscapeSettings(h)
		h.until("returned to downloads via Escape", func() bool { return h.a.settingsPage == "" })
		assertFocusedName(t, h.tt, opener, "return from download-scope via Escape")

		// Cross-tab jump: Downloads -> Storage / Offline reading -> Escape returns to Storage tab with Offline reading row focused.
		focusButtonByName(t, h.tt, zh.SettingsOfflineReading())
		pressKeySettings(h, ui.KeyEnter)
		h.until("cross-tab offline page open", func() bool {
			return h.a.settingsTab == "storage" && h.a.settingsPage == pageOfflineStorage
		})
		assertFocusedName(t, h.tt, zh.SettingsBackTo(zh.SettingsTabStorage()), "enter cross-tab offline storage subpage")

		pressEscapeSettings(h)
		h.until("returned to storage tab", func() bool { return h.a.settingsTab == "storage" && h.a.settingsPage == "" })
		assertFocusedName(t, h.tt, zh.SettingsOfflineReading(), "return from cross-tab offline storage to storage tab")
	})

	t.Run("read_readerKeys", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.tt.Resize(float32(testerW), float32(1600))
		h.connect()
		h.until("connected", func() bool { return h.a.screen == screenMain })
		openSettingsTab(h, "read")
		h.until("read tab ready", func() bool { return h.tt.HasText(zh.SettingsReaderOperations()) })

		opener := zh.SettingsReaderOperations()
		backLabel := zh.SettingsBackTo(zh.SettingsTabRead())

		focusButtonByName(t, h.tt, opener)
		pressKeySettings(h, ui.KeyEnter)
		h.until("reader keys page open", func() bool { return h.a.settingsPage == pageReaderKeys })
		assertFocusedName(t, h.tt, backLabel, "enter reader-keys subpage")

		pressEscapeSettings(h)
		h.until("returned to read tab", func() bool { return h.a.settingsPage == "" })
		assertFocusedName(t, h.tt, opener, "return from reader-keys via Escape")
	})
}
