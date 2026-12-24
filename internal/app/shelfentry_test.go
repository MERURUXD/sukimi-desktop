package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/egoist/mygo/ui"
)

// libraryShelves shows the library over the shelves of manageShelves.
func libraryShelves(t *testing.T) *workShelf {
	t.Helper()
	w := manageShelves(t)
	act(func() { w.a.section = sectionLib })()
	w.until("the shelf button", func() bool { _, ok := w.tt.AccessNamed(zh.ShelfMenuButton()); return ok })
	w.settle()
	return w
}

func (w *workShelf) shelfMenu(item string) {
	w.t.Helper()
	w.click(zh.ShelfMenuButton())
	w.settle()
	if !w.menuOpen("library-shelves") {
		w.t.Fatalf("the menu did not open: %q", w.tt.Texts())
	}
	if item != "" {
		w.click(item)
		w.settle()
	}
}

func TestLibraryShelfMenuEditsInPlace(t *testing.T) {
	w := libraryShelves(t)
	w.shelfMenu("")
	var items []string
	for _, it := range w.a.menus["library-shelves"].items {
		items = append(items, it.label)
	}
	if !slices.Equal(items, []string{zh.ShelfMenuNewSmart(), zh.ShelfManage()}) {
		t.Fatalf("the menu over the whole library: %q", items)
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()

	smart := w.shelf("快追平")
	act(func() { w.a.selectShelf(smart.key) })()
	w.settle()
	w.shelfMenu(zh.ShelfMenuEdit("快追平"))
	if e := w.a.shelfEditor; e == nil || e.id != smart.key.id || w.a.section != sectionLib {
		t.Fatalf("editor %+v in section %q", e, w.a.section)
	}
	act(func() { w.a.shelfEditor.draft.name = "快看完" })()
	w.settle()
	w.click(zh.SettingsActionSave())
	w.until("the new name", func() bool { return w.a.shelfEditor == nil && w.shelf("快看完").key == smart.key })
	if w.a.section != sectionLib || w.a.shelf.key != smart.key {
		t.Fatalf("saving left the shelf for %+v in %q", w.a.shelf.key, w.a.section)
	}
}

func TestLibraryShelfMenuShowsNewShelf(t *testing.T) {
	w := libraryShelves(t)
	w.shelfMenu(zh.ShelfMenuNewSmart())
	if e := w.a.shelfEditor; e == nil || e.id != 0 {
		t.Fatalf("editor %+v", e)
	}
	act(func() {
		e := w.a.shelfEditor
		e.draft.name = "没看完"
		e.addRule(defaultShelfRule(shelves.FieldUnread))
	})()
	w.settle()
	w.click(zh.SettingsCategoryCreate())
	w.until("the new shelf", func() bool { b := w.shelf("没看完"); return b.key.id != 0 && w.a.shelf.key == b.key })
}

func TestLibraryShelfMenuOpensManualShelf(t *testing.T) {
	w := libraryShelves(t)
	manual := w.shelf("短篇")
	act(func() { w.a.selectShelf(manual.key) })()
	w.settle()
	w.shelfMenu(zh.ShelfMenuEdit("短篇"))
	if w.a.shelfEditor != nil || !w.a.shelfPageShown() || w.a.shelfManage.open != manual.key || w.a.shelfManage.mode != shelfRowEdit {
		t.Fatalf("editor %v, page %v, open %+v", w.a.shelfEditor, w.a.shelfPageShown(), w.a.shelfManage)
	}
}

func TestEmptySmartShelfOffersItsConditions(t *testing.T) {
	w := libraryShelves(t)
	smart := w.shelf("快追平")
	w.shelfMenuEmpty(smart)
	w.click(zh.ShelfMenuEdit("快追平"))
	w.settle()
	if e := w.a.shelfEditor; e == nil || e.id != smart.key.id {
		t.Fatalf("editor %+v", e)
	}
}

// shelfMenuEmpty selects a smart shelf whose conditions nothing meets.
func (w *workShelf) shelfMenuEmpty(b bookshelf) {
	w.t.Helper()
	stored, _ := w.a.storedSmartShelf(b.key.id)
	def := stored.SmartShelfDefinition
	def.Rules = append(def.Rules[:0:0], def.Rules...)
	def.Rules[0].Op, def.Rules[0].Number = shelves.OpGte, 5000
	act(func() {
		if err := w.a.updateSmartShelf(b.key.id, stored.Revision, def, nil); err != nil {
			w.t.Error(err)
		}
		w.a.selectShelf(b.key)
	})()
	w.until("the empty shelf", func() bool { return w.tt.HasText(zh.ShelfSmartEmpty()) })
	w.settle()
}
