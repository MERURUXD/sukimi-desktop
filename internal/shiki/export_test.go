package shiki

import (
	"net/http"
	"time"
)

// SetRequestTimeout 在测试里缩短普通请求的上限，返回还原函数。
func SetRequestTimeout(d time.Duration) func() {
	old := requestTimeout
	requestTimeout = d
	return func() { requestTimeout = old }
}

// HTTPClient 是连远端 Shiki 用的 http.Client，测试直接拿它发请求。
func HTTPClient() *http.Client { return newHTTP() }
