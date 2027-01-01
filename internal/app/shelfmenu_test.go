package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// setShelf changes a shelf the way a tap does, reporting failures as notices.
func (h *harness) setShelf(key shelfKey, on bool, ids ...int) {
	h.t.Helper()
	act(func() {
		b, _ := h.a.bookshelf(key)
		tap := shelfTap{key: key, name: func(m locales.Messages) string { return b.label(m) }, ids: ids, on: on}
		h.a.sendShelfTap(tap, func(err error) {
			if err != nil {
				h.a.failShelfTap(tap, err)
			}
		})
	})()
}

// shelvesIdle waits until every shelf change is saved and shown by its store.
func (h *harness) shelvesIdle() {
	h.t.Helper()
	h.until("shelf changes to settle", func() bool {
		q := &h.a.shelfWrites
		return !q.unsent() && len(q.entries) == 0 && !h.a.busy && !h.a.libraryWriting
	})
}

func (h *harness) openSubmenu() {
	h.t.Helper()
	if err := h.tt.Hover(zh.ShelfPutOn()); err != nil {
		h.t.Fatal(err)
	}
	h.settle()
	if h.a.menu == nil || h.a.menu.child == nil || h.a.menu.child.shelves == nil {
		h.t.Fatalf("the shelf menu did not open: %q", h.tt.Texts())
	}
}

func (h *harness) pickFromSubmenu(shelf string) {
	h.t.Helper()
	h.openSubmenu()
	h.click(shelf)
}

// newShelfMenuHarness signs in to a server with shelves 周更, 通勤时看, 短篇 and
// the smart shelf 攒着看, which holds 雾港来信.
func newShelfMenuHarness(t *testing.T) *workShelf {
	t.Helper()
	w := newWorkShelf(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d話", 1, 12)},
		unifiedSource{source: "星火书社", title: "长夜行", chapters: numbered("第%d话", 1, 8)},
		unifiedSource{source: "竹林书屋", title: "雾港来信", chapters: numbered("第%d话", 1, 30)},
	), []int{0, 1})
	for _, name := range []string{"周更", "通勤时看", "短篇"} {
		if _, err := w.s.Admin().CreateCategory(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
	rule := api.ShelfRule{Field: "unread", Op: "gte", Number: 20}
	if _, err := w.s.Admin().CreateShelf(t.Context(), api.SaveShelf{Name: "攒着看", Match: "all", Position: 1, Rules: []api.ShelfRule{rule}}); err != nil {
		t.Fatal(err)
	}
	act(w.a.loadLibrary)()
	act(w.a.loadSmartShelves)()
	w.until("shelves", func() bool {
		return !w.a.busy && w.shelf("短篇").key.id != 0 && w.shelf("攒着看").key.id != 0 && w.a.onShelf(w.shelf("攒着看"), w.ids[3]) == shelves.MatchYes
	})
	w.settle()
	return w
}

func (w *workShelf) shelf(name string) bookshelf {
	for _, b := range w.a.bookshelves() {
		if b.label(zh) == name {
			return b
		}
	}
	return bookshelf{}
}

func (w *workShelf) on(name string, id int) bool {
	return w.a.onShelf(w.shelf(name), id) == shelves.MatchYes
}

// checked reports the tick of a menu row.
func (w *workShelf) checked(name string) bool {
	w.t.Helper()
	for _, n := range w.tt.AccessAll() {
		if n.Name == name && n.Role == ui.RoleMenuItemCheckBox {
			return n.Checked
		}
	}
	return w.tt.Checked(name)
}

func (w *workShelf) openDetail(title string) {
	w.t.Helper()
	w.click(title)
	w.until("details of "+title, func() bool { return w.a.detail != nil && !w.a.detail.loading })
	// The pointer still rests where the card was, which varies with the order of the library and may be over a button of
	// the page. Its tooltip would then show, and Find take the tooltip for the button named the same.
	w.tt.MoveTo(ui.Point{X: 1, Y: 1})
	w.settle()
}

// openShelves opens the shelf menu of the detail page from the keyboard's or a pointer's click.
func (w *workShelf) openShelves() {
	w.t.Helper()
	w.click(zh.ShelfButtonCount(w.a.heroShelves(w.a.detail).count))
	w.settle()
	if m := w.a.menus["shelves"]; m == nil || !m.open {
		w.t.Fatalf("the shelf menu did not open: %q", w.tt.Texts())
	}
}

func (w *workShelf) menuOpen(key string) bool { return w.a.menus[key] != nil && w.a.menus[key].open }

func TestShelfMenuTogglesWithoutClosing(t *testing.T) {
	w := newShelfMenuHarness(t)
	id := w.ids[2]
	w.openDetail("长夜行")
	w.openShelves()
	for _, name := range []string{"周更", "短篇"} {
		w.click(name)
		if !w.menuOpen("shelves") || !w.checked(name) {
			t.Fatalf("%s: open %v, ticked %v", name, w.menuOpen("shelves"), w.checked(name))
		}
	}
	w.shelvesIdle()
	if !w.on("周更", id) || !w.on("短篇", id) {
		t.Fatal("the shelves were not changed")
	}
	w.click("周更")
	w.shelvesIdle()
	if w.on("周更", id) || w.checked("周更") {
		t.Fatal("a second tap did not take the work off")
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	if w.menuOpen("shelves") || !w.tt.HasText(zh.ShelfButtonCount(1)) {
		t.Fatalf("open %v, button not updated: %q", w.menuOpen("shelves"), w.tt.Texts())
	}
}

func TestShelfMenuKeyboard(t *testing.T) {
	w := newShelfMenuHarness(t)
	id := w.ids[2]
	w.openDetail("长夜行")
	w.openShelves()
	w.tt.Type("短")
	w.settle()
	if w.tt.HasText("通勤时看") {
		t.Fatal("the search did not narrow the list")
	}
	w.tt.Key(0, ui.KeyEnter)
	w.shelvesIdle()
	if !w.on("短篇", id) {
		t.Fatal("Enter did not pick the first match")
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	if !w.menuOpen("shelves") || !w.tt.HasText("通勤时看") {
		t.Fatal("Escape should clear the search first")
	}
	// Moving up from the search field reaches the last entry.
	p := w.a.menus["shelves"].shelves
	w.tt.Key(0, ui.KeyDown)
	if p.hi != 0 {
		t.Fatalf("Down highlighted %d", p.hi)
	}
	w.tt.Key(0, ui.KeyUp)
	if want := len(w.a.offeredShelves(p.shelfTargets)) + 1; p.hi != want {
		t.Fatalf("Up from the first entry highlighted %d, want the last, %d", p.hi, want)
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	if w.menuOpen("shelves") {
		t.Fatal("Escape did not close the menu")
	}
}

func TestShelfMenuCreatesShelf(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("长夜行")
	w.openShelves()
	w.tt.Type("慢慢看")
	w.settle()
	w.tt.Key(0, ui.KeyEnter)
	w.until("the new shelf", func() bool { return w.shelf("慢慢看").key.id != 0 })
	w.shelvesIdle()
	w.settle()
	if !w.on("慢慢看", w.ids[2]) || !w.checked("慢慢看") {
		t.Fatal("the work is not on the new shelf")
	}
	created := func() bool { return w.tt.HasText(zh.ShelfCreated("慢慢看")) }
	if created() {
		t.Fatal("a notice covers the open menu")
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.until("the notice", created)
	w.settle()
	w.click(zh.SettingsUndo())
	w.until("the shelf to go", func() bool { return w.shelf("慢慢看").key.id == 0 })
	w.shelvesIdle()
}

func TestShelfMenuShowsFailureInPlace(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("长夜行")
	w.openShelves()
	w.down.Store(true)
	w.click("周更")
	p := w.a.menus["shelves"].shelves
	key := w.shelf("周更").key
	w.until("the failure", func() bool { return p.failed[key] != nil })
	w.settle()
	if why := p.failed[key](zh); !w.tt.HasText(why) || w.checked("周更") {
		t.Fatalf("the row does not show %q: %q", why, w.tt.Texts())
	}
	if w.failures() != 0 {
		t.Fatal("the same failure is announced twice")
	}
	w.down.Store(false)
	w.click("周更")
	w.shelvesIdle()
	if p.failed[key] != nil || !w.on("周更", w.ids[2]) {
		t.Fatal("trying again did not clear the failure")
	}

	// With the menu closed, the failure needs a notice.
	w.down.Store(true)
	w.click("短篇")
	w.tt.Key(0, ui.KeyEscape)
	w.until("the notice", func() bool { return w.failures() == 1 })
	w.down.Store(false)
}

// The second click of a double click lands on the menu that just opened.
func TestShelfMenuIgnoresDoubleClick(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("长夜行")
	r, ok := w.tt.Find(zh.ShelfButtonCount(0))
	if !ok {
		t.Fatalf("no shelf button: %q", w.tt.Texts())
	}
	at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	w.tt.ClickAt(at)
	w.tt.Frame()
	w.tt.ClickAt(at)
	w.settle()
	if len(w.a.shelfWrites.entries) != 0 || !w.menuOpen("shelves") {
		t.Fatalf("a double click changed a shelf or closed the menu: %+v", w.a.shelfWrites.entries)
	}
}

func TestShelfSubmenuClosesAlone(t *testing.T) {
	for name, key := range map[string]ui.Key{"left": ui.KeyLeft, "escape": ui.KeyEscape} {
		t.Run(name, func(t *testing.T) {
			w := newShelfMenuHarness(t)
			if err := w.tt.RightClick("长夜行"); err != nil {
				t.Fatal(err)
			}
			w.settle()
			w.openSubmenu()
			w.tt.Type("周")
			w.settle()
			if key == ui.KeyEscape {
				w.tt.Key(0, key)
				w.settle()
				if w.a.menu == nil || w.a.menu.child == nil {
					t.Fatal("Escape closed the menu before clearing the search")
				}
			} else {
				w.tt.Key(0, key) // Moves the caret.
				w.settle()
				if w.a.menu == nil || w.a.menu.child == nil {
					t.Fatal("Left closed the menu while the search has text")
				}
				w.tt.Key(0, ui.KeyDelete)
				w.settle()
			}
			w.tt.Key(0, key)
			w.settle()
			if w.a.menu == nil || w.a.menu.child != nil {
				t.Fatalf("want only the submenu closed, got %+v", w.a.menu)
			}
			w.tt.Key(0, ui.KeyEscape)
			w.settle()
			if w.a.menu != nil {
				t.Fatal("the parent menu did not close")
			}
		})
	}
}

func TestShelfSubmenuFromKeyboard(t *testing.T) {
	w := newShelfMenuHarness(t)
	if err := w.tt.RightClick("长夜行"); err != nil {
		t.Fatal(err)
	}
	w.settle()
	i := slices.IndexFunc(w.a.menu.items, func(it menuItem) bool { return it.shelves != nil })
	for w.a.menu.hi != i {
		w.tt.Key(0, ui.KeyDown)
	}
	w.tt.Key(0, ui.KeyRight)
	w.settle()
	if w.a.menu.child == nil || w.a.menu.child.shelves == nil {
		t.Fatal("Right did not open the shelves")
	}
	w.tt.Type("周")
	w.settle()
	w.tt.Key(0, ui.KeyEnter)
	w.shelvesIdle()
	if !w.on("周更", w.ids[2]) || w.a.menu == nil {
		t.Fatal("Enter should put the work on the shelf and leave the menu open")
	}
}

func TestShelfMenuSmartShelves(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("雾港来信")
	w.openShelves()
	id, saving := w.ids[3], w.shelf("攒着看")
	for _, step := range []struct {
		on           bool
		note, action string
	}{
		{true, zh.ShelfSmartMatched(), zh.ShelfSmartRemove()},
		{false, zh.ShelfSmartExcluded(), zh.ShelfSmartAdd()},
		{true, zh.ShelfSmartMatched(), zh.ShelfSmartRemove()},
	} {
		p := w.a.menus["shelves"].shelves
		row := w.a.shelfRow(zh, p, saving.key)
		if row.on != step.on || row.note != step.note || row.action != step.action || w.on("攒着看", id) != step.on {
			t.Fatalf("the row is %+v, want %+v", row, step)
		}
		act(func() { w.a.tapPickedShelf(p, saving.key) })()
		w.shelvesIdle()
	}

	// NSFW is about the content, so it says marked instead of matched.
	i := slices.IndexFunc(w.a.bookshelves(), func(b bookshelf) bool { return b.system })
	if i < 0 {
		t.Fatal("no NSFW shelf")
	}
	nsfw := w.a.bookshelves()[i]
	row := w.a.shelfRow(zh, w.a.menus["shelves"].shelves, nsfw.key)
	if row.on || row.note != zh.ShelfNSFWUnmatched() || row.action != zh.ShelfNSFWAdd() {
		t.Fatalf("the NSFW row is %+v", row)
	}
}

func TestPickBarPutsSelectionOnShelf(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.setShelf(w.shelf("周更").key, true, w.ids[2])
	w.shelvesIdle()
	w.click(zh.LibraryMultiSelect())
	w.click("长夜行")
	w.click("雾港来信")
	w.settle()
	w.click(zh.ShelfPutOn())
	w.settle()
	if !w.tt.HasText(zh.LibraryAlreadyInCategories(1)) || w.checked("周更") {
		t.Fatalf("a partly included selection is not shown: %q", w.tt.Texts())
	}
	act(func() { w.a.tapPickedShelf(w.a.menus["pick-shelves"].shelves, w.shelf("周更").key) })()
	w.shelvesIdle()
	w.settle()
	if !w.on("周更", w.ids[2]) || !w.on("周更", w.ids[3]) || !w.a.picking || !w.menuOpen("pick-shelves") {
		t.Fatalf("on %v %v, picking %v, open %v", w.on("周更", w.ids[2]), w.on("周更", w.ids[3]), w.a.picking, w.menuOpen("pick-shelves"))
	}
}

// Servers that file each source on its own list the sources in multi-select, so
// every shelf applies to them, even those of one work.
func TestPickBarFilesSourcesOnOlderServers(t *testing.T) {
	w := newShelfMenuHarness(t)
	act(func() { w.a.workEditor = nil })()
	w.click(zh.LibraryMultiSelect())
	w.click("潮汐之间")
	w.settle()
	w.click(zh.ShelfPutOn())
	w.settle()
	for _, name := range []string{"周更", "短篇"} {
		if !w.tt.HasExactText(name) {
			t.Errorf("%s is missing: %q", name, w.tt.Texts())
		}
	}
}

// Taking works off the shelf on screen removes their covers, but the menu that
// did it stays for the next change.
func TestPickBarMenuOutlivesCovers(t *testing.T) {
	w := newShelfMenuHarness(t)
	weekly := w.shelf("周更").key
	w.setShelf(weekly, true, w.ids[2], w.ids[3])
	w.shelvesIdle()
	act(func() { w.a.selectShelf(weekly) })()
	w.settle()
	w.click(zh.LibraryMultiSelect())
	w.click("长夜行")
	w.settle()
	w.click(zh.ShelfPutOn())
	w.settle()
	act(func() { w.a.tapPickedShelf(w.a.menus["pick-shelves"].shelves, weekly) })()
	w.shelvesIdle()
	w.settle()
	if w.on("周更", w.ids[2]) || !w.menuOpen("pick-shelves") {
		t.Fatalf("on %v, open %v", w.on("周更", w.ids[2]), w.menuOpen("pick-shelves"))
	}
	act(func() { w.a.tapPickedShelf(w.a.menus["pick-shelves"].shelves, w.shelf("短篇").key) })()
	w.shelvesIdle()
	if !w.on("短篇", w.ids[2]) || w.on("短篇", w.ids[3]) {
		t.Fatal("the next change did not reach the same work")
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	if !w.tt.HasText(zh.ShelfTaken(1, "周更")) {
		t.Fatalf("no way back for the cover that left: %q", w.tt.Texts())
	}
}

// The order of recent shelves holds while the menu is open, so a second tap
// lands on the same shelf.
func TestRecentShelvesHoldStillInMenu(t *testing.T) {
	w := newShelfMenuHarness(t)
	for _, name := range []string{"周更", "短篇"} {
		act(func() { w.a.useShelf(w.shelf(name).key) })()
	}
	w.openDetail("长夜行")
	w.openShelves()
	want := []shelfKey{w.shelf("短篇").key, w.shelf("周更").key}
	p := w.a.menus["shelves"].shelves
	if !slices.Equal(p.recent, want) {
		t.Fatalf("recent shelves are %v, want %v", p.recent, want)
	}
	act(func() { w.a.tapPickedShelf(p, want[1]) })()
	w.shelvesIdle()
	if !slices.Equal(p.recent, want) {
		t.Fatalf("recent shelves moved under the pointer: %v", p.recent)
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.openShelves()
	if got := w.a.menus["shelves"].shelves.recent; got[0] != want[1] {
		t.Fatalf("the next opening does not start with the shelf used last: %v", got)
	}
}

// Whether the button has its name must not vary with the window's width or with
// what else is in the row; the chapter title gives way first.
func TestQuickShelfButtonKeepsName(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("长夜行")
	w.until("the read button", func() bool {
		_, _, click := w.a.detailReadTarget(w.a.detail, zh, entryHero)
		return click != nil
	})
	for _, shelf := range []string{"周更", "短篇"} {
		w.setShelf(w.shelf(shelf).key, true, w.ids[2])
	}
	w.shelvesIdle()
	untitled := false
	for width := float32(860); width <= 1400; width += 10 { // From the narrowest window.
		w.tt.Resize(width, 860)
		w.settle()
		if !w.tt.HasExactText("特别关心") {
			t.Fatalf("no name at %v: %q", width, w.tt.Texts())
		}
		verb, chapter, _ := w.a.detailReadTarget(w.a.detail, zh, entryHero)
		read, _ := w.tt.Find(detailReadButtonLabel(zh, verb, chapter))
		untitled = untitled || read.W < heroReadWidth(verb)+1
	}
	if !untitled {
		t.Fatal("the chapter title always fits, so nothing had to give way")
	}
	if r, ok := w.tt.Find(zh.ShelfButtonCount(2)); !ok || r.W != 36 || r.H != 36 {
		t.Fatalf("the shelf button is not just an icon: %+v, %v", r, ok)
	}
}

func TestQuickShelfButtonDropsNameWhenNarrow(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("长夜行")
	w.until("the read button and favorite marks", func() bool {
		_, _, click := w.a.detailReadTarget(w.a.detail, zh, entryHero)
		return click != nil && w.a.shelfMarksLoaded(shelfFavorite.markFeature())
	})
	w.tt.SetLocale("en") // The longer read button leaves too little room for the name.
	en := locales.In("en")
	w.tt.Resize(1280, 860)
	w.settle()
	if !w.tt.HasExactText("特别关心") {
		t.Fatalf("the quick button has no name: %q", w.tt.Texts())
	}
	w.tt.Resize(860, 860)
	w.settle()
	if w.tt.HasExactText("特别关心") {
		t.Fatal("the name stays however narrow the window is")
	}
	verb, chapter, _ := w.a.detailReadTarget(w.a.detail, en, entryHero)
	read, ok := w.tt.Find(detailReadButtonLabel(en, verb, chapter))
	more, more_ := w.tt.Find(en.DetailMoreActions())
	if !ok || !more_ || read.W < heroReadWidth(verb) || more.X+more.W > 860 {
		t.Fatalf("the buttons do not fit: read %+v, more %+v", read, more)
	}
	w.click(en.ShelfPutIn("特别关心"))
	w.shelvesIdle()
	if !w.on("特别关心", w.ids[2]) {
		t.Fatal("the button without a name does nothing")
	}
}

func TestDetailHeroReadButtonNoOverflow(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("长夜行")
	w.until("detail read target", func() bool {
		_, _, click := w.a.detailReadTarget(w.a.detail, zh, entryHero)
		return click != nil && len(w.a.detail.chapters) > 0
	})
	act(func() {
		w.a.detail.chapters[0].read = true
	})()
	w.settle()

	setQuickCount := func(n int) {
		act(func() {
			for i := range w.a.shelfDefs.list {
				c := &w.a.shelfDefs.list[i]
				if c.Name == "周更" || c.Name == "短篇" {
					if c.Policy == nil {
						c.Policy = map[string]bool{}
					}
					c.Policy[backend.ShelfPolicyQuickButton] = n >= 3
				}
			}
		})()
		w.settle()
	}

	checkLayout := func(tag string, winW float32, loc string) {
		t.Helper()
		m := locales.In(loc)
		verb, chapter, click := w.a.detailReadTarget(w.a.detail, m, entryHero)
		if click == nil {
			t.Fatalf("%s: expected read target", tag)
		}
		readLabel := detailReadButtonLabel(m, verb, chapter)
		readRect, ok := w.tt.Find(readLabel)
		if !ok {
			t.Fatalf("%s: read button %q not found in %q", tag, readLabel, w.tt.Texts())
		}
		needMin := heroReadWidth(verb)
		if readRect.W+0.5 < needMin {
			t.Errorf("%s: detail-read squeezed: got width %.1f < min %.1f (verb=%q)", tag, readRect.W, needMin, verb)
		}
		verbRect, ok := w.tt.Find(verb)
		if !ok {
			t.Errorf("%s: verb text %q not found", tag, verb)
		} else if verbRect.X+verbRect.W > readRect.X+readRect.W+0.5 {
			t.Errorf("%s: verb text overflows detail-read: verb right %.1f > button right %.1f (overflow %.1f)",
				tag, verbRect.X+verbRect.W, readRect.X+readRect.W, (verbRect.X+verbRect.W)-(readRect.X+readRect.W))
		}

		// Collect all rendered hero action buttons in visual order and verify no overlap and no right-edge overflow.
		type btn struct {
			name string
			rect ui.Rect
		}
		buttons := []btn{{name: "detail-read", rect: readRect}}
		if w.a.libraryCard(w.a.detail.m.id) == nil {
			lbl := w.a.addPillLabel(w.a.detail, m)
			if r, found := w.tt.Find(lbl); !found {
				t.Errorf("%s: add button %q not found", tag, lbl)
			} else {
				buttons = append(buttons, btn{name: lbl, rect: r})
			}
		}
		h := w.a.heroShelves(w.a.detail)
		for _, b := range h.quick {
			on := w.a.allOnShelf(b, shelfTargets{ids: []int{w.a.detail.m.id}})
			lbl := quickShelfText(m, b.label(m), on)
			if r, found := w.tt.Find(lbl); found && r.W > 0 {
				buttons = append(buttons, btn{name: lbl, rect: r})
			}
		}
		if h.offer {
			lbl := m.ShelfButtonCount(h.count)
			r, found := w.tt.Find(lbl)
			if !found {
				t.Errorf("%s: shelf button %q not found", tag, lbl)
			} else {
				buttons = append(buttons, btn{name: lbl, rect: r})
			}
		}
		moreLabel := m.DetailMoreActions()
		moreRect, found := w.tt.Find(moreLabel)
		if !found {
			t.Errorf("%s: more button %q not found", tag, moreLabel)
		} else {
			buttons = append(buttons, btn{name: moreLabel, rect: moreRect})
			if moreRect.X+moreRect.W > winW+0.5 {
				t.Errorf("%s: rightmost button %q exceeds window width %.1f: right=%.1f", tag, moreLabel, winW, moreRect.X+moreRect.W)
			}
		}
		for i := 1; i < len(buttons); i++ {
			prev, cur := buttons[i-1], buttons[i]
			if prev.rect.X+prev.rect.W > cur.rect.X+0.5 {
				t.Errorf("%s: button %q (right %.1f) overlaps %q (left %.1f)",
					tag, prev.name, prev.rect.X+prev.rect.W, cur.name, cur.rect.X)
			}
		}
	}

	for _, quickN := range []int{1, 3} {
		setQuickCount(quickN)
		for _, loc := range []string{"en", "zh-Hans"} {
			w.tt.SetLocale(loc)
			for _, dark := range []bool{false, true} {
				w.tt.SetDark(dark)
				theme := "light"
				if dark {
					theme = "dark"
				}
				for _, winW := range []float32{860, 1100} {
					w.tt.Resize(winW, 720)
					w.settle()
					tag := fmt.Sprintf("quick=%d/%s/%s/%.0fx720", quickN, loc, theme, winW)
					checkLayout(tag, winW, loc)
				}
			}
		}
	}

	// Verify folded quick shelves remain accessible from the collapsed shelf icon button.
	w.tt.SetDark(false)
	w.tt.SetLocale("en")
	w.tt.Resize(860, 720)
	w.settle()
	en := locales.In("en")
	w.click(en.ShelfButtonCount(w.a.heroShelves(w.a.detail).count))
	w.settle()
	if !w.menuOpen("shelves") {
		t.Fatalf("collapsed shelf icon did not open shelf menu: %q", w.tt.Texts())
	}
	w.click("周更")
	w.shelvesIdle()
	if !w.on("周更", w.ids[2]) {
		t.Fatal("folded quick shelf was not toggleable from the shelf menu")
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()

	// Verify uncollected work (addPill shown) also preserves detail-read without overlap.
	id := w.a.detail.m.id
	var saved []*manga
	act(func() {
		saved = w.a.mangas
		w.a.mangas = slices.DeleteFunc(slices.Clone(w.a.mangas), func(m *manga) bool { return m.id == id })
	})()
	w.settle()
	checkLayout("uncollected/quick=3/en/light/860x720", 860, "en")
	// At the default 1100x720 window with 1 quick shelf, "加入书库" keeps its text.
	setQuickCount(1)
	w.tt.Resize(1100, 720)
	for _, loc := range []string{"zh-Hans", "en"} {
		w.tt.SetLocale(loc)
		w.settle()
		tag := fmt.Sprintf("uncollected/quick=1/%s/light/1100x720", loc)
		checkLayout(tag, 1100, loc)
		if loc == "zh-Hans" {
			addText := locales.In(loc).LibraryAddToLibrary()
			addRect, ok := w.tt.Find(addText)
			if !ok || addRect.W+0.5 < heroAddPillWidth(addText) {
				t.Errorf("%s: expected add-to-library button %q to show text (width %.1f < %.1f)",
					tag, addText, addRect.W, heroAddPillWidth(addText))
			}
		}
	}
	act(func() { w.a.mangas = saved })()
	w.tt.SetLocale("zh-Hans")
}

// While the menu shrinks back, a copy of the button stands in for it. A copy
// without the text makes the text pop in at the end.
func TestPickBarShelfButtonKeepsTextWhileMenuCloses(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.tt.Resize(1640, 900)
	w.click(zh.LibraryMultiSelect())
	w.click("长夜行")
	w.settle()
	shown := func() (n int) {
		for _, text := range w.tt.Texts() {
			if text == zh.ShelfPutOn() {
				n++
			}
		}
		return n
	}
	if !w.tt.HasExactText(zh.ShelfPutOn()) {
		t.Fatalf("the button has no text: %q", w.tt.Texts())
	}
	w.motionOn()
	w.click(zh.ShelfPutOn())
	w.tt.Advance(time.Second)
	open := shown()
	w.tt.Key(0, ui.KeyEscape)
	frames := 0
	for range 90 {
		w.tt.Advance(16 * time.Millisecond)
		m := w.a.menus["pick-shelves"]
		if m == nil || m.motion.closed() {
			break
		}
		if f := m.motion.lastFrame; f.Settled || f.GlyphOpacity < 0.1 || f.GlyphScaleX < 0.1 {
			continue
		}
		frames++
		if shown() != open+1 {
			t.Fatalf("the copy of the button has no text: %q", w.tt.Texts())
		}
	}
	if frames == 0 {
		t.Fatal("no frame showed the copy of the button")
	}
}

func shelfFocusedAccess(tt *ui.Tester) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Focused {
			out = append(out, n)
		}
	}
	return out
}

func TestShelfMenuAccessibilityComboboxAndVirtualNavigation(t *testing.T) {
	w := newShelfMenuHarness(t)
	id := w.ids[2]
	w.openDetail("长夜行")
	w.openShelves()

	cb, ok := w.tt.AccessByRole(ui.RoleComboBox, zh.ShelfSearch())
	if !ok {
		t.Fatalf("search field does not expose RoleComboBox %q: %+v", zh.ShelfSearch(), w.tt.AccessAll())
	}
	if !cb.Expanded || cb.HasPopup != ui.PopupMenu || cb.AutoComplete != ui.AutoCompleteList || !slices.Contains(cb.Controls, zh.ShelfPutOn()) {
		t.Fatalf("combobox attrs wrong: expanded=%v hasPopup=%v autoComplete=%v controls=%v", cb.Expanded, cb.HasPopup, cb.AutoComplete, cb.Controls)
	}

	// Verify menu item roles.
	all := w.tt.AccessAll()
	for _, name := range []string{"周更", "通勤时看", "短篇", "攒着看"} {
		if !slices.ContainsFunc(all, func(n ui.AccessInfo) bool { return n.Name == name && n.Role == ui.RoleMenuItemCheckBox }) {
			t.Fatalf("shelf row %q missing RoleMenuItemCheckBox", name)
		}
	}
	for _, name := range []string{zh.ShelfNew(), zh.ShelfManage()} {
		if !slices.ContainsFunc(all, func(n ui.AccessInfo) bool { return n.Name == name && n.Role == ui.RoleMenuItem }) {
			t.Fatalf("action row %q missing RoleMenuItem", name)
		}
	}

	// Arrow navigation: Down x3, Up x1.
	p := w.a.menus["shelves"].shelves
	var menuOrder []shelfMenuItem
	for _, it := range w.a.shelfMenuItems(zh, p) {
		if it.kind == shelfMenuShelf || it.kind == shelfMenuCreate || it.kind == shelfMenuManage {
			menuOrder = append(menuOrder, it)
		}
	}
	for _, step := range []struct {
		key  ui.Key
		want int
	}{
		{ui.KeyDown, 0},
		{ui.KeyDown, 1},
		{ui.KeyDown, 2},
		{ui.KeyUp, 1},
	} {
		w.tt.Key(0, step.key)
		w.settle()
		it := menuOrder[step.want]
		focused := shelfFocusedAccess(w.tt)
		if len(focused) != 1 || focused[0].Name != it.label || !focused[0].Selected {
			t.Fatalf("after %v want focused+selected %q, got %+v", step.key, it.label, focused)
		}
		if it.kind == shelfMenuShelf && focused[0].Checked != w.on(it.label, id) {
			t.Fatalf("checked mismatch for %q: got %v want %v", it.label, focused[0].Checked, w.on(it.label, id))
		}
	}

	// Typing a non-matching query announces no-match and exposes status; Escape clears search and returns focus to combobox.
	_ = w.tt.Announcements()
	w.tt.Type("不存在的书架")
	w.settle()
	if !slices.Contains(w.tt.Announcements(), zh.ShelfNoMatch()) {
		t.Fatalf("expected no-match announcement %q", zh.ShelfNoMatch())
	}
	if _, ok := w.tt.AccessByRole(ui.RoleStatus, zh.ShelfNoMatch()); !ok {
		t.Fatalf("expected RoleStatus for %q", zh.ShelfNoMatch())
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	focused := shelfFocusedAccess(w.tt)
	if len(focused) != 1 || focused[0].Role != ui.RoleComboBox || focused[0].Name != zh.ShelfSearch() {
		t.Fatalf("after clearing search want focus on combobox, got %+v", focused)
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()

	// Batch multi-select partial membership exposes Mixed == true.
	act(w.a.closeDetail)()
	w.settle()
	w.setShelf(w.shelf("周更").key, true, w.ids[2])
	w.shelvesIdle()
	w.click(zh.LibraryMultiSelect())
	w.click("长夜行")
	w.click("雾港来信")
	w.settle()
	w.click(zh.ShelfPutOn())
	w.settle()
	i := slices.IndexFunc(w.tt.AccessAll(), func(n ui.AccessInfo) bool {
		return n.Name == "周更" && n.Role == ui.RoleMenuItemCheckBox
	})
	if i < 0 {
		t.Fatal("weekly shelf row not found as RoleMenuItemCheckBox in pick bar menu")
	}
	if n := w.tt.AccessAll()[i]; !n.Mixed || n.Checked {
		t.Fatalf("partial batch selection want Mixed=true Checked=false, got %+v", n)
	}
}

func TestShelfMenuRecentChipsKeyboardAndSubmenu(t *testing.T) {
	w := newShelfMenuHarness(t)
	id := w.ids[2]
	for _, name := range []string{"周更", "短篇"} {
		act(func() { w.a.useShelf(w.shelf(name).key) })()
	}

	// 1. Detail page popover (shelfMenuButton).
	w.openDetail("长夜行")
	w.openShelves()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleComboBox {
		t.Fatalf("initial focus should be combobox, got %+v", f)
	}
	// Tab -> first recent chip ("短篇"), Space toggles it while keeping chip focus.
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleToggleButton || f[0].Name != "短篇" {
		t.Fatalf("first Tab want recent chip 短篇 focused, got %+v", f)
	}
	w.tt.Key(0, ui.KeySpace)
	w.shelvesIdle()
	w.settle()
	if !w.on("短篇", id) {
		t.Fatal("Space on recent chip did not toggle shelf")
	}
	// Tab -> second recent chip ("周更"), Enter toggles it.
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleToggleButton || f[0].Name != "周更" {
		t.Fatalf("second Tab want recent chip 周更 focused, got %+v", f)
	}
	w.tt.Key(0, ui.KeyEnter)
	w.shelvesIdle()
	w.settle()
	if !w.on("周更", id) {
		t.Fatal("Enter on recent chip did not toggle shelf")
	}
	// Tab wraps back to search combobox; Shift+Tab reverses through chips.
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleComboBox {
		t.Fatalf("Tab past last chip want combobox focused, got %+v", f)
	}
	w.tt.Key(ui.Shift, ui.KeyTab)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleToggleButton || f[0].Name != "周更" {
		t.Fatalf("Shift+Tab from combobox want 周更 focused, got %+v", f)
	}
	// Down from chip returns focus to search and highlights first menu row.
	w.tt.Key(0, ui.KeyDown)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleMenuItemCheckBox || !f[0].Selected {
		t.Fatalf("Down from chip want first menu item active descendant, got %+v", f)
	}
	// Down again highlights row 1; Tab to chip preserves p.hi while clearing ActiveDescendant and row Selected;
	// Shift+Tab back to search restores row 1 as active descendant, and Down from chip steps to row 2.
	p := w.a.menus["shelves"].shelves
	w.tt.Key(0, ui.KeyDown)
	w.settle()
	if p.hi != 1 {
		t.Fatalf("expected p.hi == 1, got %d", p.hi)
	}
	row1 := shelfFocusedAccess(w.tt)
	if len(row1) != 1 || row1[0].Role != ui.RoleMenuItemCheckBox || !row1[0].Selected {
		t.Fatalf("second Down want row 1 active descendant, got %+v", row1)
	}
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleToggleButton || f[0].Name != "短篇" {
		t.Fatalf("Tab from highlighted row want 短篇 chip focused, got %+v", f)
	}
	if p.hi != 1 {
		t.Fatalf("Tab to chip cleared p.hi: got %d want 1", p.hi)
	}
	for _, n := range w.tt.AccessAll() {
		if (n.Role == ui.RoleMenuItemCheckBox || n.Role == ui.RoleMenuItem) && (n.Selected || n.Focused) {
			t.Fatalf("menu row %q should not be selected/focused while chip has focus: %+v", n.Name, n)
		}
	}
	w.tt.Key(ui.Shift, ui.KeyTab)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Name != row1[0].Name || !f[0].Selected {
		t.Fatalf("Shift+Tab from chip should restore row 1 (%q), got %+v", row1[0].Name, f)
	}
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	w.tt.Key(0, ui.KeyDown)
	w.settle()
	if p.hi != 2 {
		t.Fatalf("Down from chip with preserved p.hi=1 want p.hi=2, got %d", p.hi)
	}
	// Escape from chip closes menu and restores trigger focus.
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	if w.menuOpen("shelves") {
		t.Fatal("Escape from chip did not close shelf menu")
	}

	// 2. Right-click context submenu (shelfPanel).
	act(w.a.closeDetail)()
	w.settle()
	if err := w.tt.RightClick("长夜行"); err != nil {
		t.Fatal(err)
	}
	w.settle()
	w.openSubmenu()

	w.tt.Key(0, ui.KeyDown)
	w.settle()
	firstSub := shelfFocusedAccess(w.tt)
	if len(firstSub) != 1 || firstSub[0].Role != ui.RoleMenuItemCheckBox || !firstSub[0].Selected {
		t.Fatalf("submenu Down want active descendant, got %+v", firstSub)
	}
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleToggleButton || f[0].Name != "周更" {
		t.Fatalf("submenu Tab want first recent chip 周更 focused, got %+v", f)
	}
	w.tt.Key(0, ui.KeyEnter)
	w.shelvesIdle()
	w.settle()
	if w.on("周更", id) {
		t.Fatal("submenu Enter on recent chip did not toggle shelf off")
	}
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	if f := shelfFocusedAccess(w.tt); len(f) != 1 || f[0].Role != ui.RoleMenuItemCheckBox || f[0].Name != firstSub[0].Name || !f[0].Selected {
		t.Fatalf("submenu Tab wrap want preserved active descendant %q restored, got %+v", firstSub[0].Name, f)
	}
	w.tt.Key(0, ui.KeyLeft)
	w.settle()
	if w.a.menu == nil || w.a.menu.child != nil {
		t.Fatalf("submenu Left with empty search did not return to parent menu: %+v", w.a.menu)
	}
	w.tt.Key(0, ui.KeyRight)
	w.settle()
	if w.a.menu == nil || w.a.menu.child == nil {
		t.Fatalf("submenu Right did not reopen submenu: %+v", w.a.menu)
	}
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	if w.a.menu == nil || w.a.menu.child != nil {
		t.Fatalf("submenu Escape from chip did not close submenu: %+v", w.a.menu)
	}
}

func TestShelfMenuTabScrollsRecentChipIntoView(t *testing.T) {
	w := newShelfMenuHarness(t)
	for i := range 12 {
		name := fmt.Sprintf("书架%02d", i+1)
		if _, err := w.s.Admin().CreateCategory(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
	act(w.a.loadLibrary)()
	w.until("extra shelves", func() bool { return !w.a.busy && w.shelf("书架12").key.id != 0 })
	for _, name := range []string{"周更", "短篇"} {
		act(func() { w.a.useShelf(w.shelf(name).key) })()
	}
	w.settle()

	w.openDetail("长夜行")
	w.openShelves()

	searchBox, ok := w.tt.AccessByRole(ui.RoleComboBox, zh.ShelfSearch())
	if !ok {
		t.Fatal("search combobox not found")
	}
	scrollTop := searchBox.Bounds.Y + searchBox.Bounds.H

	// Up wraps to the bottom row and scrolls the recent chips out of view.
	w.tt.Key(0, ui.KeyUp)
	w.settle()
	beforeChip, ok := w.tt.AccessByRole(ui.RoleToggleButton, "短篇")
	if !ok {
		t.Fatal("recent chip 短篇 not found")
	}
	if !beforeChip.Offscreen && beforeChip.Bounds.Y >= scrollTop {
		t.Fatalf("expected recent chip to be scrolled out of view before Tab, got %+v (scrollTop=%.1f)", beforeChip.Bounds, scrollTop)
	}

	// Tab into the first recent chip must scroll it back into the visible viewport.
	w.tt.Key(0, ui.KeyTab)
	w.settle()
	afterChip := shelfFocusedAccess(w.tt)
	if len(afterChip) != 1 || afterChip[0].Role != ui.RoleToggleButton || afterChip[0].Name != "短篇" {
		t.Fatalf("Tab want 短篇 chip focused, got %+v", afterChip)
	}
	if afterChip[0].Offscreen || afterChip[0].Bounds.H <= 0 || afterChip[0].Bounds.Y < scrollTop-1 {
		t.Fatalf("focused recent chip remained outside viewport after Tab: bounds=%+v offscreen=%v scrollTop=%.1f", afterChip[0].Bounds, afterChip[0].Offscreen, scrollTop)
	}

	// Scroll back to the bottom, then Shift+Tab into the last recent chip; it must also scroll into view.
	w.tt.Key(0, ui.KeyUp)
	w.settle()
	w.tt.Key(ui.Shift, ui.KeyTab)
	w.settle()
	lastChip := shelfFocusedAccess(w.tt)
	if len(lastChip) != 1 || lastChip[0].Role != ui.RoleToggleButton || lastChip[0].Name != "周更" {
		t.Fatalf("Shift+Tab want 周更 chip focused, got %+v", lastChip)
	}
	if lastChip[0].Offscreen || lastChip[0].Bounds.H <= 0 || lastChip[0].Bounds.Y < scrollTop-1 {
		t.Fatalf("focused recent chip remained outside viewport after Shift+Tab: bounds=%+v offscreen=%v scrollTop=%.1f", lastChip[0].Bounds, lastChip[0].Offscreen, scrollTop)
	}
}

func TestShelfMenuAnnouncements(t *testing.T) {
	w := newShelfMenuHarness(t)
	w.openDetail("长夜行")
	w.openShelves()
	_ = w.tt.Announcements()

	// Normal toggle on & off via keyboard announces immediately while menu is open.
	w.tt.Type("周更")
	w.settle()
	_ = w.tt.Announcements()
	w.tt.Key(0, ui.KeyEnter)
	w.shelvesIdle()
	w.settle()
	if got := w.tt.Announcements(); !slices.Contains(got, zh.ShelfPut(1, "周更")) {
		t.Fatalf("expected add announcement %q, got %q", zh.ShelfPut(1, "周更"), got)
	}
	w.tt.Key(0, ui.KeyEnter)
	w.shelvesIdle()
	w.settle()
	if got := w.tt.Announcements(); !slices.Contains(got, zh.ShelfTaken(1, "周更")) {
		t.Fatalf("expected remove announcement %q, got %q", zh.ShelfTaken(1, "周更"), got)
	}

	// Toggle failure inline.
	w.down.Store(true)
	w.tt.Key(0, ui.KeyEnter)
	p := w.a.menus["shelves"].shelves
	key := w.shelf("周更").key
	w.until("inline failure", func() bool { return p.failed[key] != nil })
	w.settle()
	if got := w.tt.Announcements(); !slices.Contains(got, zh.ShelfPutFailed("周更", p.failed[key](zh))) {
		t.Fatalf("expected inline failure announcement, got %q", got)
	}
	w.down.Store(false)

	// Toggling a shelf that queues an Undo toast (e.g. 弃置) must NOT duplicate the announcement on menu close.
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.tt.Type("弃置")
	w.settle()
	_ = w.tt.Announcements()
	w.tt.Key(0, ui.KeyEnter)
	w.shelvesIdle()
	w.settle()
	whileOpen := w.tt.Announcements()
	w.tt.Key(0, ui.KeyEscape) // clear search
	w.settle()
	w.tt.Key(0, ui.KeyEscape) // close menu -> flushes Undo toast
	w.settle()
	afterClose := w.tt.Announcements()
	wantDiscarded := zh.ShelfDiscarded(1, "弃置")
	allDiscarded := append(whileOpen, afterClose...)
	discardCount := 0
	for _, s := range allDiscarded {
		if s == wantDiscarded {
			discardCount++
		}
	}
	if discardCount != 1 {
		t.Fatalf("expected %q announced once (no duplicate), got %d times: open=%q close=%q", wantDiscarded, discardCount, whileOpen, afterClose)
	}

	// Reopen menu to test create shelf flows.
	w.openShelves()
	p = w.a.menus["shelves"].shelves
	_ = w.tt.Announcements()
	// Up twice reaches New shelf (last is Manage, second-to-last is New).
	w.tt.Key(0, ui.KeyUp)
	w.tt.Key(0, ui.KeyUp)
	w.settle()
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	if got := w.tt.Announcements(); !slices.Contains(got, zh.ShelfNewNeedsName()) {
		t.Fatalf("expected empty-name announcement %q, got %q", zh.ShelfNewNeedsName(), got)
	}

	// Create new shelf failure (CreateCategory fails).
	w.down.Store(true)
	w.tt.Type("失败书架")
	w.settle()
	_ = w.tt.Announcements()
	w.tt.Key(0, ui.KeyEnter)
	w.until("create failure", func() bool { return p.failed[shelfKey{}] != nil })
	w.settle()
	if got := w.tt.Announcements(); !slices.Contains(got, p.failed[shelfKey{}](zh)) {
		t.Fatalf("expected create failure announcement %q, got %q", p.failed[shelfKey{}](zh), got)
	}
	w.down.Store(false)

	// Create new shelf success: ShelfCreated is announced once (via fillNewShelf's Undo toast on close), not prematurely or twice.
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.tt.Type("慢慢看")
	w.settle()
	_ = w.tt.Announcements()
	w.tt.Key(0, ui.KeyEnter)
	w.until("new shelf", func() bool { return w.shelf("慢慢看").key.id != 0 })
	w.shelvesIdle()
	w.settle()
	createOpen := w.tt.Announcements()
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	createClose := w.tt.Announcements()
	wantCreated := zh.ShelfCreated("慢慢看")
	createdCount := 0
	for _, s := range append(createOpen, createClose...) {
		if s == wantCreated {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("expected %q announced once, got %d times: open=%q close=%q", wantCreated, createdCount, createOpen, createClose)
	}
}

// Creating a shelf whose follow-up placement fails must not announce ShelfCreated.
func TestCreatePickedShelfDoesNotAnnounceSuccessWhenPutFails(t *testing.T) {
	f := newShelfFixture(t, newShelfServer())
	var announced []string
	p := f.a.newShelfPicker(shelfTargets{ids: []int{1}})
	p.query = "半成品"
	p.isOpen = func() bool { return true }
	p.announce = func(text string) { announced = append(announced, text) }

	f.a.createPickedShelf(p)
	f.next("create 半成品").answer <- nil
	f.next("change [1] +[31] -[]").answer <- backend.ErrServerBusy
	f.idle()

	if slices.Contains(announced, zh.ShelfCreated("半成品")) {
		t.Fatalf("announced %q even though putting work on new shelf failed: %q", zh.ShelfCreated("半成品"), announced)
	}
	n := f.notice()
	if n.Type != toastError || n.Title == zh.ShelfCreated("半成品") {
		t.Fatalf("expected failure notice, got %+v", n)
	}
}

func TestShelfMenuRecentChipsNoOverflow(t *testing.T) {
	w := newShelfMenuHarness(t)
	longZH := "这是一个非常非常长的自定义书架名称用来测试最近使用标签在菜单内是否会超出右边界"
	longEN := "Very Long Custom Bookshelf Name For Testing Recent Shelf Chip Truncation Inside Menu"
	for _, name := range []string{longZH, longEN, "连载追更", "周末慢读"} {
		if _, err := w.s.Admin().CreateCategory(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
	act(w.a.loadLibrary)()
	w.until("extra shelves loaded", func() bool {
		return !w.a.busy && w.shelf(longZH).key.id != 0 && w.shelf(longEN).key.id != 0 && len(w.a.bookshelves()) >= recentShelvesFrom
	})

	// Put the work on longZH so one long chip renders in the selected (chipOn) state with a leading check icon.
	w.setShelf(w.shelf(longZH).key, true, w.ids[2])
	w.shelvesIdle()

	// Seed recent shelves (up to maxRecentShelves=3) with long Chinese, long English, and short names.
	for _, name := range []string{"周更", longEN, longZH} {
		act(func() { w.a.useShelf(w.shelf(name).key) })()
	}
	w.settle()

	w.openDetail("长夜行")

	for _, loc := range []string{"zh-Hans", "en"} {
		m := locales.In(loc)
		w.tt.SetLocale(loc)
		for _, dark := range []bool{false, true} {
			w.tt.SetDark(dark)
			theme := "light"
			if dark {
				theme = "dark"
			}
			for _, winW := range []float32{860, 1100} {
				w.tt.Resize(winW, 720)
				w.settle()
				w.click(m.ShelfButtonCount(w.a.heroShelves(w.a.detail).count))
				w.settle()

				tag := fmt.Sprintf("%s/%s/%.0fx720", loc, theme, winW)
				menu, ok := w.tt.AccessByRole(ui.RoleMenu, m.ShelfPutOn())
				if !ok {
					t.Fatalf("%s: shelf menu not found", tag)
				}
				menuRight := menu.Bounds.X + menu.Bounds.W
				maxChipRight := menuRight - float32(menuPad-1) - float32(menuRowX)

				for _, name := range []string{longZH, longEN, "周更"} {
					chip, ok := w.tt.AccessByRole(ui.RoleToggleButton, name)
					if !ok {
						t.Fatalf("%s: recent chip %q not found", tag, name)
					}
					if chip.Bounds.W <= 0 || chip.Bounds.H <= 0 {
						t.Errorf("%s: recent chip %q has degenerate bounds %+v", tag, name, chip.Bounds)
					}
					if right := chip.Bounds.X + chip.Bounds.W; right > maxChipRight+0.5 {
						t.Errorf("%s: recent chip %q overflows menu inner right edge: chipRight=%.1f > maxRight=%.1f (menuRight=%.1f, overflow=+%.1f)",
							tag, name, right, maxChipRight, menuRight, right-maxChipRight)
					}
					if chip.Bounds.X < menu.Bounds.X-0.5 {
						t.Errorf("%s: recent chip %q overflows menu left edge: chipX=%.1f < menuX=%.1f",
							tag, name, chip.Bounds.X, menu.Bounds.X)
					}
				}

				w.tt.Key(0, ui.KeyEscape)
				w.settle()
			}
		}
	}

	// Verify short recent chips keep their natural width and wrap side-by-side on the same row.
	w.tt.SetDark(false)
	w.tt.SetLocale("zh-Hans")
	w.tt.Resize(1100, 720)
	for _, name := range []string{longZH, "周更", "短篇"} {
		act(func() { w.a.useShelf(w.shelf(name).key) })()
	}
	w.settle()
	w.click(zh.ShelfButtonCount(w.a.heroShelves(w.a.detail).count))
	w.settle()
	shortA, okA := w.tt.AccessByRole(ui.RoleToggleButton, "短篇")
	shortB, okB := w.tt.AccessByRole(ui.RoleToggleButton, "周更")
	if !okA || !okB {
		t.Fatalf("short recent chips not found: okA=%v okB=%v", okA, okB)
	}
	if shortA.Bounds.Y != shortB.Bounds.Y {
		t.Errorf("short chips should stay side-by-side on the same row: 短篇=%+v 周更=%+v", shortA.Bounds, shortB.Bounds)
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
}
