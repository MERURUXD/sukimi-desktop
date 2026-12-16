package app

import (
	"cmp"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func homeEditHarness(t *testing.T) *harness {
	t.Helper()
	h := homeHarness(t)
	h.tt.Resize(float32(1280), float32(3200))
	return h
}

func (h *harness) enterHomeEdit() {
	h.t.Helper()
	h.until("首页", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	h.click(zh.HomeEdit())
	h.until("编辑首页", func() bool { _, ok := h.tt.AccessNamed(zh.HomeFinishEditing()); return ok })
}

// 入口跟在卡片后面，进编辑后的浮条钉在窗口里：从页面末尾进去、滚回顶部都够得着「完成」。
func TestHomeEditEntryAtBottomBarStaysOnScreen(t *testing.T) {
	h := homeHarness(t)
	h.tt.Resize(1280, 640)
	h.connect()
	h.until("首页", h.homeLoaded)
	scrollTo := func(y float32) {
		act(func() { h.a.homePage.scroll.ScrollTo(0, y) })()
		h.settle()
	}
	scrollTo(h.a.homePage.scroll.MaxY())
	h.click(zh.HomeEdit())
	h.settle()
	for _, y := range []float32{h.a.homePage.scroll.MaxY(), 0} {
		scrollTo(y)
		r, ok := h.tt.Find(zh.HomeFinishEditing())
		if !ok || r.Y < 0 || r.Y+r.H > 640 {
			t.Fatalf("滚到 %v 时完成钮在 %v", y, r)
		}
	}
	h.click(zh.HomeFinishEditing())
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Fatal("点完成还在编辑")
	}
}

func (h *harness) homeOrder() []string { return h.a.homeLayout().Visible() }

func TestHomeEditEntersAndExits(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.until("首页", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	if _, ok := h.tt.AccessNamed(zh.HomeRemoveModule(zh.HomeModuleStale())); ok {
		t.Fatal("没进编辑就有移除按钮")
	}
	h.a.homePage.week.monthTray = time.Now()
	h.enterHomeEdit()
	if h.a.homePage.week.trayOpen() {
		t.Error("进编辑没收起本月更新的浮层")
	}
	messages := locales.In("zh-Hans")
	for _, m := range homeModules {
		if m.off {
			continue
		}
		title := homeModuleTitle(messages, m.id)
		want := map[string]bool{
			zh.HomeRemoveModule(title):                     true,
			zh.HomeResizeModule(title, zh.HomeWidthFull()): m.span == home.Half,
			zh.HomeResizeModule(title, zh.HomeWidthHalf()): m.span == home.Full,
		}
		for label, on := range want {
			if _, ok := h.tt.AccessNamed(label); ok != on {
				t.Errorf("编辑时 %q 出现 %v，想要 %v", label, ok, on)
			}
		}
	}
	if !h.tt.HasText(zh.HomeNoContent()) || !h.tt.HasText(homeEmptyHintText(locales.In("zh-Hans"), "later")) {
		t.Errorf("编辑时空着的稍后再看没露出来：%q", h.tt.Texts())
	}
	h.click(zh.HomeFinishEditing())
	h.tt.Frame()
	if h.tt.HasText(zh.HomeNoContent()) {
		t.Errorf("点完成还在编辑：%q", h.tt.Texts())
	}

	h.enterHomeEdit()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Error("Esc 没退出编辑")
	}

	h.enterHomeEdit()
	act(func() { h.a.section = sectionLib })()
	h.tt.Frame()
	act(func() { h.a.section = sectionHome })()
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Error("离开首页再回来还在编辑")
	}

	// 编辑时卡片内容不接指针，按哪里都是拖卡片
	h.enterHomeEdit()
	if err := h.tt.Click(zh.HomeContinueAction("", "虚构作品 1", "第 2 话")); err == nil {
		t.Error("编辑时还能点卡片里的按钮")
	}
}

// 卡片中心，窗口 DIP
func (h *harness) cardCenter(title string) (x, y float32) {
	h.t.Helper()
	r, ok := h.tt.Find(title)
	if !ok {
		h.t.Fatalf("没有卡片 %q", title)
	}
	return r.X + r.W/2, r.Y + r.H/2
}

// drag 按住 (x, y) 分几步挪到 (x1, y1)，不松手。
func (h *harness) drag(x, y, x1, y1 float32) {
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.Frame()
	const steps = 8
	for i := 1; i <= steps; i++ {
		f := float32(i) / steps
		h.tt.MoveTo(ui.Point{X: x + (x1-x)*f, Y: y + (y1-y)*f})
		h.tt.Advance(16 * time.Millisecond)
	}
}

func TestHomeEditDragReorders(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	before := h.homeOrder()
	sx, sy := h.cardCenter(zh.HomeModuleStats())
	x, y := h.cardCenter(zh.HomeModuleStale())
	h.drag(x, y, sx, sy)
	h.settle()
	if got := h.homeOrder(); !slices.Equal(got, before) {
		t.Fatalf("还没松手就改了顺序：%v", got)
	}
	if !h.a.homePage.editing {
		t.Fatal("拖着拖着退出了编辑")
	}
	// 阅读统计让到右格
	if nx, ny := h.cardCenter(zh.HomeModuleStats()); ny != sy || nx <= sx {
		t.Errorf("阅读统计没让位：(%v,%v)，原来 (%v,%v)", nx, ny, sx, sy)
	}
	h.tt.Release(ui.Point{X: sx, Y: sy})
	h.settle()
	got := h.homeOrder()
	if slices.Index(got, "stale") != slices.Index(before, "stats") || slices.Index(got, "stats") != slices.Index(before, "stale") {
		t.Errorf("松手后 %v，原来 %v", got, before)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); !slices.Equal(b.Home.Visible(), got) {
		t.Errorf("拖动换位没存进文件：%+v", b.Home)
	}
	if nx, ny := h.cardCenter(zh.HomeModuleStale()); nx != sx || ny != sy {
		t.Errorf("好久没看没落进阅读统计原来的格子：(%v,%v)", nx, ny)
	}

	// 没移动超过 5px 就是点了一下，不换位
	x, y = h.cardCenter(zh.HomeModuleLater())
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.MoveTo(ui.Point{X: x + 3, Y: y + 3})
	h.tt.Release(ui.Point{X: x + 3, Y: y + 3})
	h.settle()
	if !slices.Equal(h.homeOrder(), got) {
		t.Errorf("轻按了一下就换位：%v", h.homeOrder())
	}
}

// 不开减少动画：编辑时卡片抖动（相邻反相），拖动照样换位、落进格子
func TestHomeEditJigglesWithMotion(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	// 本周更新和阅读统计各自异步加载，没到之前不编辑时不占位：要等两者都排上，
	// 否则下面量到的静止位置是空的，或阅读统计随后被本周更新挤到别处
	h.until("首页", func() bool {
		return h.weekLoaded() && h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale())) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	h.settle()
	still, ok := h.tt.Find(zh.HomeModuleStats())
	if !ok {
		t.Fatalf("没有阅读统计卡片；界面文字 %q", h.tt.Texts())
	}
	h.enterHomeEdit()
	h.settle()
	// 两拍各看一眼：同一张卡片位置不同，相邻两张往相反方向偏
	h.tt.Advance(homeBeat)
	a1, _ := h.tt.Find(zh.HomeModuleStats())
	b1, _ := h.tt.Find(zh.HomeModuleStale())
	h.tt.Advance(homeBeat)
	a2, _ := h.tt.Find(zh.HomeModuleStats())
	b2, _ := h.tt.Find(zh.HomeModuleStale())
	if a1.X == a2.X || (a2.X-a1.X)*(b2.X-b1.X) >= 0 {
		t.Errorf("没抖或相邻同相：阅读统计 %v→%v，好久没看 %v→%v", a1.X, a2.X, b1.X, b2.X)
	}
	if d := a1.X - still.X; d > homeJiggle+0.01 || d < -homeJiggle-0.01 {
		t.Errorf("抖得太远：偏了 %v", d)
	}

	sx, sy := h.cardCenter(zh.HomeModuleStats())
	x, y := h.cardCenter(zh.HomeModuleStale())
	h.drag(x, y, sx, sy)
	h.tt.Release(ui.Point{X: sx, Y: sy})
	h.settle()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("开着动画拖动换位后 %v", got)
	}
	if nx, ny := h.cardCenter(zh.HomeModuleStale()); abs(nx-sx) > 1 || abs(ny-sy) > 1 {
		t.Errorf("没落进格子：(%v,%v)，想要 (%v,%v)", nx, ny, sx, sy)
	}

	h.click(zh.HomeFinishEditing())
	h.settle()
	c1, _ := h.tt.Find(zh.HomeModuleStats())
	h.tt.Advance(homeBeat)
	if c2, _ := h.tt.Find(zh.HomeModuleStats()); c1 != c2 {
		t.Errorf("退出编辑后还在抖：%+v → %+v", c1, c2)
	}
}

func abs(v float32) float32 { return max(v, -v) }

func TestHomeEditDragEscPutsBack(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	before := h.homeOrder()
	x, y := h.cardCenter(zh.HomeModuleStale())
	h.drag(x, y, x, y+800)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if !h.a.homePage.editing {
		t.Fatal("拖动中按 Esc 退出了编辑")
	}
	h.tt.Release(ui.Point{X: x, Y: y + 800})
	h.settle()
	if got := h.homeOrder(); !slices.Equal(got, before) {
		t.Errorf("Esc 后松手还是换了位：%v", got)
	}
	if nx, ny := h.cardCenter(zh.HomeModuleStale()); nx != x || ny != y {
		t.Errorf("Esc 后没回原位：(%v,%v)，原来 (%v,%v)", nx, ny, x, y)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.homePage.editing {
		t.Error("放回后再按 Esc 没退出编辑")
	}
}

func TestHomeLongPressLiftsCard(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.until("首页", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	before := h.homeOrder()
	// 按在标题上：卡片里的封面、按钮自己接按压
	head, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	x, y := head.X+head.W/2, head.Y+head.H/2

	// 没按够就移动是普通操作
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.Frame()
	h.tt.Advance(200 * time.Millisecond)
	h.tt.MoveTo(ui.Point{X: x, Y: y + 40})
	h.tt.Advance(time.Second)
	h.tt.Release(ui.Point{X: x, Y: y + 40})
	h.settle()
	if h.a.homePage.editing || !slices.Equal(h.homeOrder(), before) {
		t.Fatalf("没按够长按就拎起了：编辑 %v，顺序 %v", h.a.homePage.editing, h.homeOrder())
	}

	sx, sy := h.cardCenter(zh.HomeModuleStats())
	cx, cy := h.cardCenter(zh.HomeModuleStale())
	h.tt.Press(ui.Point{X: x, Y: y}, 0)
	h.tt.Frame()
	h.tt.Advance(homeHoldFor + 50*time.Millisecond)
	h.tt.Frame()
	if !h.a.homePage.editing {
		t.Fatal("长按没进编辑")
	}
	// 拎着的卡片跟手：按下处离卡片中心多远，挪到阅读统计中心时照样
	tx, ty := sx+(x-cx), sy+(y-cy)
	for i := 1; i <= 8; i++ {
		f := float32(i) / 8
		h.tt.MoveTo(ui.Point{X: x + (tx-x)*f, Y: y + (ty-y)*f})
		h.tt.Advance(16 * time.Millisecond)
	}
	h.tt.Release(ui.Point{X: tx, Y: ty})
	h.settle()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("长按拎起拖到前面后 %v", got)
	}
	if !h.a.homePage.editing {
		t.Error("放下后退出了编辑")
	}
}

func TestHomeEditHandleDragSnaps(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	r, ok := h.tt.Find(zh.HomeResizeModule(zh.HomeModuleStats(), zh.HomeWidthFull()))
	if !ok {
		t.Fatal("没有改宽把手")
	}
	card, _ := h.tt.Find(zh.HomeModuleStats())
	x, y := r.X+r.W/2, r.Y+r.H/2

	// 拖不过中线：松手吸回半宽，也不当成单击切到整宽
	h.drag(x, y, x+100, y)
	h.tt.Frame()
	if live, _ := h.tt.Find(zh.HomeModuleStats()); live.W != card.W+100 {
		t.Errorf("拖把手时宽度没跟手：%v，原来 %v", live.W, card.W)
	}
	if stale, _ := h.tt.Find(zh.HomeModuleStale()); stale.Y != card.Y {
		t.Errorf("还会吸回半宽，旁边的好久没看不该挪走：%+v", stale)
	}
	h.tt.Release(ui.Point{X: x + 100, Y: y})
	h.settle()
	if h.a.homeSpan("stats") != home.Half {
		t.Errorf("没过中线松手成了 %v", h.a.homeSpan("stats"))
	}

	// 过了中线：旁边的卡片按整宽让开，松手吸到整宽
	h.drag(x, y, x+300, y)
	h.settle()
	if stale, _ := h.tt.Find(zh.HomeModuleStale()); stale.Y <= card.Y {
		t.Errorf("要吸到整宽了，好久没看应挪到下一行：%+v", stale)
	}
	h.tt.Release(ui.Point{X: x + 300, Y: y})
	h.settle()
	if h.a.homeSpan("stats") != home.Full {
		t.Fatalf("过了中线松手成了 %v", h.a.homeSpan("stats"))
	}
	if live, _ := h.tt.Find(zh.HomeModuleStats()); live.W != 2*card.W+home.CardGap {
		t.Errorf("吸到整宽后宽 %v", live.W)
	}
}

// 拖动中途和拖把手到一半各出一张图，对照设计稿自查；设了 SUKIMI_HOME_SHOTS 才跑，素材同 TestHomeShots。
func TestHomeEditShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_HOME_SHOTS")
	if dir == "" {
		t.Skip("只在导出首页截图时运行")
	}
	h := homeHarness(t)
	if demo := cmp.Or(os.Getenv("SUKIMI_DEMO_DATA"), demoDataDir); demo != "" {
		if _, err := os.Stat(demo); err == nil {
			if err := useDemoData(h.fake, demo); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h.tt.Resize(float32(1100), float32(1500))
	h.connect()
	h.until("首页", h.homeLoaded)
	h.until("封面", h.tilesCovered)
	scrollTo := func(y float32) {
		act(func() { h.a.homePage.scroll.ScrollTo(0, y) })()
		h.settle()
	}
	scrollTo(h.a.homePage.scroll.MaxY())
	h.enterHomeEdit()
	scrollTo(0)
	for _, label := range []string{zh.HomeModuleStats(), zh.HomeModuleStale(), zh.HomeResizeModule(zh.HomeModuleStats(), zh.HomeWidthFull())} {
		r, ok := h.tt.Find(label)
		if !ok || r.Y < 0 || r.Y+r.H > 1500 {
			t.Fatalf("目标 %q 不在可视窗口内: ok=%v rect=%v", label, ok, r)
		}
	}
	save := func(name string) {
		t.Helper()
		h.tt.Advance(time.Second)
		h.tt.Frame()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, h.tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	for _, dark := range []bool{false, true} {
		h.tt.SetDark(dark)
		name := "light"
		if dark {
			name = "dark"
		}
		sx, sy := h.cardCenter(zh.HomeModuleStats())
		x, y := h.cardCenter(zh.HomeModuleStale())
		h.drag(x, y, sx+60, sy+40)
		save("drag-" + name)
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Release(ui.Point{X: sx + 60, Y: sy + 40})
		h.settle()

		r, _ := h.tt.Find(zh.HomeResizeModule(zh.HomeModuleStats(), zh.HomeWidthFull()))
		hx, hy := r.X+r.W/2, r.Y+r.H/2
		h.drag(hx, hy, hx+260, hy)
		save("resize-" + name)
		// 拖回起点再松手，不改宽
		h.tt.MoveTo(ui.Point{X: hx, Y: hy})
		h.tt.Frame()
		h.tt.Release(ui.Point{X: hx, Y: hy})
		h.settle()
	}
}

func TestHomeEditMovesResizesAndPersists(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.until("首页", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	stats, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStats()))
	if stale.Y != stats.Y || stale.X <= stats.X {
		t.Fatalf("默认时好久没看应在阅读统计右边：%+v %+v", stale, stats)
	}
	// 不进编辑也能右键挪
	h.rowMenu(zh.HomeModuleStale(), zh.HomeMoveEarlier())
	h.tt.Frame()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("右键往前挪后 %v", got)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); !slices.Equal(b.Home.Visible(), h.homeOrder()) {
		t.Errorf("挪动没存进文件：%+v", b.Home)
	}
	// Ctrl + → 挪回去
	h.click(zh.HomeModuleStale())
	h.tt.Key(ui.Ctrl, ui.KeyRight)
	h.tt.Frame()
	if got := h.homeOrder(); slices.Index(got, "stale") < slices.Index(got, "stats") {
		t.Errorf("Ctrl+→ 后 %v", got)
	}
	// macOS 上 Ctrl+←→ 是系统切换空间，改认 ⌘
	setForTest(t, &macUI, true)
	h.tt.Frame()
	h.tt.Key(ui.Super, ui.KeyLeft)
	h.tt.Frame()
	if got := h.homeOrder(); slices.Index(got, "stale") > slices.Index(got, "stats") {
		t.Errorf("⌘+← 后 %v", got)
	}
	h.tt.Key(ui.Super, ui.KeyRight)
	h.tt.Frame()
	macUI = false

	h.enterHomeEdit()
	h.click(zh.HomeResizeModule(zh.HomeModuleStale(), zh.HomeWidthFull()))
	h.tt.Frame()
	h.tt.Frame()
	if h.a.homeSpan("stale") != home.Full {
		t.Fatal("点把手没改成整宽")
	}
	stale, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	stats, _ = h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStats()))
	if stale.Y <= stats.Y || stale.X != stats.X {
		t.Errorf("改成整宽后好久没看应另起一行：%+v %+v", stale, stats)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); b.Home.Size["stale"] != home.Full {
		t.Errorf("宽度没存进文件：%+v", b.Home)
	}
	h.rowMenu(zh.HomeModuleStale(), zh.HomeMakeHalf())
	h.tt.Frame()
	if h.a.homeSpan("stale") != home.Half || h.a.cfg.Home.Size != nil {
		t.Errorf("改回默认宽度后 %+v", h.a.cfg.Home)
	}
}

// 编辑模式外空模块不画：往前挪要越过它，和屏幕上相邻的那张换位。
func TestHomeMoveSkipsEmptyModules(t *testing.T) {
	h := homeEditHarness(t)
	h.fake.Mangas = 4
	h.fake.SetManga(4, apitest.Manga{Title: "虚构作品 4", Author: "甲作者", Unread: 2, Source: 1, Status: "ONGOING", InLibraryAt: 1_700_004_000})
	h.fake.SetChapter(apitest.ChapterID(4, 1), apitest.Chapter{Order: 1, Name: "第 1 话"})
	h.onlyShelves()
	h.connect()
	h.until("首页", func() bool {
		return h.homeLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleRandom()))
	})
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleLater())) {
		t.Fatal("稍后再看该是空的")
	}
	h.rowMenu(zh.HomeModuleRandom(), zh.HomeMoveEarlier())
	h.tt.Frame()
	got := h.homeOrder()
	if slices.Index(got, "random") > slices.Index(got, "stale") {
		t.Errorf("随机推荐没越过空着的稍后再看挪到好久没看前面：%v", got)
	}
	random, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleRandom()))
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	if !(random.Y < stale.Y || (random.Y == stale.Y && random.X < stale.X)) {
		t.Errorf("屏幕上随机推荐 %v 没排到好久没看 %v 前面", random, stale)
	}
}

func TestHomeEditRemovesRestoresAndResets(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	h.click(zh.HomeRemoveModule(zh.HomeModuleStale()))
	h.tt.Frame()
	if l := h.a.cfg.Home; !slices.Equal(l.Hidden, []string{"month", "stale"}) {
		t.Fatalf("移除后存下 %+v", l)
	}
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale())) {
		t.Errorf("移除后还在：%q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessNamed(zh.HomeFinishEditing()); !ok {
		t.Fatal("移除一个后退出了编辑")
	}
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.click(zh.HomeAddWidgetTitle(zh.HomeModuleStale()))
	h.tt.Frame()
	if got := h.homeOrder(); got[len(got)-1] != "stale" || slices.Contains(h.a.cfg.Home.Hidden, "stale") {
		t.Errorf("加回的应接在最后：%v", got)
	}
	if !h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale())) {
		t.Error("加回后没出现")
	}
	h.click(zh.HomeResetLayout()) // 加回一个后面板还开着
	h.tt.Frame()
	if l := h.a.cfg.Home; l.Order != nil || l.Hidden != nil {
		t.Errorf("恢复默认后存下 %+v", l)
	}
	if got := h.homeOrder(); !slices.Equal(got, home.Normalize(home.Layout{}, homeDefaults()).Visible()) {
		t.Errorf("恢复默认后顺序 %v", got)
	}
}

func TestHomeEditRemoveAllKeepsWayBack(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	for _, id := range h.homeOrder() {
		h.click(zh.HomeRemoveModule(homeModuleTitle(locales.In("zh-Hans"), homeModuleByID(id).id)))
		h.tt.Frame()
	}
	if got := h.homeOrder(); len(got) != 0 {
		t.Fatalf("全移除后还有 %v", got)
	}
	h.click(zh.HomeFinishEditing())
	h.tt.Frame()
	h.click(zh.HomeEdit())
	h.tt.Frame()
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.click(zh.HomeAddWidgetTitle(zh.HomeModuleDownloads()))
	h.tt.Frame()
	if got := h.homeOrder(); !slices.Equal(got, []string{"downloads"}) {
		t.Errorf("加回一个后 %v", got)
	}
}

// 最小窗口高 480、模块全移除时，添加面板不伸出窗口，底部的恢复默认还点得到。
func TestHomeEditAddPanelFitsShortWindow(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	for _, id := range h.homeOrder() {
		h.click(zh.HomeRemoveModule(homeModuleTitle(locales.In("zh-Hans"), homeModuleByID(id).id)))
		h.tt.Frame()
	}
	h.tt.Resize(float32(860), float32(480))
	h.tt.Frame()
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.tt.Frame()
	if r, ok := h.tt.Find(zh.HomeResetLayout()); !ok || r.Y+r.H > 480 {
		t.Fatalf("恢复默认排列在 %v，伸出了 480 高的窗口", r)
	}
	h.click(zh.HomeResetLayout())
	h.tt.Frame()
	if l := h.a.cfg.Home; l.Order != nil || l.Hidden != nil {
		t.Errorf("恢复默认后存下 %+v", l)
	}
}

func TestHomeEditRestoringDownloadsPollsThem(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.a.cfg.Home.Hidden = []string{"downloads"}
	h.connect()
	h.enterHomeEdit()
	if n := h.fake.Requests("Downloads"); n != 0 {
		t.Fatalf("藏着还取了 %d 次下载队列", n)
	}
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.click(zh.HomeAddWidgetTitle(zh.HomeModuleDownloads()))
	h.until("加回的下载", func() bool { return h.tt.HasText(zh.HomeDownloadTasks(6)) })
	if n := h.fake.Requests("Downloads"); n == 0 {
		t.Error("加回下载没去取队列")
	}
}

func TestHomeEditRestoringStatsFetchesThem(t *testing.T) {
	heavyTest(t)
	h, _ := statsHarness(t)
	h.tt.Resize(float32(1280), float32(3200))
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "stats")
	h.connect()
	h.enterHomeEdit()
	if n := h.fake.Requests("ReadStats"); n != 0 {
		t.Fatalf("藏着还取了 %d 次", n)
	}
	h.click(zh.HomeAddWidget())
	h.tt.Frame()
	h.click(zh.HomeAddWidgetTitle(zh.HomeModuleStats()))
	h.until("加回的阅读统计", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.HomeStatsWeekDoneAria(3))
	})
	if n := h.fake.Requests("ReadStats"); n != 1 {
		t.Errorf("加回来取了 %d 次，想要 1", n)
	}
	if got := h.homeOrder(); got[len(got)-1] != "stats" {
		t.Errorf("加回的阅读统计应排在最后：%v", got)
	}
}

// 拖把手途中按 Esc 退出编辑：改宽手势跟着作废，之后再动指针卡片不跟着变宽、也不存。
func TestHomeEditEscDuringResizeEndsIt(t *testing.T) {
	heavyTest(t)
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	r, ok := h.tt.Find(zh.HomeResizeModule(zh.HomeModuleStats(), zh.HomeWidthFull()))
	if !ok {
		t.Fatal("没有改宽把手")
	}
	card, _ := h.tt.Find(zh.HomeModuleStats())
	x, y := r.X+r.W/2, r.Y+r.H/2
	h.drag(x, y, x+100, y)
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if h.a.homePage.editing {
		t.Fatal("Esc 没退出编辑")
	}
	h.tt.MoveTo(ui.Point{X: x + 300, Y: y})
	h.settle()
	h.tt.Release(ui.Point{X: x + 300, Y: y})
	h.settle()
	if live, _ := h.tt.Find(zh.HomeModuleStats()); live.W != card.W {
		t.Errorf("退出编辑后卡片还跟着指针改宽：%v，原来 %v", live.W, card.W)
	}
	if h.a.homeSpan("stats") != home.Half || h.a.cfg.Home.Size != nil {
		t.Errorf("退出编辑后还改了宽度：%+v", h.a.cfg.Home)
	}
}
