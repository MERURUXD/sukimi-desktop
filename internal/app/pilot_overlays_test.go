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

	// 1. 右键菜单：鼠标打开时不预先高亮，方向键两下到第二项并回车执行
	if err := tt.RightClick("目标行"); err != nil {
		t.Fatalf("右键目标行: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("第一项") || !tt.HasText("危险项") {
		t.Fatalf("右键菜单未显示：%q", tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if pickedMenu != "danger" || a.menu != nil {
		t.Fatalf("菜单执行结果 pickedMenu=%q menu=%v", pickedMenu, a.menu)
	}

	settle := func() {
		for range 35 {
			tt.Advance(16 * time.Millisecond)
		}
	}
	// 2. 变形选择菜单：点击展开、点选项并收起
	if err := tt.Click("排序方式"); err != nil {
		t.Fatalf("点击排序方式: %v", err)
	}
	settle()
	if !tt.HasText("按最近阅读") {
		t.Fatalf("排序菜单未展开：%q", tt.Texts())
	}
	if err := tt.Click("按最近阅读"); err != nil {
		t.Fatalf("点击按最近阅读: %v", err)
	}
	settle()
	if pickedChoice != "recent" {
		t.Fatalf("排序选择结果=%q", pickedChoice)
	}

	// 3. 长菜单带搜索框：输入过滤后回车选中
	if err := tt.Click("长列表"); err != nil {
		t.Fatalf("点击长列表: %v (sort open=%v closed=%v)", err, a.menus["sort"].open, a.menus["sort"].motion.closed())
	}
	settle()
	typeKeys(tt, "12")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settle()
	if pickedChoice != "第12话" {
		t.Fatalf("长菜单搜索选中=%q", pickedChoice)
	}

	// 4. Toast：普通提示与失败提示（带关闭钮）
	a.say("保存成功")
	a.fail("网络断开")
	touch()
	tt.Frame()
	tt.Advance(180 * time.Millisecond)
	// 图标单独出现时，尚未展开的关闭按钮不能截获点击。
	if err := tt.Click(m.LibraryCloseNotice()); err == nil {
		t.Fatal("仅显示图标时关闭按钮已能点击")
	}
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("保存成功") || !tt.HasText("网络断开") {
		t.Fatalf("提示条未显示：%q", tt.Texts())
	}
	if err := tt.Click(m.LibraryCloseNotice()); err != nil {
		t.Fatalf("关闭失败提示: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if tt.HasText("网络断开") {
		t.Fatal("关闭后失败提示仍在")
	}

	// 5. 关闭确认对话框：切到退出并确认
	a.closeAsk = &closeAsk{pick: "tray", open: true}
	touch()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(m.CloseWindowPrompt()) {
		t.Fatalf("关闭确认框未显示：%q", tt.Texts())
	}
	if err := tt.Click(m.CloseQuitSukimi()); err != nil {
		t.Fatalf("选择退出: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click(m.AppTrayQuit()); err != nil {
		t.Fatalf("点击退出按钮: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if quitCalled != 1 || a.cfg.OnClose != "quit" || a.closeAsk != nil {
		t.Fatalf("关闭确认结果 quit=%d onClose=%q ask=%v", quitCalled, a.cfg.OnClose, a.closeAsk)
	}

	pilotReports(t, tt)
}
