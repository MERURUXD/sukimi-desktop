package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Set SUKIMI_MORPH_ARTIFACTS to export intermediate frames.
func TestSortMenuGrowsFromButton(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	// Wait for covers, since late arrivals would affect the sampled pixels.
	h.until("all covers loaded", h.coversLanded)
	h.tt.Advance(time.Second)
	dir := os.Getenv("SUKIMI_MORPH_ARTIFACTS")
	save := func(name string) {
		if dir == "" {
			return
		}
		_ = os.MkdirAll(dir, 0755)
		f, err := os.Create(filepath.Join(dir, "sort-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_ = png.Encode(f, h.tt.Image())
	}
	closed := h.tt.Image()
	h.click(zh.LibrarySort())
	h.tt.Advance(48 * time.Millisecond)
	early := h.tt.Image()
	save("48ms")
	h.tt.Advance(120 * time.Millisecond)
	save("168ms")
	h.tt.Advance(time.Second)
	opened := h.tt.Image()
	save("opened")
	menu, ok := h.tt.Find(zh.LibrarySortMenu())
	if !ok {
		t.Fatalf("Could not find the sort menu; visible text: %q", h.tt.Texts())
	}
	// The menu's lower-left corner is farthest from the button and can distinguish emergence from appearance at full size.
	x, y := int(menu.X+20), int(menu.Y+menu.H-12)
	if early.RGBAAt(x, y) != closed.RGBAAt(x, y) {
		t.Error("The menu covered the corner farthest from the button immediately instead of growing out of the button")
	}
	if opened.RGBAAt(x, y) == closed.RGBAAt(x, y) {
		t.Error("The fully expanded menu did not cover its bottom-left corner")
	}

	h.tt.Key(0, ui.KeyUp)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if !h.a.shelf.desc || h.a.menus["sort"].open {
		t.Fatalf("Enter did not select descending order or close the menu: desc=%v", h.a.shelf.desc)
	}
	h.tt.Advance(200 * time.Millisecond)
	save("closing")
	if h.a.menus["sort"] == nil {
		t.Error("The menu was removed before shrinking back into the button, truncating the close animation")
	}
	h.tt.Advance(time.Second)
	if h.a.menus["sort"] != nil || h.tt.HasText(zh.LibrarySortAdded()) {
		t.Error("The menu remained after shrinking back into the button")
	}
	if !h.tt.HasText(zh.LibrarySortUpdated()) {
		t.Error("The sort button disappeared after the menu closed")
	}
}

// If selection disables the button during saving, the closing animation should still finish.
func TestSettingPickShrinksBackWhileSaving(t *testing.T) {
	heavyTest(t)
	h, _ := serverSettingsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	openSettingsTab(h, "library")
	h.until("automatic update check setting", func() bool { return h.tt.HasText(zh.SettingsUpdateEveryHours(12)) })
	h.click(zh.SettingsPickerAria(zh.SettingsCheckFrequency(), zh.SettingsUpdateEveryHours(12)))
	h.tt.Advance(time.Second)
	h.click(zh.SettingsDaily())
	h.tt.Advance(100 * time.Millisecond)
	if h.a.menus["pick-freq"] == nil {
		t.Fatal("The menu disappeared when the option was selected instead of shrinking back into the button")
	}
	h.tt.Advance(time.Second)
	if len(h.a.menus) != 0 {
		t.Error("The menu remained after shrinking back into the button")
	}
}

func TestChoiceMenuDroppedWithItsButton(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.click(zh.LibrarySort())
	h.tt.Frame()
	if h.a.menus["sort"] == nil {
		t.Fatal("The sort menu did not open")
	}
	h.a.section = sectionHistory
	touch()
	h.tt.Frame()
	h.tt.Frame()
	if len(h.a.menus) != 0 {
		t.Fatal("The sort menu remained after navigating to another page")
	}
	h.a.section = sectionLib
	touch()
	h.tt.Frame()
	if h.tt.HasText(zh.LibrarySortAdded()) {
		t.Error("The sort menu reopened on its own when returning to the library")
	}
}

func TestChoiceMenuInterruptReopen(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)

	h.click(zh.LibrarySort())
	h.tt.Advance(time.Second)
	if h.a.menus["sort"] == nil || !h.a.menus["sort"].open {
		t.Fatal("The sort menu did not open")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(80 * time.Millisecond)
	if h.a.menus["sort"] == nil || h.a.menus["sort"].motion.closed() {
		t.Fatal("The sort menu should still be playing its collapse animation partway through closing")
	}
	clickSpot(h, zh.LibrarySort())
	h.tt.Advance(time.Second)
	if h.a.menus["sort"] == nil || !h.a.menus["sort"].open || h.a.menus["sort"].motion.phase != popOpen {
		t.Fatalf("The sort menu did not settle after reopening partway through closing: %#v", h.a.menus["sort"])
	}
	h.tt.Key(0, ui.KeyUp)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Advance(time.Second)
	if !h.a.shelf.desc || len(h.a.menus) != 0 {
		t.Fatalf("Selection of descending order or menu dismissal failed after reopening: desc=%v menus=%d", h.a.shelf.desc, len(h.a.menus))
	}
}

// clickSpot clicks the position of the control named label. A closing panel can intercept the press over the trigger.
// Tester.Click requires hitting the button itself, so use coordinates here.
func clickSpot(h *harness, label string) {
	h.t.Helper()
	n, ok := h.tt.AccessNamed(label)
	if !ok {
		h.t.Fatalf("Missing %q", label)
	}
	h.tt.ClickAt(n.Bounds.Center())
}
