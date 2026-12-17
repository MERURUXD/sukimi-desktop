package home

import (
	"slices"
	"testing"
	"time"
)

func TestStatsSince(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		// 2026-11-15 是周日，这一周的周一是 11-09，往前 52 周是 2025-11-10
		{"周日", time.Date(2026, 11, 15, 22, 0, 0, 0, shanghai), time.Date(2025, 11, 10, 0, 0, 0, 0, shanghai)},
		{"周一零点", time.Date(2026, 11, 9, 0, 0, 0, 0, shanghai), time.Date(2025, 11, 10, 0, 0, 0, 0, shanghai)},
		// 中间隔着进、退夏令时，按日历往前数，起点还是周一零点
		{"跨夏令时", time.Date(2026, 3, 10, 8, 0, 0, 0, ny), time.Date(2025, 3, 10, 0, 0, 0, 0, ny)},
		{"跨年", time.Date(2027, 1, 2, 12, 0, 0, 0, shanghai), time.Date(2025, 12, 29, 0, 0, 0, 0, shanghai)},
		// 2012 是闰年，12-31 是周一：热力图从 01-02 起，今年读完要从元旦算
		{"闰年年底的周一", time.Date(2012, 12, 31, 9, 0, 0, 0, shanghai), time.Date(2012, 1, 1, 0, 0, 0, 0, shanghai)},
	}
	for _, c := range cases {
		if got := StatsSince(c.now); got != c.want.Unix() {
			t.Errorf("%s: start date %v, want %v", c.name, time.Unix(got, 0).In(c.now.Location()), c.want)
		}
	}
}

func dayIndex(s Stats, m time.Month, d int) int {
	for i := range HeatDays {
		if day := s.Day(i); day.Month() == m && day.Day() == d {
			return i
		}
	}
	return -1
}

func TestSummarizeHeat(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(m time.Month, d, h, min int) int64 { return time.Date(2026, m, d, h, min, 0, 0, ny).Unix() }
	// 2026-11-04 是周三：最后一列是 11-02（周一，退夏令时次日）到 11-08，周四起还没到；第一格是 2025-11-03
	now := time.Date(2026, 11, 4, 20, 0, 0, 0, ny)
	last := (HeatWeeks - 1) * 7
	reads := []StatRead{
		{1, at(11, 4, 0, 5), true},                                // 今天
		{1, at(11, 4, 23, 59), true},                              // 今天
		{2, at(11, 5, 1, 0), true},                                // 时钟快了的未来算今天
		{2, at(11, 1, 23, 30), true},                              // 退夏令时那天（25 小时）的末尾，还是上周日
		{3, at(11, 1, 0, 30), true},                               // 同一天开头
		{3, at(3, 8, 3, 0), true},                                 // 进夏令时那天（23 小时）
		{3, at(3, 8, 23, 30), true},                               // 同一天末尾
		{4, at(11, 3, 12, 0), false},                              // 读了没读完：不进热力图
		{5, 0, true},                                              // 没有时间
		{6, time.Date(2025, 11, 2, 12, 0, 0, 0, ny).Unix(), true}, // 窗口前一天
	}
	s := Summarize(reads, now)
	if got := s.Day(0); got.Year() != 2025 || got.Month() != 11 || got.Day() != 3 || got.Weekday() != time.Monday {
		t.Errorf("First cell is %v, want Monday 2025-11-03", got)
	}
	if s.Today != last+2 {
		t.Errorf("Today is in cell %d, want %d", s.Today, last+2)
	}
	for _, c := range []struct {
		name string
		i    int
		want int
	}{
		{"今天（周三）", last + 2, 3},
		{"周二只读了一半", last + 1, 0},
		{"上周日（退夏令时那天）", last - 1, 2},
		{"进夏令时那天", dayIndex(s, 3, 8), 2},
		{"周四还没到", last + 3, -1},
		{"周日还没到", last + 6, -1},
		{"第一格", 0, 0},
	} {
		if got := s.Heat[c.i]; got != c.want {
			t.Errorf("%s: cell %d has %d, want %d", c.name, c.i, got, c.want)
		}
	}
	if s.Done(0) != 7 || s.Done(last) != 3 {
		t.Errorf("Chapters finished: %d in the past year, %d this week; want 7 and 3", s.Done(0), s.Done(last))
	}
	if got := Summarize(nil, now); got.Any || got.Streak != 0 || got.WeekDone != 0 || got.Longest != 0 {
		t.Errorf("Unexpected summary for no reading records: %+v", got)
	}
}

func TestSummarizeDayWorks(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := func(d, h int) int64 { return time.Date(2026, 11, d, h, 0, 0, 0, loc).Unix() }
	now := time.Date(2026, 11, 18, 21, 0, 0, 0, loc)
	s := Summarize([]StatRead{
		{1, at(17, 9), true},
		{2, at(17, 10), true},
		{2, at(17, 11), true},
		{3, at(17, 12), true},
		{4, at(17, 13), false}, // 没读完不算这天读的作品
	}, now)
	want := []WorkCount{{Manga: 2, N: 2}, {Manga: 3, N: 1}, {Manga: 1, N: 1}}
	got := s.Works[s.Today-1]
	if !slices.EqualFunc(got, want, func(a, b WorkCount) bool { return a.Manga == b.Manga && a.N == b.N }) {
		t.Errorf("Yesterday's titles: got %+v, want most chapters first, most recently read first on ties: %+v", got, want)
	}
	if len(s.Works[s.Today]) != 0 {
		t.Errorf("Unexpected results for a day with no reading: %+v", s.Works[s.Today])
	}
}

func TestSummarizeWeekCounts(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := func(d, h int) int64 { return time.Date(2026, 11, d, h, 0, 0, 0, loc).Unix() }
	// 2026-11-15 是周日：本周是 11-09 到 11-15
	now := time.Date(2026, 11, 15, 21, 0, 0, 0, loc)
	s := Summarize([]StatRead{
		{1, at(15, 9), true},
		{1, at(14, 9), true},
		{2, at(9, 0), true},   // 周一零点算本周
		{3, at(12, 9), false}, // 读了没读完：算读过，不算读完
		{4, at(8, 23), true},  // 上周日
		{1, at(10, 9), true},
	}, now)
	if s.WeekDone != 4 || !slices.Equal(s.WeekWorks, []int{1, 3, 2}) {
		t.Errorf("This week: %d chapters finished, titles read %v; want 4 and [1 3 2], newest first", s.WeekDone, s.WeekWorks)
	}
	if sum := s.Done((HeatWeeks - 1) * 7); sum != s.WeekDone {
		t.Errorf("Last column totals %d, but the week has %d finished chapters", sum, s.WeekDone)
	}
	if s.MonthDone != 5 || s.Month != time.November {
		t.Errorf("Current month %d has %d chapters", s.Month, s.MonthDone)
	}
}

func TestSummarizeMonthAndLastMonth(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	day := func(y int, m time.Month, d int) int64 { return time.Date(y, m, d, 20, 0, 0, 0, loc).Unix() }
	cases := []struct {
		name            string
		now             time.Time
		reads           []StatRead
		month, prevSame int
	}{
		// 12-02 是周三：上个月最后两天在同一列，不算本月
		{"月初", time.Date(2026, 12, 2, 23, 0, 0, 0, loc), []StatRead{
			{1, day(2026, 12, 1), true}, {1, day(2026, 11, 30), true}, {2, day(2026, 12, 2), false},
			{1, day(2026, 11, 1), true}, {1, day(2026, 11, 2), true}, {1, day(2026, 11, 3), true},
		}, 1, 2},
		// 1 月比去年 12 月
		{"跨年", time.Date(2027, 1, 10, 9, 0, 0, 0, loc), []StatRead{
			{1, day(2027, 1, 3), true}, {1, day(2026, 12, 10), true}, {1, day(2026, 12, 11), true},
		}, 1, 1},
		// 3-31 比 2 月：2 月没有 31 日，整个 2 月都算同期，3 月的不算
		{"上月没有这一天", time.Date(2026, 3, 31, 9, 0, 0, 0, loc), []StatRead{
			{1, day(2026, 2, 28), true}, {1, day(2026, 2, 1), true}, {1, day(2026, 3, 1), true}, {1, day(2026, 1, 31), true},
		}, 1, 2},
		{"上月同一日之后的不算", time.Date(2026, 11, 15, 9, 0, 0, 0, loc), []StatRead{
			{1, day(2026, 10, 15), true}, {1, day(2026, 10, 16), true}, {1, day(2026, 10, 1), false},
		}, 0, 1},
	}
	for _, c := range cases {
		s := Summarize(c.reads, c.now)
		if s.MonthDone != c.month || s.PrevSame != c.prevSame {
			t.Errorf("%s: this month %d, same period last month %d; want %d, %d", c.name, s.MonthDone, s.PrevSame, c.month, c.prevSame)
		}
	}
}

func TestSummarizeYear(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	day := func(y int, m time.Month, d int) int64 { return time.Date(y, m, d, 20, 0, 0, 0, loc).Unix() }
	s := Summarize([]StatRead{
		{1, day(2026, 1, 1), true}, {1, day(2026, 1, 20), true}, {1, day(2026, 6, 1), true},
		{1, day(2026, 6, 2), false}, {1, day(2025, 12, 31), true},
	}, time.Date(2026, 11, 15, 9, 0, 0, 0, loc))
	if s.YearDone != 3 || s.YearMonths != [12]int{2, 0, 0, 0, 0, 1} {
		t.Errorf("Unexpected chapter count for this year: %d, by month %v", s.YearDone, s.YearMonths)
	}
	// 热力图从 2012-01-02 起，元旦读的只进今年
	s = Summarize([]StatRead{{1, day(2012, 1, 1), true}, {1, day(2012, 1, 2), true}}, time.Date(2012, 12, 31, 9, 0, 0, 0, loc))
	if s.YearDone != 2 || s.Done(0) != 1 {
		t.Errorf("Leap-year end: yearly count %d, heatmap count %d; want 2 and 1", s.YearDone, s.Done(0))
	}
}

func TestSummarizeStreak(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	day := func(y int, m time.Month, d int) int64 { return time.Date(y, m, d, 20, 0, 0, 0, loc).Unix() }
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, loc)
	cases := []struct {
		name  string
		now   time.Time
		reads []StatRead
		want  int
	}{
		{"今天和前两天", now, []StatRead{{1, day(2026, 11, 15), true}, {1, day(2026, 11, 14), true}, {1, day(2026, 11, 13), true}}, 3},
		{"今天还没读，到昨天", now, []StatRead{{1, day(2026, 11, 14), true}, {1, day(2026, 11, 13), true}}, 2},
		{"中间断一天", now, []StatRead{{1, day(2026, 11, 15), true}, {1, day(2026, 11, 13), true}, {1, day(2026, 11, 12), true}}, 1},
		{"昨天也没读", now, []StatRead{{1, day(2026, 11, 13), true}}, 0},
		{"今天只读了一半不算", now, []StatRead{{1, day(2026, 11, 15), false}, {1, day(2026, 11, 14), true}}, 1},
		{"跨年", time.Date(2027, 1, 2, 9, 0, 0, 0, loc), []StatRead{
			{1, day(2027, 1, 2), true}, {1, day(2027, 1, 1), true}, {2, day(2026, 12, 31), true}, {2, day(2026, 12, 30), true},
		}, 4},
	}
	for _, c := range cases {
		if got := Summarize(c.reads, c.now).Streak; got != c.want {
			t.Errorf("%s: streak of %d days, want %d", c.name, got, c.want)
		}
	}
	var all []StatRead
	for i := range 400 {
		all = append(all, StatRead{1, time.Date(2026, 11, 15-i, 12, 0, 0, 0, loc).Unix(), true})
	}
	s := Summarize(all, now)
	if want := (HeatWeeks-1)*7 + 7; s.Streak != want || s.Longest != want || s.LongestEnd != s.Today {
		t.Errorf("Daily reading: current streak %d days, longest streak %d days ending at cell %d; want %d (Sunday is the seventh cell in the last column)", s.Streak, s.Longest, s.LongestEnd, want)
	}
}

func TestSummarizeLongest(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	day := func(m time.Month, d int) int64 { return time.Date(2026, m, d, 20, 0, 0, 0, loc).Unix() }
	var reads []StatRead
	for d := 1; d <= 5; d++ {
		reads = append(reads, StatRead{1, day(3, d), true}, StatRead{1, day(8, 10+d), true})
	}
	reads = append(reads, StatRead{1, day(8, 16), false}) // 没读完接不上
	s := Summarize(reads, time.Date(2026, 11, 15, 9, 0, 0, 0, loc))
	if end := s.Day(s.LongestEnd); s.Longest != 5 || end.Month() != 8 || end.Day() != 15 {
		t.Errorf("Longest streak is %d days, ending %v; want 5 days, with the tie broken by the later end date of August 15", s.Longest, end)
	}
}

func TestSummarizeTop(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, loc)
	ago := func(d int) int64 { return now.AddDate(0, 0, -d).Unix() }
	s := Summarize([]StatRead{
		{1, ago(0), true}, {1, ago(29), true}, // 第 30 天（含今天）还算
		{2, ago(30), true}, {2, ago(30), true}, {2, ago(31), true}, // 30 天前的不算
		{3, ago(3), true}, {3, ago(4), true},
		{4, ago(1), true},
		{5, ago(2), true},
		{6, ago(2), false},
	}, now)
	ids := make([]int, len(s.Top))
	for i, w := range s.Top {
		ids[i] = w.Manga
	}
	if !slices.Equal(ids, []int{1, 3, 4, 5}) || s.TopWorks != 4 || s.Top[1].N != 2 {
		t.Errorf("Top titles in the past 30 days: %+v, %d total; want 1, 3 (most recently read first on ties), 4, 5", s.Top, s.TopWorks)
	}
}

func TestHeatLevel(t *testing.T) {
	for n, want := range map[int]int{-1: -1, 0: 0, 1: 1, 2: 2, 3: 2, 4: 3, 6: 3, 7: 4, 40: 4} {
		if got := HeatLevel(n); got != want {
			t.Errorf("HeatLevel(%d) = %d, want %d", n, got, want)
		}
	}
}

// 按代表成员汇总时，各段时间只记这段里真读过的来源：一年里别处读过的来源不算进这一天、这一周。
func TestSummarizeSourcesPerPeriod(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, loc)
	at := func(m time.Month, d int) int64 { return time.Date(2026, m, d, 10, 0, 0, 0, loc).Unix() }
	// 作品以 1 代表：今天在来源 2 上读完，几个月前在来源 1 上读完
	reads := []StatRead{{1, at(11, 15), true}, {1, at(8, 1), true}}
	s := SummarizeSources(reads, []int{2, 1}, now)
	if got := s.Works[s.Today]; len(got) != 1 || !slices.Equal(got[0].Sources, []int{2}) {
		t.Errorf("Today's titles: %+v; source should be 2 only", got)
	}
	if got := s.WeekSources[1]; !slices.Equal(got, []int{2}) {
		t.Errorf("Sources this week: %v, want only 2", got)
	}
	if len(s.Top) != 1 || !slices.Equal(s.Top[0].Sources, []int{2}) {
		t.Errorf("Most-read titles: %+v; only source 2 was read in the past %d days", s.Top, TopDays)
	}
	if s := Summarize(reads, now); !slices.Equal(s.Top[0].Sources, []int{1}) {
		t.Errorf("With no sources provided, the title itself should be the source; got %v", s.Top[0].Sources)
	}
}
