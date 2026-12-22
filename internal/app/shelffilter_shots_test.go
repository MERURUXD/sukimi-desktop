package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Capture saving the library's filter as a smart shelf. Run only when
// SUKIMI_SHELF_SHOTS names an output directory. All data is fictional.
func TestShelfFilterShots(t *testing.T) {
	w, dir := shelfPreviewShots(t)
	act(func() { w.a.section, w.a.shelf.key = sectionLib, allShelves })()
	w.settle()
	w.repaint()
	shot := func(name string) {
		w.repaint()
		w.settle()
		savePreviewShot(t, w.tt, filepath.Join(dir, name+".png"))
	}
	n := 0
	run := func(d time.Duration) {
		for range int(d / shotFrame) {
			w.answer()
			w.paint()
			w.tt.Frame()
			savePreviewShot(t, w.tt, filepath.Join(dir, fmt.Sprintf("ffmotion-%04d.png", n)))
			n++
		}
	}
	step := func(text string, d time.Duration) {
		if err := w.tt.Click(text); err != nil {
			t.Fatal(err)
		}
		run(d)
	}
	run(400 * time.Millisecond)
	step(zh.LibraryFilter(), 700*time.Millisecond)
	shot("ff-empty")
	step(zh.LibraryFilterHasUnread(), 500*time.Millisecond)
	step(zh.LibraryFilterCompleted(), 200*time.Millisecond)
	step(zh.LibraryFilterCompleted(), 500*time.Millisecond)
	shot("ff-panel-light")
	w.tt.SetDark(true)
	shot("ff-panel-dark")
	w.tt.SetDark(false)
	w.settle()
	step(zh.ShelfFilterSave(), 1400*time.Millisecond)
	w.previewed()
	shot("ff-editor-light")
	w.tt.SetDark(true)
	shot("ff-editor-dark")
	w.tt.SetDark(false)
	w.tt.SetLocale("en")
	shot("ff-editor-en")
	w.tt.SetLocale("zh-Hans")
	w.settle()
	w.tt.Type("在看")
	run(500 * time.Millisecond)
	step(zh.SettingsCategoryCreate(), 1600*time.Millisecond)
	shot("ff-made")
}
