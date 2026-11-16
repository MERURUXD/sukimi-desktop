package home

import (
	"strconv"
	"time"
)

// 服务端仅记录每话最后阅读时间而无时长，故按话/部/天统计；
// 「本周」按周一至今的日历周计算（与「这一周」滚动 7 天不同），以对齐热力图最后一列。

const HeatWeeks = 20

const HeatDays = HeatWeeks * 7

type StatRead struct {
	Manga int
	At    int64 // 秒
	Read  bool
}

func heatFirst(now time.Time) (int, time.Month, int) {
	y, m, d := now.Date()
	return y, m, d - mondayOffset(now) - (HeatWeeks-1)*7
}

func mondayOffset(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

func StatsSince(now time.Time) int64 {
	y, m, d := heatFirst(now)
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
}

type Stats struct {
	// 按列存放（第 w 周周一为 0 位于 w*7+d）；今天之后为 -1
	Heat      [HeatDays]int
	WeekDone  int
	WeekWorks int // 含未读完
	Streak    int // 截至今天或昨天（今日未读完时）的连续阅读天数，上限至热力图起点
	Month     time.Month
	MonthDone int
	Any       bool
}

// 略超前于 now 的未来时间戳归入今天。
func Summarize(reads []StatRead, now time.Time) Stats {
	loc := now.Location()
	y, m, d := heatFirst(now)
	first, today := civil(time.Date(y, m, d, 12, 0, 0, 0, loc)), civil(now)
	ny, nm, _ := now.Date()
	monthFirst := civil(time.Date(ny, nm, 1, 12, 0, 0, 0, loc))
	t := int(today - first)
	week := t - mondayOffset(now)
	s := Stats{Month: nm}
	for i := t + 1; i < HeatDays; i++ {
		s.Heat[i] = -1
	}
	works := map[int]bool{}
	for _, r := range reads {
		if r.At <= 0 {
			continue
		}
		c := min(civil(time.Unix(r.At, 0).In(loc)), today)
		i := int(c - first)
		if i < 0 {
			continue
		}
		s.Any = true
		if i >= week {
			works[r.Manga] = true
		}
		if !r.Read {
			continue
		}
		s.Heat[i]++
		if i >= week {
			s.WeekDone++
		}
		if c >= monthFirst {
			s.MonthDone++
		}
	}
	s.WeekWorks = len(works)
	i := t
	if s.Heat[i] == 0 {
		i--
	}
	for ; i >= 0 && s.Heat[i] > 0; i-- {
		s.Streak++
	}
	return s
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

func (s Stats) Footer() string {
	return "近 " + strconv.Itoa(HeatWeeks) + " 周 · " + strconv.Itoa(int(s.Month)) + " 月读完 " + strconv.Itoa(s.MonthDone) + " 话"
}
