package home

import (
	"reflect"
	"slices"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestDayIndex(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	// US Eastern time springs forward at 02:00 on March 8, 2026, giving a 23-hour day, and falls back November 1, giving a 25-hour day.
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(loc *time.Location, y int, m time.Month, d, h, min int) int64 {
		return time.Date(y, m, d, h, min, 0, 0, loc).Unix()
	}
	now := time.Date(2026, 11, 14, 9, 30, 0, 0, shanghai)
	cases := []struct {
		name string
		at   int64
		now  time.Time
		want int
	}{
		{"今天零点", at(shanghai, 2026, 11, 14, 0, 0), now, 0},
		{"昨天深夜", at(shanghai, 2026, 11, 13, 23, 59), now, 1},
		{"六天前零点是第一天", at(shanghai, 2026, 11, 8, 0, 0), now, 6},
		{"七天前的末尾不算", at(shanghai, 2026, 11, 7, 23, 59), now, -1},
		{"时钟快了的未来算今天", at(shanghai, 2026, 11, 15, 1, 0), now, 0},
		{"没有时间", 0, now, -1},
		{"进夏令时那天之后", at(ny, 2026, 3, 7, 23, 0), time.Date(2026, 3, 9, 0, 30, 0, 0, ny), 2},
		{"进夏令时当天", at(ny, 2026, 3, 8, 0, 30), time.Date(2026, 3, 8, 23, 30, 0, 0, ny), 0},
		{"退夏令时当天的末尾", at(ny, 2026, 11, 1, 23, 30), time.Date(2026, 11, 2, 0, 10, 0, 0, ny), 1},
		{"跨退夏令时六天", at(ny, 2026, 10, 27, 0, 0), time.Date(2026, 11, 2, 23, 0, 0, 0, ny), 6},
	}
	for _, c := range cases {
		if got := DayIndex(c.at, c.now); got != c.want {
			t.Errorf("%s: DayIndex = %d, want %d", c.name, got, c.want)
		}
	}
	if got, want := WeekStart(time.Date(2026, 3, 10, 8, 0, 0, 0, ny)), at(ny, 2026, 3, 4, 0, 0); got != want {
		t.Errorf("Start of the week across daylight saving time = %v, want %v", time.Unix(got, 0).In(ny), time.Unix(want, 0).In(ny))
	}
}

func TestDays(t *testing.T) {
	// November 14, 2026 is a Saturday.
	got := Days(time.Date(2026, 11, 14, 22, 0, 0, 0, time.Local))
	day := func(n int) time.Time { return time.Date(2026, 11, n, 12, 0, 0, 0, time.Local) }
	want := [WeekDays]Day{
		{day(14)}, {day(13)}, {day(12)}, {day(11)}, {day(10)}, {day(9)}, {day(8)},
	}
	if got != want {
		t.Errorf("Days = %v", got)
	}
	if got := Days(time.Date(2026, 3, 2, 1, 0, 0, 0, time.Local)); got[2].Date.Format("1/2") != "2/28" || got[6].Date.Format("1/2") != "2/24" {
		t.Errorf("Unexpected days across a month boundary: %v", got)
	}
}

func TestByDay(t *testing.T) {
	now := time.Date(2026, 11, 14, 20, 0, 0, 0, time.Local)
	hour := func(daysAgo, h int) int64 {
		return time.Date(2026, 11, 14-daysAgo, h, 0, 0, 0, time.Local).Unix()
	}
	type rec struct {
		manga int
		at    int64
	}
	recs := []rec{
		{1, hour(0, 9)}, {2, hour(0, 18)}, {1, hour(0, 12)}, // Today: title 2 is most recent, and title 1 has two rows.
		{3, hour(1, 8)},
		{4, hour(9, 8)}, // Outside this week.
	}
	days := ByDay(recs, func(r rec) int64 { return r.at }, func(r rec) int { return r.manga }, now)
	got := map[int][]Group[rec]{}
	for d, g := range days {
		if len(g) > 0 {
			got[d] = g
		}
	}
	want := map[int][]Group[rec]{
		0: {{2, []rec{{2, hour(0, 18)}}}, {1, []rec{{1, hour(0, 12)}, {1, hour(0, 9)}}}},
		1: {{3, []rec{{3, hour(1, 8)}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ByDay = %v", got)
	}
}

func TestPartial(t *testing.T) {
	now := time.Date(2026, 11, 14, 20, 0, 0, 0, time.Local)
	inWeek := time.Date(2026, 11, 10, 8, 0, 0, 0, time.Local).Unix()
	before := time.Date(2026, 11, 2, 8, 0, 0, 0, time.Local).Unix()
	cases := []struct {
		name string
		at   []int64
		more bool
		want bool
	}{
		{"取满了、最旧的还在这一周", []int64{now.Unix(), inWeek}, true, true},
		{"取满了、最旧的已经出了这一周", []int64{now.Unix(), before}, true, false},
		{"没有更多", []int64{inWeek}, false, false},
		{"空的", nil, true, false},
	}
	for _, c := range cases {
		if got := Partial(c.at, c.more, now); got != c.want {
			t.Errorf("%s：Partial = %v", c.name, got)
		}
	}
}

func TestProgress(t *testing.T) {
	cases := []struct {
		c    Chapter
		want int
	}{
		{Chapter{Read: true}, 100},
		{Chapter{Pages: 20, LastPage: 7}, 40},
		{Chapter{Pages: 3, LastPage: 0}, 33},
		{Chapter{LastPage: 9}, -1},
		{Chapter{Pages: 5, LastPage: 9}, 99},     // Reaching the end without a completion flag does not count as complete.
		{Chapter{Pages: 200, LastPage: 198}, 99}, // Do not round 99.5% up to completion.
	}
	for _, c := range cases {
		if got := Progress(c.c); got != c.want {
			t.Errorf("Progress(%+v) = %d, want %d", c.c, got, c.want)
		}
	}
}

func TestWeekLanes(t *testing.T) {
	now := time.Date(2026, 11, 14, 20, 0, 0, 0, time.Local)
	at := func(daysAgo, h int) int64 { return time.Date(2026, 11, 14-daysAgo, h, 0, 0, 0, time.Local).Unix() }
	ups := []Update{
		{1, "第 5 话", at(0, 9), false, 0}, {1, "第 6 话", at(0, 10), true, 0}, // A favorite with two chapters, neither read.
		{2, "第 3 话", at(0, 11), true, 0}, // Completed: rank it after unfinished reads.
		{3, "第 9 话", at(0, 8), false, 0},
		{3, "第 8 话", at(2, 8), false, 0},
		{4, "第 1 话", at(10, 8), false, 0}, // Outside this week.
	}
	favorite := func(id int) bool { return id == 1 }
	lanes := Week(ups, favorite, nil, now)
	if len(lanes) != 2 || lanes[0].ID != LaneFavorite || lanes[1].ID != LaneUpdates {
		t.Fatalf("The Recently Read lane should be absent without reading records: %+v", lanes)
	}
	fav, rest := lanes[0], lanes[1]
	if e := fav.Days[0]; len(e) != 1 || e[0] != (Entry{Manga: 1, Chapter: "第 6 话", Chapters: 2, Unread: 1, Favorite: true}) {
		t.Errorf("Unexpected favorites for today: %+v", e)
	}
	if got := []int{rest.Days[0][0].Manga, rest.Days[0][1].Manga}; !reflect.DeepEqual(got, []int{3, 2}) {
		t.Errorf("Unfinished entries should precede finished entries: %v", got)
	}
	if fav.ChaptersTotal() != 2 || rest.ChaptersTotal() != 3 || rest.CellCount(0) != 2 {
		t.Errorf("Unexpected totals %d %d or slot count %d", fav.ChaptersTotal(), rest.ChaptersTotal(), rest.CellCount(0))
	}
	open, done := rest.Split(0)
	if len(open) != 1 || len(done) != 1 || SummarizeUpdates(rest.Days[0]) != (UpdatesSummary{Works: 2, Chapters: 2, Unfinished: 1}) {
		t.Errorf("Unexpected segments %v / %v or tray %+v", open, done, SummarizeUpdates(rest.Days[0]))
	}
	if got := SummarizeUpdates(Week([]Update{{2, "第 3 话", at(0, 11), true, 0}}, favorite, nil, now)[0].Days[0]); got != (UpdatesSummary{Works: 1, Chapters: 1}) {
		t.Errorf("Unexpected state when all entries are read: %+v", got)
	}

	reads := []WeekRead{{5, "第 2 话", at(1, 9), 40}, {5, "第 1 话", at(1, 8), 100}, {6, "第 4 话", at(3, 9), 100}, {5, "第 3 话", at(3, 7), 10}}
	all := Week(ups, favorite, reads, now)
	rd := all[2]
	if rd.ID != LaneRecent || rd.Mangas() != 2 || rd.CellCount(1) != 1 || rd.CellCount(3) != 2 {
		t.Errorf("Unexpected recently read counts: %d %d %d", rd.Mangas(), rd.CellCount(1), rd.CellCount(3))
	}
	if e := rd.Days[1]; len(e) != 1 || e[0].Chapter != "第 2 话" || e[0].Pct != 40 {
		t.Errorf("Each title should keep only its latest-read chapter per day: %+v", e)
	}
	if e := rd.Days[3]; len(e) != 2 || e[0].Manga != 5 || e[1].Manga != 6 {
		t.Errorf("Recently Read should list in-progress titles before completed titles: %+v", e)
	}
	if got := SummarizeWeek(all, false); got != (WeekSummary{Chapters: 5, Reads: 2}) {
		t.Errorf("SummarizeWeek = %+v", got)
	}
	if got := SummarizeWeek(all[2:], true); got != (WeekSummary{Reads: 2, Partial: true}) {
		t.Errorf("Unexpected result with only partial reading data: %+v", got)
	}
	if got := Week(nil, favorite, nil, now); len(got) != 0 {
		t.Errorf("Unexpected result for a week without activity: %+v", got)
	}
}

func TestWeekSlotsAndEntries(t *testing.T) {
	t.Run("峰值不超十部时严格一部一格", func(t *testing.T) {
		var counts [WeekDays]WeekDayCounts
		counts[0] = WeekDayCounts{Favorite: 1, Updates: 6, Recent: 2, Total: 9}
		counts[2] = WeekDayCounts{Total: 0}
		step, slots := WeekSlots(counts, 10)
		if step != 1 {
			t.Fatalf("step = %d, want 1", step)
		}
		want0 := []WeekCat{
			WeekCatRecent, WeekCatRecent,
			WeekCatUpdates, WeekCatUpdates, WeekCatUpdates, WeekCatUpdates, WeekCatUpdates, WeekCatUpdates,
			WeekCatFavorite, WeekCatNone,
		}
		if !slices.Equal(slots[0], want0) {
			t.Errorf("Day 0 slots = %v, want %v", slots[0], want0)
		}
		for _, s := range slots[2] {
			if s != WeekCatNone {
				t.Fatalf("An empty day should have no lit slots: %v", slots[2])
			}
		}
	})

	t.Run("高峰多部合为一格且非零类保底一格", func(t *testing.T) {
		var counts [WeekDays]WeekDayCounts
		counts[0] = WeekDayCounts{Favorite: 1, Updates: 7, Recent: 2, Total: 10}
		counts[1] = WeekDayCounts{Favorite: 1, Updates: 14, Recent: 3, Total: 18}
		step, slots := WeekSlots(counts, 10)
		if step != 2 {
			t.Fatalf("step = %d, want 2", step)
		}
		countOf := func(day int, cat WeekCat) int {
			n := 0
			for _, x := range slots[day] {
				if x == cat {
					n++
				}
			}
			return n
		}
		if fav, upd, rec := countOf(0, WeekCatFavorite), countOf(0, WeekCatUpdates), countOf(0, WeekCatRecent); fav < 1 || rec < 1 || fav+upd+rec != 5 {
			t.Errorf("Incorrect slot allocation for day 0: fav=%d upd=%d rec=%d", fav, upd, rec)
		}
		if fav, upd, rec := countOf(1, WeekCatFavorite), countOf(1, WeekCatUpdates), countOf(1, WeekCatRecent); fav != 1 || rec < 1 || fav+upd+rec != 9 {
			t.Errorf("Incorrect slot allocation for day 1: fav=%d upd=%d rec=%d", fav, upd, rec)
		}
	})

	t.Run("统计与过滤顺序", func(t *testing.T) {
		lanes := []Lane{
			{ID: LaneFavorite, Kind: Updates, Days: [WeekDays][]Entry{{{Manga: 1, Chapters: 2, Unread: 1}}}},
			{ID: LaneUpdates, Kind: Updates, Days: [WeekDays][]Entry{{{Manga: 2, Chapters: 1, Unread: 0}}}},
			{ID: LaneRecent, Kind: Reads, Days: [WeekDays][]Entry{{{Manga: 3, Chapter: "第 5 话", Pct: 50}}}},
		}
		stats := WeekDayStats(lanes)
		if stats[0] != (WeekDayCounts{Favorite: 1, Updates: 1, Recent: 1, FavChapters: 2, UpdChapters: 1, FavUnread: 1, Total: 3}) {
			t.Fatalf("WeekDayStats = %+v", stats[0])
		}
		all := WeekDayEntries(lanes, 0, "")
		if len(all) != 3 || all[0].Kind != LaneFavorite || all[1].Kind != LaneRecent || all[2].Kind != LaneUpdates {
			t.Errorf("All filter order is wrong: unread or in-progress entries should precede read updates: %+v", all)
		}
		if !all[0].Favorite || all[1].Favorite || all[2].Favorite {
			t.Errorf("Unexpected favorite mark: %+v", all)
		}
		onlyFav := WeekDayEntries(lanes, 0, LaneFavorite)
		if len(onlyFav) != 1 || onlyFav[0].Manga != 1 {
			t.Errorf("Unexpected Favorites-only result: %+v", onlyFav)
		}
	})

	t.Run("全部视图八档优先级与阅读筛选排序", func(t *testing.T) {
		now := time.Date(2026, 11, 14, 20, 0, 0, 0, time.Local)
		at := func(h int) int64 { return time.Date(2026, 11, 14, h, 0, 0, 0, time.Local).Unix() }
		// Make read updates and completed reads newer on purpose, so the test proves priority takes precedence over time.
		ups := []Update{
			{1, "第 1 话", at(18), true, 0},  // Favorite update, already read.
			{2, "第 2 话", at(10), false, 0}, // Favorite update, unread.
			{3, "第 3 话", at(19), true, 0},  // Ordinary update, already read.
			{4, "第 4 话", at(11), false, 0}, // Ordinary update, unread.
		}
		reads := []WeekRead{
			{5, "第 5 话", at(20), 100}, // Ordinary read, complete.
			{6, "第 6 话", at(12), 40},  // Ordinary read, in progress.
			{7, "第 7 话", at(19), 100}, // Favorite read, complete.
			{8, "第 8 话", at(9), 30},   // Favorite read, in progress.
		}
		fav := func(id int) bool { return id == 1 || id == 2 || id == 7 || id == 8 }
		lanes := Week(ups, fav, reads, now)

		all := WeekDayEntries(lanes, 0, "")
		var got []int
		for _, e := range all {
			got = append(got, e.Manga)
		}
		// Expected order: 2 (favorite unread update), 8 (favorite in progress), 4 (ordinary unread update), 6 (ordinary in progress), then 1, 7, 3, and 5 in the same priority order for read or completed items.
		want := []int{2, 8, 4, 6, 1, 7, 3, 5}
		if !slices.Equal(got, want) {
			t.Fatalf("Unexpected All view priority: got=%v want=%v entries=%+v", got, want, all)
		}

		onlyRead := WeekDayEntries(lanes, 0, LaneRecent)
		var gotRead []int
		for _, e := range onlyRead {
			gotRead = append(gotRead, e.Manga)
		}
		wantRead := []int{8, 6, 7, 5}
		if !slices.Equal(gotRead, wantRead) {
			t.Fatalf("Unexpected Recently Read sort order: got=%v want=%v", gotRead, onlyRead)
		}
		if !onlyRead[0].Favorite || onlyRead[1].Favorite || !onlyRead[2].Favorite || onlyRead[3].Favorite {
			t.Errorf("Unexpected favorite mark under Recently Read: %+v", onlyRead)
		}
	})
}

func TestWeekByWorkKeepsLatestEditionAndCountsOnce(t *testing.T) {
	now := time.Date(2026, 4, 23, 12, 0, 0, 0, time.UTC)
	at := now.Unix()
	updates := []Update{
		{Manga: 10, Chapter: "甲版新一话", At: at - 10},
		{Manga: 11, Chapter: "乙版新一话", At: at - 5},
		{Manga: 10, Chapter: "甲版昨天一话", At: at - 86_400},
	}
	rep := func(int) int { return 10 }
	lanes := WeekByWork(updates, func(int) bool { return true }, nil, now, rep)
	if len(lanes) != 1 || len(lanes[0].Days[0]) != 1 || lanes[0].Mangas() != 1 {
		t.Fatalf("A work was counted more than once across sources: %+v", lanes)
	}
	today := lanes[0].Days[0][0]
	if today.Manga != 11 || today.Chapters != 2 || today.Chapter != updates[1].Chapter {
		t.Fatalf("The most recently updated edition's actual source was lost: %+v", today)
	}
	if top := MonthByWork(updates, now, rep).Top(10); len(top) != 1 || top[0].Chapters != 3 {
		t.Fatalf("The calendar counted a work more than once: %+v", top)
	}
}
