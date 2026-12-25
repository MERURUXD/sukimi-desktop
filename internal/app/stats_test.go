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
		h.tt.Advance(55 * time.Millisecond)
		mid := y(zh.StatsWorks())
		h.settle()
		end := y(zh.StatsWorks())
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
