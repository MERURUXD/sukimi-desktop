package app

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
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

// statsMiddayPast returns yesterday at 12:00 local time so subtracting short
// durations never crosses midnight or a Monday week boundary.
func statsMiddayPast() time.Time {
	y, mo, d := time.Now().AddDate(0, 0, -1).Date()
	return time.Date(y, mo, d, 12, 0, 0, 0, time.Local)
}

// If Shiki has reading sessions, rank works by time and open work Details from the ranking.
func TestShikiStatsPage(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	now := statsMiddayPast()
	start := now.Add(-30 * time.Minute)
	end := start.Add(25 * time.Minute)
	if _, err := admin.RecordReading(context.Background(), api.ReadingSession{
		ChapterID: int64(chapters[0]), StartedAt: start, DurationMs: (20 * time.Minute).Milliseconds(), SessionID: "s1",
		EndedAt: &end, CompletedAt: &end, PageCount: new(4), Pages: &[]api.PageRange{{Start: 0, End: 4}},
	}); err != nil {
		t.Fatal(err)
	}
	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") })
	h.click(zh.NavStats())
	h.until("Statistics page", func() bool { return h.readStatsLoaded() && h.tt.HasText(zh.StatsTitle()) })
	p := h.a.stats
	if p.err != nil || !p.timed {
		t.Fatalf("Stats: err=%v timed=%v", p.err, p.timed)
	}
	for _, want := range []string{zh.StatsThisWeek(), zh.StatsTop(), zh.StatsTopByWork(), zh.StatsMetricTime(), zh.StatsDurationM(20)} {
		if !h.tt.HasText(want) {
			t.Errorf("Stats page is missing %q; visible text %q", want, h.tt.Texts())
		}
	}
	if top := p.slice().top; len(top) != 1 || top[0].m.title != "星海" || top[0].duration != 20*time.Minute {
		t.Fatalf("Rankings: %+v", top)
	}
	if h.tt.HasText(zh.StatsUntimedServer()) {
		t.Error("Server with recorded reading durations should not be reported as lacking durations")
	}
	act(func() { p.list.jump(1, style.End) })()
	h.tt.Frame()
	h.click("星海 " + zh.StatsDurationM(20))
	h.until("manga details", func() bool { return h.a.detail != nil && h.a.detail.m.title == "星海" })
	if d := h.a.detail; d.slot != "top:"+strconv.Itoa(d.m.id) || d.slotR != 4 {
		t.Errorf("wrong return cover: %q radius %v", d.slot, d.slotR)
	}
}

// With no reading-session backend, rank by finished chapters from history; reading time is unavailable.
func TestStatsPageFromHistory(t *testing.T) {
	h, now := statsHarness(t)
	h.connect()
	h.until("Home", h.homeLoaded)
	act(func() { h.a.goTo(sectionStats) })()
	h.until("Statistics page", h.readStatsLoaded)
	p := h.a.stats
	if p.err != nil || p.timed {
		t.Fatalf("Stats: err=%v timed=%v", p.err, p.timed)
	}
	for _, want := range []string{zh.StatsUntimedServer(), zh.StatsTopByChapters(), zh.StatsTrendDays()} {
		if !h.tt.HasText(want) {
			t.Errorf("Stats page is missing %q; visible text %q", want, h.tt.Texts())
		}
	}
	if slices.Contains(h.tt.Texts(), zh.StatsMetricTime()) {
		t.Errorf("Stats should not be plotted by duration when no duration data is available; visible text %q", h.tt.Texts())
	}
	// Fix the clock to Wednesday: count two chapters of title 1 and one of title 2 this week; Sunday's chapter belongs to last week.
	top := p.slice().top
	if len(top) != 2 || top[0].chapters != 2 || top[1].chapters != 1 {
		t.Fatalf("This week's rankings: %+v", top)
	}
	// Keep source information for titles outside the library so NSFW source rules can hide their covers.
	act(func() {
		at := p.period.Start.Add(time.Hour).Unix()
		stray := &readStatsPage{reads: []statsRead{{manga: 99999, title: "书库外", source: "77", at: at, read: true}}}
		sl := &statsSlice{}
		h.a.rankReads(stray, sl, p.period)
		if len(sl.top) != 1 || sl.top[0].m.source != "77" {
			t.Errorf("Rankings for titles outside the library: %+v", sl.top)
		}
	})()
	if s := p.book.Summarize(p.period.Start, p.period.End); s.Chapters != 3 || s.ReadDays != 3 {
		t.Fatalf("This week %+v (today %v)", s, now)
	}
	// Without durations, sort works by chapter count and do not infer rereads.
	h.until("manga table", func() bool { return p.log != nil && p.log.log != nil })
	if rows := h.a.statsWorks(p); len(rows) != 2 || rows[0].chapters+rows[1].chapters != 3 || rows[0].duration != 0 || rows[0].rereads != 0 {
		t.Fatalf("This week's titles: %+v", rows)
	}
	act(func() { h.a.openStatsWorks(p, statsShowAll, "") })()
	h.tt.Frame()
	if p.works.sort != statsByChapters || slices.Contains(h.tt.Texts(), zh.StatsMetricTime()) {
		t.Errorf("Title list without durations: sort=%d; visible text %q", p.works.sort, h.tt.Texts())
	}
	act(h.a.closeStatsWorks)()
	act(func() { h.a.stepStats(p, -1) })()
	h.until("last week", h.readStatsLoaded)
	if top := p.slice().top; len(top) != 1 || top[0].chapters != 1 {
		t.Fatalf("Last week's rankings: %+v", top)
	}
	act(func() { h.a.setStatsRange(p, 3) })() // Select all time.
	h.until("All", h.readStatsLoaded)
	if !h.tt.HasText(zh.StatsMonthCells()) {
		t.Errorf("All Time is missing the monthly cell explanation; visible text %q", h.tt.Texts())
	}
	// On reload, recalculate all-time bounds from records and today instead of reusing the previous bounds.
	want := p.period
	act(func() {
		p.period.Start, p.period.End = want.End, want.End.AddDate(1, 0, 0)
		h.a.loadStatsBook(p)
	})()
	h.until("refetch", h.readStatsLoaded)
	if !p.period.Start.Equal(want.Start) || !p.period.End.Equal(want.End) {
		t.Errorf("All Time range after refetch: %v to %v, want %v to %v", p.period.Start, p.period.End, want.Start, want.End)
	}
}

// All-time bars represent years and must keep year labels, regardless of coincidentally similar bar counts for weeks or months.
func TestStatsTicksFollowRange(t *testing.T) {
	for _, years := range []int{7, 9, 12} {
		start := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		for i := range years {
			b := readstats.Bucket{Start: start.AddDate(i, 0, 0), End: start.AddDate(i+1, 0, 0)}
			got, ok := rsTick(zh, readstats.All, b, i, years)
			// For more than ten years, label at intervals.
			if want := zh.StatsYearTick(2020 + i); got != want || ok != (years <= 10 || i%2 == 0 || i == years-1) {
				t.Errorf("Year %d, bar %d: %q %v, want %q", years, i, got, ok, want)
			}
		}
	}
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	if got, _ := rsTick(zh, readstats.Year, readstats.Bucket{Start: feb, End: feb.AddDate(0, 1, 0)}, 1, 12); got != zh.HomeMonthShort(2) {
		t.Errorf("February is labeled %q in the yearly view", got)
	}
}

func statsWorksHarness(t *testing.T) *harness {
	t.Helper()
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	now := statsMiddayPast()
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
	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("星海") })
	h.click(zh.NavStats())
	p := h.a.stats
	h.until("manga table", func() bool { return h.readStatsLoaded() && p.log != nil && p.log.log != nil })
	return h
}

// Finishing the same chapter twice counts as one reread. Both completion/reread and the work list group by work; open the all-works list and press Escape to return.
func TestShikiStatsWorks(t *testing.T) {
	h := statsWorksHarness(t)
	p := h.a.stats
	rows := h.a.statsWorks(p)
	if len(rows) != 1 || rows[0].chapters != 3 || rows[0].rereads != 1 || rows[0].duration != 15*time.Minute || rows[0].m.title != "星海" {
		t.Fatalf("Works table: %+v", rows)
	}
	act(func() { p.list.jump(1, style.End) })()
	h.tt.Frame()
	for _, want := range []string{zh.StatsDone(), zh.StatsDoneNew(2), zh.StatsDoneReread(1), zh.StatsDoneShare(33), zh.StatsGroupNone()} {
		if !h.tt.HasText(want) {
			t.Errorf("Stats page is missing %q; visible text %q", want, h.tt.Texts())
		}
	}
	h.click(zh.StatsWorksAll(1))
	h.until("manga list", func() bool { return p.works != nil && h.tt.HasText(zh.StatsWorks()) })
	if p.works.sort != statsByTime || p.works.filter != statsShowAll {
		t.Errorf("Default work list state: sort=%d filter=%d", p.works.sort, p.works.filter)
	}
	for _, want := range []string{zh.StatsWorksSummaryTimed(1, zh.StatsDurationM(15), 3), zh.StatsFilterReread(), zh.StatsMetricTime()} {
		if !h.tt.HasText(want) {
			t.Errorf("Work list is missing %q; visible text %q", want, h.tt.Texts())
		}
	}
	act(func() {
		h.a.rsWorksMove(p)
		p.works.filter = statsShowDone
	})()
	h.tt.Frame()
	if len(h.a.rsWorksShown(p)) != 0 || !h.tt.HasText(zh.StatsWorksFilterEmpty()) {
		t.Errorf("No titles should match the finished-entire-series filter; visible text %q", h.tt.Texts())
	}
	if h.tt.HasText("点一行打开作品详情") || h.tt.HasText(zh.StatsWorksFootMerged()) {
		t.Errorf("Empty filtered list should show neither row actions nor the merged-sources note; visible text %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to Statistics", func() bool { return p.works == nil && h.tt.HasText(zh.StatsTitle()) })
	h.click(zh.StatsWorksAll(1))
	h.until("manga list", func() bool { return p.works != nil })
	h.click("星海 " + zh.StatsDurationM(15) + " " + zh.HomeChapters(3))
	h.until("manga details", func() bool { return h.a.detail != nil && h.a.detail.m.title == "星海" })
	if d := h.a.detail; d.slot != "work:"+strconv.FormatInt(h.a.rsWorksShown(p)[0].key, 10) || d.slotR != 4 {
		t.Errorf("wrong return cover: %q radius %v", d.slot, d.slotR)
	}
}

// When no personal grouping is available, map sessions through library work cards to agree with work-based rankings.
// This still works when the card represents a source not read during the period.
func TestStatsWorksGroupByShelf(t *testing.T) {
	a := &app{now: time.Now()}
	in := &manga{id: 2, title: "星海", total: 3, status: backend.StatusCompleted}
	a.mangas = []*manga{in}
	card := &manga{id: 2, title: "星海", work: &shelfWork{Work: backend.Work{ID: 9, PrimaryMangaID: 2, MangaIDs: []int{1, 2}}}}
	a.shelfWorks = map[int]*manga{1: card, 2: card}
	if k := a.statsWorkKey(1); k != 9 {
		t.Fatalf("Grouped entry was assigned to %d", k)
	}
	if k := a.statsWorkKey(3); k != -3 {
		t.Fatalf("Ungrouped entry was assigned to %d", k)
	}
	if k := a.statsRankKey(statsRank{m: &manga{id: 1}}); k != 9 {
		t.Fatalf("Ranking by source assigned the entry to %d", k)
	}
	if k := a.statsRankKey(statsRank{m: &manga{id: 3}, workID: 9}); k != 9 {
		t.Fatalf("Ranking by work assigned the entry to %d", k)
	}
	if got := a.statsWorkMembers([]int{1}); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("Work members: %v", got)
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
		t.Fatalf("The two sources should combine into one row: %+v", rows)
	}
	if r := rows[0]; r.key != 9 || r.duration != 20*time.Minute || r.chapters != 2 || r.lib != in || r.state != statsDone {
		t.Fatalf("Combined row: %+v", r)
	}
}

// When the ranking is full, fetch duration for each omitted work separately and include imported cumulative duration.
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
	h.until("library", func() bool { return h.tt.HasText("月下小径") })
	h.click(zh.NavStats())
	p := h.a.stats
	h.until("Statistics page", h.readStatsLoaded)
	act(func() { h.a.setStatsRange(p, readstats.All) })()
	h.until("missing entries filled in", func() bool {
		sl := p.slice()
		return h.readStatsLoaded() && p.log != nil && p.log.log != nil && sl.filled
	})
	if n := len(p.slice().all); n != 1 {
		t.Fatalf("Ranking should contain only one title; got %d", n)
	}
	got := map[string]time.Duration{}
	for _, w := range h.a.statsWorks(p) {
		got[w.m.title] = w.duration
	}
	if got["星海"] != 20*time.Minute || got["月下小径"] != 7*time.Minute {
		t.Fatalf("Work reading durations: %v", got)
	}
	if sl := p.slice(); sl.per != p.period {
		t.Fatalf("Ranking range %v, page range %v", sl.per, p.period)
	}
	// If reading history refreshes during duration backfill, discard the old run and backfill from the new records.
	act(func() {
		sl := p.slice()
		sl.filled, sl.more = false, nil
		h.a.fillStatsSlice(p, sl)
		sl.fillGen++
	})()
	h.until("fill in again", func() bool { return p.slice().filled })
	if p.slice().filling || p.slice().more == nil {
		t.Fatalf("Refill did not complete: filling=%v more=%v", p.slice().filling, p.slice().more)
	}
}

// Old data without duration or page counts uses finished chapters for rankings, share bars, and the default trend view.
func TestShikiStatsWithoutDurations(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	b := shikiBook()
	star := &b.Manga[0]
	two := time.Now().Add(-30 * time.Hour).UnixMilli()
	for i := range star.Chapters {
		star.Chapters[i].Read = true
	}
	star.History = []shikitest.History{{URL: "/m/star/1", LastRead: two}, {URL: "/m/star/2", LastRead: two + 1000}, {URL: "/m/star/3", LastRead: two + 2000}}
	moon := b.Manga[0]
	moon.URL, moon.Title, moon.Chapters = "/m/moon", "月下小径", nil
	moon.Chapters = []shikitest.Chapter{{URL: "/m/moon/1", Name: "第 1 话", ChapterNumber: 1, Read: true}}
	moon.History = []shikitest.History{{URL: "/m/moon/1", LastRead: two + 3000}}
	b.Manga = append(b.Manga, moon)
	s.Import(admin, b)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.tt.HasText("月下小径") })
	h.click(zh.NavStats())
	p := h.a.stats
	h.until("Statistics page", h.readStatsLoaded)
	if !p.timed {
		t.Fatal("Statistics should use duration when connected to Shiki")
	}
	if p.rsMetric() != 1 {
		t.Errorf("Trend should default to chapter count when no durations are recorded; got %d", p.rsMetric())
	}
	act(func() { h.a.setStatsRange(p, readstats.All) })()
	h.until("Most Read ranked by chapter count", func() bool {
		return h.readStatsLoaded() && h.tt.HasText(zh.StatsTopByChapters()) && h.tt.HasText(zh.HomeChapters(3))
	})
	top, by := h.a.rsTop(p, p.slice())
	if by != rsTopByChapters || len(top) != 2 || top[0].m.title != "星海" || top[0].chapters != 3 {
		t.Fatalf("Most Read: %v %+v", by, top)
	}
	act(func() { h.a.openStatsWorks(p, statsShowAll, "") })()
	h.until("manga page", func() bool { return h.tt.HasText(zh.StatsWorks()) })
	if p.works.sort != statsByTime {
		t.Fatalf("Sort order: %d", p.works.sort)
	}
	shown := h.a.rsWorksShown(p)
	if fr := rsWorkFracs(shown, true); len(fr) != 2 || fr[0] != 1 || fr[1] <= 0 || fr[1] >= 1 {
		t.Errorf("Share bar should use chapter counts when no durations are available: %v", fr)
	}
	act(func() { h.a.setStatsMetric(p, 0) })()
	if !p.picked || p.rsMetric() != 0 {
		t.Error("A manually selected metric should be preserved")
	}
}

// Without Shiki and with no finished chapters in the period, rank by most recent reading.
func TestStatsRankRecent(t *testing.T) {
	a := &app{now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}
	p := &readStatsPage{reads: []statsRead{
		{manga: 1, title: "甲", at: 100},
		{manga: 2, title: "乙", at: 300},
		{manga: 1, title: "甲", at: 200},
		{manga: 3, title: "丙", at: 9999}, // Outside the period.
	}}
	sl := &statsSlice{}
	a.rankReads(p, sl, readstats.Period{Start: time.Unix(0, 0), End: time.Unix(1000, 0)})
	if !sl.recent || len(sl.top) != 2 || sl.top[0].m.title != "乙" || sl.top[1].last.Unix() != 200 {
		t.Fatalf("Most recent reads: %+v", sl.top)
	}
	top, by := a.rsTop(p, sl)
	if by != rsTopByRecent || len(top) != 2 {
		t.Fatalf("Sort result: %v %+v", by, top)
	}
	ws := []statsWork{{key: 1, m: &manga{title: "甲"}, last: time.Unix(5, 0)}, {key: 2, m: &manga{title: "乙"}, last: time.Unix(9, 0)}, {key: 3, m: &manga{title: "丙"}}}
	if top, by := rsTopFromWorks(ws); by != rsTopByRecent || len(top) != 2 || top[0].m.title != "乙" {
		t.Fatalf("Work table fallback: %v %+v", by, top)
	}
	ws[0].chapters = 2
	if top, by := rsTopFromWorks(ws); by != rsTopByChapters || len(top) != 1 || top[0].m.title != "甲" {
		t.Fatalf("Work table by chapter count: %v %+v", by, top)
	}
}

// In gaps between cells or mini calendars, keep the tooltip on the nearest cell; hide it only farther away.
func TestStatsCalHitBetweenCells(t *testing.T) {
	els := []rsCalEl{
		{x: 0, y: 0, w: 10, h: 10, hover: true, o: 1},
		{x: 12, y: 0, w: 10, h: 10, hover: true, o: 1},
		{x: 0, y: 40, w: 10, h: 10, hover: true, o: 1},
		{x: 30, y: 0, w: 10, h: 10, o: 1}, // The label is not a matching cell.
	}
	cases := []struct {
		x, y float32
		want int
	}{{5, 5, 0}, {11.5, 5, 1}, {10.4, 5, 0}, {5, 30, 2}, {5, 20, 0}, {200, 200, -1}}
	for _, c := range cases {
		if got := rsCalHit(els, c.x, c.y); got != c.want {
			t.Errorf("(%v,%v) hit cell %d, want %d", c.x, c.y, got, c.want)
		}
	}
}

// If sort changes again mid-animation, resume each row at its current position and opacity rather than snapping to the previous target.
func TestStatsWorksMoveContinues(t *testing.T) {
	t0 := time.Unix(1000, 0)
	wp := &statsWorksPage{from: map[int64]rsWorkPos{1: {0, 1}, 2: {1, 1}}, at: t0}
	mid := t0.Add(rsWorkMove / 3)
	// First sort: title 1 moves to second, title 2 to first, and title 3 enters.
	order := []int64{2, 1, 3}
	before := map[int64]rsWorkPos{}
	for i, k := range order {
		before[k] = wp.pos(k, i, mid)
	}
	if p := before[3]; p.o <= 0 || p.o >= 1 {
		t.Fatalf("The new row should be midway through its fade-in: %+v", p)
	}
	// Capture the state mid-animation and change the sort again.
	from := map[int64]rsWorkPos{}
	for i, k := range order {
		from[k] = wp.pos(k, i, mid)
	}
	wp.from, wp.at = from, mid
	// After the second sort, the order is 3, 1, 2.
	for i, k := range []int64{3, 1, 2} {
		if got := wp.pos(k, i, mid); !rsNear(got.y, before[k].y) || !rsNear(got.o, before[k].o) {
			t.Errorf("Item %d jumped from %+v to %+v", k, before[k], got)
		}
	}
	if got := wp.pos(3, 0, mid.Add(rsWorkMove)); got.y != 0 || got.o != 1 {
		t.Errorf("The row should settle in first place: %+v", got)
	}
}

// With Shiki and progress-only history in the period, Most Read also falls back to most recent reading.
func TestStatsRecentIncludesUnfinished(t *testing.T) {
	a := &app{now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}
	p := &readStatsPage{timed: true, period: readstats.Period{Start: time.Unix(0, 0), End: time.Unix(1000, 0)}}
	p.log = a.statsLogOf(nil, []statsRead{
		{manga: 2, title: "乙", at: 300},
		{manga: 1, title: "甲", at: 200},
		{manga: 1, title: "甲", at: 100},
		{manga: 3, title: "丙", at: 9999, read: true}, // Outside the period.
	})
	top, by := a.rsTop(p, &statsSlice{loaded: true})
	if by != rsTopByRecent || len(top) != 2 || top[0].m.title != "乙" || top[1].m.title != "甲" || top[1].last.Unix() != 200 {
		t.Fatalf("Partially read entries in history: %v %+v", by, top)
	}
}

// Interrupt a page turn while old and new copies of a cell are both visible. The outgoing copy must fade from its current position, not vanish.
func TestStatsCalLayerKeepsBothCopies(t *testing.T) {
	els := []rsCalEl{
		{key: "d1", x: 10, o: 0.6},
		{key: "d1", x: 210, o: 0.4},
		{key: "d2", x: 40, o: 1},
	}
	L := rsCalLayerFrom(els)
	if len(L.keys) != 3 || L.els["d1"].x != 10 {
		t.Fatalf("Calendar layers: %v", L.keys)
	}
	B := &rsCalLayer{els: map[string]rsCalEl{}}
	B.put("d1", rsCalEl{x: 50, o: 1})
	B.put("d2", rsCalEl{x: 80, o: 1})
	at0 := rsCalMix(L, B, 0)
	var xs []float32
	for _, e := range at0 {
		if e.o > 0 {
			xs = append(xs, e.x)
		}
	}
	if len(xs) != 3 || !slices.Contains(xs, 210) {
		t.Fatalf("Layers should match the previous frame at the instant of interruption: %v", xs)
	}
	for _, e := range rsCalMix(L, B, 1) {
		if e.x == 210 && e.o != 0 {
			t.Fatalf("The extra copy should fade out: %+v", e)
		}
	}
}

func TestStatsUntimedCollapsesPlaceholders(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 2, 5, 3
	h.fake.Now = testerNow(h.tt)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 2 })
	h.click(zh.NavStats())
	h.until("Statistics page", h.readStatsLoaded)
	if h.a.stats.timed {
		t.Fatal("expected untimed server")
	}
	if !h.tt.HasText(zh.StatsUntimedServer()) {
		t.Fatal("expected StatsUntimedServer note")
	}
	p := h.a.stats
	act(func() { h.a.setStatsRange(p, readstats.All) })()
	h.until("all stats", h.readStatsLoaded)
	first := p.book.First()
	h.until("first month in statistics", func() bool { return h.tt.HasText(zh.StatsSince(first.Year(), int(first.Month()))) })
	for _, hidden := range []string{zh.StatsFigDuration(), zh.StatsFigPages(), zh.StatsFigSpeed()} {
		if h.tt.HasText(hidden) {
			t.Errorf("untimed stats overview should collapse placeholder column %q", hidden)
		}
	}
}

func TestStatsWorksOrigin(t *testing.T) {
	h := statsWorksHarness(t)
	p := h.a.stats
	for _, reduce := range []bool{false, true} {
		setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: reduce})
		act(func() { p.list.jump(1, style.End) })()
		h.tt.Frame()
		h.settle()
		y := func(label string) float32 {
			r, ok := h.tt.Find(label)
			if !ok {
				t.Fatalf("missing %s", label)
			}
			return r.Y
		}
		link := zh.StatsWorksAll(1)
		before := y(link)
		h.click(link)
		h.tt.Advance(20 * time.Millisecond)
		early, _ := h.tt.Find(zh.StatsWorks())
		h.tt.Advance(35 * time.Millisecond)
		mid := y(zh.StatsWorks())
		h.settle()
		rest, _ := h.tt.Find(zh.StatsWorks())
		end := rest.Y
		// The entry label and the title have about the same proportions, so neither looks stretched on the way.
		if k := (early.W / early.H) / (rest.W / rest.H); k < 0.85 || k > 1.15 {
			t.Errorf("reduce=%v title stretched by %v in flight: %v, at rest %v", reduce, k, early, rest)
		}
		if before <= end || reduce && mid != end || !reduce && !(before > mid && mid > end) {
			t.Fatalf("reduce=%v entry %v -> %v -> %v", reduce, before, mid, end)
		}
		act(func() { p.works.filter = statsShowDone })()
		h.tt.Frame()
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		h.settle()
		if got := y(link); got != before {
			t.Fatalf("return landed at %v, want %v", got, before)
		}
		h.click(link)
		h.tt.Advance(45 * time.Millisecond)
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
		if p.works != nil || y(link) != before {
			t.Fatal("interrupted navigation lost the origin")
		}
	}
}

// All-time completion and ranking can both open the unfiltered list.
func TestStatsAllWorksDistinctOrigins(t *testing.T) {
	h := statsWorksHarness(t)
	p := h.a.stats
	rows := h.a.statsWorks(p)
	h.tt = newTester(func() {
		ui.Column().Children(func() {
			h.a.rsWorksAll(p)
			h.a.rsDoneGroupView(p, rsDoneGroup{filter: statsShowAll, works: rows, more: 1})
		})
	})
	h.tt.Frame()
	h.click(zh.StatsWorksAll(len(rows)))
	first := p.works.origin
	h.a.closeStatsWorks()
	h.click(zh.StatsGroupMore(1))
	if p.works.origin == first || p.works.filter != statsShowAll {
		t.Fatalf("indistinguishable all-works links: %q and %q", first, p.works.origin)
	}
}

type statsSliceStubConn struct {
	backend.Conn
	onStats func(ctx context.Context, q backend.StatsQuery) (backend.StatsReport, error)
	onLog   func(ctx context.Context, q backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error)
	onHist  func(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error)
}

func (c *statsSliceStubConn) ReadingStats(ctx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
	if c.onStats != nil {
		return c.onStats(ctx, q)
	}
	return backend.StatsReport{}, nil
}

func (c *statsSliceStubConn) ReadingLog(ctx context.Context, q backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
	if c.onLog != nil {
		return c.onLog(ctx, q)
	}
	return backend.Page[backend.ReadingEntry]{}, nil
}

func (c *statsSliceStubConn) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	if c.onHist != nil {
		return c.onHist(ctx, q)
	}
	return backend.Page[backend.Read]{}, nil
}

func syntheticStatsBook(now time.Time, weeks int) *readstats.Book {
	days := make([]backend.StatsDay, 0, weeks*7)
	start := now.AddDate(0, 0, -weeks*7)
	for d := start; !d.After(now); d = d.AddDate(0, 0, 1) {
		days = append(days, backend.StatsDay{Date: d, Duration: 20 * time.Minute, Chapters: 2, Pages: 30})
	}
	return readstats.NewBook(days, now.Location())
}

func drainPosted(posted chan func()) int {
	n := 0
	for {
		select {
		case fn := <-posted:
			fn()
			n++
		default:
			return n
		}
	}
}

func waitPostedUntil(t *testing.T, posted chan func(), desc string, cond func() bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for !cond() {
		select {
		case fn := <-posted:
			fn()
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

// Rapidly stepping periods or changing range cancels superseded ReadingStats RPCs
// and removes canceled slices without recording a bogus error.
func TestStatsSliceCancelOnStepAndRange(t *testing.T) {
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	book := syntheticStatsBook(now, 8)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var (
		mu       sync.Mutex
		started  = make(chan int, 8)
		canceled = make(chan int, 8)
		release  = make(chan struct{})
		callSeq  int
	)
	stub := &statsSliceStubConn{
		onStats: func(callCtx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
			mu.Lock()
			callSeq++
			id := callSeq
			mu.Unlock()
			started <- id
			select {
			case <-callCtx.Done():
				canceled <- id
				return backend.StatsReport{}, callCtx.Err()
			case <-release:
				return backend.StatsReport{
					UniquePages: 10,
					Top: []backend.StatsWork{{
						Manga:    backend.Manga{ID: 100 + id, Title: "Synthetic " + strconv.Itoa(id)},
						Duration: 15 * time.Minute,
					}},
				}, nil
			}
		},
	}

	posted := make(chan func(), 32)
	a := &app{
		conn:       stub,
		sessionCtx: ctx,
		now:        now,
		screen:     screenMain,
		section:    sectionStats,
		post:       func(fn func()) { posted <- fn },
	}
	p := &readStatsPage{
		rng:    readstats.Week,
		period: readstats.Current(readstats.Week, now, book.First()),
		placed: true,
		book:   book,
		timed:  true,
	}
	a.stats = p

	week0Key := p.key()
	a.loadStatsSlice(p)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("week 0 ReadingStats did not start")
	}

	// Step to previous week: week 0 RPC must be canceled immediately.
	a.stepStats(p, -1)
	prevWeekKey := p.key()
	select {
	case id := <-canceled:
		if id != 1 {
			t.Fatalf("expected call 1 canceled, got %d", id)
		}
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("week 0 ReadingStats was not canceled on stepStats")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("week -1 ReadingStats did not start")
	}

	// Switch to month view: week -1 RPC must be canceled immediately.
	a.setStatsRange(p, readstats.Month)
	select {
	case id := <-canceled:
		if id != 2 {
			t.Fatalf("expected call 2 canceled, got %d", id)
		}
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("week -1 ReadingStats was not canceled on setStatsRange")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("month ReadingStats did not start")
	}

	// Release the active month RPC and drain UI callbacks.
	close(release)
	waitPostedUntil(t, posted, "month slice loaded", func() bool {
		sl := p.slice()
		return sl != nil && sl.loaded && !sl.loading
	})
	// The stub signals cancellation before returning. A nonblocking drain
	// can miss either week's cleanup if the month callback arrives first.
	waitPostedUntil(t, posted, "canceled week callbacks", func() bool {
		return a.inflight.Load() == 0
	})

	for _, k := range []statsSpan{week0Key, prevWeekKey} {
		sl, ok := p.slices[k]
		if sl != nil && sl.err != nil {
			t.Fatalf("canceled slice recorded error: %v (week %+v)", sl.err, k)
		}
		if ok {
			t.Fatalf("canceled incomplete slice should be removed, got %+v for week %+v", sl, k)
		}
	}
	if sl := p.slice(); sl == nil || !sl.loaded || sl.err != nil {
		t.Fatalf("active month slice should be loaded cleanly, got %+v", sl)
	}
}

// Re-entering the same period after canceling an in-flight request (before the old
// UI callback drains) replaces p.slices[k] with a new slice; when the old callback
// runs before the new callback, it must not delete the new slice and the new request
// must still complete with loaded=true.
func TestStatsSliceCancelReenterSamePeriodBeforeDrain(t *testing.T) {
	cases := []struct {
		name              string
		returnNilOnCancel bool
	}{
		{name: "canceled_error", returnNilOnCancel: false},
		{name: "canceled_after_success", returnNilOnCancel: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
			book := syntheticStatsBook(now, 4)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			var (
				callSeq  atomic.Int32
				started1 = make(chan struct{})
				started2 = make(chan struct{})
				release2 = make(chan struct{})
			)
			stub := &statsSliceStubConn{
				onStats: func(callCtx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
					n := callSeq.Add(1)
					if n == 1 {
						close(started1)
						<-callCtx.Done()
						if tc.returnNilOnCancel {
							return backend.StatsReport{
								UniquePages: 1,
								Top: []backend.StatsWork{{
									Manga:    backend.Manga{ID: 101, Title: "Stale Work"},
									Duration: 5 * time.Minute,
								}},
							}, nil
						}
						return backend.StatsReport{}, callCtx.Err()
					}
					close(started2)
					select {
					case <-callCtx.Done():
						return backend.StatsReport{}, callCtx.Err()
					case <-release2:
						return backend.StatsReport{
							UniquePages: 18,
							Top: []backend.StatsWork{{
								Manga:    backend.Manga{ID: 202, Title: "Reentered Work"},
								Duration: 25 * time.Minute,
							}},
						}, nil
					}
				},
			}

			posted := make(chan func(), 16)
			enqueued := make(chan struct{}, 16)
			a := &app{
				conn:       stub,
				sessionCtx: ctx,
				now:        now,
				screen:     screenMain,
				section:    sectionStats,
				post: func(fn func()) {
					posted <- fn
					enqueued <- struct{}{}
				},
			}
			p := &readStatsPage{
				rng:      readstats.Week,
				period:   readstats.Current(readstats.Week, now, book.First()),
				placed:   true,
				book:     book,
				timed:    true,
				loadedAt: now,
			}
			a.stats = p

			k := p.key()
			a.loadStatsSlice(p)
			select {
			case <-started1:
			case <-time.After(time.Second):
				t.Fatal("first ReadingStats did not start")
			}
			sl1 := p.slices[k]
			if sl1 == nil {
				t.Fatal("expected initial slice sl1")
			}

			// Cancel sl1 (e.g. leaving stats page) and wait until its UI callback is queued,
			// but do NOT drain it yet.
			p.cancelSlice()
			select {
			case <-enqueued:
			case <-time.After(time.Second):
				t.Fatal("stale canceled callback was not enqueued")
			}

			// Immediately re-enter the same period before sl1's callback runs.
			a.openStats()
			select {
			case <-started2:
			case <-time.After(time.Second):
				close(release2)
				t.Fatal("second ReadingStats did not start on re-enter")
			}
			sl2 := p.slices[k]
			if sl2 == nil || sl2 == sl1 {
				close(release2)
				t.Fatalf("expected replacement slice sl2 on key %v, got %p (sl1=%p)", k, sl2, sl1)
			}

			// Run sl1's stale UI callback BEFORE sl2 finishes: it must not delete sl2.
			fn1 := <-posted
			fn1()
			if p.slices[k] != sl2 {
				close(release2)
				t.Fatalf("stale callback deleted replacement slice: p.slices[%v]=%p, want %p", k, p.slices[k], sl2)
			}
			if !sl2.loading || sl2.err != nil {
				close(release2)
				t.Fatalf("replacement slice disturbed by stale callback: loading=%v err=%v", sl2.loading, sl2.err)
			}

			// Now let sl2 finish and verify it commits cleanly as loaded=true.
			close(release2)
			waitPostedUntil(t, posted, "reentered slice loaded", func() bool {
				return sl2.loaded && !sl2.loading
			})
			if p.slices[k] != sl2 {
				t.Fatalf("expected p.slices[%v]=sl2 after load, got %p", k, p.slices[k])
			}
			if sl2.err != nil || len(sl2.top) != 1 || sl2.top[0].m.title != "Reentered Work" {
				t.Fatalf("unexpected reentered slice state: err=%v top=%+v", sl2.err, sl2.top)
			}
		})
	}
}

// Canceling fillStatsSlice aborts worker fan-out and never marks the slice filled=true;
// returning to the slice resumes fillStatsSlice cleanly.
func TestStatsFillSliceCancelNeverMarksFilled(t *testing.T) {
	defer func(n int) { statsTopAll = n }(statsTopAll)
	statsTopAll = 2

	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	book := syntheticStatsBook(now, 4)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	per0 := readstats.Current(readstats.Week, now, book.First())
	entries := make([]backend.ReadingEntry, 0, 14)
	for i := 1; i <= 14; i++ {
		entries = append(entries, backend.ReadingEntry{
			Manga:   i,
			Chapter: i * 10,
			Started: per0.Start.Add(time.Duration(i) * time.Hour),
			Active:  5 * time.Minute,
		})
	}
	log := buildStatsLog(entries, nil, now.Location())

	var (
		fillStarted  atomic.Int32
		fillCanceled atomic.Int32
		blockFill    atomic.Bool
	)
	blockFill.Store(true)
	firstFillStarted := make(chan struct{})
	var startOnce sync.Once

	stub := &statsSliceStubConn{
		onStats: func(callCtx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
			if q.MangaID > 0 {
				fillStarted.Add(1)
				startOnce.Do(func() { close(firstFillStarted) })
				if blockFill.Load() {
					<-callCtx.Done()
					fillCanceled.Add(1)
					return backend.StatsReport{}, callCtx.Err()
				}
				return backend.StatsReport{Duration: 12 * time.Minute}, nil
			}
			// Period ranking query.
			return backend.StatsReport{
				Top: []backend.StatsWork{
					{Manga: backend.Manga{ID: 1, Title: "W1"}, Duration: 30 * time.Minute},
					{Manga: backend.Manga{ID: 2, Title: "W2"}, Duration: 25 * time.Minute},
				},
			}, nil
		},
	}

	posted := make(chan func(), 64)
	a := &app{
		conn:       stub,
		sessionCtx: ctx,
		now:        now,
		screen:     screenMain,
		section:    sectionStats,
		post:       func(fn func()) { posted <- fn },
	}
	p := &readStatsPage{
		rng:    readstats.Week,
		period: per0,
		placed: true,
		book:   book,
		timed:  true,
		log:    log,
	}
	a.stats = p

	a.loadStatsSlice(p)
	waitPostedUntil(t, posted, "week 0 ranking loaded", func() bool {
		sl := p.slice()
		return sl != nil && sl.loaded
	})
	sl0 := p.slice()
	select {
	case <-firstFillStarted:
	case <-time.After(time.Second):
		t.Fatal("fillStatsSlice workers did not start")
	}

	// Step to another week while fillStatsSlice is blocked.
	a.stepStats(p, -1)
	waitPostedUntil(t, posted, "canceled fill callback", func() bool {
		return !sl0.filling
	})

	if fillCanceled.Load() == 0 {
		t.Fatal("expected fillStatsSlice workers to receive context cancellation")
	}
	if sl0.filled {
		t.Fatal("canceled fillStatsSlice must not mark sl.filled = true")
	}

	// Unblock fill and step back to week 0: fill must resume and complete.
	blockFill.Store(false)
	a.stepStats(p, 1)
	waitPostedUntil(t, posted, "week 0 refilled", func() bool {
		return sl0.filled && !sl0.filling
	})
	if len(sl0.more) != 12 {
		t.Fatalf("expected 12 supplemental works filled, got %d", len(sl0.more))
	}
}

// Leaving the stats page cancels in-flight slice requests via statsview cleanup,
// and returning within the 30s cooldown resumes loading seamlessly.
func TestStatsLeavePageCancelsAndReenterRecovers(t *testing.T) {
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	book := syntheticStatsBook(now, 4)

	var (
		blockSlice atomic.Bool
		bookCalls  atomic.Int32
		sliceCalls atomic.Int32
		canceled   = make(chan struct{}, 4)
		started    = make(chan struct{}, 4)
	)
	blockSlice.Store(true)

	stub := &statsSliceStubConn{
		onStats: func(callCtx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
			if q.Since.IsZero() && q.Until.IsZero() {
				bookCalls.Add(1)
				return backend.StatsReport{Days: []backend.StatsDay{
					{Date: now, Duration: 25 * time.Minute, Chapters: 2, Pages: 30},
					{Date: now.AddDate(0, 0, -7), Duration: 15 * time.Minute, Chapters: 1, Pages: 20},
				}}, nil
			}
			sliceCalls.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			if blockSlice.Load() {
				<-callCtx.Done()
				select {
				case canceled <- struct{}{}:
				default:
				}
				return backend.StatsReport{}, callCtx.Err()
			}
			return backend.StatsReport{
				UniquePages: 18,
				Top: []backend.StatsWork{{
					Manga:    backend.Manga{ID: 77, Title: "Recovered Work"},
					Duration: 25 * time.Minute,
				}},
			}, nil
		},
	}

	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	act(func() {
		stub.Conn = h.a.conn
		h.a.conn = stub
		h.a.goTo(sectionStats)
	})()
	h.until("initial slice ReadingStats started", func() bool {
		return sliceCalls.Load() >= 1 && h.a.stats != nil && h.a.stats.placed
	})

	// Leave stats page: readStatsView OnCleanup must cancel the in-flight slice request.
	act(func() { h.a.goTo(sectionLib) })()
	h.tt.Frame()

	select {
	case <-canceled:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("leaving stats page did not cancel in-flight slice ReadingStats")
	}

	// Re-enter stats page within 30s cooldown: should NOT refetch book, MUST resume slice load.
	blockSlice.Store(false)
	act(func() { h.a.goTo(sectionStats) })()
	h.tt.Frame()

	h.until("stats slice recovered", func() bool {
		return h.readStatsLoaded() && h.a.stats.slice() != nil && len(h.a.stats.slice().top) == 1
	})
	if got := bookCalls.Load(); got != 1 {
		t.Fatalf("expected 1 book load within cooldown, got %d", got)
	}
	if sl := h.a.stats.slice(); sl == nil || sl.err != nil || sl.top[0].m.title != "Recovered Work" {
		t.Fatalf("unexpected recovered slice: %+v", sl)
	}

	// Verify resetSession also cancels an in-flight slice request.
	blockSlice.Store(true)
	beforeReset := sliceCalls.Load()
	act(func() {
		h.a.stats.book = book
		h.a.stepStats(h.a.stats, -1)
	})()
	h.until("stepped slice ReadingStats started", func() bool {
		return sliceCalls.Load() > beforeReset
	})
	act(func() { h.a.resetSession() })()
	select {
	case <-canceled:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("resetSession did not cancel in-flight stats slice request")
	}
}

// readStatsPage.slices is bounded by LRU capacity, protects the active period,
// and prunes unreferenced non-library stray entries on eviction and book reload.
func TestStatsSlicesBoundedLRUAndPruneStrays(t *testing.T) {
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	book := syntheticStatsBook(now, 25)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var weekSeq atomic.Int32
	stub := &statsSliceStubConn{
		onStats: func(_ context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
			if q.Since.IsZero() && q.Until.IsZero() {
				return backend.StatsReport{Days: []backend.StatsDay{
					{Date: now, Duration: 20 * time.Minute, Chapters: 1, Pages: 10},
					{Date: now.AddDate(0, 0, -25*7), Duration: 20 * time.Minute, Chapters: 1, Pages: 10},
				}}, nil
			}
			n := int(weekSeq.Add(1))
			top := make([]backend.StatsWork, 0, 5)
			for i := 1; i <= 5; i++ {
				id := n*100 + i
				top = append(top, backend.StatsWork{
					Manga:    backend.Manga{ID: id, Title: "Stray " + strconv.Itoa(id), Cover: "/c/" + strconv.Itoa(id)},
					Duration: time.Duration(10-i) * time.Minute,
				})
			}
			return backend.StatsReport{UniquePages: 20, Top: top}, nil
		},
	}

	posted := make(chan func(), 128)
	a := &app{
		conn:       stub,
		sessionCtx: ctx,
		now:        now,
		screen:     screenMain,
		section:    sectionStats,
		post:       func(fn func()) { posted <- fn },
	}
	p := &readStatsPage{
		rng:    readstats.Week,
		period: readstats.Current(readstats.Week, now, book.First()),
		placed: true,
		book:   book,
		timed:  true,
	}
	a.stats = p

	a.loadStatsSlice(p)
	waitPostedUntil(t, posted, "initial week", func() bool {
		return p.slice() != nil && p.slice().loaded
	})

	for step := range 19 {
		a.stepStats(p, -1)
		waitPostedUntil(t, posted, "week "+strconv.Itoa(step+1), func() bool {
			return p.slice() != nil && p.slice().loaded
		})
		if len(p.slices) > 12 {
			t.Fatalf("step %d: len(p.slices)=%d exceeds bound 12", step+1, len(p.slices))
		}
		if p.slices[p.key()] == nil {
			t.Fatalf("step %d: active period %v was evicted", step+1, p.key())
		}
	}

	activeStrays := len(a.activeStrayIDs())
	if activeStrays > 12*5 {
		t.Fatalf("activeStrayIDs=%d exceeds bounded cap %d", activeStrays, 12*5)
	}
	if len(a.strays) > 12*5 {
		t.Fatalf("a.strays=%d was not pruned on LRU eviction (want <= %d)", len(a.strays), 12*5)
	}

	// Reloading the stats book clears slices and prunes strays immediately.
	a.loadStatsBook(p)
	waitPostedUntil(t, posted, "book reload", func() bool {
		return !p.loading && p.slice() != nil && p.slice().loaded
	})
	if len(p.slices) != 1 {
		t.Fatalf("expected 1 slice after book reload, got %d", len(p.slices))
	}
	if len(a.strays) > 5 {
		t.Fatalf("expected strays pruned after book reload, got %d", len(a.strays))
	}
}

// Synthetic probe measuring rapid 10x stepStats(-1) + Month switch + leave stats
// for concurrency, goroutine delta, RPC cancellation, and stray retention.
func TestStatsSliceCancelAndBoundProbe(t *testing.T) {
	defer func(n int) { statsTopAll = n }(statsTopAll)
	statsTopAll = 5

	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	book := syntheticStatsBook(now, 20)

	// Build a synthetic reading log with 20 works per week for 20 weeks so every
	// loaded period triggers fillStatsSlice fan-out for 15 unranked works.
	var entries []backend.ReadingEntry
	for w := range 20 {
		day := now.AddDate(0, 0, -w*7)
		for i := 1; i <= 20; i++ {
			id := (w+1)*100 + i
			entries = append(entries, backend.ReadingEntry{
				Manga:   id,
				Chapter: id * 10,
				Started: day.Add(-time.Duration(i) * time.Minute),
				Active:  5 * time.Minute,
			})
		}
	}
	log := buildStatsLog(entries, nil, now.Location())

	var (
		inFlight     atomic.Int32
		peakInFlight atomic.Int32
		rpcStarted   atomic.Int32
		rpcCompleted atomic.Int32
		rpcCanceled  atomic.Int32
		weekSeq      atomic.Int32
	)
	updatePeak := func(cur int32) {
		for {
			prev := peakInFlight.Load()
			if cur <= prev || peakInFlight.CompareAndSwap(prev, cur) {
				return
			}
		}
	}

	stub := &statsSliceStubConn{
		onStats: func(callCtx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
			cur := inFlight.Add(1)
			updatePeak(cur)
			defer inFlight.Add(-1)
			rpcStarted.Add(1)

			delay := 5 * time.Millisecond
			if q.MangaID > 0 {
				delay = 25 * time.Millisecond
			}
			if err := sleepCtx(callCtx, delay); err != nil {
				rpcCanceled.Add(1)
				return backend.StatsReport{}, err
			}
			rpcCompleted.Add(1)
			if q.MangaID > 0 {
				return backend.StatsReport{Duration: 10 * time.Minute}, nil
			}
			n := int(weekSeq.Add(1))
			top := make([]backend.StatsWork, 0, 5)
			for i := 1; i <= 5; i++ {
				id := n*100 + i
				top = append(top, backend.StatsWork{
					Manga:    backend.Manga{ID: id, Title: "ProbeStray " + strconv.Itoa(id), Cover: "/c/" + strconv.Itoa(id)},
					Duration: time.Duration(30-i) * time.Minute,
				})
			}
			return backend.StatsReport{UniquePages: 25, Top: top}, nil
		},
	}

	h := newHarnessAt(t, "NONE", nil, "", nil, now)
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	var p *readStatsPage
	act(func() {
		stub.Conn = h.a.conn
		h.a.conn = stub
		p = &readStatsPage{
			rng:      readstats.Week,
			period:   readstats.Current(readstats.Week, now, book.First()),
			placed:   true,
			book:     book,
			timed:    true,
			loadedAt: now,
			log:      log,
		}
		h.a.stats = p
		h.a.goTo(sectionStats)
		h.a.loadStatsSlice(p)
	})()
	h.tt.Frame()

	// Warm up current week.
	h.until("warmup", func() bool {
		return p.slice() != nil && p.slice().loaded && p.slice().filled
	})
	rpcStarted.Store(0)
	rpcCompleted.Store(0)
	rpcCanceled.Store(0)
	peakInFlight.Store(0)
	baseGoroutines := runtime.NumGoroutine()
	peakGoroutines := baseGoroutines

	drainUI := func() {
		fns, touched := h.take()
		for _, fn := range fns {
			fn()
		}
		if len(fns) > 0 {
			touched()
		}
		h.tt.Frame()
	}

	// Rapidly step 10 weeks back, switch to Month, then leave stats page.
	for range 10 {
		act(func() { h.a.stepStats(p, -1) })()
		time.Sleep(15 * time.Millisecond)
		drainUI()
		if g := runtime.NumGoroutine(); g > peakGoroutines {
			peakGoroutines = g
		}
	}
	act(func() { h.a.setStatsRange(p, readstats.Month) })()
	time.Sleep(15 * time.Millisecond)
	drainUI()
	if g := runtime.NumGoroutine(); g > peakGoroutines {
		peakGoroutines = g
	}
	// Leave stats page: readStatsView OnCleanup must cancel in-flight slice work.
	act(func() { h.a.goTo(sectionLib) })()
	drainUI()
	// Wait for all in-flight RPCs and posted callbacks to settle.
	deadline := time.Now().Add(5 * time.Second)
	for (inFlight.Load() > 0 || h.a.inflight.Load() > 0) && time.Now().Before(deadline) {
		drainUI()
		time.Sleep(5 * time.Millisecond)
	}
	drainUI()

	t.Logf("PROBE goroutinesDelta=+%d peakInFlight=%d rpcStarted=%d rpcCompleted=%d rpcCanceled=%d slices=%d activeStrays=%d straysMap=%d",
		peakGoroutines-baseGoroutines,
		peakInFlight.Load(),
		rpcStarted.Load(),
		rpcCompleted.Load(),
		rpcCanceled.Load(),
		len(p.slices),
		len(h.a.activeStrayIDs()),
		len(h.a.strays),
	)

	if rpcCanceled.Load() == 0 {
		t.Errorf("expected canceled RPCs on rapid stepping/leave, got 0 (started=%d completed=%d)", rpcStarted.Load(), rpcCompleted.Load())
	}
	if len(p.slices) > 12 {
		t.Errorf("len(p.slices)=%d exceeds bound 12", len(p.slices))
	}
	if peakInFlight.Load() > statsFillJobs+2 {
		t.Errorf("peakInFlight=%d exceeded bounded concurrency %d", peakInFlight.Load(), statsFillJobs+2)
	}
}

// When loadStatsBook's callback arrives after the user has left the stats page, it must not
// start loadStatsSlice, fillStatsSlice, or loadStatsLog. Re-entering within the refresh
// cooldown via openStats must recover all three without refetching the daily report.
func TestStatsBookCallbackHiddenSkipsRequestsAndReenterRecovers(t *testing.T) {
	defer func(n int) { statsTopAll = n }(statsTopAll)
	statsTopAll = 1

	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	per0 := readstats.Current(readstats.Week, now, now.AddDate(0, 0, -14))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var (
		bookStarted = make(chan struct{})
		releaseBook = make(chan struct{})
		bookCalls   atomic.Int32
		sliceCalls  atomic.Int32
		fillCalls   atomic.Int32
		logCalls    atomic.Int32
		histCalls   atomic.Int32
	)
	stub := &statsSliceStubConn{
		onStats: func(_ context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
			if q.Since.IsZero() && q.Until.IsZero() {
				if bookCalls.Add(1) == 1 {
					close(bookStarted)
					<-releaseBook
				}
				return backend.StatsReport{Days: []backend.StatsDay{
					{Date: now, Duration: 25 * time.Minute, Chapters: 2, Pages: 30},
					{Date: now.AddDate(0, 0, -7), Duration: 15 * time.Minute, Chapters: 1, Pages: 20},
				}}, nil
			}
			if q.MangaID > 0 {
				fillCalls.Add(1)
				return backend.StatsReport{Duration: 9 * time.Minute}, nil
			}
			sliceCalls.Add(1)
			return backend.StatsReport{
				UniquePages: 18,
				Top: []backend.StatsWork{{
					Manga:    backend.Manga{ID: 1, Title: "Ranked 1"},
					Duration: 25 * time.Minute,
				}},
			}, nil
		},
		onLog: func(_ context.Context, _ backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
			logCalls.Add(1)
			return backend.Page[backend.ReadingEntry]{Items: []backend.ReadingEntry{
				{Manga: 1, Chapter: 10, Started: per0.Start.Add(time.Hour), Active: 25 * time.Minute},
				{Manga: 2, Chapter: 20, Started: per0.Start.Add(2 * time.Hour), Active: 5 * time.Minute},
			}}, nil
		},
		onHist: func(_ context.Context, _ backend.ReadsQuery) (backend.Page[backend.Read], error) {
			histCalls.Add(1)
			return backend.Page[backend.Read]{}, nil
		},
	}

	posted := make(chan func(), 32)
	a := &app{
		conn:       stub,
		sessionCtx: ctx,
		now:        now,
		screen:     screenMain,
		section:    sectionStats,
		post:       func(fn func()) { posted <- fn },
	}
	p := &readStatsPage{rng: readstats.Week}
	a.stats = p

	a.loadStatsBook(p)
	select {
	case <-bookStarted:
	case <-time.After(time.Second):
		t.Fatal("loadStatsBook did not start")
	}

	// Leave stats page before loadStatsBook's callback arrives.
	a.goTo(sectionLib)
	close(releaseBook)
	waitPostedUntil(t, posted, "book callback applied while hidden", func() bool {
		return !p.loading && p.book != nil
	})
	// Give any erroneously launched background goroutines a moment to start.
	time.Sleep(30 * time.Millisecond)
	drainPosted(posted)

	if got := sliceCalls.Load(); got != 0 {
		t.Fatalf("expected 0 loadStatsSlice calls while hidden, got %d", got)
	}
	if got := fillCalls.Load(); got != 0 {
		t.Fatalf("expected 0 fillStatsSlice calls while hidden, got %d", got)
	}
	if got := logCalls.Load(); got != 0 {
		t.Fatalf("expected 0 loadStatsLog (ReadingLog) calls while hidden, got %d", got)
	}
	if got := histCalls.Load(); got != 0 {
		t.Fatalf("expected 0 loadStatsLog (History) calls while hidden, got %d", got)
	}

	// Re-enter stats page within 30s cooldown: openStats must recover slice, log, and fill
	// without refetching the daily report.
	a.goTo(sectionStats)
	a.openStats()
	waitPostedUntil(t, posted, "recovered slice, log, and fill on re-enter", func() bool {
		sl := p.slice()
		return sl != nil && sl.loaded && sl.filled && p.log != nil && p.log.log != nil
	})
	if got := bookCalls.Load(); got != 1 {
		t.Fatalf("expected 1 book call within cooldown, got %d", got)
	}
	if got := sliceCalls.Load(); got != 1 {
		t.Fatalf("expected 1 recovered slice call, got %d", got)
	}
	if got := logCalls.Load(); got != 1 {
		t.Fatalf("expected 1 recovered log call, got %d", got)
	}
	if got := fillCalls.Load(); got != 1 {
		t.Fatalf("expected 1 recovered fill call, got %d", got)
	}

	// Also verify empty section (a.section == "") is not treated as visible for loadStatsLog -> fillStatsSlice.
	a.section = ""
	sl := p.slice()
	sl.filled, sl.more = false, nil
	fillBefore := fillCalls.Load()
	a.loadStatsLog(p, p.sig)
	waitPostedUntil(t, posted, "loadStatsLog applied with empty section", func() bool {
		return !p.log.loading
	})
	time.Sleep(30 * time.Millisecond)
	drainPosted(posted)
	if got := fillCalls.Load(); got != fillBefore {
		t.Fatalf("expected no fillStatsSlice when a.section is empty, got %d new calls", got-fillBefore)
	}
}

// Refreshing the daily report via loadStatsBook must not prune strays (or evict their covers)
// before the replacement ranking is written, nor when the replacement ranking fails or is canceled.
func TestStatsBookRefreshDefersPruneStraysUntilNewSliceWrites(t *testing.T) {
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	book := syntheticStatsBook(now, 4)

	newFixture := func(t *testing.T, onSlice func(ctx context.Context, q backend.StatsQuery) (backend.StatsReport, error)) (*app, *readStatsPage, *manga, *ui.Bitmap, *manga, *ui.Bitmap, chan func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		stub := &statsSliceStubConn{
			onStats: func(callCtx context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
				if q.Since.IsZero() && q.Until.IsZero() {
					return backend.StatsReport{Days: []backend.StatsDay{
						{Date: now, Duration: 25 * time.Minute, Chapters: 2, Pages: 30},
					}}, nil
				}
				return onSlice(callCtx, q)
			},
		}
		posted := make(chan func(), 32)
		stayBmp := &ui.Bitmap{}
		goneBmp := &ui.Bitmap{}
		stay := &manga{id: 501, title: "Stay Stray", path: "/c/501", image: stayBmp}
		gone := &manga{id: 502, title: "Gone Stray", path: "/c/502", image: goneBmp}
		a := &app{
			conn:       stub,
			sessionCtx: ctx,
			now:        now,
			screen:     screenMain,
			section:    sectionStats,
			post:       func(fn func()) { posted <- fn },
			strays:     map[int]*manga{501: stay, 502: gone},
			covers: map[*ui.Bitmap]*coverUse{
				stayBmp: {bytes: 1024},
				goneBmp: {bytes: 1024},
			},
			coverBytes: 2048,
		}
		per := readstats.Current(readstats.Week, now, book.First())
		p := &readStatsPage{
			rng:    readstats.Week,
			period: per,
			placed: true,
			book:   book,
			timed:  true,
			slices: map[statsSpan]*statsSlice{
				{readstats.Week, per.Start.Unix()}: {
					per:    per,
					loaded: true,
					all:    []statsRank{{m: stay, duration: 20 * time.Minute}, {m: gone, duration: 10 * time.Minute}},
					top:    []statsRank{{m: stay, duration: 20 * time.Minute}, {m: gone, duration: 10 * time.Minute}},
				},
			},
		}
		a.stats = p
		return a, p, stay, stayBmp, gone, goneBmp, posted
	}

	t.Run("prunes_only_after_new_ranking_written", func(t *testing.T) {
		sliceStarted := make(chan struct{})
		releaseSlice := make(chan struct{})
		a, p, stay, stayBmp, _, goneBmp, posted := newFixture(t, func(_ context.Context, _ backend.StatsQuery) (backend.StatsReport, error) {
			close(sliceStarted)
			<-releaseSlice
			return backend.StatsReport{
				UniquePages: 12,
				Top: []backend.StatsWork{{
					Manga:    backend.Manga{ID: 501, Title: "Stay Stray", Cover: "/c/501"},
					Duration: 22 * time.Minute,
				}},
			}, nil
		})

		a.loadStatsBook(p)
		waitPostedUntil(t, posted, "book callback applied", func() bool {
			return !p.loading && p.slice() != nil && p.slice().loading
		})
		select {
		case <-sliceStarted:
		case <-time.After(time.Second):
			close(releaseSlice)
			t.Fatal("replacement loadStatsSlice did not start")
		}

		// Before the new ranking arrives, neither the still-ranked stray nor its cover may be evicted.
		if a.strays[501] != stay {
			close(releaseSlice)
			t.Fatalf("stray 501 was pruned prematurely while new ranking was in flight")
		}
		if a.covers[stayBmp] == nil {
			close(releaseSlice)
			t.Fatalf("cover bitmap for stray 501 was evicted prematurely while new ranking was in flight")
		}

		// Once the new ranking arrives with 501 (and without 502), 501 and its cover are kept while 502 is pruned.
		close(releaseSlice)
		waitPostedUntil(t, posted, "new ranking written", func() bool {
			return p.slice() != nil && p.slice().loaded
		})
		if a.strays[501] != stay || stay.image != stayBmp || a.covers[stayBmp] == nil {
			t.Fatalf("still-ranked stray 501 or its cover was not preserved across refresh: stray=%p image=%p cover=%v",
				a.strays[501], stay.image, a.covers[stayBmp])
		}
		if a.strays[502] != nil || a.covers[goneBmp] != nil {
			t.Fatalf("dropped stray 502 should be pruned after new ranking writes: stray=%v cover=%v",
				a.strays[502], a.covers[goneBmp])
		}
	})

	t.Run("does_not_prune_on_slice_error", func(t *testing.T) {
		a, p, stay, stayBmp, _, _, posted := newFixture(t, func(_ context.Context, _ backend.StatsQuery) (backend.StatsReport, error) {
			return backend.StatsReport{}, context.DeadlineExceeded
		})

		a.loadStatsBook(p)
		waitPostedUntil(t, posted, "replacement slice error", func() bool {
			return !p.loading && p.slice() != nil && p.slice().err != nil
		})
		if a.strays[501] != stay || a.covers[stayBmp] == nil {
			t.Fatalf("stray 501 or its cover was pruned despite replacement ranking error: stray=%p cover=%v",
				a.strays[501], a.covers[stayBmp])
		}
	})

	t.Run("does_not_prune_on_slice_cancel", func(t *testing.T) {
		sliceStarted := make(chan struct{})
		a, p, stay, stayBmp, _, _, posted := newFixture(t, func(callCtx context.Context, _ backend.StatsQuery) (backend.StatsReport, error) {
			close(sliceStarted)
			<-callCtx.Done()
			return backend.StatsReport{}, callCtx.Err()
		})

		a.loadStatsBook(p)
		waitPostedUntil(t, posted, "book callback applied", func() bool {
			return !p.loading && p.slice() != nil && p.slice().loading
		})
		select {
		case <-sliceStarted:
		case <-time.After(time.Second):
			t.Fatal("replacement loadStatsSlice did not start")
		}
		p.cancelSlice()
		waitPostedUntil(t, posted, "canceled replacement slice removed", func() bool {
			return p.slice() == nil
		})
		if a.strays[501] != stay || a.covers[stayBmp] == nil {
			t.Fatalf("stray 501 or its cover was pruned despite replacement ranking cancel: stray=%p cover=%v",
				a.strays[501], a.covers[stayBmp])
		}
	})
}
