package shiki

import (
	"iter"
	"net/url"
)

// maxQueryBytes 是放进查询串的一批参数编码后的字节上限。Shiki 自己收的请求头连请求行
// 最多 64 KiB（cmd/shiki 的 MaxHeaderBytes），常见反代给请求行的缓冲只有 8 KiB
// （nginx 的 large_client_header_buffers），超了回 414 或 431，整个请求失败；
// 这里留在后者之内，路径与其余参数另有余量。
const maxQueryBytes = 6 << 10

// queryBatches 把同名参数的取值按编码后的长度分批（每个取值算上 "name=" 与分隔的 "&"）。
// 单个取值就超的自成一批，由服务端去拒。
func queryBatches[T any](name string, values []T, format func(T) string) iter.Seq[[]T] {
	return func(yield func([]T) bool) {
		start, size := 0, 0
		for i, v := range values {
			n := len(url.QueryEscape(name)) + len(url.QueryEscape(format(v))) + 2
			if i > start && size+n > maxQueryBytes {
				if !yield(values[start:i:i]) {
					return
				}
				start, size = i, 0
			}
			size += n
		}
		if start < len(values) {
			yield(values[start:len(values):len(values)])
		}
	}
}
