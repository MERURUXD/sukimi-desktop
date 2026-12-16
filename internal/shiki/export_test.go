package shiki

import (
	"context"
	"time"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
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

// ChangeOf 把一条事件换成界面认的变更。
func ChangeOf(ev api.Event) (backend.Change, bool) { return changeOf(ev) }
