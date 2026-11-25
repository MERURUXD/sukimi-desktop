package main

import (
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 固定阅读日期，避免默认相对时间在凌晨运行跨日导致用例波动
func weekHarness(t *testing.T, w, h int) *harness {
	t.Helper()
	hh := homeHarness(t)
	pinReads(hh, map[int]int{1: 0, 2: 0, 3: 1})
	hh.tt.SetSize(w, h)
	return hh
}

func pinReads(h *harness, days map[int]int) {
	y, m, d := time.Now().Date()
	for manga, ago := range days {
		at := time.Date(y, m, d-ago, 10, 0, 0, 0, time.Local).Unix()
		for k := 1; k <= h.fake.Chapters; k++ {
			id := apitest.ChapterID(manga, k)
			if c := h.fake.ChapterState(id); c.LastReadAt != 0 {
				c.LastReadAt = at + int64(k)*60
				h.fake.SetChapter(id, c)
			}
		}
	}
}

func TestWeekGeomTiers(t *testing.T) {
	for _, c := range []struct {
		card float32
		tier weekTier
		date bool
	}{
		{398, weekByDay, false}, {499, weekByDay, false},
		{500, weekNarrow, false}, {713, weekNarrow, false}, {714, weekNarrow, true}, {816, weekNarrow, true}, {1133, weekNarrow, true},
		{1134, weekWide, true}, {1636, weekWide, true},
	} {
		g := weekGeomOf(c.card - 2*homeCardPad)
		if want := (c.card - 154) / 7; g.tier != c.tier || g.col != want || (g.col >= weekDateCol) != c.date {
			t.Errorf("卡宽 %v：档 %v、每格 %v，想要档 %v、每格 %v、带日期 %v", c.card, g.tier, g.col, c.tier, want, c.date)
		}
	}
	for n, want := range map[int]float32{1: 96, 2: 96, 3: 70} {
		if got := weekRowH(n); got != want {
			t.Errorf("%d 行时行高 %v，想要 %v", n, got, want)
		}
	}
	if y := weekRowY(2, weekRowH(3)) + weekRowH(3); y > weekBodyH {
		t.Errorf("三行排到 %v，超出正文 %v", y, weekBodyH)
	}
}

func TestPopPlacement(t *testing.T) {
	view := ui.Rect{Y: 40, H: 860}
	for _, c := range []struct {
		name          string
		anchorY, need float32
		up            bool
		h             float32
	}{
		{"下方放得下", 200, 400, false, 400},
		{"下方放不下、上方放得下就翻上去", 700, 400, true, 400},
		{"两边都放不下时去宽裕的一边、截到那边的高度", 300, 800, false, 900 - 12 - 376},
		{"上方更宽裕", 520, 800, true, 520 - 6 - 52},
		{"很高时至少留 popMinH", 860, 2000, true, 860 - 6 - 52},
	} {
		up, h := popSide(c.anchorY, 70, c.need, view)
		if up != c.up || h != c.h {
			t.Errorf("%s：朝上 %v、高 %v，想要 %v、%v", c.name, up, h, c.up, c.h)
		}
	}
	if up, h := popSide(860, 70, 400, ui.Rect{}); up || h != 400 {
		t.Errorf("还不知道可见区时该放下方：朝上 %v、高 %v", up, h)
	}
	if up, h := popSide(890-popGap-popEdge, 70, 2000, ui.Rect{Y: 880, H: 100}); up || h != popMinH {
		t.Errorf("上下都只剩一点时至少 %v 高：朝上 %v、高 %v", popMinH, up, h)
	}
	for _, c := range []struct {
		x, want float32
	}{{0, 0}, {300, 300 + 50 - 200}, {700, 776 - 400}} {
		if got := popX(ui.Rect{X: c.x, W: 100}, 776, 400); got != c.want {
			t.Errorf("格子在 %v 时浮层在 %v，想要 %v", c.x, got, c.want)
		}
	}
	if got := popX(ui.Rect{X: 100, W: 100}, 300, 400); got != 0 {
		t.Errorf("浮层比正文宽时贴左边，却在 %v", got)
	}
	for _, c := range []struct {
		bodyW float32
		n     int
		cols  int
	}{{776, 8, 5}, {776, 3, 3}, {776, 1, 2}, {358, 8, 3}, {200, 8, 2}} {
		if got := popCols(c.bodyW, c.n); got != c.cols {
			t.Errorf("正文 %v、%d 部时一排 %d 部，想要 %d", c.bodyW, c.n, got, c.cols)
		}
	}
	if w := popWidth(5); w != 5*96-16+40 {
		t.Errorf("五列浮层宽 %v", w)
	}
}

func (h *harness) weekLoaded() bool {
	return h.homeLoaded() && h.a.homePage.week.loaded && !h.a.homePage.week.loading
}

func today() home.Day { return home.Days(time.Now())[0] }

func testDayName(d home.Day, offset int) string {
	m := locales.In("zh-Hans")
	switch offset {
	case 0:
		return m.FormatToday()
	case 1:
		return m.FormatYesterday()
	default:
		return m.HomeWeekdayShort(d.Date)
	}
}

func testDayDate(d home.Day) string {
	return homeDateShort(locales.In("zh-Hans"), d.Date)
}

func TestHomeWeekLanesFromFakeData(t *testing.T) {
	saved := weekPage
	weekPage = 2
	t.Cleanup(func() { weekPage = saved })
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	if n := h.fake.Requests("WeekUpdates"); n < 2 {
		t.Errorf("一页两话、三话要翻页，只取了 %d 次", n)
	}
	todayName := testDayName(today(), 0)
	yesterdayName := testDayName(home.Days(time.Now())[1], 1)
	for _, s := range []string{
		zh.HomeNewChapters(3) + " · " + zh.HomeReadWorks(3),
		zh.HomeWeekCellLabel(todayName, zh.HomeLaneFavorite(), "虚构作品 1", zh.HomeWeekCellUpdates(1), zh.HomeShowAll()),
		zh.HomeWeekCellLabel(todayName, zh.HomeLaneUpdates(), zh.HomeWorksAndMore("虚构作品 3", 2), zh.HomeWeekCellUpdates(2), zh.HomeShowAll()),
		zh.HomeWeekCellLabel(todayName, zh.HomeLaneRecent(), zh.HomeWorksAndMore("虚构作品 1", 2), zh.HomeWeekCellReads(2), zh.HomeShowAll()),
		zh.HomeWeekCellLabel(yesterdayName, zh.HomeLaneRecent(), "虚构作品 3", zh.HomeWeekCellReads(1), zh.HomeShowAll()),
		zh.HomeChapters(1), zh.HomeChapters(2), zh.HomeWorks(3),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("这一周没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if h.tt.HasText(testDayName(today(), 0) + " " + zh.HomeLaneUpdates() + "：虚构作品 1") {
		t.Error("特别关心的更新又出现在更新那行")
	}
	week, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	if week.Y >= stale.Y {
		t.Errorf("这一周不在最前：这一周 %v，好久没看 %v", week, stale)
	}
}

func TestHomeWeekHidesEmptyLanes(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	if h.tt.HasText(zh.HomeLaneFavorite()) {
		t.Errorf("没有特别关心，那一行还在：%q", h.tt.Texts())
	}
	if !h.tt.HasText(zh.HomeLaneRecent()) ||
		!h.tt.HasText(zh.HomeWeekCellLabel(testDayName(today(), 0), zh.HomeLaneUpdates(),
			zh.HomeWorksAndMore("虚构作品 3", 3), zh.HomeWeekCellUpdates(3), zh.HomeShowAll())) {
		t.Errorf("更新、最近阅读该在：%q", h.tt.Texts())
	}
}

func TestHomeWeekFirstForSavedLayout(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.a.cfg.Home = home.Layout{Order: []string{"random", "stale", "later"}}
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek())) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleStale()))
	})
	week, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	stale, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStale()))
	if week.Y >= stale.Y {
		t.Errorf("存过顺序的这一周没排在最前：这一周 %v，好久没看 %v", week, stale)
	}
}

func TestHomeWeekTrayOpensSwitchesAndCloses(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	d := testDayName(today(), 0)
	cell := zh.HomeWeekCellLabel(d, zh.HomeLaneUpdates(),
		zh.HomeWorksAndMore("虚构作品 3", 2), zh.HomeWeekCellUpdates(2), "")
	open := func() {
		h.t.Helper()
		h.click(cell + zh.HomeShowAll())
		h.until("托盘", func() bool {
			return h.tt.HasText(zh.HomeWeekPopupTitle(d, zh.HomeLaneUpdates())) && h.tt.HasText(cell+zh.HomeExpanded())
		})
	}
	closed := func(how string) {
		h.t.Helper()
		h.until(how+"收起", func() bool {
			return !h.tt.HasText(zh.HomeWeekPopupTitle(d, zh.HomeLaneUpdates())) && h.tt.HasText(cell+zh.HomeShowAll())
		})
	}

	open()
	for _, s := range []string{
		zh.HomeUpdateSummary(2, 2, 1),
		zh.HomeWeekUnfinishedGroup(1),
		zh.HomeWeekFinishedGroup(1),
		"虚构作品 3，第 2 话",
		"虚构作品 2，第 2 话，" + zh.HomeRead(),
		zh.HomeGoUpdates(),
		zh.HomeCloseTray(),
	} {
		if !h.tt.HasText(s) {
			t.Errorf("托盘里没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	h.click(cell + zh.HomeExpanded())
	closed("再点一下")

	open()
	h.tt.Key(0, ui.KeyEscape)
	closed("Esc ")

	open()
	head, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	h.tt.ClickAt(head.X+head.W+300, head.Y+head.H/2)
	closed("点浮层外面")

	open()
	h.click(zh.HomeCloseTray())
	closed("收起按钮")

	open()
	favorite := zh.HomeWeekCellLabel(d, zh.HomeLaneFavorite(), "虚构作品 1", zh.HomeWeekCellUpdates(1), "")
	h.click(favorite + zh.HomeShowAll())
	h.until("换到特别关心", func() bool {
		return h.tt.HasText(zh.HomeWeekPopupTitle(d, zh.HomeLaneFavorite())) &&
			!h.tt.HasText(zh.HomeWeekPopupTitle(d, zh.HomeLaneUpdates())) &&
			h.tt.HasText(zh.HomeUpdateSummary(1, 1, 1))
	})
	if h.tt.HasText(strings.TrimSuffix(zh.HomeWeekUnfinishedGroup(0), zh.HomeWorks(0))) {
		t.Error("一格里都没读完时不分两段")
	}
	h.click(favorite + zh.HomeExpanded())
	recent := zh.HomeWeekCellLabel(d, zh.HomeLaneRecent(), zh.HomeWorksAndMore("虚构作品 1", 2), zh.HomeWeekCellReads(2), "")
	h.click(recent + zh.HomeShowAll())
	h.until("最近阅读", func() bool {
		return h.tt.HasText(zh.HomeWeekPopupTitle(d, zh.HomeLaneRecent())) &&
			h.tt.HasText("虚构作品 2，第 2 话 · "+zh.HomeFinishedReading()) &&
			slices.Contains(h.tt.Texts(), zh.HomeWeekCellReads(2)) && !h.tt.HasText(" · 0 话 · ")
	})
}

func TestHomeWeekTrayGoTo(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) &&
			h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	d := testDayName(today(), 0)
	for _, c := range []struct {
		cell, button, section string
	}{
		// 从下往上点：回到首页时上一个托盘还开着，盖住的是它下面的几行
		{
			zh.HomeWeekCellLabel(d, zh.HomeLaneRecent(), zh.HomeWorksAndMore("虚构作品 1", 2), zh.HomeWeekCellReads(2), zh.HomeShowAll()),
			zh.HomeGoHistory(),
			sectionHistory,
		},
		{
			zh.HomeWeekCellLabel(d, zh.HomeLaneUpdates(), zh.HomeWorksAndMore("虚构作品 3", 2), zh.HomeWeekCellUpdates(2), zh.HomeShowAll()),
			zh.HomeGoUpdates(),
			sectionUpdate,
		},
		{
			zh.HomeWeekCellLabel(d, zh.HomeLaneFavorite(), "虚构作品 1", zh.HomeWeekCellUpdates(1), zh.HomeShowAll()),
			zh.HomeGoFavorites(),
			sectionLib,
		},
	} {
		h.click(zh.NavHome())
		h.until("首页", func() bool { return h.a.section == sectionHome && h.tt.HasText(c.cell) })
		h.click(c.cell)
		h.until("托盘", func() bool { return h.tt.HasText(c.button) })
		h.click(c.button)
		h.until(c.button, func() bool { return h.a.section == c.section })
		if c.section == sectionLib && h.a.shelf.category != favoriteCategory {
			t.Errorf("去特别关心落在分类 %d", h.a.shelf.category)
		}
	}
}

func TestHomeWeekTrayTileOpensDetailAndReturns(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	d := testDayName(today(), 0)
	cell := zh.HomeWeekCellLabel(d, zh.HomeLaneUpdates(), zh.HomeWorksAndMore("虚构作品 3", 3),
		zh.HomeWeekCellUpdates(3), zh.HomeShowAll())
	h.click(cell)
	h.until("托盘", func() bool { return h.tt.HasText("虚构作品 3，第 2 话") })
	h.click("虚构作品 3，第 2 话")
	h.until("详情", func() bool {
		return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText(zh.DetailBackTo(zh.NavHome()))
	})
	if s := h.a.detail.slot; s != "week:updates-0:3" {
		t.Errorf("从托盘打开的详情记的那一格 %q", s)
	}
	h.click(zh.DetailBackTo(zh.NavHome()))
	h.until("回到首页", func() bool {
		return h.a.detail == nil && h.a.section == sectionHome &&
			h.tt.HasText(zh.HomeWeekPopupTitle(d, zh.HomeLaneUpdates())) && h.tt.HasText("虚构作品 3，第 2 话")
	})
}

// 浮层伸出这一周的卡片底边、压在下面的卡片上，伸出去的那截也点得到。
func TestHomeWeekPopOverCardsTakesClicks(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	head, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	stats, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStats()))
	cell := zh.HomeWeekCellLabel(testDayName(today(), 0), zh.HomeLaneRecent(),
		zh.HomeWorksAndMore("虚构作品 1", 2), zh.HomeWeekCellReads(2), zh.HomeShowAll())
	h.click(cell)
	tile := "虚构作品 2，第 2 话 · " + zh.HomeFinishedReading()
	h.until("浮层", func() bool { return h.tt.HasText(tile) })
	r, _ := h.tt.Find(tile)
	if bottom := head.Y - homeCardPad + home.CardH; r.Y < bottom || r.Y > stats.Y+40 {
		t.Fatalf("浮层里的作品在 %v，该伸出这一周的卡片（底边 %v）压到阅读统计（%v）上", r, bottom, stats.Y)
	}
	if y, _ := h.tt.Find(zh.CommonSectionGroup(zh.HomeModuleStats())); y != stats {
		t.Errorf("浮层把阅读统计挤开了：%v → %v", stats, y)
	}
	h.click(tile)
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 2 })
}

func halfWeek(t *testing.T, height int) *harness {
	t.Helper()
	h := weekHarness(t, 1280, height)
	h.a.cfg.Home = home.Layout{Size: map[string]home.Span{"week": home.Half}}
	if w := home.HalfW(1280-pageLeft-shelfRight) - 2*homeCardPad; weekGeomOf(w).tier != weekByDay {
		t.Fatalf("半宽的这一周（正文 %v）不是按天档", w)
	}
	return h
}

func TestHomeWeekNarrowDayTabs(t *testing.T) {
	heavyTest(t)
	h := halfWeek(t, 1400)
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	days := home.Days(time.Now())
	todayTab := zh.HomeWeekDayItems(testDayName(days[0], 0), testDayDate(days[0]), 5)
	yesterday := zh.HomeWeekDayItems(testDayName(days[1], 1), testDayDate(days[1]), 1)
	thirdDay := zh.HomeWeekDayEmpty(testDayName(days[2], 2), testDayDate(days[2]))
	todayReads := zh.HomeWeekDayRowLabel(testDayName(days[0], 0), zh.HomeLaneRecent(), 2,
		zh.HomeWeekCellReads(2), zh.HomeShowAll())
	for _, s := range []string{todayTab, yesterday, thirdDay,
		zh.HomeWeekDayRowLabel(testDayName(days[0], 0), zh.HomeLaneUpdates(), 3,
			zh.HomeChapters(3), zh.HomeShowAll()), todayReads} {
		if !h.tt.HasText(s) {
			t.Errorf("按天档没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	h.click(todayReads)
	h.until("浮层", func() bool {
		return h.tt.HasText("虚构作品 2，第 2 话 · "+zh.HomeFinishedReading()) &&
			slices.Contains(h.tt.Texts(), zh.HomeWeekCellReads(2)) && !h.tt.HasText(" · 0 话 · ")
	})
	h.click(yesterday)
	yesterdayReads := zh.HomeWeekDayRowLabel(testDayName(days[1], 1), zh.HomeLaneRecent(), 1,
		zh.HomeWeekCellReads(1), zh.HomeShowAll())
	h.until("昨天", func() bool {
		return h.tt.HasText(yesterdayReads) && h.tt.HasText(zh.HomeTodayEmpty()) &&
			!h.tt.HasText("虚构作品 2，第 2 话 · "+zh.HomeFinishedReading())
	})
	if h.a.homePage.week.trayOpen() {
		t.Error("换了一天，前一天的浮层还开着")
	}
	h.click(yesterdayReads)
	h.until("昨天的浮层", func() bool {
		return h.tt.HasText("虚构作品 3，第 1 话") &&
			slices.Contains(h.tt.Texts(), zh.HomeWeekCellReads(1)) && !h.tt.HasText(" · 0 话 · ")
	})
	h.click(thirdDay)
	h.until("没有记录的那天", func() bool {
		n := 0
		for _, s := range h.tt.Texts() {
			if s == zh.HomeTodayEmpty() {
				n++
			}
		}
		return n == 2
	})
}

func TestHomeWeekPartialNote(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.HomeNewChapters(3)+" · "+zh.HomeReadWorks(3))
	})
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op != "RecentReads" {
			return body
		}
		var r struct {
			Data struct {
				Chapters struct {
					Nodes []json.RawMessage `json:"nodes"`
				} `json:"chapters"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &r) != nil || len(r.Data.Chapters.Nodes) == 0 {
			return body
		}
		nodes := r.Data.Chapters.Nodes
		for len(nodes) < recentReadsLimit {
			nodes = append(nodes, nodes[len(nodes)%len(r.Data.Chapters.Nodes)])
		}
		out, _ := json.Marshal(map[string]any{"data": map[string]any{"chapters": map[string]any{"nodes": nodes}}})
		return out
	})
	h.a.homeStale()
	h.until("不全", func() bool {
		return h.tt.HasText(zh.HomeNewChapters(3) + " · " + zh.HomeReadWorks(3) + " · " + zh.HomeWeekPartial())
	})
}

func TestHomeWeekRefetchesNextDay(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.tt.Advance(24 * time.Hour)
	h.until("重取", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
	if got, want := h.a.homePage.week.start, home.WeekStart(h.tt.Now()); got != want {
		t.Errorf("重取的这一周从 %v 起，想要 %v", time.Unix(got, 0), time.Unix(want, 0))
	}
}

func TestHomeWeekRefetchesAfterProgress(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.a.saved(unreadCount{3, 1}, []int{apitest.ChapterID(3, 2)}, func(c *chapter) { c.read = true })
	h.until("重取", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
}

func TestHomeWeekTrayWithMotion(t *testing.T) {
	heavyTest(t)
	h := weekHarness(t, 1280, 1400)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.fake.Mangas = 5
	for id := 4; id <= 5; id++ {
		h.fake.SetManga(id, apitest.Manga{Title: "虚构作品 " + string(rune('0'+id)), Unread: 2, Source: 1, InLibraryAt: 1_700_000_000})
	}
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	d := testDayName(today(), 0)
	cell := strings.TrimSuffix(h.cellLabel(d+" "+zh.HomeLaneUpdates()+"："), zh.HomeShowAll())
	if !strings.Contains(cell, strings.TrimSpace(zh.HomeWorksAndMore("", 5))) {
		t.Fatalf("更新那格该有五部：%q", cell)
	}
	r, _ := h.tt.Find(cell + zh.HomeShowAll())
	h.tt.Move(r.X+r.W/2, r.Y+r.H/2)
	h.tt.Advance(time.Second)
	if os.Getenv("SUKIMI_UI_ARTIFACTS") != "" {
		saveShot(t, h, "week-light-hover-fan.png")
	}
	h.click(cell + zh.HomeShowAll())
	h.tt.Advance(time.Second)
	h.until("托盘", func() bool {
		return h.tt.HasText(zh.HomeWeekPopupTitle(d, zh.HomeLaneUpdates())) && h.tt.HasText("虚构作品 4，第 2 话")
	})
	h.click(zh.HomeCloseTray())
	h.tt.Advance(time.Second)
	h.until("收起", func() bool {
		return !h.tt.HasText(zh.HomeWeekPopupTitle(d, zh.HomeLaneUpdates())) && h.tt.HasText(cell+zh.HomeShowAll())
	})
	h.click(cell + zh.HomeShowAll())
	h.tt.Advance(time.Second)
	h.click("虚构作品 4，第 2 话")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 4 })
}

func TestHomeWeekNarrowShowsEveryEntry(t *testing.T) {
	heavyTest(t)
	const last = 12
	h := halfWeek(t, 2400)
	h.fake.Mangas = last
	y, m, d := time.Now().Date()
	at := time.Date(y, m, d, 10, 0, 0, 0, time.Local).Unix()
	for id := 4; id <= last; id++ {
		h.fake.SetManga(id, apitest.Manga{Title: "读过 " + strconv.Itoa(id), Source: 1, InLibraryAt: 1_700_000_000})
		h.fake.SetChapter(apitest.ChapterID(id, 1), apitest.Chapter{Order: 1, Name: "第 1 话", PageCount: 10, LastPage: 1, LastReadAt: at})
	}
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	fit := weekDayFit(home.HalfW(1280-pageLeft-shelfRight) - 2*homeCardPad)
	reads := last - 3 + 2
	if reads <= fit {
		t.Fatalf("一行放得下 %d 张，%d 部测不到「+N」", fit, reads)
	}
	more := "+" + strconv.Itoa(reads-fit+1)
	row := zh.HomeWeekDayRowLabel(testDayName(today(), 0), zh.HomeLaneRecent(), reads,
		zh.HomeWeekCellReads(reads), zh.HomeShowAll())
	if !h.tt.HasText(more) || !h.tt.HasText(row) {
		t.Fatalf("放不下的该收成 %q；界面文字 %q", more, h.tt.Texts())
	}
	h.click(row)
	for id := 4; id <= last; id++ {
		h.until("浮层里全部列出", func() bool { return h.hasTextLike("读过 "+strconv.Itoa(id)+"，第 1 话", "") })
	}
}

func TestHomeWeekRefetchesAfterLibraryRemoval(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.a.removeLibrary([]int{3})
	h.until("移出", func() bool { return h.fake.Requests("RemoveLibraryMangas") == 1 && h.a.mangaByID(3) == nil })
	h.until("重取", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
}

func TestHomeWeekEmptyThenFailureShowsRetry(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("首页", h.homeLoaded)
	var broken atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch {
		case op == "WeekUpdates" && broken.Load():
			return []byte(`{"errors":[{"message":"断了"}]}`)
		case op == "WeekUpdates" || op == "RecentReads":
			return emptyNodes(t, body)
		}
		return body
	})
	h.a.homeStale()
	h.until("空的一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.HomeWeekEmptyTitle())
	})
	broken.Store(true)
	h.a.homeStale()
	h.until("报错", func() bool { return h.tt.HasText(zh.HomeRetryWeek()) })
}

// 设 SUKIMI_UI_ARTIFACTS=目录 go test -run HomeWeekVisual 可导出这一周和本月更新各档宽度、浮层朝下 / 翻上去的截图；
// 演示素材默认取工作目录的 demo-data，SUKIMI_DEMO_DATA 可指到别处。
func TestHomeWeekVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	shot := func(h *harness, name string) {
		h.tt.Move(1, 1)
		h.tt.Advance(time.Second)
		// 按天档只画选中那天的封面，别的天不会去载
		h.until("封面", func() bool { return (h.a.homeSpan("week") == home.Half || h.weekCovered()) && h.tilesCovered() })
		glassShaderOnCPU = true
		defer func() { glassShaderOnCPU = false }()
		saveShot(t, h, name)
	}
	// at：模块标题滚到窗口里的这个高度
	open := func(dark bool, w, ht int, l home.Layout, module string, at float32) *harness {
		h := homeHarness(t)
		if err := useDemoData(h.fake, cmp.Or(os.Getenv("SUKIMI_DEMO_DATA"), demoDataDir)); err != nil {
			t.Skip("没有演示素材：", err)
		}
		h.fake.Chapters = 8
		for _, id := range []int{2, 5, 9} {
			h.fake.SetGlobalMeta(favoriteKey(id), "1700000000")
		}
		h.a.cfg.Home = l
		h.tt.SetSize(w, ht)
		h.tt.SetDark(dark)
		h.connect()
		h.until(module, func() bool {
			return h.homeLoaded() && h.a.marksReady(marks.Favorite) && h.weekLoaded() &&
				h.tt.HasText(zh.CommonSectionGroup(module))
		})
		if module == zh.HomeModuleMonth() {
			h.until("月历封面", func() bool { return h.a.homePage.week.start <= home.MonthStart(h.tt.Now()) && h.monthCovered() })
		}
		head, _ := h.tt.Find(zh.CommonSectionGroup(module))
		h.tt.Wheel(float32(w)/2, float32(ht)/2, 0, head.Y-at)
		h.tt.Advance(2 * time.Second)
		return h
	}
	cell := func(h *harness, prefix string, last bool) string {
		var s string
		for _, x := range h.tt.Texts() {
			if strings.HasPrefix(x, prefix) && strings.HasSuffix(x, zh.HomeShowAll()) {
				s = x
				if !last {
					break
				}
			}
		}
		if s == "" {
			t.Fatalf("没有 %q 开头的格子；界面文字 %q", prefix, h.tt.Texts())
		}
		return s
	}
	half := home.Layout{Size: map[string]home.Span{"week": home.Half}}
	month := home.Layout{Order: []string{"month", "week"}}

	h := open(false, 1440, 1000, home.Layout{}, zh.HomeModuleWeek(), 90)
	shot(h, "week-light-1440.png")
	h.click(cell(h, testDayName(today(), 0)+" "+zh.HomeLaneUpdates()+"：", false))
	shot(h, "week-light-1440-pop.png")

	h = open(false, 1440, 900, home.Layout{}, zh.HomeModuleWeek(), 900-home.CardH-40)
	h.click(cell(h, testDayName(today(), 0)+" ", true))
	shot(h, "week-light-1440-flip.png")

	h = open(true, 1100, 1000, home.Layout{}, zh.HomeModuleWeek(), 90)
	shot(h, "week-dark-1100.png")
	h.click(cell(h, testDayName(today(), 0)+" ", true))
	shot(h, "week-dark-1100-pop.png")

	h = open(false, 860, 1000, home.Layout{}, zh.HomeModuleWeek(), 90)
	shot(h, "week-light-860.png")

	h = open(false, 1100, 1000, half, zh.HomeModuleWeek(), 90)
	shot(h, "week-light-half.png")
	h.click(cell(h, testDayName(today(), 0)+" ", false))
	shot(h, "week-light-half-pop.png")

	for _, c := range []struct {
		name string
		dark bool
		w    int
	}{{"month-light-1440", false, 1440}, {"month-dark-1100", true, 1100}, {"month-light-860", false, 860}} {
		h = open(c.dark, c.w, 1000, month, zh.HomeModuleMonth(), 90)
		shot(h, c.name+".png")
	}
	h = open(false, 1440, 1000, month, zh.HomeModuleMonth(), 90)
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, zh.HomeMonthDayTodaySuffix()+"，") && strings.Contains(s, "部更新") {
			h.click(s)
			break
		}
	}
	shot(h, "month-light-1440-pop.png")
}

func emptyNodes(t *testing.T, body []byte) []byte {
	t.Helper()
	var r map[string]any
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatal(err)
	}
	ch := r["data"].(map[string]any)["chapters"].(map[string]any)
	ch["nodes"] = []any{}
	if pi, ok := ch["pageInfo"].(map[string]any); ok {
		pi["hasNextPage"] = false
	}
	out, _ := json.Marshal(r)
	return out
}

// 浮层开着时窗口改矮：朝向和高度按新的可见区重定，不伸出窗口。
func TestHomeWeekPopRefitsWhenWindowShrinks(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText(zh.CommonSectionGroup(zh.HomeModuleWeek()))
	})
	cell := zh.HomeWeekCellLabel(testDayName(today(), 0), zh.HomeLaneRecent(),
		zh.HomeWorksAndMore("虚构作品 1", 2), zh.HomeWeekCellReads(2), zh.HomeShowAll())
	h.click(cell)
	tile := "虚构作品 2，第 2 话 · " + zh.HomeFinishedReading()
	h.until("浮层", func() bool { return h.tt.HasText(tile) })
	h.tt.SetSize(1280, 640)
	h.tt.Frame()
	h.tt.Advance(time.Second)
	r, ok := h.tt.Find(tile)
	if !ok || r.Y < 0 || r.Y+r.H > 640 {
		t.Errorf("窗口改成 640 高后浮层里的作品在 %v（找到 %v），伸出了窗口", r, ok)
	}
}
