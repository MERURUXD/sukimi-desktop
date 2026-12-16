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
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	// 在设置页上「设置」两个字先找到的是页面标题，所以在书库里量
	if r, _ := h.tt.Find(zh.NavSettings()); r.Y < 600 {
		t.Errorf("设置没放到侧栏最底下：在 y=%v", r.Y)
	}
	// 点「更新」让侧栏拿到焦点；「书库」两个字页面标题里也有，点它会点到标题上
	h.click(zh.NavUpdates())
	for _, step := range []struct {
		key  ui.Key
		want string
	}{{ui.KeyUp, sectionLib}, {ui.KeyDown, sectionUpdate}, {ui.KeyDown, sectionHistory}, {ui.KeyUp, sectionUpdate}, {ui.KeyEnd, sectionSettings}} {
		h.tt.Key(0, step.key)
		h.until("换到 "+step.want, func() bool { return h.a.section == step.want })
	}
	h.until("设置页", func() bool { return h.tt.HasText(zh.SettingsStartAtLogin()) })
	h.click(zh.SettingsTabLook())
	for _, step := range []struct {
		key  ui.Key
		want string
	}{{ui.KeyDown, "read"}, {ui.KeyDown, "library"}, {ui.KeyEnd, "about"}, {ui.KeyUp, "sync"}, {ui.KeyHome, tabGeneral}} {
		h.tt.Key(0, step.key)
		h.until("分栏换到 "+step.want, func() bool { return h.a.settingsTab == step.want })
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到进设置前的更新页", func() bool { return h.a.section == sectionUpdate })
}

func TestNavSelectedNotWhiteInDark(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.tt.SetDark(true)
	h.click(zh.NavUpdates())
	h.until("更新页", func() bool { return h.tt.HasText(zh.UpdatesCheck()) })
	h.tt.Advance(time.Second) // 底色有过渡动画，测试时钟不走就停在起点
	r, _ := h.tt.Find(zh.NavUpdates())
	img := h.tt.Image()
	if px := img.RGBAAt(int(r.X+r.W+8), int(r.Y+r.H/2)); px.R > 128 {
		t.Errorf("深色模式下选中项的底色是 %v，太亮", px)
	}
	var brightest uint8
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			brightest = max(brightest, img.RGBAAt(x, y).R)
		}
	}
	if brightest < 180 {
		t.Errorf("深色模式下选中项的字看不清：最亮的一点只有 %d", brightest)
	}
}

func TestNavUnreadUpdatesBadge(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 3, 5, 3
	h.fake.Now = testerNow(h.tt)
	act(func() { h.a.cfg.Reading = "ltr" })()
	h.connect()
	h.until("角标", func() bool { return h.tt.HasText(zh.NavUnreadUpdates(11)) }) // 每部第 2～5 话是更新，假书库里有一话读过
	h.click(zh.NavUpdates())
	h.until("更新列表", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	h.expandGroup("虚构作品 1")
	h.click(zh.UpdatesNestedLabel("虚构作品 1", "第 5 话", zh.UpdatesUnread()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("少一话", func() bool { return h.a.screen == screenMain && h.tt.HasText(zh.NavUnreadUpdates(10)) })
}

func TestLibrarySearchKeepsFocusWhenBarUnsticks(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 14
	h.tt.Resize(float32(1280), float32(800))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	h.tt.Advance(time.Second) // 滚轮是平滑滚动，测试时钟要走
	h.until("吸顶", h.a.shelfStuck)
	h.click(zh.LibrarySearch())
	typeKeys(h.tt, "虚构作品 12")
	h.tt.Advance(time.Second)
	h.until("筛完回顶", func() bool { return !h.a.shelfStuck() })
	typeKeys(h.tt, "3")
	if h.a.shelf.query != "虚构作品 123" || !h.tt.Focused(zh.LibrarySearch()) {
		t.Errorf("搜索框丢了焦点：输入 %q，焦点还在 %v", h.a.shelf.query, h.tt.Focused(zh.LibrarySearch()))
	}
}

func TestLibraryIslandStaysCompactOnWideWindow(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 60
	h.tt.Resize(float32(2048), float32(1100))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	h.tt.Advance(time.Second)
	h.until("吸顶", h.a.shelfStuck)
	search, ok := h.tt.Find(zh.LibrarySearch())
	if !ok || search.Y > dragH {
		t.Fatalf("吸住后搜索按钮不在顶栏浮岛里：%+v", search)
	}
	top, ok := h.tt.Find(zh.CommonBackToTop())
	if !ok || top.Y > dragH || top.X+top.W >= 700 {
		t.Fatalf("吸住后回到顶部按钮在 %+v，应留在左上紧凑浮岛内", top)
	}
	if h.a.shelfCols != 8 {
		t.Errorf("2048 宽一排 %d 格，应是 8 格", h.a.shelfCols)
	}
}

func TestLibraryIslandAnimatesInAndOut(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.tt.Resize(float32(1280), float32(600))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	if h.a.shelfStuck() {
		t.Fatal("停在页首时不应吸顶")
	}
	if _, ok := h.tt.Find(zh.CommonBackToTop()); ok {
		t.Fatal("停在页首时不应露出回到顶部按钮")
	}
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	for i := 0; i < 60 && !h.a.shelfStuck(); i++ {
		h.tt.Advance(16 * time.Millisecond)
	}
	if !h.a.shelfStuck() {
		t.Fatal("滚动后未能进入吸顶态")
	}
	h.tt.Advance(32 * time.Millisecond)
	mid, ok := h.tt.Find(zh.CommonBackToTop())
	if !ok {
		t.Fatal("吸顶进场中途找不到回到顶部按钮")
	}
	h.tt.Advance(time.Second)
	settled, ok := h.tt.Find(zh.CommonBackToTop())
	if !ok {
		t.Fatal("吸顶停稳后找不到回到顶部按钮")
	}
	if mid.Y >= settled.Y {
		t.Errorf("浮岛进场应自上滑入：中途 y=%v，停稳 y=%v", mid.Y, settled.Y)
	}
	if settled.Y < edge || settled.Y+settled.H > dragH {
		t.Errorf("停稳后浮岛在 y=%v..%v，应在顶栏带 %d..%d 内", settled.Y, settled.Y+settled.H, edge, dragH)
	}
	h.click(zh.CommonBackToTop())
	h.tt.Advance(time.Second)
	if h.a.shelfStuck() {
		t.Fatal("点击回到顶部后仍在吸顶态")
	}
	if _, ok := h.tt.Find(zh.CommonBackToTop()); ok {
		t.Fatal("回到顶部收起后浮岛仍残留")
	}
}

func TestLibraryIslandMidFlightInterrupt(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.tt.Resize(float32(1280), float32(600))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.Frame()
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	for i := 0; i < 60 && !h.a.shelfStuck(); i++ {
		h.tt.Advance(16 * time.Millisecond)
	}
	h.tt.Advance(48 * time.Millisecond)
	if _, ok := h.tt.Find(zh.CommonBackToTop()); !ok {
		t.Fatal("进场中途找不到浮岛")
	}
	h.a.shelfScrollTop()
	h.tt.Advance(500 * time.Millisecond)
	if h.a.shelfStuck() {
		t.Fatal("打断回顶后仍在吸顶态")
	}
	if _, ok := h.tt.Find(zh.CommonBackToTop()); ok {
		t.Fatal("打断回顶后浮岛仍残留")
	}
	h.click(zh.LibrarySort())
	h.until("排序菜单", func() bool { return h.tt.HasText(zh.LibrarySortTitle()) })
}

func TestLibraryIslandSwitchesCategoryAndOpensFilter(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.tt.Resize(float32(1280), float32(600))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	h.tt.Advance(time.Second)
	h.until("吸顶", h.a.shelfStuck)
	h.click(zh.LibraryCategories())
	h.until("分类菜单", func() bool { return h.tt.HasText("在追 10") })
	h.click("在追 10")
	h.tt.Advance(time.Second)
	if h.a.shelf.category != 1 || h.a.shelfStuck() {
		t.Fatalf("从浮岛切分类后 category=%d stuck=%v，应切到 1 并回顶", h.a.shelf.category, h.a.shelfStuck())
	}
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 500, false, 0)
	h.tt.Advance(time.Second)
	h.until("再次吸顶", h.a.shelfStuck)
	h.click(zh.LibraryFilter())
	h.until("筛选面板", func() bool { return h.tt.HasText(zh.LibraryFilterReadingProgress()) })
	h.click(zh.LibraryFilterCaughtUp())
	h.click(zh.LibraryFilterApply(3))
	h.tt.Advance(time.Second)
	if h.a.shelf.filter.active() != 1 || h.a.shelfStuck() || !h.a.filterMotion.closed() {
		t.Fatalf("从浮岛应用筛选后 active=%d stuck=%v closed=%v", h.a.shelf.filter.active(), h.a.shelfStuck(), h.a.filterMotion.closed())
	}
}

func TestPageIslandsRestClear(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 20
	h.tt.Resize(float32(1280), float32(800))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })
	clear := func(page string, stuck bool) {
		t.Helper()
		h.tt.Advance(time.Second)
		if stuck {
			t.Errorf("%s 停在页首时不应吸顶", page)
		}
		if _, ok := h.tt.Find(zh.CommonBackToTop()); ok {
			t.Errorf("%s 停在页首时不应露出回到顶部按钮", page)
		}
	}
	clear("书库", h.a.shelfStuck())
	h.click(zh.NavUpdates())
	h.until("更新页", func() bool { return h.a.updates != nil })
	clear("更新", h.a.updates.bar.stuck(&h.a.updates.list))
	h.click(zh.NavHistory())
	h.until("历史页", func() bool { return h.a.history != nil })
	clear("历史", h.a.history.bar.stuck(&h.a.history.list))
	h.click(zh.NavBrowse())
	h.until("图源", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	clear("浏览", h.a.browse.bar.stuck(&h.a.browse.list))
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("图源页", func() bool { return h.a.browse.open != nil })
	clear("图源", h.a.browse.open.bar.stuck(&h.a.browse.open.list))
	h.click(zh.NavDownloads())
	h.until("下载页", func() bool { return h.a.downloads != nil })
	clear("下载", h.a.downloads.bar.stuck(&h.a.downloads.list))
	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	h.until("搜索页", func() bool { return h.a.search != nil })
	clear("搜索", h.a.search.bar.stuck(&h.a.search.list))
}

func TestOtherPagesFloatIsland(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 12, 4, 3
	h.fake.Now = testerNow(h.tt)
	h.tt.Resize(float32(1280), float32(420))
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) > 0 })

	// 历史页：滚出后浮岛出现，搜索按钮回顶并聚焦，再滚出后切范围
	h.click(zh.NavHistory())
	h.until("历史列表", func() bool { return h.a.history != nil && !h.a.history.loading && len(h.a.history.lines) > 0 })
	h.tt.Wheel(ui.Point{X: 700, Y: 260}, 0, 400, false, 0)
	h.tt.Advance(time.Second)
	h.until("历史吸顶", func() bool { return h.a.history.bar.stuck(&h.a.history.list) })
	if top, ok := h.tt.Find(zh.CommonBackToTop()); !ok || top.Y > dragH || top.X+top.W >= 700 {
		t.Fatalf("历史页浮岛位置异常：%+v", top)
	}
	h.click(zh.HistorySearch())
	typeKeys(h.tt, "作品 1")
	h.tt.Advance(time.Second)
	if h.a.history.query != "作品 1" || h.a.history.bar.stuck(&h.a.history.list) {
		t.Fatalf("历史浮岛点搜索后 query=%q stuck=%v", h.a.history.query, h.a.history.bar.stuck(&h.a.history.list))
	}
	h.a.history.query = ""
	h.tt.Advance(time.Second)
	h.tt.Wheel(ui.Point{X: 700, Y: 260}, 0, 400, false, 0)
	h.tt.Advance(time.Second)
	h.until("历史再吸顶", func() bool { return h.a.history.bar.stuck(&h.a.history.list) })
	h.click(zh.HistoryRange())
	h.until("范围菜单", func() bool { return h.tt.HasText(zh.HistoryUnfinished()) })
	h.click(zh.HistoryUnfinished())
	h.tt.Advance(time.Second)
	if h.a.history.seg != 1 || h.a.history.bar.stuck(&h.a.history.list) {
		t.Fatalf("历史浮岛切范围后 seg=%d stuck=%v", h.a.history.seg, h.a.history.bar.stuck(&h.a.history.list))
	}

	// 浏览与图源页：滚出后从浮岛打开筛选并回顶
	h.click(zh.NavBrowse())
	h.until("图源", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	h.tt.Wheel(ui.Point{X: 700, Y: 260}, 0, 400, false, 0)
	h.tt.Advance(time.Second)
	h.until("浏览吸顶", func() bool { return h.a.browse.bar.stuck(&h.a.browse.list) })
	h.click(zh.CommonBackToTop())
	h.tt.Advance(time.Second)
	if h.a.browse.bar.stuck(&h.a.browse.list) {
		t.Fatal("浏览页点回到顶部后仍在吸顶")
	}
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("图源作品", func() bool { return h.a.browse.open != nil && len(h.a.browse.open.items) > 0 })
	p := h.a.browse.open
	h.tt.Wheel(ui.Point{X: 700, Y: 260}, 0, 500, false, 0)
	h.tt.Advance(time.Second)
	h.until("图源吸顶", func() bool { return p.bar.stuck(&p.list) })
	h.click(zh.BrowseFilter())
	h.until("图源筛选", func() bool { return h.tt.HasText(zh.BrowseFilterShowResults()) })
	h.click(zh.BrowseFilterShowResults())
	h.tt.Advance(time.Second)
	if p.bar.stuck(&p.list) || !p.filterMotion.closed() {
		t.Fatalf("图源浮岛应用筛选后 stuck=%v closed=%v", p.bar.stuck(&p.list), p.filterMotion.closed())
	}
}

func TestSidebarServerStatusDoesNotJumpDuringFlight(t *testing.T) {
	heavyTest(t)
	a := newApp(&config{}, &backend.MemoryTokens{}, func(func()) {})
	t.Cleanup(a.stop)
	a.conn = suwayomi.NewSession("http://127.0.0.1:0", backend.AuthNone, nil, nil)
	a.stop() // 取消后台请求，避免触网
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
			t.Fatalf("%s：找不到设置按钮", stage)
		}
		if r.Y < 600 {
			t.Fatalf("%s：设置闪到上面去了（y=%v，应在侧栏底部 >=600）", stage, r.Y)
		}
	}
	checkBottom("书库初始")

	if err := tt.Click("虚构作品 1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(detailFocusHalf + testerRefresh)
	if a.detail == nil || a.flight == nil {
		t.Fatalf("没进入详情页或没起飞：detail=%v flight=%v", a.detail, a.flight)
	}
	for i := range 35 {
		tt.Advance(16 * time.Millisecond)
		checkBottom("飞入详情第 " + string(rune('0'+i/10)) + string(rune('0'+i%10)) + " 帧")
	}
	if a.flight != nil {
		t.Fatal("飞入动画超时没结束")
	}
	tt.Frame()
	checkBottom("飞入结束")

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(detailFocusHalf + testerRefresh)
	if a.detail != nil || a.flight == nil {
		t.Fatalf("没返回书库或没飞回：detail=%v flight=%v", a.detail, a.flight)
	}
	for i := range 35 {
		tt.Advance(16 * time.Millisecond)
		checkBottom("飞回书库第 " + string(rune('0'+i/10)) + string(rune('0'+i%10)) + " 帧")
	}
	if a.flight != nil {
		t.Fatal("飞回动画超时没结束")
	}
	tt.Frame()
	checkBottom("飞回结束")

	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	if err := tt.Click(zh.NavSettings()); err != nil {
		t.Fatal(err)
	}
	if a.section != sectionSettings {
		t.Fatalf("没进设置页：%v", a.section)
	}
	tt.Key(0, ui.KeyEscape)
	if a.section != sectionLib {
		t.Fatalf("没从设置页回到书库：%v", a.section)
	}
	checkBottom("退出设置")
}

// 从别栏打开的详情挂在那一栏下面：侧栏仍高亮那一栏，点书库直接到书库，回到原栏详情还在，再点一次回到原栏本身。
func TestDetailStaysUnderOpeningSection(t *testing.T) {
	h := updatesHarness(t, 3)
	if err := h.tt.RightClick("虚构作品 2"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.UpdatesViewDetails())
	h.until("详情页", func() bool { return h.a.shownDetail() != nil && h.tt.HasText(zh.DetailBackTo(zh.NavUpdates())) })
	if h.a.section != sectionUpdate {
		t.Fatalf("详情页下侧栏停在 %q，应仍是更新", h.a.section)
	}
	h.click(zh.NavLibrary())
	h.until("书库", func() bool {
		return h.a.section == sectionLib && h.a.shownDetail() == nil && !h.tt.HasText(zh.DetailBackTo(zh.NavUpdates()))
	})
	h.click(zh.NavUpdates())
	h.until("回到更新下的详情", func() bool { return h.a.shownDetail() != nil && h.tt.HasText(zh.DetailBackTo(zh.NavUpdates())) })
	h.click(zh.NavUpdates())
	h.until("更新列表", func() bool {
		return h.a.section == sectionUpdate && h.a.detail == nil && h.tt.HasText(zh.UpdatesCheck())
	})
}

func TestNavLibraryLeavesLibraryDetail(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.shownDetail() != nil })
	h.click(zh.NavLibrary())
	h.until("书库网格", func() bool { return h.a.section == sectionLib && h.a.detail == nil })
}

// 程序里跳栏（通知、首页入口）到的是那一栏本身：留在那一栏下的详情随之关掉。
func TestNoticeClickDropsDetailLeftUnderUpdates(t *testing.T) {
	h := updatesHarness(t, 3)
	if err := h.tt.RightClick("虚构作品 2"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	h.click(zh.UpdatesViewDetails())
	h.until("详情页", func() bool { return h.a.shownDetail() != nil })
	h.click(zh.NavLibrary())
	h.until("书库", func() bool { return h.a.section == sectionLib && h.a.detail != nil })
	h.a.noticeClicked(noticeChapters)
	h.until("更新列表", func() bool {
		return h.a.section == sectionUpdate && h.a.detail == nil && h.tt.HasText(zh.UpdatesCheck())
	})
}
