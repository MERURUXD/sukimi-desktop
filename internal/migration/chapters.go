// Package migration 计算换源迁移计划，由调用方决定何时执行。
package migration

import (
	"math"
	"slices"
)

type Chapter struct {
	ID               int
	Number           float64
	Read, Bookmarked bool
}

type Plan struct {
	Read, Bookmarked []int
	Matched          int // 精确匹配的目标章节数，含已处于目标状态的章节。
}

type chapterState struct {
	read, bookmarked bool
}

func PlanChapters(from, to []Chapter) Plan {
	states := make(map[float64]chapterState, len(from))
	for _, c := range from {
		n, ok := chapterNumber(c.Number)
		if !ok {
			continue
		}
		prev := states[n]
		states[n] = chapterState{prev.read || c.Read, prev.bookmarked || c.Bookmarked}
	}
	numbers := make([]float64, 0, len(states))
	for n := range states {
		numbers = append(numbers, n)
	}
	slices.Sort(numbers)

	var plan Plan
	for _, c := range to {
		n, ok := chapterNumber(c.Number)
		if !ok {
			continue
		}
		state, matched := states[n]
		if matched {
			plan.Matched++
		} else if !c.Read {
			i, _ := slices.BinarySearch(numbers, n)
			if i < len(numbers) && states[numbers[i]].read {
				// 只用相邻旧话推断，避免误识别成大话数的特别篇跨越大片空档。
				state.read = i == 0 || (states[numbers[i-1]].read &&
					math.Round((numbers[i]-numbers[i-1])*1000) <= 10_000)
			}
		}
		if state.read && !c.Read {
			plan.Read = append(plan.Read, c.ID)
		}
		if state.bookmarked && !c.Bookmarked {
			plan.Bookmarked = append(plan.Bookmarked, c.ID)
		}
	}
	return plan
}

// Unmatched 是 from 上有已读或书签、话号在 to 上找不到的话数：移出旧作品会丢这些记录。
// 话号与 PlanChapters 一样规整后再比。
func Unmatched(from, to []Chapter) int {
	numbers := make(map[float64]bool, len(to))
	for _, c := range to {
		if n, ok := chapterNumber(c.Number); ok {
			numbers[n] = true
		}
	}
	lost := 0
	for _, c := range from {
		if !c.Read && !c.Bookmarked {
			continue
		}
		if n, ok := chapterNumber(c.Number); !ok || !numbers[n] {
			lost++
		}
	}
	return lost
}

func chapterNumber(n float64) (float64, bool) {
	if n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	// 2^43 起，相邻浮点数已相差超过 0.001；保留原值也避免缩放溢出。
	if n < 1<<43 {
		n = math.Round(n*1000) / 1000
	}
	return n, true
}
