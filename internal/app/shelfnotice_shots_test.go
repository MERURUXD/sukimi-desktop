package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestShelfNoticeShots exports the option that makes a shelf remind of new
// chapters, the setting that goes by it and the notice after an absence.
func TestShelfNoticeShots(t *testing.T) {
	w, dir := shelfPreviewShots(t)
	prefix := os.Getenv("SUKIMI_SHOTS_PREFIX")
	if _, err := w.s.Admin().CreateCategoryWithIcon(t.Context(), "周更", "coffee"); err != nil {
		t.Fatal(err)
	}
	act(w.a.loadLibrary)()
	w.until("the new shelf", func() bool { return !w.a.busy && len(w.a.bookshelves()) == 6 })
	setPrefs(w.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	shot := func(name string) {
		w.settle()
		for _, dark := range []bool{false, true} {
			w.tt.SetDark(dark)
			w.repaint()
			w.settle()
			savePreviewShot(t, w.tt, filepath.Join(dir, prefix+name+map[bool]string{false: "-light", true: "-dark"}[dark]+".png"))
		}
		w.tt.SetDark(false)
		w.repaint()
	}
	w.tt.Resize(1100, 1000)
	act(func() { w.a.editShelf(w.shelf("周更")) })()
	w.settle()
	if prefix == "after-" {
		w.click(zh.ShelfOptionRemind())
	}
	shot("option")
	w.click(zh.SettingsActionSave())
	w.managed("saved")
	act(func() {
		w.a.settingsTab, w.a.settingsPage = "general", ""
		w.a.cfg.NoticeFavorites = true
	})()
	w.tt.Resize(1100, 1500)
	shot("settings")
	w.tt.Resize(1100, 700)
	act(func() { w.a.section = sectionLib; w.a.awayState.shown = 3 })()
	shot("away")
}
