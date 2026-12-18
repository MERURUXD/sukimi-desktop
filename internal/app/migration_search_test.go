package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

type migrationSearchRequest struct {
	OperationName string
	Variables     struct {
		Source, Kind, Query string
		Page                int
	}
}

func migrationSearchHarness(t *testing.T, wrap func(http.ResponseWriter, *http.Request, migrationSearchRequest) bool) (*app, <-chan func()) {
	t.Helper()
	fake := apitest.New("NONE")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var req migrationSearchRequest
		if err != nil || json.Unmarshal(body, &req) != nil {
			http.Error(w, "假服务没有收到有效的 GraphQL 请求", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !wrap(w, r, req) {
			r.Body = io.NopCloser(bytes.NewReader(body))
			fake.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	post := make(chan func(), 32)
	store := &backend.MemoryTokens{}
	a := newApp(loadConfig(t.TempDir()), store, func(f func()) { post <- f })
	t.Cleanup(func() { a.stop() })
	a.conn = suwayomi.NewSession(srv.URL, backend.AuthNone, store, nil)
	return a, post
}

func migrationSearchReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("Timed out waiting for a migration search event")
		var zero T
		return zero
	}
}

func migrationSearchFinish(t *testing.T, post <-chan func(), s *migrationSearch) {
	t.Helper()
	for s.srcState.loading || slices.ContainsFunc(s.hits, func(h *searchHit) bool { return h.state == searchWait }) {
		migrationSearchReceive(t, post)()
	}
}

const migrationSearchCatalog = `{"data":{"sources":{"nodes":[
	{"id":"1","displayName":"原图源","lang":"zh-CN","contentWarning":"SAFE"},
	{"id":"2","displayName":"中文候选","lang":"zh-TW","contentWarning":"SAFE"},
	{"id":"3","displayName":"多语言候选","lang":"all","contentWarning":"SAFE"},
	{"id":"4","displayName":"日文候选","lang":"ja","contentWarning":"SAFE"},
	{"id":"0","displayName":"本地","lang":"all","contentWarning":"SAFE"}
]}}}`

func TestMigrationSearchScopeAndCandidateGroups(t *testing.T) {
	requests := make(chan migrationSearchRequest, 16)
	a, post := migrationSearchHarness(t, func(w http.ResponseWriter, r *http.Request, req migrationSearchRequest) bool {
		switch req.OperationName {
		case "Sources":
			io.WriteString(w, migrationSearchCatalog)
		case "FetchSourceManga":
			requests <- req
			items := `{"id":3,"title":"旧作","user":{"inLibrary":true}}`
			if req.Variables.Source == "2" {
				items += `,{"id":23,"title":"候选作品","thumbnailUrl":"/fake-cover","status":"ONGOING","user":{"inLibrary":true}}`
			}
			io.WriteString(w, `{"data":{"fetchSourceManga":{"hasNextPage":false,"mangas":[`+items+`]}}}`)
		default:
			return false
		}
		return true
	})
	from := &manga{id: 3, title: "作品 3"}
	a.section, a.searchInput = sectionHistory, "旧搜索"
	d, global := &detail{m: from}, &search{q: a.searchInput}
	a.detail, a.search = d, global
	a.searchMigration(from, "  "+from.title+"  ", false)
	s := a.migrationSearch
	if s == nil || !s.srcState.loading || len(s.hits) != 0 {
		t.Fatal("Searching state should appear before the source catalog loads")
	}
	migrationSearchFinish(t, post, s)
	if !s.srcState.loaded || len(s.hits) != 2 || s.hits[0].src.id != "2" || s.hits[1].src.id != "3" {
		t.Fatal("Source scope should include Chinese variants and multilingual sources, excluding the old and local sources")
	}
	ok, empty := s.hits[0], s.hits[1]
	if ok.state != searchOK || len(ok.items) != 1 || ok.items[0].id != 23 || ok.items[0].source != "2" ||
		ok.items[0].path != "/fake-cover" || !ok.inLib[23] || ok.items[0].status != backend.StatusOngoing {
		t.Fatal("Candidate metadata or library state is incorrect, or the old title appeared among the candidates")
	}
	if empty.state != searchNone || len(empty.items) != 0 {
		t.Fatal("A source that returns only the old title should show no results")
	}
	a.searchMigration(from, "  "+from.title+"  ", true)
	s = a.migrationSearch
	migrationSearchFinish(t, post, s)
	if len(s.hits) != 3 || s.hits[2].src.id != "4" {
		t.Fatal("All Languages should include the Japanese source")
	}
	var ids []string
	for len(requests) != 0 {
		req := <-requests
		if req.Variables.Query != from.title || req.Variables.Kind != "SEARCH" || req.Variables.Page != 1 {
			t.Fatalf("Incorrect candidate search parameters: %+v", req.Variables)
		}
		ids = append(ids, req.Variables.Source)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"2", "2", "3", "3", "4"}) {
		t.Fatalf("Incorrect sources searched: %v", ids)
	}
	if a.section != sectionHistory || a.search != global || a.searchInput != "旧搜索" || a.detail != d || a.browse != nil || a.strays != nil {
		t.Fatal("Migration search altered the original page, global search, or shared manga cache")
	}
	a.searchMigration(from, " \t ", false)
	if a.migrationSearch != nil || s.ctx.Err() == nil {
		t.Fatal("Clearing the term should cancel and clear the candidate search")
	}
}

func TestMigrationSearchFallsBackAndReportsCatalogError(t *testing.T) {
	var catalogCalls atomic.Int32
	a, post := migrationSearchHarness(t, func(w http.ResponseWriter, r *http.Request, req migrationSearchRequest) bool {
		if req.OperationName != "Sources" {
			return false
		}
		switch catalogCalls.Add(1) {
		case 1:
			io.WriteString(w, `{"errors":[{"message":"虚构目录错误"}]}`)
		case 2:
			io.WriteString(w, `{"data":{"sources":{"nodes":[{"id":"1","lang":"zh"},{"id":"4","lang":"en"},{"id":"0","lang":"all"}]}}}`)
		default:
			io.WriteString(w, `{"data":{"sources":{"nodes":[{"id":"1","lang":"zh"},{"id":"0","lang":"all"}]}}}`)
		}
		return true
	})
	from := &manga{id: 1, source: "1"}
	a.searchMigration(from, " ", false)
	if a.migrationSearch != nil {
		t.Fatal("An empty search term should not start a query")
	}
	a.searchMigration(from, "作品", false)
	s := a.migrationSearch
	migrationSearchFinish(t, post, s)
	if s.srcState.loaded || !strings.Contains(s.srcState.err(zh), "虚构目录错误") || len(s.hits) != 0 {
		t.Fatal("Catalog failure should be visible without starting source searches")
	}
	a.searchMigration(from, "作品", false)
	s = a.migrationSearch
	migrationSearchFinish(t, post, s)
	if !s.srcState.loaded || len(s.hits) != 1 || s.hits[0].src.id != "4" {
		t.Fatal("Search other languages when there are no same-language or multilingual candidates")
	}
	a.searchMigration(from, "作品", false)
	s = a.migrationSearch
	migrationSearchFinish(t, post, s)
	if !s.srcState.loaded || len(s.hits) != 0 {
		t.Fatal("When only local and current sources remain, show that no sources can be searched")
	}
}

// An empty response means the server did not supply a result, not that no matches exist. Report a retryable failure, as global search does.
func TestMigrationSearchTreatsNullPayloadAsFailure(t *testing.T) {
	a, post := migrationSearchHarness(t, func(w http.ResponseWriter, r *http.Request, req migrationSearchRequest) bool {
		switch req.OperationName {
		case "Sources":
			io.WriteString(w, `{"data":{"sources":{"nodes":[{"id":"2","lang":"zh"}]}}}`)
		case "FetchSourceManga":
			io.WriteString(w, `{"data":{"fetchSourceManga":null}}`)
		default:
			return false
		}
		return true
	})
	a.searchMigration(&manga{id: 1, source: "1"}, "作品", false)
	s := a.migrationSearch
	migrationSearchFinish(t, post, s)
	if len(s.hits) != 1 || s.hits[0].state != searchFail || len(s.hits[0].items) != 0 {
		t.Fatal("A null search response should be shown as an error, not as no results")
	}
}

func TestMigrationSearchDropsLateResultsAndOldRetry(t *testing.T) {
	oldStarted, oldCanceled := make(chan struct{}), make(chan struct{})
	a, post := migrationSearchHarness(t, func(w http.ResponseWriter, r *http.Request, req migrationSearchRequest) bool {
		switch req.OperationName {
		case "Sources":
			io.WriteString(w, migrationSearchCatalog)
		case "FetchSourceManga":
			switch {
			case req.Variables.Query == "旧词" && req.Variables.Source == "2":
				close(oldStarted)
				<-r.Context().Done()
				close(oldCanceled)
			case req.Variables.Query == "旧词":
				io.WriteString(w, `{"errors":[{"message":"虚构搜索失败"}]}`)
			default:
				io.WriteString(w, `{"data":{"fetchSourceManga":{"mangas":[{"id":27,"title":"新结果"}]}}}`)
			}
		default:
			return false
		}
		return true
	})
	from := &manga{id: 1, source: "1"}
	a.searchMigration(from, "旧词", false)
	old := a.migrationSearch
	migrationSearchReceive(t, post)()
	migrationSearchReceive(t, oldStarted)
	migrationSearchReceive(t, post)()
	failed := old.hits[1]
	if failed.state != searchFail {
		t.Fatal("The injected failure was not shown")
	}
	a.retryMigrationSearch(failed)
	late := migrationSearchReceive(t, post)
	a.searchMigration(from, "新词", false)
	migrationSearchReceive(t, oldCanceled)
	late()
	if failed.state != searchWait {
		t.Fatal("Queued responses from an old search should not update the results")
	}
	a.retryMigrationSearch(&searchHit{src: failed.src, state: searchFail})
	s := a.migrationSearch
	migrationSearchFinish(t, post, s)
	if len(s.hits) != 2 {
		t.Fatal("Changing the search term should show new source groups")
	}
	for _, hit := range s.hits {
		if hit.state != searchOK || len(hit.items) != 1 || hit.items[0].id != 27 {
			t.Fatal("An old response or retry altered the new search")
		}
	}
	a.resetSession()
	if a.migrationSearch != nil || s.ctx.Err() == nil {
		t.Fatal("Switching sessions should clear and cancel migration search")
	}
}

func TestMigrationSearchParallelLimitAndRetry(t *testing.T) {
	started := make(chan string, 10)
	allow := make(chan struct{})
	var active, peak atomic.Int32
	var attempts atomic.Int32
	a, post := migrationSearchHarness(t, func(w http.ResponseWriter, r *http.Request, req migrationSearchRequest) bool {
		switch req.OperationName {
		case "Sources":
			io.WriteString(w, `{"data":{"sources":{"nodes":[{"id":"1"},{"id":"2"},{"id":"3"},{"id":"4"},{"id":"5"}]}}}`)
		case "FetchSourceManga":
			n := active.Add(1)
			defer active.Add(-1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			id := req.Variables.Source
			started <- id
			select {
			case <-allow:
			case <-r.Context().Done():
				return true
			}
			if id == "2" && attempts.Add(1) == 1 {
				io.WriteString(w, `{"errors":[{"message":"虚构图源失败"}]}`)
			} else {
				io.WriteString(w, `{"data":{"fetchSourceManga":{"mangas":[{"id":28,"title":"候选"}]}}}`)
			}
		default:
			return false
		}
		return true
	})
	a.searchMigration(&manga{id: 1, source: "1"}, "作品", true)
	s := a.migrationSearch
	migrationSearchReceive(t, post)()
	for range 3 {
		migrationSearchReceive(t, started)
	}
	for _, hit := range s.hits {
		if hit.state != searchWait {
			t.Fatal("Show the searching state while requests are pending")
		}
	}
	select {
	case id := <-started:
		t.Fatalf("Sent a fourth request before the first three sources finished: %s", id)
	case <-time.After(50 * time.Millisecond):
	}
	close(allow)
	migrationSearchFinish(t, post, s)
	if peak.Load() != 3 || len(started) != 1 {
		t.Fatal("Initial search should finish all four sources with a concurrency limit of three")
	}
	<-started
	failed, good := s.hits[0], s.hits[1]
	if failed.state != searchFail || !strings.Contains(failed.err(zh), "虚构图源失败") || good.state != searchOK {
		t.Fatal("Show the failed source's error and retain results from the other sources")
	}
	item := good.items[0]
	a.retryMigrationSearch(failed)
	a.retryMigrationSearch(failed)
	if failed.state != searchWait || failed.err != nil || good.items[0] != item {
		t.Fatal("Retry should only reset the state of the failed source")
	}
	migrationSearchFinish(t, post, s)
	if len(started) != 1 || <-started != "2" || attempts.Load() != 2 || failed.state != searchOK || good.items[0] != item {
		t.Fatal("Retry the failed source only once and retain other results")
	}
}

func TestMigrationSearchSourceTimeout(t *testing.T) {
	oldTimeout := searchWaitFor
	searchWaitFor = 250 * time.Millisecond
	t.Cleanup(func() { searchWaitFor = oldTimeout })
	a, post := migrationSearchHarness(t, func(w http.ResponseWriter, r *http.Request, req migrationSearchRequest) bool {
		switch req.OperationName {
		case "Sources":
			io.WriteString(w, `{"data":{"sources":{"nodes":[{"id":"2"}]}}}`)
		case "FetchSourceManga":
			<-r.Context().Done()
		default:
			return false
		}
		return true
	})
	a.searchMigration(&manga{id: 1, source: "1"}, "作品", true)
	s := a.migrationSearch
	migrationSearchFinish(t, post, s)
	if len(s.hits) != 1 || s.hits[0].state != searchFail || !strings.Contains(s.hits[0].err(zh), "未响应") {
		t.Fatal("A single-source timeout should produce a retryable failure")
	}
}
