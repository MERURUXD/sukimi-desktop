package app

import "slices"

// Match the web reader's spread rules in features/reader/spreads.ts: pair ordinary pages, with landscape pages alone.
// With single first pages, each chapter starts alone. A page table can span chapters, but pairing cannot cross a chapter boundary.
//
// Global pairs start at the chapter's first page. A newly discovered aspect ratio can shift later pairs because images load as they are read.
// Use the global layout only for resume and jumps. Turn from the current spread instead, pinning a spread once it has been shown.
//
// When stitch is non-nil and reports true for index i, pages i and i+1 are confirmed halves of a split spread:
// keep them paired together (even across first-page offset) and leave a preceding page alone rather than splitting them.

func pageWide(p page) bool { return p.orig > wideAspect }

func spreadFrom(ps []page, double, offset bool, i int) []int {
	return spreadFromStitched(ps, double, offset, nil, i)
}

func spreadFromStitched(ps []page, double, offset bool, stitch func(int) bool, i int) []int {
	if !double {
		return []int{i}
	}
	if stitch != nil && i > 0 && ps[i-1].step == ps[i].step && !pageWide(ps[i-1]) && !pageWide(ps[i]) && stitch(i-1) {
		return []int{i - 1, i}
	}
	if i+1 >= len(ps) || ps[i+1].step != ps[i].step || pageWide(ps[i]) || pageWide(ps[i+1]) {
		return []int{i}
	}
	if stitch != nil {
		if stitch(i) {
			return []int{i, i + 1}
		}
		if i+2 < len(ps) && ps[i+2].step == ps[i].step && stitch(i+1) {
			return []int{i}
		}
	}
	if offset && ps[i].num == 0 {
		return []int{i}
	}
	return []int{i, i + 1}
}

// chapterSpreads computes the global spread layout for the chapter containing page i.
func chapterSpreads(ps []page, double, offset bool, i int) [][]int {
	return chapterSpreadsStitched(ps, double, offset, nil, i)
}

func chapterSpreadsStitched(ps []page, double, offset bool, stitch func(int) bool, i int) [][]int {
	lo, hi := i, i
	for lo > 0 && ps[lo-1].step == ps[i].step {
		lo--
	}
	for hi+1 < len(ps) && ps[hi+1].step == ps[i].step {
		hi++
	}
	var out [][]int
	for k := lo; k <= hi; {
		s := spreadFromStitched(ps, double, offset, stitch, k)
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
	return prevOfStitched(ps, double, offset, nil, cur)
}

func prevOfStitched(ps []page, double, offset bool, stitch func(int) bool, cur []int) []int {
	if cur[0] <= 0 {
		return nil
	}
	g := groupOf(chapterSpreadsStitched(ps, double, offset, stitch, cur[0]-1), cur[0]-1)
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
	return pickSpreadStitched(ps, double, offset, nil, i, pin)
}

func pickSpreadStitched(ps []page, double, offset bool, stitch func(int) bool, i int, pin []int) []int {
	if !double {
		return []int{i}
	}
	if slices.Contains(pin, i) && pin[len(pin)-1] < len(ps) {
		valid := false
		if len(pin) == 1 {
			valid = true
			if stitch != nil {
				p := pin[0]
				if p+1 < len(ps) && ps[p+1].step == ps[p].step && stitch(p) {
					valid = false
				} else if p > 0 && ps[p-1].step == ps[p].step && stitch(p-1) {
					valid = false
				}
			}
		} else if len(pin) == 2 && pin[1] == pin[0]+1 && ps[pin[0]].step == ps[pin[1]].step &&
			!pageWide(ps[pin[0]]) && !pageWide(ps[pin[1]]) {
			valid = true
			if stitch != nil && !stitch(pin[0]) {
				if pin[0] > 0 && ps[pin[0]-1].step == ps[pin[0]].step && stitch(pin[0]-1) {
					valid = false
				} else if pin[1]+1 < len(ps) && ps[pin[1]+1].step == ps[pin[1]].step && stitch(pin[1]) {
					valid = false
				}
			}
		}
		if valid {
			return pin
		}
	}
	return groupOf(chapterSpreadsStitched(ps, double, offset, stitch, i), i)
}
