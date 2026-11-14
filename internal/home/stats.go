package home

import (
	"strconv"
	"time"
)

// 阅读统计：服务端只记每话最后一次读的时间，不记时长，所以只数话、部、天。
// 热力图是近 HeatWeeks 周，一列一周（周一在上），最后一列是这一周；「本周」也按日历周算，
// 周一到今天，和热力图最后一列对得上（这一周模块是滚动的 7 天，两边的数可以不同）。

// HeatWeeks 是热力图有几周。
const HeatWeeks = 20

// HeatDays 是热力图的格数。
const HeatDays = HeatWeeks * 7

// StatRead 是统计窗口里读过的一话：At 是最后一次读的时间（秒），Read 是读完了。
type StatRead struct {
	Manga int
	At    int64
	Read  bool
}

// heatFirst 是热力图第一格那天的年月日：这一周的周一往前 HeatWeeks-1 周（日可以是负数，交给 time.Date 进位）。
func heatFirst(now time.Time) (int, time.Month, int) {
	y, m, d := now.Date()
	return y, m, d - mondayOffset(now) - (HeatWeeks-1)*7
}

// mondayOffset 是今天离这一周的周一几天：周一 0，周日 6。
func mondayOffset(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// StatsSince 是统计从哪天零点起取：热力图第一格本地零点的秒数。
func StatsSince(now time.Time) int64 {
	y, m, d := heatFirst(now)
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
}

// Stats 是阅读统计的一份结果。
type Stats struct {
	// Heat 是每天读完几话，第 w 周（从早到晚）的第 d 天（周一为 0）在 w*7+d；今天之后的是 -1
	Heat      [HeatDays]int
	WeekDone  int // 本周读完几话
	WeekWorks int // 本周读过几部（读完没读完都算）
	Streak    int // 连续几天读完过一话，到今天，今天还没有就到昨天；最多数到热力图第一格
	Month     time.Month
	MonthDone int  // 本月读完几话
	Any       bool // 窗口里有阅读记录
}

// Summarize 按本地日历日把读过的各话数进热力图和三个数。时钟稍快导致的「未来」时间算今天（同 DayIndex）。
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

// HeatLevel 是一格画多深：今天之后 -1（不画），没读 0，然后 1 话、2～3、4～6、7 话以上。
// 用固定档而不是按分位数：一天读一话的人不该和一天读十话的人看着一样深，档位也不随数据跳。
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

// Footer 是热力图下面的小字：「近 20 周 · M 月读完 N 话」。
func (s Stats) Footer() string {
	return "近 " + strconv.Itoa(HeatWeeks) + " 周 · " + strconv.Itoa(int(s.Month)) + " 月读完 " + strconv.Itoa(s.MonthDone) + " 话"
}
