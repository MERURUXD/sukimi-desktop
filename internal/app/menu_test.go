package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// subMenuTester builds a single-row context menu with two entries under 「整理」.
func subMenuTester(t *testing.T) (*app, *ui.Tester, *string) {
	t.Helper()
	a := &app{}
	picked := new(string)
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(appTheme(false, false))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
			row := ui.ButtonBase().Label("目标行").Style(s.Height(36), s.Padding(0, 12), s.Align(s.Center))
			row.Children(func() { ui.Text("目标行") })
			a.rowMenu(row, "row", "行菜单", func() []menuItem {
				return []menuItem{
					{label: "打开", icon: iconBookOpen, do: func() { *picked = "open" }},
					{label: "整理", icon: iconMore, sub: []menuItem{
						{label: "甲", icon: iconCheck, do: func() { *picked = "甲" }},
						{label: "乙", icon: iconCircle, on: true, do: func() { *picked = "乙" }},
					}},
					{separator: true},
					{label: "移除", icon: iconTrash, danger: true, do: func() { *picked = "remove" }},
				}
			})
			a.menuView(0, 0)
		})
	}, 720, 560)
	tt.SetLocale("zh-CN")
	tt.Frame()
	return a, tt, picked
}

func TestPopMenuSubmenuByPointer(t *testing.T) {
	a, tt, picked := subMenuTester(t)
	if err := tt.RightClick("目标行"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if a.menu == nil || a.menu.hi != -1 {
		t.Fatalf("A pointer-opened menu should not pre-highlight an item: %+v", a.menu)
	}
	if tt.HasText("甲") {
		t.Fatal("The submenu opened without activation")
	}
	if err := tt.Hover("整理"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("甲") || !tt.Checked("乙") {
		t.Fatalf("Hover did not open the submenu or the check mark was missing: %q", tt.Texts())
	}
	// Moving to another item does not close the submenu until the grace interval expires.
	if err := tt.Hover("打开"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(subLeave / 2)
	if !tt.HasText("甲") {
		t.Fatal("The submenu collapsed immediately on pointer exit")
	}
	tt.Advance(subLeave)
	if tt.HasText("甲") {
		t.Fatal("The submenu stayed open while hovering over another item")
	}
	if err := tt.Click("整理"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	// A diagonal path toward the submenu can brush a different item. On entering the submenu, keep it open and return parent focus to 「整理」.
	if err := tt.Hover("移除"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Hover("乙"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(2 * subLeave)
	if !tt.HasText("甲") || a.menu.hi != 1 {
		t.Fatalf("Moving into the submenu should keep it open and keep the Organize item highlighted: hi=%d", a.menu.hi)
	}
	if err := tt.Click("甲"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if *picked != "甲" || a.menu != nil {
		t.Fatalf("Unexpected state after clicking a submenu item: picked=%q menu=%v", *picked, a.menu)
	}
}

func TestPopMenuSubmenuByKeyboard(t *testing.T) {
	a, tt, picked := subMenuTester(t)
	if err := tt.Focus("目标行"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Shift, ui.KeyF10)
	tt.Advance(250 * time.Millisecond)
	if a.menu == nil || a.menu.hi != 0 {
		t.Fatalf("A keyboard-opened menu should highlight the first item: %+v", a.menu)
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyRight)
	tt.Advance(250 * time.Millisecond)
	if a.menu.child == nil || a.menu.child.hi != 0 {
		t.Fatalf("Right Arrow did not open the submenu or highlight its first item: %+v", a.menu.child)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Advance(250 * time.Millisecond)
	if a.menu == nil || a.menu.child != nil {
		t.Fatal("Left Arrow should close only the submenu")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(250 * time.Millisecond)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if *picked != "乙" || a.menu != nil {
		t.Fatalf("Unexpected state after selecting the second submenu item with the keyboard: picked=%q menu=%v", *picked, a.menu)
	}
}
