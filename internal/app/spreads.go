package app

import "slices"

// Match the web reader's spread rules in features/reader/spreads.ts: pair ordinary pages, with landscape pages alone.
// With single first pages, each chapter starts alone. A page table can span chapters, but pairing cannot cross a chapter boundary.
//
// Global pairs start at the chapter's first page. A newly discovered aspect ratio can shift later pairs because images load as they are read.
// Use the global layout only for resume and jumps. Turn from the current spread instead, pinning a spread once it has been shown.

func pageWide(p page) bool { return p.orig > wideAspect }

func spreadFrom(ps []page, double, offset bool, i int) []int {
	if !double || i+1 >= len(ps) || ps[i+1].step != ps[i].step || pageWide(ps[i]) || pageWide(ps[i+1]) ||
		offset && ps[i].num == 0 {
		return []int{i}
	}
	return []int{i, i + 1}
}

// chapterSpreads computes the global spread layout for the chapter containing page i.
func chapterSpreads(ps []page, double, offset bool, i int) [][]int {
	lo, hi := i, i
	for lo > 0 && ps[lo-1].step == ps[i].step {
		lo--
	}
	for hi+1 < len(ps) && ps[hi+1].step == ps[i].step {
		hi++
	}
	var out [][]int
	for k := lo; k <= hi; {
		s := spreadFrom(ps, double, offset, k)
		out = append(out, s)
		k += len(s)
	}
	return out
}

func groupOf(groups [][]int, i int) []int {
	for _, g := range groups {
		if slices.Contains(g, i) {
			return g
		}
	}
	return []int{i}
}

// prevOf takes the global pair containing the preceding page and trims any overlap with the current spread.
func prevOf(ps []page, double, offset bool, cur []int) []int {
	if cur[0] <= 0 {
		return nil
	}
	g := groupOf(chapterSpreads(ps, double, offset, cur[0]-1), cur[0]-1)
	var out []int
	for _, i := range g {
		if i < cur[0] {
			out = append(out, i)
		}
	}
	return out
}

// pickSpread returns the spread containing i, keeping a still-valid pinned spread before falling back to the global layout.
func pickSpread(ps []page, double, offset bool, i int, pin []int) []int {
	if !double {
		return []int{i}
	}
	if slices.Contains(pin, i) && pin[len(pin)-1] < len(ps) {
		if len(pin) == 1 || len(pin) == 2 && pin[1] == pin[0]+1 && ps[pin[0]].step == ps[pin[1]].step &&
			!pageWide(ps[pin[0]]) && !pageWide(ps[pin[1]]) {
			return pin
		}
	}
	return groupOf(chapterSpreads(ps, double, offset, i), i)
}
