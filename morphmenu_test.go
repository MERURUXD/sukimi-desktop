package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 设 SUKIMI_MORPH_ARTIFACTS 可导出中间帧截图。
func TestSortMenuGrowsFromButton(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	// 封面晚到会改掉下面比对的像素：先等它们到齐
	h.until("封面到齐", h.coversLanded)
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
		t.Fatalf("找不到排序菜单；界面文字 %q", h.tt.Texts())
	}
	// 菜单左下角离按钮最远，用于验证菜单从按钮长出而非直接全屏出现
	x, y := int(menu.X+20), int(menu.Y+menu.H-12)
	if early.RGBAAt(x, y) != closed.RGBAAt(x, y) {
		t.Error("刚点开菜单就盖到了离按钮最远的角，没有从按钮里长出来")
	}
	if opened.RGBAAt(x, y) == closed.RGBAAt(x, y) {
		t.Error("菜单长好后没盖住左下角")
	}

	h.tt.Key(0, ui.KeyUp)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if !h.a.shelf.desc || h.a.menus["sort"].open {
		t.Fatalf("回车没选中降序或菜单没关：desc=%v", h.a.shelf.desc)
	}
	h.tt.Advance(200 * time.Millisecond)
	save("closing")
	if h.a.menus["sort"] == nil {
		t.Error("菜单还没缩回按钮就被删了，关的动画放不完")
	}
	h.tt.Advance(time.Second)
	if h.a.menus["sort"] != nil || h.tt.HasText(zh.LibrarySortAdded()) {
		t.Error("菜单缩回按钮后还在")
	}
	if !h.tt.HasText(zh.LibrarySortUpdated()) {
		t.Error("关上后排序按钮不见了")
	}
}

// 选中后按钮因保存禁用时，仍应播完缩回动画。
func TestSettingPickShrinksBackWhileSaving(t *testing.T) {
	heavyTest(t)
	h, _ := serverSettingsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	openSettingsTab(h, "library")
	h.until("自动检查更新", func() bool { return h.tt.HasText(zh.SettingsUpdateEveryHours(12)) })
	h.click(zh.SettingsPickerAria(zh.SettingsCheckFrequency(), zh.SettingsUpdateEveryHours(12)))
	h.tt.Advance(time.Second)
	h.click(zh.SettingsDaily())
	h.tt.Advance(100 * time.Millisecond)
	if h.a.menus["pick-freq"] == nil {
		t.Fatal("选了之后菜单当场没了，没缩回按钮")
	}
	h.tt.Advance(time.Second)
	if len(h.a.menus) != 0 {
		t.Error("缩回按钮后菜单还在")
	}
}

func TestChoiceMenuDroppedWithItsButton(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.click(zh.LibrarySort())
	h.tt.Frame()
	if h.a.menus["sort"] == nil {
		t.Fatal("排序菜单没开")
	}
	h.a.section = sectionHistory
	touch()
	h.tt.Frame()
	h.tt.Frame()
	if len(h.a.menus) != 0 {
		t.Fatal("换了页排序菜单还留着")
	}
	h.a.section = sectionLib
	touch()
	h.tt.Frame()
	if h.tt.HasText(zh.LibrarySortAdded()) {
		t.Error("回到书库排序菜单自己开着")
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
		t.Fatal("排序菜单未打开")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(80 * time.Millisecond)
	if h.a.menus["sort"] == nil || h.a.menus["sort"].motion.closed() {
		t.Fatal("排序菜单关闭中途应仍在播收起动画")
	}
	clickSpot(h, zh.LibrarySort())
	h.tt.Advance(time.Second)
	if h.a.menus["sort"] == nil || !h.a.menus["sort"].open || h.a.menus["sort"].motion.phase != popOpen {
		t.Fatalf("关闭中途重开排序菜单未停稳：%#v", h.a.menus["sort"])
	}
	h.tt.Key(0, ui.KeyUp)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Advance(time.Second)
	if !h.a.shelf.desc || len(h.a.menus) != 0 {
		t.Fatalf("重开后选降序并关闭异常：desc=%v menus=%d", h.a.shelf.desc, len(h.a.menus))
	}
}

// clickSpot 点在名为 label 的控件所在位置。收起中的面板盖在触发按钮上、代它接这一下，
// Tester 的 Click 要求命中的就是按钮本身，这里只能按位置点。
func clickSpot(h *harness, label string) {
	h.t.Helper()
	n, ok := h.tt.AccessNamed(label)
	if !ok {
		h.t.Fatalf("没有 %q", label)
	}
	h.tt.ClickAt(n.Bounds.Center())
}
