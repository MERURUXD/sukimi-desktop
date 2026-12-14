package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// subMenuTester 是一行带二级菜单的右键菜单：「整理」下有两项。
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
		t.Fatalf("鼠标打开的菜单不该预先高亮：%+v", a.menu)
	}
	if tt.HasText("甲") {
		t.Fatal("二级菜单没点就开了")
	}
	if err := tt.Hover("整理"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("甲") || !tt.Checked("乙") {
		t.Fatalf("悬停没展开二级菜单或没打勾：%q", tt.Texts())
	}
	// 移到别的项，过了留存时间才收起二级菜单
	if err := tt.Hover("打开"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(subLeave / 2)
	if !tt.HasText("甲") {
		t.Fatal("指针刚离开就收起了二级菜单")
	}
	tt.Advance(subLeave)
	if tt.HasText("甲") {
		t.Fatal("指针停在别的项上，二级菜单没收起")
	}
	if err := tt.Click("整理"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	// 斜着移向二级菜单时擦过别的项：进了二级菜单就不收，父菜单回到「整理」
	if err := tt.Hover("移除"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Hover("乙"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(2 * subLeave)
	if !tt.HasText("甲") || a.menu.hi != 1 {
		t.Fatalf("进了二级菜单后不该收起，父菜单应高亮「整理」：hi=%d", a.menu.hi)
	}
	if err := tt.Click("甲"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	if *picked != "甲" || a.menu != nil {
		t.Fatalf("点二级菜单的项：picked=%q menu=%v", *picked, a.menu)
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
		t.Fatalf("键盘打开的菜单应高亮第一项：%+v", a.menu)
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyRight)
	tt.Advance(250 * time.Millisecond)
	if a.menu.child == nil || a.menu.child.hi != 0 {
		t.Fatalf("→ 没展开二级菜单或没高亮第一项：%+v", a.menu.child)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Advance(250 * time.Millisecond)
	if a.menu == nil || a.menu.child != nil {
		t.Fatal("← 应只收起二级菜单")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(250 * time.Millisecond)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(150 * time.Millisecond)
	if *picked != "乙" || a.menu != nil {
		t.Fatalf("键盘选二级菜单的第二项：picked=%q menu=%v", *picked, a.menu)
	}
}
