package app

import (
	"strconv"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type namedMissingBackup struct {
	accountsBackup
	name string
}

func (b namedMissingBackup) Name() string { return b.name }

func openRestoreSheetWithMissingSources(t *testing.T, count int) *harness {
	t.Helper()
	h, _ := serverSettingsHarness(t)
	h.tt.Resize(860, 480)
	openSettingsTab(h, "backup")
	h.until("backup settings", func() bool { return h.tt.HasText(zh.SettingsBackupInterval()) })
	b := h.a.backupView
	miss := make([]backend.MissingBackupSource, count)
	for i := range count {
		n := strconv.Itoa(i + 1)
		miss[i] = backend.MissingBackupSource{ID: "fiction-src-" + n, Name: "虚构来源 " + n}
	}
	act(func() {
		b.validated = namedMissingBackup{
			accountsBackup: accountsBackup{missing: miss},
			name:           "fiction-backup.tachibk",
		}
		b.sheet = true
		b.opts = backend.RestoreOptions{}
	})()
	h.until("restore dialog", func() bool { return h.tt.HasText(zh.SettingsRestoreStart()) })
	h.settle()
	// Keep the pointer outside the dialog so keyboard scrolling must rely on keyboard focus.
	h.tt.MoveTo(ui.Point{X: 0, Y: 0})
	h.tt.Frame()
	return h
}

func findAccessByName(tt *ui.Tester, name string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Name == name {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func TestRestoreSheetMissingSourcesKeyboardScrollA11y(t *testing.T) {
	const count = 25
	h := openRestoreSheetWithMissingSources(t, count)

	assertNoUnnamedFocusableGroups(t, h.tt, "restore sheet")

	// Initial state: first item is visible, last item is clipped offscreen.
	first0, ok := findAccessByName(h.tt, "虚构来源 1")
	if !ok {
		t.Fatal("first missing source not found in accessibility tree")
	}
	if first0.Offscreen || first0.Bounds.H <= 0 {
		t.Fatalf("first missing source should start visible, got offscreen=%v bounds=%+v", first0.Offscreen, first0.Bounds)
	}
	last0, ok := findAccessByName(h.tt, "虚构来源 25")
	if !ok {
		t.Fatal("last missing source not found in accessibility tree")
	}
	if !last0.Offscreen || last0.Bounds.H != 0 {
		t.Fatalf("last missing source should start clipped offscreen, got offscreen=%v bounds=%+v", last0.Offscreen, last0.Bounds)
	}

	// Tab into the missing sources scroll region and verify role, focusability, and localized label.
	wantName := zh.SettingsMissingSourcesList(count)
	isMissingRegion := func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleRegion && info.Focusable && info.Focused && info.Name == wantName
	}
	region, ok := tabToAccessContaining(t, h.tt, 20, isMissingRegion)
	if !ok {
		t.Fatalf("Tab did not focus missing sources RoleRegion %q", wantName)
	}

	// Verify focus ring clearance (focusRoom on all 4 sides) inside the outer restore-body ScrollView.
	var outerScroll ui.AccessInfo
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleScroll &&
			info.Bounds.X <= region.Bounds.X &&
			info.Bounds.X+info.Bounds.W >= region.Bounds.X+region.Bounds.W &&
			info.Bounds.Y <= region.Bounds.Y &&
			info.Bounds.Y+info.Bounds.H >= region.Bounds.Y+region.Bounds.H {
			outerScroll = info
			break
		}
	}
	if outerScroll.Bounds.W <= 0 || outerScroll.Bounds.H <= 0 {
		t.Fatalf("could not find enclosing restore-body RoleScroll around region %+v", region.Bounds)
	}
	if region.Bounds.X-focusRoom < outerScroll.Bounds.X ||
		region.Bounds.X+region.Bounds.W+focusRoom > outerScroll.Bounds.X+outerScroll.Bounds.W ||
		region.Bounds.Y-focusRoom < outerScroll.Bounds.Y ||
		region.Bounds.Y+region.Bounds.H+focusRoom > outerScroll.Bounds.Y+outerScroll.Bounds.H {
		t.Fatalf("focus ring (+%d DIP) clipped by outer scroll: region=%+v outer=%+v", focusRoom, region.Bounds, outerScroll.Bounds)
	}

	// Verify keyboard scrolling: KeyDown, KeyPageDown, KeyEnd.
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	firstAfterDown, _ := findAccessByName(h.tt, "虚构来源 1")
	if delta := firstAfterDown.UnclippedBounds.Y - first0.UnclippedBounds.Y; delta >= 0 {
		t.Fatalf("KeyDown did not scroll missing sources list: delta=%.2f (before=%.2f after=%.2f)",
			delta, first0.UnclippedBounds.Y, firstAfterDown.UnclippedBounds.Y)
	}

	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Frame()
	firstAfterPageDown, _ := findAccessByName(h.tt, "虚构来源 1")
	if delta := firstAfterPageDown.UnclippedBounds.Y - firstAfterDown.UnclippedBounds.Y; delta >= 0 {
		t.Fatalf("KeyPageDown did not advance missing sources scroll: delta=%.2f", delta)
	}

	h.tt.Key(0, ui.KeyEnd)
	h.tt.Frame()
	lastAfterEnd, _ := findAccessByName(h.tt, "虚构来源 25")
	if lastAfterEnd.Offscreen || lastAfterEnd.Bounds.H <= 0 {
		t.Fatalf("KeyEnd did not bring last missing source into view: offscreen=%v bounds=%+v", lastAfterEnd.Offscreen, lastAfterEnd.Bounds)
	}

	// KeyHome returns to the first item.
	h.tt.Key(0, ui.KeyHome)
	h.tt.Frame()
	firstAfterHome, _ := findAccessByName(h.tt, "虚构来源 1")
	if firstAfterHome.Offscreen || firstAfterHome.Bounds.H <= 0 {
		t.Fatalf("KeyHome did not restore first missing source into view: offscreen=%v bounds=%+v", firstAfterHome.Offscreen, firstAfterHome.Bounds)
	}

	// Tab forward reaches checkbox and Cancel / Start Restore buttons without focus trap.
	if _, ok := tabToAccessContaining(t, h.tt, 10, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleCheckBox && info.Focused
	}); !ok {
		t.Fatal("Tab did not reach restore option checkboxes after missing sources region")
	}
	if _, ok := tabToAccessContaining(t, h.tt, 10, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleButton && info.Focused && info.Name == zh.CommonCancel()
	}); !ok {
		t.Fatal("Tab did not reach Cancel button")
	}
	if _, ok := tabToAccessContaining(t, h.tt, 5, func(info ui.AccessInfo) bool {
		return info.Role == ui.RoleButton && info.Focused && info.Name == zh.SettingsRestoreStart()
	}); !ok {
		t.Fatal("Tab did not reach Start Restore button")
	}

	// Shift+Tab navigates back to the missing sources region without focus trap.
	returned := false
	for range 15 {
		h.tt.Key(ui.Shift, ui.KeyTab)
		h.tt.Frame()
		if cur, ok := detailInfoFocusedNode(h.tt); ok && isMissingRegion(cur) {
			returned = true
			break
		}
	}
	if !returned {
		t.Fatal("Shift+Tab did not navigate back to missing sources region")
	}

	// Locale switch updates the region label.
	h.a.shell.locale = func() string { return "en" }
	h.tt.SetLocale("en")
	h.tt.Frame()
	wantEn := locales.In("en").SettingsMissingSourcesList(count)
	if _, ok := findFocusableAccess(h.tt, ui.RoleRegion, wantEn); !ok {
		t.Fatalf("missing sources region label did not update for English locale; want %q", wantEn)
	}
}
