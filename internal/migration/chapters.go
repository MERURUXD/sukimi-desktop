// Package migration plans source changes. The caller decides when to execute the move.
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
	Matched          int // Number of exactly matched destination chapters, including chapters already in the requested state.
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
				// Infer only from adjacent older chapters, so a misnumbered extra cannot skip across a large gap.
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

// Unmatched counts read or bookmarked chapters from the old title with no matching number at the destination. Removing the old entry would lose those marks.
// Normalize chapter numbers as PlanChapters does before matching.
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
	// From 2^43 onward adjacent float64 values differ by more than 0.001. Preserve the original value rather than scaling.
	if n < 1<<43 {
		n = math.Round(n*1000) / 1000
	}
	return n, true
}
