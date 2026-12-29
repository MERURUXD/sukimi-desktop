package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/egoist/mygo/ui"
)

// A row that opens a folder is itself the button, and its description says so.
func TestFolderRowIsTheButton(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.openSettings(zh.SettingsTabAbout())
	row, ok := buttonNamed(h, zh.SettingsDataDirectory())
	if !ok || row.W < 400 {
		t.Fatalf("the data directory row should be one wide button, got %+v (found=%v)", row, ok)
	}
	described := ""
	for _, n := range h.tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == zh.SettingsDataDirectory() {
			described = n.Description
		}
	}
	if described != zh.SettingsActionOpenFolder() {
		t.Errorf("the data directory row should say that it opens a folder, got %q", described)
	}
}

// Storage rows carry one action each, so two buttons never share a line below the page header.
func TestStorageRowsHaveOneAction(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.useCacheRoot(t.TempDir())
	h.a.offlineRoot = t.TempDir()
	h.a.cfg.Server = connect.LocalAddr
	h.a.dial = connect.NewDialer(t.TempDir())
	h.openSettings(zh.SettingsTabStorage())
	for _, tc := range []struct{ page, action string }{
		{pageShikiStorage, zh.SettingsStorageMove()},
		{pageOfflineStorage, zh.SettingsOfflineChange()},
		{pageBookmarkStorage, zh.SettingsStorageOriginals()},
		{pageImageStorage, zh.SettingsPageCacheClear()},
		{pageAIStorage, zh.SettingsOfflineChange()},
	} {
		act(func() { h.a.openSettingsPage(tc.page) })()
		h.settle()
		if _, ok := buttonNamed(h, tc.action); !ok {
			t.Fatalf("%s: no button %q; visible text: %q", tc.page, tc.action, h.tt.Texts())
		}
		var seen []ui.AccessInfo
		for _, n := range h.tt.AccessAll() {
			if n.Role != ui.RoleButton || n.Bounds.X < 236 || n.Bounds.Y < 100 || n.Bounds.H <= 0 {
				continue
			}
			for _, o := range seen {
				if n.Bounds.Y < o.Bounds.Y+o.Bounds.H && o.Bounds.Y < n.Bounds.Y+n.Bounds.H {
					t.Errorf("%s: %q and %q share a row", tc.page, o.Name, n.Name)
				}
			}
			seen = append(seen, n)
		}
	}
}
