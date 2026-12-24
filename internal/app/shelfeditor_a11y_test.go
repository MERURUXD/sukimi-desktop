package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func hasTooltipAccess(tt *ui.Tester) bool {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTooltip {
			return true
		}
	}
	return false
}

func hasTooltipNamed(tt *ui.Tester, name string) bool {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTooltip && info.Name == name {
			return true
		}
	}
	return false
}

func shelfIconLabel(name string) string {
	return zh.ShelfIconName(strings.ReplaceAll(name, "-", ""))
}

func TestShelfIconPickerKeyboardNavigation(t *testing.T) {
	t.Run("smart shelf editor", func(t *testing.T) {
		w := manageShelves(t)
		act(w.a.openNewSmartShelf)()
		w.settle()
		e := w.a.shelfEditor
		selected := e.draft.icon
		selIdx := slices.Index(shelfIconNames, selected)
		if selIdx < 0 {
			t.Fatalf("unexpected default icon %q", selected)
		}

		// Expand icon picker via keyboard and Tab into the radio group.
		w.tt.MoveTo(ui.Point{X: 1, Y: 1})
		w.tt.Frame()
		if err := w.tt.Focus(zh.ShelfIconChange()); err != nil {
			t.Fatalf("focus shelf-icon: %v", err)
		}
		w.tt.Key(0, ui.KeyEnter)
		w.settle()

		// Tab from shelf-icon goes to name input, then into the icon radio group.
		var entered ui.AccessInfo
		found := false
		for range 6 {
			w.tt.Key(0, ui.KeyTab)
			w.tt.Frame()
			if cur, ok := focusedAccess(w.tt); ok && cur.Role == ui.RoleRadio {
				entered = cur
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("Tab did not reach icon radio group")
		}
		if want := shelfIconLabel(selected); entered.Name != want {
			t.Fatalf("Tab entered icon group on %q, want checked icon %q", entered.Name, want)
		}
		if entered.Description != "" || hasTooltipAccess(w.tt) {
			t.Fatalf("focused icon triggered redundant tooltip/description: desc=%q hasTooltip=%v", entered.Description, hasTooltipAccess(w.tt))
		}

		// Even when the pointer hovers the keyboard-focused icon, FocusVisible suppresses its tooltip.
		w.tt.MoveTo(ui.Point{X: entered.Bounds.X + entered.Bounds.W/2, Y: entered.Bounds.Y + entered.Bounds.H/2})
		w.tt.Advance(time.Second)
		w.tt.Frame()
		if hasTooltipAccess(w.tt) {
			t.Fatalf("hovered keyboard-focused icon should keep tooltip hidden")
		}
		w.tt.MoveTo(ui.Point{X: 1, Y: 1})
		w.tt.Frame()

		// Arrow keys, Home, and End navigate inside the radio group without triggering tooltips.
		nextIdx := (selIdx + 1) % len(shelfIconNames)
		w.tt.Key(0, ui.KeyRight)
		w.tt.Frame()
		cur, ok := focusedAccess(w.tt)
		if !ok || cur.Name != shelfIconLabel(shelfIconNames[nextIdx]) {
			t.Fatalf("KeyRight focused %+v (ok=%v), want %q", cur, ok, shelfIconLabel(shelfIconNames[nextIdx]))
		}
		if cur.Description != "" || hasTooltipAccess(w.tt) {
			t.Fatalf("KeyRight icon triggered tooltip/description: desc=%q hasTooltip=%v", cur.Description, hasTooltipAccess(w.tt))
		}

		w.tt.Key(0, ui.KeyLeft)
		w.tt.Frame()
		if cur, ok = focusedAccess(w.tt); !ok || cur.Name != shelfIconLabel(shelfIconNames[selIdx]) {
			t.Fatalf("KeyLeft focused %+v (ok=%v), want %q", cur, ok, shelfIconLabel(shelfIconNames[selIdx]))
		}

		w.tt.Key(0, ui.KeyDown)
		w.tt.Frame()
		if cur, ok = focusedAccess(w.tt); !ok || cur.Role != ui.RoleRadio || cur.Name == shelfIconLabel(shelfIconNames[selIdx]) {
			t.Fatalf("KeyDown did not move focus within icon group: %+v (ok=%v)", cur, ok)
		}

		w.tt.Key(0, ui.KeyUp)
		w.tt.Frame()
		if cur, ok = focusedAccess(w.tt); !ok || cur.Name != shelfIconLabel(shelfIconNames[selIdx]) {
			t.Fatalf("KeyUp focused %+v (ok=%v), want %q", cur, ok, shelfIconLabel(shelfIconNames[selIdx]))
		}

		w.tt.Key(0, ui.KeyEnd)
		w.tt.Frame()
		if cur, ok = focusedAccess(w.tt); !ok || cur.Name != shelfIconLabel(shelfIconNames[len(shelfIconNames)-1]) {
			t.Fatalf("KeyEnd focused %+v (ok=%v), want %q", cur, ok, shelfIconLabel(shelfIconNames[len(shelfIconNames)-1]))
		}

		w.tt.Key(0, ui.KeyHome)
		w.tt.Frame()
		if cur, ok = focusedAccess(w.tt); !ok || cur.Name != shelfIconLabel(shelfIconNames[0]) {
			t.Fatalf("KeyHome focused %+v (ok=%v), want %q", cur, ok, shelfIconLabel(shelfIconNames[0]))
		}

		// A single Tab leaves the entire 28-icon radio group.
		w.tt.Key(0, ui.KeyTab)
		w.tt.Frame()
		if cur, ok = focusedAccess(w.tt); !ok || cur.Role == ui.RoleRadio {
			t.Fatalf("Tab from icon group stayed on radio %+v (ok=%v), want next form control", cur, ok)
		}
	})

	t.Run("settings shelf edit form picked nil", func(t *testing.T) {
		w := manageShelves(t)
		w.click(zh.ShelfEdit("周更"))
		w.settle()

		// Clear selection first to also verify fallback to first icon when none is checked.
		act(func() { w.a.shelfManage.draft.icon = "" })()
		w.settle()

		if err := w.tt.Focus(zh.ShelfName()); err != nil {
			t.Fatalf("focus shelf name: %v", err)
		}
		w.tt.Frame()
		w.tt.Key(0, ui.KeyTab)
		w.tt.Frame()
		cur, ok := focusedAccess(w.tt)
		if !ok || cur.Role != ui.RoleRadio || cur.Name != shelfIconLabel(shelfIconNames[0]) {
			t.Fatalf("Tab with no checked icon focused %+v (ok=%v), want first icon %q", cur, ok, shelfIconLabel(shelfIconNames[0]))
		}

		// Move right and press Enter to select icon; picked == nil must not panic.
		w.tt.Key(0, ui.KeyRight)
		w.tt.Frame()
		w.tt.Key(0, ui.KeyEnter)
		w.settle()
		if got, want := w.a.shelfManage.draft.icon, shelfIconNames[1]; got != want {
			t.Fatalf("settings icon picker selected %q, want %q", got, want)
		}

		// Next Tab leaves the radio group directly.
		w.tt.Key(0, ui.KeyTab)
		w.tt.Frame()
		if cur, ok = focusedAccess(w.tt); !ok || cur.Role == ui.RoleRadio {
			t.Fatalf("Tab in settings form stayed on radio %+v (ok=%v)", cur, ok)
		}
	})
}

func TestShelfEditorIconPickerFocusRestore(t *testing.T) {
	w := manageShelves(t)
	act(w.a.openNewSmartShelf)()
	w.settle()
	e := w.a.shelfEditor

	// 1. Expand icon picker via keyboard, pick an icon with Enter -> panel closes and focus returns to shelf-icon.
	w.tt.MoveTo(ui.Point{X: 1, Y: 1})
	w.tt.Frame()
	if err := w.tt.Focus(zh.ShelfIconChange()); err != nil {
		t.Fatalf("focus shelf-icon: %v", err)
	}
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	if !e.icons {
		t.Fatal("icon picker did not open")
	}
	target := shelfIconNames[0]
	if e.draft.icon == target {
		target = shelfIconNames[1]
	}
	if err := w.tt.Focus(shelfIconLabel(target)); err != nil {
		t.Fatalf("focus icon %q: %v", target, err)
	}
	w.tt.Frame()
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	if e.icons {
		t.Fatal("icon picker stayed open after Enter")
	}
	if e.draft.icon != target {
		t.Fatalf("draft.icon = %q, want %q", e.draft.icon, target)
	}
	cur, ok := focusedAccess(w.tt)
	if !ok || cur.Name != zh.ShelfIconChange() {
		t.Fatalf("focus after picking icon = %+v (ok=%v), want %q", cur, ok, zh.ShelfIconChange())
	}

	// 2. Re-expand icon picker, focus an icon, press Escape -> panel closes, dialog stays open, focus returns to shelf-icon.
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	if !e.icons {
		t.Fatal("icon picker did not reopen")
	}
	if err := w.tt.Focus(shelfIconLabel(target)); err != nil {
		t.Fatalf("focus icon %q: %v", target, err)
	}
	w.tt.Frame()
	w.tt.Key(0, ui.KeyEscape)
	w.settle()
	if e.icons {
		t.Fatal("icon picker stayed open after Escape")
	}
	if w.a.shelfEditor == nil || !e.open || e.ask {
		t.Fatalf("Escape closed or asked to discard dialog instead of collapsing icon picker: open=%v ask=%v", e.open, e.ask)
	}
	cur, ok = focusedAccess(w.tt)
	if !ok || cur.Name != zh.ShelfIconChange() {
		t.Fatalf("focus after Escape from icon picker = %+v (ok=%v), want %q", cur, ok, zh.ShelfIconChange())
	}
}

func TestShelfEditorRuleRemoveAndUndoFocus(t *testing.T) {
	w := manageShelves(t)
	act(w.a.openNewSmartShelf)()
	w.settle()
	w.click(zh.ShelfRuleStarter("stash"))
	w.settle()
	e := w.a.shelfEditor
	if len(e.rules) < 2 {
		t.Fatalf("expected at least 2 starter rules, got %d", len(e.rules))
	}

	// 1. Delete first rule with Enter -> focus lands on shelf-rule-undo.
	firstText := w.a.shelfRuleText(zh, *e.rules[0])
	firstRemoveLabel := zh.ShelfRuleRemove(firstText)
	if err := w.tt.Focus(firstRemoveLabel); err != nil {
		t.Fatalf("focus remove button %q: %v", firstRemoveLabel, err)
	}
	w.tt.Frame()
	w.tt.Key(0, ui.KeyEnter)
	w.settle()

	cur, ok := focusedAccess(w.tt)
	if !ok || cur.Name != zh.SettingsActionUndo() {
		t.Fatalf("focus after removing rule = %+v (ok=%v), want %q", cur, ok, zh.SettingsActionUndo())
	}

	// 2. Activate shelf-rule-undo with Enter -> rule restored and focus returns to restored rule (or add button), not lost.
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	if len(e.rules) < 2 {
		t.Fatalf("undo did not restore rules: got %d", len(e.rules))
	}
	cur, ok = focusedAccess(w.tt)
	if !ok || (cur.Name != firstRemoveLabel && cur.Name != zh.ShelfRuleAdd()) {
		t.Fatalf("focus after undo = %+v (ok=%v), want %q or %q", cur, ok, firstRemoveLabel, zh.ShelfRuleAdd())
	}

	// 3. Fallback when undo button is unavailable (e.g. e.problem takes precedence over undo in footer):
	//    deleting a middle/first rule falls back to next remaining rule, deleting last remaining rule falls back to previous rule,
	//    and deleting the sole rule falls back to shelf-rule-add.
	act(func() {
		e.setRules(e.baseRules)
		e.addRule(defaultShelfRule(shelves.FieldStarted))
		e.addRule(defaultShelfRule(shelves.FieldUnread))
		e.addRule(defaultShelfRule(shelves.FieldUpdatedDays))
	})()
	w.settle()

	r0Label := zh.ShelfRuleRemove(w.a.shelfRuleText(zh, *e.rules[0]))
	r1Label := zh.ShelfRuleRemove(w.a.shelfRuleText(zh, *e.rules[1]))
	r2Label := zh.ShelfRuleRemove(w.a.shelfRuleText(zh, *e.rules[2]))

	// Delete r1 (middle) with problem set so undo does not render -> falls back to r2 (next rule).
	if err := w.tt.Focus(r1Label); err != nil {
		t.Fatalf("focus r1: %v", err)
	}
	w.tt.Frame()
	act(func() {
		e.removeRule(e.rules[1])
		e.problem = func(m locales.Messages) string { return m.ShelfErrorBusy() }
	})()
	w.settle()
	cur, ok = focusedAccess(w.tt)
	if !ok || cur.Name != r2Label {
		t.Fatalf("fallback after middle remove (no undo) = %+v (ok=%v), want next rule %q", cur, ok, r2Label)
	}

	// Delete r2 (last of 2) with problem set -> falls back to r0 (previous rule).
	act(func() {
		e.removeRule(e.rules[1])
		e.problem = func(m locales.Messages) string { return m.ShelfErrorBusy() }
	})()
	w.settle()
	cur, ok = focusedAccess(w.tt)
	if !ok || cur.Name != r0Label {
		t.Fatalf("fallback after last remove (no undo) = %+v (ok=%v), want previous rule %q", cur, ok, r0Label)
	}

	// Delete r0 (only rule left) with problem set -> falls back to shelf-rule-add.
	act(func() {
		e.removeRule(e.rules[0])
		e.problem = func(m locales.Messages) string { return m.ShelfErrorBusy() }
	})()
	w.settle()
	cur, ok = focusedAccess(w.tt)
	if !ok || cur.Name != zh.ShelfRuleAdd() {
		t.Fatalf("fallback after sole remove (no undo) = %+v (ok=%v), want %q", cur, ok, zh.ShelfRuleAdd())
	}
}

func TestShelfEditorStarterDescriptions(t *testing.T) {
	w := manageShelves(t)
	act(w.a.openNewSmartShelf)()
	w.settle()

	starters := w.a.shelfStarters()
	if len(starters) != 3 {
		t.Fatalf("expected 3 starters, got %d", len(starters))
	}
	for _, st := range starters {
		name := zh.ShelfRuleStarter(st.kind)
		var parts []string
		for _, r := range st.rules {
			parts = append(parts, w.a.shelfRuleText(zh, newShelfRuleRow(0, r)))
		}
		wantSummary := strings.Join(parts, " · ")
		node, ok := findFocusableAccess(w.tt, ui.RoleButton, name)
		if !ok {
			t.Fatalf("starter button %q not found as focusable RoleButton", name)
		}
		if node.Description == "" || node.Description != wantSummary {
			t.Errorf("starter %q Description = %q, want %q", name, node.Description, wantSummary)
		}
	}
}

func TestShelfIconPickerHoverTooltip(t *testing.T) {
	t.Run("smart shelf editor", func(t *testing.T) {
		w := manageShelves(t)
		act(w.a.openNewSmartShelf)()
		w.settle()

		w.click(zh.ShelfIconChange())
		w.settle()
		w.tt.MoveTo(ui.Point{X: 1, Y: 1})
		w.tt.Frame()

		wantLabel := shelfIconLabel("coffee")
		iconNode, ok := findFocusableAccess(w.tt, ui.RoleRadio, wantLabel)
		if !ok {
			t.Fatalf("icon %q not found in smart shelf editor picker", wantLabel)
		}
		w.tt.MoveTo(ui.Point{X: iconNode.Bounds.X + iconNode.Bounds.W/2, Y: iconNode.Bounds.Y + iconNode.Bounds.H/2})
		w.tt.Advance(time.Second)
		w.tt.Frame()
		if !hasTooltipNamed(w.tt, wantLabel) {
			t.Fatalf("expected pointer hover on icon %q to show RoleTooltip", wantLabel)
		}
	})

	t.Run("settings shelf edit form", func(t *testing.T) {
		w := manageShelves(t)
		w.click(zh.ShelfEdit("周更"))
		w.settle()
		w.tt.MoveTo(ui.Point{X: 1, Y: 1})
		w.tt.Frame()

		wantLabel := shelfIconLabel("gift")
		iconNode, ok := findFocusableAccess(w.tt, ui.RoleRadio, wantLabel)
		if !ok {
			t.Fatalf("icon %q not found in settings icon picker", wantLabel)
		}
		w.tt.MoveTo(ui.Point{X: iconNode.Bounds.X + iconNode.Bounds.W/2, Y: iconNode.Bounds.Y + iconNode.Bounds.H/2})
		w.tt.Advance(time.Second)
		w.tt.Frame()
		if !hasTooltipNamed(w.tt, wantLabel) {
			t.Fatalf("expected pointer hover on settings icon %q to show RoleTooltip", wantLabel)
		}
	})
}

func TestShelfEditorMouseClickNoFocusRing(t *testing.T) {
	w := manageShelves(t)
	act(w.a.openNewSmartShelf)()
	w.settle()
	w.click(zh.ShelfRuleStarter("stash"))
	w.settle()
	e := w.a.shelfEditor
	if len(e.rules) < 2 {
		t.Fatalf("expected at least 2 starter rules, got %d", len(e.rules))
	}

	// 1. Mouse click on remove button: focus moves to undo without painting a focus ring.
	firstRemoveLabel := zh.ShelfRuleRemove(w.a.shelfRuleText(zh, *e.rules[0]))
	w.click(firstRemoveLabel)
	w.settle()
	// Move pointer away so hover state does not affect pixels around the undo button.
	w.tt.MoveTo(ui.Point{X: 1, Y: 1})
	w.tt.Frame()

	undoNode, ok := focusedAccess(w.tt)
	if !ok || undoNode.Name != zh.SettingsActionUndo() {
		t.Fatalf("focus after mouse remove = %+v (ok=%v), want %q", undoNode, ok, zh.SettingsActionUndo())
	}
	img := w.tt.Image()
	bg := img.RGBAAt(int(undoNode.Bounds.X+undoNode.Bounds.W/2), int(undoNode.Bounds.Y)-8)
	if hasFocusRingAround(img, undoNode.Bounds, bg) {
		t.Fatalf("mouse click remove painted an unexpected focus ring on %q", zh.SettingsActionUndo())
	}

	// 2. Mouse click on undo button: rule is restored without painting a focus ring.
	w.click(zh.SettingsActionUndo())
	w.settle()
	w.tt.MoveTo(ui.Point{X: 1, Y: 1})
	w.tt.Frame()
	restoredNode, ok := focusedAccess(w.tt)
	if !ok || restoredNode.Name != firstRemoveLabel {
		t.Fatalf("focus after mouse undo = %+v (ok=%v), want %q", restoredNode, ok, firstRemoveLabel)
	}
	img = w.tt.Image()
	bg = img.RGBAAt(int(restoredNode.Bounds.X+restoredNode.Bounds.W/2), int(restoredNode.Bounds.Y)-8)
	if hasFocusRingAround(img, restoredNode.Bounds, bg) {
		t.Fatalf("mouse click undo painted an unexpected focus ring on %q", firstRemoveLabel)
	}

	// 3. Contrast: keyboard Enter on remove button DOES paint a focus ring on undo.
	if err := w.tt.Focus(firstRemoveLabel); err != nil {
		t.Fatalf("focus remove button %q: %v", firstRemoveLabel, err)
	}
	w.tt.Frame()
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	undoNode, ok = focusedAccess(w.tt)
	if !ok || undoNode.Name != zh.SettingsActionUndo() {
		t.Fatalf("focus after keyboard remove = %+v (ok=%v), want %q", undoNode, ok, zh.SettingsActionUndo())
	}
	img = w.tt.Image()
	bg = img.RGBAAt(int(undoNode.Bounds.X+undoNode.Bounds.W/2), int(undoNode.Bounds.Y)-8)
	if !hasFocusRingAround(img, undoNode.Bounds, bg) {
		t.Fatalf("keyboard Enter remove did not paint a focus ring on %q", zh.SettingsActionUndo())
	}

	// 4. Mouse click on icon in icon picker: closes picker and returns focus to shelf-icon without focus ring.
	w.click(zh.ShelfIconChange())
	w.settle()
	w.click(shelfIconLabel("coffee"))
	w.settle()
	w.tt.MoveTo(ui.Point{X: 1, Y: 1})
	w.tt.Frame()
	iconBtn, ok := focusedAccess(w.tt)
	if !ok || iconBtn.Name != zh.ShelfIconChange() {
		t.Fatalf("focus after mouse icon pick = %+v (ok=%v), want %q", iconBtn, ok, zh.ShelfIconChange())
	}
	img = w.tt.Image()
	bg = img.RGBAAt(int(iconBtn.Bounds.X+iconBtn.Bounds.W/2), int(iconBtn.Bounds.Y)-8)
	if hasFocusRingAround(img, iconBtn.Bounds, bg) {
		t.Fatalf("mouse click icon pick painted an unexpected focus ring on %q", zh.ShelfIconChange())
	}
}

func TestShelfEditorStarterAndFocusRobustness(t *testing.T) {
	w := manageShelves(t)
	act(w.a.openNewSmartShelf)()
	w.settle()
	e := w.a.shelfEditor

	// 1. Activating a starter template via keyboard hands focus to shelf-rule-add when starter row unmounts.
	starterLabel := zh.ShelfRuleStarter("stash")
	if err := w.tt.Focus(starterLabel); err != nil {
		t.Fatalf("focus starter %q: %v", starterLabel, err)
	}
	w.tt.Frame()
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	cur, ok := focusedAccess(w.tt)
	if !ok || cur.Name != zh.ShelfRuleAdd() {
		t.Fatalf("focus after keyboard starter = %+v (ok=%v), want %q", cur, ok, zh.ShelfRuleAdd())
	}
	if len(e.rules) < 2 {
		t.Fatalf("expected at least 2 starter rules, got %d", len(e.rules))
	}

	// 2. Consecutive rule removals: second removal replaces footer undo button and still focuses the new one.
	firstRemove := zh.ShelfRuleRemove(w.a.shelfRuleText(zh, *e.rules[0]))
	secondRemove := zh.ShelfRuleRemove(w.a.shelfRuleText(zh, *e.rules[1]))
	if err := w.tt.Focus(firstRemove); err != nil {
		t.Fatalf("focus first remove: %v", err)
	}
	w.tt.Frame()
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	if cur, ok = focusedAccess(w.tt); !ok || cur.Name != zh.SettingsActionUndo() {
		t.Fatalf("focus after 1st remove = %+v (ok=%v), want %q", cur, ok, zh.SettingsActionUndo())
	}
	if err := w.tt.Focus(secondRemove); err != nil {
		t.Fatalf("focus second remove: %v", err)
	}
	w.tt.Frame()
	w.tt.Key(0, ui.KeyEnter)
	w.settle()
	if cur, ok = focusedAccess(w.tt); !ok || cur.Name != zh.SettingsActionUndo() {
		t.Fatalf("focus after 2nd consecutive remove = %+v (ok=%v), want %q", cur, ok, zh.SettingsActionUndo())
	}

	// 3. themeScope rebuild (e.g. toggling dark mode) does not replay already-consumed focus requests.
	if err := w.tt.Focus(zh.ShelfName()); err != nil {
		t.Fatalf("focus shelf name: %v", err)
	}
	w.tt.Frame()
	w.tt.SetDark(true)
	w.settle()
	if cur, ok = focusedAccess(w.tt); ok && cur.Name == zh.SettingsActionUndo() {
		t.Fatalf("themeScope rebuild replayed stale focus request onto %q", zh.SettingsActionUndo())
	}
}
