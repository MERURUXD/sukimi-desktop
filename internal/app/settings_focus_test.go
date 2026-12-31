package app

import (
	"bytes"
	"log"
	"os"
	"strings"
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
			h.a.armSettingsConfirmCancel(userDeleteKey(2))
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

	t.Run("unmountedOpener_fallsBackToActiveTab", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.tt.Resize(float32(testerW), float32(1600))
		openSettingsTab(h, "storage")
		act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
		h.until("offline page open", func() bool {
			return h.a.settingsPage == pageOfflineStorage && h.tt.HasText(zh.SettingsOfflineReading())
		})
		assertFocusedName(t, h.tt, zh.SettingsBackTo(zh.SettingsTabStorage()), "enter offline storage subpage")

		// Unmount the pageOfflineStorage opener row on the parent storage tab before returning.
		act(func() { h.a.offlineRoot = "" })()
		pressEscapeSettings(h)
		h.until("returned to storage tab", func() bool { return h.a.settingsPage == "" })
		if h.a.settingsPageRefocus || h.a.settingsPageOpener != "" {
			t.Fatalf("stale subpage refocus left armed: refocus=%v opener=%q", h.a.settingsPageRefocus, h.a.settingsPageOpener)
		}
		assertFocusedName(t, h.tt, zh.SettingsTabStorage(), "fallback focus on active storage tab when opener unmounted")
	})
}

func TestSettingsFocus_AsyncRefreshAndRecovery(t *testing.T) {
	// 1. Background async UI refresh (touch) must not pull user-moved focus from Confirm back to Cancel.
	t.Run("asyncRefresh_keepsFocusOnConfirm_layoutIndex", func(t *testing.T) {
		h := layoutSettings(t)
		h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
		clearLabel := zh.ReaderClear()

		focusButtonByName(t, h.tt, clearLabel)
		pressKeySettings(h, ui.KeyEnter)
		h.until("layout clear confirm open", func() bool { return h.a.layoutIndex != nil && h.a.layoutIndex.confirm })
		assertFocusedName(t, h.tt, zh.ReaderCancel(), "initial focus on Cancel")

		// Normal keyboard Tab moves focus from Cancel to Confirm.
		pressKeySettings(h, ui.KeyTab)
		assertFocusedName(t, h.tt, zh.ReaderClearAll(), "after Tab to Confirm")

		// Background async UI refresh rebuilds the ui.Dynamic reading epoch.
		touch()
		h.tt.Frame()
		assertFocusedName(t, h.tt, zh.ReaderClearAll(), "after background touch() while Confirm focused")

		// Shift+Tab back to Cancel and Enter cancels cleanly and restores focus to Clear.
		h.tt.Key(ui.Shift, ui.KeyTab)
		h.tt.Frame()
		assertFocusedName(t, h.tt, zh.ReaderCancel(), "after Shift+Tab back to Cancel")
		pressKeySettings(h, ui.KeyEnter)
		h.until("layout clear canceled", func() bool { return !h.a.layoutIndex.confirm })
		assertFocusedName(t, h.tt, clearLabel, "after canceling layout clear")
	})

	t.Run("asyncRefresh_keepsFocusOnConfirm_offlineOrphan", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.tt.Resize(float32(testerW), float32(1600))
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

		focusButtonByName(t, h.tt, zh.SettingsDelete())
		pressKeySettings(h, ui.KeyEnter)
		h.until("orphan confirm open", func() bool { return h.a.offlineOrphans.confirm != nil })
		assertFocusedName(t, h.tt, zh.CommonCancel(), "initial focus on orphan Cancel")

		pressKeySettings(h, ui.KeyTab)
		assertFocusedName(t, h.tt, zh.SettingsDelete(), "after Tab to orphan Confirm")

		// Background async refresh rebuilds offlineOrphanRows.
		touch()
		h.tt.Frame()
		assertFocusedName(t, h.tt, zh.SettingsDelete(), "after background touch() while orphan Confirm focused")
	})

	// 2. Canceling while the trigger button is temporarily disabled must not swallow the refocus flag;
	// focus restores reliably once the button becomes enabled.
	t.Run("disabledTarget_preservesRefocusUntilEnabled", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.tt.Resize(float32(testerW), float32(1600))
		openSettingsTab(h, "library")
		h.until("category list ready", func() bool {
			return h.a.categoryManager != nil && h.a.categoryManager.state.loaded && !h.a.categoryRowBusy() && h.tt.HasText("完结")
		})
		delLabel := zh.SettingsDeleteCategory("完结")

		hoverRow(h, "完结")
		focusButtonByName(t, h.tt, delLabel)
		pressKeySettings(h, ui.KeyEnter)
		h.until("category delete confirm open", func() bool { return h.a.categoryManager.remove != nil })
		assertFocusedName(t, h.tt, zh.CommonCancel(), "open category delete confirm")
		catID := h.a.categoryManager.remove.id

		// Background reload marks the row busy (off=true) while m.action is still idle.
		act(func() { h.a.categoryManager.state.loading = true })()
		h.tt.Frame()

		// Pressing Escape cancels the confirmation while the delete button is disabled.
		pressEscapeSettings(h)
		if h.a.categoryManager.remove != nil {
			t.Fatal("Escape did not dismiss category delete confirm while loading")
		}
		if h.a.settingsConfirmRefocus != catDeleteKey(catID) {
			t.Fatalf("refocus flag was swallowed while target disabled: got %q, want %q", h.a.settingsConfirmRefocus, catDeleteKey(catID))
		}

		// Background reload finishes -> delete button re-enables and receives focus.
		act(func() { h.a.categoryManager.state.loading = false })()
		h.tt.Frame()
		assertFocusedName(t, h.tt, delLabel, "after disabled category delete button re-enables")
		if h.a.settingsConfirmRefocus != "" {
			t.Fatalf("refocus flag not cleared after restoring focus: %q", h.a.settingsConfirmRefocus)
		}
	})

	// 2b. While waiting for a temporarily disabled refocus target to become enabled, if the user
	// actively moves focus via Tab or clicks another control, background refresh re-enabling the
	// original target must not steal focus back.
	t.Run("disabledTarget_userTabCancelsDeferredRefocus", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.tt.Resize(float32(testerW), float32(1600))
		openSettingsTab(h, "library")
		h.until("category list ready", func() bool {
			return h.a.categoryManager != nil && h.a.categoryManager.state.loaded && !h.a.categoryRowBusy() && h.tt.HasText("完结")
		})
		delLabel := zh.SettingsDeleteCategory("完结")

		hoverRow(h, "完结")
		focusButtonByName(t, h.tt, delLabel)
		pressKeySettings(h, ui.KeyEnter)
		h.until("category delete confirm open", func() bool { return h.a.categoryManager.remove != nil })
		assertFocusedName(t, h.tt, zh.CommonCancel(), "open category delete confirm")

		// Background reload disables the delete button before user cancels via Escape.
		act(func() { h.a.categoryManager.state.loading = true })()
		h.tt.Frame()
		pressEscapeSettings(h)
		if h.a.categoryManager.remove != nil {
			t.Fatal("Escape did not dismiss category delete confirm while loading")
		}

		// User actively presses Tab to move focus to another control while waiting.
		pressKeySettings(h, ui.KeyTab)
		movedTo := focusedName(h.tt)
		if movedTo == "<NONE>" || movedTo == delLabel {
			t.Fatalf("expected Tab to move focus to another control while target disabled, got %q", movedTo)
		}

		// Background reload finishes and re-enables the delete button: focus must remain where the user moved it.
		act(func() { h.a.categoryManager.state.loading = false })()
		h.tt.Frame()
		assertFocusedName(t, h.tt, movedTo, "background refresh must not steal focus after user Tabbed")
		if h.a.settingsConfirmRefocus != "" {
			t.Fatalf("deferred refocus flag not cleared after user Tabbed: %q", h.a.settingsConfirmRefocus)
		}
	})

	t.Run("disabledTarget_userClickCancelsDeferredRefocus", func(t *testing.T) {
		h := libraryUIHarness(t)
		h.tt.Resize(float32(testerW), float32(1600))
		openSettingsTab(h, "library")
		h.until("category list ready", func() bool {
			return h.a.categoryManager != nil && h.a.categoryManager.state.loaded && !h.a.categoryRowBusy() && h.tt.HasText("完结")
		})
		delLabel := zh.SettingsDeleteCategory("完结")

		hoverRow(h, "完结")
		focusButtonByName(t, h.tt, delLabel)
		pressKeySettings(h, ui.KeyEnter)
		h.until("category delete confirm open", func() bool { return h.a.categoryManager.remove != nil })
		assertFocusedName(t, h.tt, zh.CommonCancel(), "open category delete confirm")

		// Background reload disables the delete button before user cancels via Escape.
		act(func() { h.a.categoryManager.state.loading = true })()
		h.tt.Frame()
		pressEscapeSettings(h)
		if h.a.categoryManager.remove != nil {
			t.Fatal("Escape did not dismiss category delete confirm while loading")
		}

		// User actively clicks another enabled control on the same tab (e.g., a switch, checkbox, or text field).
		var other ui.AccessInfo
		found := false
		for _, n := range h.tt.AccessAll() {
			if (n.Role == ui.RoleSwitch || n.Role == ui.RoleCheckBox || n.Role == ui.RoleTextField) && !n.Disabled && !n.Bounds.Empty() {
				other = n
				found = true
				break
			}
		}
		if !found {
			t.Fatal("no clickable enabled control found on library tab")
		}
		h.tt.ClickAt(ui.Point{X: other.Bounds.X + other.Bounds.W/2, Y: other.Bounds.Y + other.Bounds.H/2})
		h.tt.Frame()
		clickedName := focusedName(h.tt)
		if clickedName == "<NONE>" || clickedName == delLabel {
			t.Fatalf("expected clicking another control (%q) to focus it, got %q", other.Name, clickedName)
		}

		// Background reload finishes and re-enables the delete button: focus must remain on the clicked control.
		act(func() { h.a.categoryManager.state.loading = false })()
		h.tt.Frame()
		assertFocusedName(t, h.tt, clickedName, "background refresh must not steal focus after user clicked another control")
		if h.a.settingsConfirmRefocus != "" {
			t.Fatalf("deferred refocus flag not cleared after user clicked another control: %q", h.a.settingsConfirmRefocus)
		}
	})

	// 3. When the trigger target is unmounted on cancel, clear the refocus flag and move focus
	// to an available mounted Settings control instead of leaving focus at <NONE>.
	t.Run("unmountedTarget_fallsBackReliably", func(t *testing.T) {
		t.Run("offlineOrphan_unmounted", func(t *testing.T) {
			h := libraryUIHarness(t)
			h.tt.Resize(float32(testerW), float32(1600))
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

			focusButtonByName(t, h.tt, zh.SettingsDelete())
			pressKeySettings(h, ui.KeyEnter)
			h.until("orphan confirm open", func() bool { return h.a.offlineOrphans.confirm != nil })

			// Simulate orphan list clearing in the background before user presses Escape.
			act(func() { h.a.offlineOrphans.items = nil })()
			pressEscapeSettings(h)
			if h.a.offlineOrphans.confirm != nil {
				t.Fatal("Escape did not dismiss orphan confirm")
			}
			if h.a.settingsConfirmRefocus != "" {
				t.Fatalf("stale refocus flag left after unmounted orphan: %q", h.a.settingsConfirmRefocus)
			}
			assertFocusedName(t, h.tt, zh.SettingsBackTo(zh.SettingsTabStorage()), "fallback focus on subpage back button")
		})

		t.Run("layoutIndex_unmounted", func(t *testing.T) {
			h := layoutSettings(t)
			h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
			focusButtonByName(t, h.tt, zh.ReaderClear())
			pressKeySettings(h, ui.KeyEnter)
			h.until("layout clear confirm open", func() bool { return h.a.layoutIndex != nil && h.a.layoutIndex.confirm })

			// Simulate remembered layouts becoming empty before cancel.
			act(func() { h.a.prefAccount(false).ClearAll() })()
			pressEscapeSettings(h)
			if h.a.layoutIndex.confirm {
				t.Fatal("Escape did not dismiss layout clear confirm")
			}
			if h.a.settingsConfirmRefocus != "" {
				t.Fatalf("stale refocus flag left after unmounted layout clear: %q", h.a.settingsConfirmRefocus)
			}
			assertFocusedName(t, h.tt, zh.SettingsTabRead(), "fallback focus on active Read tab")
		})
	})

	// 4. Two simultaneous inline confirmations on the same tab must not produce duplicate-key warnings.
	t.Run("simultaneousConfirms_noDuplicateKeyWarning", func(t *testing.T) {
		var logged bytes.Buffer
		log.SetOutput(&logged)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })

		h := shikiSettingsHarness(t)
		openSettingsTab(h, tabServer)
		h.until("server users ready", func() bool {
			return h.a.accounts != nil && h.a.accounts.loaded && !h.a.accounts.loading && h.tt.HasText("读者丁")
		})

		// Open sign-out confirm via keyboard, then also open user-delete confirm simultaneously.
		focusButtonByName(t, h.tt, zh.SettingsServerSignOut())
		pressKeySettings(h, ui.KeyEnter)
		h.until("sign out confirm open", func() bool { return h.a.askOut })

		hoverRow(h, "读者丁")
		focusButtonByName(t, h.tt, zh.SettingsDeleteUser("读者丁"))
		pressKeySettings(h, ui.KeyEnter)
		h.until("both confirms open", func() bool { return h.a.askOut && h.a.accounts.deleteFor != 0 })
		h.tt.Frame()

		if s := logged.String(); strings.Contains(s, "given twice") {
			t.Fatalf("simultaneous inline confirmations triggered duplicate key warning: %s", s)
		}
	})

	// 5. Canceling a store key change before the store list is loaded must not leave a stale refocus
	// key that later steals focus when the store list arrives.
	t.Run("storeKeyChange_canceledBeforeListLoaded_doesNotStealFocusLater", func(t *testing.T) {
		h := shikiSettingsHarness(t)
		openSettingsTab(h, "sources")
		h.until("sources tab open", func() bool { return h.a.settingsTab == "sources" })

		// Simulate key change recorded while store list is still empty/unloaded.
		act(func() {
			e := h.a.openExtensionStores()
			e.items = nil
			e.change = &backend.StoreKeyChange{Store: "store-1", Fingerprint: "old-fp", NewFingerprint: "new-fp"}
		})()
		h.tt.Frame()

		// Pressing Escape dismisses e.change without arming an unmatchable refocus key.
		pressEscapeSettings(h)
		if h.a.extensionStores.change != nil {
			t.Fatal("Escape did not dismiss pending store key change")
		}
		if h.a.settingsConfirmRefocus != "" {
			t.Fatalf("unloaded store key change left stale refocus key: %q", h.a.settingsConfirmRefocus)
		}

		// Focus something else, then load the store into e.items -> refresh button must not steal focus.
		focusButtonByName(t, h.tt, zh.SettingsActionBack())
		act(func() {
			e := h.a.extensionStores
			e.state.loaded = true
			e.items = []extensionStore{{id: "store-1", indexURL: "https://example.invalid/repo", name: "虚构签名仓库", fingerprint: "old-fp"}}
		})()
		h.tt.Frame()
		assertFocusedName(t, h.tt, zh.SettingsActionBack(), "loading stores later must not steal focus")
	})
}
