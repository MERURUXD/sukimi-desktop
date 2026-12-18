package app

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// When switching from A to B mid-connect, late session and library results from A must not reach the UI.
func TestConnectDiscardsAbandonedServer(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// Block the first server probe so the first connection stalls during detection.
	started, release := make(chan struct{}), make(chan struct{})
	var once atomic.Bool
	slow := apitest.New("NONE")
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if once.CompareAndSwap(false, true) {
			close(started)
		}
		<-release
		slow.ServeHTTP(w, r)
	}))
	t.Cleanup(slowSrv.Close)
	first := slowSrv.URL

	h.a.server = first
	h.a.connect()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("Probe for the first connection did not start")
	}

	// Connect again using h.url, a different server with independent fake state.
	h.fake = apitest.New("NONE")
	second := h.url
	h.a.server, h.a.busy = second, false
	h.a.connect()

	h.until("second connection completes", func() bool { return h.a.conn != nil && !h.a.busy && h.a.screen == screenMain })
	secondSession := h.a.gql()
	// Release the first attempt only after the second is established, so late results could otherwise overwrite the new connection.
	close(release)
	time.Sleep(200 * time.Millisecond)
	h.drain("late result from the old connection", func() bool { return true })

	if h.a.server != second {
		t.Fatalf("Displayed address = %q, want last connected address %q", h.a.server, second)
	}
	if h.a.conn != secondSession {
		t.Fatal("Late result from the abandoned connection replaced the current session")
	}
	if h.a.screen != screenMain {
		t.Fatalf("Old connection changed the UI state: screen %v", h.a.screen)
	}
}

// Changing servers or losing the session discards old-server settings drafts and the category panel, so they cannot write to the new server.
func TestResetSessionDropsSettingsDrafts(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.a.drafts = settingsDrafts{newCat: "旧服务端的分类", renameID: 1, rename: "改名草稿", repo: "https://example.invalid/repo"}
	h.a.openCategorySheet([]int{1})
	if h.a.catSheet == nil {
		t.Fatal("Category panel did not open")
	}
	h.a.changeServer()
	if h.a.drafts != (settingsDrafts{}) || h.a.catSheet != nil {
		t.Fatalf("State remained after switching servers: draft %+v, category panel %v", h.a.drafts, h.a.catSheet != nil)
	}
}
