package app

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// A canceled transport can take time to return. Starting another query must
// not multiply the number of outstanding external requests.
func TestSearchSharesCapacityWhileCanceledRequestsDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := make(chan struct{})
		var calls atomic.Int32
		conn := &pinBrowseFuncConn{browse: func(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
			calls.Add(1)
			<-held
			return backend.Page[backend.Manga]{}, ctx.Err()
		}}
		posts := make(chan func(), 20)
		a := &app{
			conn: conn, sessionCtx: t.Context(),
			post: func(fn func()) { posts <- fn },
			browse: &browse{
				srcState: loadState{loaded: true},
				sources:  []source{{id: "1"}, {id: "2"}, {id: "3"}, {id: "4"}},
			},
		}
		for _, q := range []string{"旧查询", "新查询"} {
			a.searchInput = q
			a.startSearch()
			synctest.Wait()
			if n := calls.Load(); n != searchParallel {
				t.Errorf("%s: started %d requests, want %d", q, n, searchParallel)
			}
		}
		close(held)
		synctest.Wait()
		for len(posts) > 0 {
			(<-posts)()
		}
		if len(a.search.order) != len(a.browse.sources) || a.inflight.Load() != 0 {
			t.Fatalf("settled %d, in flight %d", len(a.search.order), a.inflight.Load())
		}
		for _, h := range a.search.order {
			if h.state != searchNone {
				t.Fatal("old result escaped cancellation")
			}
		}
	})
}

func TestSearchRetryRejectsStaleAndDuplicateActions(t *testing.T) {
	var calls atomic.Int32
	a, drain := newQueuedPinTestApp(t, &pinBrowseFuncConn{browse: func(context.Context, backend.BrowseQuery) (backend.Page[backend.Manga], error) {
		calls.Add(1)
		return backend.Page[backend.Manga]{}, nil
	}})
	a.searchInput = "当前查询"
	a.startSearch()
	s := a.search
	current := &searchHit{state: searchFail, src: source{id: "1"}}
	stale := &searchHit{state: searchFail, src: current.src}
	s.hits = []*searchHit{current}
	s.order = []*searchHit{current}
	a.retrySearch(s, stale)
	a.retrySearch(s, current)
	a.retrySearch(s, current)
	drain(int(a.inflight.Load()))
	if calls.Load() != 1 || len(s.order) != 1 || s.order[0] != current || current.state != searchNone {
		t.Fatalf("calls %d, results %d", calls.Load(), len(s.order))
	}
}
