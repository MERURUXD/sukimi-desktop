// Package readstats 把服务端按天给的阅读记录整理成统计页要的样子：
// 周、月、年和全部时间的区间与翻页，各区间的汇总、柱子、日历格和连续天数。
// 日期一律是本地零点；不碰界面，也不发请求。
package readstats

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Range 是统计的时间范围。
type Range int

const (
	Week Range = iota
	Month
	Year
	All
)

// Day 是一天（或几天合起来）的阅读。Chapters 是读完的话，Duration 为 0 而 Chapters 不为 0 的日子没有时长记录。
type Day struct {
	Duration time.Duration
	Chapters int
	Pages    int
}

func (d Day) Any() bool { return d.Duration > 0 || d.Chapters > 0 || d.Pages > 0 }

// Untimed 说这一天有读过却没有时长记录（只记了读完，比如会话上报以前的阅读）。
func (d Day) Untimed() bool { return d.Duration == 0 && d.Chapters > 0 }

func (d *Day) add(x Day) {
	d.Duration += x.Duration
	d.Chapters += x.Chapters
	d.Pages += x.Pages
}

// Book 是全部的按天记录。
type Book struct {
	loc   *time.Location
	days  map[int]Day
	first time.Time // 最早有记录的一天，没有记录时为零值
}

// NewBook 按 loc 的日期归天，同一天的多条相加。
func NewBook(days []backend.StatsDay, loc *time.Location) *Book {
	b := &Book{loc: loc, days: make(map[int]Day, len(days))}
	for _, d := range days {
		x := Day{Duration: d.Duration, Chapters: d.Chapters, Pages: d.Pages}
		if !x.Any() {
			continue
		}
		at := Midnight(d.Date, loc)
		k := key(at)
		cur := b.days[k]
		cur.add(x)
		b.days[k] = cur
		if b.first.IsZero() || at.Before(b.first) {
			b.first = at
		}
	}
	return b
}

// First 是最早有记录的一天，没有记录时为零值。
func (b *Book) First() time.Time { return b.first }

func (b *Book) Empty() bool { return len(b.days) == 0 }

// On 是 t 所在那天的阅读。
func (b *Book) On(t time.Time) Day { return b.days[key(Midnight(t, b.loc))] }

// Midnight 是 t 在 loc 里那一天的零点。按年月日取，服务端给的固定时差和本地时区的夏令时不一致时也落在同一天。
func Midnight(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func key(t time.Time) int {
	y, m, d := t.Date()
	return y*10000 + int(m)*100 + d
}

// Period 是一段统计区间：Start 含、End 不含，都是本地零点。
type Period struct {
	Range      Range
	Start, End time.Time
}

// Current 是含 now 的那一段。全部时间从最早有记录的那年算起，没有记录时从今年算起。
func Current(r Range, now, first time.Time) Period {
	today := Midnight(now, now.Location())
	switch r {
	case Week:
		// 周一开头
		start := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
		return Period{Week, start, start.AddDate(0, 0, 7)}
	case Month:
		start := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, today.Location())
		return Period{Month, start, start.AddDate(0, 1, 0)}
	case Year:
		start := time.Date(today.Year(), 1, 1, 0, 0, 0, 0, today.Location())
		return Period{Year, start, start.AddDate(1, 0, 0)}
	}
	y := today.Year()
	if !first.IsZero() && first.Year() < y {
		y = first.Year()
	}
	return Period{All, time.Date(y, 1, 1, 0, 0, 0, 0, today.Location()), time.Date(today.Year()+1, 1, 1, 0, 0, 0, 0, today.Location())}
}

// Step 是往前（-1）或往后（1）翻一段。全部时间只有一段，原样返回。
func (p Period) Step(dir int) Period {
	switch p.Range {
	case Week:
		p.Start = p.Start.AddDate(0, 0, 7*dir)
		p.End = p.Start.AddDate(0, 0, 7)
	case Month:
		p.Start = p.Start.AddDate(0, dir, 0)
		p.End = p.Start.AddDate(0, 1, 0)
	case Year:
		p.Start = p.Start.AddDate(dir, 0, 0)
		p.End = p.Start.AddDate(1, 0, 0)
	}
	return p
}

func (p Period) Contains(t time.Time) bool { return !t.Before(p.Start) && t.Before(p.End) }

// HasPrev 说前一段还有没有记录：没有记录或已到最早那段时不能再往前。
func (p Period) HasPrev(first time.Time) bool {
	return p.Range != All && !first.IsZero() && p.Start.After(first)
}

// HasNext 说后一段是否已经开始。
func (p Period) HasNext(now time.Time) bool {
	return p.Range != All && !p.End.After(now)
}

// Days 是这段的天数。
func (p Period) Days() int { return daysBetween(p.Start, p.End) }

// Elapsed 是这段到今天为止（含今天）过了几天；整段都过去了就是 Days。
func (p Period) Elapsed(now time.Time) int {
	if !p.Contains(now) {
		if now.Before(p.Start) {
			return 0
		}
		return p.Days()
	}
	return daysBetween(p.Start, Midnight(now, p.Start.Location())) + 1
}

func daysBetween(a, b time.Time) int {
	// 按日历日数，夏令时那天少一小时也不会少算一天
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	da := time.Date(ay, am, ad, 12, 0, 0, 0, time.UTC)
	db := time.Date(by, bm, bd, 12, 0, 0, 0, time.UTC)
	return int(db.Sub(da).Hours() / 24)
}

// Summary 汇总一段里的阅读。
type Summary struct {
	Day
	ReadDays    int // 有阅读的天数
	UntimedDays int // 有阅读但没有时长记录的天数
	// 有时长记录的日子里读完的话和读过的页，算平均速度用
	Timed Day
}

// Summarize 汇总 [from, to) 里的阅读。
func (b *Book) Summarize(from, to time.Time) Summary {
	var s Summary
	for t := Midnight(from, b.loc); t.Before(to); t = t.AddDate(0, 0, 1) {
		d, ok := b.days[key(t)]
		if !ok {
			continue
		}
		s.add(d)
		s.ReadDays++
		if d.Untimed() {
			s.UntimedDays++
		}
		if d.Duration > 0 {
			s.Timed.add(d)
		}
	}
	return s
}

// PerChapter 是有时长记录的日子里平均读一话的时间，没有可算的时为 0。
func (s Summary) PerChapter() time.Duration {
	if s.Timed.Chapters == 0 {
		return 0
	}
	return s.Timed.Duration / time.Duration(s.Timed.Chapters)
}

// PerPage 是有时长记录的日子里平均读一页的时间，没有可算的时为 0。
func (s Summary) PerPage() time.Duration {
	if s.Timed.Pages == 0 {
		return 0
	}
	return s.Timed.Duration / time.Duration(s.Timed.Pages)
}

// Compare 是拿来比较的前一段：这段还没过完时只取前一段的同样天数（「比上月同期」），过完了取整段。
// 全部时间没有可比的，ok 为假。
func (p Period) Compare(now time.Time) (from, to time.Time, ok bool) {
	if p.Range == All {
		return time.Time{}, time.Time{}, false
	}
	prev := p.Step(-1)
	if !p.Contains(now) {
		return prev.Start, prev.End, true
	}
	today := Midnight(now, now.Location())
	switch p.Range {
	case Week:
		to = prev.Start.AddDate(0, 0, p.Elapsed(now))
	case Month:
		to = prev.Start.AddDate(0, 0, today.Day())
	default:
		to = prev.Start.AddDate(0, 0, today.YearDay())
	}
	if to.After(prev.End) {
		to = prev.End
	}
	return prev.Start, to, true
}

// Bucket 是一根柱子：周、月里是一天，年里是一个月，全部时间里是一年。
type Bucket struct {
	Start, End time.Time
	Day
	ReadDays    int
	UntimedDays int
	Future      bool // 还没到
}

// Buckets 是这段的柱子。
func (b *Book) Buckets(p Period, now time.Time) []Bucket {
	var out []Bucket
	step := func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }
	switch p.Range {
	case Year:
		step = func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }
	case All:
		step = func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }
	}
	for t := p.Start; t.Before(p.End); t = step(t) {
		end := step(t)
		s := b.Summarize(t, end)
		out = append(out, Bucket{Start: t, End: end, Day: s.Day, ReadDays: s.ReadDays, UntimedDays: s.UntimedDays, Future: t.After(now)})
	}
	return out
}

// Streak 是到今天为止连续有阅读的天数：今天还没读时从昨天往前数。
func (b *Book) Streak(now time.Time) int {
	t := Midnight(now, b.loc)
	if _, ok := b.days[key(t)]; !ok {
		t = t.AddDate(0, 0, -1)
	}
	n := 0
	for ; ; t = t.AddDate(0, 0, -1) {
		if _, ok := b.days[key(t)]; !ok {
			return n
		}
		n++
	}
}

// Longest 是 [from, to) 里最长连续有阅读的天数。
func (b *Book) Longest(from, to time.Time) int {
	best, run := 0, 0
	for t := Midnight(from, b.loc); t.Before(to); t = t.AddDate(0, 0, 1) {
		if _, ok := b.days[key(t)]; ok {
			run++
			best = max(best, run)
		} else {
			run = 0
		}
	}
	return best
}

// Level 是日历格的深浅：0 没读，1–4 按时长加深（40、70、100 分钟为界），-1 是有读完却没有时长记录。
func Level(d Day) int {
	switch {
	case d.Duration > 0:
		switch m := d.Duration.Minutes(); {
		case m < 40:
			return 1
		case m < 70:
			return 2
		case m < 100:
			return 3
		}
		return 4
	case d.Chapters > 0 || d.Pages > 0:
		return -1
	}
	return 0
}

// LevelOf 是按月或按年的格子深浅：没有可比的天数尺度，按这一格占最多那格的比例分四档。
func LevelOf(v, top time.Duration, untimed bool) int {
	switch {
	case v > 0 && top > 0:
		return min(4, 1+int(4*float64(v-1)/float64(top)))
	case untimed:
		return -1
	}
	return 0
}

// NiceTop 是柱状图顶线的刻度：不小于 v 的 1、2、5 乘 10 的幂；v 不大于 0 时为 1。
func NiceTop(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := 1.0
	for p*10 <= v {
		p *= 10
	}
	for p > v {
		p /= 10
	}
	for _, k := range []float64{1, 2, 5, 10} {
		if k*p >= v {
			return k * p
		}
	}
	return 10 * p
}

// NiceMinutes 是时长柱的顶线（分钟）：两小时以内取 10、20、30、60、90、120 中够大的，再往上进到整小时。
func NiceMinutes(v float64) float64 {
	if v <= 0 {
		return 60
	}
	for _, m := range []float64{10, 20, 30, 60, 90, 120} {
		if v <= m {
			return m
		}
	}
	return math.Ceil(v/60) * 60
}
