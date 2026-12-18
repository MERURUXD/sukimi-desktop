package shiki

import (
	"encoding/json"
	"iter"

	"github.com/MERURUXD/shiki/api"
)

// maxBatchBody caps the sum of encoded items in a write batch. Shiki limits the request body to 1 MiB.
// Oversized requests return too_large; reserve room outside the item budget for the enclosing object and array.
const maxBatchBody = 1<<20 - 4<<10

// bodyBatches respects Shiki's two limits: at most api.MaxBatch items,
// with encoded bytes plus separator commas at most maxBatchBody. An oversized item is sent alone
// so the server can return too_large rather than silently dropping it.
func bodyBatches[T any](items []T) iter.Seq[[]T] {
	return func(yield func([]T) bool) {
		start, size := 0, 0
		for i, item := range items {
			n := 1 // Separator comma.
			if b, err := json.Marshal(item); err == nil {
				n += len(b)
			}
			if i > start && (i-start >= api.MaxBatch || size+n > maxBatchBody) {
				if !yield(items[start:i:i]) {
					return
				}
				start, size = i, 0
			}
			size += n
		}
		if start < len(items) {
			yield(items[start:len(items):len(items)])
		}
	}
}
