package app

import (
	"image"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/egoist/mygo/ui"
)

func TestNavArrowsReachSettings(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	// On Settings, 「设置」 resolves to the page heading first, so measure from Library instead.
	if r, _ := h.tt.Find(zh.NavSettings()); r.Y < 600 {
		t.Errorf("Settings is not at the bottom of the sidebar: y=%v", r.Y)
	}
	// Click 「更新」 to focus the sidebar. Clicking 「书库」 could hit the page heading with the same name.
	h.click(zh.NavUpdates())
	for _, step := range []struct {
		key  ui.Key
		want string
	}{{ui.KeyUp, sectionLib}, {ui.KeyDown, sectionUpdate}, {ui.KeyDown, sectionHistory}, {ui.KeyUp, sectionUpdate}, {ui.KeyEnd, sectionSettings}} {
		h.tt.Key(0, step.key)
		h.until("switch to "+step.want, func() bool { return h.a.section == step.want })
	}
	h.until("Settings page", func() bool { return h.tt.HasText(zh.SettingsStartAtLogin()) })
	h.click(zh.SettingsTabLook())
	for _, step := range []struct {
		key  ui.Key
		want string
	}{{ui.KeyDown, "read"}, {ui.KeyDown, "library"}, {ui.KeyEnd, "about"}, {ui.KeyUp, "sync"}, {ui.KeyHome, tabGeneral}} {
		h.tt.Key(0, step.key)
		h.until("switch tab to "+step.want, func() bool { return h.a.settingsTab == step.want })
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to the Updates page that was open before Settings", func() bool { return h.a.section == sectionUpdate })
}

func TestNavSelectedNotWhiteInDark(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.tt.SetDark(true)
	h.click(zh.NavUpdates())
	h.until("Updates page", func() bool { return h.tt.HasText(zh.UpdatesCheck()) })
	h.tt.Advance(time.Second) // The background animates; without advancing the test clock, it stays at the starting color.
	r, _ := h.tt.Find(zh.NavUpdates())
	img := h.tt.Image()
	if px := img.RGBAAt(int(r.X+r.W+8), int(r.Y+r.H/2)); px.R > 128 {
		t.Errorf("Selected item background in dark mode is too bright: %v", px)
	}
	var brightest uint8
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			brightest = max(brightest, img.RGBAAt(x, y).R)
		}
	}
	if brightest < 180 {
		t.Errorf("Selected item text is hard to read in dark mode; brightest pixel is only %d", brightest)
	}
}

func TestNavUnreadUpdatesBadge(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 5, 3
	h.fake.Now = testerNow(h.tt)
	act(func() { h.a.cfg.Reading = "ltr" })()
	h.connect()
	h.until("badge", func() bool { return h.tt.HasText(zh.NavUnreadUpdates(11)) }) // Chapters 2 through 5 are updates for each title; the fixture library has one chapter read.
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	h.expandGroup("虚构作品 1")
	h.click(zh.UpdatesNestedLabel("虚构作品 1", "第 5 话", zh.UpdatesUnread()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("one fewer chapter", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.NavUnreadUpdates(10)) })
}

func TestLibrarySearchKeepsFocusWhenBarUnsticks(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 14
	h.tt.Resize(float32(1280), float32(800))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	h.tt.Advance(time.Second) // Wheel scrolling is smooth and needs test-clock advances.
	h.until("sticky header", h.a.shelfStuck)
	h.click(zh.LibrarySearch())
	typeKeys(h.tt, "虚构作品 12")
	h.tt.Advance(time.Second)
	h.until("scroll to top after filtering", func() bool { return !h.a.shelfStuck() })
	typeKeys(h.tt, "3")
	if h.a.shelf.query != "虚构作品 123" || !h.tt.Focused(zh.LibrarySearch()) {
		t.Errorf("Search field lost focus: typed %q, focus is still %v", h.a.shelf.query, h.tt.Focused(zh.LibrarySearch()))
	}
}

func TestLibraryIslandStaysCompactOnWideWindow(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 60
	h.tt.Resize(float32(2048), float32(1100))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	h.tt.Advance(time.Second)
	h.until("sticky header", h.a.shelfStuck)
	search, ok := h.tt.Find(zh.LibrarySearch())
	if !ok || search.Y > dragH {
		t.Fatalf("Search button is outside the floating top bar after it becomes sticky: %+v", search)
	}
	top, ok := h.tt.Find(zh.CommonBackToTop())
	if !ok || top.Y > dragH || top.X+top.W >= 700 {
		t.Fatalf("After the bar becomes sticky, Back to Top is at %+v; it should stay in the compact top-left bar", top)
	}
	if h.a.shelfCols != 8 {
		t.Errorf("At width 2048, got %d tiles per row, want 8", h.a.shelfCols)
	}
}

func TestLibraryIslandAnimatesInAndOut(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.tt.Resize(float32(1280), float32(600))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	if h.a.shelfStuck() {
		t.Fatal("Bar should not be sticky while at the top of the page")
	}
	if _, ok := h.tt.Find(zh.CommonBackToTop()); ok {
		t.Fatal("Back to Top should not appear while at the top of the page")
	}
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	for i := 0; i < 60 && !h.a.shelfStuck(); i++ {
		h.tt.Advance(16 * time.Millisecond)
	}
	if !h.a.shelfStuck() {
		t.Fatal("Bar did not become sticky after scrolling")
	}
	h.tt.Advance(32 * time.Millisecond)
	mid, ok := h.tt.Find(zh.CommonBackToTop())
	if !ok {
		t.Fatal("Could not find Back to Top midway through the sticky bar entrance")
	}
	h.tt.Advance(time.Second)
	settled, ok := h.tt.Find(zh.CommonBackToTop())
	if !ok {
		t.Fatal("Could not find Back to Top after the sticky bar settled")
	}
	if mid.Y >= settled.Y {
		t.Errorf("Floating bar should slide in from above: midway y=%v, settled y=%v", mid.Y, settled.Y)
	}
	if settled.Y < edge || settled.Y+settled.H > dragH {
		t.Errorf("Settled bar spans y=%v..%v; it should fit within the top band %d..%d", settled.Y, settled.Y+settled.H, edge, dragH)
	}
	h.click(zh.CommonBackToTop())
	h.tt.Advance(time.Second)
	if h.a.shelfStuck() {
		t.Fatal("Bar remained sticky after clicking Back to Top")
	}
	if _, ok := h.tt.Find(zh.CommonBackToTop()); ok {
		t.Fatal("Floating bar remained after returning to the top and collapsing")
	}
}

func TestLibraryIslandMidFlightInterrupt(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.tt.Resize(float32(1280), float32(600))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	for i := 0; i < 60 && !h.a.shelfStuck(); i++ {
		h.tt.Advance(16 * time.Millisecond)
	}
	h.tt.Advance(48 * time.Millisecond)
	if _, ok := h.tt.Find(zh.CommonBackToTop()); !ok {
		t.Fatal("Could not find the floating bar midway through its entrance")
	}
	h.a.shelfScrollTop()
	h.tt.Advance(500 * time.Millisecond)
	if h.a.shelfStuck() {
		t.Fatal("Bar remained sticky after interrupting the animation and returning to the top")
	}
	if _, ok := h.tt.Find(zh.CommonBackToTop()); ok {
		t.Fatal("Floating bar remained after interrupting the animation and returning to the top")
	}
	h.click(zh.LibrarySort())
	h.until("sort menu", func() bool { return h.tt.HasText(zh.LibrarySortTitle()) })
}

func TestLibraryIslandSwitchesCategoryAndOpensFilter(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.tt.Resize(float32(1280), float32(600))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	h.tt.Advance(time.Second)
	h.until("sticky header", h.a.shelfStuck)
	h.click(zh.LibraryCategories())
	following := zh.LibraryCategoryTab(10, "在追")
	h.until("category menu", func() bool { return h.tt.HasText(following) })
	h.click(following)
	h.tt.Advance(time.Second)
	if h.a.shelf.category != 1 || h.a.shelfStuck() {
		t.Fatalf("After switching category from the floating bar: category=%d stuck=%v; want category 1 and scroll at the top", h.a.shelf.category, h.a.shelfStuck())
	}
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	h.tt.Advance(time.Second)
	h.until("header sticks again", h.a.shelfStuck)
	h.click(zh.LibraryFilter())
	h.until("filter panel", func() bool { return h.tt.HasText(zh.LibraryFilterReadingProgress()) })
	h.click(zh.LibraryFilterCaughtUp())
	h.click(zh.LibraryFilterApply(3))
	h.tt.Advance(time.Second)
	if h.a.shelf.filter.active() != 1 || h.a.shelfStuck() || !h.a.filterMotion.closed() {
		t.Fatalf("After applying filters from the floating bar: active=%d stuck=%v closed=%v", h.a.shelf.filter.active(), h.a.shelfStuck(), h.a.filterMotion.closed())
	}
}

func TestPageIslandsRestClear(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 20
	h.tt.Resize(float32(1280), float32(800))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	clear := func(page string, stuck bool) {
		t.Helper()
		h.tt.Advance(time.Second)
		if stuck {
			t.Errorf("%s should not have a sticky bar at the top of the page", page)
		}
		if _, ok := h.tt.Find(zh.CommonBackToTop()); ok {
			t.Errorf("%s should not show Back to Top while already at the top of the page", page)
		}
	}
	clear("书库", h.a.shelfStuck())
	h.click(zh.NavUpdates())
	h.until("Updates page", func() bool { return h.a.updates != nil })
	clear("更新", h.a.updates.bar.stuck(&h.a.updates.list))
	h.click(zh.NavHistory())
	h.until("History page", func() bool { return h.a.history != nil })
	clear("历史", h.a.history.bar.stuck(&h.a.history.list))
	h.click(zh.NavBrowse())
	h.until("source", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	clear("浏览", h.a.browse.bar.stuck(&h.a.browse.list))
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("source page", func() bool { return h.a.browse.open != nil })
	clear("图源", h.a.browse.open.bar.stuck(&h.a.browse.open.list))
	h.click(zh.NavDownloads())
	h.until("Downloads page", func() bool { return h.a.downloads != nil })
	clear("下载", h.a.downloads.bar.stuck(&h.a.downloads.list))
	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	h.until("search page", func() bool { return h.a.search != nil })
	clear("搜索", h.a.search.bar.stuck(&h.a.search.list))
}

func TestOtherPagesFloatIsland(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 12, 4, 3
	h.fake.Now = testerNow(h.tt)
	h.tt.Resize(float32(1280), float32(420))
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })

	// In History, scroll the controls out of view to show the floating island. Search returns to top and focuses the field; scroll out again and change scope.
	h.click(zh.NavHistory())
	h.until("history list", func() bool { return h.a.history != nil && !h.a.history.loading && len(h.a.history.lines) > 0 })
	h.tt.Wheel(ui.Point{X: 700, Y: 260}, 0, 400, false, 0)
	h.tt.Advance(time.Second)
	h.until("sticky History header", func() bool { return h.a.history.bar.stuck(&h.a.history.list) })
	if top, ok := h.tt.Find(zh.CommonBackToTop()); !ok || top.Y > dragH || top.X+top.W >= 700 {
		t.Fatalf("Unexpected floating bar position on the History page: %+v", top)
	}
	h.click(zh.HistorySearch())
	typeKeys(h.tt, "作品 1")
	h.tt.Advance(time.Second)
	if h.a.history.query != "作品 1" || h.a.history.bar.stuck(&h.a.history.list) {
		t.Fatalf("After clicking Search on the History floating bar: query=%q stuck=%v", h.a.history.query, h.a.history.bar.stuck(&h.a.history.list))
	}
	h.a.history.query = ""
	h.tt.Advance(time.Second)
	h.tt.Wheel(ui.Point{X: 700, Y: 260}, 0, 400, false, 0)
	h.tt.Advance(time.Second)
	h.until("History header sticks again", func() bool { return h.a.history.bar.stuck(&h.a.history.list) })
	h.click(zh.HistoryRange())
	h.until("scope menu", func() bool { return h.tt.HasText(zh.HistoryUnfinished()) })
	h.click(zh.HistoryUnfinished())
	h.tt.Advance(time.Second)
	if h.a.history.seg != 1 || h.a.history.bar.stuck(&h.a.history.list) {
		t.Fatalf("After switching scope on the History floating bar: seg=%d stuck=%v", h.a.history.seg, h.a.history.bar.stuck(&h.a.history.list))
	}

	// In Browse and Source, scroll the controls out of view, then open Filters from the island and return to top.
	h.click(zh.NavBrowse())
	h.until("source", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	h.tt.Wheel(ui.Point{X: 700, Y: 260}, 0, 400, false, 0)
	h.tt.Advance(time.Second)
	h.until("sticky Browse header", func() bool { return h.a.browse.bar.stuck(&h.a.browse.list) })
	h.click(zh.CommonBackToTop())
	h.tt.Advance(time.Second)
	if h.a.browse.bar.stuck(&h.a.browse.list) {
		t.Fatal("Browse bar stayed sticky after clicking Back to Top")
	}
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("source manga", func() bool { return h.a.browse.open != nil && len(h.a.browse.open.items) > 0 })
	p := h.a.browse.open
	h.tt.Wheel(ui.Point{X: 700, Y: 260}, 0, 500, false, 0)
	h.tt.Advance(time.Second)
	h.until("sticky source header", func() bool { return p.bar.stuck(&p.list) })
	h.click(zh.BrowseFilter())
	h.until("source filter", func() bool { return h.tt.HasText(zh.BrowseFilterShowResults()) })
	h.click(zh.BrowseFilterShowResults())
	h.tt.Advance(time.Second)
	if p.bar.stuck(&p.list) || !p.filterMotion.closed() {
		t.Fatalf("After applying filters from the source floating bar: stuck=%v closed=%v", p.bar.stuck(&p.list), p.filterMotion.closed())
	}
}

func TestSidebarServerStatusDoesNotJumpDuringFlight(t *testing.T) {
	heavyTest(t)
	a := newApp(&config{}, &backend.MemoryTokens{}, func(func()) {})
	t.Cleanup(a.stop)
	a.conn = suwayomi.NewSession("http://127.0.0.1:0", backend.AuthNone, nil, nil)
	a.stop() // Cancel background requests to avoid using the network.
	a.screen, a.section = screenMain, sectionLib
	a.server = "https://sukimi.example.com"
	a.live = true
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 12, 16)))
	m := &manga{id: 1, title: "虚构作品 1", image: bmp, requested: true, total: 3}
	a.mangas = []*manga{m}
	a.libraryRev = 1

	tt := ui.NewTester(a.view, float32(1000), float32(700))
	setPrefs(tt, ui.Preferences{TextScale: 1})
	tt.Frame()
	tt.Frame()

	checkBottom := func(stage string) {
		t.Helper()
		r, ok := tt.Find(zh.NavSettings())
		if !ok {
			t.Fatalf("%s: could not find the Settings button", stage)
		}
		if r.Y < 600 {
			t.Fatalf("%s: Settings jumped up (y=%v); should remain at the bottom of the sidebar at y >= 600", stage, r.Y)
		}
	}
	checkBottom("书库初始")

	if err := tt.Click("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	if a.detail == nil || a.flight == nil {
		t.Fatalf("Did not open details or start the flight: detail=%v flight=%v", a.detail, a.flight)
	}
	for i := range 35 {
		tt.Advance(16 * time.Millisecond)
		checkBottom("飞入详情第 " + string(rune('0'+i/10)) + string(rune('0'+i%10)) + " 帧")
	}
	if a.flight != nil {
		t.Fatal("Flight into details did not finish before timeout")
	}
	tt.Frame()
	checkBottom("飞入结束")

	tt.Key(0, ui.KeyEscape)
	if a.detail != nil || a.flight == nil {
		t.Fatalf("Did not return to the library or start the return flight: detail=%v flight=%v", a.detail, a.flight)
	}
	for i := range 35 {
		tt.Advance(16 * time.Millisecond)
		checkBottom("飞回书库第 " + string(rune('0'+i/10)) + string(rune('0'+i%10)) + " 帧")
	}
	if a.flight != nil {
		t.Fatal("Return animation did not finish before timeout")
	}
	tt.Frame()
	checkBottom("飞回结束")

	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	if err := tt.Click(zh.NavSettings()); err != nil {
		t.Fatal(err)
	}
	if a.section != sectionSettings {
		t.Fatalf("Did not enter Settings: %v", a.section)
	}
	tt.Key(0, ui.KeyEscape)
	if a.section != sectionLib {
		t.Fatalf("Did not return from Settings to the library: %v", a.section)
	}
	checkBottom("退出设置")
}

// Details opened from another section belong to that section. Its sidebar stays highlighted; Library opens directly, returning restores Details, and clicking again returns to the originating page.
func TestDetailStaysUnderOpeningSection(t *testing.T) {
	h := updatesHarness(t, 3)
	if err := h.tt.RightClick("虚构作品 2"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.UpdatesViewDetails())
	h.until("detail page", func() bool { return h.a.shownDetail() != nil && h.tt.HasText(zh.DetailBackTo(zh.NavUpdates())) })
	if h.a.section != sectionUpdate {
		t.Fatalf("While in details, sidebar selected %q; want Updates", h.a.section)
	}
	h.click(zh.NavLibrary())
	h.until("library", func() bool {
		return h.a.section == sectionLib && h.a.shownDetail() == nil && !h.tt.HasText(zh.DetailBackTo(zh.NavUpdates()))
	})
	h.click(zh.NavUpdates())
	h.until("return to details under Updates", func() bool { return h.a.shownDetail() != nil && h.tt.HasText(zh.DetailBackTo(zh.NavUpdates())) })
	h.click(zh.NavUpdates())
	h.until("updates list", func() bool {
		return h.a.section == sectionUpdate && h.a.detail == nil && h.tt.HasText(zh.UpdatesCheck())
	})
}

func TestNavLibraryLeavesLibraryDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("manga details", func() bool { return h.a.shownDetail() != nil })
	h.click(zh.NavLibrary())
	h.until("library grid", func() bool { return h.a.section == sectionLib && h.a.detail == nil })
}

// In-app jumps from notifications or Home go to the section itself, closing any retained Details under it.
func TestNoticeClickDropsDetailLeftUnderUpdates(t *testing.T) {
	h := updatesHarness(t, 3)
	if err := h.tt.RightClick("虚构作品 2"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.UpdatesViewDetails())
	h.until("detail page", func() bool { return h.a.shownDetail() != nil })
	h.click(zh.NavLibrary())
	h.until("library", func() bool { return h.a.section == sectionLib && h.a.detail != nil })
	h.a.noticeClicked(noticeChapters)
	h.until("updates list", func() bool {
		return h.a.section == sectionUpdate && h.a.detail == nil && h.tt.HasText(zh.UpdatesCheck())
	})
}
