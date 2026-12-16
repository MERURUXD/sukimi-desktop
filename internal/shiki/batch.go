package shiki

import (
	"encoding/json"
	"iter"

	"github.com/MERURUXD/shiki/api"
)

// maxBatchBody 是一批写请求里各项 JSON 加起来的上限。Shiki 收的 JSON 请求体最多 1 MiB
// （见 api 包说明），超了整个请求回 too_large；外面一层对象和数组的括号另留出余量。
const maxBatchBody = 1<<20 - 4<<10

// bodyBatches 把 items 按 Shiki 的两个上限分批：每批不过 api.MaxBatch 项，
// 各项编码后的字节（连同分隔的逗号）合计不过 maxBatchBody。单独一项就超的自成一批，
// 由服务端回 too_large，不在这里吞掉。
func bodyBatches[T any](items []T) iter.Seq[[]T] {
	return func(yield func([]T) bool) {
		start, size := 0, 0
		for i, item := range items {
			n := 1 // 分隔的逗号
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
