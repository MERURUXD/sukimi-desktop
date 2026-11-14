package home

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 这一周：今天和前 6 天（按本地日历日）按天分组，照网页版 week.ts、WeekSection.tsx。
// 时间都是秒，本地时区跟着 now 走。

// WeekDays 是这一周有几天，今天在第 0 天。
const WeekDays = 7

// civil 是 t 那天在日历上的序号：取当天正午的 UTC 日数，跨夏令时也不差一天。
func civil(t time.Time) int64 {
	y, m, d := t.Date()
	return time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Unix() / 86400
}

// DayIndex 是 at 在第几天前（今天为 0），超出这一周为 -1。时钟稍快导致的「未来」时间算今天。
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

// WeekStart 是这一周最早那天本地零点的秒数，按抓取时间筛更新用。
func WeekStart(now time.Time) int64 {
	y, m, d := now.Date()
	return time.Date(y, m, d-(WeekDays-1), 0, 0, 0, 0, now.Location()).Unix()
}

// Day 是这一周的一天：今天、昨天、周X，和 M/D。
type Day struct {
	Name, Date string
}

var weekdayNames = [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// Days 是这一周每一天，今天在前。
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

// Group 是一天里一部作品的记录，最新的在前。
type Group[T any] struct {
	Manga int
	Items []T
}

// ByDay 按天、再按作品分组：每天里一部只占一项，项按最新那条的时间排，最新的在前；超出这一周的丢掉。
func ByDay[T any](records []T, at func(T) int64, manga func(T) int, now time.Time) [WeekDays][]Group[T] {
	var days [WeekDays][]Group[T]
	copy(days[:], groupDays(records, at, manga, func(t int64) int { return DayIndex(t, now) }, WeekDays))
	return days
}

// groupDays 是 ByDay 的底子：day 把时间换成第几格（-1 丢掉），共 n 格。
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

// Partial：列表是按时间倒序取的前若干条，还有更多、且取到的最旧一条仍在这一周里时，
// 这一周更早几天并不完整，不能当成那几天没有记录（网页版 updatesPartial）。
func Partial(at []int64, more bool, now time.Time) bool {
	if !more || len(at) == 0 {
		return false
	}
	return DayIndex(slices.Min(at), now) >= 0
}

// Update 是这一周抓到的一话（已去掉加入书库时一并抓到的）。
type Update struct {
	Manga   int
	Chapter string
	At      int64 // 抓取时间
	Read    bool
}

// WeekRead 是这一周读过的一话。Pct 见 Progress，-1 是页数还不知道。
type WeekRead struct {
	Manga   int
	Chapter string
	At      int64 // 阅读时间
	Pct     int
}

// Progress 是一话读到百分之几：读完是 100。页数还不知道时是 -1，不画进度条
// （同继续阅读；网页版 progressOf 这时给 0，画一条空的看不出意思）。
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

// LaneKind 分更新的行和阅读的行：总数、格子副文、托盘分段都按它分。
type LaneKind int

const (
	Updates LaneKind = iota
	Reads
)

// Entry 是一格里的一部。更新的行记当天几话、几话没读；阅读的行记读到的那话和进度。
type Entry struct {
	Manga    int
	Chapter  string // 当天最新的那话
	Chapters int    // 更新：当天几话
	Unread   int    // 更新：其中几话没读
	Pct      int    // 阅读：读到百分之几，-1 是不知道
}

// Done：更新的这几话都读了。
func (e Entry) Done() bool { return e.Unread == 0 }

// Lane 是这一周的一行：特别关心、更新或最近阅读，每天一格。
type Lane struct {
	ID, Name string
	Kind     LaneKind
	Days     [WeekDays][]Entry
}

// 三行的 id，界面按它找去哪儿。
const (
	LaneFavorite = "favorite"
	LaneUpdates  = "updates"
	LaneRecent   = "recent"
)

func updateLane(id, name string, ups []Update, now time.Time) Lane {
	l := Lane{ID: id, Name: name, Kind: Updates}
	for d, groups := range ByDay(ups, updateAt, updateManga, now) {
		l.Days[d] = updateEntries(groups)
		// 没读完的排在前面，同一类里仍按时间（网页版 updateLane）
		slices.SortStableFunc(l.Days[d], func(a, b Entry) int {
			return cmp.Compare(boolInt(a.Done()), boolInt(b.Done()))
		})
	}
	return l
}

func updateAt(u Update) int64  { return u.At }
func updateManga(u Update) int { return u.Manga }

// updateEntries 把一天里按作品分好的更新换成格子里的项：当天几话、几话没读、最新那话。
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

// Week 排出这一周的三行：特别关心的更新、其余更新、读过的；整周都没有的行不要。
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

// Empty：整周一格都没有。
func (l Lane) Empty() bool {
	for _, d := range l.Days {
		if len(d) > 0 {
			return false
		}
	}
	return true
}

// Chapters 是第 day 天的新章节话数；阅读的行是 0。
func (l Lane) Chapters(day int) int { return chapters(l.Days[day]) }

func chapters(entries []Entry) int {
	n := 0
	for _, e := range entries {
		n += e.Chapters
	}
	return n
}

// Mangas 是这一周出现过几部。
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

// Total 是行名下面的小字：更新的行「N 话」，阅读的行「N 部」。
func (l Lane) Total() string {
	if l.Kind == Reads {
		return strconv.Itoa(l.Mangas()) + " 部"
	}
	return strconv.Itoa(l.weekChapters()) + " 话"
}

// CellSub 是一格书名下面的小字：「N 话新章节」或「读了 N 部」。
func (l Lane) CellSub(day int) string {
	if l.Kind == Reads {
		return "读了 " + strconv.Itoa(len(l.Days[day])) + " 部"
	}
	return strconv.Itoa(l.Chapters(day)) + " 话新章节"
}

// Split 把一格分成没读完的和读完了的（更新的行；阅读的行都算没读完）。
func (l Lane) Split(day int) (open, done []Entry) {
	if l.Kind == Reads {
		return l.Days[day], nil
	}
	return SplitDone(l.Days[day])
}

// SplitDone 把一天的更新分成没读完的和读完了的，各自保持原来的先后。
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

// TrayMeta 是托盘标题下面的小字：「N 部 · M 话 · K 部没读完 / 都读完了」或「读了 N 部」。
func (l Lane) TrayMeta(day int) string {
	if l.Kind == Reads {
		return l.CellSub(day)
	}
	return UpdatesMeta(l.Days[day])
}

// UpdatesMeta 是一天更新的托盘副文：「N 部 · M 话 · K 部没读完 / 都读完了」。
func UpdatesMeta(entries []Entry) string {
	open, _ := SplitDone(entries)
	left := "都读完了"
	if len(open) > 0 {
		left = strconv.Itoa(len(open)) + " 部没读完"
	}
	return strconv.Itoa(len(entries)) + " 部 · " + strconv.Itoa(chapters(entries)) + " 话 · " + left
}

// Summary 是「这一周」标题右边的副文：新章节几话、读了几部；更早几天不全时注明。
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
