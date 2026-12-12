package home

import (
	"cmp"
	"math"
	"slices"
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
	Date time.Time
}

func Days(now time.Time) [WeekDays]Day {
	var out [WeekDays]Day
	y, m, d := now.Date()
	for i := range out {
		out[i] = Day{Date: time.Date(y, m, d-i, 12, 0, 0, 0, now.Location())}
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
	Manga     int
	Chapter   string
	At        int64
	Read      bool
	ChapterID int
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
	work     int
	Chapter  string // 当天最新一话
	Chapters int
	Unread   int
	Pct      int // -1 表示未知
	Favorite bool
}

func (e Entry) Done() bool { return e.Unread == 0 }

func (e Entry) identity() int {
	if e.work != 0 {
		return e.work
	}
	return e.Manga
}

type Lane struct {
	ID   string
	Kind LaneKind
	Days [WeekDays][]Entry
}

const (
	LaneFavorite = "favorite"
	LaneUpdates  = "updates"
	LaneRecent   = "recent"
)

func updateLane(id string, ups []Update, now time.Time, representative func(int) int) Lane {
	l := Lane{ID: id, Kind: Updates}
	fav := id == LaneFavorite
	for d, groups := range ByDay(ups, updateAt, func(u Update) int { return representative(u.Manga) }, now) {
		entries := updateEntries(groups)
		if fav {
			for i := range entries {
				entries[i].Favorite = true
			}
		}
		// 没读完的排在前面（对齐网页版 updateLane）
		slices.SortStableFunc(entries, func(a, b Entry) int {
			return cmp.Compare(boolInt(a.Done()), boolInt(b.Done()))
		})
		l.Days[d] = entries
	}
	return l
}

func updateAt(u Update) int64 { return u.At }

func updateEntries(groups []Group[Update]) []Entry {
	var out []Entry
	for _, g := range groups {
		e := Entry{Manga: g.Items[0].Manga, Chapter: g.Items[0].Chapter, Chapters: len(g.Items)}
		e.work = groupKey(g.Manga, e.Manga)
		for _, u := range g.Items {
			if !u.Read {
				e.Unread++
			}
		}
		out = append(out, e)
	}
	return out
}

func groupKey(key, mangaID int) int {
	if key == mangaID {
		return 0
	}
	return key
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func readLane(reads []WeekRead, favorite func(manga int) bool, now time.Time, representative func(int) int) Lane {
	l := Lane{ID: LaneRecent, Kind: Reads}
	for d, groups := range ByDay(reads, func(r WeekRead) int64 { return r.At }, func(r WeekRead) int { return representative(r.Manga) }, now) {
		entries := make([]Entry, 0, len(groups))
		for _, g := range groups {
			fav := favorite != nil && favorite(g.Manga)
			entries = append(entries, Entry{Manga: g.Items[0].Manga, work: groupKey(g.Manga, g.Items[0].Manga), Chapter: g.Items[0].Chapter, Pct: g.Items[0].Pct, Favorite: fav})
		}
		// 进行中（未读完）排在已读完前面，同状态内特别关心在前
		slices.SortStableFunc(entries, func(a, b Entry) int {
			return cmp.Compare(readRank(a), readRank(b))
		})
		l.Days[d] = entries
	}
	return l
}

func readRank(e Entry) int {
	return boolInt(e.Pct >= 100)*2 + boolInt(!e.Favorite)
}

func Week(ups []Update, favorite func(manga int) bool, reads []WeekRead, now time.Time) []Lane {
	return WeekByWork(ups, favorite, reads, now, func(id int) int { return id })
}

func WeekByWork(ups []Update, favorite func(manga int) bool, reads []WeekRead, now time.Time, representative func(int) int) []Lane {
	var fav, rest []Update
	for _, u := range ups {
		if favorite(u.Manga) {
			fav = append(fav, u)
		} else {
			rest = append(rest, u)
		}
	}
	all := []Lane{
		updateLane(LaneFavorite, fav, now, representative),
		updateLane(LaneUpdates, rest, now, representative),
		readLane(reads, favorite, now, representative),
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
			seen[e.identity()] = true
		}
	}
	return len(seen)
}

func (l Lane) ChaptersTotal() int {
	n := 0
	for d := range l.Days {
		n += l.Chapters(d)
	}
	return n
}

func (l Lane) CellCount(day int) int {
	if l.Kind == Reads {
		return len(l.Days[day])
	}
	return l.Chapters(day)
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

type UpdatesSummary struct {
	Works      int
	Chapters   int
	Unfinished int
}

func SummarizeUpdates(entries []Entry) UpdatesSummary {
	open, _ := SplitDone(entries)
	return UpdatesSummary{Works: len(entries), Chapters: chapters(entries), Unfinished: len(open)}
}

type WeekSummary struct {
	Chapters int
	Reads    int
	Partial  bool
}

func SummarizeWeek(lanes []Lane, partial bool) WeekSummary {
	var summary WeekSummary
	for _, l := range lanes {
		if l.Kind == Updates {
			summary.Chapters += l.ChaptersTotal()
		}
	}
	for _, l := range lanes {
		if l.Kind == Reads {
			summary.Reads += l.Mangas()
		}
	}
	summary.Partial = partial
	return summary
}

type WeekCat uint8

const (
	WeekCatNone WeekCat = iota
	WeekCatFavorite
	WeekCatUpdates
	WeekCatRecent
)

func (c WeekCat) LaneID() string {
	switch c {
	case WeekCatFavorite:
		return LaneFavorite
	case WeekCatUpdates:
		return LaneUpdates
	case WeekCatRecent:
		return LaneRecent
	}
	return ""
}

type WeekEntry struct {
	Entry
	Kind string
}

func (e WeekEntry) Finished() bool {
	if e.Kind == LaneRecent {
		return e.Pct >= 100
	}
	return e.Done()
}

func weekEntryRank(e WeekEntry) int {
	return boolInt(e.Finished())*4 + boolInt(!e.Favorite)*2 + boolInt(e.Kind == LaneRecent)
}

type WeekDayCounts struct {
	Favorite, Updates, Recent int
	FavChapters, UpdChapters  int
	FavUnread, UpdUnread      int
	Total                     int
}

func (c WeekDayCounts) For(lane string) int {
	switch lane {
	case LaneFavorite:
		return c.Favorite
	case LaneUpdates:
		return c.Updates
	case LaneRecent:
		return c.Recent
	default:
		return c.Total
	}
}

func WeekDayStats(lanes []Lane) [WeekDays]WeekDayCounts {
	var out [WeekDays]WeekDayCounts
	for _, l := range lanes {
		for d := range WeekDays {
			entries := l.Days[d]
			switch l.ID {
			case LaneFavorite:
				s := SummarizeUpdates(entries)
				out[d].Favorite = s.Works
				out[d].FavChapters = s.Chapters
				out[d].FavUnread = s.Unfinished
			case LaneUpdates:
				s := SummarizeUpdates(entries)
				out[d].Updates = s.Works
				out[d].UpdChapters = s.Chapters
				out[d].UpdUnread = s.Unfinished
			case LaneRecent:
				out[d].Recent = len(entries)
			}
		}
	}
	for d := range out {
		out[d].Total = out[d].Favorite + out[d].Updates + out[d].Recent
	}
	return out
}

func WeekDayEntries(lanes []Lane, day int, filter string) []WeekEntry {
	if day < 0 || day >= WeekDays {
		return nil
	}
	var out []WeekEntry
	for _, id := range []string{LaneFavorite, LaneUpdates, LaneRecent} {
		if filter != "" && filter != id {
			continue
		}
		for _, l := range lanes {
			if l.ID != id {
				continue
			}
			for _, e := range l.Days[day] {
				if id == LaneFavorite {
					e.Favorite = true
				}
				out = append(out, WeekEntry{Entry: e, Kind: id})
			}
		}
	}
	if filter == "" {
		// 未读/进行中优先于已读完；同状态内特别关心在前，其次更新优先于阅读
		slices.SortStableFunc(out, func(a, b WeekEntry) int {
			return cmp.Compare(weekEntryRank(a), weekEntryRank(b))
		})
	}
	return out
}

// WeekSlots 将 7 天各分类的作品数映射为自底向上的分立灯格（阅读 -> 更新 -> 特别关心）。
// 峰值不超过 maxSlots 时严格 1 部 1 格；超出时整周按 step = ceil(max/maxSlots) 等比合格，非零类保底 1 格。
func WeekSlots(counts [WeekDays]WeekDayCounts, maxSlots int) (step int, slots [WeekDays][]WeekCat) {
	if maxSlots <= 0 {
		return 1, slots
	}
	maxTotal := 0
	for _, c := range counts {
		maxTotal = max(maxTotal, c.Total)
	}
	step = 1
	if maxTotal > maxSlots {
		step = (maxTotal + maxSlots - 1) / maxSlots
	}
	order := [3]WeekCat{WeekCatRecent, WeekCatUpdates, WeekCatFavorite}
	for d, c := range counts {
		daySlots := make([]WeekCat, maxSlots)
		if c.Total == 0 {
			slots[d] = daySlots
			continue
		}
		var nonZero []WeekCat
		for _, k := range order {
			if c.For(k.LaneID()) > 0 {
				nonZero = append(nonZero, k)
			}
		}
		target := min(maxSlots, max(len(nonZero), int(math.Round(float64(c.Total)/float64(step)))))
		alloc := map[WeekCat]int{}
		for _, k := range nonZero {
			alloc[k] = 1
		}
		if extra := target - len(nonZero); extra > 0 {
			ideal := map[WeekCat]float64{}
			sumIdeal := 0.0
			for _, k := range nonZero {
				v := max(0.0, float64(c.For(k.LaneID()))/float64(step)-1.0)
				ideal[k] = v
				sumIdeal += v
			}
			if sumIdeal > 0 {
				type remItem struct {
					cat   WeekCat
					rem   float64
					count int
				}
				var rems []remItem
				added := 0
				for _, k := range nonZero {
					exact := float64(extra) * (ideal[k] / sumIdeal)
					whole := int(math.Floor(exact))
					alloc[k] += whole
					added += whole
					rems = append(rems, remItem{k, exact - float64(whole), c.For(k.LaneID())})
				}
				slices.SortFunc(rems, func(a, b remItem) int {
					if r := cmp.Compare(b.rem, a.rem); r != 0 {
						return r
					}
					if n := cmp.Compare(b.count, a.count); n != 0 {
						return n
					}
					return cmp.Compare(a.cat, b.cat)
				})
				for i := range extra - added {
					alloc[rems[i%len(rems)].cat]++
				}
			}
		}
		cursor := 0
		for _, k := range order {
			for range alloc[k] {
				if cursor >= maxSlots {
					break
				}
				daySlots[cursor] = k
				cursor++
			}
		}
		slots[d] = daySlots
	}
	return step, slots
}
