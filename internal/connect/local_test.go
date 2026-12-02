package connect

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 内置 Shiki：连上不用登录、本机用户能写；开着事件流也能关，关了请求不再通，再连还是同一份数据。
func TestLocalShikiStartsStopsAndKeepsData(t *testing.T) {
	ctx := t.Context()
	d := NewDialer(t.TempDir())
	t.Cleanup(func() { d.StopLocal(context.Background()) })
	connect := func() backend.Conn {
		t.Helper()
		info, err := d.Probe(ctx, LocalAddr)
		if err != nil || info.Instance.Kind != backend.Shiki || info.Auth != backend.AuthNone {
			t.Fatalf("认内置 Shiki：%+v，%v", info, err)
		}
		c := d.Open(LocalAddr, info, &backend.MemoryTokens{}, nil)
		if err := c.Restore(ctx); err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := connect()
	if _, err := c.CreateCategory(ctx, "追更", false); err != nil {
		t.Fatal(err)
	}

	watch, stop := context.WithCancel(ctx)
	defer stop()
	live := make(chan bool, 8)
	go c.WatchUpdates(watch, func(up bool) { live <- up }, func(backend.UpdateJob) {})
	if !<-live {
		t.Fatal("事件流没连上")
	}
	bound, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := d.StopLocal(bound); err != nil {
		t.Fatalf("关内置 Shiki：%v", err)
	}
	if <-live {
		t.Fatal("关了事件流还连着")
	}
	if _, err := c.Categories(ctx); err == nil {
		t.Fatal("关了还能请求")
	}

	cats, err := connect().Categories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(cats, func(c backend.CategoryDetail) bool { return c.Name == "追更" }) {
		t.Fatalf("重开后分类 %+v", cats)
	}
}

func TestLocalShikiNeedsDataDirectory(t *testing.T) {
	_, err := NewDialer("").Probe(t.Context(), LocalAddr)
	var le *LocalError
	if !errors.As(err, &le) || !errors.Is(err, ErrNoLocal) {
		t.Fatalf("err = %v", err)
	}
}
