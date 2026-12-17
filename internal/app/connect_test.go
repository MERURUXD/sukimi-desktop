package app

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// 连 A 途中改连 B：A 那次连接晚到的会话与书库不能落到界面上。
func TestConnectDiscardsAbandonedServer(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	// 第一台服务端的探测卡住不返回，第一次连接就停在探测上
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

	// 换一台服务端（h.url，另一份假服务端状态），再点一次连接
	h.fake = apitest.New("NONE")
	second := h.url
	h.a.server, h.a.busy = second, false
	h.a.connect()

	h.until("second connection completes", func() bool { return h.a.conn != nil && !h.a.busy && h.a.screen == screenMain })
	secondSession := h.a.gql()
	// 严格化：等第二次彻底落定之后才放行第一次，旧连接的结果才可能晚到并覆盖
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

// 换服务端、登录过期时，旧服务端设置页的输入草稿与分类面板一并作废，不会写到新服务端。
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
