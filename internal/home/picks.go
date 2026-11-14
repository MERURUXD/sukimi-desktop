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

// Pick 按种子随机挑 n 个。每项按「种子:id」单独打分再取分数最小的，而不是洗整个数组：
// 数据重取时列表多一项少一项，已选中的大多不变，画面不会整批跳。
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

// PickBatch 是第 batch 批（从 0 起）：随机挑 n 个，顺序也随机；从第 1 批起第一个不和上一批的第一个相同，
// 换一批时打头的那部一定换。上一批也按同样规则得出，所以从第 0 批逐批推过来。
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
