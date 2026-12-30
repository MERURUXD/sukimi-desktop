package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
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
	h.click(h.a.librarySortAria(zh))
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
	h.click(h.a.librarySortAria(zh))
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

	h.click(h.a.librarySortAria(zh))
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
	clickSpot(h, h.a.librarySortAria(zh))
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

type morphMenuPerfHarness struct {
	a       *app
	tt      *ui.Tester
	items   func() []menuChoice
	menuKey string
}

func newMorphMenuPerfHarness(tb testing.TB, count int, reduceMotion bool, scale float32, getItems func() []menuChoice) *morphMenuPerfHarness {
	tb.Helper()
	a := &app{
		cfg:          &config{},
		reduceMotion: reduceMotion,
		shell:        shell{locale: func() string { return "zh-Hans" }},
	}
	const triggerLabel = "测试选择菜单"
	const menuLabel = "测试选项列表"
	const menuKey = "perf-choice-menu"
	h := &morphMenuPerfHarness{
		a:       a,
		items:   getItems,
		menuKey: menuKey,
	}
	view := func() {
		ui.Box().Style(s.Width(s.Percent(100)), s.Height(s.Percent(100)), s.Padding(24)).Children(func() {
			var hov bool
			btn := ui.Button(triggerLabel).Style(s.Height(36), s.Padding(0, 14))
			btn.OnHover(func(in bool) { hov = in })
			a.choiceMenuLive(menuKey, btn, s.AnchorTopLeft, menuLabel, popSource{glass: true, hovered: &hov}, func() []menuChoice {
				return h.items()
			})
		})
	}
	tt := ui.NewTesterWith(view, 1280, 800, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: reduceMotion, TextScale: 1},
	})
	tt.SetScale(scale)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if err := tt.Click(triggerLabel); err != nil {
		tb.Fatalf("open choice menu: %v", err)
	}
	tt.Advance(time.Second)
	if m := a.menus[menuKey]; m == nil || !m.open {
		tb.Fatalf("choice menu did not open: %#v", m)
	}
	h.tt = tt
	return h
}

func morphMenuRemakesSince(tt *ui.Tester, since int) (remakes, made int) {
	for _, r := range tt.Remakes()[since:] {
		if r.Remade() && strings.Contains(r.At, "morphmenu.go") {
			remakes++
			made += r.Made
		}
	}
	return remakes, made
}

func makeFakeMenuChoices(count int, onIdx int, gen int, picked *int) []menuChoice {
	items := make([]menuChoice, count)
	for i := range count {
		idx := i
		items[i] = menuChoice{
			label: fmt.Sprintf("虚构选项 %02d", i+1),
			hint:  fmt.Sprintf("%d 项", i+1),
			on:    i == onIdx,
			gap:   i == 6 || i == 14,
			do: func() {
				if picked != nil {
					*picked = gen*1000 + idx
				}
			},
		}
	}
	return items
}

func TestMorphMenuKeyedListNoRemakeOnIdleTouch(t *testing.T) {
	t.Run("24_items_idle_touch_and_mutations", func(t *testing.T) {
		onIdx := 2
		gen := 1
		picked := -1
		var extraIcon *ui.SVG
		extraDanger := false
		extraGap := false
		extraHint := "1 项"
		extraLabel := "虚构选项 01"
		empty := false

		getItems := func() []menuChoice {
			if empty {
				return nil
			}
			items := makeFakeMenuChoices(24, onIdx, gen, &picked)
			items[0].label = extraLabel
			items[0].hint = extraHint
			items[0].icon = extraIcon
			items[0].danger = extraDanger
			items[0].gap = extraGap
			return items
		}

		h := newMorphMenuPerfHarness(t, 24, false, 2, getItems)
		defer h.tt.Close()

		// Hover an item before idle touch() to verify hover/highlight is not reset.
		if err := h.tt.Hover("虚构选项 03"); err != nil {
			t.Fatalf("hover item 03: %v", err)
		}
		h.tt.Frame()
		m := h.a.menus[h.menuKey]
		if m.hi != 2 {
			t.Fatalf("expected hover highlight index 2, got %d", m.hi)
		}

		// 1. 60 frames of unrelated touch() must not remake the morphmenu item list.
		before := len(h.tt.Remakes())
		for range 60 {
			touch()
			h.tt.Frame()
		}
		if remakes, made := morphMenuRemakesSince(h.tt, before); remakes != 0 || made != 0 {
			t.Errorf("idle touch (24 items, 60 frames): morphmenu remakes=%d made=%d, want 0 and 0", remakes, made)
		}
		if m.hi != 2 {
			t.Errorf("idle touch reset highlight index: got %d, want 2", m.hi)
		}

		// 2. Fresh closure with identical visible fields must not remake, yet clicking must run the latest closure.
		gen = 42
		before = len(h.tt.Remakes())
		touch()
		h.tt.Frame()
		if remakes, made := morphMenuRemakesSince(h.tt, before); remakes != 0 || made != 0 {
			t.Errorf("fresh closure with unchanged fields: morphmenu remakes=%d made=%d, want 0 and 0", remakes, made)
		}

		// 3. Visible state changes must rebuild immediately.
		assertRebuild := func(name string, mutate func(), check func()) {
			t.Helper()
			before := len(h.tt.Remakes())
			act(mutate)()
			h.tt.Frame()
			if remakes, _ := morphMenuRemakesSince(h.tt, before); remakes == 0 {
				t.Errorf("%s: expected morphmenu list remake, got 0", name)
			}
			if check != nil {
				check()
			}
		}

		assertRebuild("checked_change", func() { onIdx = 4 }, func() {
			if !h.tt.Checked("虚构选项 05") || h.tt.Checked("虚构选项 03") {
				t.Errorf("checked state did not update: 05=%v 03=%v", h.tt.Checked("虚构选项 05"), h.tt.Checked("虚构选项 03"))
			}
		})
		assertRebuild("label_change", func() { extraLabel = "虚构改名 01" }, func() {
			if !h.tt.HasText("虚构改名 01") {
				t.Errorf("updated label not visible")
			}
		})
		assertRebuild("hint_change", func() { extraHint = "99 项" }, func() {
			if !h.tt.HasText("99 项") {
				t.Errorf("updated hint not visible")
			}
		})
		assertRebuild("icon_change", func() { extraIcon = iconCheck }, nil)
		assertRebuild("danger_change", func() { extraDanger = true }, nil)
		assertRebuild("gap_change", func() { extraGap = true }, nil)

		// 4. Empty list and recovery.
		assertRebuild("empty_list", func() { empty = true }, func() {
			if !h.tt.HasText(zh.CommonNoMatch("")) {
				t.Errorf("empty list did not show no-match message; texts=%q", h.tt.Texts())
			}
		})
		assertRebuild("recover_from_empty", func() { empty = false }, func() {
			if !h.tt.HasText("虚构改名 01") {
				t.Errorf("items did not reappear after recovering from empty list")
			}
		})

		// 5. Search query filtering, no-match branch, and recovery.
		if err := h.tt.Focus(zh.CommonSearch()); err != nil {
			t.Fatalf("focus search: %v", err)
		}
		typeKeys(h.tt, "12")
		h.tt.Frame()
		if !h.tt.HasText("虚构选项 12") || h.tt.HasText("虚构选项 05") {
			t.Errorf("query '12' did not filter items; texts=%q", h.tt.Texts())
		}
		typeKeys(h.tt, "zzz")
		h.tt.Frame()
		if !h.tt.HasText(zh.CommonNoMatch("12zzz")) {
			t.Errorf("unmatched query did not show no-match text; texts=%q", h.tt.Texts())
		}
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if m.query != "" || !h.tt.HasText("虚构改名 01") {
			t.Errorf("clearing search did not recover full list: query=%q", m.query)
		}

		// 6. Click item 0 and verify the latest closure (gen=42) executed.
		gen = 77
		before = len(h.tt.Remakes())
		touch()
		h.tt.Frame()
		if remakes, _ := morphMenuRemakesSince(h.tt, before); remakes != 0 {
			t.Errorf("closure-only refresh before click: got %d remakes, want 0", remakes)
		}
		if err := h.tt.Click("虚构改名 01"); err != nil {
			t.Fatalf("click item 0: %v", err)
		}
		h.tt.Frame()
		if picked != 77000 {
			t.Errorf("click ran stale closure: picked=%d, want 77000", picked)
		}
		if untracked := h.tt.Untracked(); len(untracked) > 0 {
			t.Errorf("unexpected untracked reactive reads: %v", untracked)
		}
	})

	t.Run("short_menu_preserves_keyboard_focus_on_idle_touch", func(t *testing.T) {
		picked := -1
		a := &app{
			cfg:   &config{},
			shell: shell{locale: func() string { return "zh-Hans" }},
		}
		const triggerLabel = "短菜单触发器"
		const menuKey = "short-choice-menu"
		view := func() {
			ui.Box().Style(s.Width(s.Percent(100)), s.Height(s.Percent(100)), s.Padding(24)).Children(func() {
				var hov bool
				btn := ui.Button(triggerLabel).Style(s.Height(36), s.Padding(0, 14))
				btn.OnHover(func(in bool) { hov = in })
				a.choiceMenuLive(menuKey, btn, s.AnchorTopLeft, "短菜单列表", popSource{glass: true, hovered: &hov}, func() []menuChoice {
					return makeFakeMenuChoices(6, 0, 1, &picked)
				})
			})
		}
		tt := ui.NewTesterWith(view, 1280, 800, ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 1},
		})
		defer tt.Close()
		tt.SetScale(2)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		if err := tt.Focus(triggerLabel); err != nil {
			t.Fatalf("focus trigger: %v", err)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		if !tt.Focused("虚构选项 01") {
			t.Fatalf("expected item 01 focused on keyboard open")
		}
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if !tt.Focused("虚构选项 02") {
			t.Fatalf("expected item 02 focused before idle touch; hi=%d", a.menus[menuKey].hi)
		}
		before := len(tt.Remakes())
		for range 30 {
			touch()
			tt.Frame()
		}
		if remakes, made := morphMenuRemakesSince(tt, before); remakes != 0 || made != 0 {
			t.Errorf("short menu idle touch: morphmenu remakes=%d made=%d, want 0 and 0", remakes, made)
		}
		if !tt.Focused("虚构选项 02") {
			t.Errorf("keyboard focus was lost after idle touch")
		}
	})

	t.Run("reduce_motion_true", func(t *testing.T) {
		onIdx := 1
		picked := -1
		getItems := func() []menuChoice {
			return makeFakeMenuChoices(24, onIdx, 5, &picked)
		}
		h := newMorphMenuPerfHarness(t, 24, true, 2, getItems)
		defer h.tt.Close()

		before := len(h.tt.Remakes())
		for range 60 {
			touch()
			h.tt.Frame()
		}
		if remakes, made := morphMenuRemakesSince(h.tt, before); remakes != 0 || made != 0 {
			t.Errorf("ReduceMotion idle touch: morphmenu remakes=%d made=%d, want 0 and 0", remakes, made)
		}
		act(func() { onIdx = 3 })()
		h.tt.Frame()
		if !h.tt.Checked("虚构选项 04") {
			t.Errorf("ReduceMotion checked update failed")
		}
		if err := h.tt.Click("虚构选项 04"); err != nil {
			t.Fatalf("ReduceMotion click item 04: %v", err)
		}
		h.tt.Advance(time.Second)
		if picked != 5003 {
			t.Errorf("ReduceMotion click callback mismatch: got %d, want 5003", picked)
		}
		if len(h.a.menus) != 0 {
			t.Errorf("ReduceMotion menu did not close cleanly: menus=%d", len(h.a.menus))
		}
	})
}

func BenchmarkMorphMenuIdleTouchOffscreen(b *testing.B) {
	const itemCount = 24
	const framesPerRound = 60
	const rounds = 3

	var totalRemakes, menuRemakes int
	var totalMade, menuMade int
	var totalAlloc, totalMallocs uint64
	durations := make([]time.Duration, 0, rounds*framesPerRound)

	for range rounds {
		picked := -1
		h := newMorphMenuPerfHarness(b, itemCount, false, 2, func() []menuChoice {
			return makeFakeMenuChoices(itemCount, 2, 1, &picked)
		})
		beforeRemakes := len(h.tt.Remakes())
		beforeMade := h.tt.Stats().Made

		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)

		for range framesPerRound {
			t0 := time.Now()
			touch()
			h.tt.Frame()
			durations = append(durations, time.Since(t0))
		}

		runtime.ReadMemStats(&m1)
		totalRemakes += countRemakesSince(h.tt, beforeRemakes)
		mr, mm := morphMenuRemakesSince(h.tt, beforeRemakes)
		menuRemakes += mr
		menuMade += mm
		totalMade += h.tt.Stats().Made - beforeMade
		if m1.TotalAlloc >= m0.TotalAlloc {
			totalAlloc += m1.TotalAlloc - m0.TotalAlloc
		}
		if m1.Mallocs >= m0.Mallocs {
			totalMallocs += m1.Mallocs - m0.Mallocs
		}
		h.tt.Close()
	}

	slices.Sort(durations)
	n := len(durations)
	p50 := durations[n/2]
	p95 := durations[(n*95)/100]
	maxD := durations[n-1]
	b.ReportMetric(float64(totalRemakes)/float64(rounds), "remakes/round")
	b.ReportMetric(float64(menuRemakes)/float64(rounds), "menu_remakes/round")
	b.ReportMetric(float64(totalMade)/float64(n), "made/frame")
	b.ReportMetric(float64(menuMade)/float64(n), "menu_made/frame")
	b.ReportMetric(float64(totalAlloc)/float64(n)/1024.0, "KiB/frame")
	b.ReportMetric(float64(totalMallocs)/float64(n), "allocs/frame")
	b.ReportMetric(float64(p50.Microseconds())/1000.0, "p50_ms")
	b.ReportMetric(float64(p95.Microseconds())/1000.0, "p95_ms")
	b.ReportMetric(float64(maxD.Microseconds())/1000.0, "max_ms")
}

// A closing menu is already dismissed: Enter pressed before its exit animation ends must not run the highlighted item.
func TestMorphMenuEnterWhileClosingRunsNothing(t *testing.T) {
	for _, byKey := range []bool{true, false} {
		a := &app{}
		ran := 0
		tt := newTester(func() {
			themeScope(func() {
				ui.Column().Style(s.Padding(40)).Children(func() {
					btn := ui.Button("更多操作")
					a.choiceMenu("closing-enter", btn, s.AnchorTopLeft, "操作菜单", popSource{glass: true}, []menuChoice{
						{label: "移除虚构作品", do: func() { ran++ }},
						{label: "标为已读", do: func() { ran++ }},
					})
				})
			})
		})
		setPrefs(tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
		tt.Frame()
		if byKey {
			if err := tt.Focus("更多操作"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
		} else if err := tt.Click("更多操作"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		if !byKey {
			tt.Key(0, ui.KeyDown)
		}
		m := a.menus["closing-enter"]
		tt.Key(0, ui.KeyEscape)
		if m.open || m.motion.closed() {
			t.Fatalf("byKey=%v: menu is not mid-close: open=%v closed=%v", byKey, m.open, m.motion.closed())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		if ran != 0 {
			t.Errorf("byKey=%v: Enter after Escape ran %d menu actions; want none", byKey, ran)
		}
		if !m.open {
			tt.Close()
			t.Fatalf("byKey=%v: Enter on the refocused trigger did not reopen the menu", byKey)
		}
		// Reopened mid-close, the menu must take its keys again.
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyEnter)
		tt.Key(0, ui.KeyEnter)
		if ran != 1 {
			t.Errorf("byKey=%v: choosing an item with a double Enter ran %d actions; want 1", byKey, ran)
		}
		tt.Close()
	}
}

// Truncated menu item labels still reveal their full text on hover, but a single Escape
// must close the menu directly even when opened by keyboard or while the tooltip is visible.
func TestMorphMenuTruncatedTooltipSingleEscape(t *testing.T) {
	const longLabel = "虚构超长书架名称用于回归验证下拉菜单截断提示与单次Escape关闭行为不受tooltip图层拦截的测试选项零一号"

	hasTooltip := func(tt *ui.Tester, text string) bool {
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleTooltip && info.Name == text {
				return true
			}
		}
		return false
	}

	makeItems := func(searchable bool) []menuChoice {
		items := []menuChoice{
			{label: longLabel, hint: "18", on: true},
			{label: "短篇", hint: "3"},
		}
		if searchable {
			for i := 3; i <= 16; i++ {
				items = append(items, menuChoice{label: "普通书架 " + string(rune('A'+i-3))})
			}
		}
		return items
	}

	for _, searchable := range []bool{false, true} {
		mode := "short"
		if searchable {
			mode = "searchable"
		}
		t.Run(mode, func(t *testing.T) {
			a := &app{}
			tt := newTester(func() {
				themeScope(func() {
					ui.Column().Style(s.Padding(40), s.Align(s.Start)).Children(func() {
						btn := ui.Button("切换书架")
						a.choiceMenu("trunc-esc", btn, s.AnchorTopLeft, "书架切换", popSource{glass: true}, makeItems(searchable))
					})
				})
			})
			defer tt.Close()
			setPrefs(tt, ui.Preferences{ReduceMotion: false, TextScale: 1})
			tt.Frame()

			// 1. Keyboard open: single Escape must close immediately.
			if err := tt.Focus("切换书架"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			tt.Advance(time.Second)
			m := a.menus["trunc-esc"]
			if m == nil || !m.open {
				t.Fatalf("keyboard open: menu did not open")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			tt.Frame()
			if m.open {
				t.Errorf("keyboard open: menu stayed open after single Escape")
			}

			// 2. Hover truncated item until tooltip appears: full name is shown, and single Escape still closes menu.
			tt.MoveTo(ui.Point{X: 1, Y: 1})
			tt.Frame()
			if err := tt.Click("切换书架"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			tt.Frame()
			if !m.open {
				t.Fatalf("pointer open: menu did not open")
			}
			item, ok := tt.AccessByRole(ui.RoleMenuItem, longLabel)
			if !ok {
				t.Fatalf("long menu item %q not found", longLabel)
			}
			tt.MoveTo(ui.Point{X: item.Bounds.X + 24, Y: item.Bounds.Y + item.Bounds.H/2})
			tt.Advance(time.Second)
			tt.Frame()
			if !hasTooltip(tt, longLabel) {
				t.Fatalf("hovering truncated item did not show RoleTooltip %q", longLabel)
			}

			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			tt.Frame()
			if m.open {
				t.Errorf("hover tooltip visible: menu stayed open after single Escape")
			}
			if hasTooltip(tt, longLabel) {
				t.Errorf("hover tooltip remained visible after menu closed")
			}

			// 3. In searchable mode, Escape with a non-empty query still clears the query first before closing.
			if searchable {
				tt.MoveTo(ui.Point{X: 1, Y: 1})
				tt.Frame()
				if err := tt.Click("切换书架"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
				tt.Frame()
				tt.Type("虚构")
				tt.Frame()
				if m.query != "虚构" {
					t.Fatalf("search query = %q, want %q", m.query, "虚构")
				}
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				if !m.open || m.query != "" {
					t.Fatalf("first Escape with query: open=%v query=%q, want open=true query=\"\"", m.open, m.query)
				}
				tt.Key(0, ui.KeyEscape)
				tt.Advance(time.Second)
				tt.Frame()
				if m.open {
					t.Errorf("second Escape after clearing query did not close menu")
				}
			}
		})
	}
}
