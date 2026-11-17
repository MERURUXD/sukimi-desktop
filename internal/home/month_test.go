package home

import (
	"reflect"
	"testing"
	"time"
)

func TestMonthGridStart(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	cases := []struct {
		name  string
		now   time.Time
		first time.Time // 第一格那天本地零点
	}{
		{"1 号是周日，往前退 6 天", time.Date(2026, 11, 14, 9, 0, 0, 0, shanghai), time.Date(2026, 10, 26, 0, 0, 0, 0, shanghai)},
		{"1 号是周一，就从 1 号起", time.Date(2026, 6, 30, 23, 59, 0, 0, shanghai), time.Date(2026, 6, 1, 0, 0, 0, 0, shanghai)},
		{"1 号是周四，跨年退到上一年", time.Date(2026, 1, 1, 0, 0, 0, 0, shanghai), time.Date(2025, 12, 29, 0, 0, 0, 0, shanghai)},
		{"闰年二月", time.Date(2028, 2, 29, 12, 0, 0, 0, shanghai), time.Date(2028, 1, 31, 0, 0, 0, 0, shanghai)},
		{"美东进夏令时的那个月", time.Date(2026, 3, 20, 8, 0, 0, 0, ny), time.Date(2026, 2, 23, 0, 0, 0, 0, ny)},
		{"美东退夏令时，1 号当天就是退的那天", time.Date(2026, 11, 1, 23, 30, 0, 0, ny), time.Date(2026, 10, 26, 0, 0, 0, 0, ny)},
	}
	for _, c := range cases {
		if got := MonthStart(c.now); got != c.first.Unix() {
			t.Errorf("%s：MonthStart = %v，想要 %v", c.name, time.Unix(got, 0).In(c.now.Location()), c.first)
		}
		m := MonthOf(nil, c.now)
		if len(m.Days) != 42 {
			t.Fatalf("%s：%d 格", c.name, len(m.Days))
		}
		y, mo, _ := c.now.Date()
		one := time.Date(y, mo, 1, 12, 0, 0, 0, c.now.Location())
		d0 := m.Days[0].Date
		if d0.Weekday() != time.Monday || d0.After(one) || one.Sub(d0) >= 7*24*time.Hour {
			t.Errorf("%s：第一格 %v（%v）不是 1 号当天或之前最近的周一", c.name, d0, d0.Weekday())
		}
		for i := 1; i < len(m.Days); i++ {
			prev, cur := m.Days[i-1].Date, m.Days[i].Date
			if next := time.Date(prev.Year(), prev.Month(), prev.Day()+1, 12, 0, 0, 0, prev.Location()); !cur.Equal(next) {
				t.Errorf("%s：第 %d 格 %v 接不上前一格 %v", c.name, i, cur, prev)
				break
			}
		}
		today := 0
		for _, d := range m.Days {
			if d.Today {
				today++
				if d.Date.Day() != c.now.Day() || !d.InMonth {
					t.Errorf("%s：今天落在 %v", c.name, d.Date)
				}
			}
		}
		if today != 1 {
			t.Errorf("%s：今天有 %d 格", c.name, today)
		}
	}
}

func TestMonthSinceCoversWeek(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	// 2026-07-01 是周三：月历从 6/29 起，这一周从 6/25 起，比月历还早
	now := time.Date(2026, 7, 1, 10, 0, 0, 0, loc)
	if got, want := Since(now, true), time.Date(2026, 6, 25, 0, 0, 0, 0, loc).Unix(); got != want {
		t.Errorf("月初取的起点 %v，想要 %v", time.Unix(got, 0).In(loc), time.Unix(want, 0).In(loc))
	}
	now = time.Date(2026, 11, 14, 10, 0, 0, 0, loc)
	if got, want := Since(now, true), time.Date(2026, 10, 26, 0, 0, 0, 0, loc).Unix(); got != want {
		t.Errorf("月中取的起点 %v，想要 %v", time.Unix(got, 0).In(loc), time.Unix(want, 0).In(loc))
	}
	if got := Since(now, false); got != WeekStart(now) {
		t.Errorf("只看周视图取的起点 %v", time.Unix(got, 0).In(loc))
	}
}

func TestMonthBuckets(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(m time.Month, d, h, min int) int64 { return time.Date(2026, m, d, h, min, 0, 0, ny).Unix() }
	// 2026-11-01 是周日、美东退夏令时（那天 25 小时）；月历从 10/26 起
	now := time.Date(2026, 11, 4, 9, 0, 0, 0, ny)
	ups := []Update{
		{1, "第 3 话", at(11, 1, 23, 30), false}, // 退夏令时那天的末尾仍是 11/1
		{1, "第 2 话", at(11, 1, 0, 30), true},
		{2, "第 7 话", at(11, 1, 12, 0), true},
		{3, "第 1 话", at(11, 2, 0, 0), false},    // 第二天零点
		{4, "第 9 话", at(10, 31, 23, 59), false}, // 上个月补的格子
		{5, "第 4 话", at(11, 5, 10, 0), false},   // 时钟快了，算今天
		{6, "第 1 话", at(10, 25, 23, 59), false}, // 月历第一格之前
	}
	m := MonthOf(ups, now)
	byDay := map[string][]Entry{}
	for _, d := range m.Days {
		if len(d.Entries) > 0 {
			byDay[d.Date.Format("01-02")] = d.Entries
		}
	}
	want := map[string][]Entry{
		"11-01": {{Manga: 1, Chapter: "第 3 话", Chapters: 2, Unread: 1}, {Manga: 2, Chapter: "第 7 话", Chapters: 1}},
		"11-02": {{Manga: 3, Chapter: "第 1 话", Chapters: 1, Unread: 1}},
		"10-31": {{Manga: 4, Chapter: "第 9 话", Chapters: 1, Unread: 1}},
		"11-04": {{Manga: 5, Chapter: "第 4 话", Chapters: 1, Unread: 1}},
	}
	if !reflect.DeepEqual(byDay, want) {
		t.Errorf("按天分 %+v\n想要 %+v", byDay, want)
	}
	if m.Chapters() != 5 || m.Summary() != "11 月 · 新章节 5 话" {
		t.Errorf("本月 %d 话，副文 %q", m.Chapters(), m.Summary())
	}
	cell := func(month time.Month, day int) MonthDay {
		for _, d := range m.Days {
			if d.Date.Month() == month && d.Date.Day() == day {
				return d
			}
		}
		t.Fatalf("没有 %d/%d", month, day)
		return MonthDay{}
	}
	for _, c := range []struct {
		d          MonthDay
		num, label string
	}{
		{cell(11, 1), "1", "11 月 1 日，2 部更新 3 话"},
		{cell(11, 4), "4", "11 月 4 日（今天），1 部更新 1 话"},
		{cell(11, 3), "3", "11 月 3 日，没有更新"},
		{cell(11, 5), "5", "11 月 5 日，还没到"},
		{cell(10, 31), "10/31", "10 月 31 日，1 部更新 1 话"},
		{cell(10, 27), "10/27", "10 月 27 日，没有更新"},
		{cell(12, 6), "12/6", "12 月 6 日，还没到"},
	} {
		if c.d.Num() != c.num || c.d.Label() != c.label {
			t.Errorf("格子 %q %q，想要 %q %q", c.d.Num(), c.d.Label(), c.num, c.label)
		}
	}
	if cell(10, 31).InMonth || cell(10, 31).Future {
		t.Error("上个月的格子算成了本月或还没到")
	}
	open, done := SplitDone(cell(11, 1).Entries)
	if len(open) != 1 || open[0].Manga != 1 || len(done) != 1 || done[0].Manga != 2 || UpdatesMeta(cell(11, 1).Entries) != "2 部 · 3 话 · 1 部没读完" {
		t.Errorf("托盘分段 %v / %v，副文 %q", open, done, UpdatesMeta(cell(11, 1).Entries))
	}
	if got := MonthOf(nil, now).Summary(); got != "11 月" {
		t.Errorf("没有更新的月：%q", got)
	}
}

func TestMonthTop(t *testing.T) {
	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.Local)
	at := func(m time.Month, d int) int64 { return time.Date(2026, m, d, 10, 0, 0, 0, time.Local).Unix() }
	ups := []Update{
		{2, "第 1 话", at(11, 4), true}, {2, "第 2 话", at(11, 4), true},
		{1, "第 1 话", at(11, 2), false}, {1, "第 2 话", at(11, 3), false},
		{3, "第 1 话", at(11, 5), false},
		// 上个月补在月历里的格子不算
		{4, "第 1 话", at(10, 27), false}, {4, "第 2 话", at(10, 28), false}, {4, "第 3 话", at(10, 29), false},
	}
	got := MonthOf(ups, now).Top(2)
	if want := []MonthTop{{1, 2}, {2, 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("这个月更新最多 %v，想要 %v", got, want)
	}
	if n := len(MonthOf(nil, now).Top(5)); n != 0 {
		t.Errorf("没有更新时列了 %d 部", n)
	}
}
