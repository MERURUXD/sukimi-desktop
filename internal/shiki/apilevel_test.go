package shiki_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// After a server restart changes the API level, reconnecting the event stream must use the new capabilities.
// Do not reuse the level discovered at sign-in and call endpoints absent on the older version.
func TestReconnectReprobesAPILevel(t *testing.T) {
	t.Cleanup(sk.SetRetryBackoff(15*time.Millisecond, 100*time.Millisecond))
	s := shikitest.Start(t)
	var level atomic.Int64
	level.Store(api.Level)
	h := s.Shiki.Handler()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/info" {
			h.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var info api.ServerInfo
		json.NewDecoder(rec.Body).Decode(&info)
		info.APILevel = int(level.Load())
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(info)
	}))
	t.Cleanup(front.Close)
	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	if ok, err := se.WorksSupported(ctx); err != nil || !ok {
		t.Fatalf("the new version should support works: %v, %v", ok, err)
	}

	var mu sync.Mutex
	var lives []bool
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{Live: func(up bool) { mu.Lock(); lives = append(lives, up); mu.Unlock() }, Job: func(backend.UpdateJob) {}})
	}()
	t.Cleanup(func() { stop(); <-done })
	waitFor(t, "live updates connected", func() bool { mu.Lock(); defer mu.Unlock(); return len(lives) == 1 })

	level.Store(5) // Simulate an older server that lacks work grouping.
	front.CloseClientConnections()
	waitFor(t, "disconnect and reconnect", func() bool { mu.Lock(); defer mu.Unlock(); return slices.Equal(lives, []bool{true, false, true}) })
	if ok, err := se.WorksSupported(ctx); err != nil || ok {
		t.Fatalf("after reconnecting, work support still reflected the old API level: %v, %v", ok, err)
	}
}
