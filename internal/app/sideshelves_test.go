package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// filedShelves is libraryShelves with both works on one manual shelf and the first also on another.
func filedShelves(t *testing.T) (w *workShelf, weekly, short bookshelf) {
	t.Helper()
	w = libraryShelves(t)
	weekly, short = w.shelf("周更"), w.shelf("短篇")
	works := w.a.libraryShelfManga()
	w.setShelf(weekly.key, true, works[0].id, works[1].id)
	w.setShelf(short.key, true, works[0].id)
	w.shelvesIdle()
	w.settle()
	w.shows("the filed works", "周更 2", "短篇 1")
	return w, weekly, short
}

func (w *workShelf) shows(what string, rows ...string) {
	w.t.Helper()
	for _, r := range rows {
		if !w.hasNamed(r) {
			w.t.Fatalf("%s: no shelf %q in %q", what, r, w.tt.Texts())
		}
	}
}

// selected is the name of the sidebar's selected entry.
func (w *workShelf) selected() string {
	for _, n := range w.tt.AccessAll() {
		if n.Role == ui.RoleTreeItem && n.Selected {
			return n.Name
		}
	}
	return ""
}

func (w *workShelf) wantShelf(what string, key shelfKey, title, selected string) {
	w.t.Helper()
	if w.a.section != sectionLib || w.a.shownDetail() != nil || w.a.shelf.key != key {
		w.t.Fatalf("%s: section %q, detail %v, shelf %+v; want %+v", what, w.a.section, w.a.shownDetail() != nil, w.a.shelf.key, key)
	}
	if !w.tt.HasText(title) || w.selected() != selected {
		w.t.Fatalf("%s: %q is selected, want %q under the title %q: %q", what, w.selected(), selected, title, w.tt.Texts())
	}
}

func TestSidebarSwitchesShelves(t *testing.T) {
	w, weekly, short := filedShelves(t)
	lib := zh.NavLibrary()
	w.click("周更 2")
	w.settle()
	w.wantShelf("a shelf", weekly.key, "周更", "周更 2")
	w.click("短篇 1")
	w.settle()
	w.wantShelf("another shelf", short.key, "短篇", "短篇 1")
	w.click(lib)
	w.settle()
	w.wantShelf("the library", allShelves, lib, lib)

	// From another page.
	w.click(zh.NavHistory())
	w.settle()
	if w.selected() != zh.NavHistory() {
		t.Fatalf("%q is selected on the history page", w.selected())
	}
	w.click("周更 2")
	w.settle()
	w.wantShelf("a shelf from another page", weekly.key, "周更", "周更 2")

	// Another page does not lose the shelf, but the library's own entry is all of it.
	w.click(zh.NavHistory())
	w.settle()
	w.click(lib)
	w.settle()
	w.wantShelf("the library from another page", allShelves, lib, lib)
}

// Home's shelves hold work cards. A reload while the details of one are open must
// not take its work away, which the sidebar needs on every page.
func TestSidebarShelvesOutliveReloadUnderDetail(t *testing.T) {
	w, weekly, _ := filedShelves(t)
	act(func() { w.a.section = sectionHome })()
	w.settle()
	works, _ := w.a.homeShelfWorks(weekly)
	i := slices.IndexFunc(works, func(m *manga) bool { return m.work != nil })
	if i < 0 {
		t.Fatalf("no grouped work among the %d Home shows", len(works))
	}
	card := works[i]
	act(func() { w.a.openDetailFromCover(card, sectionHome, feedFlight{}) })()
	w.until("the detail page", func() bool { return w.a.shownDetail() != nil && !w.a.detail.loading })
	if d := w.a.detail; d.m.id != card.id || d.m.work != nil {
		t.Fatalf("the details show %d (work %v), want the source %d", d.m.id, d.m.work, card.id)
	}
	act(w.a.loadLibrary)()
	w.until("the reload", func() bool { return !w.a.busy })
	w.settle()
	if card.work == nil {
		t.Fatal("the reload took the card's work away")
	}
	w.shows("after the reload", "周更 2", "短篇 1")
}

func TestSidebarShelvesCloseDetail(t *testing.T) {
	w, weekly, short := filedShelves(t)
	lib := zh.NavLibrary()
	open := func() {
		t.Helper()
		act(func() { w.a.openDetail(w.a.visible[0]) })()
		w.until("the detail page", func() bool { return w.a.shownDetail() != nil && !w.a.detail.loading })
		w.settle()
	}
	w.click("周更 2")
	w.settle()
	open()
	if w.selected() != "周更 2" {
		t.Fatalf("%q is selected over a detail page", w.selected())
	}
	w.click("周更 2")
	w.settle()
	w.wantShelf("the shelf it was opened from", weekly.key, "周更", "周更 2")
	open()
	w.click("短篇 1")
	w.settle()
	w.wantShelf("another shelf", short.key, "短篇", "短篇 1")
	open()
	w.click(lib)
	w.settle()
	w.wantShelf("the library", allShelves, lib, lib)

	// A detail page kept behind another section is what the library's entry returns to.
	w.click("周更 2")
	w.settle()
	open()
	w.click(zh.NavHistory())
	w.settle()
	w.click(lib)
	w.settle()
	if w.a.shownDetail() == nil || w.a.shelf.key != weekly.key {
		t.Fatalf("detail %v on shelf %+v", w.a.shownDetail() != nil, w.a.shelf.key)
	}
}

func TestSidebarShelvesByKeyboard(t *testing.T) {
	w, weekly, _ := filedShelves(t)
	act(func() { w.a.mainNav.Focus(ui.FocusOptions{FocusVisible: true}) })()
	w.settle()
	for range 8 {
		w.tt.Key(0, ui.KeyDown)
		w.settle()
		if w.a.shelf.key == w.shelf("快追平").key {
			break
		}
	}
	w.wantShelf("Down", w.shelf("快追平").key, "快追平", "快追平 1")
	for range 9 {
		if w.a.shelf.key == weekly.key {
			break
		}
		w.tt.Key(0, ui.KeyUp)
		w.settle()
	}
	w.wantShelf("Up", weekly.key, "周更", "周更 2")
	if !w.a.mainNav.Focused() {
		t.Fatal("choosing a shelf took the focus from the sidebar")
	}

	s := &w.a.sideShelf
	for _, step := range []struct {
		what string
		mods ui.Modifiers
		want func() bool
	}{
		{"the fold button", 0, s.fold.Focused},
		{"the menu button", 0, s.more.Focused},
		{"back to the fold button", ui.Shift, s.fold.Focused},
		{"back to the sidebar", ui.Shift, w.a.mainNav.Focused},
	} {
		w.tt.Key(step.mods, ui.KeyTab)
		w.tt.Frame()
		if !step.want() {
			t.Fatalf("Tab did not reach %s", step.what)
		}
	}
	w.tt.Key(0, ui.KeyTab)
	w.tt.Key(0, ui.KeyDown)
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	if w.a.shelf.key != weekly.key || !w.a.cfg.ShelvesFolded || w.hasNamed("周更 2") {
		t.Fatalf("shelf %+v, folded %v", w.a.shelf.key, w.a.cfg.ShelvesFolded)
	}
	w.tt.Key(0, ui.KeyTab)
	w.tt.Key(0, ui.KeyTab)
	w.tt.Frame()
	if w.a.mainNav.Focused() || s.fold.Focused() || s.more.Focused() {
		t.Fatal("Tab did not leave the sidebar")
	}
}

// Folded, the title and the floating bar switch shelves. Unfolded, only the sidebar does.
func TestFoldedShelvesMoveToTitle(t *testing.T) {
	w, weekly, short := filedShelves(t)
	fold := zh.CommonSectionGroup(zh.ShelfTabs())
	title := func() bool { _, ok := w.tt.AccessByRole(ui.RoleButton, zh.ShelfTabs()); return ok }
	if title() {
		t.Fatal("both the sidebar and the title switch shelves")
	}
	w.click("周更 2")
	w.settle()
	w.click(fold)
	w.settle()
	if w.hasNamed("短篇 1") || !title() {
		t.Fatalf("folded: %q", w.tt.Texts())
	}
	w.wantShelf("folding keeps the shelf", weekly.key, "周更", zh.NavLibrary())
	if !loadConfig(strings.TrimSuffix(w.a.cfg.path, "config.json")).ShelvesFolded {
		t.Fatal("the choice was not saved")
	}

	// The library's entry is a page here, and keeps its shelf.
	w.click(zh.NavHistory())
	w.settle()
	w.click(zh.NavLibrary())
	w.settle()
	w.wantShelf("returning", weekly.key, "周更", zh.NavLibrary())

	w.click(zh.ShelfTabs())
	w.settle()
	if !w.menuOpen("shelf-title") {
		t.Fatalf("the title's menu did not open: %q", w.tt.Texts())
	}
	for _, want := range []string{zh.CommonAll(), "短篇", zh.ShelfMenuEdit("周更"), zh.ShelfManage()} {
		if !w.tt.HasText(want) {
			t.Fatalf("no %q in the title's menu: %q", want, w.tt.Texts())
		}
	}
	w.click("短篇")
	w.settle()
	w.wantShelf("the title's menu", short.key, "短篇", zh.NavLibrary())

	w.click(fold)
	w.settle()
	if title() || w.selected() != "短篇 1" {
		t.Fatalf("unfolded: %q is selected", w.selected())
	}
}

// A window too low for the list gives the shelves to the title. A resize is not the user folding them.
func TestLowWindowMovesShelvesToTitle(t *testing.T) {
	w, _, _ := filedShelves(t)
	w.tt.Resize(1000, 480)
	w.settle()
	if w.hasNamed("周更 2") || !w.hasNamed(zh.ShelfTabs()) || w.hasNamed(zh.ShelfMenuButton()) || w.a.cfg.ShelvesFolded {
		t.Fatalf("in a low window: %q", w.tt.Texts())
	}
	for _, label := range []string{zh.NavDownloads(), zh.NavSettings()} {
		if r, ok := w.tt.Find(label); !ok || r.Y+r.H > 480 {
			t.Errorf("%s is at %+v", label, r)
		}
	}
	w.tt.Resize(1000, 700)
	w.settle()
	w.shows("in a higher window", "周更 2", "短篇 1")
	if _, ok := w.tt.AccessByRole(ui.RoleButton, zh.ShelfTabs()); ok {
		t.Fatal("the title still switches shelves")
	}
}

// Many shelves scroll between the sections and the server, which stay, and the selected one stays in view.
func TestManyShelvesScrollInSidebar(t *testing.T) {
	w, _, _ := filedShelves(t)
	for i := range 14 {
		name := fmt.Sprintf("很长很长很长的虚构书架名 %02d", i)
		if _, err := w.s.Admin().CreateShelf(t.Context(), api.SaveShelf{Name: name, Match: "all", Position: 10 + i, Rules: []api.ShelfRule{{Field: "unread", Op: "gte", Number: 0}}}); err != nil {
			t.Fatal(err)
		}
	}
	act(w.a.loadLibrary)()
	w.until("the shelves", func() bool { return !w.a.busy && len(w.a.shelfTabs()) >= 17 })
	w.tt.Resize(860, 700)
	w.settle()
	act(func() { w.a.mainNav.Focus() })()
	last := "很长很长很长的虚构书架名 13 1"
	for range 24 {
		if w.selected() == last {
			break
		}
		w.tt.Key(0, ui.KeyDown)
		w.settle()
	}
	if w.selected() != last {
		t.Fatalf("Down chose %q", w.selected())
	}
	row, _ := w.tt.AccessNamed(last)
	gear, ok := w.tt.Find(zh.NavSettings())
	if head, _ := w.tt.Find(zh.NavLibrary()); !ok || head.Y <= 0 || gear.Y+gear.H > 700 {
		t.Fatalf("the library is at %+v and the settings at %+v", head, gear)
	}
	if row.Offscreen || row.Bounds.H < navRowH || row.Bounds.Y+row.Bounds.H > gear.Y {
		t.Fatalf("the selected row is at %+v, the settings at %+v", row.Bounds, gear)
	}
	// The long name leaves the page's tools where they are.
	for _, lang := range []string{"zh-Hans", "en"} {
		w.tt.SetLocale(lang)
		w.settle()
		m := locales.In(lang)
		for _, label := range []string{m.LibrarySearch(), m.LibraryCheckUpdates()} {
			if r, ok := w.tt.Find(label); !ok || r.X < pageLeft || r.X+r.W > 860-shelfRight+1 {
				t.Errorf("%s: %s is at %+v", lang, label, r)
			}
		}
	}
}

// The sidebar follows the shelves on every page, not only on the library's.
func TestSidebarShelvesFollowOnOtherPages(t *testing.T) {
	w, weekly, _ := filedShelves(t)
	w.click(zh.NavHistory())
	w.settle()
	w.setShelf(weekly.key, false, w.a.libraryShelfManga()[0].id)
	w.settle()
	w.shows("after a removal", "周更 1")
	w.shelvesIdle()

	// The shelf last seen in the library is not in view here, so the menu does not offer to edit it.
	act(func() { w.a.shelf.key = weekly.key })()
	w.settle()
	w.shelfMenu("")
	if w.tt.HasText(zh.ShelfMenuEdit("周更")) || !w.tt.HasText(zh.ShelfManage()) {
		t.Fatalf("the menu on another page: %q", w.tt.Texts())
	}
}

// The menu grows from its button over the page and leaves the list in view.
func TestSidebarShelfMenuOpensBesideList(t *testing.T) {
	w, _, _ := filedShelves(t)
	b, _ := w.tt.Find(zh.ShelfMenuButton())
	w.shelfMenu("")
	item, ok := w.tt.Find(zh.ShelfManage())
	if !ok || item.X < b.X || item.Y < b.Y {
		t.Fatalf("the menu's item is at %+v, its button at %+v", item, b)
	}
}

func TestSidebarShelvesUnfoldInTurn(t *testing.T) {
	w, _, _ := filedShelves(t)
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	w.settle()
	fold := zh.CommonSectionGroup(zh.ShelfTabs())
	at := func(name string) float32 {
		r, _ := w.tt.AccessNamed(name)
		return r.Bounds.Y
	}
	first, last := "短篇 1", "快追平 1" // The list cuts off the row above them while it moves.
	restFirst, restLast := at(first), at(last)
	w.click(fold)
	w.tt.Advance(60 * time.Millisecond)
	if w.a.sideShelf.state() == nil || !w.a.cfg.ShelvesFolded {
		t.Fatal("not folding")
	}
	w.click(fold) // Turns back halfway.
	w.settle()
	if at(first) != restFirst || at(last) != restLast {
		t.Fatalf("after turning back the rows rest at %v and %v, want %v and %v", at(first), at(last), restFirst, restLast)
	}
	w.click(fold)
	w.settle()
	if w.hasNamed(first) || w.tt.FrameRequested() {
		t.Fatalf("folded: row shown %v, still drawing %v", w.hasNamed(first), w.tt.FrameRequested())
	}
	w.click(fold)
	w.tt.Frame()
	w.tt.Advance(50 * time.Millisecond)
	above, below := restFirst-at(first), restLast-at(last)
	if above <= 0 || below <= above {
		t.Fatalf("the rows are %v and %v above their places; the lower one should be further behind", above, below)
	}
	w.settle()
	if at(first) != restFirst || at(last) != restLast {
		t.Fatalf("the rows came to rest at %v and %v, want %v and %v", at(first), at(last), restFirst, restLast)
	}

	setPrefs(w.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	w.click(fold)
	w.tt.Frame()
	if w.hasNamed(first) {
		t.Fatal("with Reduce Motion the rows should go at once")
	}
}
