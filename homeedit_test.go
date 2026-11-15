package main

import (
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const homeEditHintText = "正在编辑首页：用箭头调顺序，眼睛图标先藏起来。半宽、整宽是每个模块定好的。"

// homeEditHarness 开一个够高的窗口，模块区不用滚就都在。
func homeEditHarness(t *testing.T) *harness {
	t.Helper()
	h := homeHarness(t)
	h.tt.SetSize(1280, 1900)
	return h
}

// homeBottom 滚到首页最底下：「编辑首页」在那里。
func (h *harness) homeBottom() {
	h.a.homePage.list.ScrollToEnd()
	h.tt.Frame()
	h.tt.Frame()
}

func (h *harness) enterHomeEdit() {
	h.t.Helper()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("好久没看分组") })
	h.homeBottom()
	h.click("编辑首页")
	h.until("编辑首页", func() bool { return h.tt.HasText(homeEditHintText) })
	h.a.homePage.list.ScrollTo(0, 0)
	h.tt.Frame()
}

func (h *harness) homeOrder() []string { return h.a.homeLayout().Visible() }

func TestHomeEditEntersAndExits(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("好久没看分组") })
	before, _ := h.tt.Find("好久没看分组")
	if _, ok := h.tt.Access("「好久没看」往前挪"); ok {
		t.Fatal("没进编辑就有挪动按钮")
	}
	h.a.homePage.week.tray = weekCell{"read", 0}
	h.enterHomeEdit()
	if h.a.homePage.week.trayOpen() {
		t.Error("进编辑没收起这一周的托盘")
	}
	for _, m := range homeModules {
		if m.off {
			if _, ok := h.tt.Access("把「" + m.title + "」加回首页"); !ok {
				t.Errorf("默认藏起的 %q 不在藏起来的那排", m.title)
			}
			continue
		}
		for _, label := range []string{"「" + m.title + "」往前挪", "「" + m.title + "」往后挪", "藏起「" + m.title + "」"} {
			if _, ok := h.tt.Access(label); !ok {
				t.Errorf("编辑时没有 %q", label)
			}
		}
	}
	// 淡底画在模块底下，模块本身不挪：标题的横向位置和平时一样
	if after, _ := h.tt.Find("好久没看分组"); after.X != before.X || after.W != before.W {
		t.Errorf("进编辑后标题从 %+v 挪到了 %+v", before, after)
	}
	// 稍后再看是空的：编辑时照样露出来，能挪能藏
	if !h.tt.HasText("稍后再看分组") || !h.tt.HasText("现在没有内容，有了才会出现在首页") {
		t.Errorf("编辑时空着的稍后再看没露出来：%q", h.tt.Texts())
	}
	h.homeBottom()
	h.click("完成编辑首页")
	h.tt.Frame()
	if h.tt.HasText(homeEditHintText) || h.tt.HasText("稍后再看分组") {
		t.Errorf("点完成还在编辑：%q", h.tt.Texts())
	}
	if _, ok := h.tt.Access("「好久没看」往前挪"); ok {
		t.Error("点完成后挪动按钮还在")
	}

	h.enterHomeEdit()
	h.a.section = sectionLib
	h.tt.Frame()
	h.a.section = sectionHome
	h.tt.Frame()
	if h.a.homePage.editing || h.tt.HasText(homeEditHintText) {
		t.Error("离开首页再回来还在编辑")
	}

	// 从页头进阅读器读完回来，也不在编辑了
	h.enterHomeEdit()
	h.click("继续阅读《虚构作品 1》第 2 话")
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到首页", func() bool { return h.a.screen == screenMain && h.a.section == sectionHome })
	if h.a.homePage.editing || h.tt.HasText(homeEditHintText) {
		t.Error("读完回到首页还在编辑")
	}
}

func TestHomeEditMovesAndPersists(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	first, last := "「这一周」往前挪", "「下载」往后挪"
	for _, label := range []string{first, last} {
		if b, ok := h.tt.Access(label); !ok || !b.Disabled {
			t.Errorf("%q 应是用不了的：%+v", label, b)
		}
	}
	if b, _ := h.tt.Access("「这一周」往后挪"); b.Disabled {
		t.Error("这一周往后挪不该是用不了的")
	}
	stale, _ := h.tt.Find("好久没看分组")
	stats, _ := h.tt.Find("阅读统计分组")
	if stale.X <= stats.X {
		t.Fatalf("默认时好久没看应在阅读统计右边：%+v %+v", stale, stats)
	}
	h.click("「好久没看」往前挪")
	h.tt.Frame()
	if want := []string{"week", "stale", "stats", "later", "random", "downloads", "month"}; !slices.Equal(h.a.cfg.Home.Order, want) {
		t.Fatalf("挪完存下的顺序 %v，想要 %v", h.a.cfg.Home.Order, want)
	}
	stale, _ = h.tt.Find("好久没看分组")
	stats, _ = h.tt.Find("阅读统计分组")
	if stale.X >= stats.X {
		t.Errorf("挪完好久没看应在阅读统计左边：%+v %+v", stale, stats)
	}
	h.click("「下载」往前挪")
	h.tt.Frame()
	want := []string{"week", "stale", "stats", "later", "downloads", "random"}
	if got := h.homeOrder(); !slices.Equal(got, want) {
		t.Fatalf("再挪一次 %v，想要 %v", got, want)
	}
	// 换一个程序读同一份配置，还是这个顺序
	b := newApp(loadConfig(filepath.Dir(h.a.cfg.path)), nil, func(func()) {})
	t.Cleanup(b.stop)
	if got := b.homeLayout().Visible(); !slices.Equal(got, want) {
		t.Errorf("重开后顺序 %v，想要 %v", got, want)
	}
	h.click("「好久没看」往后挪")
	h.tt.Frame()
	if got := h.homeOrder(); got[1] != "stats" || got[2] != "stale" {
		t.Errorf("往后挪回去 %v", got)
	}
}

func TestHomeEditHidesRestoresAndResets(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	h.click("藏起「好久没看」")
	h.tt.Frame()
	if l := h.a.cfg.Home; !slices.Equal(l.Hidden, []string{"month", "stale"}) || l.Order[len(l.Order)-1] != "stale" {
		t.Fatalf("藏起后存下 %+v", l)
	}
	if h.tt.HasText("好久没看分组") || !h.tt.HasText("藏起来的") {
		t.Errorf("藏起后界面 %q", h.tt.Texts())
	}
	if _, ok := h.tt.Access("「这一周」往前挪"); !ok {
		t.Fatal("藏起一个后退出了编辑")
	}
	h.click("藏起「这一周」")
	h.tt.Frame()
	// 这一周藏了，阅读统计成了头一个
	if b, _ := h.tt.Access("「阅读统计」往前挪"); !b.Disabled {
		t.Error("藏起这一周后阅读统计应不能再往前挪")
	}
	h.click("把「好久没看」加回首页")
	h.tt.Frame()
	if l := h.a.cfg.Home; !slices.Equal(l.Hidden, []string{"month", "week"}) {
		t.Fatalf("加回后藏着的 %v", l.Hidden)
	}
	if got, want := h.homeOrder(), []string{"stats", "later", "random", "downloads", "stale"}; !slices.Equal(got, want) {
		t.Errorf("加回的应接在最后：%v，想要 %v", got, want)
	}
	if !h.tt.HasText("好久没看分组") {
		t.Error("加回后没出现")
	}

	h.homeBottom()
	h.click("恢复默认")
	h.tt.Frame()
	if l := h.a.cfg.Home; l.Order != nil || l.Hidden != nil {
		t.Errorf("恢复默认后存下 %+v", l)
	}
	if b := loadConfig(filepath.Dir(h.a.cfg.path)); b.Home.Order != nil || b.Home.Hidden != nil {
		t.Errorf("恢复默认没存进文件：%+v", b.Home)
	}
	if got := h.homeOrder(); !slices.Equal(got, homeDefaults().Visible()) {
		t.Errorf("恢复默认后顺序 %v", got)
	}
}

func TestHomeEditHideAllKeepsWayBack(t *testing.T) {
	h := homeEditHarness(t)
	h.connect()
	h.enterHomeEdit()
	for _, id := range homeDefaults().Visible() {
		h.click("藏起「" + homeModuleByID(id).title + "」")
		h.tt.Frame()
	}
	if got := h.a.cfg.Home.Hidden; !slices.Equal(got, append([]string{"month"}, homeDefaults().Visible()...)) {
		t.Fatalf("全藏起后 %v", got)
	}
	h.homeBottom()
	h.click("完成编辑首页")
	h.tt.Frame()
	h.homeBottom()
	if _, ok := h.tt.Access("编辑首页"); !ok {
		t.Fatalf("全藏起后找不到编辑首页：%q", h.tt.Texts())
	}
	h.click("编辑首页")
	h.tt.Frame()
	h.click("把「下载」加回首页")
	h.tt.Frame()
	if got := h.homeOrder(); !slices.Equal(got, []string{"downloads"}) {
		t.Errorf("加回一个后 %v", got)
	}
}

func TestHomeEditRestoringDownloadsPollsThem(t *testing.T) {
	h := homeEditHarness(t)
	h.a.cfg.Home.Hidden = []string{"downloads"}
	h.connect()
	h.enterHomeEdit()
	if n := h.fake.Requests("Downloads"); n != 0 {
		t.Fatalf("藏着还取了 %d 次下载队列", n)
	}
	h.click("把「下载」加回首页")
	h.until("加回的下载", func() bool { return h.tt.HasText("6 个任务") })
	if n := h.fake.Requests("Downloads"); n == 0 {
		t.Error("加回下载没去取队列")
	}
}

func TestHomeEditRestoringStatsFetchesThem(t *testing.T) {
	h, _ := statsHarness(t)
	h.tt.SetSize(1280, 1900)
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "stats")
	h.connect()
	h.enterHomeEdit()
	if n := h.fake.Requests("ReadStats"); n != 0 {
		t.Fatalf("藏着还取了 %d 次", n)
	}
	h.click("把「阅读统计」加回首页")
	h.until("加回的阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText("本周读完 3 话") })
	if n := h.fake.Requests("ReadStats"); n != 1 {
		t.Errorf("加回来取了 %d 次，想要 1", n)
	}
	if got := h.homeOrder(); got[len(got)-1] != "stats" {
		t.Errorf("加回的阅读统计应排在最后：%v", got)
	}
}

func TestHomeEditVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	shot := func(h *harness, name string) {
		glassShaderOnCPU = true
		defer func() { glassShaderOnCPU = false }()
		saveShot(t, h, name)
	}
	for _, c := range []struct {
		name string
		dark bool
		w    int
	}{{"light-wide", false, 1280}, {"dark-wide", true, 1280}, {"light-narrow", false, 860}} {
		h := homeHarness(t)
		if err := useDemoData(h.fake, demoDataDir); err != nil {
			t.Skip("没有演示素材：", err)
		}
		h.fake.Chapters = 8
		for i, id := range []int{9, 12, 15, 18, 21} {
			h.fake.SetGlobalMeta(laterKey(id), strconv.FormatInt(time.Now().Add(-time.Duration(i+1)*26*time.Hour).Unix(), 10))
		}
		h.tt.SetSize(c.w, 900)
		h.tt.SetDark(c.dark)
		h.connect()
		h.until("首页和封面", func() bool { return h.homeLoaded() && h.tilesCovered() })
		h.homeBottom()
		h.click("编辑首页")
		h.tt.Frame()
		h.click("藏起「随机推荐」")
		h.until("编辑", func() bool { return h.tt.HasText("藏起来的") })
		h.a.homePage.list.ScrollTo(0, ui.Start)
		h.tt.Frame()
		// 说明那行停在窗口上方：说明、模块的按钮、淡底都在画面里
		hint, _ := h.tt.Find(homeEditHintText)
		h.tt.Wheel(700, 500, 0, hint.Y-90)
		h.tt.Advance(time.Second)
		h.until("封面", h.tilesCovered)
		h.tt.Move(1, 899)
		h.tt.Advance(time.Second)
		shot(h, "edit-"+c.name+".png")
		h.homeBottom()
		h.tt.Move(1, 899)
		h.tt.Advance(time.Second)
		shot(h, "edit-"+c.name+"-bottom.png")
	}
}

// 淡底：平时没有，进编辑后垫上；不减少动画时淡入，减少动画时第一帧就在。
func TestHomeEditFill(t *testing.T) {
	for _, reduce := range []bool{true, false} {
		h := homeEditHarness(t)
		h.tt.SetPreferences(ui.Preferences{ReduceMotion: reduce, TextScale: 1})
		h.connect()
		h.until("首页", func() bool { return h.homeLoaded() && h.tt.HasText("好久没看分组") })
		pixel := func() color.RGBA {
			r, _ := h.tt.Find("好久没看分组")
			return h.tt.Image().RGBAAt(int(r.X)-8, int(r.Y+r.H/2))
		}
		plain := pixel()
		h.homeBottom()
		h.click("编辑首页")
		h.a.homePage.list.ScrollTo(0, ui.Start)
		h.tt.Frame()
		h.tt.Frame()
		if first := pixel(); reduce && first == plain {
			t.Error("减少动画时淡底没有马上出现")
		} else if !reduce && first != plain {
			t.Error("淡底没有淡入，第一帧就在")
		}
		h.tt.Advance(time.Second)
		if pixel() == plain {
			t.Errorf("减少动画 %v：编辑时模块底下没有淡底", reduce)
		}
	}
}
