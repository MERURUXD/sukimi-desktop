package app

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestA11yLandmarksAndCurrentPage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 4
	h.connect()
	h.until("library loaded", func() bool { return len(h.a.mangas) == 4 && h.tt.HasText("虚构作品 1") })
	h.settle()

	// Main content, navigation, and search landmarks must all be present in the main window tree (verified via both AccessAll() and AccessByRole()).
	var hasMain, hasNav, hasSearch bool
	for _, n := range h.tt.AccessAll() {
		switch n.Role {
		case ui.RoleMain:
			if n.Name == zh.NavMainContent() {
				hasMain = true
			}
		case ui.RoleNavigation:
			if n.Name == zh.NavNavigation() {
				hasNav = true
			}
		case ui.RoleSearch:
			if n.Name == zh.NavSearchAll() {
				hasSearch = true
			}
		}
	}
	if !hasMain || !hasNav || !hasSearch {
		t.Errorf("AccessAll() tree landmarks missing: main=%v nav=%v search=%v", hasMain, hasNav, hasSearch)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleMain, zh.NavMainContent()); !ok {
		t.Errorf("main window missing RoleMain landmark %q", zh.NavMainContent())
	}
	navInfo, ok := h.tt.AccessByRole(ui.RoleNavigation, zh.NavNavigation())
	if !ok {
		t.Errorf("main window missing RoleNavigation landmark %q", zh.NavNavigation())
	} else if navInfo.Role != ui.RoleNavigation {
		t.Errorf("navigation landmark role = %v, want RoleNavigation", navInfo.Role)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleSearch, zh.NavSearchAll()); !ok {
		t.Errorf("main window missing RoleSearch landmark %q", zh.NavSearchAll())
	}
	// Sidebar must keep its native RoleTree inside RoleNavigation so tree keyboard navigation is preserved.
	if _, ok := h.tt.AccessByRole(ui.RoleTree, zh.NavNavigation()); !ok {
		t.Errorf("sidebar lost native RoleTree %q", zh.NavNavigation())
	}

	// Active nav item reports CurrentPage; inactive items report CurrentNone.
	libItem, ok := h.tt.AccessByRole(ui.RoleTreeItem, zh.NavLibrary())
	if !ok {
		t.Fatalf("library nav item %q not found", zh.NavLibrary())
	}
	if libItem.Current != ui.CurrentPage {
		t.Errorf("active library nav item Current = %v, want CurrentPage", libItem.Current)
	}
	homeItem, ok := h.tt.AccessByRole(ui.RoleTreeItem, zh.NavHome())
	if !ok {
		t.Fatalf("home nav item %q not found", zh.NavHome())
	}
	if homeItem.Current != ui.CurrentNone {
		t.Errorf("inactive home nav item Current = %v, want CurrentNone", homeItem.Current)
	}

	// Library multi-select toolbar button exposes RoleToggleButton and updates Checked reactively.
	if multi, ok := h.tt.AccessByRole(ui.RoleToggleButton, zh.LibraryMultiSelect()); !ok || multi.Checked {
		t.Errorf("library multi-select toggle before click = (%+v, %v), want RoleToggleButton Checked=false", multi, ok)
	}
	h.click(zh.LibraryMultiSelect())
	h.until("picking enabled", func() bool { return h.a.picking })
	h.settle()
	if multi, ok := h.tt.AccessByRole(ui.RoleToggleButton, zh.LibraryMultiSelect()); !ok || !multi.Checked {
		t.Errorf("library multi-select toggle after click = (%+v, %v), want RoleToggleButton Checked=true", multi, ok)
	}
	h.click(zh.LibraryMultiSelect())
	h.until("picking disabled", func() bool { return !h.a.picking })
	h.settle()

	// Switching section updates CurrentPage reactively.
	h.click(zh.NavHistory())
	h.until("history section", func() bool { return h.a.section == sectionHistory })
	h.settle()
	if histItem, ok := h.tt.AccessByRole(ui.RoleTreeItem, zh.NavHistory()); !ok || histItem.Current != ui.CurrentPage {
		t.Errorf("active history nav item = (%+v, %v), want CurrentPage", histItem, ok)
	}
	if libItem, ok := h.tt.AccessByRole(ui.RoleTreeItem, zh.NavLibrary()); !ok || libItem.Current != ui.CurrentNone {
		t.Errorf("inactive library nav item after switch = (%+v, %v), want CurrentNone", libItem, ok)
	}

	// Settings sidebar also exposes RoleNavigation and CurrentPage on active settings tab.
	h.openSettings(zh.SettingsTabGeneral())
	h.settle()
	if _, ok := h.tt.AccessByRole(ui.RoleNavigation, zh.NavSettingsTabs()); !ok {
		t.Errorf("settings view missing RoleNavigation landmark %q", zh.NavSettingsTabs())
	}
	if genTab, ok := h.tt.AccessByRole(ui.RoleTreeItem, zh.SettingsTabGeneral()); !ok || genTab.Current != ui.CurrentPage {
		t.Errorf("active settings tab %q = (%+v, %v), want CurrentPage", zh.SettingsTabGeneral(), genTab, ok)
	}
}

func TestA11ySharedHeadingsAndSettingsRegion(t *testing.T) {
	// 1. navGroup in main sidebar exposes RoleHeading level 2.
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 2
	h.connect()
	h.until("library loaded", func() bool { return len(h.a.mangas) == 2 })
	h.settle()

	readingGroup := zh.CommonSectionGroup(zh.NavReadingGroup())
	if hd, ok := h.tt.AccessByRole(ui.RoleHeading, readingGroup); !ok || hd.Level != 2 {
		t.Errorf("navGroup %q = (%+v, %v), want RoleHeading with Level=2", readingGroup, hd, ok)
	}

	// 2. sectionHead, settingsLiveSection (RoleHeading + RoleRegion), and settingsLinkLive (live Value).
	liveVal := ui.NewSignal("当前值 A")
	tt := ui.NewTesterWith(func() {
		themeScope(func() {
			ui.Column().Style(style.Padding(16)).Children(func() {
				sectionHead("推荐分区", "3", nil)
				settingsLiveSection("显示设置", nil, nil, func() {
					settingsLinkLive("link-live", "外观模式", "调整界面主题", liveVal.Get, func() {})
				})
			})
		})
	}, 640, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
	})
	t.Cleanup(tt.Close)
	tt.Frame()

	secHeadName := zh.CommonSectionGroup("推荐分区")
	if hd, ok := tt.AccessByRole(ui.RoleHeading, secHeadName); !ok || hd.Level != 2 {
		t.Errorf("sectionHead %q = (%+v, %v), want RoleHeading with Level=2", secHeadName, hd, ok)
	}

	settingsHeadName := zh.CommonSectionGroup("显示设置")
	if hd, ok := tt.AccessByRole(ui.RoleHeading, settingsHeadName); !ok || hd.Level != 2 {
		t.Errorf("settingsLiveSection heading %q = (%+v, %v), want RoleHeading with Level=2", settingsHeadName, hd, ok)
	}
	if reg, ok := tt.AccessByRole(ui.RoleRegion, settingsHeadName); !ok {
		t.Errorf("settingsLiveSection missing RoleRegion labelled by %q", settingsHeadName)
	} else if reg.Name != settingsHeadName {
		t.Errorf("settingsLiveSection region name = %q, want %q", reg.Name, settingsHeadName)
	}

	if link, ok := tt.AccessByRole(ui.RoleButton, "外观模式"); !ok {
		t.Fatalf("settingsLinkLive button not found")
	} else if link.Value != "当前值 A" {
		t.Errorf("settingsLinkLive Value = %q, want %q", link.Value, "当前值 A")
	}
	liveVal.Set("当前值 B")
	tt.Frame()
	if link, ok := tt.AccessByRole(ui.RoleButton, "外观模式"); !ok || link.Value != "当前值 B" {
		t.Errorf("settingsLinkLive updated Value = (%q, %v), want %q", link.Value, ok, "当前值 B")
	}
}

func TestA11yMorphAndContextMenus(t *testing.T) {
	// 1. Morph menu trigger (HasPopup + Expanded) and items (RoleMenu, RoleMenuItem, RoleMenuItemCheckBox).
	a := &app{}
	tt := ui.NewTesterWith(func() {
		themeScope(func() {
			ui.Column().Style(style.Padding(24)).Children(func() {
				b := kitButton("排序方式", kitButtonOpts{Variant: btnSecondary, Size: sizeSM})
				a.choiceMenu("test-sort", b, style.AnchorTopLeft, "排序方式", popSource{}, []menuChoice{
					{label: "按标题", checkable: true, on: true},
					{label: "按更新时间", checkable: true, on: false},
					{label: "管理排序"},
				})
			})
			a.menuView(640, 480)
		})
	}, 640, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
	})
	t.Cleanup(tt.Close)
	tt.Frame()

	trig, ok := tt.AccessByRole(ui.RoleButton, "排序方式")
	if !ok {
		t.Fatalf("morph menu trigger not found")
	}
	if trig.HasPopup != ui.PopupMenu {
		t.Errorf("morph menu trigger HasPopup = %v, want PopupMenu", trig.HasPopup)
	}
	if trig.Expanded {
		t.Errorf("closed morph menu trigger Expanded = true, want false")
	}

	if err := tt.Click("排序方式"); err != nil {
		t.Fatalf("click morph menu trigger: %v", err)
	}
	tt.Frame()

	if trig, ok := tt.AccessByRole(ui.RoleButton, "排序方式"); !ok || !trig.Expanded {
		t.Errorf("open morph menu trigger = (%+v, %v), want Expanded=true", trig, ok)
	}
	if _, ok := tt.AccessByRole(ui.RoleMenu, "排序方式"); !ok {
		t.Errorf("open morph menu missing RoleMenu %q", "排序方式")
	}
	if checked, ok := tt.AccessByRole(ui.RoleMenuItemCheckBox, "按标题"); !ok || !checked.Checked {
		t.Errorf("checked morph menu item = (%+v, %v), want RoleMenuItemCheckBox Checked=true", checked, ok)
	}
	if unchecked, ok := tt.AccessByRole(ui.RoleMenuItemCheckBox, "按更新时间"); !ok || unchecked.Checked {
		t.Errorf("unchecked checkable morph menu item = (%+v, %v), want RoleMenuItemCheckBox Checked=false", unchecked, ok)
	}
	if action, ok := tt.AccessByRole(ui.RoleMenuItem, "管理排序"); !ok || action.Checked {
		t.Errorf("plain action morph menu item = (%+v, %v), want RoleMenuItem Checked=false", action, ok)
	}

	// Close morph menu and verify Expanded returns to false.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if trig, ok := tt.AccessByRole(ui.RoleButton, "排序方式"); !ok || trig.Expanded {
		t.Errorf("re-closed morph menu trigger = (%+v, %v), want Expanded=false", trig, ok)
	}

	// 2. Context menu (popPanel) items and submenu trigger (HasPopup + Expanded).
	act(func() {
		a.setMenu(&popMenu{
			key:   "ctx-test",
			x:     40,
			y:     40,
			label: "作品操作",
			items: []menuItem{
				{label: "标为已读", checkable: true, on: true},
				{label: "标记 NSFW", checkable: true, on: false},
				{label: "立即下载"},
				{label: "更多选项", sub: []menuItem{{label: "子菜单项"}}},
			},
		})
	})()
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleMenu, "作品操作"); !ok {
		t.Errorf("context menu missing RoleMenu %q", "作品操作")
	}
	if checked, ok := tt.AccessByRole(ui.RoleMenuItemCheckBox, "标为已读"); !ok || !checked.Checked {
		t.Errorf("context menu checked item = (%+v, %v), want RoleMenuItemCheckBox Checked=true", checked, ok)
	}
	if unchecked, ok := tt.AccessByRole(ui.RoleMenuItemCheckBox, "标记 NSFW"); !ok || unchecked.Checked {
		t.Errorf("context menu unchecked toggle item = (%+v, %v), want RoleMenuItemCheckBox Checked=false", unchecked, ok)
	}
	if plain, ok := tt.AccessByRole(ui.RoleMenuItem, "立即下载"); !ok {
		t.Errorf("context menu plain item missing RoleMenuItem %q", "立即下载")
	} else if plain.HasPopup != ui.PopupNone {
		t.Errorf("context menu plain item HasPopup = %v, want PopupNone", plain.HasPopup)
	}
	subTrig, ok := tt.AccessByRole(ui.RoleMenuItem, "更多选项")
	if !ok {
		t.Fatalf("context menu submenu trigger missing RoleMenuItem %q", "更多选项")
	}
	if subTrig.HasPopup != ui.PopupMenu {
		t.Errorf("submenu trigger HasPopup = %v, want PopupMenu", subTrig.HasPopup)
	}
	if subTrig.Expanded {
		t.Errorf("closed submenu trigger Expanded = true, want false")
	}

	// Open the submenu via click and verify Expanded=true and child RoleMenuItem.
	if err := tt.Click("更多选项"); err != nil {
		t.Fatalf("click submenu trigger: %v", err)
	}
	tt.Frame()
	if subTrig, ok := tt.AccessByRole(ui.RoleMenuItem, "更多选项"); !ok || !subTrig.Expanded {
		t.Errorf("open submenu trigger = (%+v, %v), want Expanded=true", subTrig, ok)
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "子菜单项"); !ok {
		t.Errorf("submenu child item missing RoleMenuItem %q", "子菜单项")
	}
}

func TestA11yMenuBarPopoverSemantics(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	bar, _ := menuBarTester(h)
	act(h.a.mbOpened)()
	barUntil(h, bar, "menu bar shows downloads", func() bool {
		return bar.HasText("虚构作品 1") && bar.HasText(zh.MenuBarDownloading(5))
	})

	if _, ok := bar.AccessByRole(ui.RoleGroup, "Sukimi"); !ok {
		t.Errorf("menuBarView root missing RoleGroup %q", "Sukimi")
	}
	if _, ok := bar.AccessByRole(ui.RoleMenu, "Sukimi"); !ok {
		t.Errorf("menuBarView actions missing RoleMenu %q", "Sukimi")
	}
	if _, ok := bar.AccessByRole(ui.RoleMenu, zh.MenuBarRecent()); !ok {
		t.Errorf("menuBarView recent list missing RoleMenu %q", zh.MenuBarRecent())
	}
	if hd, ok := bar.AccessByRole(ui.RoleHeading, zh.MenuBarRecent()); !ok || hd.Level != 2 {
		t.Errorf("mbHead %q = (%+v, %v), want RoleHeading Level=2", zh.MenuBarRecent(), hd, ok)
	}
	if _, ok := bar.AccessByRole(ui.RoleMenuItem, zh.NavSettings()); !ok {
		t.Errorf("mbRow %q missing RoleMenuItem", zh.NavSettings())
	}
	if _, ok := bar.AccessByRole(ui.RoleMenuItem, zh.MenuBarDownloading(5)); !ok {
		t.Errorf("download mbRow %q missing RoleMenuItem", zh.MenuBarDownloading(5))
	}
	prog, ok := bar.AccessByRole(ui.RoleProgress, "")
	if !ok {
		t.Errorf("mbTrack missing RoleProgress in menu bar popover")
	} else {
		_, wantFrac := h.a.mbDownload()
		if prog.Min != 0 || prog.Max != 1 || math.Abs(prog.Now-float64(clamp01(wantFrac))) > 0.02 {
			t.Errorf("mbTrack Range = [%v, %v] now=%v, want [0, 1] now≈%v", prog.Min, prog.Max, prog.Now, wantFrac)
		}
		// Clicking on the sibling progress bar must pass through to the underlying download mbRow.
		bar.ClickAt(ui.Point{X: prog.Bounds.X + prog.Bounds.W/2, Y: prog.Bounds.Y + prog.Bounds.H/2})
		h.until("click on mbTrack opens Downloads", func() bool { return h.a.section == sectionDownload })
	}
}

func TestA11yKitButtonsAndFilterChips(t *testing.T) {
	chipSt := ui.NewSignal(chipOff)
	tt := ui.NewTesterWith(func() {
		themeScope(func() {
			ui.Column().Style(style.Padding(16), style.Gap(8)).Children(func() {
				kitButton("普通操作", kitButtonOpts{Variant: btnSecondary, Size: sizeSM})
				kitButton("高亮非开关", kitButtonOpts{Variant: btnSecondary, Size: sizeSM, On: true})
				kitButton("开关关闭", kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Toggle: true, On: false})
				kitButton("开关开启", kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Toggle: true, On: true})
				kitButton("加载操作", kitButtonOpts{Variant: btnSecondary, Size: sizeSM, Loading: true})
				kitIconButton("图标普通", iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM})
				kitIconButton("图标开关", iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM, Toggle: true, On: true})
				kitIconButton("图标加载", iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM, Loading: true})
				filterChip("已完结", chipSt.Get, chipOpts{})
			})
		})
	}, 480, 480, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
	})
	t.Cleanup(tt.Close)
	tt.Frame()

	// Standard action buttons remain RoleButton and not Busy (even when On=true without Toggle=true).
	if btn, ok := tt.AccessByRole(ui.RoleButton, "普通操作"); !ok {
		t.Errorf("plain kitButton missing RoleButton")
	} else if btn.Busy {
		t.Errorf("plain kitButton unexpectedly Busy=true")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "高亮非开关"); !ok {
		t.Errorf("kitButton with On=true and Toggle=false should remain RoleButton")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "图标普通"); !ok {
		t.Errorf("plain kitIconButton missing RoleButton")
	}

	// Toggle buttons expose RoleToggleButton with Checked reflecting On.
	if btn, ok := tt.AccessByRole(ui.RoleToggleButton, "开关关闭"); !ok || btn.Checked {
		t.Errorf("toggle off kitButton = (%+v, %v), want RoleToggleButton Checked=false", btn, ok)
	}
	if btn, ok := tt.AccessByRole(ui.RoleToggleButton, "开关开启"); !ok || !btn.Checked {
		t.Errorf("toggle on kitButton = (%+v, %v), want RoleToggleButton Checked=true", btn, ok)
	}
	if iconBtn, ok := tt.AccessByRole(ui.RoleToggleButton, "图标开关"); !ok || !iconBtn.Checked {
		t.Errorf("toggle on kitIconButton = (%+v, %v), want RoleToggleButton Checked=true", iconBtn, ok)
	}

	// Loading buttons expose Busy=true.
	if btn, ok := tt.AccessByRole(ui.RoleButton, "加载操作"); !ok || !btn.Busy {
		t.Errorf("loading kitButton = (%+v, %v), want RoleButton Busy=true", btn, ok)
	}
	if iconBtn, ok := tt.AccessByRole(ui.RoleButton, "图标加载"); !ok || !iconBtn.Busy {
		t.Errorf("loading kitIconButton = (%+v, %v), want RoleButton Busy=true", iconBtn, ok)
	}

	// filterChip exposes RoleToggleButton with Checked and Mixed states.
	chip, ok := tt.AccessByRole(ui.RoleToggleButton, "已完结")
	if !ok {
		t.Fatalf("filterChip missing RoleToggleButton (nodes: %v)", accessSummary(tt))
	}
	if chip.Checked || chip.Mixed {
		t.Errorf("chipOff state = (Checked=%v, Mixed=%v), want (false, false)", chip.Checked, chip.Mixed)
	}

	chipSt.Set(chipOn)
	tt.Frame()
	if chip, ok := tt.AccessByRole(ui.RoleToggleButton, "已完结"); !ok || !chip.Checked || chip.Mixed {
		t.Errorf("chipOn state = (%+v, %v), want Checked=true, Mixed=false", chip, ok)
	}

	chipSt.Set(chipExcluded)
	tt.Frame()
	if chip, ok := tt.AccessByRole(ui.RoleToggleButton, "已完结"); !ok || chip.Checked || chip.Mixed {
		t.Errorf("chipExcluded state = (%+v, %v), want Checked=false, Mixed=false", chip, ok)
	}
}

func accessSummary(tt *ui.Tester) string {
	var b strings.Builder
	for _, info := range tt.AccessAll() {
		if info.Name != "" {
			b.WriteString(info.Name)
			b.WriteByte(';')
		}
	}
	return b.String()
}
