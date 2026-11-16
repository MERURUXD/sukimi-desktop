package home

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 对齐网页版 week.ts、WeekSection.tsx；时间单位为秒，本地时区以 now 为准。

const WeekDays = 7

// 取当地正午转 UTC 天数，避免跨夏令时产生一天偏差。
func civil(t time.Time) int64 {
	y, m, d := t.Date()
	return time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Unix() / 86400
}

// 超出最近 7 天返回 -1；略超前于 now 的未来时间算今天（0）。
func DayIndex(at int64, now time.Time) int {
	if at <= 0 {
		return -1
	}
	d := civil(now) - civil(time.Unix(at, 0).In(now.Location()))
	switch {
	case d < 0:
		return 0
	case d < WeekDays:
		return int(d)
	}
	return -1
}

func WeekStart(now time.Time) int64 {
	y, m, d := now.Date()
	return time.Date(y, m, d-(WeekDays-1), 0, 0, 0, 0, now.Location()).Unix()
}

type Day struct {
	Name, Date string
}

var weekdayNames = [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func Days(now time.Time) [WeekDays]Day {
	var out [WeekDays]Day
	y, m, d := now.Date()
	for i := range out {
		t := time.Date(y, m, d-i, 12, 0, 0, 0, now.Location())
		name := weekdayNames[t.Weekday()]
		switch i {
		case 0:
			name = "今天"
		case 1:
			name = "昨天"
		}
		out[i] = Day{name, strconv.Itoa(int(t.Month())) + "/" + strconv.Itoa(t.Day())}
	}
	return out
}

type Group[T any] struct {
	Manga int
	Items []T // 按时间从新到旧
}

func ByDay[T any](records []T, at func(T) int64, manga func(T) int, now time.Time) [WeekDays][]Group[T] {
	var days [WeekDays][]Group[T]
	copy(days[:], groupDays(records, at, manga, func(t int64) int { return DayIndex(t, now) }, WeekDays))
	return days
}

func groupDays[T any](records []T, at func(T) int64, manga func(T) int, day func(int64) int, n int) [][]Group[T] {
	sorted := slices.Clone(records)
	slices.SortStableFunc(sorted, func(a, b T) int { return cmp.Compare(at(b), at(a)) })
	days := make([][]Group[T], n)
	for _, r := range sorted {
		d := day(at(r))
		if d < 0 || d >= n {
			continue
		}
		id := manga(r)
		if i := slices.IndexFunc(days[d], func(g Group[T]) bool { return g.Manga == id }); i >= 0 {
			days[d][i].Items = append(days[d][i].Items, r)
			continue
		}
		days[d] = append(days[d], Group[T]{id, []T{r}})
	}
	return days
}

// Partial 判断分页截断是否导致这一周更早几天的记录不完整（对齐网页版 updatesPartial）。
func Partial(at []int64, more bool, now time.Time) bool {
	if !more || len(at) == 0 {
		return false
	}
	return DayIndex(slices.Min(at), now) >= 0
}

// 调用方须已过滤入库时一并抓取的章节。
type Update struct {
	Manga   int
	Chapter string
	At      int64
	Read    bool
}

type WeekRead struct {
	Manga   int
	Chapter string
	At      int64
	Pct     int // -1 表示页数未知
}

// 页数未知返回 -1；与网页版 progressOf 返回 0 不同，避免画出空进度条。
func Progress(c Chapter) int {
	switch {
	case c.Read:
		return 100
	case c.Pages > 0:
		// 没标读完就不到 100：长的一话读到倒数第二页四舍五入也会成 100，界面会当成读完了
		return min(99, int((float64(c.LastPage+1)/float64(c.Pages))*100+0.5))
	}
	return -1
}

type LaneKind int

const (
	Updates LaneKind = iota
	Reads
)

type Entry struct {
	Manga    int
	Chapter  string // 当天最新一话
	Chapters int
	Unread   int
	Pct      int // -1 表示未知
}

func (e Entry) Done() bool { return e.Unread == 0 }

type Lane struct {
	ID, Name string
	Kind     LaneKind
	Days     [WeekDays][]Entry
}

const (
	LaneFavorite = "favorite"
	LaneUpdates  = "updates"
	LaneRecent   = "recent"
)

func updateLane(id, name string, ups []Update, now time.Time) Lane {
	l := Lane{ID: id, Name: name, Kind: Updates}
	for d, groups := range ByDay(ups, updateAt, updateManga, now) {
		l.Days[d] = updateEntries(groups)
		// 没读完的排在前面（对齐网页版 updateLane）
		slices.SortStableFunc(l.Days[d], func(a, b Entry) int {
			return cmp.Compare(boolInt(a.Done()), boolInt(b.Done()))
		})
	}
	return l
}

func updateAt(u Update) int64  { return u.At }
func updateManga(u Update) int { return u.Manga }

func updateEntries(groups []Group[Update]) []Entry {
	var out []Entry
	for _, g := range groups {
		e := Entry{Manga: g.Manga, Chapter: g.Items[0].Chapter, Chapters: len(g.Items)}
		for _, u := range g.Items {
			if !u.Read {
				e.Unread++
			}
		}
		out = append(out, e)
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func readLane(reads []WeekRead, now time.Time) Lane {
	l := Lane{ID: LaneRecent, Name: "最近阅读", Kind: Reads}
	for d, groups := range ByDay(reads, func(r WeekRead) int64 { return r.At }, func(r WeekRead) int { return r.Manga }, now) {
		for _, g := range groups {
			l.Days[d] = append(l.Days[d], Entry{Manga: g.Manga, Chapter: g.Items[0].Chapter, Pct: g.Items[0].Pct})
		}
	}
	return l
}

func Week(ups []Update, favorite func(manga int) bool, reads []WeekRead, now time.Time) []Lane {
	var fav, rest []Update
	for _, u := range ups {
		if favorite(u.Manga) {
			fav = append(fav, u)
		} else {
			rest = append(rest, u)
		}
	}
	all := []Lane{
		updateLane(LaneFavorite, "特别关心", fav, now),
		updateLane(LaneUpdates, "更新", rest, now),
		readLane(reads, now),
	}
	return slices.DeleteFunc(all, func(l Lane) bool { return l.Empty() })
}

func (l Lane) Empty() bool {
	for _, d := range l.Days {
		if len(d) > 0 {
			return false
		}
	}
	return true
}

func (l Lane) Chapters(day int) int { return chapters(l.Days[day]) }

func chapters(entries []Entry) int {
	n := 0
	for _, e := range entries {
		n += e.Chapters
	}
	return n
}

func (l Lane) Mangas() int {
	seen := map[int]bool{}
	for _, d := range l.Days {
		for _, e := range d {
			seen[e.Manga] = true
		}
	}
	return len(seen)
}

func (l Lane) weekChapters() int {
	n := 0
	for d := range l.Days {
		n += l.Chapters(d)
	}
	return n
}

func (l Lane) Total() string {
	if l.Kind == Reads {
		return strconv.Itoa(l.Mangas()) + " 部"
	}
	return strconv.Itoa(l.weekChapters()) + " 话"
}

func (l Lane) CellSub(day int) string {
	if l.Kind == Reads {
		return "读了 " + strconv.Itoa(len(l.Days[day])) + " 部"
	}
	return strconv.Itoa(l.Chapters(day)) + " 话新章节"
}

func (l Lane) Split(day int) (open, done []Entry) {
	if l.Kind == Reads {
		return l.Days[day], nil
	}
	return SplitDone(l.Days[day])
}

func SplitDone(entries []Entry) (open, done []Entry) {
	for _, e := range entries {
		if e.Done() {
			done = append(done, e)
		} else {
			open = append(open, e)
		}
	}
	return open, done
}

func (l Lane) TrayMeta(day int) string {
	if l.Kind == Reads {
		return l.CellSub(day)
	}
	return UpdatesMeta(l.Days[day])
}

func UpdatesMeta(entries []Entry) string {
	open, _ := SplitDone(entries)
	left := "都读完了"
	if len(open) > 0 {
		left = strconv.Itoa(len(open)) + " 部没读完"
	}
	return strconv.Itoa(len(entries)) + " 部 · " + strconv.Itoa(chapters(entries)) + " 话 · " + left
}

func Summary(lanes []Lane, partial bool) string {
	var parts []string
	chapters := 0
	for _, l := range lanes {
		if l.Kind == Updates {
			chapters += l.weekChapters()
		}
	}
	if chapters > 0 {
		parts = append(parts, "新章节 "+strconv.Itoa(chapters)+" 话")
	}
	for _, l := range lanes {
		if l.Kind == Reads {
			parts = append(parts, "读了 "+strconv.Itoa(l.Mangas())+" 部")
		}
	}
	if partial {
		parts = append(parts, "更早几天可能不全")
	}
	return strings.Join(parts, " · ")
}
