package app

import (
	"context"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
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
		for _, key := range []string{backend.ShelfPolicyHideFromHome, backend.ShelfPolicyBlurCovers} {
			if _, ok := def.Policy[key]; def.Policy != nil && !ok {
				def.Policy[key] = false // As the Shiki connection sends what is left out.
			}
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
	smart, memory := a.smartShelves, a.cfg.ShelfMemory
	a.smartShelves = nil
	shows("before the shelves load", false, false)
	other := *memory
	other.Account.User++
	a.cfg.ShelfMemory = &other
	shows("another account", true, true)
	a.cfg.ShelfMemory, a.smartShelves = memory, smart

	f.openEdit(onNSFW, func(d *shelfDraft) { d.blur = true })
	f.idle()
	shows("blur turned on", false, true)
	if a.cfg.ShelfMemory.Clear || !a.cfg.ShelfMemory.Show {
		t.Fatalf("remembered %+v", a.cfg.ShelfMemory)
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
	if !f.a.nsfwBlurs() {
		t.Fatal("saving another option turned blur off")
	}
	// The shelf never stored the option, so turning it off has to say so.
	f.openEdit(onNSFW, func(d *shelfDraft) { d.blur = false })
	f.idle()
	if f.a.nsfwBlurs() {
		t.Fatal("blur is still on")
	}
}

// A saved library shows before the shelves are read, or without them if the server fails.
func TestShelfMemoryCoversUntilLoaded(t *testing.T) {
	f, _ := displayFixture(t, map[string]bool{backend.ShelfPolicyHideFromHome: false, backend.ShelfPolicyBlurCovers: false})
	a := f.a
	f.setPolicy(testWeeklyShelf, map[string]bool{backend.ShelfPolicyBlurCovers: true}, 1)
	f.setPolicy(testShortShelf, map[string]bool{backend.ShelfPolicyHideFromHome: true}, 2)
	one, two, three := a.mangaByID(1), a.mangaByID(2), a.mangaByID(3)
	defs, smart := a.shelfDefs, a.smartShelves
	a.shelfDefs, a.smartShelves = shelfDefs{}, nil
	if !a.nsfwBlurred(one) || a.nsfwBlurred(three) || !a.homeHidden(two) || a.homeHidden(three) {
		t.Fatal("options of manual shelves are not kept until they load")
	}
	a.shelfDefs = defs
	a.smartShelves = smart
	a.smartShelves.raw[0].Policy = map[string]bool{backend.ShelfPolicyBlurCovers: true}
	a.smartShelves.raw[0].Matched = []int{2}
	a.smartShelves.rebuildViews()
	a.rememberShelves()
	if a.nsfwBlurred(three) || !a.nsfwBlurred(two) {
		t.Fatal("smart shelf blurs the wrong works")
	}
	a.smartShelves = &smartShelvesState{state: smartShelvesFailed, err: backend.ErrServerBusy}
	if !a.nsfwBlurred(two) || a.nsfwCoverState(three) != nsfwCoverPending || a.noticeCoverShown(three) || !a.widgetsWait(a.widgetInputs()) {
		t.Fatal("covers show while it is unknown which the smart shelf blurs")
	}
	a.shelfDefs.list = slices.Clone(a.shelfDefs.list)
	a.rememberShelves()
	if got := a.cfg.ShelfMemory.Blur; !slices.Equal(got, []string{onWeekly.String(), onSmart.String()}) {
		t.Fatalf("a failed read forgot shelves: %q", got)
	}
	a.markSmartShelvesUnsupported(a.smartShelves)
	if a.nsfwCoverState(three) != nsfwCoverClear {
		t.Fatal("waits for a shelf the server no longer has")
	}
}

// Each kind of shelf keeps its works in another place, which can be late or fail on its own.
func TestCoversWaitForEveryKindOfShelf(t *testing.T) {
	off := map[string]bool{backend.ShelfPolicyHideFromHome: false, backend.ShelfPolicyBlurCovers: false}
	for _, tc := range []struct {
		name     string
		category int
		option   string
		lose     func(a *app)
	}{
		{"favorites", testFavoriteShelf, backend.ShelfPolicyBlurCovers, func(a *app) { a.marks.loads[marks.Favorite] = &markLoad{busy: true} }},
		{"later, failed", testLaterShelf, backend.ShelfPolicyBlurCovers, func(a *app) {
			a.marks.loads[marks.Later] = &markLoad{err: func(locales.Messages) string { return "" }}
		}},
		{"category", testWeeklyShelf, backend.ShelfPolicyBlurCovers, func(a *app) { a.libraryLoaded = false }},
		{"hidden favorites", testFavoriteShelf, backend.ShelfPolicyHideFromHome, func(a *app) { a.marks.loads[marks.Favorite] = &markLoad{busy: true} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := displayFixture(t, off)
			f.setPolicy(tc.category, map[string]bool{tc.option: true})
			m := f.a.mangaByID(3)
			if f.a.nsfwBlurred(m) || !f.a.noticeCoverShown(m) || f.a.widgetsWait(f.a.widgetInputs()) {
				t.Fatal("waits although everything was read")
			}
			tc.lose(f.a)
			blurs := tc.option == backend.ShelfPolicyBlurCovers
			if f.a.nsfwBlurred(m) != blurs || f.a.noticeCoverShown(m) || !f.a.widgetsWait(f.a.widgetInputs()) {
				t.Fatalf("blurred %v, notice cover %v", f.a.nsfwBlurred(m), f.a.noticeCoverShown(m))
			}
			f.a.nsfwRevealed = true
			if f.a.nsfwBlurred(m) {
				t.Fatal("Shift+H does not reveal it")
			}
		})
	}
}

// Works that a changed or new shelf covers are not known until it is read again.
func TestSmartShelfChangeHoldsCovers(t *testing.T) {
	f, s := displayFixture(t, map[string]bool{backend.ShelfPolicyHideFromHome: false, backend.ShelfPolicyBlurCovers: false})
	a := f.a
	works := s.loadFn
	fail := func(context.Context, int) ([]backend.SmartShelfResult, error) { return nil, backend.ErrServerBusy }
	reload := func() {
		s.loadFn = works
		a.loadSmartShelves()
		f.idle()
	}
	three := a.mangaByID(3)
	blurs := map[string]bool{backend.ShelfPolicyBlurCovers: true}
	i := slices.IndexFunc(a.smartShelves.raw, func(r backend.SmartShelfResult) bool { return r.ID == onSmart.id })
	stored := shelves.CloneShelf(a.smartShelves.raw[i].SmartShelf)
	stored.Policy = blurs
	a.applyUpdatedSmartShelves(a.smartShelves, []backend.SmartShelf{stored})
	if a.nsfwCoverState(three) != nsfwCoverClear {
		t.Fatal("a new option alone blurs every cover")
	}
	stored.Rules = append(slices.Clone(stored.Rules), backend.SmartShelfRule{Field: shelves.FieldStarted, Op: shelves.OpIs})
	a.applyUpdatedSmartShelves(a.smartShelves, []backend.SmartShelf{stored})
	s.loadFn = fail
	a.loadSmartShelves()
	f.idle()
	if a.nsfwCoverState(three) != nsfwCoverPending || !a.widgetsWait(a.widgetInputs()) {
		t.Fatal("goes by the works that met the old conditions")
	}
	reload()
	if a.nsfwCoverState(three) != nsfwCoverClear || a.widgetsWait(a.widgetInputs()) {
		t.Fatal("still waits after the shelves were read")
	}
	s.createFn = func(_ context.Context, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
		return backend.SmartShelf{ID: 99, Revision: 1, SmartShelfDefinition: def}, nil
	}
	s.loadFn = fail
	def := shelves.CloneDefinition(stored.SmartShelfDefinition)
	def.Name = "新的"
	if err := a.createSmartShelf(def, nil); err != nil {
		t.Fatal(err)
	}
	f.idle()
	if a.nsfwCoverState(three) != nsfwCoverPending {
		t.Fatal("shows covers while the works of a new shelf are unknown")
	}
	reload()
	// A change elsewhere holds back only what leaves the app.
	a.smartShelves.raw[0].Policy = blurs
	a.smartShelves.rebuildViews()
	s.loadFn = fail
	a.smartShelvesChanged()
	f.idle()
	if a.nsfwCoverState(three) != nsfwCoverClear || !a.widgetsWait(a.widgetInputs()) {
		t.Fatal("wrong covers wait after a change elsewhere")
	}
}

func TestNSFWSettingsWhileShelfUnread(t *testing.T) {
	w := manageShelves(t)
	show := func() {
		w.a.settingsTab, w.a.settingsPage = "look", ""
		touch()
		w.settle()
	}
	w.a.cfg.ShelfMemory.Show = true
	w.a.smartShelves = &smartShelvesState{state: smartShelvesFailed, err: backend.ErrServerBusy, supportKnown: true, supported: true}
	show()
	if w.tt.HasText(zh.LibraryHideNSFW()) || !w.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("offers switches that do nothing: %q", w.tt.Texts())
	}
	scrollInto(w.harness, zh.CommonRetry())
	w.click(zh.CommonRetry())
	w.managed("read again")
	if !w.tt.HasText(zh.SettingsNSFWShelf()) {
		t.Fatalf("retry did not bring the shelf back: %q", w.tt.Texts())
	}
	// Without an NSFW shelf the switches of this computer work.
	w.a.smartShelves = &smartShelvesState{state: smartShelvesEmpty, supportKnown: true, supported: true}
	touch()
	w.settle()
	w.click(zh.LibraryHideNSFW())
	if w.a.nsfwHides() {
		t.Fatal("the switch did nothing")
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
