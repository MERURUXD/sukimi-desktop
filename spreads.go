package main

import "slices"

// 双页拼版，规则照网页版 features/reader/spreads.ts：两两成对，横页（跨页大图）独占一屏，
// 首页单独时每话第一页独占。pages 里可能接着好几话，配对不跨话。
//
// 配对从每话第一页往后算，前面任何一页的宽高比变了，后面的配对都会错一位；图是边看边载的，
// 所以全局结果只用来定落脚点（续读、跳页），翻页时从当前屏接着走，并把已显示的一屏钉住。

func pageWide(p page) bool { return p.orig > wideAspect }

func spreadFrom(ps []page, double, offset bool, i int) []int {
	if !double || i+1 >= len(ps) || ps[i+1].step != ps[i].step || pageWide(ps[i]) || pageWide(ps[i+1]) ||
		offset && ps[i].num == 0 {
		return []int{i}
	}
	return []int{i, i + 1}
}

// chapterSpreads 是 i 所在那一话的全局拼版。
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

// prevOf 是当前屏之前的一屏：取全局拼版里含前一页的那组，裁掉和当前屏重叠的部分。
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

// pickSpread 是第 i 页所在的一屏：钉住的那屏还成立就继续用，不然回到全局结果。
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
