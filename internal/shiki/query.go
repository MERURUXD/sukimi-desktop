package shiki

import (
	"iter"
	"net/url"
)

// maxQueryBytes limits the encoded query parameters in a batch. Shiki's server caps request headers and the request line together
// at 64 KiB (cmd/shiki MaxHeaderBytes); common reverse proxies set an 8 KiB request-line buffer
// (nginx large_client_header_buffers). Exceeding a limit can reject the whole request with 414 or 431.
// Keep the batch below the smaller limit, reserving space for the path and other parameters.
const maxQueryBytes = 6 << 10

// queryBatches groups values for one parameter name by encoded length, including "name=" and "&" separators.
// Send an oversized value alone so the server can reject it.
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
