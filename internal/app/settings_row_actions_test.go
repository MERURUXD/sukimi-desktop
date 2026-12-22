package app

import (
	"image"
	"math"
	"slices"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"
)

func rectUniform(img *image.RGBA, r ui.Rect) bool {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Ceil(float64(r.X)))+1)
	y0 := max(b.Min.Y, int(math.Ceil(float64(r.Y)))+1)
	x1 := min(b.Max.X, int(math.Floor(float64(r.X+r.W)))-1)
	y1 := min(b.Max.Y, int(math.Floor(float64(r.Y+r.H)))-1)
	if x0 >= x1 || y0 >= y1 {
		return false
	}
	ref := img.RGBAAt(x0, y0)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if img.RGBAAt(x, y) != ref {
				return false
			}
		}
	}
	return true
}

func findAccessNode(h *harness, role ui.AccessRole, name string) (ui.AccessInfo, bool) {
	for _, n := range h.tt.AccessAll() {
		if n.Role == role && n.Name == name {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

func countAccessNodes(h *harness, role ui.AccessRole, name string) int {
	n := 0
	for _, info := range h.tt.AccessAll() {
		if info.Role == role && info.Name == name {
			n++
		}
	}
	return n
}

func focusedAccessNode(h *harness) (ui.AccessInfo, bool) {
	for _, info := range h.tt.AccessAll() {
		if info.Focused {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

// Non-self user rows must mount Reset Password and Delete Account without hover
// so forward Tab reaches both controls in visual order.
func TestSettingsUserRowActionsKeyboardReachable(t *testing.T) {
	s := shikitest.Start(t)
	s.AddUser("读者丙", "reader-pass-1")
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(testerW), float32(1800))
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	openSettingsTab(h, tabServer)
	h.until("users loaded", func() bool {
		return h.tt.HasText(shikitest.AdminName) && h.tt.HasText("读者丙")
	})

	// Pointer stays at (0, 0) without hovering any user row.
	resetName := zh.SettingsResetPassword()
	delName := zh.SettingsDeleteUser("读者丙")
	if got := countAccessNodes(h, ui.RoleButton, resetName); got != 1 {
		t.Fatalf("expected 1 permanently mounted %q button without hover, got %d", resetName, got)
	}
	if got := countAccessNodes(h, ui.RoleButton, delName); got != 1 {
		t.Fatalf("expected 1 permanently mounted %q button without hover, got %d", delName, got)
	}
	if got := countAccessNodes(h, ui.RoleButton, zh.SettingsDeleteUser(shikitest.AdminName)); got != 0 {
		t.Fatalf("current admin row should not mount delete button, got %d", got)
	}
	resetNode, _ := findAccessNode(h, ui.RoleButton, resetName)
	delNode, _ := findAccessNode(h, ui.RoleButton, delName)
	idleImg := h.tt.Image()
	if !rectUniform(idleImg, resetNode.Bounds) || !rectUniform(idleImg, delNode.Bounds) {
		t.Fatalf("user row actions should be visually hidden (opacity 0) at idle without hover or focus")
	}

	wantOrder := []string{resetName, delName}
	var visited []string
	for range 80 {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		info, ok := focusedAccessNode(h)
		if !ok || info.Role != ui.RoleButton {
			continue
		}
		if info.Name == resetName || info.Name == delName {
			if !slices.Contains(visited, info.Name) {
				visited = append(visited, info.Name)
			}
			if info.Name == resetName {
				focusedImg := h.tt.Image()
				if rectUniform(focusedImg, resetNode.Bounds) || rectUniform(focusedImg, delNode.Bounds) {
					t.Fatalf("user row actions should be visually revealed when focus is within the row")
				}
			}
			if info.Name == delName {
				// Activate delete button via keyboard while focused.
				h.tt.Key(0, ui.KeyEnter)
				h.until("delete confirm opens via keyboard", func() bool {
					return h.a.accounts.deleteFor != 0 && h.tt.HasText(zh.SettingsDeleteUserPrompt("读者丙"))
				})
				h.click(zh.CommonCancel())
				h.until("delete confirm canceled", func() bool { return h.a.accounts.deleteFor == 0 })
				break
			}
		}
	}
	if !slices.Equal(visited, wantOrder) {
		t.Fatalf("forward Tab order for user row = %v, want %v", visited, wantOrder)
	}

	// Verify Reset Password can also be reached via forward Tab and activated by keyboard.
	reachedReset := false
	for range 80 {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if info, ok := focusedAccessNode(h); ok && info.Role == ui.RoleButton && info.Name == resetName {
			reachedReset = true
			h.tt.Key(0, ui.KeyEnter)
			break
		}
	}
	if !reachedReset {
		t.Fatalf("could not reach %q via forward Tab", resetName)
	}
	h.until("reset password form opens via keyboard", func() bool { return h.a.accounts.resetFor != 0 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("reset password form closes on Escape", func() bool { return h.a.accounts.resetFor == 0 })
}

// Editable category rows must mount move/rename/delete buttons without hover
// so forward Tab visits all enabled actions in visual order before the update switch.
func TestSettingsCategoryRowActionsKeyboardReachable(t *testing.T) {
	h := libraryUIHarness(t)
	h.tt.Resize(float32(testerW), float32(1800))
	openSettingsTab(h, "library")
	h.until("categories loaded", func() bool {
		return h.tt.HasText(zh.SettingsDefault()) && h.tt.HasText("在追") && h.tt.HasText("完结")
	})

	// Check initial unhovered accessibility tree for both editable rows.
	type expectNode struct {
		role     ui.AccessRole
		name     string
		disabled bool
	}
	checks := []expectNode{
		{ui.RoleButton, zh.SettingsMoveCategoryUp("在追"), true},
		{ui.RoleButton, zh.SettingsMoveCategoryDown("在追"), false},
		{ui.RoleButton, zh.SettingsRenameCategory("在追"), false},
		{ui.RoleButton, zh.SettingsDeleteCategory("在追"), false},
		{ui.RoleSwitch, zh.SettingsCheckCategoryUpdates("在追"), false},
		{ui.RoleButton, zh.SettingsMoveCategoryUp("完结"), false},
		{ui.RoleButton, zh.SettingsMoveCategoryDown("完结"), true},
		{ui.RoleButton, zh.SettingsRenameCategory("完结"), false},
		{ui.RoleButton, zh.SettingsDeleteCategory("完结"), false},
		{ui.RoleSwitch, zh.SettingsCheckCategoryUpdates("完结"), false},
	}
	for _, want := range checks {
		got, ok := findAccessNode(h, want.role, want.name)
		if !ok {
			t.Fatalf("expected %q (role %v) to be mounted without hover", want.name, want.role)
		}
		if got.Disabled != want.disabled {
			t.Fatalf("%q disabled = %v, want %v", want.name, got.Disabled, want.disabled)
		}
	}
	downName := zh.SettingsMoveCategoryDown("在追")
	downNode, _ := findAccessNode(h, ui.RoleButton, downName)
	renameNode, _ := findAccessNode(h, ui.RoleButton, zh.SettingsRenameCategory("在追"))
	idleImg := h.tt.Image()
	if !rectUniform(idleImg, downNode.Bounds) || !rectUniform(idleImg, renameNode.Bounds) {
		t.Fatalf("category row actions should be visually hidden (opacity 0) at idle without hover or focus")
	}

	// Forward Tab must visit every enabled inline action in left-to-right visual order.
	wantOrder := []string{
		downName,
		zh.SettingsRenameCategory("在追"),
		zh.SettingsDeleteCategory("在追"),
		zh.SettingsCheckCategoryUpdates("在追"),
		zh.SettingsMoveCategoryUp("完结"),
		zh.SettingsRenameCategory("完结"),
		zh.SettingsDeleteCategory("完结"),
		zh.SettingsCheckCategoryUpdates("完结"),
	}
	wantSet := map[string]bool{}
	for _, name := range wantOrder {
		wantSet[name] = true
	}

	var visited []string
	for range 80 {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		info, ok := focusedAccessNode(h)
		if !ok || !wantSet[info.Name] {
			continue
		}
		if !slices.Contains(visited, info.Name) {
			visited = append(visited, info.Name)
		}
		if info.Name == downName {
			focusedImg := h.tt.Image()
			if rectUniform(focusedImg, downNode.Bounds) || rectUniform(focusedImg, renameNode.Bounds) {
				t.Fatalf("category row actions should be visually revealed when focus is within the row")
			}
		}
		if len(visited) == len(wantOrder) {
			break
		}
	}
	if !slices.Equal(visited, wantOrder) {
		t.Fatalf("forward Tab order for category rows = %v, want %v", visited, wantOrder)
	}

	// Activate rename button on "完结" via keyboard and cancel with Escape.
	renameTarget := zh.SettingsRenameCategory("完结")
	reachedRename := false
	for range 80 {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if info, ok := focusedAccessNode(h); ok && info.Role == ui.RoleButton && info.Name == renameTarget {
			reachedRename = true
			h.tt.Key(0, ui.KeyEnter)
			break
		}
	}
	if !reachedRename {
		t.Fatalf("could not reach %q via forward Tab", renameTarget)
	}
	h.until("rename opens via keyboard", func() bool { return h.a.drafts.renameID == 2 })
	h.tt.Key(0, ui.KeyEscape)
	h.until("rename closes on Escape", func() bool { return h.a.drafts.renameID == 0 && h.a.section == sectionSettings })
}
