package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

func homeShelfFixture(t *testing.T) *shelfFixture {
	t.Helper()
	f, _ := displayFixture(t, map[string]bool{backend.ShelfPolicyHideFromHome: false, backend.ShelfPolicyBlurCovers: false})
	f.a.homePage = &homePage{}
	return f
}

func (f *shelfFixture) homeAddIDs() (out []string) {
	for _, x := range f.a.homeAdds() {
		out = append(out, x.id)
	}
	return out
}

func TestHomeOffersEveryShelf(t *testing.T) {
	f := homeShelfFixture(t)
	a := f.a
	weekly := a.homeShelfID(onWeekly)
	if got := a.homeLayout().Visible(); slices.Contains(got, weekly) || !slices.Contains(got, homeLaterID) {
		t.Fatalf("shows %q at first", got)
	}
	for _, b := range a.homeShelves() {
		if b.key.kind != shelfLater && !slices.Contains(f.homeAddIDs(), a.homeShelfID(b.key)) {
			t.Fatalf("does not offer %q: %q", b.name, f.homeAddIDs())
		}
	}
	a.setHomeLayout(home.Restore(a.cfg.Home, a.homeDefaults(), weekly))
	a.setHomeLayout(home.SetSpan(a.cfg.Home, a.homeDefaults(), weekly, home.Full))
	if !slices.Contains(a.homeLayout().Visible(), weekly) || slices.Contains(f.homeAddIDs(), weekly) || a.homeSpan(weekly) != home.Full {
		t.Fatalf("layout %+v", a.cfg.Home)
	}
	if got := a.cfg.Home.Order; slices.Contains(got, a.homeShelfID(onShort)) {
		t.Fatalf("saved a place for a shelf that is not on Home: %q", got)
	}
	m, _ := a.homeModule(weekly)
	if m.name(zh) != "周更" {
		t.Fatalf("named %q", m.name(zh))
	}
	// A shelf hidden from Home leaves and comes back to its place.
	f.setPolicy(testWeeklyShelf, map[string]bool{backend.ShelfPolicyHideFromHome: true})
	if _, ok := a.homeModule(weekly); ok || slices.Contains(f.homeAddIDs(), weekly) {
		t.Fatal("shows a shelf hidden from Home")
	}
	f.setPolicy(testWeeklyShelf, map[string]bool{})
	if _, ok := a.homeModule(weekly); !ok || a.homeSpan(weekly) != home.Full {
		t.Fatalf("lost the shelf: %+v", a.cfg.Home)
	}
}

// The layout is one for all accounts, and shelf numbers repeat between them.
func TestHomeKeepsShelvesOfOtherAccounts(t *testing.T) {
	f := homeShelfFixture(t)
	a := f.a
	weekly := a.homeShelfID(onWeekly)
	a.setHomeLayout(home.Restore(a.cfg.Home, a.homeDefaults(), weekly))
	a.setHomeLayout(home.MoveTo(a.cfg.Home, a.homeDefaults(), weekly, 0))
	account := a.cfg.Account
	other := a.cfg.lastAccount()
	other.User++
	a.cfg.Account = &other
	if a.homeShelfID(onWeekly) == weekly {
		t.Fatal("accounts share the ID")
	}
	cards, _, _ := a.homeCards(&homePage{editing: true}, 1000)
	for _, k := range cards {
		if k.mod.id == weekly {
			t.Fatal("shows a shelf of another account")
		}
		a.homePage.shown = append(a.homePage.shown, k.mod.id)
	}
	// The unseen shelf does not count when moving, and stays after the edit.
	last := a.homePage.shown[len(a.homePage.shown)-1]
	first := a.homePage.shown[0]
	a.homeMove(last, -1)
	a.moveHome(first, 1)
	want := slices.Clone(a.homePage.shown)
	n := len(want)
	want[n-1], want[n-2] = want[n-2], want[n-1]
	want[0], want[1] = want[1], want[0]
	got := slices.DeleteFunc(a.homeLayout().Visible(), func(id string) bool { return id == weekly })
	if !slices.Equal(got, want) {
		t.Fatalf("moved to %q, want %q", got, want)
	}
	a.cfg.Account = account
	if !slices.Contains(a.homeLayout().Visible(), weekly) {
		t.Fatalf("forgot the shelf: %+v", a.cfg.Home)
	}
	// Neither does it before the shelves are read.
	a.shelfDefs = shelfDefs{}
	a.setHomeLayout(home.Hide(a.cfg.Home, a.homeDefaults(), "random"))
	if !slices.Contains(a.homeLayout().Visible(), weekly) {
		t.Fatal("an edit before the shelves load drops them")
	}
}

func TestWeekShelfFollowsChoice(t *testing.T) {
	f := homeShelfFixture(t)
	a := f.a
	f.setPolicy(testWeeklyShelf, map[string]bool{}, 2)
	a.marks.values[marks.Key(marks.Favorite, 1)] = "5"
	a.marks.rev++
	if b, ok := a.weekShelf(); !ok || b.key.kind != shelfFavorite || !a.weekPicked()(1) || a.weekPicked()(2) {
		t.Fatalf("starts with %+v", b)
	}
	a.setWeekShelf(onWeekly)
	if a.weekPicked()(1) || !a.weekPicked()(2) || a.weekLaneFull(zh, home.LaneFavorite) != "周更" || a.weekLaneFull(zh, home.LaneUpdates) != zh.HomeLaneUpdates() {
		t.Fatalf("lane %q", a.weekLaneFull(zh, home.LaneFavorite))
	}
	a.openWeekShelf()
	if a.section != sectionLib || a.shelf.key != onWeekly {
		t.Fatalf("opened %+v", a.shelf.key)
	}
	f.setPolicy(testWeeklyShelf, map[string]bool{backend.ShelfPolicyHideFromHome: true})
	if b, _ := a.weekShelf(); b.key.kind != shelfFavorite {
		t.Fatalf("follows a shelf hidden from Home: %+v", b)
	}
	if slices.ContainsFunc(a.weekShelves(), func(b bookshelf) bool { return b.key.kind == shelfDiscarded }) {
		t.Fatal("offers discarded works, which never update")
	}
}

// With Favorites deleted, the only shelf left can still be picked.
func TestWeekShelfOffersLastShelf(t *testing.T) {
	f := homeShelfFixture(t)
	a := f.a
	a.shelfDefs.list = slices.DeleteFunc(slices.Clone(a.shelfDefs.list), func(d backend.CategoryDetail) bool { return d.ID != testWeeklyShelf })
	a.shelfDefs.rev++
	a.smartShelves = nil
	if list := a.weekShelves(); len(list) != 1 || list[0].key != onWeekly {
		t.Fatalf("shelves %+v", list)
	}
	if _, ok := a.weekShelf(); ok || !a.weekShelfOpen() {
		t.Fatal("does not offer the only shelf")
	}
	a.setWeekShelf(onWeekly)
	if b, ok := a.weekShelf(); !ok || b.key != onWeekly || a.weekShelfOpen() {
		t.Fatalf("picked %+v; still offers a choice %v", b, a.weekShelfOpen())
	}
}

func TestHomeShelfWidget(t *testing.T) {
	w := manageShelves(t)
	w.tt.Resize(1280, 3200)
	act(func() { w.a.section = sectionHome })()
	w.until("Home", func() bool { return w.a.homePage != nil && w.a.homePage.loaded })
	w.settle()
	w.click(zh.HomeEdit())
	w.settle()
	w.click(zh.HomeAddWidget())
	w.settle()
	w.click(zh.HomeAddWidgetTitle("快追平"))
	w.settle()
	if !w.tt.HasText(zh.CommonSectionGroup("快追平")) || w.tt.HasText(zh.HomeAddWidgetTitle("快追平")) {
		t.Fatalf("not added: %q", w.tt.Texts())
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.click(zh.HomeFinishEditing())
	w.settle()
	w.click(zh.HomeShelfAll("快追平"))
	w.settle()
	if w.a.section != sectionLib || w.a.shelf.key.kind != shelfSmart {
		t.Fatalf("opened %q %+v", w.a.section, w.a.shelf.key)
	}
}
