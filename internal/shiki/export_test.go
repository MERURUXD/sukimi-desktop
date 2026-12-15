package shiki

import (
	"context"
	"time"
)

// SetRequestTimeout 在测试里缩短普通请求的上限，返回还原函数。
func SetRequestTimeout(d time.Duration) func() {
	old := requestTimeout
	requestTimeout = d
	return func() { requestTimeout = old }
}

// SelfTracked 是这些条目里自己绑过追踪的，一批问完，不看作品。
func (s *Session) SelfTracked(ctx context.Context, manga []int) ([]int, error) {
	return s.boundOf(ctx, manga, map[int]bool{})
}
