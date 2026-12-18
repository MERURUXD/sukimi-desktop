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
		first time.Time // Local midnight for the first cell.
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
			t.Errorf("%s: MonthStart = %v, want %v", c.name, time.Unix(got, 0).In(c.now.Location()), c.first)
		}
		m := MonthOf(nil, c.now)
		if len(m.Days) != 42 {
			t.Fatalf("%s: unexpected number of cells: %d", c.name, len(m.Days))
		}
		y, mo, _ := c.now.Date()
		one := time.Date(y, mo, 1, 12, 0, 0, 0, c.now.Location())
		d0 := m.Days[0].Date
		if d0.Weekday() != time.Monday || d0.After(one) || one.Sub(d0) >= 7*24*time.Hour {
			t.Errorf("%s: first cell %v (%v) is not the Monday on or immediately before the 1st", c.name, d0, d0.Weekday())
		}
		for i := 1; i < len(m.Days); i++ {
			prev, cur := m.Days[i-1].Date, m.Days[i].Date
			if next := time.Date(prev.Year(), prev.Month(), prev.Day()+1, 12, 0, 0, 0, prev.Location()); !cur.Equal(next) {
				t.Errorf("%s: cell %d (%v) does not follow the preceding cell (%v)", c.name, i, cur, prev)
				break
			}
		}
		today := 0
		for _, d := range m.Days {
			if d.Today {
				today++
				if d.Date.Day() != c.now.Day() || !d.InMonth {
					t.Errorf("%s: Today landed in %v", c.name, d.Date)
				}
			}
		}
		if today != 1 {
			t.Errorf("%s: found %d Today cells", c.name, today)
		}
	}
}

func TestMonthSinceCoversWeek(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	// July 1, 2026 is Wednesday. The calendar starts June 29, later than this range's June 25 start.
	now := time.Date(2026, 7, 1, 10, 0, 0, 0, loc)
	if got, want := Since(now, true), time.Date(2026, 6, 25, 0, 0, 0, 0, loc).Unix(); got != want {
		t.Errorf("Fetch start at the beginning of the month = %v, want %v", time.Unix(got, 0).In(loc), time.Unix(want, 0).In(loc))
	}
	now = time.Date(2026, 11, 14, 10, 0, 0, 0, loc)
	if got, want := Since(now, true), time.Date(2026, 10, 26, 0, 0, 0, 0, loc).Unix(); got != want {
		t.Errorf("Fetch start in the middle of the month = %v, want %v", time.Unix(got, 0).In(loc), time.Unix(want, 0).In(loc))
	}
	if got := Since(now, false); got != WeekStart(now) {
		t.Errorf("Unexpected fetch start for week view only: %v", time.Unix(got, 0).In(loc))
	}
}

func TestMonthBuckets(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(m time.Month, d, h, min int) int64 { return time.Date(2026, m, d, h, min, 0, 0, ny).Unix() }
	// November 1, 2026 is Sunday and clocks fall back in US Eastern time, giving it 25 hours. The calendar starts October 26.
	now := time.Date(2026, 11, 4, 9, 0, 0, 0, ny)
	ups := []Update{
		{1, "第 3 话", at(11, 1, 23, 30), false, 0}, // The end of the fall-back day is still November 1.
		{1, "第 2 话", at(11, 1, 0, 30), true, 0},
		{2, "第 7 话", at(11, 1, 12, 0), true, 0},
		{3, "第 1 话", at(11, 2, 0, 0), false, 0},    // Midnight of the following day.
		{4, "第 9 话", at(10, 31, 23, 59), false, 0}, // A leading cell from the previous month.
		{5, "第 4 话", at(11, 5, 10, 0), false, 0},   // A clock-skewed future read is counted as today.
		{6, "第 1 话", at(10, 25, 23, 59), false, 0}, // Before the first calendar cell.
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
		t.Errorf("Daily buckets: %+v\nWant: %+v", byDay, want)
	}
	if m.Chapters() != 5 {
		t.Errorf("Unexpected chapter count this month: %d", m.Chapters())
	}
	cell := func(month time.Month, day int) MonthDay {
		for _, d := range m.Days {
			if d.Date.Month() == month && d.Date.Day() == day {
				return d
			}
		}
		t.Fatalf("Missing %d/%d", month, day)
		return MonthDay{}
	}
	for _, c := range []struct {
		d          MonthDay
		month, day int
	}{
		{cell(11, 1), 11, 1},
		{cell(11, 4), 11, 4},
		{cell(11, 3), 11, 3},
		{cell(11, 5), 11, 5},
		{cell(10, 31), 10, 31},
		{cell(10, 27), 10, 27},
		{cell(12, 6), 12, 6},
	} {
		if int(c.d.Date.Month()) != c.month || c.d.Date.Day() != c.day {
			t.Errorf("Cell = %v, want %d/%d", c.d.Date, c.month, c.day)
		}
	}
	if cell(10, 31).InMonth || cell(10, 31).Future {
		t.Error("Last month's cell was classified as current-month or future")
	}
	open, done := SplitDone(cell(11, 1).Entries)
	if len(open) != 1 || open[0].Manga != 1 || len(done) != 1 || done[0].Manga != 2 ||
		SummarizeUpdates(cell(11, 1).Entries) != (UpdatesSummary{Works: 2, Chapters: 3, Unfinished: 1}) {
		t.Errorf("Unexpected tray segments %v / %v, secondary text %+v", open, done, SummarizeUpdates(cell(11, 1).Entries))
	}
	if got := MonthOf(nil, now); got.Month != time.November || got.Chapters() != 0 {
		t.Errorf("Month with no updates: %s, %d chapters", got.Month, got.Chapters())
	}
}

func TestMonthTop(t *testing.T) {
	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.Local)
	at := func(m time.Month, d int) int64 { return time.Date(2026, m, d, 10, 0, 0, 0, time.Local).Unix() }
	ups := []Update{
		{2, "第 1 话", at(11, 4), true, 0}, {2, "第 2 话", at(11, 4), true, 0},
		{1, "第 1 话", at(11, 2), false, 0}, {1, "第 2 话", at(11, 3), false, 0},
		{3, "第 1 话", at(11, 5), false, 0},
		// A leading cell from the previous month is not counted.
		{4, "第 1 话", at(10, 27), false, 0}, {4, "第 2 话", at(10, 28), false, 0}, {4, "第 3 话", at(10, 29), false, 0},
	}
	got := MonthOf(ups, now).Top(2)
	if want := []MonthTop{{1, 2}, {2, 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("Most updated this month = %v, want %v", got, want)
	}
	if n := len(MonthOf(nil, now).Top(5)); n != 0 {
		t.Errorf("Listed %d works despite no updates", n)
	}
}
