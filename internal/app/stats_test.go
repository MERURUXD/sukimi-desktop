package app

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (h *harness) readStatsLoaded() bool {
	p := h.a.stats
	if p == nil || p.loading || p.book == nil {
		return false
	}
	sl := p.slice()
	return sl != nil && sl.loaded && !sl.loading
}

// Shiki 记了阅读会话：统计页按时长排，排行按作品，点进去是作品详情。
func TestShikiStatsPage(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	start := time.Now().Add(-30 * time.Minute)
	end := start.Add(25 * time.Minute)
	if _, err := admin.RecordReading(context.Background(), api.ReadingSession{
		ChapterID: int64(chapters[0]), StartedAt: start, DurationMs: (20 * time.Minute).Milliseconds(), SessionID: "s1",
		EndedAt: &end, CompletedAt: &end, PageCount: new(4), Pages: &[]api.PageRange{{Start: 0, End: 4}},
	}); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("书库", func() bool { return h.tt.HasText("星海") })
	h.click(zh.NavStats())
	h.until("统计页", func() bool { return h.readStatsLoaded() && h.tt.HasText(zh.StatsTitle()) })
	p := h.a.stats
	if p.err != nil || !p.timed {
		t.Fatalf("统计 err=%v timed=%v", p.err, p.timed)
	}
	for _, want := range []string{zh.StatsThisWeek(), zh.StatsTop(), zh.StatsTopByWork(), zh.StatsMetricTime(), zh.StatsDurationM(20)} {
		if !h.tt.HasText(want) {
			t.Errorf("统计页没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	if top := p.slice().top; len(top) != 1 || top[0].m.title != "星海" || top[0].duration != 20*time.Minute {
		t.Fatalf("排行 %+v", top)
	}
	if h.tt.HasText(zh.StatsUntimedServer()) {
		t.Error("记了时长的服务端不该说没有时长")
	}
	act(func() { p.list.jump(1, style.End) })()
	h.tt.Frame()
	h.click("星海 " + zh.StatsDurationM(20))
	h.until("作品详情", func() bool { return h.a.detail != nil && h.a.detail.m.title == "星海" })
}

// 没有阅读会话的服务端：按历史数读完的话数，时长写不出来，排行按话数。
func TestStatsPageFromHistory(t *testing.T) {
	h, now := statsHarness(t)
	h.connect()
	h.until("首页", h.homeLoaded)
	act(func() { h.a.goTo(sectionStats) })()
	h.until("统计页", h.readStatsLoaded)
	p := h.a.stats
	if p.err != nil || p.timed {
		t.Fatalf("统计 err=%v timed=%v", p.err, p.timed)
	}
	for _, want := range []string{zh.StatsUntimedServer(), zh.StatsTopByChapters(), zh.StatsTrendDays()} {
		if !h.tt.HasText(want) {
			t.Errorf("统计页没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	if slices.Contains(h.tt.Texts(), zh.StatsMetricTime()) {
		t.Errorf("没有时长时不该能按时长画；界面文字 %q", h.tt.Texts())
	}
	// 固定在周三：本周读了作品 1 的两话、作品 2 的一话，周日那话算上周
	top := p.slice().top
	if len(top) != 2 || top[0].chapters != 2 || top[1].chapters != 1 {
		t.Fatalf("本周排行 %+v", top)
	}
	// 书库外的作品也带着图源，按图源设的 NSFW 才遮得住封面
	act(func() {
		at := p.period.Start.Add(time.Hour).Unix()
		stray := &readStatsPage{reads: []statsRead{{manga: 99999, title: "书库外", source: "77", at: at, read: true}}}
		sl := &statsSlice{}
		h.a.rankReads(stray, sl, p.period)
		if len(sl.top) != 1 || sl.top[0].m.source != "77" {
			t.Errorf("书库外的排行 %+v", sl.top)
		}
	})()
	if s := p.book.Summarize(p.period.Start, p.period.End); s.Chapters != 3 || s.ReadDays != 3 {
		t.Fatalf("本周 %+v（今天 %v）", s, now)
	}
	// 没有时长时作品列表按话数排，也认不出重读
	h.until("作品表", func() bool { return p.log != nil && p.log.log != nil })
	if rows := h.a.statsWorks(p); len(rows) != 2 || rows[0].chapters+rows[1].chapters != 3 || rows[0].duration != 0 || rows[0].rereads != 0 {
		t.Fatalf("本周作品 %+v", rows)
	}
	act(func() { h.a.openStatsWorks(p, statsShowAll) })()
	h.tt.Frame()
	if p.works.sort != statsByChapters || slices.Contains(h.tt.Texts(), zh.StatsMetricTime()) {
		t.Errorf("没有时长的作品列表 sort=%d；界面文字 %q", p.works.sort, h.tt.Texts())
	}
	act(h.a.closeStatsWorks)()
	act(func() { h.a.stepStats(p, -1) })()
	h.until("上周", h.readStatsLoaded)
	if top := p.slice().top; len(top) != 1 || top[0].chapters != 1 {
		t.Fatalf("上周排行 %+v", top)
	}
	act(func() { h.a.setStatsRange(p, 3) })() // 全部
	h.until("全部", h.readStatsLoaded)
	if !h.tt.HasText(zh.StatsMonthCells()) {
		t.Errorf("全部没有月格说明；界面文字 %q", h.tt.Texts())
	}
	// 重取后全部时间的起止按记录和今天重算，不沿用上次的
	want := p.period
	act(func() {
		p.period.Start, p.period.End = want.End, want.End.AddDate(1, 0, 0)
		h.a.loadStatsBook(p)
	})()
	h.until("重取", h.readStatsLoaded)
	if !p.period.Start.Equal(want.Start) || !p.period.End.Equal(want.End) {
		t.Errorf("重取后全部时间 %v–%v，想要 %v–%v", p.period.Start, p.period.End, want.Start, want.End)
	}
}

// 全部时间的柱子每根一年，不论几年都标年份，不会因为根数凑巧被当成星期或月份。
func TestStatsTicksFollowRange(t *testing.T) {
	for _, years := range []int{7, 9, 12} {
		start := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		for i := range years {
			b := readstats.Bucket{Start: start.AddDate(i, 0, 0), End: start.AddDate(i+1, 0, 0)}
			got, ok := rsTick(zh, readstats.All, b, i, years)
			// 多于十年时隔着标
			if want := zh.StatsYearTick(2020 + i); got != want || ok != (years <= 10 || i%2 == 0 || i == years-1) {
				t.Errorf("%d 年里第 %d 根：%q %v，想要 %q", years, i, got, ok, want)
			}
		}
	}
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	if got, _ := rsTick(zh, readstats.Year, readstats.Bucket{Start: feb, End: feb.AddDate(0, 1, 0)}, 1, 12); got != zh.HomeMonthShort(2) {
		t.Errorf("年里的二月标成 %q", got)
	}
}

// 同一话读完两次算一次重读；「读完与重读」和作品列表都按作品合并，从「全部 N 部」进去、Esc 回来。
func TestShikiStatsWorks(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	now := time.Now()
	var sessions []api.ReadingSession
	for i, at := range []struct {
		ch  int
		ago time.Duration
	}{{0, 40 * time.Minute}, {1, 30 * time.Minute}, {0, 20 * time.Minute}} {
		start := now.Add(-at.ago)
		end := start.Add(6 * time.Minute)
		sessions = append(sessions, api.ReadingSession{
			ChapterID: int64(chapters[at.ch]), StartedAt: start, DurationMs: (5 * time.Minute).Milliseconds(), SessionID: "s" + strconv.Itoa(i),
			EndedAt: &end, CompletedAt: &end, PageCount: new(4), Pages: &[]api.PageRange{{Start: 0, End: 4}},
		})
	}
	if _, err := admin.RecordReading(context.Background(), sessions...); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("书库", func() bool { return h.tt.HasText("星海") })
	h.click(zh.NavStats())
	p := h.a.stats
	h.until("作品表", func() bool { return h.readStatsLoaded() && p.log != nil && p.log.log != nil })
	rows := h.a.statsWorks(p)
	if len(rows) != 1 || rows[0].chapters != 3 || rows[0].rereads != 1 || rows[0].duration != 15*time.Minute || rows[0].m.title != "星海" {
		t.Fatalf("作品表 %+v", rows)
	}
	act(func() { p.list.jump(1, style.End) })()
	h.tt.Frame()
	for _, want := range []string{zh.StatsDone(), zh.StatsDoneNew(2), zh.StatsDoneReread(1), zh.StatsDoneShare(33), zh.StatsGroupNone()} {
		if !h.tt.HasText(want) {
			t.Errorf("统计页没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	h.click(zh.StatsWorksAll(1))
	h.until("作品列表", func() bool { return p.works != nil && h.tt.HasText(zh.StatsWorks()) })
	if p.works.sort != statsByTime || p.works.filter != statsShowAll {
		t.Errorf("作品列表默认 sort=%d filter=%d", p.works.sort, p.works.filter)
	}
	for _, want := range []string{zh.StatsWorksSummaryTimed(1, zh.StatsDurationM(15), 3), zh.StatsFilterReread(), zh.StatsMetricTime()} {
		if !h.tt.HasText(want) {
			t.Errorf("作品列表没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	act(func() {
		h.a.rsWorksMove(p)
		p.works.filter = statsShowDone
	})()
	h.tt.Frame()
	if len(h.a.rsWorksShown(p)) != 0 || !h.tt.HasText(zh.StatsWorksFilterEmpty()) {
		t.Errorf("读完全本不该有作品；界面文字 %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到统计页", func() bool { return p.works == nil && h.tt.HasText(zh.StatsTitle()) })
	h.click(zh.StatsWorksAll(1))
	h.until("作品列表", func() bool { return p.works != nil })
	h.click("星海 " + zh.StatsDurationM(15) + " " + zh.HomeChapters(3))
	h.until("作品详情", func() bool { return h.a.detail != nil && h.a.detail.m.title == "星海" })
}

// 服务端还没有个人分组时，会话按书库作品卡归到作品，与按作品的排行对得上；
// 书库里的条目是这段没读的那个来源时，也认得出来。
func TestStatsWorksGroupByShelf(t *testing.T) {
	a := &app{now: time.Now()}
	in := &manga{id: 2, title: "星海", total: 3, status: backend.StatusCompleted}
	a.mangas = []*manga{in}
	card := &manga{id: 2, title: "星海", work: &shelfWork{Work: backend.Work{ID: 9, PrimaryMangaID: 2, MangaIDs: []int{1, 2}}}}
	a.shelfWorks = map[int]*manga{1: card, 2: card}
	if k := a.statsWorkKey(1); k != 9 {
		t.Fatalf("分组里的条目归到 %d", k)
	}
	if k := a.statsWorkKey(3); k != -3 {
		t.Fatalf("没分组的条目归到 %d", k)
	}
	if k := a.statsRankKey(statsRank{m: &manga{id: 1}}); k != 9 {
		t.Fatalf("按来源的排行归到 %d", k)
	}
	if k := a.statsRankKey(statsRank{m: &manga{id: 3}, workID: 9}); k != 9 {
		t.Fatalf("按作品的排行归到 %d", k)
	}
	if got := a.statsWorkMembers([]int{1}); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("作品成员 %v", got)
	}
	now := a.now
	day := readstats.Midnight(now, now.Location())
	p := &readStatsPage{timed: true, period: readstats.Period{Range: readstats.Week, Start: day.AddDate(0, 0, -7), End: day.AddDate(0, 0, 1)}}
	start := now.Add(-time.Hour)
	p.log = a.statsLogOf([]backend.ReadingEntry{
		{Manga: 1, Chapter: 11, Started: start, Active: 10 * time.Minute, Completed: start.Add(11 * time.Minute)},
		{Manga: 2, Chapter: 21, Started: start.Add(20 * time.Minute), Active: 5 * time.Minute, Completed: start.Add(26 * time.Minute)},
	}, []statsRead{{manga: 1, title: "星海（别的来源）", chapter: "第 1 话", at: start.Unix(), read: true}})
	k := p.key()
	p.slices = map[statsSpan]*statsSlice{k: {loaded: true, all: []statsRank{{m: card, workID: 9, duration: 20 * time.Minute}}}}
	rows := a.statsWorksOf(p)
	if len(rows) != 1 {
		t.Fatalf("两个来源该合成一行：%+v", rows)
	}
	if r := rows[0]; r.key != 9 || r.duration != 20*time.Minute || r.chapters != 2 || r.lib != in || r.state != statsDone {
		t.Fatalf("合成的一行 %+v", r)
	}
}

// 排行满了时，排不进的作品逐部再取一次时长，导入的累计时长也算上。
func TestShikiStatsFillsBeyondTop(t *testing.T) {
	defer func(n int) { statsTopAll = n }(statsTopAll)
	statsTopAll = 1
	s := shikitest.Start(t)
	admin := s.Admin()
	b := shikiBook()
	moon := b.Manga[0]
	moon.URL, moon.Title, moon.Chapters = "/m/moon", "月下小径", nil
	for k := 2; k >= 1; k-- {
		moon.Chapters = append(moon.Chapters, shikitest.Chapter{URL: "/m/moon/" + strconv.Itoa(k), Name: "第 " + strconv.Itoa(k) + " 话", ChapterNumber: float32(k), SourceOrder: int64(2 - k), Read: k == 1})
	}
	two := time.Now().Add(-49 * time.Hour).UnixMilli()
	moon.History = []shikitest.History{{URL: "/m/moon/1", LastRead: two, ReadDuration: (7 * time.Minute).Milliseconds()}}
	b.Manga = append(b.Manga, moon)
	s.Import(admin, b)
	lib, err := admin.Library(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var star int64
	for _, e := range lib.Entries {
		if e.Manga.Title == "星海" {
			star = e.Manga.ID
		}
	}
	d, err := admin.Manga(context.Background(), star)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-30 * time.Minute)
	end := start.Add(25 * time.Minute)
	if _, err := admin.RecordReading(context.Background(), api.ReadingSession{
		ChapterID: d.Chapters[0].ID, StartedAt: start, DurationMs: (20 * time.Minute).Milliseconds(), SessionID: "s1",
		EndedAt: &end, CompletedAt: &end, PageCount: new(4), Pages: &[]api.PageRange{{Start: 0, End: 4}},
	}); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("书库", func() bool { return h.tt.HasText("月下小径") })
	h.click(zh.NavStats())
	p := h.a.stats
	h.until("统计页", h.readStatsLoaded)
	act(func() { h.a.setStatsRange(p, readstats.All) })()
	h.until("补齐", func() bool {
		sl := p.slice()
		return h.readStatsLoaded() && p.log != nil && p.log.log != nil && sl.filled
	})
	if n := len(p.slice().all); n != 1 {
		t.Fatalf("排行该只有 1 部：%d", n)
	}
	got := map[string]time.Duration{}
	for _, w := range h.a.statsWorks(p) {
		got[w.m.title] = w.duration
	}
	if got["星海"] != 20*time.Minute || got["月下小径"] != 7*time.Minute {
		t.Fatalf("作品时长 %v", got)
	}
	if sl := p.slice(); sl.per != p.period {
		t.Fatalf("排行记的段 %v，页面的段 %v", sl.per, p.period)
	}
	// 补时长的时候阅读记录刷新了：旧的一趟作废，得按新记录重新补上
	act(func() {
		sl := p.slice()
		sl.filled, sl.more = false, nil
		h.a.fillStatsSlice(p, sl)
		sl.fillGen++
	})()
	h.until("重补", func() bool { return p.slice().filled })
	if p.slice().filling || p.slice().more == nil {
		t.Fatalf("重补没有完成：filling=%v more=%v", p.slice().filling, p.slice().more)
	}
}
