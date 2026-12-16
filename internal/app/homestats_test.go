package app

import (
	"cmp"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// 固定至下一个周三 10:00，使测试数据稳定落在本周前三天与上周日
func statsHarness(t *testing.T) (*harness, time.Time) {
	t.Helper()
	h := homeHarness(t)
	act(func() { h.a.cfg.Home.Hidden = []string{"week", "downloads"} })()
	y, m, d := time.Now().Date()
	ahead := (int(time.Wednesday) - int(time.Now().Weekday()) + 7) % 7
	if ahead == 0 {
		ahead = 7
	}
	now := pinDay(h, time.Date(y, m, d+ahead, 0, 0, 0, 0, time.Local))
	at := func(daysAgo, hour int) int64 {
		return time.Date(now.Year(), now.Month(), now.Day()-daysAgo, hour, 0, 0, 0, time.Local).Unix()
	}
	set := func(manga, k int, read bool, last int, readAt int64) {
		h.fake.SetChapter(apitest.ChapterID(manga, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话", PageCount: 10,
			Read: read, LastPage: last, LastReadAt: readAt})
	}
	set(1, 1, true, 9, at(0, 9))
	set(1, 2, true, 9, at(1, 20))
	set(2, 1, true, 9, at(2, 8))
	set(2, 2, false, 4, at(0, 9))
	set(3, 1, true, 9, at(3, 22))
	set(3, 2, false, 0, 0)
	return h, now
}

func (h *harness) statsLoaded() bool {
	return h.homeLoaded() && h.a.homePage.stats.loaded && !h.a.homePage.stats.loading
}

func statsMonth(now time.Time) int {
	n := 0
	for _, ago := range []int{0, 1, 2, 3} {
		if time.Date(now.Year(), now.Month(), now.Day()-ago, 12, 0, 0, 0, time.Local).Month() == now.Month() {
			n++
		}
	}
	return n
}

func TestHomeStatsFromFakeData(t *testing.T) {
	was := statsPage
	statsPage = 2
	t.Cleanup(func() { statsPage = was })
	h, now := statsHarness(t)
	h.connect()
	h.until("阅读统计", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	// 窗口 1000：卡片整行 716，热力图放得下 34 周
	month := zh.HomeStatsMonthAriaMore(zh.HomeStatsMonthDone(int(now.Month())), statsMonth(now), statsMonth(now))
	for _, s := range []string{
		zh.HomeStatsBasis(),
		zh.HomeStatsWeekDoneAria(3),
		zh.HomeStatsWeekReadAria(2),
		zh.HomeStatsStreakAria(4),
		month,
		zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 4),
		zh.HomeStatsLess(),
		zh.HomeStatsMore(),
		zh.HomeStatsHeatAria(zh.HomeStatsRangeWeeks(34)),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("阅读统计没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if n := h.fake.Requests("ReadStats"); n != 3 {
		t.Errorf("取了 %d 页，想要 3", n)
	}
	sum := h.a.homePage.stats.sum
	last := (home.HeatWeeks - 1) * 7
	if got := sum.Heat[last : last+7]; !slices.Equal(got, []int{1, 1, 1, -1, -1, -1, -1}) {
		t.Errorf("最后一列 %v", got)
	}
}

func TestHomeStatsHiddenWithoutReads(t *testing.T) {
	h, _ := statsHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = testerNow(h.tt).Add(time.Hour).Unix()
		}
	}
	h.connect()
	h.until("首页", h.statsLoaded)
	h.tt.Frame()
	if h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats())) {
		t.Errorf("没有阅读记录还显示阅读统计：%q", h.tt.Texts())
	}

	h, _ = statsHarness(t)
	h.fake.Hidden = map[int]int64{apitest.ChapterID(1, 1): testerNow(h.tt).Add(time.Hour).Unix()}
	h.connect()
	h.until("阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeStatsWeekDoneAria(2)) })
	if !h.tt.HasText(zh.HomeStatsStreakAria(3)) {
		t.Errorf("今天的删了，连续天数该数到昨天：%q", h.tt.Texts())
	}
}

func TestHomeStatsEmptyThenFailureShowsRetry(t *testing.T) {
	h, _ := statsHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = testerNow(h.tt).Add(time.Hour).Unix()
		}
	}
	h.connect()
	h.until("首页", h.statsLoaded)

	h.fake.FailDownload("ReadStats", 1)
	act(h.a.homeStale)()
	h.until("重试按钮", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeRetryStats()) })

	h.fake.Hidden = nil
	h.click(zh.HomeRetryStats())
	h.until("阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeStatsWeekDoneAria(3)) })
}

func TestHomeStatsRefetches(t *testing.T) {
	h, now := statsHarness(t)
	h.connect()
	h.until("阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeStatsStreakAria(4)) })

	before := h.fake.Requests("ReadStats")
	h.fake.SetChapter(apitest.ChapterID(3, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 10, Read: true, LastPage: 9,
		LastReadAt: now.Unix()})
	act(h.a.homeStale)()
	h.until("重取", func() bool {
		return h.fake.Requests("ReadStats") > before && h.statsLoaded() &&
			h.tt.HasText(zh.HomeStatsWeekDoneAria(4)) && h.tt.HasText(zh.HomeStatsWeekReadAria(3))
	})

	before = h.fake.Requests("ReadStats")
	pinDay(h, now.AddDate(0, 0, 1))
	h.until("第二天", func() bool {
		return h.fake.Requests("ReadStats") > before && h.statsLoaded() &&
			h.tt.HasText(zh.HomeStatsStreakAria(4)) && h.tt.HasText(zh.HomeStatsWeekDoneAria(4))
	})
	if got := h.a.homePage.stats.sum.Heat[(home.HeatWeeks-1)*7+3]; got != 0 {
		t.Errorf("周四这一格 %d，该是 0（已经到了，没读）", got)
	}
}

func TestHomeStatsNotFetchedWhileHidden(t *testing.T) {
	h, _ := statsHarness(t)
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "stats")
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && !h.a.homePage.loading })
	act(h.a.homeStale)()
	h.until("重取", func() bool { return h.homeLoaded() && !h.a.homePage.loading })
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("ReadStats"); n != 0 {
		t.Fatalf("藏着还取了 %d 次", n)
	}
	act(func() { h.a.cfg.Home.Hidden = []string{"week", "downloads"} })()
	h.until("加回来", func() bool { return h.statsLoaded() && h.tt.HasText(zh.HomeStatsWeekDoneAria(3)) })
	if n := h.fake.Requests("ReadStats"); n != 1 {
		t.Errorf("加回来取了 %d 次，想要 1", n)
	}
}

func TestHomeStatsEnterRollsOnce(t *testing.T) {
	h, _ := statsHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("阅读统计", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	// 数字从 0 长出来，读屏标签一开始就是终值
	if !h.tt.HasText(zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 0)) || !h.tt.HasText(zh.HomeStatsWeekDoneAria(3)) {
		t.Fatalf("刚出现时：%q", h.tt.Texts())
	}
	h.tt.Advance(2 * time.Second)
	if !h.tt.HasText(zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 4)) {
		t.Fatalf("入场过后：%q", h.tt.Texts())
	}
	h.tt.Frame()
	if h.tt.FrameRequested() {
		t.Error("入场播完还在要帧")
	}
	before := h.fake.Requests("ReadStats")
	act(h.a.homeStale)()
	h.until("重取", func() bool { return h.fake.Requests("ReadStats") > before && h.statsLoaded() })
	if !h.tt.HasText(zh.HomeStatsRangeRead(zh.HomeStatsRangeWeeks(34), 4)) {
		t.Errorf("重取后又从 0 播了一遍：%q", h.tt.Texts())
	}
}

func TestHomeStatsWidthRules(t *testing.T) {
	// 设计稿「卡片版」各窗口宽度：卡片外宽 → 几项数字、几周、右边放不放「读得最多」
	for _, c := range []struct {
		card    float32
		figures int
		weeks   int
		side    bool
	}{
		{398, 3, 17, false},
		{568, 4, 26, false},
		{576, 4, 27, false},
		{808, 5, 39, false},
		{816, 5, 39, false},
		{1156, 6, 53, false},
		{1636, 6, 53, true},
	} {
		inner := c.card - 2*homeCardPad
		if got := statsFigures(c.card); got != c.figures {
			t.Errorf("卡宽 %v：%d 项数字，想要 %d", c.card, got, c.figures)
		}
		if got := heatWeeks(inner); got != c.weeks {
			t.Errorf("卡宽 %v：%d 周，想要 %d", c.card, got, c.weeks)
		}
		if got := statsSide(inner); got != c.side {
			t.Errorf("卡宽 %v：读得最多 %v，想要 %v", c.card, got, c.side)
		}
	}
}
func TestHomeModuleOrderPlacesStatsAndDownloads(t *testing.T) {
	ids := homeDefaults().Order
	if want := []string{"continue", "week", "month", "stats", "stale", "later", "random", "downloads"}; !slices.Equal(ids, want) {
		t.Fatalf("默认顺序 %v", ids)
	}
	got := home.Normalize(home.Layout{Order: []string{"week", "random", "stale", "later"}}, homeDefaults())
	if want := []string{"continue", "week", "month", "stats", "random", "downloads", "stale", "later"}; !slices.Equal(got.Order, want) {
		t.Errorf("补上后 %v，想要 %v", got.Order, want)
	}
	if want := []string{"month"}; !slices.Equal(got.Hidden, want) {
		t.Errorf("藏起的 %v，想要 %v", got.Hidden, want)
	}
}

// 设 SUKIMI_HOME_PERF=1 可运行性能基准。
func TestHomeStatsFetchSize(t *testing.T) {
	if os.Getenv("SUKIMI_HOME_PERF") == "" {
		t.Skip("只在量耗时时运行")
	}
	h := homeHarness(t)
	act(func() { h.a.cfg.Home.Hidden = []string{"week", "downloads"} })()
	h.fake.Mangas, h.fake.Chapters = 100, 50
	now := testerNow(h.tt)
	for m := 1; m <= 100; m++ {
		for k := 1; k <= 50; k++ {
			i := (m-1)*50 + k
			at := now.Add(-time.Duration(i%371)*24*time.Hour - time.Duration(i%13)*time.Hour).Unix()
			h.fake.SetChapter(apitest.ChapterID(m, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话", PageCount: 20,
				Read: i%5 != 0, LastPage: 19, LastReadAt: at})
		}
	}
	h.tt.Resize(float32(1280), float32(900))
	start := time.Now()
	h.connect()
	h.until("阅读统计", func() bool { return h.statsLoaded() })
	t.Logf("连上到统计取齐：%d 话，%d 页（一页 %d），%.0f ms", len(h.a.homePage.stats.reads), h.fake.Requests("ReadStats"), statsPage,
		float64(time.Since(start).Microseconds())/1000)
	var ms []float64
	for range 5 {
		before, start := h.fake.Requests("ReadStats"), time.Now()
		act(h.a.homeStale)()
		h.until("重取", func() bool { return h.fake.Requests("ReadStats") > before && h.statsLoaded() })
		ms = append(ms, float64(time.Since(start).Microseconds())/1000)
	}
	t.Logf("homeStale 后重取 5 次：%v ms", ms)
	start = time.Now()
	for range 20 {
		h.a.homePage.stats.rev++
		h.a.homeStatsSum(h.a.homePage)
	}
	t.Logf("算一次统计（%d 话）：%.2f ms", len(h.a.homePage.stats.reads), float64(time.Since(start).Microseconds())/1000/20)
}

// 设 SUKIMI_UI_ARTIFACTS=目录 可导出截图：按设计稿「卡片版」的几种窗口宽度出图，外加一张悬停浮层。
func TestHomeStatsVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	for _, c := range []struct {
		name  string
		w     int
		full  bool
		dark  bool
		hover bool
	}{
		{"stats-860.png", 860, false, false, false},
		{"stats-1100-half.png", 1100, false, false, false},
		{"stats-1100-full-dark.png", 1100, true, true, false},
		{"stats-1440-half-dark.png", 1440, false, true, false},
		{"stats-1440-full.png", 1440, true, false, false},
		{"stats-1920-full.png", 1920, true, false, false},
		{"stats-1920-full-dark.png", 1920, true, true, false},
		{"stats-hover.png", 1440, true, false, true},
	} {
		h := homeHarness(t)
		if err := useDemoData(h.fake, cmp.Or(os.Getenv("SUKIMI_DEMO_DATA"), demoDataDir)); err != nil {
			t.Skip("没有演示素材：", err)
		}
		h.a.cfg.Home.Hidden = []string{"continue", "week", "stale", "later", "random", "downloads"}
		if c.full {
			h.a.cfg.Home = home.SetSpan(h.a.cfg.Home, homeDefaults(), "stats", home.Full)
		}
		h.fake.Chapters = 12
		// 拨到周三，使最后一列后四格留空
		y, mo, d := testerNow(h.tt).Date()
		now := pinDay(h, time.Date(y, mo, d+(int(time.Wednesday)-int(testerNow(h.tt).Weekday())+6)%7+1, 0, 0, 0, 0, time.Local))
		seed := uint32(7)
		next := func(n int) int {
			seed = seed*1664525 + 1013904223
			return int(seed>>8) % n
		}
		for m := 1; m <= h.fake.Mangas; m++ {
			for k := 1; k <= h.fake.Chapters; k++ {
				ago := next(371)
				if next(3) == 0 {
					ago = next(30)
				}
				h.fake.SetChapter(apitest.ChapterID(m, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话", PageCount: 20,
					Read: next(6) != 0, LastPage: 19, LastReadAt: now.Add(-time.Duration(ago)*24*time.Hour - time.Duration(next(10))*time.Hour).Unix()})
			}
		}
		h.tt.Resize(float32(c.w), float32(700))
		h.tt.SetDark(c.dark)
		h.connect()
		h.until("阅读统计", func() bool {
			return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
		})
		h.until("统计里的封面", func() bool {
			s := h.a.homePage.stats.sum
			top := make([]int, len(s.Top))
			for i, w := range s.Top {
				top[i] = w.Manga
			}
			week := func(id int) []int { return s.WeekSources[id] }
			for i, ids := range [][]int{s.WeekWorks, top} {
				works, _ := h.a.statWorks(ids, []func(int) []int{week, countSources(s.Top)}[i], 3)
				for _, m := range works {
					if h.a.cover(m) == nil {
						return false
					}
				}
			}
			return true
		})
		h.tt.Advance(2 * time.Second)
		if c.hover {
			heat, ok := h.tt.Find(zh.HomeStatsHeatAria(zh.HomeStatsRangeYear()))
			if !ok {
				t.Fatalf("找不到热力图：%q", h.tt.Texts())
			}
			// 倒数第三列第三行
			h.tt.MoveTo(ui.Point{X: heat.X + heat.W - 2*heatStep - heatCell/2, Y: heat.Y + heatTop + 2*heatStep + heatCell/2})
			h.tt.Advance(time.Second)
		} else {
			h.tt.MoveTo(ui.Point{X: 1, Y: 699})
		}
		h.tt.Advance(time.Second)
		setForTest(t, &glassShaderOnCPU, true)
		saveShot(t, h, c.name)
		setForTest(t, &glassShaderOnCPU, false)
	}
}

// 热力图每列从周一排起：标着「一」「三」「五」的那几行，悬停出来的日期正是周一、周三、周五。
func TestHomeStatsWeekdayLabelsMatchRows(t *testing.T) {
	h, _ := statsHarness(t)
	h.tt.Resize(testerW, 900) // 热力图下半截在默认窗口之外，指针到不了
	h.connect()
	h.until("阅读统计", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	h.tt.Advance(5 * time.Second)
	heat, ok := h.tt.Find(zh.HomeStatsHeatAria(zh.HomeStatsRangeWeeks(34)))
	if !ok {
		t.Fatalf("没找到热力图；界面文字 %q", h.tt.Texts())
	}
	for _, day := range []string{"一", "三", "五"} {
		label, ok := h.tt.Find(day)
		if !ok {
			t.Fatalf("没有星期标签 %q", day)
		}
		h.tt.MoveTo(ui.Point{X: heat.X + heat.W - heatStep - heatCell/2, Y: label.Y + label.H/2})
		h.tt.Advance(time.Second)
		want := "周" + day
		hit := false
		for _, s := range h.tt.Texts() {
			if strings.Contains(s, " 日 "+want) {
				hit = true
			}
		}
		if !hit {
			t.Errorf("标着「%s」的那行悬停出来不是%s：%q", day, want, h.tt.Texts())
		}
	}
}

// 指着的格子弹大、移开后缩回，都要走过一段，而不是一下变大变小。
func TestHomeStatsHeatCellGrowsOnHover(t *testing.T) {
	h, _ := statsHarness(t)
	h.tt.Resize(testerW, 900)
	h.connect()
	h.until("阅读统计", func() bool {
		return h.statsLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStats()))
	})
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Advance(5 * time.Second)
	heat, ok := h.tt.Find(zh.HomeStatsHeatAria(zh.HomeStatsRangeWeeks(34)))
	if !ok {
		t.Fatalf("没找到热力图；界面文字 %q", h.tt.Texts())
	}
	// 今天（周三）在最后一列第三行，放大到头时伸出约 3.6，盖满左边 3 宽的空隙。
	// 弹簧一帧走约一个像素：远端（离格子 3）刚指上去时还露底，近端（离格子 1）刚移开时还盖着。
	cell := ui.Point{X: heat.X + heat.W - heatCell/2, Y: heat.Y + heatTop + 2*heatStep + heatCell/2}
	gap := func(far bool) [4]uint8 {
		img := h.tt.Image()
		k := float32(img.Bounds().Dx()) / testerW
		x := cell.X - heatCell/2 - 0.5
		if far {
			x = cell.X - heatCell/2 - heatGap + 0.5
		}
		c := img.RGBAAt(int(x*k), int(cell.Y*k))
		return [4]uint8{c.R, c.G, c.B, c.A}
	}
	bare := gap(true)
	h.tt.MoveTo(cell)
	h.tt.Frame()
	if got := gap(true); got != bare {
		t.Errorf("刚指上去第一帧格子就放大到头：空隙 %v，原本 %v", got, bare)
	}
	h.tt.Advance(time.Second)
	full := gap(true)
	if full == bare || gap(false) != full {
		t.Fatalf("指着的格子没放大：空隙 %v / %v，原本 %v", full, gap(false), bare)
	}
	h.tt.MoveTo(ui.Point{X: 1, Y: 899})
	h.tt.Frame()
	if got := gap(false); got == bare {
		t.Errorf("移开后第一帧格子就缩回：贴着格子的空隙 %v，原本 %v", got, bare)
	}
	h.tt.Advance(time.Second)
	if got := gap(false); got != bare {
		t.Errorf("移开后格子没缩回：空隙 %v，原本 %v", got, bare)
	}
}
