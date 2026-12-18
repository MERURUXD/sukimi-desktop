package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPilotOverlays(t *testing.T) {
	m := locales.In("zh-CN")
	cfg := loadConfig(t.TempDir())
	a := newApp(cfg, &backend.MemoryKeyring{}, func(fn func()) { act(fn)() })
	quitCalled := 0
	a.shell.quit = func() { quitCalled++ }

	pickedMenu := ""
	pickedChoice := ""

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(appTheme(false, false))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(ui.Untrack(c.Theme).Background)).Children(func() {
			ui.Column().Style(s.Gap(12)).Children(func() {
				row := ui.ButtonBase().Label("目标行").Style(s.Height(36), s.Padding(0, 12), s.Align(s.Center))
				row.Children(func() { ui.Text("目标行") })
				a.rowMenu(row, "row-1", "行菜单", func() []menuItem {
					return []menuItem{
						{label: "第一项", icon: iconCheck, do: func() { pickedMenu = "first" }},
						{separator: true},
						{label: "危险项", danger: true, do: func() { pickedMenu = "danger" }},
					}
				})

				var hov bool
				btn := pill("排序方式", nil)
				btn.OnHover(func(in bool) { hov = in })
				a.choiceMenuLive("sort", btn, s.AnchorTopLeft, "排序菜单", popSource{glass: true, hovered: &hov}, func() []menuChoice {
					return []menuChoice{
						{label: "按标题", on: pickedChoice == "title", do: func() { pickedChoice = "title" }},
						{label: "按最近阅读", on: pickedChoice == "recent", do: func() { pickedChoice = "recent" }},
					}
				})

				var longHov bool
				longBtn := pill("长列表", nil)
				longBtn.OnHover(func(in bool) { longHov = in })
				var many []menuChoice
				for i := 1; i <= 16; i++ {
					name := fmt.Sprintf("第%d话", i)
					many = append(many, menuChoice{label: name, do: func() { pickedChoice = name }})
				}
				a.choiceMenu("long", longBtn, s.AnchorTopLeft, "章节菜单", popSource{glass: true, hovered: &longHov}, many)
			})
			a.menuView(0, 0)
			a.closePromptView()
		})
		a.toastView()
	}, 720, 560)
	tt.SetLocale("zh-CN")
	tt.Frame()

	// 1. Opening a context menu with the mouse does not preselect an item. Press an arrow key twice, then Enter to run the second item.
	if err := tt.RightClick("目标行"); err != nil {
		t.Fatalf("Right-clicking the target row: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("第一项") || !tt.HasText("危险项") {
		t.Fatalf("Context menu did not appear: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if pickedMenu != "danger" || a.menu != nil {
		t.Fatalf("Menu action result: pickedMenu=%q menu=%v", pickedMenu, a.menu)
	}

	settle := func() {
		for range 35 {
			tt.Advance(16 * time.Millisecond)
		}
	}
	// 2. Click to expand the morphing menu, then select an item and close it.
	if err := tt.Click("排序方式"); err != nil {
		t.Fatalf("Clicking Sort by: %v", err)
	}
	settle()
	if !tt.HasText("按最近阅读") {
		t.Fatalf("Sort menu did not open: %q", tt.Texts())
	}
	if err := tt.Click("按最近阅读"); err != nil {
		t.Fatalf("Clicking Most Recently Read: %v", err)
	}
	settle()
	if pickedChoice != "recent" {
		t.Fatalf("Selected sort option: %q", pickedChoice)
	}

	// 3. Filter a long searchable menu and select with Enter.
	if err := tt.Click("长列表"); err != nil {
		t.Fatalf("Clicking the long list: %v (sort open=%v closed=%v)", err, a.menus["sort"].open, a.menus["sort"].motion.closed())
	}
	settle()
	typeKeys(tt, "12")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settle()
	if pickedChoice != "第12话" {
		t.Fatalf("Selection from searching the long menu: %q", pickedChoice)
	}

	// 4. Toast: normal and failure feedback with a dismiss button.
	a.say("保存成功")
	a.fail("网络断开")
	touch()
	tt.Frame()
	tt.Advance(180 * time.Millisecond)
	// While only the icon is visible, the not-yet-expanded dismiss button must not capture clicks.
	if err := tt.Click(m.LibraryCloseNotice()); err == nil {
		t.Fatal("Close button could already be clicked while only the icon was visible")
	}
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("保存成功") || !tt.HasText("网络断开") {
		t.Fatalf("Notice did not appear: %q", tt.Texts())
	}
	if err := tt.Click(m.LibraryCloseNotice()); err != nil {
		t.Fatalf("Dismissing the failure notice: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if tt.HasText("网络断开") {
		t.Fatal("Failure notice remained after dismissal")
	}

	// 5. Select Quit in the close confirmation dialog and confirm.
	a.closeAsk = &closeAsk{pick: "tray", open: true}
	touch()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(m.CloseWindowPrompt()) {
		t.Fatalf("Exit confirmation dialog did not appear: %q", tt.Texts())
	}
	if err := tt.Click(m.CloseQuitSukimi()); err != nil {
		t.Fatalf("Selecting Quit: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click(m.AppTrayQuit()); err != nil {
		t.Fatalf("Clicking the Quit button: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if quitCalled != 1 || a.cfg.OnClose != "quit" || a.closeAsk != nil {
		t.Fatalf("Exit confirmation result: quit=%d onClose=%q ask=%v", quitCalled, a.cfg.OnClose, a.closeAsk)
	}

	pilotReports(t, tt)
}
