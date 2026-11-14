package home

import (
	"strconv"
	"time"
)

// 这一周的「月」：本月的更新日历，6 行 × 7 天，从 1 号当天或之前最近的周一排起（设计稿 HomeDash monthCells）。
// 特别关心和其他更新并在一起数。

// MonthCells 是月历的格数，前后月的日子也占格。
const MonthCells = 42

// monthFirst 是月历第一格那天的年月日（日可以是 0 或负数，交给 time.Date 进位）。
func monthFirst(now time.Time) (int, time.Month, int) {
	y, m, _ := now.Date()
	back := (int(time.Date(y, m, 1, 12, 0, 0, 0, now.Location()).Weekday()) + 6) % 7
	return y, m, 1 - back
}

// MonthStart 是月历第一格本地零点的秒数，按抓取时间筛更新用。
func MonthStart(now time.Time) int64 {
	y, m, d := monthFirst(now)
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
}

// MonthDay 是月历的一格。
type MonthDay struct {
	Date    time.Time // 那天本地正午
	InMonth bool      // 是这个月的，不是前后月补的格子
	Today   bool
	Future  bool
	Entries []Entry // 当天更新的作品，最新的在前
}

// Month 是一个月的更新日历。
type Month struct {
	Month time.Month
	Days  [MonthCells]MonthDay
}

// MonthOf 按本地日历日把更新排进月历。时钟稍快导致的「未来」时间算今天（同 DayIndex）。
func MonthOf(ups []Update, now time.Time) Month {
	loc := now.Location()
	y, m, d := monthFirst(now)
	first, today := civil(time.Date(y, m, d, 12, 0, 0, 0, loc)), civil(now)
	out := Month{Month: now.Month()}
	for i := range out.Days {
		t := time.Date(y, m, d+i, 12, 0, 0, 0, loc)
		c := civil(t)
		out.Days[i] = MonthDay{Date: t, InMonth: t.Month() == now.Month(), Today: c == today, Future: c > today}
	}
	day := func(at int64) int {
		if at <= 0 {
			return -1
		}
		return int(min(civil(time.Unix(at, 0).In(loc)), today) - first)
	}
	for i, groups := range groupDays(ups, updateAt, updateManga, day, MonthCells) {
		out.Days[i].Entries = updateEntries(groups)
	}
	return out
}

// Chapters 是这一天的新章节话数。
func (d MonthDay) Chapters() int { return chapters(d.Entries) }

// Num 是格子左上角的日子：本月的写几号，前后月的写 M/D。
func (d MonthDay) Num() string {
	if d.InMonth {
		return strconv.Itoa(d.Date.Day())
	}
	return strconv.Itoa(int(d.Date.Month())) + "/" + strconv.Itoa(d.Date.Day())
}

// Name 是「M 月 D 日」。
func (d MonthDay) Name() string {
	return strconv.Itoa(int(d.Date.Month())) + " 月 " + strconv.Itoa(d.Date.Day()) + " 日"
}

// Label 是格子的读屏标签：「M 月 D 日（今天），K 部更新 N 话」「……，没有更新」「……，还没到」。
func (d MonthDay) Label() string {
	s := d.Name()
	if d.Today {
		s += "（今天）"
	}
	switch {
	case len(d.Entries) > 0:
		return s + "，" + strconv.Itoa(len(d.Entries)) + " 部更新 " + strconv.Itoa(d.Chapters()) + " 话"
	case d.Future:
		return s + "，还没到"
	}
	return s + "，没有更新"
}

// Chapters 是这个月的新章节话数，前后月补的格子不算。
func (m Month) Chapters() int {
	n := 0
	for _, d := range m.Days {
		if d.InMonth {
			n += d.Chapters()
		}
	}
	return n
}

// Summary 是月视图里「这一周」标题右边的副文：「M 月 · 新章节 N 话」。
func (m Month) Summary() string {
	s := strconv.Itoa(int(m.Month)) + " 月"
	if n := m.Chapters(); n > 0 {
		s += " · 新章节 " + strconv.Itoa(n) + " 话"
	}
	return s
}

// Since 是更新从哪天零点起取：只看周视图取这一周；看过月视图就连月历一起取，
// 月初几天这一周比月历第一格还早，取两者早的那个。
func Since(now time.Time, month bool) int64 {
	if !month {
		return WeekStart(now)
	}
	return min(WeekStart(now), MonthStart(now))
}
