package home

import (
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
		// 2026-11-15 是周日，这一周的周一是 11-09，往前 19 周是 06-29
		{"周日", time.Date(2026, 11, 15, 22, 0, 0, 0, shanghai), time.Date(2026, 6, 29, 0, 0, 0, 0, shanghai)},
		{"周一零点", time.Date(2026, 11, 9, 0, 0, 0, 0, shanghai), time.Date(2026, 6, 29, 0, 0, 0, 0, shanghai)},
		// 中间隔着进、退夏令时，按日历往前数，起点还是周一零点
		{"跨夏令时", time.Date(2026, 3, 10, 8, 0, 0, 0, ny), time.Date(2025, 10, 27, 0, 0, 0, 0, ny)},
		{"跨年", time.Date(2027, 1, 2, 12, 0, 0, 0, shanghai), time.Date(2026, 8, 17, 0, 0, 0, 0, shanghai)},
	}
	for _, c := range cases {
		if got := StatsSince(c.now); got != c.want.Unix() {
			t.Errorf("%s：起点 %v，想要 %v", c.name, time.Unix(got, 0).In(c.now.Location()), c.want)
		}
	}
}

func TestSummarizeHeat(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(m time.Month, d, h, min int) int64 { return time.Date(2026, m, d, h, min, 0, 0, ny).Unix() }
	// 2026-11-04 是周三：最后一列是 11-02（周一，退夏令时次日）到 11-08，周四起还没到
	now := time.Date(2026, 11, 4, 20, 0, 0, 0, ny)
	last := (HeatWeeks - 1) * 7
	reads := []StatRead{
		{1, at(11, 4, 0, 5), true},   // 今天
		{1, at(11, 4, 23, 59), true}, // 今天
		{2, at(11, 5, 1, 0), true},   // 时钟快了的未来算今天
		{2, at(11, 1, 23, 30), true}, // 退夏令时那天（25 小时）的末尾，还是上周日
		{3, at(11, 1, 0, 30), true},  // 同一天开头
		{3, at(3, 8, 3, 0), true},    // 进夏令时那天，在窗口外
		{4, at(11, 3, 12, 0), false}, // 读了没读完：不进热力图
		{5, 0, true},                 // 没有时间
	}
	s := Summarize(reads, now)
	for _, c := range []struct {
		name string
		i    int
		want int
	}{
		{"今天（周三）", last + 2, 3},
		{"周二只读了一半", last + 1, 0},
		{"上周日（退夏令时那天）", last - 1, 2},
		{"周四还没到", last + 3, -1},
		{"周日还没到", last + 6, -1},
		{"第一格", 0, 0},
	} {
		if got := s.Heat[c.i]; got != c.want {
			t.Errorf("%s：第 %d 格 %d，想要 %d", c.name, c.i, got, c.want)
		}
	}
	// 进夏令时那天的一格：窗口从 2026-06-22 起，三月的不算
	if !s.Any {
		t.Error("窗口里有记录")
	}
	if got := Summarize(nil, now); got.Any || got.Streak != 0 || got.WeekDone != 0 {
		t.Errorf("没有记录 %+v", got)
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
	if s.WeekDone != 4 || s.WeekWorks != 3 {
		t.Errorf("本周读完 %d 话、读过 %d 部，想要 4、3", s.WeekDone, s.WeekWorks)
	}
	// 本周读完等于热力图最后一列加起来
	sum := 0
	for _, n := range s.Heat[(HeatWeeks-1)*7:] {
		sum += max(n, 0)
	}
	if sum != s.WeekDone {
		t.Errorf("最后一列合计 %d，本周读完 %d", sum, s.WeekDone)
	}
	if s.MonthDone != 5 || s.Month != time.November || s.Footer() != "近 20 周 · 11 月读完 5 话" {
		t.Errorf("本月 %d 月 %d 话，底下的字 %q", s.Month, s.MonthDone, s.Footer())
	}
}

func TestSummarizeMonthFooter(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	// 12-02 是周三：上个月最后两天在同一列，不算本月
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, loc)
	s := Summarize([]StatRead{
		{1, time.Date(2026, 12, 1, 0, 0, 0, 0, loc).Unix(), true},
		{1, time.Date(2026, 11, 30, 23, 59, 0, 0, loc).Unix(), true},
		{2, time.Date(2026, 12, 2, 8, 0, 0, 0, loc).Unix(), false},
	}, now)
	if got := s.Footer(); got != "近 20 周 · 12 月读完 1 话" {
		t.Errorf("底下的字 %q", got)
	}
	if s.WeekDone != 2 {
		t.Errorf("本周读完 %d，想要 2（周一 11-30 也是本周）", s.WeekDone)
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
			t.Errorf("%s：连续 %d 天，想要 %d", c.name, got, c.want)
		}
	}
	// 天天都读，数到热力图第一格为止
	var all []StatRead
	for i := range 400 {
		all = append(all, StatRead{1, time.Date(2026, 11, 15-i, 12, 0, 0, 0, loc).Unix(), true})
	}
	s := Summarize(all, now)
	if want := (HeatWeeks-1)*7 + 7; s.Streak != want {
		t.Errorf("天天读：连续 %d 天，想要 %d（周日是最后一列第 7 格）", s.Streak, want)
	}
}

func TestHeatLevel(t *testing.T) {
	for n, want := range map[int]int{-1: -1, 0: 0, 1: 1, 2: 2, 3: 2, 4: 3, 6: 3, 7: 4, 40: 4} {
		if got := HeatLevel(n); got != want {
			t.Errorf("HeatLevel(%d) = %d，想要 %d", n, got, want)
		}
	}
}
