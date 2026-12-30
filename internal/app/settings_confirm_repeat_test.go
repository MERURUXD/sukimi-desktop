package app

import (
	"image/color"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/egoist/mygo/ui"
)

// clickRepeatedly clicks the center of the button named label, then clicks the
// same point twice more within the multi-click interval, the view refreshing in
// between as it does while downloads run.
func clickRepeatedly(h *harness, label string) {
	h.t.Helper()
	node, ok := h.tt.AccessNamed(label)
	if !ok {
		h.t.Fatalf("no button %q: %q", label, h.tt.Texts())
	}
	at := ui.Point{X: node.Bounds.X + node.Bounds.W/2, Y: node.Bounds.Y + node.Bounds.H/2}
	h.tt.ClickAt(at)
	h.tt.Frame()
	for range 2 {
		h.tt.Advance(350 * time.Millisecond)
		act(func() {})()
		h.tt.Frame()
		h.tt.ClickAt(at)
		h.tt.Frame()
	}
}

func shikiAdminSettings(t *testing.T) *harness {
	t.Helper()
	s := shikitest.Start(t)
	s.AddUser("读者丁", "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), 2200)
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("server tab", func() bool { return h.tt.HasText(zh.SettingsServerSignOut()) && h.tt.HasText("读者丁") })
	h.settle()
	return h
}

// An inline confirmation takes the place of its trigger, so the rest of a
// double click lands on the confirm button and must not run it. Once it has
// been up for a while it takes a click, even if the view refreshed just before.
func TestInlineConfirmIgnoresRepeatClick(t *testing.T) {
	check := func(t *testing.T, open bool) {
		t.Helper()
		if !open {
			t.Fatal("repeated clicks on the trigger went through the confirmation")
		}
	}
	confirm := func(h *harness, label string, ran func() bool) {
		h.t.Helper()
		h.settle()
		remakeThenWait(h)
		h.click(label)
		h.tt.Frame()
		if !ran() {
			h.t.Fatal("a later click did not confirm")
		}
	}
	t.Run("sign out", func(t *testing.T) {
		h := shikiAdminSettings(t)
		clickRepeatedly(h, zh.SettingsServerSignOut())
		check(t, h.a.askOut)
		confirm(h, zh.SettingsServerConfirmSignOut(), func() bool { return !h.a.askOut })
	})
	t.Run("user", func(t *testing.T) {
		h := shikiAdminSettings(t)
		hoverRow(h, "读者丁")
		clickRepeatedly(h, zh.SettingsDeleteUser("读者丁"))
		check(t, h.a.accounts.deleteFor != 0 && !h.a.accounts.busy && h.tt.HasText(zh.SettingsDeleteUserPrompt("读者丁")))
		confirm(h, zh.SettingsActionDelete(), func() bool { return h.a.accounts.busy || h.a.accounts.deleteFor == 0 })
	})
	t.Run("offline copies", func(t *testing.T) {
		h := libraryUIHarness(t)
		openSettingsTab(h, "storage")
		act(func() { h.a.openSettingsPage(pageOfflineStorage) })()
		h.until("offline page", func() bool { return h.tt.HasText(zh.SettingsOfflineReading()) && !h.a.offlineOrphans.busy })
		owner := backend.Account{Instance: backend.Instance{Kind: backend.Suwayomi, ID: "old-instance"}}
		act(func() { h.a.offlineOrphans.items = []offline.Orphan{{Owner: owner, Chapters: 2, Bytes: 4096}} })()
		h.settle()
		clickRepeatedly(h, zh.SettingsDelete())
		check(t, h.a.offlineOrphans.confirm != nil && !h.a.offlineOrphans.busy)
		confirm(h, zh.SettingsDelete(), func() bool { return h.a.offlineOrphans.busy || h.a.offlineOrphans.confirm == nil })
	})
	t.Run("reader settings", func(t *testing.T) {
		h := layoutSettings(t)
		h.until("count of two manga", func() bool { return h.tt.HasText(zh.ReaderMetaRemembered(2)) })
		h.settle()
		clickRepeatedly(h, zh.ReaderClear())
		check(t, h.a.layoutIndex.confirm && !h.a.metaWrites.busy())
		confirm(h, zh.ReaderClearAll(), func() bool { return !h.a.layoutIndex.confirm })
	})
	t.Run("extension store", func(t *testing.T) {
		h := libraryUIHarness(t)
		openSettingsTab(h, "sources")
		h.until("stores", func() bool { return h.tt.HasText("虚构旧仓库") })
		h.settle()
		clickRepeatedly(h, zh.SettingsRemoveExtensionTooltip("虚构旧仓库"))
		check(t, h.a.extensionStores.remove != nil && h.a.extensionStores.action == extensionStoreIdle)
		confirm(h, zh.SettingsRemove(), func() bool {
			return h.a.extensionStores.remove == nil || h.a.extensionStores.action != extensionStoreIdle
		})
	})
	t.Run("shelf", func(t *testing.T) {
		w := manageShelves(t)
		clickRepeatedly(w.harness, zh.SettingsDeleteCategory("周更"))
		check(t, w.a.shelfManage.mode == shelfRowDelete && !w.a.shelfManageOff())
		confirm(w.harness, zh.SettingsActionDelete(), func() bool {
			return w.a.shelfManage.mode != shelfRowDelete || w.a.shelfManageOff()
		})
	})
	t.Run("shelf editor", func(t *testing.T) {
		w := manageShelves(t)
		w.click(zh.ShelfEdit("快追平"))
		w.settle()
		w.click(zh.ShelfOptions())
		w.settle()
		w.click(zh.ShelfOptionPin())
		w.settle()
		clickRepeatedly(w.harness, zh.CommonCancel())
		check(t, w.a.shelfEditor != nil && w.a.shelfEditor.open)
	})
	t.Run("tag", func(t *testing.T) {
		h := tagSettings(t)
		hoverRow(h, "热血")
		clickRepeatedly(h, zh.LibraryDeleteTagEverywhere("热血"))
		check(t, h.a.tagManage.confirm == "热血" && !h.a.tagBusy)
		confirm(h, zh.SettingsActionDelete(), func() bool { return h.a.tagManage.confirm == "" })
		h.until("tag deleted", func() bool { return !h.a.tagBusy && h.tt.HasText(zh.LibraryTagsEmpty()) })
	})
}

// Only a pointer can repeat a click by accident; the keyboard confirms at once.
func TestInlineConfirmKeyboardIsImmediate(t *testing.T) {
	h := shikiAdminSettings(t)
	h.click(zh.SettingsServerSignOut())
	h.tt.Frame()
	for range 8 {
		if h.tt.Focused(zh.SettingsServerConfirmSignOut()) {
			break
		}
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
	}
	if !h.tt.Focused(zh.SettingsServerConfirmSignOut()) {
		t.Fatal("Tab does not reach the confirm button")
	}
	h.tt.KeyPress(0, ui.KeyEnter)
	h.tt.Frame()
	if h.a.askOut {
		t.Fatal("Enter did not confirm")
	}
}

// Asking to delete from the keyboard leaves the focus on Cancel, as in the other lists.
func TestTagDeleteFocusesCancel(t *testing.T) {
	h := tagSettings(t)
	label := zh.LibraryDeleteTagEverywhere("热血")
	for range 200 {
		if h.tt.Focused(label) {
			break
		}
		h.tt.Key(0, ui.KeyTab)
	}
	h.tt.KeyPress(0, ui.KeyEnter)
	h.tt.Frame()
	if h.a.tagManage.confirm != "热血" || !h.tt.Focused(zh.CommonCancel()) {
		t.Fatalf("after Enter: confirm %q, Cancel focused %v", h.a.tagManage.confirm, h.tt.Focused(zh.CommonCancel()))
	}
}

func tagSettings(t *testing.T) *harness {
	t.Helper()
	h := tagsHarness(t, map[string]string{tagsKey(1): `{"add":["热血"]}`})
	h.tt.Resize(float32(testerW), 1600)
	openSettingsTab(h, "library")
	h.until("tag row", func() bool { return h.a.marksReady(marks.Tags) && h.tt.HasText("热血") })
	h.settle()
	return h
}

func TestTagDeleteConfirmIsRed(t *testing.T) {
	h := tagSettings(t)
	red := func(label string) int {
		node, ok := h.tt.AccessNamed(label)
		if !ok {
			t.Fatal("no delete button")
		}
		img, b, n := h.tt.Image(), node.Bounds, 0
		for y := int(b.Y); y < int(b.Y+b.H); y++ {
			for x := int(b.X); x < int(b.X+b.W); x++ {
				c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
				if int(c.R)-int(c.G) > 60 && int(c.R)-int(c.B) > 60 {
					n++
				}
			}
		}
		return n
	}
	for _, dark := range []bool{true, false} {
		act(func() { h.a.tagManage.confirm = "" })()
		h.tt.SetDark(dark)
		h.settle()
		if n := red(zh.LibraryDeleteTagEverywhere("热血")); n != 0 {
			t.Fatalf("dark=%v: the first step is already red (%d pixels)", dark, n)
		}
		hoverRow(h, "热血")
		h.click(zh.LibraryDeleteTagEverywhere("热血"))
		h.tt.MoveTo(ui.Point{X: 1, Y: 1})
		h.settle()
		if n := red(zh.SettingsActionDelete()); n < 20 {
			t.Fatalf("dark=%v: the confirming step has %d red pixels", dark, n)
		}
	}
}
