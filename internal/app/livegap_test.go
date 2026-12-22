package app

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Works grouped elsewhere after the library was read, but before the push connection first came up, still show as grouped.
func TestChangesBeforeFirstPushConnectionAreCaughtUp(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), unifiedBook(bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...)))
	h := newHarness(t, "NONE", nil, "")
	connect := make(chan struct{})
	open := sync.OnceFunc(func() { close(connect) })
	inner := s.Shiki.Handler()
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/events" {
			<-connect
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		open()
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("library", func() bool { return h.a.libraryLoaded && h.tt.HasText("潮汐") && h.tt.HasText("潮汐 重制") })

	ids := []int{h.a.mangas[0].id, h.a.mangas[1].id}
	if _, err := h.a.conn.(backend.Works).CreateWork(t.Context(), backend.WorkEdit{PrimaryMangaID: ids[0], MangaIDs: ids}); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.a.live || h.a.multiWork(ids[0]) {
		t.Fatal("The push connection should not be up yet, nor the grouping known")
	}
	open()
	h.until("the grouping made in between", func() bool { return h.a.multiWork(ids[0]) })
}
