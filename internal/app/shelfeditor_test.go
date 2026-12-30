package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func (w *workShelf) edited(what string) {
	w.t.Helper()
	w.until(what, func() bool { return w.a.shelfEditor == nil && !w.a.shelfManageBusy() && w.a.inflight.Load() == 0 })
	w.settle()
}

func (w *workShelf) smartRules(name string) []backend.SmartShelfRule {
	w.t.Helper()
	stored, ok := w.a.storedSmartShelf(w.shelf(name).key.id)
	if !ok {
		w.t.Fatalf("no smart shelf %q", name)
	}
	return stored.Rules
}

func TestShelfEditorCreatesAndEdits(t *testing.T) {
	w := manageShelves(t)
	w.a.mangas[0].writer = "青木"
	discarded := int64(w.shelf("弃置").categories[0])
	act(w.a.openNewSmartShelf)()
	w.settle()
	if !w.a.shelfEditorOff() {
		t.Fatal("an empty shelf can be saved")
	}
	w.click(zh.ShelfRuleStarter("stash"))
	w.settle()
	e := w.a.shelfEditor
	if e.draft.name != zh.ShelfRuleStarter("stash") || e.draft.icon != "gift" || len(e.rules) != 3 {
		t.Fatalf("starter gave %+v with %d rules", e.draft, len(e.rules))
	}
	w.click(zh.SettingsPickerAria(zh.ShelfRulePart("match"), zh.ShelfRuleMatch(shelves.MatchAll)))
	w.settle()
	w.click(zh.ShelfRuleMatch(shelves.MatchAny))
	w.settle()
	w.click(zh.ShelfRuleAdd())
	w.settle()
	w.click(zh.ShelfRuleField(shelves.FieldAuthor))
	w.settle()
	if !w.a.shelfEditorOff() || !w.tt.HasText(zh.ShelfRulesUnfinished()) {
		t.Fatalf("an unfinished condition can be saved: %q", w.tt.Texts())
	}
	w.click("青木") // Its value menu opened by itself.
	w.settle()
	w.click(zh.SettingsCategoryCreate())
	if !e.busy {
		t.Fatal("the button did not save")
	}
	w.edited("created")
	want := []backend.SmartShelfRule{
		{Field: shelves.FieldStarted, Op: shelves.OpIs},
		{Field: shelves.FieldCategory, Op: shelves.OpIsNot, Number: discarded},
		{Field: shelves.FieldUnread, Op: shelves.OpGte, Number: 5},
		{Field: shelves.FieldAuthor, Op: shelves.OpIs, Text: "青木"},
	}
	name := zh.ShelfRuleStarter("stash")
	if got := w.smartRules(name); !slices.Equal(got, want) {
		t.Fatalf("stored rules %+v", got)
	}

	w.click(zh.ShelfEdit(name))
	w.settle()
	e = w.a.shelfEditor
	if e == nil || e.match != shelves.MatchAny || e.dirty() {
		t.Fatalf("reopened as %+v", e)
	}
	w.click(zh.ShelfRuleRemove(w.a.shelfRuleText(zh, *e.rules[0])))
	w.settle()
	w.click(zh.SettingsActionUndo())
	w.settle()
	if len(e.rules) != 4 || e.dirty() {
		t.Fatalf("undo left %d rules", len(e.rules))
	}
	w.click(zh.SettingsPickerAria(zh.ShelfRulePart("value"), "弃置"))
	w.settle()
	w.click(zh.LibraryFavorite())
	w.settle()
	w.click(zh.ShelfRuleNumber(zh.ShelfRuleField(shelves.FieldUnread)))
	w.tt.Key(0, ui.KeyUp)
	w.settle()
	w.click(zh.SettingsActionSave())
	w.edited("saved")
	want[1] = backend.SmartShelfRule{Field: shelves.FieldFavorite, Op: shelves.OpIsNot}
	want[2].Number = 6
	if got := w.smartRules(name); !slices.Equal(got, want) {
		t.Fatalf("stored rules %+v", got)
	}
	if n := w.failures(); n != 0 {
		t.Fatalf("%d failures: %q", n, w.tt.Texts())
	}
}

func TestShelfEditorAsksBeforeDropping(t *testing.T) {
	w := manageShelves(t)
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	w.tt.Key(0, ui.KeyEscape)
	w.edited("closed without changes")

	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	w.click(zh.ShelfOptions())
	w.settle()
	w.click(zh.ShelfOptionPin())
	w.settle()
	for _, asks := range []bool{true, false, true} { // Escape also answers no.
		w.tt.Key(0, ui.KeyEscape)
		w.settle()
		if e := w.a.shelfEditor; e == nil || !e.open || e.ask != asks || w.tt.HasText(zh.ShelfEditDiscard("edit")) != asks {
			t.Fatalf("asks = %v, want %v: %+v", !asks, asks, e)
		}
	}
	w.click(zh.ShelfEditDrop())
	w.edited("dropped")
	if w.shelf("快追平").policy[backend.ShelfPolicyPinFirst] {
		t.Fatal("dropped changes were saved")
	}
}

func TestShelfEditorBackNavigation(t *testing.T) {
	w := manageShelves(t)

	// Clean editor closes on KeyBack without leaving pageShelves.
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	w.tt.Key(0, ui.KeyBack)
	w.edited("closed on KeyBack without changes")
	if w.a.settingsPage != pageShelves {
		t.Fatalf("KeyBack left shelves page: %q", w.a.settingsPage)
	}

	// Dirty editor asks before dropping on KeyBack, Alt+Left/Cmd+[, and settingsBackStep.
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	w.click(zh.ShelfOptions())
	w.settle()
	w.click(zh.ShelfOptionPin())
	w.settle()

	triggers := []struct {
		name string
		run  func()
	}{
		{"KeyBack", func() { w.tt.Key(0, ui.KeyBack) }},
		{"BackShortcut", func() { w.tt.Key(backMods, backKey) }},
		{"settingsBackStep", act(w.a.settingsBackStep)},
	}
	for _, tr := range triggers {
		for _, wantAsk := range []bool{true, false} {
			tr.run()
			w.settle()
			e := w.a.shelfEditor
			if e == nil || !e.open || e.ask != wantAsk || w.a.settingsPage != pageShelves {
				t.Fatalf("%s (wantAsk=%v): editor=%+v settingsPage=%q", tr.name, wantAsk, e, w.a.settingsPage)
			}
		}
	}

	// Drop changes, confirm we stay on pageShelves, then settingsBackStep exits pageShelves.
	w.tt.Key(0, ui.KeyBack)
	w.settle()
	w.click(zh.ShelfEditDrop())
	w.edited("dropped after back")
	if w.a.settingsPage != pageShelves {
		t.Fatalf("dropping editor left shelves page: %q", w.a.settingsPage)
	}
	act(w.a.settingsBackStep)()
	w.settle()
	if w.a.settingsPage != "" {
		t.Fatalf("settingsBackStep did not exit shelves page after editor closed: %q", w.a.settingsPage)
	}
}

// smartServer stores smart shelves; writes wait for the test.
func smartFixture(t *testing.T) (*shelfFixture, func(func(*backend.SmartShelf)), func() []backend.SmartShelf) {
	t.Helper()
	f, s := manageFixture(t)
	first, _ := s.loadFn(t.Context(), 0)
	stored := []backend.SmartShelf{first[0].SmartShelf}
	s.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		var out []backend.SmartShelfResult
		for _, d := range stored {
			out = append(out, backend.SmartShelfResult{SmartShelf: shelves.CloneShelf(d)})
		}
		return out, nil
	}
	s.createFn = func(ctx context.Context, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
		d := backend.SmartShelf{ID: 90, Revision: 1, SmartShelfDefinition: def}
		return d, s.write(ctx, "create "+def.Name, func() error {
			d.ID += int64(len(stored))
			stored = append(stored, d)
			return nil
		})
	}
	s.updateFn = func(ctx context.Context, id, revision int64, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
		var out backend.SmartShelf
		err := s.write(ctx, "save "+def.Name, func() error {
			if stored[0].Revision != revision {
				return backend.ErrShelfConflict
			}
			stored[0].Revision, stored[0].SmartShelfDefinition = revision+1, def
			out = shelves.CloneShelf(stored[0])
			return nil
		})
		return out, err
	}
	elsewhere := func(change func(*backend.SmartShelf)) {
		s.mu.Lock()
		defer s.mu.Unlock()
		stored[0] = shelves.CloneShelf(stored[0])
		stored[0].Revision++
		change(&stored[0])
	}
	return f, elsewhere, func() []backend.SmartShelf {
		s.mu.Lock()
		defer s.mu.Unlock()
		return slices.Clone(stored)
	}
}

func (f *shelfFixture) editorProblem() string {
	if e := f.a.shelfEditor; e != nil && e.problem != nil {
		return e.problem(zh)
	}
	return ""
}

// reread lets the open dialog see a finished read, as its watch does.
func (f *shelfFixture) reread() {
	f.idle()
	f.a.syncShelfEditor()
}

// A new shelf whose answer was lost must not be made twice.
func TestShelfEditorLostCreate(t *testing.T) {
	f, _, stored := smartFixture(t)
	f.a.openNewSmartShelf()
	f.a.startShelf(f.a.shelfEditor, f.a.shelfStarters()[2])
	f.a.saveShelfEditor()
	if f.a.closeShelfEditor() || !f.a.shelfEditorOff() {
		t.Fatal("the dialog can close or save again while saving")
	}
	req := f.next("create " + f.a.shelfEditor.draft.name)
	req.lost = true
	req.answer <- backend.ErrServerBusy
	f.reread()
	if len(stored()) != 2 || f.a.shelfEditor.open {
		t.Fatalf("stored %d shelves, editor open %v", len(stored()), f.a.shelfEditor.open)
	}
}

// Changes made before the read are then saved to the shelf that was made.
func TestShelfEditorLostCreateThenEdited(t *testing.T) {
	f, _, stored := smartFixture(t)
	f.a.openNewSmartShelf()
	e := f.a.shelfEditor
	f.a.startShelf(e, f.a.shelfStarters()[2])
	f.a.saveShelfEditor()
	req := f.next("create " + e.draft.name)
	req.lost = true
	f.s.smartShelfFakeConn.mu.Lock()
	load := f.s.loadFn
	f.s.loadFn = func(context.Context, int) ([]backend.SmartShelfResult, error) { return nil, backend.ErrServerBusy }
	f.s.smartShelfFakeConn.mu.Unlock()
	req.answer <- backend.ErrServerBusy
	f.reread()
	if !e.open || !e.unsure || f.editorProblem() == "" {
		t.Fatalf("without a read: open %v, unsure %v, problem %q", e.open, e.unsure, f.editorProblem())
	}
	e.draft.name = "刚更新"
	f.s.smartShelfFakeConn.mu.Lock()
	f.s.loadFn = load
	f.s.smartShelfFakeConn.mu.Unlock()
	f.a.saveShelfEditor() // Reads again before anything else is sent.
	f.reread()
	if !e.open || e.id == 0 || e.draft.name != "刚更新" || len(stored()) != 2 {
		t.Fatalf("after the read: open %v, editing %d as %q, %d stored", e.open, e.id, e.draft.name, len(stored()))
	}
}

func TestShelfEditorFailedCreateKeepsDraft(t *testing.T) {
	f, _, stored := smartFixture(t)
	f.a.openNewSmartShelf()
	e := f.a.shelfEditor
	f.a.startShelf(e, f.a.shelfStarters()[1])
	f.a.saveShelfEditor()
	f.next("create " + e.draft.name).answer <- backend.ErrServerBusy
	f.reread()
	if !e.open || len(e.rules) != 2 || f.editorProblem() == "" || len(stored()) != 1 {
		t.Fatalf("after the failure: open %v, problem %q, %d stored", e.open, f.editorProblem(), len(stored()))
	}
	f.a.saveShelfEditor()
	f.next("create " + e.draft.name).answer <- nil
	f.idle()
	if e.open || len(stored()) != 2 {
		t.Fatalf("not saved the second time: %q", f.editorProblem())
	}
}

// A change elsewhere to something else is kept; one to the same conditions is
// reported before it can be replaced.
func TestShelfEditorConflicts(t *testing.T) {
	f, elsewhere, stored := smartFixture(t)
	open := func() *shelfEditor {
		b, _ := f.a.bookshelf(onSmart)
		f.a.editSmartShelf(b)
		e := f.a.shelfEditor
		e.addRule(defaultShelfRule(shelves.FieldUnread))
		return e
	}
	e := open()
	elsewhere(func(d *backend.SmartShelf) { d.Name = "快看完了" })
	f.a.saveShelfEditor()
	f.next("save 快追平").answer <- nil
	f.reread()
	if !e.open || e.draft.name != "快看完了" || len(e.rules) != 2 {
		t.Fatalf("draft after the conflict: %+v, %d rules", e.draft, len(e.rules))
	}
	f.a.saveShelfEditor()
	f.next("save 快看完了").answer <- nil
	f.idle()
	if d := stored()[0]; e.open || d.Name != "快看完了" || len(d.Rules) != 2 {
		t.Fatalf("stored %+v", d)
	}

	e = open()
	elsewhere(func(d *backend.SmartShelf) { d.Rules = d.Rules[:1] })
	f.a.loadSmartShelves()
	f.idle()
	f.a.saveShelfEditor() // Finds out about the other change instead of writing.
	if want := zh.ShelfSaveFailed("快看完了", zh.ShelfErrorChanged()); f.editorProblem() != want || len(stored()[0].Rules) != 1 {
		t.Fatalf("problem %q, stored %+v", f.editorProblem(), stored()[0].Rules)
	}
	f.a.saveShelfEditor()
	f.next("save 快看完了").answer <- nil
	f.idle()
	if e.open || len(stored()[0].Rules) != 3 {
		t.Fatalf("stored %+v, problem %q", stored()[0].Rules, f.editorProblem())
	}
}

func TestShelfEditorLostUpdate(t *testing.T) {
	f, _, stored := smartFixture(t)
	b, _ := f.a.bookshelf(onSmart)
	f.a.editSmartShelf(b)
	e := f.a.shelfEditor
	e.match = shelves.MatchAny
	f.a.saveShelfEditor()
	req := f.next("save 快追平")
	req.lost = true
	req.answer <- errors.New("connection reset")
	f.reread()
	if e.open || stored()[0].Match != shelves.MatchAny {
		t.Fatalf("open %v, stored %+v, problem %q", e.open, stored()[0], f.editorProblem())
	}
}

// Conditions from a newer server are shown as such and saved back untouched.
func TestShelfEditorKeepsUnknownRules(t *testing.T) {
	f, elsewhere, stored := smartFixture(t)
	odd := backend.SmartShelfRule{Field: "mood", Op: "resembles", Number: 3, Text: "calm"}
	elsewhere(func(d *backend.SmartShelf) {
		d.Rules = append(d.Rules, odd)
		d.Policy = map[string]bool{"futureOption": true}
	})
	f.a.loadSmartShelves()
	f.idle()
	b, _ := f.a.bookshelf(onSmart)
	f.a.editSmartShelf(b)
	e := f.a.shelfEditor
	if got := f.a.shelfRuleText(zh, *e.rules[1]); got != zh.ShelfRuleUnknown() {
		t.Fatalf("worded as %q", got)
	}
	e.draft.quick = true
	f.a.saveShelfEditor()
	f.next("save 快追平").answer <- nil
	f.idle()
	if d := stored()[0]; e.open || !slices.Contains(d.Rules, odd) || !d.Policy["futureOption"] || !d.Policy[backend.ShelfPolicyQuickButton] {
		t.Fatalf("stored %+v", d)
	}
}

func TestShelfRuleNumbers(t *testing.T) {
	for num, want := range map[string]bool{"0": true, " 12 ": true, "1000000": true, "": false, "-1": false, "1000001": false, "五": false, "1.5": false} {
		if _, ok := (shelfRuleRow{rule: defaultShelfRule(shelves.FieldUnread), num: num}).value(); ok != want {
			t.Errorf("%q complete = %v, want %v", num, ok, want)
		}
	}
}

func TestShelfEditorTypingClearsStaleState(t *testing.T) {
	w := manageShelves(t)
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	e := w.a.shelfEditor
	if e == nil {
		t.Fatal("shelf editor did not open")
	}

	// Make the draft dirty so Escape enters discard confirmation.
	w.click(zh.ShelfOptions())
	w.settle()
	w.click(zh.ShelfOptionPin())
	w.settle()

	staleErr := func(m locales.Messages) string {
		return m.ShelfSaveFailed(e.base.name, m.ShelfErrorBusy())
	}
	enterStaleAndAsk := func() {
		t.Helper()
		act(func() { e.problem = staleErr })()
		w.settle()
		w.tt.Key(0, ui.KeyEscape)
		w.settle()
		if e.problem == nil || !e.ask || w.tt.HasText(zh.SettingsActionSave()) || !w.tt.HasText(zh.ShelfEditDiscard("edit")) {
			t.Fatalf("expected stale problem + discard prompt with hidden save: problem=%v ask=%v texts=%q", e.problem != nil, e.ask, w.tt.Texts())
		}
	}

	// 1. Typing in the shelf name input clears stale error and discard confirmation and restores Save.
	enterStaleAndAsk()
	w.click(zh.ShelfName())
	w.tt.Type("A")
	w.settle()
	if e.draft.name != "快追平A" {
		t.Fatalf("name = %q, want %q", e.draft.name, "快追平A")
	}
	if e.problem != nil || e.ask || !w.tt.HasText(zh.SettingsActionSave()) || w.tt.HasText(zh.ShelfEditDiscard("edit")) || w.a.shelfEditorOff() {
		t.Fatalf("typing name left stale state: problem=%v ask=%v off=%v texts=%q", e.problem != nil, e.ask, w.a.shelfEditorOff(), w.tt.Texts())
	}

	// 2. Typing in the rule number input clears stale error and discard confirmation and restores Save.
	enterStaleAndAsk()
	numLabel := zh.ShelfRuleNumber(zh.ShelfRuleField(shelves.FieldUnread))
	w.click(numLabel)
	w.tt.Type("0")
	w.settle()
	if e.rules[0].num != "50" {
		t.Fatalf("rule number = %q, want %q", e.rules[0].num, "50")
	}
	if e.problem != nil || e.ask || !w.tt.HasText(zh.SettingsActionSave()) || w.tt.HasText(zh.ShelfEditDiscard("edit")) || w.a.shelfEditorOff() {
		t.Fatalf("typing rule number left stale state: problem=%v ask=%v off=%v texts=%q", e.problem != nil, e.ask, w.a.shelfEditorOff(), w.tt.Texts())
	}

	// 3. Clearing the rule number input clears stale error and discard confirmation, restores Save visibility,
	// but keeps Save disabled because the rule is now incomplete.
	enterStaleAndAsk()
	w.click(numLabel)
	w.tt.Key(0, ui.KeyBackspace)
	w.tt.Key(0, ui.KeyBackspace)
	w.settle()
	if e.rules[0].num != "" {
		t.Fatalf("rule number = %q, want empty", e.rules[0].num)
	}
	if e.problem != nil || e.ask || !w.tt.HasText(zh.SettingsActionSave()) || !w.tt.HasText(zh.ShelfRulesUnfinished()) || !w.a.shelfEditorOff() {
		t.Fatalf("clearing rule number gave wrong state: problem=%v ask=%v off=%v texts=%q", e.problem != nil, e.ask, w.a.shelfEditorOff(), w.tt.Texts())
	}

	// 4. Typing a valid number re-enables Save and persists the edits.
	w.tt.Type("7")
	w.settle()
	if w.a.shelfEditorOff() {
		t.Fatalf("expected Save enabled after entering valid number: num=%q", e.rules[0].num)
	}
	w.click(zh.SettingsActionSave())
	w.edited("saved after typing")
	if got := w.smartRules("快追平A"); len(got) != 1 || got[0].Number != 7 {
		t.Fatalf("stored rules = %+v, want unread <= 7", got)
	}
}

// The options stay folded until asked for, and say which are on while they are.
func TestShelfEditorFoldsOptions(t *testing.T) {
	w := manageShelves(t)
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	if w.tt.HasText(zh.ShelfOptionPin()) || !w.tt.HasText(zh.ShelfOptionsNone()) {
		t.Fatalf("folded options: %q", w.tt.Texts())
	}
	w.click(zh.ShelfOptions())
	w.settle()
	w.click(zh.ShelfOptionPin())
	w.click(zh.ShelfOptionBlur())
	w.click(zh.ShelfOptions())
	w.settle()
	names := zh.ShelfOptionPin() + zh.BrowseListSeparator() + zh.ShelfOptionBlur()
	if w.tt.HasText(zh.ShelfOptionsNone()) || !w.tt.HasText(names) {
		t.Fatalf("folded options miss %q: %q", names, w.tt.Texts())
	}
	if _, ok := w.tt.AccessNamed(zh.ShelfOptionRemind()); ok {
		t.Fatal("folded options still take input")
	}
}

func TestShelfEditorDropConfirmGuardsRepeatClick(t *testing.T) {
	w := manageShelves(t)

	// 1. Pointer click on shelf-editor-drop within repeatClickTime is ignored; after repeatClickTime it closes.
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	w.click(zh.ShelfOptions())
	w.settle()
	w.click(zh.ShelfOptionPin())
	w.settle()
	w.click(zh.CommonCancel())
	w.tt.Frame()
	if e := w.a.shelfEditor; e == nil || !e.open || !e.ask {
		t.Fatalf("expected discard confirmation prompt: %+v", e)
	}
	w.tt.Advance(100 * time.Millisecond)
	w.click(zh.ShelfEditDrop())
	w.tt.Frame()
	if e := w.a.shelfEditor; e == nil || !e.open {
		t.Fatalf("rapid repeat pointer click closed shelf editor: %+v", e)
	}
	w.tt.Advance(repeatClickTime)
	w.click(zh.ShelfEditDrop())
	w.edited("dropped after repeatClickTime")

	// 2. Keyboard activation confirms immediately without waiting repeatClickTime.
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	w.click(zh.ShelfOptions())
	w.settle()
	w.click(zh.ShelfOptionPin())
	w.settle()
	w.click(zh.CommonCancel())
	w.tt.Frame()
	w.tt.Advance(50 * time.Millisecond)
	// shelf-editor-keep is auto-focused; Tab moves to shelf-editor-drop.
	w.tt.Key(0, ui.KeyTab)
	if !w.tt.Focused(zh.ShelfEditDrop()) {
		t.Fatal("Tab did not focus shelf-editor-drop")
	}
	w.tt.Key(0, ui.KeyEnter)
	w.edited("dropped via keyboard")
}
