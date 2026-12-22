package app

import (
	"context"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/egoist/mygo/ui"
)

func showAllWorks(*manga) bool { return false }

const testNSFWShelf = 6

var onNSFW = shelfKey{shelfSmart, testNSFWShelf}

// displayFixture adds the NSFW shelf, whose edits take effect at once.
func displayFixture(t *testing.T, policy map[string]bool) (*shelfFixture, *shelfServer) {
	t.Helper()
	f, s := manageFixture(t)
	base := s.loadFn
	nsfw := backend.SmartShelf{ID: testNSFWShelf, Revision: 1, System: marks.NSFW, SmartShelfDefinition: backend.SmartShelfDefinition{
		Name: "NSFW", Icon: "eye-off", Match: shelves.MatchAll, Policy: policy,
		Rules: []backend.SmartShelfRule{{Field: shelves.FieldNSFW, Op: shelves.OpIs}},
	}}
	s.loadFn = func(ctx context.Context, n int) ([]backend.SmartShelfResult, error) {
		list, err := base(ctx, n)
		s.mu.Lock()
		defer s.mu.Unlock()
		return append(list, backend.SmartShelfResult{SmartShelf: shelves.CloneShelf(nsfw)}), err
	}
	s.updateFn = func(_ context.Context, _, revision int64, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if nsfw.Revision != revision {
			return backend.SmartShelf{}, backend.ErrShelfConflict
		}
		nsfw.Revision, nsfw.SmartShelfDefinition = revision+1, def
		return shelves.CloneShelf(nsfw), nil
	}
	f.a.loadSmartShelves()
	f.idle()
	return f, s
}

func (f *shelfFixture) setPolicy(category int, policy map[string]bool, members ...int) {
	f.Helper()
	f.s.mu.Lock()
	_ = f.s.editDef(category, func(d *backend.CategoryDetail) { d.Policy = policy })
	for _, id := range members {
		f.s.setLocked(category, id, true)
	}
	f.s.mu.Unlock()
	f.a.loadLibrary()
	f.idle()
}

func TestShelfHidesAndBlursItsWorks(t *testing.T) {
	f, _ := displayFixture(t, nil)
	before := f.a.homeHideKey()
	f.setPolicy(testWeeklyShelf, map[string]bool{backend.ShelfPolicyHideFromHome: true}, 1)
	f.setPolicy(testShortShelf, map[string]bool{backend.ShelfPolicyBlurCovers: true}, 2)
	one, two, three := f.a.mangaByID(1), f.a.mangaByID(2), f.a.mangaByID(3)
	if f.a.homeHideKey() == before {
		t.Fatal("lists filtered before the options changed are still used")
	}
	check := func(what string, m *manga, hidden, blurred bool) {
		t.Helper()
		if f.a.homeHidden(m) != hidden || f.a.nsfwBlurred(m) != blurred {
			t.Fatalf("%s: hidden %v, blurred %v", what, f.a.homeHidden(m), f.a.nsfwBlurred(m))
		}
	}
	check("on the hidden shelf", one, true, false)
	check("on the blurred shelf", two, false, true)
	check("on neither", three, false, false)
	if f.a.noticeCoverShown(two) {
		t.Fatal("a notification shows a blurred cover")
	}
	f.a.nsfwRevealed = true
	check("revealed", one, false, false)
	check("revealed", two, false, false)
	if !f.a.offHome(one) || !f.a.coverHidden(two) {
		t.Fatal("revealing in the app also reveals widgets")
	}
	f.a.nsfwRevealed = false

	// With the NSFW options off, shelves still apply.
	f.a.cfg.NSFWHide, f.a.cfg.NSFWBlur = "off", "off"
	check("NSFW shown", one, true, false)
	check("NSFW shown", two, false, true)

	// The user's change counts before the server confirms it.
	before = f.a.homeHideKey()
	f.put(onWeekly, false, nil, 1)
	check("just taken off", one, false, false)
	if f.a.homeHideKey() == before {
		t.Fatal("Home keeps the list from before the shelf changed")
	}
	f.next("change [1] +[] -[21]").answer <- nil
	f.idle()
	check("taken off", one, false, false)
}

func TestUnknownSmartShelfDoesNotHide(t *testing.T) {
	f, _ := displayFixture(t, nil)
	f.a.smartShelves.raw[0].Policy = map[string]bool{backend.ShelfPolicyHideFromHome: true}
	f.a.smartShelves.raw[0].Unknown = []int{2}
	f.a.smartShelves.raw[0].Matched = []int{1}
	f.a.smartShelves.rebuildViews()
	if !f.a.homeHidden(f.a.mangaByID(1)) || f.a.homeHidden(f.a.mangaByID(2)) {
		t.Fatal("only works known to be on the shelf are hidden")
	}
}

func TestNSFWShelfDecides(t *testing.T) {
	off := map[string]bool{backend.ShelfPolicyHideFromHome: false, backend.ShelfPolicyBlurCovers: false}
	f, _ := displayFixture(t, off)
	a := f.a
	shows := func(what string, hides, blurs bool) {
		t.Helper()
		if a.nsfwHides() != hides || a.nsfwBlurs() != blurs {
			t.Fatalf("%s: hides %v, blurs %v", what, a.nsfwHides(), a.nsfwBlurs())
		}
	}
	shows("both off on the shelf", false, false)
	if a.homeHideKey().on || a.homeHidePending() {
		t.Fatal("Home waits for marks nothing depends on")
	}
	smart := a.smartShelves
	a.smartShelves = nil
	shows("before the shelves load", false, false)
	account := a.cfg.NSFWShelf.Account
	a.cfg.NSFWShelf.Account.User++
	shows("another account", true, true)
	a.cfg.NSFWShelf.Account = account
	a.smartShelves = smart

	f.openEdit(onNSFW, func(d *shelfDraft) { d.blur = true })
	f.idle()
	shows("blur turned on", false, true)
	if a.cfg.NSFWShelf.Clear || !a.cfg.NSFWShelf.Show {
		t.Fatalf("remembered %+v", a.cfg.NSFWShelf)
	}
}

// A preference turned off before shelves existed is kept until the option is used.
func TestNSFWPreferenceUntilShelfEdited(t *testing.T) {
	f, _ := displayFixture(t, nil)
	f.a.cfg.NSFWHide = "off"
	if f.a.nsfwHides() || !f.a.nsfwBlurs() {
		t.Fatal("the old preference was dropped")
	}
	f.openEdit(onNSFW, func(d *shelfDraft) { d.name = "成人" })
	f.idle()
	if f.a.nsfwHides() || f.a.cfg.NSFWHide == "" {
		t.Fatal("renaming the shelf changed what is hidden")
	}
	f.openEdit(onNSFW, func(d *shelfDraft) { d.hide = true })
	f.idle()
	if !f.a.nsfwHides() || f.a.cfg.NSFWHide != "" {
		t.Fatalf("hides %v, preference %q, problem %q", f.a.nsfwHides(), f.a.cfg.NSFWHide, f.problem())
	}
	// The shelf never stored the option, so turning it off has to say so.
	f.openEdit(onNSFW, func(d *shelfDraft) { d.blur = false })
	f.idle()
	if f.a.nsfwBlurs() {
		t.Fatal("blur is still on")
	}
}

func TestLaterShelfDecidesRemoval(t *testing.T) {
	f, _ := displayFixture(t, nil)
	if f.a.laterRemoves() {
		t.Fatal("removes without the option")
	}
	f.setPolicy(testLaterShelf, map[string]bool{backend.ShelfPolicyRemoveAfterRead: true})
	if !f.a.laterRemoves() {
		t.Fatal("the option has no effect")
	}
	f.a.cfg.LaterAutoRemove = "off"
	if f.a.laterRemoves() {
		t.Fatal("the old preference was dropped")
	}
}

func TestShelfDisplayOptionsOnPage(t *testing.T) {
	w := manageShelves(t)
	w.a.settingsTab, w.a.settingsPage = "look", ""
	touch()
	w.settle()
	if w.tt.HasText(zh.LibraryHideNSFW()) || !w.tt.HasText(zh.SettingsNSFWShelf()) {
		t.Fatal("two places to hide NSFW works")
	}
	w.tt.Resize(1100, 640) // The options start below the fold.
	act(func() { w.a.openShelfOptions(w.a.nsfwShelfKey()) })()
	w.managed("the shelf page")
	if b, _ := w.a.bookshelf(w.a.shelfManage.open); !b.system || w.a.shelfManage.mode != shelfRowEdit {
		t.Fatalf("opened %+v", w.a.shelfManage)
	}
	w.click(zh.ShelfOptionHide())
	w.tt.Resize(1100, 1400)
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	w.click(zh.ShelfEdit("NSFW"))
	w.settle()
	w.click(zh.ShelfOptionBlur())
	w.click(zh.SettingsActionSave())
	w.managed("saved")
	if !w.a.nsfwHides() || w.a.nsfwBlurs() {
		t.Fatalf("hides %v, blurs %v: %q", w.a.nsfwHides(), w.a.nsfwBlurs(), w.tt.Texts())
	}

	later := zh.LibraryReadLater()
	w.click(zh.ShelfEdit(later))
	w.settle()
	w.click(zh.ShelfOptionRemove())
	w.click(zh.SettingsActionSave())
	w.managed("saved")
	if w.a.laterRemoves() || w.failures() != 0 {
		t.Fatalf("still removes; %q", w.tt.Texts())
	}
	w.click(zh.ShelfEdit("周更"))
	w.settle()
	if w.tt.HasText(zh.ShelfOptionRemove()) {
		t.Fatal("offers removal where it cannot tell when a work was added")
	}
}
