package app

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func saveFocusShot(t *testing.T, img *image.RGBA, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_FOCUS_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

// hasFocusRingAround checks that at least one pixel 1–4 DIP outside the top edge of r differs from the adjacent backdrop color,
// confirming a visible focus ring was painted around the item.
func hasFocusRingAround(img *image.RGBA, r ui.Rect, bg color.RGBA) bool {
	return focusRingPixels(img, r, bg) > 0
}

func focusRingPixels(img *image.RGBA, r ui.Rect, bg color.RGBA) int {
	b := img.Bounds()
	x := int(r.X + r.W/2)
	changed := 0
	for _, dy := range []int{-2, -3} {
		y := int(r.Y) + dy
		if x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y {
			got := img.RGBAAt(x, y)
			if absDiffU8(got.R, bg.R)+absDiffU8(got.G, bg.G)+absDiffU8(got.B, bg.B) > 40 {
				changed++
			}
		}
	}
	return changed
}

func absDiffU8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestHomeSheetModalFocusTrapAndRestore(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()

	// Focus a Home card before opening the widget editor.
	x, y := h.cardCenter(zh.HomeModuleContinue())
	h.tt.ClickAt(ui.Point{X: x, Y: y})
	h.settle()
	if !h.sheetOpen() {
		t.Fatal("widget editor did not open")
	}

	// Tabbing repeatedly must never reach background sidebar or Home cards.
	for i := range 20 {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if h.tt.Focused(zh.NavLibrary()) || h.tt.Focused(zh.NavBrowse()) || h.tt.Focused(zh.HomeModuleWeek()) {
			t.Fatalf("Tab %d escaped modal homeSheet into background control", i)
		}
	}
	for i := range 10 {
		h.tt.Key(ui.Shift, ui.KeyTab)
		h.tt.Frame()
		if h.tt.Focused(zh.NavLibrary()) || h.tt.Focused(zh.NavBrowse()) || h.tt.Focused(zh.HomeModuleWeek()) {
			t.Fatalf("Shift+Tab %d escaped modal homeSheet into background control", i)
		}
	}

	saveFocusShot(t, h.tt.Image(), "homesheet-regular.png")

	// Escape closes the sheet while keeping edit mode intact.
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.sheetOpen() {
		t.Fatal("Escape did not close homeSheet")
	}
}

func TestPopMenuModalTrapRovingFocusAndSubmenu(t *testing.T) {
	a := &app{}
	var chosen string
	var trigger ui.Element
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")), style.Padding(40), style.Gap(16)).Children(func() {
				trigger = ui.Button("打开菜单").OnClick(act(func() {
					a.openMenuAt(trigger, "k1", "操作菜单", []menuItem{
						{label: "第一项操作", do: func() { chosen = "first" }},
						{label: "第二项操作（超长虚构菜单文案用于验证窄窗与长文本布局不会裁切焦点环）", do: func() { chosen = "second" }},
						{label: "更多子菜单", sub: []menuItem{
							{label: "子项甲", do: func() { chosen = "sub-a" }},
							{label: "子项乙", do: func() { chosen = "sub-b" }},
						}},
					}, true)
				}))
				ui.Button("背景按钮")
			})
			a.menuView(1000, 700)
		})
	})
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	// Open menu via keyboard so first item receives focus immediately.
	if err := tt.Focus("打开菜单"); err != nil {
		t.Fatalf("focus trigger: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	if !tt.Focused("第一项操作") {
		t.Fatal("keyboard-opened popPanel did not immediately focus the first item")
	}

	// Verify item focus ring is visible while outer panel shows no focus ring.
	img := tt.Image()
	panel, ok := tt.Find("操作菜单")
	if !ok {
		t.Fatal("could not find menu panel")
	}
	winBG := img.RGBAAt(10, 10)
	if px := focusRingPixels(img, panel, winBG); px != 0 {
		t.Fatalf("outer menu panel unexpectedly drew a focus ring (%d pixels)", px)
	}
	firstRect, ok := tt.Find("第一项操作")
	if !ok {
		t.Fatal("could not find first menu item")
	}
	panelInnerBG := img.RGBAAt(int(panel.X+panel.W/2), int(panel.Y+panel.H-4))
	if !hasFocusRingAround(img, firstRect, panelInnerBG) {
		t.Fatal("focused first menu item did not render a visible focus ring")
	}
	saveFocusShot(t, img, "popmenu-keyboard-regular.png")

	// Tab / Shift+Tab must stay trapped inside the modal menu and never reach 背景按钮.
	for i := range 6 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused("背景按钮") || tt.Focused("打开菜单") {
			t.Fatalf("Tab %d escaped modal popPanel to background control", i)
		}
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if tt.Focused("背景按钮") || tt.Focused("打开菜单") {
		t.Fatal("Shift+Tab escaped modal popPanel to background control")
	}

	// Arrow navigation moves real focus across items and into/out of submenus.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("第二项操作（超长虚构菜单文案用于验证窄窗与长文本布局不会裁切焦点环）") {
		t.Fatal("Down arrow did not move focus to second item")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("更多子菜单") {
		t.Fatal("Down arrow did not move focus to submenu trigger")
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if !tt.Focused("子项甲") {
		t.Fatal("Right arrow did not open submenu and focus its first item")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("子项乙") {
		t.Fatal("Down arrow did not move focus inside submenu")
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if !tt.Focused("更多子菜单") {
		t.Fatal("Left arrow closing submenu did not restore focus to parent trigger item")
	}

	// Escape closes the menu and restores focus to the trigger button.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if a.menu != nil {
		t.Fatal("Escape did not close popPanel")
	}
	if !tt.Focused("打开菜单") {
		t.Fatal("closing popPanel did not restore focus to trigger")
	}
	if chosen != "" {
		t.Fatalf("unexpected item activation: %q", chosen)
	}
}

func TestMorphMenuModalTrapRovingAndSearchableFocus(t *testing.T) {
	// Part 1: Non-searchable morphmenu (roving focus + Tab trap + restore to anchor).
	t.Run("non-searchable", func(t *testing.T) {
		a := &app{}
		var picked string
		tt := newTester(func() {
			themeScope(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")), style.Padding(40), style.Gap(16)).Children(func() {
					btn := ui.Button("排序方式")
					a.choiceMenu("sort-test", btn, style.AnchorTopLeft, "排序选项", popSource{glass: true}, []menuChoice{
						{label: "按标题排序", on: true, do: func() { picked = "title" }},
						{label: "按最近阅读排序", do: func() { picked = "recent" }},
						{label: "按未读章节数量降序排列（超长测试选项文本）", do: func() { picked = "unread" }},
					})
					ui.Button("后台控件")
				})
			})
		})
		setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()

		if err := tt.Focus("排序方式"); err != nil {
			t.Fatalf("focus anchor: %v", err)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)

		if !tt.Focused("按标题排序") {
			t.Fatal("keyboard-opened morphmenu did not immediately focus first item")
		}
		saveFocusShot(t, tt.Image(), "morphmenu-roving-regular.png")

		// Tab / Shift+Tab stay trapped inside morphmenu.
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused("后台控件") {
			t.Fatal("Tab escaped morphmenu to background control")
		}
		tt.Key(ui.Shift, ui.KeyTab)
		tt.Frame()
		if tt.Focused("后台控件") {
			t.Fatal("Shift+Tab escaped morphmenu to background control")
		}

		// Arrow keys rove real focus between items.
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if !tt.Focused("按最近阅读排序") {
			t.Fatal("Down arrow did not move real focus to second morphmenu item")
		}

		// Escape closes and restores focus to anchor.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		if !tt.Focused("排序方式") {
			t.Fatal("Escape closing morphmenu did not restore focus to anchor")
		}
		if picked != "" {
			t.Fatalf("unexpected choice picked: %q", picked)
		}
	})

	// Part 2: Searchable morphmenu (> menuMaxH items) keeps focus on search input, draws high-contrast ring on active item, traps Tab, restores anchor.
	t.Run("searchable", func(t *testing.T) {
		a := &app{}
		items := make([]menuChoice, 15)
		for i := range items {
			label := "虚构分类 " + string(rune('A'+i))
			if i == 0 {
				label = "虚构分类 A（长名称用于验证搜索下拉菜单项焦点环与截断）"
			}
			items[i] = menuChoice{label: label}
		}
		tt := newTester(func() {
			themeScope(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")), style.Padding(40), style.Gap(16)).Children(func() {
					btn := ui.Button("筛选分类")
					a.choiceMenu("cat-search-test", btn, style.AnchorTopLeft, "分类菜单", popSource{glass: true}, items)
					ui.Button("后台控件")
				})
			})
		})
		setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()

		if err := tt.Focus("筛选分类"); err != nil {
			t.Fatalf("focus anchor: %v", err)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)

		m := a.menus["cat-search-test"]
		if m == nil || !m.open {
			t.Fatal("searchable morphmenu did not open")
		}
		if m.hi != -1 {
			t.Fatalf("searchable morphmenu opened by keyboard should not pre-highlight an item before arrow/search; got hi=%d", m.hi)
		}
		if !tt.Focused(zh.CommonSearch()) {
			t.Fatal("searchable morphmenu should keep keyboard focus on menuSearch")
		}

		// Down arrow highlights item 0 with a high-contrast focus ring while keeping focus on menuSearch.
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if m.hi != 0 {
			t.Fatalf("first Down arrow in searchable morphmenu set hi=%d; want 0", m.hi)
		}
		if !tt.Focused(zh.CommonSearch()) {
			t.Fatal("Down arrow in searchable morphmenu moved focus off menuSearch")
		}
		saveFocusShot(t, tt.Image(), "morphmenu-searchable-regular.png")

		// Verify high-contrast focus ring is painted around the keyboard-highlighted item 0.
		img := tt.Image()
		firstItem, ok := tt.Find("虚构分类 A（长名称用于验证搜索下拉菜单项焦点环与截断）")
		if !ok {
			t.Fatal("could not find first searchable item")
		}
		secondItem, ok := tt.Find("虚构分类 B")
		if !ok {
			t.Fatal("could not find second searchable item")
		}
		itemBG := img.RGBAAt(int(secondItem.X+secondItem.W-10), int(secondItem.Y+secondItem.H/2))
		if !hasFocusRingAround(img, firstItem, itemBG) {
			t.Fatal("searchable morphmenu did not draw a high-contrast active-item focus ring on keyboard hi == 0")
		}

		// Hovering another row moves highlight without drawing a focus ring.
		thirdItem, ok := tt.Find("虚构分类 C")
		if !ok {
			t.Fatal("could not find third searchable item")
		}
		tt.MoveTo(ui.Point{X: thirdItem.X + thirdItem.W/2, Y: thirdItem.Y + thirdItem.H/2})
		tt.Frame()
		if m.hi != 2 {
			t.Fatalf("hovering third item set hi=%d; want 2", m.hi)
		}
		hoverImg := tt.Image()
		if hasFocusRingAround(hoverImg, thirdItem, itemBG) {
			t.Fatal("hovering a searchable morphmenu item unexpectedly drew a focus ring")
		}

		// Down arrow advances hi from hovered row with keyboard focus ring again.
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if m.hi != 3 {
			t.Fatalf("Down arrow after hover set hi=%d; want 3", m.hi)
		}
		if !tt.Focused(zh.CommonSearch()) {
			t.Fatal("Down arrow in searchable morphmenu moved focus off menuSearch")
		}

		// Tab stays trapped inside searchable morphmenu.
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if tt.Focused("后台控件") {
			t.Fatal("Tab escaped searchable morphmenu to background control")
		}

		// Escape closes and restores focus to anchor.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		if !tt.Focused("筛选分类") {
			t.Fatal("Escape closing searchable morphmenu did not restore focus to anchor")
		}
	})
}

func TestNarrowWindowAndLongTextMenusNoOverflow(t *testing.T) {
	a := &app{}
	var trigger ui.Element
	tt := ui.NewTester(func() {
		themeScope(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")), style.Padding(16), style.Gap(12)).Children(func() {
				trigger = ui.Button("窄窗触发器").OnClick(act(func() {
					a.openMenuAt(trigger, "narrow", "窄窗长文案菜单", []menuItem{
						{label: "这是一条非常长的虚构菜单项标题用于检验窄窗口下边缘避让与焦点环可见性"},
						{label: "另一条包含长说明的虚构操作选项", hint: "快捷键"},
					}, true)
				}))
			})
			a.menuView(640, 480)
		})
	}, 640, 480)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	if err := tt.Focus("窄窗触发器"); err != nil {
		t.Fatalf("focus trigger: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	panel, ok := tt.Find("窄窗长文案菜单")
	if !ok {
		t.Fatal("narrow menu panel not found")
	}
	if panel.X < 0 || panel.Y < 0 || panel.X+panel.W > 640 || panel.Y+panel.H > 480 {
		t.Fatalf("narrow menu panel overflowed 640x480 viewport: %+v", panel)
	}
	if !tt.Focused("这是一条非常长的虚构菜单项标题用于检验窄窗口下边缘避让与焦点环可见性") {
		t.Fatal("narrow menu did not focus first item on keyboard open")
	}
	saveFocusShot(t, tt.Image(), "popmenu-narrow-longtext.png")
}

func TestCloseDetailAndCloseReaderRestoreFocusWithAndWithoutMotion(t *testing.T) {
	for _, reduce := range []bool{true, false} {
		name := "motion"
		if reduce {
			name = "reduceMotion"
		}
		t.Run(name, func(t *testing.T) {
			h := detailHarness(t, 3)
			setPrefs(h.tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
			h.settle()

			// 1. Open chapter 2 from detail chapter list, then closeReader -> restores focus to chapter 2 row without scroll jump.
			ch2 := h.a.detail.chapters[1].name
			scrollBefore := h.a.detail.list.state().Y()
			h.click(ch2)
			h.until("reader", func() bool { return h.a.screen == screenReader && h.a.reader != nil && len(h.a.reader.pages) > 0 })
			h.tt.Advance(500 * time.Millisecond)

			h.tt.Key(0, ui.KeyEscape)
			h.until("back-to-detail", func() bool { return h.a.screen == screenMain && h.a.detail != nil && h.a.motion == nil })
			h.settle()
			h.tt.Frame()

			if !h.tt.Focused(ch2) {
				t.Fatalf("closeReader (%s) did not restore focus to triggering chapter row %q", name, ch2)
			}
			if gotY := h.a.detail.list.state().Y(); gotY != scrollBefore {
				t.Fatalf("closeReader (%s) unexpectedly scrolled detail list from %v to %v", name, scrollBefore, gotY)
			}

			// 2. Close detail -> restores focus to the triggering library manga card without scroll jump.
			title := h.a.detail.m.title
			h.tt.Key(0, ui.KeyEscape)
			h.until("back-to-library", func() bool { return h.a.detail == nil })
			h.settle()
			h.tt.Frame()

			if !h.tt.Focused(title) {
				t.Fatalf("closeDetail (%s) did not restore focus to triggering library card %q", name, title)
			}
		})
	}
}

func TestFocusRestoreFallbackToNearestSiblingAndControl(t *testing.T) {
	// Synthetic library with 3 fictional manga to test sibling fallback and interactive nav fallback on closeDetail.
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.fake.Chapters = 2
	h.fake.Pages = 2
	for i, title := range []string{"虚构漫画甲", "虚构漫画乙", "虚构漫画丙"} {
		m := apitest.FakeManga(i + 1)
		m.Title = title
		h.fake.SetManga(i+1, m)
	}
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 && h.tt.HasText("虚构漫画乙") })

	// Open detail for the middle manga (id 2), then simulate it being removed from library before closing detail.
	h.click("虚构漫画乙")
	h.until("detail-open", func() bool { return h.a.detail != nil && h.a.detail.m.id == 2 })
	h.settle()

	act(func() {
		h.a.mangas = []*manga{h.a.mangas[0], h.a.mangas[2]}
		h.a.visible = []*manga{h.a.mangas[0], h.a.mangas[1]}
		h.a.libraryRev++
		h.a.closeDetail()
	})()
	h.settle()
	h.tt.Frame()

	// Nearest surviving sibling (id 3, immediately following id 2) should receive focus deterministically.
	if !h.tt.Focused("虚构漫画丙") {
		t.Fatalf("closeDetail fallback did not focus nearest surviving sibling 虚构漫画丙")
	}

	// Open detail for id 3, then clear all library manga before closing detail -> fallback to interactive navigation sidebar (not static heading).
	h.click("虚构漫画丙")
	h.until("detail-3", func() bool { return h.a.detail != nil && h.a.detail.m.id == 3 })
	h.settle()

	act(func() {
		h.a.mangas = nil
		h.a.visible = nil
		h.a.libraryRev++
		h.a.closeDetail()
	})()
	h.settle()
	h.tt.Frame()

	if !h.tt.Focused(zh.NavNavigation()) || !h.a.mainNav.Focused() {
		t.Fatalf("closeDetail fallback with empty library did not focus interactive navigation control %q", zh.NavNavigation())
	}
}

func TestPopMenuOutsideClickPassesThroughAndPointerSubmenu(t *testing.T) {
	a := &app{}
	bgClicks := 0
	var trigger ui.Element
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")), style.Padding(40), style.Gap(16)).Children(func() {
				trigger = ui.Button("打开菜单").OnClick(act(func() {
					a.openMenuAt(trigger, "k-pass", "穿透测试菜单", []menuItem{
						{label: "普通项"},
						{label: "子菜单入口", sub: []menuItem{
							{label: "子项一"},
							{label: "子项二"},
						}},
					}, true)
				}))
				ui.Box().Style(style.Height(220))
				ui.Button("底层按钮").OnClick(act(func() { bgClicks++ }))
			})
			a.menuView(1000, 700)
		})
	})
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	// 1. Open menu via keyboard, move keyboard focus to submenu item, then click it with the mouse:
	// submenu should open in pointer mode (not immediately focus its first child item).
	if err := tt.Focus("打开菜单"); err != nil {
		t.Fatalf("focus trigger: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("子菜单入口") {
		t.Fatal("Down arrow did not focus submenu entry")
	}
	subEntry, ok := tt.Find("子菜单入口")
	if !ok {
		t.Fatal("submenu entry not found")
	}
	tt.ClickAt(ui.Point{X: subEntry.X + subEntry.W/2, Y: subEntry.Y + subEntry.H/2})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if a.menu == nil || a.menu.child == nil {
		t.Fatal("clicking submenu entry did not open submenu")
	}
	if a.menu.child.keyboard || tt.Focused("子项一") {
		t.Fatal("pointer click on keyboard-focused submenu entry unexpectedly opened submenu in keyboard mode")
	}

	// 2. Clicking an outside control closes the menu AND invokes the underlying button in a single click.
	bgRect, ok := tt.Find("底层按钮")
	if !ok {
		t.Fatal("underlying button not found")
	}
	tt.ClickAt(ui.Point{X: bgRect.X + bgRect.W/2, Y: bgRect.Y + bgRect.H/2})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if a.menu != nil {
		t.Fatal("outside click did not dismiss popPanel")
	}
	if bgClicks != 1 {
		t.Fatalf("outside click was swallowed: underlying button clicks=%d, want 1", bgClicks)
	}

	// 3. Pressing on a submenu item, moving out and releasing (without PointerCancel) must clear byPtr
	// so a subsequent Enter opens the submenu in keyboard mode.
	if err := tt.Focus("打开菜单"); err != nil {
		t.Fatalf("refocus trigger: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("子菜单入口") {
		t.Fatal("Down arrow did not focus submenu entry on reopen")
	}
	subEntry, ok = tt.Find("子菜单入口")
	if !ok {
		t.Fatal("submenu entry not found on reopen")
	}
	tt.Press(ui.Point{X: subEntry.X + subEntry.W/2, Y: subEntry.Y + subEntry.H/2}, 0)
	tt.Frame()
	// Let go outside the menu: on a sibling the release would choose it.
	outside := ui.Point{X: 990, Y: 690}
	tt.MoveTo(outside)
	tt.Release(outside)
	tt.MoveTo(ui.Point{X: subEntry.X + subEntry.W/2, Y: subEntry.Y - 12})
	tt.Frame()
	tt.Advance(subLeave + 50*time.Millisecond)
	tt.Frame()
	if a.menu.child != nil {
		t.Fatal("hover-opened submenu did not close after moving to sibling item")
	}
	if err := tt.Focus("子菜单入口"); err != nil {
		t.Fatalf("refocus submenu entry: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if a.menu == nil || a.menu.child == nil {
		t.Fatal("Enter after drag-out release did not open submenu")
	}
	if !a.menu.child.keyboard || !tt.Focused("子项一") {
		t.Fatal("Enter after drag-out release opened submenu in pointer mode instead of keyboard mode")
	}
}

func TestFocusLoopStopsOffMainScreenAndSessionReset(t *testing.T) {
	for _, sc := range []screen{screenOffline, screenLogin, screenConnect, screenSetup, screenReader} {
		a := &app{
			screen:       sc,
			pendingFocus: &focusRequest{key: "reader:home:1"},
		}
		if more := a.applyPendingFocus(); more {
			t.Fatalf("applyPendingFocus on screen %v returned true; want false to stop frame loop", sc)
		}
		if a.pendingFocus != nil {
			t.Fatalf("applyPendingFocus on screen %v did not clear pendingFocus", sc)
		}
	}

	// During an active reader exit animation, applyPendingFocus should keep waiting for screenMain.
	exiting := &app{
		screen:       screenReader,
		motion:       &readerMotion{exit: true},
		pendingFocus: &focusRequest{key: "reader:home:1"},
	}
	if more := exiting.applyPendingFocus(); !more || exiting.pendingFocus == nil {
		t.Fatal("applyPendingFocus should wait while reader exit motion is active")
	}

	// requestReaderFocusRestore should not schedule work when already off screenMain (e.g. offline shelf).
	off := &app{screen: screenOffline, entry: entryKey(entryHome, 1)}
	off.requestReaderFocusRestore()
	if off.pendingFocus != nil {
		t.Fatal("requestReaderFocusRestore scheduled pendingFocus while on screenOffline")
	}

	// resetSession must discard pendingFocus and focusTargets.
	a := &app{
		screen:       screenMain,
		pendingFocus: &focusRequest{key: "detail:lib:1"},
		focusTargets: map[string]focusEntry{"detail:lib:1": {}},
		focusSeq:     map[string]int{"detail:lib": 3},
	}
	a.resetSession()
	if a.pendingFocus != nil || a.focusTargets != nil || a.focusSeq != nil {
		t.Fatal("resetSession did not clear focus restoration state")
	}
}

func TestHomeContinueReaderRestoresFocus(t *testing.T) {
	h := homeHarness(t)
	h.onlyShelves()
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.connect()
	h.until("Home", h.homeLoaded)

	r, ok := h.a.homePage.current()
	if !ok {
		t.Fatal("Home Continue Reading has no current work")
	}
	m := h.a.homeManga(r)
	next := "other"
	if r.Target.Next {
		next = "next"
	}
	label := zh.HomeContinueAction(next, m.title, r.Target.Chapter.Name)
	h.click(label)
	h.until("reader", func() bool { return h.a.screen == screenReader && h.a.reader != nil && len(h.a.reader.pages) > 0 })

	h.tt.Key(0, ui.KeyEscape)
	h.until("back-to-home", func() bool { return h.a.screen == screenMain && h.a.section == sectionHome && h.a.motion == nil })
	h.settle()
	h.tt.Frame()

	if _, hasDoor := h.a.doors[entryKey(entryHome, m.id)]; hasDoor {
		t.Fatalf("Home Continue Reading unexpectedly registered a per-manga door key %q, which would alter reader motion", entryKey(entryHome, m.id))
	}
	if !h.tt.Focused(label) {
		t.Fatalf("closing reader opened from Home Continue Reading did not restore focus to %q", label)
	}
	if h.a.pendingFocus != nil {
		t.Fatal("pendingFocus was not cleared after restoring Home Continue Reading focus")
	}
}

func focusedAccess(tt *ui.Tester) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Focused {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func rectContains(outer, inner ui.Rect) bool {
	if outer.W <= 0 || outer.H <= 0 || inner.W <= 0 || inner.H <= 0 {
		return false
	}
	const eps = 1.5
	return inner.X >= outer.X-eps && inner.Y >= outer.Y-eps &&
		inner.X+inner.W <= outer.X+outer.W+eps && inner.Y+inner.H <= outer.Y+outer.H+eps
}

// hasVisibleFocusRing checks that a focus ring is rendered around r inside panel by comparing
// pixels 1–3 DIP outside each edge of r against adjacent panel pixels further out (6–7 DIP),
// verifying a high-contrast ring accent is visible on at least one edge.
func hasVisibleFocusRing(img *image.RGBA, r, panel ui.Rect) bool {
	b := img.Bounds()
	inBounds := func(x, y int) bool {
		return x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y
	}
	cx := int(r.X + r.W/2)
	cy := int(r.Y + r.H/2)
	// Sample inside-panel backdrop color near the corners of the panel (away from focused edge).
	bg := img.RGBAAt(int(panel.X+4), int(panel.Y+panel.H-4))
	type probe struct {
		rx, ry int // ring pixel (2–3 DIP outside r)
		bx, by int // reference pixel further out or panel bg
	}
	probes := []probe{
		{cx, int(r.Y) - 2, cx, int(r.Y) - 6},
		{cx, int(r.Y) - 3, cx, int(r.Y) - 7},
		{cx, int(r.Y+r.H) + 2, cx, int(r.Y+r.H) + 6},
		{cx, int(r.Y+r.H) + 3, cx, int(r.Y+r.H) + 7},
		{int(r.X) - 2, cy, int(r.X) - 6, cy},
		{int(r.X) - 3, cy, int(r.X) - 7, cy},
		{int(r.X+r.W) + 2, cy, int(r.X+r.W) + 6, cy},
		{int(r.X+r.W) + 3, cy, int(r.X+r.W) + 7, cy},
	}
	for _, p := range probes {
		if !inBounds(p.rx, p.ry) {
			continue
		}
		got := img.RGBAAt(p.rx, p.ry)
		ref := bg
		if inBounds(p.bx, p.by) && float32(p.bx) >= panel.X && float32(p.bx) <= panel.X+panel.W &&
			float32(p.by) >= panel.Y && float32(p.by) <= panel.Y+panel.H {
			ref = img.RGBAAt(p.bx, p.by)
		}
		if absDiffU8(got.R, ref.R)+absDiffU8(got.G, ref.G)+absDiffU8(got.B, ref.B) > 40 {
			return true
		}
		if absDiffU8(got.R, bg.R)+absDiffU8(got.G, bg.G)+absDiffU8(got.B, bg.B) > 40 {
			return true
		}
	}
	return false
}

func assertModalPopoverCycleAndRestore(t *testing.T, tt *ui.Tester, panelLabel, triggerLabel, lastControlLabel string, bgLabels []string, tabCount, shiftTabCount int, shotName string, closeWait func()) {
	t.Helper()
	if shotName != "" {
		saveFocusShot(t, tt.Image(), shotName)
	}
	panelRect, ok := tt.Find(panelLabel)
	if !ok {
		t.Fatalf("popover panel %q not found", panelLabel)
	}
	type focusKey struct {
		name   string
		bounds ui.Rect
	}
	checkedRing := map[focusKey]bool{}
	assertValidFocused := func(step string) ui.AccessInfo {
		t.Helper()
		cur, ok := focusedAccess(tt)
		if !ok {
			t.Fatalf("popover %q %s: no focused node (<none>)", panelLabel, step)
		}
		if cur.Name == "" {
			t.Fatalf("popover %q %s: focus landed on unnamed node (%+v)", panelLabel, step, cur.Bounds)
		}
		if !rectContains(panelRect, cur.Bounds) {
			t.Fatalf("popover %q %s: focus %q (%+v) is outside panel %+v", panelLabel, step, cur.Name, cur.Bounds, panelRect)
		}
		for _, bg := range bgLabels {
			if tt.Focused(bg) {
				t.Fatalf("popover %q %s: focus escaped to background control %q", panelLabel, step, bg)
			}
		}
		// Render and verify the focus ring once per distinct control position so
		// multi-lap Tab/Shift+Tab trap checks do not rasterize the same frame repeatedly.
		key := focusKey{name: cur.Name, bounds: cur.Bounds}
		if !checkedRing[key] {
			if !hasVisibleFocusRing(tt.Image(), cur.Bounds, panelRect) {
				t.Fatalf("popover %q %s: focused control %q (%+v) did not render a visible focus ring", panelLabel, step, cur.Name, cur.Bounds)
			}
			checkedRing[key] = true
		}
		return cur
	}

	// 1. Immediately after open, focus must land on a named control inside the panel with a visible focus ring.
	first := assertValidFocused("initial open")

	// 2. Pressing Shift+Tab from the initial first control must wrap directly to the panel's last focusable control.
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	wrappedLast := assertValidFocused("initial Shift+Tab wrap")
	if lastControlLabel != "" && wrappedLast.Name != lastControlLabel {
		t.Fatalf("popover %q Shift+Tab from initial %q landed on %q; want last control %q", panelLabel, first.Name, wrappedLast.Name, lastControlLabel)
	}
	// Pressing Tab from the last control must wrap cleanly back to the first control.
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	wrappedFirst := assertValidFocused("Tab wrap back to first")
	if wrappedFirst.Name != first.Name {
		t.Fatalf("popover %q Tab from last control %q landed on %q; want first control %q", panelLabel, wrappedLast.Name, wrappedFirst.Name, first.Name)
	}

	// 3. Repeated Tab and Shift+Tab must stay trapped inside the popover panel on named controls with visible focus rings.
	for i := range tabCount {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		assertValidFocused("Tab")
		_ = i
	}
	reachedLastOnShiftTab := false
	for i := range shiftTabCount {
		tt.Key(ui.Shift, ui.KeyTab)
		tt.Frame()
		cur := assertValidFocused("Shift+Tab")
		if lastControlLabel != "" && cur.Name == lastControlLabel {
			reachedLastOnShiftTab = true
		}
		_ = i
	}
	if lastControlLabel != "" && !reachedLastOnShiftTab {
		t.Fatalf("popover %q Shift+Tab (%d presses) never reached last control %q", panelLabel, shiftTabCount, lastControlLabel)
	}

	// 4. Escape closes the popover and restores focus precisely to the triggering button.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if closeWait != nil {
		closeWait()
	}
	tt.Frame()
	if !tt.Focused(triggerLabel) {
		gotName := "<none>"
		if f, ok := focusedAccess(tt); ok {
			gotName = f.Name
		}
		t.Fatalf("Escape closing popover %q did not restore focus to trigger %q (focused=%q)", panelLabel, triggerLabel, gotName)
	}
}

func TestFocusModalReaderSettings(t *testing.T)             { testReaderSettingsFocus(t, false) }
func TestFocusModalReaderSettingsReduceMotion(t *testing.T) { testReaderSettingsFocus(t, true) }

func testReaderSettingsFocus(t *testing.T, reduce bool) {
	t.Helper()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	h.settle()

	if err := h.tt.Focus(zh.ReaderSettings()); err != nil {
		t.Fatalf("focus settings trigger: %v", err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("reader settings open", func() bool { return h.a.reader.pop == popSettings })
	h.tt.Advance(400 * time.Millisecond)
	h.tt.Frame()

	shot := ""
	if reduce {
		shot = "reader-settings-light.png"
	}
	lastLabel := zh.SettingsPickerAria(zh.ReaderFitGroup(), prefValueText(zh, h.a.cfg, []string{"fit"}))
	assertModalPopoverCycleAndRestore(t, h.tt, zh.ReaderSettings(), zh.ReaderSettings(), lastLabel,
		[]string{zh.ReaderBack(), zh.ReaderChapters(), zh.ReaderNextChapter()}, 10, 7, shot,
		func() {
			h.until("reader settings closed", func() bool { return h.a.reader.pop == popNone })
			h.tt.Advance(500 * time.Millisecond)
		})
}

func TestFocusModalReaderChapters(t *testing.T) {
	for _, reduce := range []bool{true, false} {
		name := "motion"
		if reduce {
			name = "reduceMotion"
		}
		t.Run(name, func(t *testing.T) {
			h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
			setPrefs(h.tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
			h.settle()

			if err := h.tt.Focus(zh.ReaderChapters()); err != nil {
				t.Fatalf("focus chapters trigger: %v", err)
			}
			h.tt.Key(0, ui.KeyEnter)
			h.until("chapter menu open", func() bool { return h.a.reader.pop == popChapters })
			h.tt.Advance(400 * time.Millisecond)
			h.tt.Frame()

			shot := ""
			if reduce {
				shot = "reader-chapters-light.png"
			}
			lastChapter := h.a.reader.d.chapters[0].name + " · " + zh.ReaderCurrentReading()
			assertModalPopoverCycleAndRestore(t, h.tt, zh.ReaderChapterMenu(), zh.ReaderChapters(), lastChapter,
				[]string{zh.ReaderBack(), zh.ReaderSettings(), zh.ReaderNextChapter()}, 3, 3, shot,
				func() {
					h.until("chapter menu closed", func() bool { return h.a.reader.pop == popNone })
					h.tt.Advance(500 * time.Millisecond)
				})
		})
	}
}

func TestFocusModalLibraryFilter(t *testing.T)             { testLibraryFilterFocus(t, false) }
func TestFocusModalLibraryFilterReduceMotion(t *testing.T) { testLibraryFilterFocus(t, true) }

func testLibraryFilterFocus(t *testing.T, reduce bool) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 4
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	setPrefs(h.tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	h.settle()

	if err := h.tt.Focus(zh.LibraryFilter()); err != nil {
		t.Fatalf("focus library filter trigger: %v", err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("library filter open", func() bool { return h.a.filterOpen })
	h.tt.Advance(400 * time.Millisecond)
	h.tt.Frame()

	shot := ""
	if reduce {
		shot = "library-filter-light.png"
	}
	assertModalPopoverCycleAndRestore(t, h.tt, zh.LibraryFilterLibrary(), zh.LibraryFilter(), zh.LibraryFilterApply(4),
		[]string{zh.NavLibrary(), zh.NavBrowse()}, 7, 7, shot,
		func() {
			h.until("library filter closed", func() bool { return !h.a.filterOpen })
			h.tt.Advance(500 * time.Millisecond)
		})
}

func TestFocusModalIslandLibraryFilter(t *testing.T) {
	a := &app{cfg: &config{}, nsfwRevealed: true}
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")), style.Padding(40), style.Gap(16)).Children(func() {
				ui.Button("前置背景按钮")
				a.islandFilterButton()
				ui.Button("后置背景按钮")
			})
		})
	})
	defer tt.Close()
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	if err := tt.Focus(zh.LibraryFilter()); err != nil {
		t.Fatalf("focus island library filter: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !a.filterOpen {
		t.Fatal("island library filter did not open")
	}
	// Verify exact forward and reverse Tab sequence with no invisible focusHost stop.
	wantOrder := []string{
		zh.LibraryFilterAll(),
		zh.LibraryFilterCompleted(),
		zh.LibraryFilterDownloaded(),
		zh.LibraryFilterApply(0),
	}
	if cur, ok := focusedAccess(tt); !ok || cur.Name != wantOrder[0] {
		t.Fatalf("island filter initial focus = %q (ok=%v); want %q", cur.Name, ok, wantOrder[0])
	}
	for i := 1; i <= len(wantOrder); i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		want := wantOrder[i%len(wantOrder)]
		if cur, ok := focusedAccess(tt); !ok || cur.Name != want {
			t.Fatalf("island filter forward Tab %d landed on %q (ok=%v); want %q", i, cur.Name, ok, want)
		}
	}
	for i := len(wantOrder) - 1; i >= 0; i-- {
		tt.Key(ui.Shift, ui.KeyTab)
		tt.Frame()
		want := wantOrder[i]
		if cur, ok := focusedAccess(tt); !ok || cur.Name != want {
			t.Fatalf("island filter reverse Shift+Tab landed on %q (ok=%v); want %q", cur.Name, ok, want)
		}
	}
	assertModalPopoverCycleAndRestore(t, tt, zh.LibraryFilterLibrary(), zh.LibraryFilter(), zh.LibraryFilterApply(0),
		[]string{"前置背景按钮", "后置背景按钮"}, 5, 5, "",
		func() {
			tt.Advance(200 * time.Millisecond)
		})
}

func TestFocusModalSourceFilter(t *testing.T)             { testSourceFilterFocus(t, false) }
func TestFocusModalSourceFilterReduceMotion(t *testing.T) { testSourceFilterFocus(t, true) }

func testSourceFilterFocus(t *testing.T, reduce bool) {
	t.Helper()
	h, p := sourcePanelHarness(t)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	// Close first so we test opening via keyboard with ReduceMotion configured and filters already loaded.
	h.tt.Key(0, ui.KeyEscape)
	h.until("source filter closed", func() bool { return !p.filters.editing })
	h.tt.Advance(500 * time.Millisecond)
	h.tt.Frame()

	if err := h.tt.Focus(zh.BrowseFilter()); err != nil {
		t.Fatalf("focus source filter trigger: %v", err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("source filter open", func() bool { return p.filters.editing && p.filters.loaded && h.tt.HasText("顺序") })
	h.tt.Advance(400 * time.Millisecond)
	h.tt.Frame()

	shot := ""
	if reduce {
		shot = "source-filter-light.png"
	}
	assertModalPopoverCycleAndRestore(t, h.tt, zh.BrowseFilterPanel("虚构图源"), zh.BrowseFilter(), zh.BrowseFilterShowResults(),
		[]string{zh.NavLibrary(), zh.NavBrowse()}, 8, 8, shot,
		func() {
			h.until("source filter closed", func() bool { return !p.filters.editing })
			h.tt.Advance(500 * time.Millisecond)
		})
}

func TestFocusModalIslandSourceFilter(t *testing.T) {
	h, p := sourcePanelHarness(t)
	h.tt.Key(0, ui.KeyEscape)
	h.until("source filter closed", func() bool { return !p.filters.editing })
	h.tt.Advance(500 * time.Millisecond)
	// Test islandSourceFilterButton directly with the loaded sourcePage state.
	a := h.a
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")), style.Padding(40), style.Gap(16)).Children(func() {
				a.islandSourceFilterButton(p)
				ui.Button("背景侧栏")
			})
		})
	})
	defer tt.Close()
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	if err := tt.Focus(zh.BrowseFilter()); err != nil {
		t.Fatalf("focus island source filter: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !p.filters.editing {
		t.Fatal("island source filter did not open")
	}
	assertModalPopoverCycleAndRestore(t, tt, zh.BrowseFilterPanel("虚构图源"), zh.BrowseFilter(), zh.BrowseFilterShowResults(),
		[]string{"背景侧栏"}, 8, 8, "",
		func() {
			tt.Advance(200 * time.Millisecond)
		})
}

func TestFocusModalLangPicker(t *testing.T) {
	counts := []langCount{{lang: "zh", n: 8}, {lang: "en", n: 5}, {lang: "ja", n: 3}}
	for _, island := range []bool{false, true} {
		for _, reduce := range []bool{true, false} {
			sub := "main"
			if island {
				sub = "island"
			}
			if reduce {
				sub += "-reduceMotion"
			} else {
				sub += "-motion"
			}
			t.Run(sub, func(t *testing.T) {
				var f langFilter
				tt := newTester(func() {
					themeScope(func() {
						ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#efefef")), style.Padding(40), style.Gap(16)).Children(func() {
							if island {
								langPickerIsland(&f, nil, func() []langCount { return counts })
							} else {
								langPicker(&f, nil, func() []langCount { return counts })
							}
							ui.Button("背景侧栏")
						})
					})
				})
				defer tt.Close()
				setPrefs(tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
				tt.Frame()

				_, text := langPickerLabel(zh, f.current(nil))
				triggerLabel := zh.BrowseLanguageFilter(text)
				if err := tt.Focus(triggerLabel); err != nil {
					t.Fatalf("focus lang picker trigger %q: %v", triggerLabel, err)
				}
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
				tt.Advance(400 * time.Millisecond)
				tt.Frame()
				if !f.open {
					t.Fatal("lang picker did not open")
				}
				shot := ""
				if !island && reduce {
					shot = "lang-picker-light.png"
				}
				assertModalPopoverCycleAndRestore(t, tt, zh.BrowseChooseLanguage(), triggerLabel, zh.BrowseAllLanguages(),
					[]string{"背景侧栏"}, 5, 5, shot,
					func() {
						tt.Advance(500 * time.Millisecond)
					})
			})
		}
	}
}

func TestFocusModalReaderScopeRestoreButton(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()

	// Switch to per-work scope and override DoublePage so Key("restore") mounts.
	act(func() {
		h.a.readerScope = scopeWork
		h.a.setDouble(true)
		h.a.reader.pop = popSettings
	})()
	h.tt.Frame()
	h.tt.Advance(200 * time.Millisecond)
	h.tt.Frame()

	restoreLabel := zh.ReaderPrefRestore(prefValueText(zh, h.a.cfg, []string{"double"}))
	if err := h.tt.Focus(restoreLabel); err != nil {
		t.Fatalf("focus single-row restore button %q: %v", restoreLabel, err)
	}
	h.tt.Frame()
	saveFocusShot(t, h.tt.Image(), "readerscope-restore-before-enter.png")

	// Press Enter to restore global default; restore button unmounts via ui.Show.
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Frame()
	saveFocusShot(t, h.tt.Image(), "readerscope-restore-after-enter.png")

	if h.a.prefsOverridden("double") {
		t.Fatal("single-row restore button did not clear per-work override")
	}
	panelRect, ok := h.tt.Find(zh.ReaderSettings())
	if !ok {
		t.Fatal("reader settings panel not found after restore")
	}
	cur, ok := focusedAccess(h.tt)
	if !ok {
		t.Fatal("focus was lost (<none>) after unmounting single-row restore button")
	}
	if !rectContains(panelRect, cur.Bounds) {
		t.Fatalf("focus after restore (%q %+v) escaped reader settings panel %+v", cur.Name, cur.Bounds, panelRect)
	}
	if cur.Name != zh.ReaderDoublePage() {
		t.Fatalf("focus after restore moved to %q; want same-row control %q", cur.Name, zh.ReaderDoublePage())
	}
}

func TestFocusModalReaderScopeRestoreBackground(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()

	// Set global background to a non-first option ("black"), then override per-work to "white".
	act(func() {
		h.a.cfg.ReaderBg = "black"
		h.a.readerTab = 1
		h.a.readerScope = scopeWork
		h.a.setReaderBg("white")
		h.a.reader.pop = popSettings
	})()
	h.tt.Frame()
	h.tt.Advance(200 * time.Millisecond)
	h.tt.Frame()

	restoreLabel := zh.ReaderPrefRestore(prefValueText(zh, h.a.cfg, []string{"bg"}))
	if err := h.tt.Focus(restoreLabel); err != nil {
		t.Fatalf("focus bg restore button %q: %v", restoreLabel, err)
	}
	h.tt.Frame()

	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.tt.Advance(100 * time.Millisecond)
	h.tt.Frame()

	if h.a.prefsOverridden("bg") {
		t.Fatal("bg restore button did not clear per-work override")
	}
	wantLabel := zh.ReaderBackgroundSwatch(zh.ReaderBackgroundBlack())
	cur, ok := focusedAccess(h.tt)
	if !ok {
		t.Fatal("focus was lost (<none>) after restoring bg swatch")
	}
	if cur.Name != wantLabel {
		t.Fatalf("focus after restoring bg moved to %q; want active global swatch %q", cur.Name, wantLabel)
	}
}

func TestFocusModalOutsideClickPassesThrough(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 4
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()

	// Open Library filter with pointer, then click sidebar Browse: must both close the popover and navigate to Browse.
	h.click(zh.LibraryFilter())
	h.until("library filter open", func() bool { return h.a.filterOpen })
	h.tt.Advance(200 * time.Millisecond)
	h.tt.Frame()

	h.click(zh.NavBrowse())
	h.tt.Frame()
	if h.a.filterOpen {
		t.Fatal("clicking sidebar Browse did not close the library filter popover")
	}
	if h.a.section != sectionBrowse {
		t.Fatalf("clicking sidebar Browse while library filter was open stayed on section %v; want %v", h.a.section, sectionBrowse)
	}
}

func TestFocusModalMouseOpenedPopoversAllowBarAutohide(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()

	// Open settings with mouse and close via Escape -> must not focus toolbar button.
	h.click(zh.ReaderSettings())
	h.until("reader settings open", func() bool { return h.a.reader.pop == popSettings })
	h.tt.Advance(200 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader settings closed", func() bool { return h.a.reader.pop == popNone })
	h.tt.Advance(200 * time.Millisecond)
	if h.tt.Focused(zh.ReaderSettings()) {
		t.Fatal("mouse-opened reader settings unexpectedly restored focus to toolbar button")
	}

	// Open chapters with mouse and pick a chapter with mouse -> must not focus toolbar button.
	h.click(zh.ReaderChapters())
	h.until("chapter menu open", func() bool { return h.a.reader.pop == popChapters })
	h.tt.Advance(200 * time.Millisecond)
	h.click(h.a.reader.d.chapters[1].name)
	h.until("chapter menu closed", func() bool { return h.a.reader.pop == popNone })
	h.tt.Advance(200 * time.Millisecond)
	if h.tt.Focused(zh.ReaderChapters()) {
		t.Fatal("mouse-opened chapter menu unexpectedly restored focus to toolbar button")
	}

	// Moving pointer to center and waiting barIdle must auto-hide the toolbar without needing a click.
	h.tt.MoveTo(ui.Point{X: 600, Y: 400})
	h.tt.Frame()
	h.tt.Advance(barIdle + 100*time.Millisecond)
	h.tt.Frame()
	if _, ok := h.tt.Find(zh.ReaderSettings()); ok {
		t.Fatal("reader toolbar did not auto-hide after mouse-opened popovers closed")
	}
}

// Reopening from the keyboard while the panel is still closing must move focus into the panel, whose content ignores input until it reopens.
func TestFocusModalReopenWhileClosingMovesFocusIn(t *testing.T) {
	open := false
	var motion popMotion
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(40), style.Gap(12)).Children(func() {
				var popBtn ui.Element
				anchor := ui.Button("视觉锚点").OnClick(act(func() { open = !open }))
				popMorph(anchor, &open, &motion, popSource{
					modal:    true,
					focusEnd: func(bool) ui.Element { return popBtn },
				}, sheetR,
					func() ui.Placement { return ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 8} },
					func(p ui.Element) { p.Label("测试浮层").Style(style.Width(200), style.Padding(12)) },
					func() { popBtn = ui.Button("浮层按钮") },
				)
			})
		})
	})
	defer tt.Close()
	setPrefs(tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
	tt.Frame()

	if err := tt.Focus("视觉锚点"); err != nil {
		t.Fatalf("focus anchor: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if !open || !tt.Focused("浮层按钮") {
		t.Fatalf("popover open=%v did not take focus on first open", open)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if open || motion.closed() || !tt.Focused("视觉锚点") {
		t.Fatalf("popover is not mid-close with focus on its anchor: open=%v closed=%v", open, motion.closed())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if !open || !tt.Focused("浮层按钮") {
		got, _ := focusedAccess(tt)
		t.Fatalf("reopening mid-close (open=%v) left focus on %q; want the popover button", open, got.Name)
	}
}

func TestFocusModalInvalidFocusAnchorFallsBack(t *testing.T) {
	open := false
	showFocusAnchor := true
	var motion popMotion
	tt := newTester(func() {
		themeScope(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(40), style.Gap(12)).Children(func() {
				var anchor, focusAnchor, popBtn ui.Element
				anchor = ui.Button("视觉锚点").OnClick(act(func() { open = !open }))
				ui.Show(live(func() bool { return showFocusAnchor }), func() {
					focusAnchor = ui.Button("独立焦点锚点").OnClick(act(func() { open = !open }))
				})
				popMorph(anchor, &open, &motion, popSource{
					modal:       true,
					focusAnchor: focusAnchor,
					focusEnd:    func(bool) ui.Element { return popBtn },
				}, sheetR,
					func() ui.Placement { return ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 8} },
					func(p ui.Element) { p.Label("测试浮层").Style(style.Width(200), style.Padding(12)) },
					func() { popBtn = ui.Button("浮层按钮") },
				)
			})
		})
	})
	defer tt.Close()
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	if err := tt.Focus("独立焦点锚点"); err != nil {
		t.Fatalf("focus focusAnchor: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !open {
		t.Fatal("test popover did not open")
	}

	// Unmount focusAnchor while popover is open; closing via Escape must fall back to anchor.
	act(func() { showFocusAnchor = false })()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !tt.Focused("视觉锚点") {
		got := "<none>"
		if f, ok := focusedAccess(tt); ok {
			got = f.Name
		}
		t.Fatalf("closing popover with invalid focusAnchor did not fall back to anchor (focused=%q)", got)
	}
}

func TestFocusModalReaderSettingsDarkShot(t *testing.T) {
	if os.Getenv("SUKIMI_FOCUS_SHOTS") == "" {
		t.Skip("set SUKIMI_FOCUS_SHOTS to a directory to save screenshots")
	}
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.tt.SetDark(true)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	h.settle()
	if err := h.tt.Focus(zh.ReaderSettings()); err != nil {
		t.Fatalf("focus settings trigger: %v", err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("reader settings open", func() bool { return h.a.reader.pop == popSettings })
	h.tt.Advance(400 * time.Millisecond)
	h.tt.Frame()
	saveFocusShot(t, h.tt.Image(), "reader-settings-dark.png")
}
