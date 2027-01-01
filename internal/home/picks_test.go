package home

import (
	"cmp"
	"slices"
	"strconv"
	"testing"
)

func TestFirstByScoreStableCutoff(t *testing.T) {
	// Exercise both sizes of scratch space, including incomplete final batches.
	for _, n := range []int{1, 8, 9, 20, 48} {
		var want []int
		score := func(i int) (int64, bool) { return int64(i%4) - 2, i%7 != 0 }
		for i := range 41 {
			if _, ok := score(i); ok {
				want = append(want, i)
			}
		}
		slices.SortStableFunc(want, func(a, b int) int { return cmp.Compare(a%4, b%4) })
		want = want[:min(n, len(want))]
		if got := FirstByScore(41, n, score); !slices.Equal(got, want) {
			t.Fatalf("first %d with ties and omissions: got %v, want %v", n, got, want)
		}
	}
}

// Compare with a stable full sort and the forward swap rule, including batches
// where the previous first pick was itself swapped. Equal IDs keep distinct positions.
func TestPickBatchMatchesFullSort(t *testing.T) {
	type item struct{ id, pos int }
	id := func(x item) int { return x.id }
	const seed = "虚构书库📖"
	for _, size := range []int{0, 1, 2, 3, 7, 100} {
		items := make([]item, size)
		for i := range items {
			items[i] = item{(i*19)%37 - 11, i}
		}
		for _, n := range []int{0, 1, 2, 6, 20, 3 * size / 4, size + 1} {
			var prev int
			for batch := range 24 {
				key := seed + "#" + strconv.Itoa(batch) + ":"
				score := func(x item) uint32 { return hash(key + strconv.Itoa(x.id)) }
				want := slices.Clone(items)
				slices.SortStableFunc(want, func(a, b item) int { return cmp.Compare(score(a), score(b)) })
				want = want[:min(n, size)]
				if len(want) > 1 && batch > 0 && want[0].id == prev {
					want[0], want[1] = want[1], want[0]
				}
				if len(want) > 0 {
					prev = want[0].id
				}
				if got := PickBatch(items, n, seed, batch, id); !slices.Equal(got, want) {
					t.Fatalf("size %d, n %d, batch %d: got %v, want %v", size, n, batch, got, want)
				}
			}
		}
	}
}

func TestPickBatchSkipsUnrelatedBatches(t *testing.T) {
	items := make([]int, 1500)
	for i := range items {
		items[i] = i + 1
	}
	reads := 0
	got := PickBatch(items, 6, "s:random", 20, func(x int) int {
		reads++
		return x
	})
	if len(got) != 6 || reads > 3*len(items) {
		t.Fatalf("batch 20 picked %d items after reading %d IDs from %d candidates", len(got), reads, len(items))
	}
}

func BenchmarkPickBatch(b *testing.B) {
	items := make([]int, 2500)
	for i := range items {
		items[i] = i + 1
	}
	for _, batch := range []int{0, 10, 50} {
		b.Run("batch"+strconv.Itoa(batch), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				PickBatch(items, 6, "s:random", batch, func(x int) int { return x })
			}
		})
	}
}
