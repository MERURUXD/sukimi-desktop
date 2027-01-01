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

// FirstByScore returns up to n eligible indices in increasing score order.
// Ties retain input order, even at the cutoff.
func FirstByScore(count, n int, score func(int) (int64, bool)) []int {
	type scored struct {
		index int
		value int64
	}
	n = min(n, count)
	if n <= 0 {
		return nil
	}
	// Keep a sorted prefix of n. Only better candidates enter the buffer
	// behind it, and at most another n can accumulate before we trim.
	limit := n + min(n, count-n)
	// Most rows fit eight covers or fewer. Keep their scratch space on the stack.
	var buf [16]scored
	best := buf[:0]
	if limit > len(buf) {
		best = make([]scored, 0, limit)
	}
	trim := func() {
		slices.SortStableFunc(best, func(a, b scored) int { return cmp.Compare(a.value, b.value) })
		best = best[:min(n, len(best))]
	}
	for i := range count {
		value, ok := score(i)
		if !ok || len(best) >= n && value >= best[n-1].value {
			continue
		}
		best = append(best, scored{i, value})
		if len(best) == n || len(best) == limit {
			trim()
		}
	}
	if len(best) != n {
		trim()
	}
	out := make([]int, len(best))
	for i, item := range best {
		out[i] = item.index
	}
	return out
}

// Pick returns up to n items with the lowest independent seed:id scores. Adding or removing items preserves other scores and their relative order.
func Pick[T any](items []T, n int, seed string, id func(T) int) []T {
	// Home picks from the whole library, so hash the shared start of the keys once and build no strings.
	start := mix(offset, seed+":")
	var digits [20]byte
	picks := FirstByScore(len(items), n, func(i int) (int64, bool) {
		h := start
		for _, c := range strconv.AppendInt(digits[:0], int64(id(items[i])), 10) {
			h = (h ^ uint32(c)) * prime
		}
		return int64(finish(h)), true
	})
	out := make([]T, len(picks))
	for i, index := range picks {
		out[i] = items[index]
	}
	return out
}

// PickBatch swaps the first two picks when a batch repeats the previous first ID.
func PickBatch[T any](items []T, n int, seed string, batch int, id func(T) int) []T {
	if batch < 0 {
		return nil
	}
	pick := func(b, count int) []T { return Pick(items, count, seed+"#"+strconv.Itoa(b), id) }
	cur := pick(batch, n)
	if batch == 0 || len(cur) < 2 {
		return cur
	}
	// Trace the swap rule backwards. A match with the previous raw first
	// pick inverts its swap decision, a match with the second copies it.
	// Neither match (or identical IDs) makes earlier batches irrelevant.
	target, swap := id(cur[0]), false
	for b := batch - 1; b >= 0; b-- {
		prev := pick(b, 2)
		first, second := id(prev[0]), id(prev[1])
		if target == first {
			swap = !swap
		}
		if first == second || target != first && target != second {
			break
		}
		target = first
	}
	if swap {
		cur[0], cur[1] = cur[1], cur[0]
	}
	return cur
}
