package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestShelfDisplayShots exports the places that decide how works are shown.
func TestShelfDisplayShots(t *testing.T) {
	w, dir := shelfPreviewShots(t)
	prefix := os.Getenv("SUKIMI_SHOTS_PREFIX")
	if _, err := w.s.Admin().CreateCategoryWithIcon(t.Context(), "周更", "coffee"); err != nil {
		t.Fatal(err)
	}
	act(w.a.loadLibrary)()
	w.until("the new shelf", func() bool { return !w.a.busy && len(w.a.bookshelves()) == 6 })
	w.tt.Resize(1100, 1100)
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
	edit := func(name string) {
		b := w.shelf(name)
		act(func() { w.a.editShelf(b) })()
		w.settle()
	}
	edit("NSFW")
	shot("nsfw")
	edit(zh.LibraryReadLater())
	shot("later")
	w.tt.Key(0, ui.KeyEscape)
	w.tt.Resize(1100, 1600)
	act(func() { w.a.settingsTab, w.a.settingsPage = "look", "" })()
	w.settle()
	shot("privacy")
	if prefix == "after-" {
		w.tt.Resize(1100, 640) // The options start below the fold.
		act(func() { w.a.openShelfOptions(w.a.nsfwShelfKey()) })()
		w.managed("the page")
		w.settle()
		shot("jump")
		act(func() { w.a.settingsTab, w.a.settingsPage = "look", "" })()
	}
	w.tt.Resize(1100, 1600)
	w.tt.SetLocale("en")
	w.settle()
	shot("privacy-en")
}
