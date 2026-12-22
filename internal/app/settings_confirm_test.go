package app

import (
	"image/color"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo/ui"
)

func TestSettingsConfirmVariant(t *testing.T) {
	if got := settingsConfirmVariant(settingsConfirmOpts{}); got != btnDanger {
		t.Fatalf("default variant: got %v, want btnDanger", got)
	}
	if got := settingsConfirmVariant(settingsConfirmOpts{ConfirmVariant: btnGlass, ConfirmVariantSet: true}); got != btnGlass {
		t.Fatalf("explicit btnGlass: got %v, want btnGlass", got)
	}
	if got := settingsConfirmVariant(settingsConfirmOpts{ConfirmVariant: btnPrimary}); got != btnPrimary {
		t.Fatalf("btnPrimary: got %v, want btnPrimary", got)
	}
	if got := settingsConfirmVariant(settingsConfirmOpts{ConfirmVariant: btnDanger}); got != btnDanger {
		t.Fatalf("btnDanger: got %v, want btnDanger", got)
	}
}

func TestReaderMetaClearConfirmKeepsGlassButtonStyle(t *testing.T) {
	h := layoutSettings(t)
	h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
	clickRowButton(h, zh.ReaderClear())
	h.until("clear confirm open", func() bool { return h.tt.HasText(zh.ReaderClearAll()) })
	h.tt.MoveTo(ui.Point{X: 1, Y: 1})
	h.settle()

	var cancelBtn, confirmBtn *ui.AccessInfo
	for _, n := range h.tt.AccessAll() {
		if n.Role != ui.RoleButton {
			continue
		}
		switch n.Name {
		case zh.ReaderCancel():
			n := n
			cancelBtn = &n
		case zh.ReaderClearAll():
			n := n
			confirmBtn = &n
		}
	}
	if cancelBtn == nil || confirmBtn == nil {
		t.Fatalf("expected both cancel and confirm buttons, got cancel=%+v confirm=%+v", cancelBtn, confirmBtn)
	}

	// Sample an interior background pixel near the left padding of both buttons.
	// ReaderClearAll must match ReaderCancel's neutral glass fill rather than red btnDanger.
	img := h.tt.Image()
	sample := func(b ui.Rect) color.NRGBA {
		x := int(b.X + 6)
		y := int(b.Y + b.H/2)
		return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	}
	cancelCol := sample(cancelBtn.Bounds)
	confirmCol := sample(confirmBtn.Bounds)
	if absDiffU8(cancelCol.R, confirmCol.R) > 8 || absDiffU8(cancelCol.G, confirmCol.G) > 8 || absDiffU8(cancelCol.B, confirmCol.B) > 8 {
		t.Fatalf("expected ReaderClearAll to keep glass style matching ReaderCancel (%+v), got %+v", cancelCol, confirmCol)
	}

	// Clicking Cancel dismisses the inline confirmation.
	clickRowButton(h, zh.ReaderCancel())
	h.until("clear confirm closed", func() bool { return !h.a.layoutIndex.confirm && h.tt.HasText(zh.ReaderClear()) })
}

func TestSettingsConfirmFocusMatchesMain(t *testing.T) {
	// 1. layoutIndexState: opening confirmation keeps focus on Cancel.
	t.Run("layoutIndexState", func(t *testing.T) {
		h := layoutSettings(t)
		h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
		clickRowButton(h, zh.ReaderClear())
		h.until("clear confirm open", func() bool { return h.tt.HasText(zh.ReaderClearAll()) })
		if !h.tt.Focused(zh.ReaderCancel()) {
			t.Fatalf("expected focus on %q after opening layout clear confirm", zh.ReaderCancel())
		}
	})

	// 2. storeRow & 3. offlineOrphanRows: opening confirmation keeps focus on Cancel.
	h := libraryUIHarness(t)
	h.tt.Resize(float32(testerW), float32(1600))

	t.Run("storeRow", func(t *testing.T) {
		openSettingsTab(h, "sources")
		h.until("extension stores", func() bool { return h.tt.HasText("虚构主仓库") && h.tt.HasText("虚构旧仓库") })
		h.click(zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
		h.until("store remove confirm", func() bool { return h.tt.HasText(zh.SettingsRemoveExtensionPrompt("虚构旧仓库")) })
		if !h.tt.Focused(zh.CommonCancel()) {
			t.Fatalf("expected focus on %q after opening store removal confirm", zh.CommonCancel())
		}
		h.click(zh.CommonCancel())
		h.until("store remove canceled", func() bool { return h.a.extensionStores.remove == nil })
	})

	t.Run("offlineOrphanRows", func(t *testing.T) {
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
		if !h.tt.Focused(zh.CommonCancel()) {
			t.Fatalf("expected focus on %q after opening offline orphan confirm", zh.CommonCancel())
		}
	})

	// 4. userRow: opening delete confirmation must NOT move focus onto the danger Delete button.
	t.Run("userRow", func(t *testing.T) {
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

		hoverRow(h, "读者丁")
		h.click(zh.SettingsDeleteUser("读者丁"))
		h.until("user delete confirm", func() bool {
			return h.a.accounts.deleteFor != 0 && h.tt.HasText(zh.SettingsDeleteUserPrompt("读者丁"))
		})
		if h.tt.Focused(zh.SettingsActionDelete()) {
			t.Fatalf("expected focus NOT to land on %q after opening user delete confirm", zh.SettingsActionDelete())
		}
		h.tt.KeyPress(0, ui.KeyEnter)
		h.settle()
		if h.a.accounts.deleteFor == 0 || !h.tt.HasText(zh.SettingsDeleteUserPrompt("读者丁")) {
			t.Fatalf("pressing Enter immediately after opening user delete confirm must not delete user")
		}
	})
}

func TestSettingsConfirmPrimitivesCancelAndConfirm(t *testing.T) {
	// 1. Category deletion confirmation.
	h := libraryUIHarness(t)
	h.tt.Resize(float32(testerW), float32(1600))
	openSettingsTab(h, "library")
	h.until("category list", func() bool { return h.tt.HasText("完结") })

	hoverRow(h, "完结")
	h.click(zh.SettingsDeleteCategory("完结"))
	h.until("category delete confirm", func() bool {
		return h.a.categoryManager.remove != nil && h.tt.HasText(zh.SettingsCategoryDeletePrompt("完结"))
	})
	h.click(zh.CommonCancel())
	h.until("category delete canceled", func() bool { return h.a.categoryManager.remove == nil })

	// 2. Extension store removal and key-trust confirmations.
	openSettingsTab(h, "sources")
	h.until("extension stores", func() bool { return h.tt.HasText("虚构主仓库") && h.tt.HasText("虚构旧仓库") })
	h.click(zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
	h.until("store remove confirm", func() bool { return h.tt.HasText(zh.SettingsRemoveExtensionPrompt("虚构旧仓库")) })
	h.click(zh.CommonCancel())
	h.until("store remove canceled", func() bool { return h.a.extensionStores.remove == nil })

	e := h.a.extensionStores
	first := e.items[0]
	act(func() {
		e.change = &backend.StoreKeyChange{Store: first.id, Fingerprint: "old-fp", NewFingerprint: "new-fp"}
	})()
	h.until("key trust confirm", func() bool { return h.tt.HasText(zh.SettingsExtensionKeyTrust()) })
	h.click(zh.CommonCancel())
	h.until("key trust canceled", func() bool { return e.change == nil })

	// 3. Offline orphan deletion confirmation.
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
	h.click(zh.CommonCancel())
	h.until("orphan confirm canceled", func() bool { return h.a.offlineOrphans.confirm == nil })
}

func TestSettingsConfirmAccountAndUsers(t *testing.T) {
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

	// Sign-out inline confirmation.
	h.click(zh.SettingsServerSignOut())
	h.until("sign out confirm open", func() bool { return h.a.askOut && h.tt.HasText(zh.SettingsServerConfirmSignOut()) })
	h.click(zh.CommonCancel())
	h.until("sign out confirm canceled", func() bool { return !h.a.askOut })

	// User deletion inline confirmation.
	hoverRow(h, "读者丁")
	h.click(zh.SettingsDeleteUser("读者丁"))
	h.until("user delete confirm", func() bool {
		return h.a.accounts.deleteFor != 0 && h.tt.HasText(zh.SettingsDeleteUserPrompt("读者丁"))
	})
	h.click(zh.CommonCancel())
	h.until("user delete canceled", func() bool { return h.a.accounts.deleteFor == 0 })
}
