package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/egoist/mygo/ui"
)

// Capture the smart shelf editor. Run only when SUKIMI_SHELF_SHOTS names an
// output directory. All data is fictional.
func TestShelfEditorShots(t *testing.T) {
	w, save := shelfPageShots(t)
	both := func(name string) {
		for _, dark := range []bool{true, false} {
			w.tt.SetDark(dark)
			w.settle()
			save(name + map[bool]string{false: "-light", true: "-dark"}[dark])
		}
	}
	act(w.a.openShelfSettings)()
	w.until("the page", func() bool { return w.tt.HasText("周更") && !w.a.shelfManageBusy() })
	w.settle()
	w.tt.Resize(1100, 1160)
	both("ed-page")
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	both("ed-edit")
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.tt.Resize(1100, 900)
	for i, name := range []string{"青木", "月见", "山岚", "白鹭"} {
		w.a.mangas[i%len(w.a.mangas)].writer = name
	}
	act(w.a.openNewSmartShelf)()
	w.settle()
	both("ed-new")
	w.click(zh.ShelfRuleStarter("stash"))
	w.settle()
	both("ed-stash")
	w.click(zh.ShelfRuleAdd())
	w.settle()
	both("ed-fields")
	w.click(zh.ShelfRuleField(shelves.FieldAuthor))
	w.settle()
	save("ed-author-light")
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	both("ed-unfinished")
	w.click(zh.ShelfIconChange())
	w.settle()
	save("ed-icons")
	w.click(zh.ShelfIconChange())
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	save("ed-ask")
	w.tt.SetLocale("en")
	w.settle()
	save("ed-en")
}

// Record starting from a ready-made shelf, adding, changing and removing conditions.
func TestShelfEditorMotion(t *testing.T) {
	w, _ := shelfPageShots(t)
	act(w.a.openShelfSettings)()
	w.until("the page", func() bool { return w.tt.HasText("周更") && !w.a.shelfManageBusy() })
	w.settle()
	dir, n := os.Getenv("SUKIMI_SHELF_SHOTS"), 0
	run := func(d time.Duration) {
		for range int(d / shotFrame) {
			w.answer()
			w.tt.Frame()
			f, err := os.Create(filepath.Join(dir, fmt.Sprintf("edmotion-%04d.png", n)))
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
	step := func(text string, d time.Duration) {
		if err := w.tt.Click(text); err != nil {
			t.Fatal(err)
		}
		run(d)
	}
	run(300 * time.Millisecond)
	w.a.mangas[0].writer, w.a.mangas[1].writer = "青木", "月见"
	act(w.a.openNewSmartShelf)()
	run(700 * time.Millisecond)
	step(zh.ShelfRuleStarter("stash"), 900*time.Millisecond)
	step(zh.ShelfRuleAdd(), 600*time.Millisecond)
	step(zh.ShelfRuleField(shelves.FieldAuthor), 900*time.Millisecond)
	step("青木", 700*time.Millisecond)
	step(zh.SettingsPickerAria(zh.ShelfRulePart("op"), zh.ShelfRuleIn("isNot")), 600*time.Millisecond)
	step(zh.ShelfRuleIn("is"), 700*time.Millisecond)
	step(zh.ShelfRuleRemove(w.a.shelfRuleText(zh, *w.a.shelfEditor.rules[1])), 800*time.Millisecond)
	step(zh.SettingsActionUndo(), 700*time.Millisecond)
	step(zh.ShelfIconChange(), 700*time.Millisecond)
	step(zh.ShelfIconName("trophy"), 700*time.Millisecond)
	step(zh.SettingsCategoryCreate(), 1200*time.Millisecond)
}
