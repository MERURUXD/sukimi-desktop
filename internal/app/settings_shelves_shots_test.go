package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func shelfPageShots(t *testing.T) (*workShelf, func(string)) {
	w, save := shelfShots(t)
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	id := func(title string) int { return w.id(title) }
	w.setShelf(w.shelf("周更").key, true, id("潮汐之间"), id("长夜行"), id("群星之歌"))
	w.setShelf(w.shelf("短篇").key, true, id("雾港来信"))
	w.setShelf(shelfKey{kind: shelfFavorite}, true, id("潮汐之间"), id("白昼航线"))
	w.shelvesIdle()
	w.tt.Resize(1100, 900)
	return w, save
}

// Capture the shelf settings page. Run only when SUKIMI_SHELF_SHOTS names an
// output directory. All data is fictional.
func TestShelfPageShots(t *testing.T) {
	w, save := shelfPageShots(t)
	both := func(name string) {
		for _, dark := range []bool{true, false} {
			w.tt.SetDark(dark)
			w.settle()
			save(name + map[bool]string{false: "-light", true: "-dark"}[dark])
		}
	}
	openSettingsTab(w.harness, "library")
	w.settle()
	both("entry")
	if !w.a.managesShelves() {
		t.Fatal("no shelf support")
	}
	act(w.a.openShelfSettings)()
	w.until("the page", func() bool { return w.tt.HasText("周更") && !w.a.shelfManageBusy() })
	w.settle()
	hoverRow(w.harness, "周更")
	both("page")
	w.click(zh.ShelfEdit("周更"))
	w.settle()
	both("edit")
	w.tt.SetLocale("en")
	w.tt.Resize(860, 900)
	w.settle()
	save("edit-en-narrow")
	w.tt.SetLocale("zh-Hans")
	w.tt.Resize(1100, 900)
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	hoverRow(w.harness, "弃置")
	w.click(zh.SettingsDeleteCategory("弃置"))
	w.settle()
	both("delete")
	w.click(zh.SettingsActionDelete())
	w.until("deleted", func() bool { return !w.a.shelfManageBusy() && len(w.a.missingPresets(zh)) == 1 })
	w.tt.Advance(time.Second)
	w.tt.Resize(1100, 1040)
	both("restore")
}

// Record a row opening, closing, moving and leaving, frame by frame.
func TestShelfPageMotion(t *testing.T) {
	w, _ := shelfPageShots(t)
	act(w.a.openShelfSettings)()
	w.until("the page", func() bool { return w.tt.HasText("周更") && !w.a.shelfManageBusy() })
	w.settle()
	dir, n := os.Getenv("SUKIMI_SHELF_SHOTS"), 0
	run := func(d time.Duration) {
		for range int(d / shotFrame) {
			w.answer()
			w.tt.Frame()
			f, err := os.Create(filepath.Join(dir, fmt.Sprintf("motion-%04d.png", n)))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, w.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
			n++
		}
	}
	run(300 * time.Millisecond)
	hoverRow(w.harness, "周更")
	run(300 * time.Millisecond)
	w.click(zh.ShelfEdit("周更"))
	run(900 * time.Millisecond)
	w.click(zh.ShelfIconName("rocket"))
	run(500 * time.Millisecond)
	w.click(zh.SettingsActionSave())
	run(1100 * time.Millisecond)
	for range 2 {
		hoverRow(w.harness, "周更")
		w.click(zh.SettingsMoveCategoryUp("周更"))
		run(900 * time.Millisecond)
	}
	hoverRow(w.harness, "通勤时看")
	run(200 * time.Millisecond)
	w.click(zh.SettingsDeleteCategory("通勤时看"))
	run(700 * time.Millisecond)
	w.click(zh.SettingsActionDelete())
	run(1300 * time.Millisecond)
}
