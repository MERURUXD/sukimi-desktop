package shiki_test

import (
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 本客户端钉的 Shiki 带作品级追踪；没绑过的作品不算追踪中，也不为此报错。
func TestWorkTrackingSupported(t *testing.T) {
	s := shikitest.Start(t)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	if ok, err := se.WorkTrackingSupported(ctx); err != nil || !ok {
		t.Fatalf("作品级追踪 %v，%v", ok, err)
	}
	if got, err := se.TrackedMangas(ctx, []int{1, 2}); err != nil || len(got) != 0 {
		t.Fatalf("追踪中的作品 %v，%v", got, err)
	}
}
