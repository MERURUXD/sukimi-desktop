package home

import (
	"cmp"
	"slices"
	"strconv"
	"unicode/utf16"
)

// hash 是 32 位 FNV-1a，末尾再做一次 murmur3 的混合：只有 FNV 时，id 相近的几部分数差距
// 由种子的低几位决定，换种子也总是那几种排法。按 UTF-16 码元算，和网页版的 charCodeAt 一致。
func hash(s string) uint32 {
	h := uint32(0x811c9dc5)
	for _, u := range utf16.Encode([]rune(s)) {
		h = (h ^ uint32(u)) * 0x01000193
	}
	h = (h ^ h>>16) * 0x85ebca6b
	h = (h ^ h>>13) * 0xc2b2ae35
	return h ^ h>>16
}

// Pick 按「seed:id」独立打分取最小 n 项而非整体洗牌，使列表增减时结果稳定。
func Pick[T any](items []T, n int, seed string, id func(T) int) []T {
	type scored struct {
		t T
		k uint32
	}
	all := make([]scored, len(items))
	for i, t := range items {
		all[i] = scored{t, hash(seed + ":" + strconv.Itoa(id(t)))}
	}
	slices.SortStableFunc(all, func(a, b scored) int { return cmp.Compare(a.k, b.k) })
	out := make([]T, 0, min(n, len(all)))
	for _, s := range all[:min(n, len(all))] {
		out = append(out, s.t)
	}
	return out
}

// PickBatch 从第 0 批递推，确保相邻两批的首项不同。
func PickBatch[T any](items []T, n int, seed string, batch int, id func(T) int) []T {
	var cur []T
	prev, has := 0, false
	for b := 0; b <= batch; b++ {
		cur = Pick(items, n, seed+"#"+strconv.Itoa(b), id)
		if len(cur) > 1 && has && id(cur[0]) == prev {
			cur[0], cur[1] = cur[1], cur[0]
		}
		if len(cur) > 0 {
			prev, has = id(cur[0]), true
		}
	}
	return cur
}
