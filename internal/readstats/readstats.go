// Package readstats prepares the statistics page from daily reading records supplied by the server:
// week, month, year, and all-time ranges and paging, plus summaries, bars, calendar cells, and streaks.
// Daily buckets use local midnight; the package does not touch the UI or send requests.
package readstats

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Range is the time range for the statistics.
type Range int

const (
	Week Range = iota
	Month
	Year
	All
)

// Day holds reading totals for one or more days. Chapters counts completions; a day with Duration 0 and Chapters above 0 is untimed.
type Day struct {
	Duration time.Duration
	Chapters int
	Pages    int
}

func (d Day) Any() bool { return d.Duration > 0 || d.Chapters > 0 || d.Pages > 0 }

// Untimed reports whether chapters were completed on this day but duration is zero, as with reading that predates session reporting.
func (d Day) Untimed() bool { return d.Duration == 0 && d.Chapters > 0 }

func (d *Day) add(x Day) {
	d.Duration += x.Duration
	d.Chapters += x.Chapters
	d.Pages += x.Pages
}

// Book holds all recorded reading totals by day.
type Book struct {
	loc   *time.Location
	days  map[int]Day
	first time.Time // Earliest recorded day, or the zero value if there are no records
}

// NewBook groups active records by their supplied calendar date, anchoring that date in loc. It sums records that fall on the same date.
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

// First returns the earliest recorded day, or the zero value if there are no records.
func (b *Book) First() time.Time { return b.first }

func (b *Book) Empty() bool { return len(b.days) == 0 }

// On returns reading totals for the calendar date carried by t.
func (b *Book) On(t time.Time) Day { return b.days[key(Midnight(t, b.loc))] }

// Midnight takes the year, month, and day of t as supplied and constructs midnight in loc, preserving the calendar date even if the server's fixed offset differs from local daylight saving time.
func Midnight(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func key(t time.Time) int {
	y, m, d := t.Date()
	return y*10000 + int(m)*100 + d
}

// Period is a statistics interval: Start is inclusive, End is exclusive, and both are local midnight.
type Period struct {
	Range      Range
	Start, End time.Time
}

// Current returns the period containing now. The all-time range starts on January 1 of the earliest recorded year, or of the current year if there are no earlier records.
func Current(r Range, now, first time.Time) Period {
	today := Midnight(now, now.Location())
	switch r {
	case Week:
		// Week starts on Monday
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

// Step moves one period back with -1 or forward with 1. It leaves the all-time period unchanged.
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

// HasPrev reports whether paging back is possible: the range is not all time and the earliest recorded day is before this period.
func (p Period) HasPrev(first time.Time) bool {
	return p.Range != All && !first.IsZero() && p.Start.After(first)
}

// HasNext reports whether the next period has started. The all-time range cannot page forward.
func (p Period) HasNext(now time.Time) bool {
	return p.Range != All && !p.End.After(now)
}

// Days returns the number of calendar days in this period.
func (p Period) Days() int { return daysBetween(p.Start, p.End) }

// Elapsed counts the calendar days through today, including today. It is zero before the period and equals Days after it.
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
	// Count calendar days, not elapsed 24-hour intervals, so daylight saving transitions do not change the count.
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	da := time.Date(ay, am, ad, 12, 0, 0, 0, time.UTC)
	db := time.Date(by, bm, bd, 12, 0, 0, 0, time.UTC)
	return int(db.Sub(da).Hours() / 24)
}

// Summary holds the reading totals for a period.
type Summary struct {
	Day
	ReadDays    int // Days with recorded reading activity
	UntimedDays int // Days with chapter completions but no recorded duration
	// Totals from days with a recorded duration, used to calculate average time per chapter or page.
	Timed Day
}

// Summarize adds whole-day totals beginning on the date carried by from. It includes dates whose midnight in the book's location is strictly before to.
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

// PerChapter divides the duration by the completed chapter count, using only days with a positive duration. It returns 0 if there are no such completions.
func (s Summary) PerChapter() time.Duration {
	if s.Timed.Chapters == 0 {
		return 0
	}
	return s.Timed.Duration / time.Duration(s.Timed.Chapters)
}

// PerPage divides the duration by the page count, using only days with a positive duration. It returns 0 if no pages were recorded on those days.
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

// Bucket represents one chart bar: a day for week and month ranges, a month for the year range, and a year for the all-time range.
type Bucket struct {
	Start, End time.Time
	Day
	ReadDays    int
	UntimedDays int
	Future      bool // The bucket starts after the current time
}

// Buckets returns the chart bars for this period.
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

// Streak counts consecutive days with recorded reading activity, starting today or, if today has no record, yesterday.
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

// Longest finds the longest run of reading days. It starts on the date carried by from and stops at the first midnight in the book's location at or after to.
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

// Level returns 0 for no activity, levels 1 to 4 at duration thresholds of 40, 70, and 100 minutes, or -1 for completed chapters or pages read without a positive duration.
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

// LevelOf shades cells aggregated by month or year. It uses four bands relative to the largest duration; untimed activity without a comparable positive duration has a separate level.
func LevelOf(v, top time.Duration, untimed bool) int {
	switch {
	case v > 0 && top > 0:
		return min(4, 1+int(4*float64(v-1)/float64(top)))
	case untimed:
		return -1
	}
	return 0
}

// NiceTop returns the smallest of 1, 2, or 5 times a power of 10 that is at least v. If v is 0 or smaller, it returns 1.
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

// NiceMinutes sets the duration chart maximum in minutes: 60 for a nonpositive input, the smallest suitable tick in 10, 20, 30, 60, 90, 120 up to two hours, and a whole-hour ceiling above that.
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
