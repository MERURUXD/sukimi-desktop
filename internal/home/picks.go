package home

import (
	"cmp"
	"slices"
	"strconv"
	"unicode/utf16"
)

// hash computes FNV-1a in 32 bits, then applies a murmur3 finalizer. With FNV alone, score gaps for nearby id values
// can be dominated by the seed's low bits, yielding the same few orderings across seeds. Using UTF-16 code units matches charCodeAt in the web app.
func hash(s string) uint32 { return finish(mix(offset, s)) }

const (
	offset = 0x811c9dc5
	prime  = 0x01000193
)

func mix(h uint32, s string) uint32 {
	var buf [2]uint16
	for _, r := range s {
		for _, u := range utf16.AppendRune(buf[:0], r) {
			h = (h ^ uint32(u)) * prime
		}
	}
	return h
}

func finish(h uint32) uint32 {
	h = (h ^ h>>16) * 0x85ebca6b
	h = (h ^ h>>13) * 0xc2b2ae35
	return h ^ h>>16
}

// Pick returns up to n items with the lowest independent seed:id scores. Adding or removing items preserves other scores and their relative order.
func Pick[T any](items []T, n int, seed string, id func(T) int) []T {
	type scored struct {
		t T
		k uint32
	}
	all := make([]scored, len(items))
	// Home picks from the whole library, so hash the shared start of the keys once and build no strings.
	start := mix(offset, seed+":")
	var digits [20]byte
	for i, t := range items {
		h := start
		for _, c := range strconv.AppendInt(digits[:0], int64(id(t)), 10) {
			h = (h ^ uint32(c)) * prime
		}
		all[i] = scored{t, finish(h)}
	}
	slices.SortStableFunc(all, func(a, b scored) int { return cmp.Compare(a.k, b.k) })
	out := make([]T, 0, min(n, len(all)))
	for _, s := range all[:min(n, len(all))] {
		out = append(out, s.t)
	}
	return out
}

// PickBatch works forward from batch 0. When a batch repeats the previous first id and has at least two picks, swap its first two picks.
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
