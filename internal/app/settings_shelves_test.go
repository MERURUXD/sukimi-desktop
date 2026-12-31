package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func manageShelves(t *testing.T) *workShelf {
	t.Helper()
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	admin, icon := w.s.Admin(), "flame"
	for _, name := range []string{"周更", "短篇"} {
		if _, err := admin.CreateCategoryWithIcon(t.Context(), name, "coffee"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := admin.CreateShelf(t.Context(), api.SaveShelf{Name: "快追平", Icon: &icon, Match: "all", Position: 5, Rules: []api.ShelfRule{{Field: "unread", Op: "lte", Number: 5}}}); err != nil {
		t.Fatal(err)
	}
	act(w.a.loadLibrary)()
	w.until("shelves", func() bool { return !w.a.busy && len(w.a.bookshelves()) == 7 })
	w.tt.Resize(1100, 1400)
	act(w.a.openShelfSettings)()
	w.managed("the page")
	return w
}

func (w *workShelf) managed(what string) {
	w.t.Helper()
	w.until(what, func() bool { return !w.a.shelfManageBusy() && w.a.inflight.Load() == 0 })
	w.settle()
}

func (w *workShelf) rowNames(smart bool) []string {
	var out []string
	for _, b := range w.a.shelfGroup(smart) {
		out = append(out, b.label(zh))
	}
	return out
}

func TestShelfPageEditsAnyShelf(t *testing.T) {
	w := manageShelves(t)
	w.a.cfg.FavoriteFirst = "off" // From before shelves.
	if w.a.settingsPage != pageShelves || w.tt.HasText(zh.SettingsCategories()) {
		t.Fatalf("not on the shelf page: %q", w.tt.Texts())
	}

	fav := zh.LibraryFavorite()
	w.click(zh.ShelfEdit(fav))
	w.settle()
	if d := w.a.shelfManage.draft; d.pin || !d.quick {
		t.Fatalf("options of the favorites: %+v", d)
	}
	w.tt.Type("收藏")
	w.click(zh.ShelfIconName("gem"))
	w.click(zh.ShelfOptionPin())
	w.click(zh.ShelfOptionQuick())
	w.click(zh.SettingsActionSave())
	w.managed("the favorites saved")
	b, _ := w.a.bookshelf(shelfKey{kind: shelfFavorite})
	if b.icon != "gem" || !b.policy[backend.ShelfPolicyPinFirst] || b.policy[backend.ShelfPolicyQuickButton] || w.a.cfg.FavoriteFirst != "" {
		t.Fatalf("saved favorites %+v, preference %q, problem %v", b, w.a.cfg.FavoriteFirst, w.tt.Texts())
	}
	if b.name == fav || w.a.shelfManage.mode != shelfRowPlain {
		t.Fatalf("name %q, row %v", b.name, w.a.shelfManage.mode)
	}

	w.click(zh.ShelfEdit("周更"))
	w.settle()
	w.click(zh.ShelfOptionCheck())
	w.tt.Key(0, ui.KeyEnter) // On the checkbox: changes nothing else.
	w.a.shelfManage.draft.check = false
	w.click(zh.SettingsActionSave())
	w.managed("the category saved")
	if c, _ := w.a.shelfDef(w.shelf("周更")); c.IncludeInUpdate != backend.InclusionExclude || c.Name != "周更" || c.Icon != "coffee" {
		t.Fatalf("saved category %+v", c)
	}

	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	w.click(zh.ShelfOptions())
	w.settle()
	w.click(zh.ShelfOptionPin())
	w.click(zh.SettingsActionSave())
	w.managed("the smart shelf saved")
	if b := w.shelf("快追平"); !b.policy[backend.ShelfPolicyPinFirst] || b.icon != "flame" {
		t.Fatalf("saved smart shelf %+v", b)
	}
	if n := w.failures(); n != 0 {
		t.Fatalf("%d failures: %q", n, w.tt.Texts())
	}
}

func TestShelfPageOrdersCreatesAndDeletes(t *testing.T) {
	w := manageShelves(t)
	before := w.rowNames(false)
	w.click(zh.SettingsMoveCategoryUp("短篇"))
	w.managed("moved")
	w.click(zh.SettingsMoveCategoryUp("短篇"))
	w.managed("moved past a preset")
	want := []string{before[0], before[1], "短篇", before[2], "周更"}
	wantList(t, "manual shelves", w.rowNames(false), want)
	smart := w.rowNames(true)
	w.click(zh.SettingsMoveCategoryUp("快追平"))
	w.managed("smart shelf moved")
	wantList(t, "smart shelves", w.rowNames(true), []string{smart[1], smart[0]})

	w.typeInto(zh.ShelfNameNew(), "周更")
	w.click(zh.SettingsCategoryCreate())
	w.tt.Frame()
	if !w.tt.HasText(zh.ShelfErrorNameTaken()) || len(w.rowNames(false)) != 5 {
		t.Fatalf("a taken name was accepted: %q", w.tt.Texts())
	}
	w.a.shelfManage.newName = "睡前"
	touch()
	w.tt.Frame()
	w.click(zh.SettingsCategoryCreate())
	w.managed("created")
	wantList(t, "with the new shelf", w.rowNames(false), append(want, "睡前"))
	if w.a.shelfManage.newName != "" || w.a.shelfManage.problem != nil {
		t.Fatalf("draft %q left after creating", w.a.shelfManage.newName)
	}

	// The system shelf stays; every other one can go, presets included.
	nsfw := w.a.shelfGroup(true)[1]
	if _, ok := w.tt.AccessNamed(zh.SettingsDeleteCategory(nsfw.name)); !nsfw.system || ok {
		t.Fatalf("the system shelf %+v can be deleted", nsfw)
	}
	for _, name := range []string{"快追平", zh.LibraryFavorite(), "睡前"} {
		w.click(zh.SettingsDeleteCategory(name))
		w.settle()
		w.click(zh.SettingsActionDelete())
		w.managed(name + " deleted")
	}
	wantList(t, "smart shelves left", w.rowNames(true), []string{nsfw.name})
	if _, ok := w.a.bookshelf(shelfKey{kind: shelfFavorite}); ok {
		t.Fatal("the favorites are still there")
	}
	if len(w.a.mangas) == 0 {
		t.Fatal("works left the library with their shelf")
	}
	w.click(zh.ShelfRestoreAction())
	w.managed("restored")
	if _, ok := w.a.bookshelf(shelfKey{kind: shelfFavorite}); !ok || w.tt.HasText(zh.ShelfRestore()) {
		t.Fatalf("the favorites were not restored: %v", w.rowNames(false))
	}
	if n := w.failures(); n != 0 {
		t.Fatalf("%d failures: %q", n, w.tt.Texts())
	}
}

func TestShelfPageDuplicateNameFollowsDraft(t *testing.T) {
	for _, action := range []string{"create", "rename"} {
		t.Run(action, func(t *testing.T) {
			w := manageShelves(t)
			label := zh.ShelfNameNew()
			if action == "rename" {
				label = zh.ShelfName()
				w.click(zh.ShelfEdit("周更"))
				w.settle()
			}
			replace := func(name string) {
				w.click(label)
				w.tt.Key(ui.Cmd, ui.KeyA)
				w.tt.Type(name)
			}
			check := func(name string, taken bool) {
				t.Helper()
				field, ok := w.tt.AccessNamed(label)
				if !ok || field.Value != name {
					t.Fatalf("field %q = %q, want %q", label, field.Value, name)
				}
				if got := w.tt.HasText(zh.ShelfErrorNameTaken()); got != taken {
					t.Errorf("duplicate warning for %q = %v, want %v", name, got, taken)
				}
			}
			replace("短篇")
			check("短篇", false)
			w.tt.Key(0, ui.KeyEnter)
			w.settle()
			check("短篇", true)
			if action == "rename" {
				w.typeInto(zh.ShelfNameNew(), "新书")
				check("短篇", true)
			}
			replace("　短篇 ")
			check("　短篇 ", true)
			for range "　短篇 " {
				w.tt.Key(0, ui.KeyBackspace)
			}
			check("", false)
			typeKeys(w.tt, "睡前")
			check("睡前", false)
			replace("周更")
			check("周更", action == "create")
			replace("短篇")
			check("短篇", true)
			w.tt.SetLocale("en")
			if !w.tt.HasText(locales.In("en").ShelfErrorNameTaken()) || w.tt.HasText(zh.ShelfErrorNameTaken()) {
				t.Errorf("duplicate warning did not follow the locale: %q", w.tt.Texts())
			}
		})
	}
}

func TestShelfPageNameEditKeepsWriteFailure(t *testing.T) {
	w := manageShelves(t)
	w.down.Store(true)
	w.typeInto(zh.ShelfNameNew(), "睡前")
	w.click(zh.SettingsCategoryCreate())
	w.managed("failed create and reload")
	w.down.Store(false)
	check := func() {
		t.Helper()
		for _, text := range []string{zh.ShelfNewFailed(zh.ErrorNetworkUnavailable()), zh.LibraryCategoriesLoadFailed(zh.ErrorNetworkUnavailable())} {
			if !w.tt.HasText(text) {
				t.Fatalf("missing failure %q: %q", text, w.tt.Texts())
			}
		}
	}
	check()
	w.typeInto(zh.ShelfNameNew(), "读")
	check()
}

// Escape closes the open row first, then the page, and drops the draft.
func TestShelfPageEscape(t *testing.T) {
	w := manageShelves(t)
	for _, open := range []string{zh.ShelfEdit("周更"), zh.SettingsDeleteCategory("周更")} {
		w.click(open)
		w.settle()
		if w.a.shelfManage.mode == shelfRowPlain {
			t.Fatalf("%q opened nothing", open)
		}
		w.a.shelfManage.draft.name = "别的"
		w.tt.Key(0, ui.KeyEscape)
		w.tt.Frame()
		if w.a.shelfManage.mode != shelfRowPlain || w.a.settingsPage != pageShelves {
			t.Fatalf("after Escape: row %v, page %q", w.a.shelfManage.mode, w.a.settingsPage)
		}
		w.settle()
	}
	w.tt.Key(0, ui.KeyEscape) // The first press may only dismiss the focused button's tooltip.
	w.tt.Frame()
	if w.a.settingsPage != "" {
		w.tt.Key(0, ui.KeyEscape)
		w.tt.Frame()
	}
	if w.a.settingsPage != "" || w.a.section != sectionSettings || w.shelf("周更").name != "周更" {
		t.Fatalf("page %q in %q", w.a.settingsPage, w.a.section)
	}
}

// The other rows keep their place in the frame a row opens, and glide when they change places.
func TestShelfPageRowsGlide(t *testing.T) {
	w := manageShelves(t)
	setPrefs(w.tt, ui.Preferences{TextScale: 1})
	below, _ := w.tt.Find("短篇")
	w.click(zh.ShelfEdit("周更"))
	w.tt.Frame()
	first, _ := w.tt.Find("短篇")
	w.tt.Advance(time.Second)
	if last, _ := w.tt.Find("短篇"); last.Y < below.Y+100 || first.Y-below.Y > (last.Y-below.Y)/2 {
		t.Fatalf("the next row went from %v to %v at once, then to %v", below.Y, first.Y, last.Y)
	}
	w.tt.Key(0, ui.KeyEscape)
	w.settle()

	w.click(zh.SettingsMoveCategoryUp("短篇"))
	w.until("moved", func() bool { return w.rowNames(false)[3] == "短篇" })
	between := 0
	for range 30 {
		w.tt.Frame()
		if now, _ := w.tt.Find("短篇"); now.Y < below.Y-1 && now.Y > below.Y-60 {
			between++
		}
	}
	if between < 3 {
		t.Fatalf("the row jumped to its new place: seen on the way in %d frames", between)
	}
}

func (s *shelfServer) ShelfCategoriesSupported(context.Context) (bool, error) { return true, nil }

func (s *shelfServer) CreateShelf(context.Context, string, string) (backend.CategoryDetail, error) {
	return backend.CategoryDetail{}, backend.ErrNotSupported
}

// editDef changes a category as the server would, moving its revision.
func (s *shelfServer) editDef(id int, change func(*backend.CategoryDetail)) error {
	s.defs = slices.Clone(s.defs)
	i := slices.IndexFunc(s.defs, func(d backend.CategoryDetail) bool { return d.ID == id })
	if i < 0 {
		return backend.ErrNotFound
	}
	change(&s.defs[i])
	s.defs[i].Revision++
	return nil
}

func (s *shelfServer) UpdateShelf(ctx context.Context, id int, revision int64, p backend.ShelfPatch) (backend.CategoryDetail, error) {
	return backend.CategoryDetail{}, s.write(ctx, fmt.Sprintf("update %d", id), func() error {
		if i := slices.IndexFunc(s.defs, func(d backend.CategoryDetail) bool { return d.ID == id }); i >= 0 && s.defs[i].Revision != revision {
			return backend.ErrShelfConflict
		}
		return s.editDef(id, func(d *backend.CategoryDetail) {
			if p.Name != nil {
				d.Name = *p.Name
			}
			if p.IncludeInUpdate != nil {
				d.IncludeInUpdate = *p.IncludeInUpdate
			}
			if p.Icon != nil {
				d.Icon = *p.Icon
			}
			if p.Policy != nil {
				d.Policy = maps.Clone(p.Policy)
			}
		})
	})
}

func (s *shelfServer) RestorePresets(ctx context.Context) ([]backend.CategoryDetail, error) {
	return nil, s.write(ctx, "restore", func() error { return nil })
}

func manageFixture(t *testing.T) (*shelfFixture, *shelfServer) {
	t.Helper()
	s := newShelfServer()
	f := newShelfFixture(t, s)
	f.a.section, f.a.settingsTab, f.a.settingsPage = sectionSettings, "library", pageShelves
	f.a.openCategoryManager()
	f.idle()
	if f.a.shelfManageBusy() {
		t.Fatalf("busy: %+v", f.a.categoryManager)
	}
	return f, s
}

func (f *shelfFixture) openEdit(key shelfKey, change func(*shelfDraft)) {
	f.Helper()
	b, ok := f.a.bookshelf(key)
	if !ok {
		f.Fatalf("no shelf %+v", key)
	}
	f.a.editShelf(b)
	change(&f.a.shelfManage.draft)
	f.a.saveShelfEdit()
}

func (f *shelfFixture) problem() string {
	if f.a.shelfManage.problem == nil {
		return ""
	}
	return f.a.shelfManage.problem(zh)
}

// A shelf changed elsewhere since the page read it is not overwritten. The
// draft stays, and saving again applies only what the user changed.
func TestShelfEditConflictKeepsBothChanges(t *testing.T) {
	f, s := manageFixture(t)
	s.mu.Lock()
	_ = s.editDef(testWeeklyShelf, func(d *backend.CategoryDetail) {
		d.Policy = map[string]bool{backend.ShelfPolicyQuickButton: true, "future": true}
	})
	s.mu.Unlock()
	f.openEdit(onWeekly, func(d *shelfDraft) { d.pin = true })
	f.next(fmt.Sprintf("update %d", testWeeklyShelf)).answer <- nil
	f.idle()
	if want := zh.ShelfSaveFailed("周更", zh.ShelfErrorChanged()); f.problem() != want || f.a.shelfManage.mode != shelfRowEdit || !f.a.shelfManage.draft.pin {
		t.Fatalf("problem %q, row %+v", f.problem(), f.a.shelfManage)
	}
	f.a.saveShelfEdit()
	f.next(fmt.Sprintf("update %d", testWeeklyShelf)).answer <- nil
	f.idle()
	b, _ := f.a.bookshelf(onWeekly)
	if !b.policy[backend.ShelfPolicyPinFirst] || !b.policy[backend.ShelfPolicyQuickButton] || !b.policy["future"] || f.a.shelfManage.mode != shelfRowPlain {
		t.Fatalf("after saving again: %+v, problem %q", b, f.problem())
	}
}

// Without an answer the page shows what the server has and says the save is in doubt.
func TestShelfEditLostResponse(t *testing.T) {
	f, _ := manageFixture(t)
	f.openEdit(onWeekly, func(d *shelfDraft) { d.name = "每周" })
	r := f.next(fmt.Sprintf("update %d", testWeeklyShelf))
	r.lost = true
	r.answer <- context.DeadlineExceeded
	f.idle()
	if b, _ := f.a.bookshelf(onWeekly); b.name != "每周" || f.problem() == "" || f.a.shelfManageBusy() {
		t.Fatalf("after the lost answer: %+v, problem %q", b, f.problem())
	}
	f.a.saveShelfEdit() // Already in place, so nothing is sent.
	f.idle()
	if f.a.shelfManage.mode != shelfRowPlain {
		t.Fatalf("the row stayed open: %q", f.problem())
	}
}

// The discarded shelf can be several categories. A failure in the middle keeps it, and trying again finishes.
func TestShelfDeleteWithSeveralCategories(t *testing.T) {
	f, s := manageFixture(t)
	const old = 99
	s.mu.Lock()
	s.defs = append(slices.Clone(s.defs), backend.CategoryDetail{Category: backend.Category{ID: old, Name: "搁置", Meta: map[string]string{marks.ShelfKey: "1"}}, Order: 8, Revision: 1})
	s.mu.Unlock()
	f.a.loadCategoryManager()
	f.idle()
	f.a.shelfManage.show(onDiscarded, shelfRowDelete)
	f.a.deleteShelf()
	f.next(fmt.Sprintf("delete %d", testDiscardedShelf)).answer <- nil
	f.next(fmt.Sprintf("delete %d", old)).answer <- backend.ErrServerBusy
	f.idle()
	if b, ok := f.a.bookshelf(onDiscarded); !ok || f.problem() == "" || f.a.shelfManage.mode != shelfRowDelete {
		t.Fatalf("after the failure: %+v, problem %q", b, f.problem())
	}
	f.a.deleteShelf()
	f.next(fmt.Sprintf("delete %d", old)).answer <- nil
	f.idle()
	if _, ok := f.a.bookshelf(onDiscarded); ok || f.a.shelfManage.mode != shelfRowPlain {
		t.Fatal("the discarded shelf is still there")
	}
}

// An unconfirmed write is an error even when the server reported success.
func TestShelfRestoreUnconfirmed(t *testing.T) {
	f, s := manageFixture(t)
	s.mu.Lock()
	s.defs = slices.DeleteFunc(slices.Clone(s.defs), func(d backend.CategoryDetail) bool { return d.ID == testLaterShelf })
	s.mu.Unlock()
	f.a.loadCategoryManager()
	f.idle()
	wantList(t, "missing presets", f.a.missingPresets(zh), []string{zh.ShelfPresetName(backend.PresetLater)})
	f.a.restorePresetShelves()
	f.next("restore").answer <- nil
	f.idle()
	if want := zh.ShelfRestoreFailed(zh.ShelfErrorUnconfirmed()); f.problem() != want {
		t.Fatalf("problem %q, want %q", f.problem(), want)
	}
}

// A new session starts with a closed page, and the old one's answer changes nothing.
func TestShelfManageResetsWithSession(t *testing.T) {
	f, _ := manageFixture(t)
	f.openEdit(onWeekly, func(d *shelfDraft) { d.name = "每周" })
	r := f.next(fmt.Sprintf("update %d", testWeeklyShelf))
	f.a.resetSession()
	r.answer <- nil
	f.run()
	if s := f.a.shelfManage; s.busy || s.mode != shelfRowPlain || s.problem != nil || s.draft != (shelfDraft{}) {
		t.Fatalf("state left from the old session: %+v", s)
	}
}

// The page may already show what someone else changed while the row was open.
// The user's change to the same option waits for them to save again.
func TestShelfEditConflictAfterRefresh(t *testing.T) {
	f, s := manageFixture(t)
	b, _ := f.a.bookshelf(onWeekly)
	f.a.editShelf(b)
	f.a.shelfManage.draft.icon = "rocket"
	s.mu.Lock()
	_ = s.editDef(testWeeklyShelf, func(d *backend.CategoryDetail) { d.Icon, d.Name = "gem", "每周" })
	s.mu.Unlock()
	f.a.loadCategoryManager()
	f.idle()
	f.a.saveShelfEdit()
	f.idle() // Nothing was sent.
	if d := f.a.shelfManage.draft; f.problem() == "" || d.icon != "rocket" || d.name != "每周" {
		t.Fatalf("problem %q, draft %+v", f.problem(), d)
	}
	f.a.saveShelfEdit()
	f.next(fmt.Sprintf("update %d", testWeeklyShelf)).answer <- nil
	f.idle()
	if b, _ := f.a.bookshelf(onWeekly); b.icon != "rocket" || b.name != "每周" || f.a.shelfManage.mode != shelfRowPlain {
		t.Fatalf("after saving again: %+v", b)
	}
}

// A write that cannot be read back is not reported as saved, and nothing else
// is written until a read succeeds.
func TestShelfEditUnreadResult(t *testing.T) {
	f, s := manageFixture(t)
	f.openEdit(onWeekly, func(d *shelfDraft) { d.name = "每周" })
	r := f.next(fmt.Sprintf("update %d", testWeeklyShelf))
	s.mu.Lock()
	s.failDefs = true
	s.mu.Unlock()
	r.answer <- nil
	f.idle()
	if f.problem() == "" || f.a.shelfManage.mode != shelfRowEdit || f.a.categoryManager.state.err == nil {
		t.Fatalf("problem %q, row %v", f.problem(), f.a.shelfManage.mode)
	}
	f.a.saveShelfEdit()
	f.a.moveShelf(onWeekly, -1)
	f.idle() // Neither was sent.
	s.mu.Lock()
	s.failDefs = false
	s.mu.Unlock()
	f.a.loadCategoryManager()
	f.idle()
	f.a.saveShelfEdit()
	f.idle()
	if b, _ := f.a.bookshelf(onWeekly); b.name != "每周" || f.a.shelfManage.mode != shelfRowPlain {
		t.Fatalf("after reading again: %+v, problem %q", b, f.problem())
	}
}

func TestShelfPageLocksDraftWhileSaving(t *testing.T) {
	w := manageShelves(t)
	w.click(zh.ShelfEdit("周更"))
	w.settle()
	act(func() { w.a.shelfManage.busy = true })()
	w.settle()
	before := w.a.shelfManage.draft
	for _, name := range []string{zh.ShelfOptionPin(), zh.ShelfIconName("gem")} {
		_ = w.tt.Click(name) // Refused while disabled.
		w.tt.Frame()
	}
	w.tt.Type("别的")
	w.tt.Frame()
	if d := w.a.shelfManage.draft; d != before {
		t.Fatalf("the draft changed while saving: %+v", d)
	}
}

func TestShelfPageOffersSmartRetry(t *testing.T) {
	w := manageShelves(t)
	act(func() {
		st := w.a.smartShelves
		st.raw = nil
		st.rebuildViews()
		st.state, st.err = smartShelvesFailed, backend.ErrServerBusy
	})()
	w.settle()
	if !w.tt.HasText(zh.ShelfSmartLoadFailed(shelfManageError(zh, backend.ErrServerBusy))) {
		t.Fatalf("the failure is not shown: %q", w.tt.Texts())
	}
	w.click(zh.CommonRetry())
	w.until("smart shelves back", func() bool { return w.tt.HasText("快追平") })
}

// Renaming and update checks also respect a change the page has not seen, and
// an edit of several options is one request.
func TestShelfEditIsOneCheckedWrite(t *testing.T) {
	f, s := manageFixture(t)
	s.mu.Lock()
	_ = s.editDef(testWeeklyShelf, func(d *backend.CategoryDetail) { d.Name = "周末看" })
	s.mu.Unlock()
	f.openEdit(onWeekly, func(d *shelfDraft) { d.name, d.check = "每周", false })
	f.next(fmt.Sprintf("update %d", testWeeklyShelf)).answer <- nil
	f.idle()
	b, _ := f.a.bookshelf(onWeekly)
	if c, _ := f.a.shelfDef(b); c.Name != "周末看" || c.IncludeInUpdate == backend.InclusionExclude || f.problem() == "" {
		t.Fatalf("overwrote the other change: %+v, problem %q", c, f.problem())
	}
	f.a.saveShelfEdit()
	f.next(fmt.Sprintf("update %d", testWeeklyShelf)).answer <- nil
	f.idle()
	if c, _ := f.a.shelfDef(b); c.Name != "每周" || c.IncludeInUpdate != backend.InclusionExclude || f.a.shelfManage.mode != shelfRowPlain {
		t.Fatalf("after saving again: %+v", c)
	}
}

func TestShelfPageSmartErrorBelongsToSmartSection(t *testing.T) {
	w := manageShelves(t)
	manualHead, ok := w.tt.Find(zh.ShelfManual())
	if !ok {
		t.Fatalf("missing manual heading %q", zh.ShelfManual())
	}
	smartHead, ok := w.tt.Find(zh.ShelfSmart())
	if !ok {
		t.Fatalf("missing smart heading %q", zh.ShelfSmart())
	}
	if smartHead.Y <= manualHead.Y {
		t.Fatalf("unexpected section order: manualY=%v smartY=%v", manualHead.Y, smartHead.Y)
	}

	// Force a revision conflict on the smart shelf so moving it fails on the server.
	act(func() {
		for i := range w.a.smartShelves.raw {
			if w.a.smartShelves.raw[i].Name == "快追平" {
				w.a.smartShelves.raw[i].Revision = 999
			}
		}
		w.a.smartShelves.rebuildViews()
	})()
	w.settle()

	w.click(zh.SettingsMoveCategoryUp("快追平"))
	w.managed("smart move failed")

	smartErr := zh.ShelfMoveFailed("快追平", zh.ShelfErrorChanged())
	probRect, ok := w.tt.Find(smartErr)
	if !ok {
		t.Fatalf("smart move error %q not shown: %q", smartErr, w.tt.Texts())
	}
	smartHead, _ = w.tt.Find(zh.ShelfSmart())
	if probRect.Y <= smartHead.Y {
		t.Fatalf("smart error rendered above smart section: probY=%v smartY=%v manualY=%v", probRect.Y, smartHead.Y, manualHead.Y)
	}

	// Manual shelf errors still render in the manual section above the smart section.
	w.typeInto(zh.ShelfNameNew(), "周更")
	w.click(zh.SettingsCategoryCreate())
	w.settle()
	manualErr := zh.ShelfErrorNameTaken()
	manualProb, ok := w.tt.Find(manualErr)
	if !ok {
		t.Fatalf("manual error %q not shown: %q", manualErr, w.tt.Texts())
	}
	manualHead, _ = w.tt.Find(zh.ShelfManual())
	smartHead, _ = w.tt.Find(zh.ShelfSmart())
	if manualProb.Y <= manualHead.Y || manualProb.Y >= smartHead.Y {
		t.Fatalf("manual error rendered outside manual section: probY=%v manualY=%v smartY=%v", manualProb.Y, manualHead.Y, smartHead.Y)
	}
	if !w.tt.HasText(smartErr) {
		t.Fatal("manual name validation replaced the smart shelf write failure")
	}
}

func TestShelfPageSingleWriteAndGroupErrorIsolation(t *testing.T) {
	w := manageShelves(t)

	// Smart shelf write sets only smartShelfBusy, blocks starting writes in either group,
	// and does not grey out plain-row inline icons (including during background reloads).
	act(func() { w.a.smartShelves.saving = true })()
	w.settle()
	if !w.a.smartShelfBusy() || w.a.manualShelfBusy() || !w.a.shelfManageBusy() || !w.a.shelfManageOff() {
		t.Fatalf("unexpected busy state while smartShelves.saving=true: smart=%v manual=%v manage=%v off=%v",
			w.a.smartShelfBusy(), w.a.manualShelfBusy(), w.a.shelfManageBusy(), w.a.shelfManageOff())
	}
	for _, label := range []string{
		zh.SettingsMoveCategoryUp("快追平"),
		zh.ShelfEdit("快追平"),
		zh.SettingsDeleteCategory("快追平"),
		zh.ShelfEdit("周更"),
	} {
		if node, ok := w.tt.AccessNamed(label); !ok || node.Disabled {
			t.Fatalf("plain row action %q should stay enabled visually while saving: ok=%v disabled=%v", label, ok, node.Disabled)
		}
	}
	// Clicking edit on a manual shelf is blocked by shelfManageOff while smart is writing.
	w.click(zh.ShelfEdit("周更"))
	w.settle()
	if w.a.shelfRowOpen() {
		t.Fatalf("manual edit should be blocked while smart shelf write is in progress")
	}

	// Background loadSmartShelves reload must not grey out smart row buttons.
	act(func() {
		w.a.smartShelves.saving = false
		w.a.smartShelves.state = smartShelvesLoading
	})()
	w.settle()
	for _, label := range []string{
		zh.SettingsMoveCategoryUp("快追平"),
		zh.ShelfEdit("快追平"),
		zh.SettingsDeleteCategory("快追平"),
	} {
		if node, ok := w.tt.AccessNamed(label); !ok || node.Disabled {
			t.Fatalf("smart row action %q should not be disabled during background reload: ok=%v disabled=%v", label, ok, node.Disabled)
		}
	}
	act(func() { w.a.smartShelves.state = smartShelvesReady })()
	w.settle()

	// Manual shelf write sets only manualShelfBusy and blocks starting smart shelf writes.
	act(func() { w.a.shelfManage.busy = true })()
	w.settle()
	if !w.a.manualShelfBusy() || w.a.smartShelfBusy() || !w.a.shelfManageBusy() || !w.a.shelfManageOff() {
		t.Fatalf("unexpected busy state while shelfManage.busy=true: smart=%v manual=%v manage=%v off=%v",
			w.a.smartShelfBusy(), w.a.manualShelfBusy(), w.a.shelfManageBusy(), w.a.shelfManageOff())
	}
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	if w.a.shelfEditor != nil {
		t.Fatalf("smart shelf editor should be blocked while manual shelf write is in progress")
	}
	act(func() { w.a.shelfManage.busy = false })()
	w.settle()

	// Starting a manual write clears only manual errors and preserves an existing smart error.
	smartErr := func(m locales.Messages) string { return m.ShelfMoveFailed("快追平", m.ShelfErrorChanged()) }
	act(func() { w.a.shelfManage.fail(shelfKey{}, true, smartErr) })()
	w.settle()
	if _, ok := w.tt.Find(smartErr(zh)); !ok {
		t.Fatalf("smart error not shown before manual write: %q", w.tt.Texts())
	}
	w.typeInto(zh.ShelfNameNew(), "追更")
	w.click(zh.SettingsCategoryCreate())
	w.managed("manual create finished")
	if _, ok := w.tt.Find(smartErr(zh)); !ok {
		t.Fatalf("manual write cleared smart group's error: %q", w.tt.Texts())
	}

	// Starting a smart write clears the smart error, while preserving a manual error.
	manualErr := func(m locales.Messages) string { return m.ShelfMoveFailed("周更", m.ShelfErrorChanged()) }
	act(func() { w.a.shelfManage.fail(shelfKey{}, false, manualErr) })()
	w.settle()
	if _, ok := w.tt.Find(manualErr(zh)); !ok {
		t.Fatalf("manual error not shown before smart write: %q", w.tt.Texts())
	}
	w.click(zh.SettingsMoveCategoryUp("快追平"))
	w.managed("smart move finished")
	if _, ok := w.tt.Find(manualErr(zh)); !ok {
		t.Fatalf("smart write cleared manual group's error: %q", w.tt.Texts())
	}

	// Starting another smart write clears an existing smart error.
	act(func() { w.a.shelfManage.fail(shelfKey{}, true, smartErr) })()
	w.settle()
	w.click(zh.SettingsMoveCategoryDown("快追平"))
	w.managed("second smart move finished")
	if _, ok := w.tt.Find(smartErr(zh)); ok {
		t.Fatalf("smart write did not clear its own group's error: %q", w.tt.Texts())
	}
}
