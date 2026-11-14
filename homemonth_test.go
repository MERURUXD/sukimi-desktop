package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/egoist/mygo/ui"
)

// dayName 是 t 那天的「M 月 D 日」，照需求直接拼，不借 internal/home。
func dayName(t time.Time) string {
	return strconv.Itoa(int(t.Month())) + " 月 " + strconv.Itoa(t.Day()) + " 日"
}

// todayCell 是假服务端默认数据下今天那一格的读屏标签：三部今天都抓到第 2 话。
func todayCell() string { return todayCellAt(time.Now()) }

func todayCellAt(now time.Time) string { return dayName(now) + "（今天），3 部更新 3 话" }

func monthMeta(n int) string { return monthMetaAt(time.Now(), n) }

func monthMetaAt(now time.Time, n int) string {
	return strconv.Itoa(int(now.Month())) + " 月 · 新章节 " + strconv.Itoa(n) + " 话"
}

// needsMonthFetch：月历第一格比这一周早，切到月要多取一次。月初几天这一周已经盖住了月历前面那些天，不用取。
func needsMonthFetch(now time.Time) bool { return home.Since(now, true) < home.WeekStart(now) }

// toMonth 切到月视图，等月历那些天取齐。
func (h *harness) toMonth() {
	h.t.Helper()
	h.click("月")
	h.until("月历", func() bool { return h.weekLoaded() && h.tt.HasText(todayCell()) })
}

func TestHomeMonthSwitchTogglesViewsAndMeta(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool { return h.weekLoaded() && h.tt.HasText("这一周分组") })
	if got := h.a.homePage.week.start; got != home.WeekStart(time.Now()) {
		t.Errorf("没看月视图时就从 %v 起取，该只取这一周", time.Unix(got, 0))
	}
	weekCell := today().Name + " 更新：虚构作品 3 等 3 部，3 话新章节。"
	h.click(weekCell + "点开看全部")
	h.until("周视图的托盘", func() bool { return h.tt.HasText(today().Name + " · 更新") })
	before := h.fake.Requests("WeekUpdates")

	h.toMonth()
	want := 0
	if needsMonthFetch(time.Now()) {
		want = 1
	}
	if n := h.fake.Requests("WeekUpdates") - before; n != want {
		t.Errorf("头一次切到月该取 %d 次月历那些天，取了 %d 次", want, n)
	}
	for _, s := range []string{monthMeta(3), "周一", "周日", strconv.Itoa(int(time.Now().Month())) + " 月的更新日历"} {
		if !h.tt.HasText(s) {
			t.Errorf("月视图没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if h.tt.HasText(weekCell+"点开看全部") || h.tt.HasText(weekCell+"已展开") || h.tt.HasText(today().Name+" · 更新") {
		t.Error("切到月，周视图的格子或托盘还在")
	}
	if got, want := h.a.homePage.week.start, home.Since(time.Now(), true); got != want {
		t.Errorf("月视图的更新从 %v 起，想要 %v", time.Unix(got, 0), time.Unix(want, 0))
	}

	fetched := h.fake.Requests("WeekUpdates")
	h.click("周")
	h.until("周视图", func() bool { return h.tt.HasText(weekCell + "点开看全部") })
	if !h.tt.HasText("新章节 3 话 · 读了 3 部") || h.tt.HasText(monthMeta(3)) {
		t.Errorf("切回周，副文没换回来；界面文字 %q", h.tt.Texts())
	}
	if h.tt.HasText(today().Name + " · 更新") {
		t.Error("切回周，之前的托盘又开着")
	}
	h.click("月")
	h.until("又到月", func() bool { return h.tt.HasText(todayCell()) })
	h.click("周")
	h.until("又回周", func() bool { return h.tt.HasText(weekCell + "点开看全部") })
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("WeekUpdates"); n != fetched {
		t.Errorf("周、月来回切，又取了 %d 次更新", n-fetched)
	}
}

func TestHomeMonthCellsAndTray(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	h.toMonth()
	h.until("迷你封面", h.monthCovered)
	if !h.tt.HasText("3 话") {
		t.Errorf("今天那格没写几话；界面文字 %q", h.tt.Texts())
	}
	for id := 1; id <= 3; id++ {
		if h.a.mangaByID(id) == nil {
			t.Fatalf("书库里没有 %d", id)
		}
	}
	title := dayName(time.Now()) + " · 更新"

	// 没更新的、还没到的日子不是按钮：点了不出托盘
	y, m, d := time.Now().Date()
	tomorrow := time.Date(y, m, d+1, 12, 0, 0, 0, time.Local)
	empty := []string{dayName(tomorrow) + "，还没到"}
	if home.MonthStart(time.Now()) < time.Date(y, m, d, 0, 0, 0, 0, time.Local).Unix() {
		yesterday := time.Date(y, m, d-1, 12, 0, 0, 0, time.Local)
		empty = append(empty, dayName(yesterday)+"，没有更新")
	}
	for _, s := range empty {
		if !h.tt.HasText(s) {
			t.Fatalf("没有 %q；界面文字 %q", s, h.tt.Texts())
		}
		_ = h.tt.Click(s)
		h.tt.Advance(time.Second)
		if h.tt.HasText(title) || h.a.homePage.week.trayOpen() {
			t.Errorf("点 %q 开了托盘", s)
		}
	}

	open := func() {
		h.t.Helper()
		h.click(todayCell())
		h.until("托盘", func() bool { return h.tt.HasText(title) })
	}
	closed := func(how string) {
		h.t.Helper()
		h.until(how+"收起", func() bool { return !h.tt.HasText(title) && !h.a.homePage.week.trayOpen() })
	}
	open()
	for _, s := range []string{"3 部 · 3 话 · 2 部没读完", "没读完 · 2 部", "读完了 · 1 部",
		"虚构作品 1，第 2 话", "虚构作品 3，第 2 话", "虚构作品 2，第 2 话，已读", "去更新页", "收起"} {
		if !h.tt.HasText(s) {
			t.Errorf("托盘里没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	h.click(todayCell())
	closed("再点一下")
	open()
	h.tt.Key(0, ui.KeyEscape)
	closed("Esc ")
	open()
	h.click("收起")
	closed("收起按钮")
	open()
	h.click("去更新页")
	h.until("更新页", func() bool { return h.a.section == sectionUpdate })
}

func TestHomeMonthTrayTileOpensDetailAndReturns(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	h.toMonth()
	h.click(todayCell())
	h.until("托盘", func() bool { return h.tt.HasText("虚构作品 3，第 2 话") })
	h.click("虚构作品 3，第 2 话")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText("返回首页") })
	if s, want := h.a.detail.slot, "month:"+time.Now().Format("0102")+":3"; s != want {
		t.Errorf("从月历托盘打开的详情记的那一格 %q，想要 %q", s, want)
	}
	h.click("返回首页")
	h.until("回到首页", func() bool {
		return h.a.detail == nil && h.a.section == sectionHome && h.tt.HasText(dayName(time.Now())+" · 更新") && h.tt.HasText("虚构作品 3，第 2 话")
	})
}

func TestHomeMonthNarrow(t *testing.T) {
	h := weekHarness(t, 860, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	if h.a.homePage.wide {
		t.Fatal("860 宽该是窄窗口")
	}
	h.toMonth()
	if !h.tt.HasText(monthMeta(3)) || !h.tt.HasText("周一") {
		t.Errorf("窄窗口的月视图不全；界面文字 %q", h.tt.Texts())
	}
	h.click(todayCell())
	h.until("托盘", func() bool {
		return h.tt.HasText(dayName(time.Now())+" · 更新") && h.tt.HasText("虚构作品 3，第 2 话")
	})
}

// 读过一话（homeStale）、过了零点，月历那些天都重取，起点跟着日子走
func TestHomeMonthRefetches(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	h.toMonth()
	before := h.fake.Requests("WeekUpdates")
	id := apitest.ChapterID(3, 2)
	c := h.fake.ChapterState(id)
	c.Read = true
	h.fake.SetChapter(id, c)
	h.a.homeStale()
	h.until("读过后重取", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
	h.until("读完的那部", func() bool { return h.tt.HasText(todayCell()) })
	h.click(todayCell())
	h.until("托盘", func() bool { return h.tt.HasText("3 部 · 3 话 · 1 部没读完") })
	if got, want := h.a.homePage.week.start, home.Since(h.tt.Now(), true); got != want {
		t.Errorf("重取的起点 %v，想要 %v", time.Unix(got, 0), time.Unix(want, 0))
	}

	before = h.fake.Requests("WeekUpdates")
	h.tt.Advance(24 * time.Hour)
	h.until("第二天重取", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
	if got, want := h.a.homePage.week.start, home.Since(h.tt.Now(), true); got != want {
		t.Errorf("第二天的起点 %v，想要 %v", time.Unix(got, 0), time.Unix(want, 0))
	}
	if !h.tt.HasText(dayName(h.tt.Now()) + "（今天），没有更新") {
		t.Errorf("第二天的今天那格不对；界面文字 %q", h.tt.Texts())
	}
}

// 月视图取坏了：露出报错和重试，模块不消失，切回周的分段还在
func TestHomeMonthFailureShowsRetry(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "WeekUpdates" {
			return []byte(`{"errors":[{"message":"断了"}]}`)
		}
		return body
	})
	before := h.fake.Requests("WeekUpdates")
	h.click("月")
	if !needsMonthFetch(time.Now()) {
		// 月初切到月不用再取，那就让它重取一次来出错
		h.until("月历", func() bool { return h.tt.HasText(todayCell()) })
		h.a.homeStale()
	}
	h.until("报错", func() bool { return h.tt.HasText("重试这一周") && !h.a.homePage.week.loading })
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("WeekUpdates") - before; n != 1 {
		t.Errorf("取坏了自己又试了：取了 %d 次", n)
	}
	h.click("周")
	h.until("周视图还在", func() bool {
		return h.tt.HasText(today().Name + " 更新：虚构作品 3 等 3 部，3 话新章节。点开看全部")
	})
}

// pinDay 把测试窗口和假服务端的时钟拨到 day 那天上午十点（只能往后拨）。
func pinDay(h *harness, day time.Time) time.Time {
	h.t.Helper()
	at := time.Date(day.Year(), day.Month(), day.Day(), 10, 0, 0, 0, time.Local)
	if d := at.Sub(h.tt.Now()); d > 0 {
		h.tt.Advance(d)
	} else {
		h.t.Fatalf("拨不回 %v", at)
	}
	h.fake.Now = h.tt.Now()
	return h.tt.Now()
}

// 下个月 1 号：这一周比月历第一格早，切到月不用再取，月历照样画全
func TestHomeMonthFirstOfMonthNeedsNoFetch(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	y, m, _ := h.tt.Now().Date()
	now := pinDay(h, time.Date(y, m+1, 1, 0, 0, 0, 0, time.Local))
	if needsMonthFetch(now) {
		t.Fatalf("%v 的这一周该比月历第一格早", now)
	}
	h.connect()
	h.until("这一周", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.click("月")
	h.until("月历", func() bool { return h.tt.HasText(todayCellAt(now)) && h.tt.HasText(monthMetaAt(now, 3)) })
	h.tt.Advance(time.Second)
	if n := h.fake.Requests("WeekUpdates") - before; n != 0 {
		t.Errorf("1 号切到月又取了 %d 次", n)
	}
}

// 月底那天开着月视图，过了零点进下个月：重取，月历换成下个月的
func TestHomeMonthRefetchesNextMonth(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	y, m, _ := h.tt.Now().Date()
	last := pinDay(h, time.Date(y, m+2, 0, 0, 0, 0, 0, time.Local))
	h.connect()
	h.until("这一周", h.weekLoaded)
	h.click("月")
	h.until("这个月", func() bool {
		return h.weekLoaded() && h.tt.HasText(todayCellAt(last)) && h.tt.HasText(monthMetaAt(last, 3))
	})
	before := h.fake.Requests("WeekUpdates")
	next := pinDay(h, last.AddDate(0, 0, 1))
	h.until("下个月", func() bool {
		return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() && h.tt.HasText(todayCellAt(next)) && h.tt.HasText(monthMetaAt(next, 3))
	})
	if got, want := h.a.homePage.week.start, home.Since(next, true); got != want {
		t.Errorf("下个月的起点 %v，想要 %v", time.Unix(got, 0), time.Unix(want, 0))
	}
}

// monthCovered：月历里叠着的迷你封面都拿到了。
func (h *harness) monthCovered() bool {
	p := h.a.homePage
	if p == nil || !p.week.loaded {
		return false
	}
	for _, d := range h.a.weekMonth(p).Days {
		for _, e := range d.Entries[:min(weekStack, len(d.Entries))] {
			if h.a.weekManga(p, e.Manga).image == nil {
				return false
			}
		}
	}
	return true
}

// 月视图截图对照设计稿：SUKIMI_UI_ARTIFACTS=目录 go test -run HomeMonthVisual
func TestHomeMonthVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	shot := func(h *harness, name string) {
		glassShaderOnCPU = true
		defer func() { glassShaderOnCPU = false }()
		saveShot(t, h, name)
	}
	open := func(dark bool, w int) *harness {
		h := homeHarness(t)
		if err := useDemoData(h.fake, demoDataDir); err != nil {
			t.Skip("没有演示素材：", err)
		}
		h.fake.Chapters = 40
		h.tt.SetSize(w, 900)
		h.tt.SetDark(dark)
		h.connect()
		h.until("这一周", func() bool { return h.homeLoaded() && h.weekLoaded() })
		h.click("月")
		h.until("月历和封面", func() bool {
			return h.weekLoaded() && h.a.homePage.week.start <= home.MonthStart(h.tt.Now()) && h.monthCovered()
		})
		head, _ := h.tt.Find("这一周分组")
		h.tt.Wheel(700, 500, 0, head.Y-90)
		h.tt.Move(1, 899)
		h.tt.Advance(2 * time.Second)
		return h
	}
	h := open(false, 1280)
	shot(h, "month-light-wide.png")

	h = open(true, 1280)
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, "（今天），") && strings.Contains(s, "部更新") {
			h.click(s)
			break
		}
	}
	h.tt.Move(1, 899)
	h.tt.Advance(time.Second)
	h.until("托盘的封面", h.tilesCovered)
	shot(h, "month-dark-wide-tray.png")

	h = open(false, 860)
	shot(h, "month-light-narrow.png")
}

// 月历那些天的更新有多少、取几页、要多久：假服务端放 72 部 × 100 话，按每两话一天往前排。
// SUKIMI_HOME_PERF=1 go test -run HomeMonthFetchSize -v
func TestHomeMonthFetchSize(t *testing.T) {
	if os.Getenv("SUKIMI_HOME_PERF") == "" {
		t.Skip("只在量耗时时运行")
	}
	h := homeHarness(t)
	h.fake.Mangas, h.fake.Chapters = 72, 100
	h.tt.SetSize(1280, 900)
	h.connect()
	h.until("这一周", h.weekLoaded)
	weekReq, weekUps := h.fake.Requests("WeekUpdates"), len(h.a.homePage.week.ups)
	start := time.Now()
	before := h.fake.Requests("WeekUpdates")
	h.click("月")
	h.until("月历", func() bool {
		w := h.a.homePage.week
		return w.loaded && !w.loading && w.start <= home.MonthStart(h.tt.Now())
	})
	first := time.Since(start)
	pages := h.fake.Requests("WeekUpdates") - before
	t.Logf("周视图：%d 话，%d 页", weekUps, weekReq)
	t.Logf("头一次切到月：%d 话，%d 页（一页 %d），%.0f ms", len(h.a.homePage.week.ups), pages, weekPage, float64(first.Microseconds())/1000)
	var weekMs, readsMs []float64
	for range 5 {
		start := time.Now()
		h.a.homeStale()
		var w, r time.Duration
		h.until("重取", func() bool {
			p := h.a.homePage
			if w == 0 && !p.stale && p.week.loaded && !p.week.loading {
				w = time.Since(start)
			}
			if r == 0 && !p.stale && !p.loading {
				r = time.Since(start)
			}
			return w > 0 && r > 0
		})
		weekMs = append(weekMs, float64(w.Microseconds())/1000)
		readsMs = append(readsMs, float64(r.Microseconds())/1000)
	}
	t.Logf("homeStale 后重取 5 次：月历那些天 %v ms；同时取的最近阅读 %v ms", weekMs, readsMs)
	start = time.Now()
	for range 20 {
		h.a.homePage.week.rev++ // 逼着重排月历
		h.a.weekMonth(h.a.homePage)
	}
	t.Logf("排一次月历（%d 话）：%.2f ms", len(h.a.homePage.week.ups), float64(time.Since(start).Microseconds())/1000/20)
}

// 这七天什么都没有时，标题和「周 / 月」还在，能切到月历；从月切回空的周也还能再切回来
func TestHomeWeekEmptyKeepsMonthSwitch(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("首页", h.homeLoaded)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "WeekUpdates" || op == "RecentReads" {
			return emptyNodes(t, body)
		}
		return body
	})
	h.a.homeStale()
	h.until("空的一周", func() bool {
		return h.weekLoaded() && h.tt.HasText("这一周分组") && h.tt.HasText("这七天没有新章节，也没有阅读记录") && h.tt.HasText("按周或按月看")
	})
	h.click("月")
	h.until("月历", func() bool { return h.a.homePage.week.mode == 1 && h.tt.HasText("按周或按月看") })
	h.click("周")
	h.until("回到周", func() bool { return h.a.homePage.week.mode == 0 && h.tt.HasText("按周或按月看") })
}
