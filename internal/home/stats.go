package home

import (
	"cmp"
	"slices"
	"time"
)

// 服务端仅记录每话最后阅读时间而无时长，故按话/部/天统计，热力图与各项数字只算读完的话；
// 「本周」按周一至今的日历周计算（与「这一周」滚动 7 天不同），以对齐热力图最后一列。
// 卡片多宽都按满一年汇总，显示几周由界面从右往左截取。

const HeatWeeks = 53

const HeatDays = HeatWeeks * 7

// TopDays 是「读得最多」回看的天数（含今天）。
const TopDays = 30

type StatRead struct {
	Manga int
	At    int64 // 秒
	Read  bool
}

type WorkCount struct {
	Manga int
	N     int
	// Sources 是这段时间里读完过的来源，最近读的在前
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

// recentFirst 把来源按最近读的时间排，同时间按编号。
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

// StatsSince 是要取的最早一天零点：热力图第一格，闰年年底恰逢周一时元旦早于它，取元旦。
func StatsSince(now time.Time) int64 {
	y, m, d := heatFirst(now)
	first := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	jan1 := time.Date(now.Year(), time.January, 1, 0, 0, 0, 0, now.Location())
	return min(first.Unix(), jan1.Unix())
}

type Stats struct {
	First time.Time // 第 0 格当天正午
	Today int       // 今天所在格
	// 按列存放（第 w 周周一为 0 位于 w*7+d）；今天之后为 -1
	Heat [HeatDays]int
	// 每天读完的作品，话多的在前，同数时最近读的在前
	Works     [HeatDays][]WorkCount
	WeekDone  int
	WeekWorks []int // 本周读过的作品（含未读完），最近读的在前
	// WeekSources 是本周各作品读过的来源，最近读的在前
	WeekSources map[int][]int
	Streak      int // 截至今天或昨天（今日未读完时）的连续阅读天数，上限至热力图起点
	// 热力图范围内最长的一段连续阅读，并列取较晚的（同网页版 bestRun）
	Longest    int
	LongestEnd int
	Month      time.Month
	MonthDone  int
	PrevSame   int // 上月 1 日至同一日（上月没有这天则到月底）读完的
	YearDone   int
	YearMonths [12]int
	Top        []WorkCount // 近 TopDays 天读完最多的作品
	TopWorks   int
	Any        bool
}

// 略超前于 now 的未来时间戳归入今天。
func Summarize(reads []StatRead, now time.Time) Stats { return SummarizeSources(reads, nil, now) }

// SummarizeSources 同 Summarize，sources[i] 是 reads[i] 实际读的来源：多来源作品按代表成员（Manga）
// 汇总时，各段时间里读过哪些来源记进 Sources、WeekSources。sources 为 nil 时来源就是 Manga。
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

// Day 是第 i 格的日期（正午）。
func (s Stats) Day(i int) time.Time {
	return time.Date(s.First.Year(), s.First.Month(), s.First.Day()+i, 12, 0, 0, 0, s.First.Location())
}

// Done 是从第 from 格到今天读完的话数。
func (s Stats) Done(from int) int {
	n := 0
	for _, k := range s.Heat[max(from, 0):] {
		n += max(k, 0)
	}
	return n
}

// 采用固定档位而非按分位数划分，避免色阶随个人阅读量或数据波动漂移。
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
