package main

import (
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
)

// statsHarness 把时钟拨到下一个周三上午十点，三部的六话钉在固定的日子：
// 1 的两话今天、昨天读完；2 第 1 话周一读完、第 2 话今天读了一半；3 第 1 话上周日读完、第 2 话没读过。
// 本周读完 3 话、读过 2 部，连续 4 天（上周日到今天）。
func statsHarness(t *testing.T) (*harness, time.Time) {
	t.Helper()
	h := homeHarness(t)
	h.a.cfg.Home.Hidden = []string{"week", "downloads"}
	y, m, d := time.Now().Date()
	ahead := (int(time.Wednesday) - int(time.Now().Weekday()) + 7) % 7
	if ahead == 0 {
		ahead = 7 // 时钟只能往后拨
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

// statsMonth 是 now 那个月读完了几话（statsHarness 那四话里落在本月的）。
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
	statsPage = 2 // 五话有阅读时间：取三页
	t.Cleanup(func() { statsPage = was })
	h, now := statsHarness(t)
	h.connect()
	h.until("阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText("阅读统计分组") })
	footer := "近 20 周 · " + strconv.Itoa(int(now.Month())) + " 月读完 " + strconv.Itoa(statsMonth(now)) + " 话"
	for _, s := range []string{"按读完的章节算", "本周读完 3 话", "本周读过 2 部", "连续在读 4 天", footer, "少", "多",
		"近 20 周每天读完的章节，越深读得越多"} {
		if !h.tt.HasText(s) {
			t.Errorf("阅读统计没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if n := h.fake.Requests("ReadStats"); n != 3 {
		t.Errorf("取了 %d 页，想要 3", n)
	}
	// 本周读完的三话就是热力图最后一列：周一、周二、周三各一
	sum := h.a.homePage.stats.sum
	last := (home.HeatWeeks - 1) * 7
	if got := sum.Heat[last : last+7]; !slices.Equal(got, []int{1, 1, 1, -1, -1, -1, -1}) {
		t.Errorf("最后一列 %v", got)
	}
}

// 历史里删掉的不算；20 周里一条都没有时整块不出现
func TestHomeStatsHiddenWithoutReads(t *testing.T) {
	h, _ := statsHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = h.tt.Now().Add(time.Hour).Unix()
		}
	}
	h.connect()
	h.until("首页", h.statsLoaded)
	h.tt.Frame()
	if h.tt.HasText("阅读统计分组") {
		t.Errorf("没有阅读记录还显示阅读统计：%q", h.tt.Texts())
	}

	// 只删了今天读完的那一话：本周读完少一话，连续天数不受影响（今天还有读了一半的不算）
	h, _ = statsHarness(t)
	h.fake.Hidden = map[int]int64{apitest.ChapterID(1, 1): h.tt.Now().Add(time.Hour).Unix()}
	h.connect()
	h.until("阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText("本周读完 2 话") })
	if !h.tt.HasText("连续在读 3 天") {
		t.Errorf("今天的删了，连续天数该数到昨天：%q", h.tt.Texts())
	}
}

// 先取到空结果、再重取失败：错误和重试要露出来，点重试能把新读的补上
func TestHomeStatsEmptyThenFailureShowsRetry(t *testing.T) {
	h, _ := statsHarness(t)
	h.fake.Hidden = map[int]int64{}
	for m := 1; m <= 3; m++ {
		for k := 1; k <= 2; k++ {
			h.fake.Hidden[apitest.ChapterID(m, k)] = h.tt.Now().Add(time.Hour).Unix()
		}
	}
	h.connect()
	h.until("首页", h.statsLoaded)

	h.fake.FailDownload("ReadStats", 1)
	h.a.homeStale()
	h.until("重试按钮", func() bool { return h.statsLoaded() && h.tt.HasText("重试阅读统计") })

	h.fake.Hidden = nil
	h.click("重试阅读统计")
	h.until("阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText("本周读完 3 话") })
}

func TestHomeStatsRefetches(t *testing.T) {
	h, now := statsHarness(t)
	h.connect()
	h.until("阅读统计", func() bool { return h.statsLoaded() && h.tt.HasText("连续在读 4 天") })

	// 读过、标过已读（homeStale）：跟着首页一起重取
	before := h.fake.Requests("ReadStats")
	h.fake.SetChapter(apitest.ChapterID(3, 2), apitest.Chapter{Order: 2, Name: "第 2 话", PageCount: 10, Read: true, LastPage: 9,
		LastReadAt: now.Unix()})
	h.a.homeStale()
	h.until("重取", func() bool {
		return h.fake.Requests("ReadStats") > before && h.statsLoaded() && h.tt.HasText("本周读完 4 话") && h.tt.HasText("本周读过 3 部")
	})

	// 过了零点：重取，今天还没读，连续天数数到昨天
	before = h.fake.Requests("ReadStats")
	pinDay(h, now.AddDate(0, 0, 1))
	h.until("第二天", func() bool {
		return h.fake.Requests("ReadStats") > before && h.statsLoaded() && h.tt.HasText("连续在读 4 天") && h.tt.HasText("本周读完 4 话")
	})
	if got := h.a.homePage.stats.sum.Heat[(home.HeatWeeks-1)*7+3]; got != 0 {
		t.Errorf("周四这一格 %d，该是 0（已经到了，没读）", got)
	}
}

// 藏起来的阅读统计不取；加回来那一帧才取
func TestHomeStatsNotFetchedWhileHidden(t *testing.T) {
	h, _ := statsHarness(t)
	h.a.cfg.Home.Hidden = append(h.a.cfg.Home.Hidden, "stats")
	h.connect()
	h.until("首页", func() bool { return h.homeLoaded() && !h.a.homePage.loading })
	h.a.homeStale()
	h.until("重取", func() bool { return h.homeLoaded() && !h.a.homePage.loading })
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("ReadStats"); n != 0 {
		t.Fatalf("藏着还取了 %d 次", n)
	}
	h.a.cfg.Home.Hidden = []string{"week", "downloads"}
	h.until("加回来", func() bool { return h.statsLoaded() && h.tt.HasText("本周读完 3 话") })
	if n := h.fake.Requests("ReadStats"); n != 1 {
		t.Errorf("加回来取了 %d 次，想要 1", n)
	}
}

func TestHomeModuleOrderPlacesStatsAndDownloads(t *testing.T) {
	ids := homeModuleIDs()
	if want := []string{"week", "month", "stats", "stale", "later", "random", "downloads"}; !slices.Equal(ids, want) {
		t.Fatalf("默认顺序 %v", ids)
	}
	// 上一版存下的顺序里没有这几个：放回默认位置；本月更新默认藏起
	got := home.Normalize(home.Layout{Order: []string{"week", "random", "stale", "later"}}, homeDefaults())
	if want := []string{"week", "month", "stats", "random", "downloads", "stale", "later"}; !slices.Equal(got.Order, want) {
		t.Errorf("补上后 %v，想要 %v", got.Order, want)
	}
	if want := []string{"month"}; !slices.Equal(got.Hidden, want) {
		t.Errorf("藏起的 %v，想要 %v", got.Hidden, want)
	}
}

// 量一下大量阅读记录时阅读统计要取几页、多久，和算一次的耗时。
func TestHomeStatsFetchSize(t *testing.T) {
	if os.Getenv("SUKIMI_HOME_PERF") == "" {
		t.Skip("只在量耗时时运行")
	}
	h := homeHarness(t)
	h.a.cfg.Home.Hidden = []string{"week", "downloads"}
	h.fake.Mangas, h.fake.Chapters = 100, 50
	now := h.tt.Now()
	for m := 1; m <= 100; m++ {
		for k := 1; k <= 50; k++ {
			i := (m-1)*50 + k
			at := now.Add(-time.Duration(i%140)*24*time.Hour - time.Duration(i%13)*time.Hour).Unix()
			h.fake.SetChapter(apitest.ChapterID(m, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话", PageCount: 20,
				Read: i%5 != 0, LastPage: 19, LastReadAt: at})
		}
	}
	h.tt.SetSize(1280, 900)
	start := time.Now()
	h.connect()
	h.until("阅读统计", func() bool { return h.statsLoaded() })
	t.Logf("连上到统计取齐：%d 话，%d 页（一页 %d），%.0f ms", len(h.a.homePage.stats.reads), h.fake.Requests("ReadStats"), statsPage,
		float64(time.Since(start).Microseconds())/1000)
	var ms []float64
	for range 5 {
		before, start := h.fake.Requests("ReadStats"), time.Now()
		h.a.homeStale()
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

// 阅读统计和下载并排（藏起别的模块，紧凑排成一行）的截图：近 20 周每天读了几话随机散开。
func TestHomeStatsVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	for _, c := range []struct {
		name string
		w    int
		dark bool
	}{{"stats-light-wide.png", 1280, false}, {"stats-dark-wide.png", 1280, true}, {"stats-light-narrow.png", 860, false}} {
		h := homeHarness(t)
		if err := useDemoData(h.fake, demoDataDir); err != nil {
			t.Skip("没有演示素材：", err)
		}
		h.a.cfg.Home.Hidden = []string{"week", "stale", "later", "random"}
		h.fake.Chapters = 8
		// 拨到周三：最后一列后四格还没到，空着
		y, mo, d := h.tt.Now().Date()
		now := pinDay(h, time.Date(y, mo, d+(int(time.Wednesday)-int(h.tt.Now().Weekday())+6)%7+1, 0, 0, 0, 0, time.Local))
		seed := uint32(7)
		next := func(n int) int {
			seed = seed*1664525 + 1013904223
			return int(seed>>8) % n
		}
		for m := 1; m <= h.fake.Mangas; m++ {
			for k := 1; k <= 8; k++ {
				ago := next(140)
				if next(3) == 0 {
					ago = next(14) // 最近两周读得多一些
				}
				h.fake.SetChapter(apitest.ChapterID(m, k), apitest.Chapter{Order: k, Name: "第 " + strconv.Itoa(k) + " 话", PageCount: 20,
					Read: next(6) != 0, LastPage: 19, LastReadAt: now.Add(-time.Duration(ago)*24*time.Hour - time.Duration(next(10))*time.Hour).Unix()})
			}
		}
		h.fake.SetQueue([]apitest.Download{
			{Manga: 4, Chapter: apitest.ChapterID(4, 7), State: "DOWNLOADING", Progress: 0.32},
			{Manga: 7, Chapter: apitest.ChapterID(7, 2), State: "QUEUED"},
			{Manga: 2, Chapter: apitest.ChapterID(2, 8), State: "FINISHED", Progress: 1},
		})
		h.tt.SetSize(c.w, 900)
		h.tt.SetDark(c.dark)
		h.connect()
		h.until("阅读统计和下载", func() bool {
			return h.statsLoaded() && h.tt.HasText("阅读统计分组") && h.tt.HasText("下载分组")
		})
		head, _ := h.tt.Find("阅读统计分组")
		h.tt.Wheel(700, 500, 0, head.Y-120)
		h.tt.Advance(time.Second)
		h.until("下载的封面", func() bool {
			for _, id := range []int{4, 7, 2} {
				if m := h.a.mangaRef(id, "", ""); m.image == nil {
					return false
				}
			}
			return true
		})
		h.tt.Move(1, 899)
		h.tt.Advance(time.Second)
		glassShaderOnCPU = true
		saveShot(t, h, c.name)
		glassShaderOnCPU = false
	}
}
