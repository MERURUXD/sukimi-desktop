package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

// weekHarness 是宽窗口的首页，假服务端的三部：今天都抓到第 2 话（2 读完了，1、3 没读）；
// 读过的几话钉在固定的日子：1 和 2 今天，3 昨天（默认按 i×7 小时前排，凌晨跑会跨到前一天）。
func weekHarness(t *testing.T, w, h int) *harness {
	t.Helper()
	hh := homeHarness(t)
	pinReads(hh, map[int]int{1: 0, 2: 0, 3: 1})
	hh.tt.SetSize(w, h)
	return hh
}

// pinReads 把 manga 读过的那几话的阅读时间改到 daysAgo 天前上午十点（同一部的几话差一分钟）。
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

func (h *harness) weekLoaded() bool {
	return h.homeLoaded() && h.a.homePage.week.loaded && !h.a.homePage.week.loading
}

func today() home.Day { return home.Days(time.Now())[0] }

func TestHomeWeekLanesFromFakeData(t *testing.T) {
	saved := weekPage
	weekPage = 2 // 三话分两页，翻页要取齐才换上
	t.Cleanup(func() { weekPage = saved })
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) && h.tt.HasText("这一周分组")
	})
	if n := h.fake.Requests("WeekUpdates"); n < 2 {
		t.Errorf("一页两话、三话要翻页，只取了 %d 次", n)
	}
	for _, s := range []string{
		"新章节 3 话 · 读了 3 部",
		"今天 特别关心：虚构作品 1，1 话新章节。点开看全部",
		"今天 更新：虚构作品 3 等 2 部，2 话新章节。点开看全部",
		"今天 最近阅读：虚构作品 1 等 2 部，读了 2 部。点开看全部",
		"昨天 最近阅读：虚构作品 3，读了 1 部。点开看全部",
		"1 话", "2 话", "3 部",
	} {
		if !h.tt.HasText(s) {
			t.Errorf("这一周没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if h.tt.HasText(today().Name + " 更新：虚构作品 1") {
		t.Error("特别关心的更新又出现在更新那行")
	}
	// 这一周排在模块区最前
	week, _ := h.tt.Find("这一周分组")
	stale, _ := h.tt.Find("好久没看分组")
	if week.Y >= stale.Y {
		t.Errorf("这一周不在最前：这一周 %v，好久没看 %v", week, stale)
	}
}

func TestHomeWeekHidesEmptyLanes(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool { return h.weekLoaded() && h.tt.HasText("这一周分组") })
	if h.tt.HasText("特别关心") {
		t.Errorf("没有特别关心，那一行还在：%q", h.tt.Texts())
	}
	if !h.tt.HasText("最近阅读") || !h.tt.HasText("今天 更新：虚构作品 3 等 3 部，3 话新章节。点开看全部") {
		t.Errorf("更新、最近阅读该在：%q", h.tt.Texts())
	}
}

// 上一版存下的首页顺序里没有这一周：它照样排在最前
func TestHomeWeekFirstForSavedLayout(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.a.cfg.Home = home.Layout{Order: []string{"random", "stale", "later"}}
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.tt.HasText("这一周分组") && h.tt.HasText("好久没看分组")
	})
	week, _ := h.tt.Find("这一周分组")
	stale, _ := h.tt.Find("好久没看分组")
	if week.Y >= stale.Y {
		t.Errorf("存过顺序的这一周没排在最前：这一周 %v，好久没看 %v", week, stale)
	}
}

func TestHomeWeekTrayOpensSwitchesAndCloses(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) && h.tt.HasText("这一周分组")
	})
	d := today().Name
	cell := d + " 更新：虚构作品 3 等 2 部，2 话新章节。"
	open := func() {
		h.t.Helper()
		h.click(cell + "点开看全部")
		h.until("托盘", func() bool { return h.tt.HasText(d+" · 更新") && h.tt.HasText(cell+"已展开") })
	}
	closed := func(how string) {
		h.t.Helper()
		h.until(how+"收起", func() bool { return !h.tt.HasText(d+" · 更新") && h.tt.HasText(cell+"点开看全部") })
	}

	open()
	for _, s := range []string{"2 部 · 2 话 · 1 部没读完", "没读完 · 1 部", "读完了 · 1 部",
		"虚构作品 3，第 2 话", "虚构作品 2，第 2 话，已读", "去更新页", "收起"} {
		if !h.tt.HasText(s) {
			t.Errorf("托盘里没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	h.click(cell + "已展开")
	closed("再点一下")

	open()
	h.tt.Key(0, ui.KeyEscape)
	closed("Esc ")

	open()
	h.click("收起")
	closed("收起按钮")

	// 托盘盖在下面几行上，换一格点上面那行的
	open()
	h.click(d + " 特别关心：虚构作品 1，1 话新章节。点开看全部")
	h.until("换到特别关心", func() bool {
		return h.tt.HasText(d+" · 特别关心") && !h.tt.HasText(d+" · 更新") && h.tt.HasText("1 部 · 1 话 · 1 部没读完")
	})
	if h.tt.HasText("没读完 · ") {
		t.Error("一格里都没读完时不分两段")
	}
	h.click(d + " 特别关心：虚构作品 1，1 话新章节。已展开")
	h.click(d + " 最近阅读：虚构作品 1 等 2 部，读了 2 部。点开看全部")
	h.until("最近阅读", func() bool {
		return h.tt.HasText(d+" · 最近阅读") && h.tt.HasText("虚构作品 2，第 2 话 · 读完了")
	})
}

func TestHomeWeekTrayGoTo(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.fake.SetGlobalMeta(favoriteKey(1), "1700000000")
	h.connect()
	h.until("这一周", func() bool {
		return h.weekLoaded() && h.a.marksReady(marks.Favorite) && h.tt.HasText("这一周分组")
	})
	d := today().Name
	for _, c := range []struct {
		cell, button, section string
	}{
		// 从下往上点：回到首页时上一个托盘还开着，盖住的是它下面的几行
		{d + " 最近阅读：虚构作品 1 等 2 部，读了 2 部。点开看全部", "去历史", sectionHistory},
		{d + " 更新：虚构作品 3 等 2 部，2 话新章节。点开看全部", "去更新页", sectionUpdate},
		{d + " 特别关心：虚构作品 1，1 话新章节。点开看全部", "去书库的特别关心", sectionLib},
	} {
		h.click("首页")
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
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool { return h.weekLoaded() && h.tt.HasText("这一周分组") })
	d := today().Name
	h.click(d + " 更新：虚构作品 3 等 3 部，3 话新章节。点开看全部")
	h.until("托盘", func() bool { return h.tt.HasText("虚构作品 3，第 2 话") })
	h.click("虚构作品 3，第 2 话")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 3 && h.tt.HasText("返回首页") })
	if s := h.a.detail.slot; s != "week:updates-0:3" {
		t.Errorf("从托盘打开的详情记的那一格 %q", s)
	}
	h.click("返回首页")
	// 托盘还开着，封面才有地方飞回去
	h.until("回到首页", func() bool {
		return h.a.detail == nil && h.a.section == sectionHome && h.tt.HasText(d+" · 更新") && h.tt.HasText("虚构作品 3，第 2 话")
	})
}

func TestHomeWeekNarrowDayTabs(t *testing.T) {
	h := weekHarness(t, 1000, 1400)
	h.connect()
	h.until("这一周", func() bool { return h.weekLoaded() && h.tt.HasText("这一周分组") })
	days := home.Days(time.Now())
	todayTab := days[0].Name + "（" + days[0].Date + "），5 项"
	yesterday := days[1].Name + "（" + days[1].Date + "），1 项"
	for _, s := range []string{todayTab, yesterday, days[2].Name + "（" + days[2].Date + "），没有", "虚构作品 2，第 2 话，已读", "3 话新章节", "读了 2 部"} {
		if !h.tt.HasText(s) {
			t.Errorf("窄窗口没有 %q；界面文字 %q", s, h.tt.Texts())
		}
	}
	if h.tt.HasText("虚构作品 3，第 1 话") {
		t.Error("昨天读的出现在今天")
	}
	h.click(yesterday)
	h.until("昨天", func() bool {
		return h.tt.HasText("虚构作品 3，第 1 话") && !h.tt.HasText("虚构作品 2，第 2 话，已读")
	})
	if h.tt.HasText("3 话新章节") {
		t.Error("昨天没有更新，更新那行还在")
	}
	h.click(days[2].Name + "（" + days[2].Date + "），没有")
	h.until("没有记录的那天", func() bool { return h.tt.HasText("这一天没有更新，也没有阅读记录") })
}

// 最近阅读一次只取 150 话：取满了、最旧的还在这一周里，副文要说更早几天可能不全
func TestHomeWeekPartialNote(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", func() bool { return h.weekLoaded() && h.tt.HasText("新章节 3 话 · 读了 3 部") })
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
	h.until("不全", func() bool { return h.tt.HasText("新章节 3 话 · 读了 3 部 · 更早几天可能不全") })
}

// 过了零点，这一周挪一天，更新重取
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

// 读过一话回来，这一周的更新也重取（读完的那话不再算没读）
func TestHomeWeekRefetchesAfterProgress(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.a.saved(unreadCount{3, 1}, []int{apitest.ChapterID(3, 2)}, func(c *chapter) { c.read = true })
	h.until("重取", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
}

// 动画开着（正式版默认）：托盘弹出后完全不透明、点得到，悬停的格子散开，收起后不留东西
func TestHomeWeekTrayWithMotion(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.fake.Mangas = 5
	for id := 4; id <= 5; id++ {
		h.fake.SetManga(id, apitest.Manga{Title: "虚构作品 " + string(rune('0'+id)), Unread: 2, Source: 1, InLibraryAt: 1_700_000_000})
	}
	h.connect()
	h.until("这一周", func() bool { return h.weekLoaded() && h.tt.HasText("这一周分组") })
	d := today().Name
	cell := strings.TrimSuffix(h.cellLabel(d+" 更新："), "点开看全部")
	if !strings.Contains(cell, "等 5 部") {
		t.Fatalf("更新那格该有五部：%q", cell)
	}
	r, _ := h.tt.Find(cell + "点开看全部")
	h.tt.Move(r.X+r.W/2, r.Y+r.H/2)
	h.tt.Advance(time.Second)
	if os.Getenv("SUKIMI_UI_ARTIFACTS") != "" {
		saveShot(t, h, "week-light-hover-fan.png")
	}
	h.click(cell + "点开看全部")
	h.tt.Advance(time.Second)
	h.until("托盘", func() bool { return h.tt.HasText(d+" · 更新") && h.tt.HasText("虚构作品 4，第 2 话") })
	h.click("收起")
	h.tt.Advance(time.Second)
	h.until("收起", func() bool { return !h.tt.HasText(d+" · 更新") && h.tt.HasText(cell+"点开看全部") })
	h.click(cell + "点开看全部")
	h.tt.Advance(time.Second)
	h.click("虚构作品 4，第 2 话")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 4 })
}

// 窄窗口没有托盘：一天里的作品比一排多时往下接着排，一部都不能丢
func TestHomeWeekNarrowShowsEveryEntry(t *testing.T) {
	h := weekHarness(t, 1000, 2400)
	h.fake.Mangas = 8
	y, m, d := time.Now().Date()
	at := time.Date(y, m, d, 10, 0, 0, 0, time.Local).Unix()
	for id := 4; id <= 8; id++ {
		h.fake.SetManga(id, apitest.Manga{Title: "读过 " + strconv.Itoa(id), Source: 1, InLibraryAt: 1_700_000_000})
		h.fake.SetChapter(apitest.ChapterID(id, 1), apitest.Chapter{Order: 1, Name: "第 1 话", PageCount: 10, LastPage: 1, LastReadAt: at})
	}
	h.connect()
	h.until("这一周", func() bool { return h.weekLoaded() && h.tt.HasText("这一周分组") })
	if cols := tileCols(1000 - pageLeft - shelfRight); cols >= 7 {
		t.Fatalf("窗口太宽，一排就放得下 %d 部，测不到换行", cols)
	}
	for id := 4; id <= 8; id++ {
		if !h.hasTextLike("读过 "+strconv.Itoa(id)+"，第 1 话", "") {
			t.Errorf("今天读的「读过 %d」没显示出来；界面文字 %q", id, h.tt.Texts())
		}
	}
}

// 移出书库后这一周要重取：只取书库里的更新，缓存里的不会自己消失
func TestHomeWeekRefetchesAfterLibraryRemoval(t *testing.T) {
	h := weekHarness(t, 1280, 1400)
	h.connect()
	h.until("这一周", h.weekLoaded)
	before := h.fake.Requests("WeekUpdates")
	h.a.removeLibrary([]int{3})
	h.until("移出", func() bool { return h.fake.Requests("RemoveLibraryMangas") == 1 && h.a.mangaByID(3) == nil })
	h.until("重取", func() bool { return h.fake.Requests("WeekUpdates") > before && h.weekLoaded() })
}

// 上次这一周是空的、这次重取失败：模块不能整个藏起来，要露出报错和重试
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
	h.until("空的一周", func() bool { return h.weekLoaded() && h.tt.HasText("这七天没有新章节，也没有阅读记录") })
	broken.Store(true)
	h.a.homeStale()
	h.until("报错", func() bool { return h.tt.HasText("重试这一周") })
}

// emptyNodes 把回包里 chapters 的列表清空、标成没有下一页。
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
