package shiki

import "time"

// SetRequestTimeout 在测试里缩短普通请求的上限，返回还原函数。
func SetRequestTimeout(d time.Duration) func() {
	old := requestTimeout
	requestTimeout = d
	return func() { requestTimeout = old }
}
