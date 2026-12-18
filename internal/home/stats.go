package home

import (
	"cmp"
	"slices"
	"time"
)

// This summary uses last-read timestamps, not reading durations, and counts completed chapters for the heatmap and totals.
// The stats week is Monday through today, matching the last heatmap column; the Home Week card instead rolls over seven days.
// Aggregate the full year regardless of card width. The UI clips earlier heatmap weeks from the left.

const HeatWeeks = 53

const HeatDays = HeatWeeks * 7

// TopDays is the most-read lookback, inclusive of today.
const TopDays = 30

type StatRead struct {
	Manga int
	At    int64 // Last-read time in Unix seconds.
	Read  bool
}

type WorkCount struct {
	Manga int
	N     int
	// Sources with completed chapters during this period, most recent first.
	Sources []int
	last    int64
	src     map[int]int64
}

func (w *WorkCount) add(r StatRead, src int) {
	w.N++
	w.last = max(w.last, r.At)
	w.src[src] = max(w.src[src], r.At)
}

func newWorkCount(r StatRead, src int) *WorkCount {
	return &WorkCount{Manga: r.Manga, N: 1, last: r.At, src: map[int]int64{src: r.At}}
}

// recentFirst orders source IDs by descending last-read time, then ascending ID.
func recentFirst(src map[int]int64) []int {
	out := make([]int, 0, len(src))
	for id := range src {
		out = append(out, id)
	}
	slices.SortFunc(out, func(a, b int) int { return cmp.Or(cmp.Compare(src[b], src[a]), cmp.Compare(a, b)) })
	return out
}

func heatFirst(now time.Time) (int, time.Month, int) {
	y, m, d := now.Date()
	return y, m, d - mondayOffset(now) - (HeatWeeks-1)*7
}

func mondayOffset(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// StatsSince returns local midnight at the earlier of the heatmap's first cell and January 1, so year totals do not miss days outside the grid.
func StatsSince(now time.Time) int64 {
	y, m, d := heatFirst(now)
	first := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	jan1 := time.Date(now.Year(), time.January, 1, 0, 0, 0, 0, now.Location())
	return min(first.Unix(), jan1.Unix())
}

type Stats struct {
	First time.Time // Local noon on the date of the first heatmap cell.
	Today int       // Today's heatmap cell index.
	// Column-major cells: Monday through Sunday in week w are w*7+d, with d=0 on Monday. Future cells are -1.
	Heat [HeatDays]int
	// Works with completed chapters that day, sorted by chapter count, then by most recent read.
	Works     [HeatDays][]WorkCount
	WeekDone  int
	WeekWorks []int // Works read this calendar week, including unfinished chapters, most recent first.
	// Sources read for each work this calendar week, most recent first.
	WeekSources map[int][]int
	Streak      int // The current streak ends today, or yesterday if nothing was completed today, and cannot extend before the heatmap.
	// Longest streak within the heatmap, breaking ties in favor of the later run (as in the web bestRun).
	Longest    int
	LongestEnd int
	Month      time.Month
	MonthDone  int
	PrevSame   int // Completions from the start of last month through the same day of that month, or its end if shorter.
	YearDone   int
	YearMonths [12]int
	Top        []WorkCount // Works with the most completed chapters in the last TopDays days.
	TopWorks   int
	Any        bool
}

// Future read dates are clamped to today for day-based aggregation.
func Summarize(reads []StatRead, now time.Time) Stats { return SummarizeSources(reads, nil, now) }

// SummarizeSources is like Summarize: Manga is the representative member's manga ID, and sources[i] is the manga ID actually read for reads[i].
// Sources and WeekSources retain the members read in each period. With nil sources, use the Manga field for both roles.
func SummarizeSources(reads []StatRead, sources []int, now time.Time) Stats {
	loc := now.Location()
	y, m, d := heatFirst(now)
	s := Stats{First: time.Date(y, m, d, 12, 0, 0, 0, loc)}
	first, today := civil(s.First), civil(now)
	ny, nm, nd := now.Date()
	yearFirst := civil(time.Date(ny, time.January, 1, 12, 0, 0, 0, loc))
	monthFirst := civil(time.Date(ny, nm, 1, 12, 0, 0, 0, loc))
	prevFirst := civil(time.Date(ny, nm-1, 1, 12, 0, 0, 0, loc))
	prevLast := min(prevFirst+int64(nd-1), monthFirst-1)
	t := int(today - first)
	week := t - mondayOffset(now)
	s.Today, s.Month = t, nm
	for i := t + 1; i < HeatDays; i++ {
		s.Heat[i] = -1
	}
	type key struct{ day, manga int }
	perDay := map[key]*WorkCount{}
	weekLast := map[int]int64{}
	weekSrc := map[int]map[int]int64{}
	top := map[int]*WorkCount{}
	for ri, r := range reads {
		if r.At <= 0 {
			continue
		}
		src := r.Manga
		if sources != nil {
			src = sources[ri]
		}
		c := min(civil(time.Unix(r.At, 0).In(loc)), today)
		i := int(c - first)
		if c >= yearFirst {
			s.Any = true
			if r.Read {
				s.YearDone++
				s.YearMonths[time.Unix(r.At, 0).In(loc).Month()-1]++
			}
		}
		if i < 0 {
			continue
		}
		s.Any = true
		if i >= week {
			weekLast[r.Manga] = max(weekLast[r.Manga], r.At)
			if weekSrc[r.Manga] == nil {
				weekSrc[r.Manga] = map[int]int64{}
			}
			weekSrc[r.Manga][src] = max(weekSrc[r.Manga][src], r.At)
		}
		if !r.Read {
			continue
		}
		s.Heat[i]++
		if w := perDay[key{i, r.Manga}]; w != nil {
			w.add(r, src)
		} else {
			perDay[key{i, r.Manga}] = newWorkCount(r, src)
		}
		if i >= week {
			s.WeekDone++
		}
		if c >= monthFirst {
			s.MonthDone++
		}
		if c >= prevFirst && c <= prevLast {
			s.PrevSame++
		}
		if i > t-TopDays {
			if w := top[r.Manga]; w != nil {
				w.add(r, src)
			} else {
				top[r.Manga] = newWorkCount(r, src)
			}
		}
	}
	for k, w := range perDay {
		w.Sources = recentFirst(w.src)
		s.Works[k.day] = append(s.Works[k.day], *w)
	}
	for i := range s.Works {
		slices.SortFunc(s.Works[i], byCount)
	}
	s.WeekWorks = make([]int, 0, len(weekLast))
	s.WeekSources = make(map[int][]int, len(weekLast))
	for id := range weekLast {
		s.WeekWorks = append(s.WeekWorks, id)
		s.WeekSources[id] = recentFirst(weekSrc[id])
	}
	slices.SortFunc(s.WeekWorks, func(a, b int) int { return cmp.Or(cmp.Compare(weekLast[b], weekLast[a]), cmp.Compare(a, b)) })
	for _, w := range top {
		w.Sources = recentFirst(w.src)
		s.Top = append(s.Top, *w)
	}
	slices.SortFunc(s.Top, byCount)
	s.TopWorks = len(s.Top)

	i := t
	if s.Heat[i] == 0 {
		i--
	}
	for ; i >= 0 && s.Heat[i] > 0; i-- {
		s.Streak++
	}
	run := 0
	for i := 0; i <= t; i++ {
		if s.Heat[i] <= 0 {
			run = 0
			continue
		}
		if run++; run >= s.Longest {
			s.Longest, s.LongestEnd = run, i
		}
	}
	return s
}

func byCount(a, b WorkCount) int {
	return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(b.last, a.last), cmp.Compare(a.Manga, b.Manga))
}

// Day returns the local date of heatmap cell i at noon.
func (s Stats) Day(i int) time.Time {
	return time.Date(s.First.Year(), s.First.Month(), s.First.Day()+i, 12, 0, 0, 0, s.First.Location())
}

// Done counts completed chapters from cell from through today.
func (s Stats) Done(from int) int {
	n := 0
	for _, k := range s.Heat[max(from, 0):] {
		n += max(k, 0)
	}
	return n
}

// Use fixed thresholds rather than quantiles so the colors do not shift with a reader's activity or the sample range.
func HeatLevel(n int) int {
	switch {
	case n < 0:
		return -1
	case n == 0:
		return 0
	case n == 1:
		return 1
	case n <= 3:
		return 2
	case n <= 6:
		return 3
	}
	return 4
}
