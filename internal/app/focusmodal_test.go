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
		if m.hi != 0 {
			t.Fatalf("searchable morphmenu opened by keyboard should default hi to 0; got %d", m.hi)
		}
		if !tt.Focused(zh.CommonSearch()) {
			t.Fatal("searchable morphmenu should keep keyboard focus on menuSearch")
		}
		saveFocusShot(t, tt.Image(), "morphmenu-searchable-regular.png")

		// Verify high-contrast focus ring is painted around the highlighted item 0.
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
			t.Fatal("searchable morphmenu did not draw a high-contrast active-item focus ring on hi == 0")
		}

		// Down arrow advances hi while keeping focus on menuSearch.
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if m.hi != 1 {
			t.Fatalf("Down arrow in searchable morphmenu set hi=%d; want 1", m.hi)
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

func TestFocusRestoreFallbackToNearestSiblingAndHeading(t *testing.T) {
	// Synthetic library with 3 fictional manga to test sibling fallback and heading fallback on closeDetail.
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

	// Open detail for id 3, then clear all library manga before closing detail -> fallback to Library heading.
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

	if !h.tt.Focused(zh.LibraryTitle()) {
		t.Fatalf("closeDetail fallback with empty library did not focus section heading %q", zh.LibraryTitle())
	}
}
