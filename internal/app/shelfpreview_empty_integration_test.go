package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

func TestShelfDeviceOnlyUnknownEmptyState(t *testing.T) {
	w := libraryShelves(t)
	a := w.a
	act(func() {
		a.saveFilterAsShelf(shelfFilter{dl: triOnly})
		a.shelfEditor.draft.name = "尚未确认"
	})()
	w.waitShelfPreview()
	if !w.tt.HasText(zh.ShelfPreviewUnknown(1)) || !w.hasNamed(zh.ShelfPreviewShow()) {
		t.Fatalf("no way to inspect unknown works: %q", w.tt.Texts())
	}
	w.click(zh.SettingsCategoryCreate())
	w.until("unknown-only shelf in the library", func() bool { return a.shelfEditor == nil && a.shelf.key.kind == shelfSmart && a.inflight.Load() == 0 })
	w.settle()
	if a.mangaSmartShelfStatus(a.shelf.key.id, w.ids[0]) != shelves.MatchUnknown || a.mangaSmartShelfStatus(a.shelf.key.id, w.ids[3]) != shelves.MatchNo || !w.tt.HasText(zh.ShelfPreviewUnknown(1)) || w.tt.HasText(zh.ShelfSmartEmpty()) {
		t.Fatalf("unknown shelf collapsed into a nonmatch: %q", w.tt.Texts())
	}
	w.click(zh.ShelfMenuEdit("尚未确认"))
	w.waitShelfPreview()
}
