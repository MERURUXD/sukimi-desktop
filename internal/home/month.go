package home

import (
	"cmp"
	"slices"
	"time"
)

// 月历从本月 1 号当天或之前最近的周一起算，特别关心与普通更新合并计数。
const MonthCells = 42

func monthFirst(now time.Time) (int, time.Month, int) {
	y, m, _ := now.Date()
	back := (int(time.Date(y, m, 1, 12, 0, 0, 0, now.Location()).Weekday()) + 6) % 7
	return y, m, 1 - back
}

func MonthStart(now time.Time) int64 {
	y, m, d := monthFirst(now)
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
}

type MonthDay struct {
	Date    time.Time // 本地正午
	InMonth bool
	Today   bool
	Future  bool
	Entries []Entry // 最新在前
}

type Month struct {
	Month time.Month
	Days  [MonthCells]MonthDay
}

// 略超前于 now 的未来时间戳归入今天。
func MonthOf(ups []Update, now time.Time) Month {
	return MonthByWork(ups, now, func(id int) int { return id })
}

func MonthByWork(ups []Update, now time.Time, representative func(int) int) Month {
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
	for i, groups := range groupDays(ups, updateAt, func(u Update) int { return representative(u.Manga) }, day, MonthCells) {
		out.Days[i].Entries = updateEntries(groups)
	}
	return out
}

func (d MonthDay) Chapters() int { return chapters(d.Entries) }

func (m Month) Chapters() int {
	n := 0
	for _, d := range m.Days {
		if d.InMonth {
			n += d.Chapters()
		}
	}
	return n
}

type MonthTop struct{ Manga, Chapters int }

// Top 是这个月新章节最多的前 n 部（只算本月的日子），话数相同按作品 id 排，免得每次重排换位。
func (m Month) Top(n int) []MonthTop {
	per := map[int]MonthTop{}
	for _, d := range m.Days {
		if !d.InMonth {
			continue
		}
		for _, e := range d.Entries {
			id := e.identity()
			item := per[id]
			item.Manga = e.Manga
			item.Chapters += e.Chapters
			per[id] = item
		}
	}
	out := make([]MonthTop, 0, len(per))
	for _, item := range per {
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b MonthTop) int {
		return cmp.Or(cmp.Compare(b.Chapters, a.Chapters), cmp.Compare(a.Manga, b.Manga))
	})
	return out[:min(n, len(out))]
}

// 月初时周视图可能早于月历第一格，month 为真时取两者较早的起点。
func Since(now time.Time, month bool) int64 {
	if !month {
		return WeekStart(now)
	}
	return min(WeekStart(now), MonthStart(now))
}
