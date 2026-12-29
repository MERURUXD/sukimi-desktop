package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func sourceStateHarness(t *testing.T) (*harness, *sourcePage) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.conn = suwayomi.NewSession(h.url, backend.AuthNone, h.store, nil)
	p := &sourcePage{src: source{id: "1", name: "虚构图源", latest: true}}
	h.a.openSourceFilters(p)
	h.until("Source filter model", func() bool { return !p.filters.loading })
	if !p.filters.loaded || p.filters.err != nil {
		t.Fatalf("Loading source filters failed: %s", p.filters.err)
	}
	return h, p
}

func setTestSourceFilter(t *testing.T, p *sourcePage, path []int, v sourceFilterValue) {
	t.Helper()
	if err := p.setSourceFilter(path, v); err != nil {
		t.Fatal(err)
	}
}

func applyTestSourceFilters(t *testing.T, h *harness, p *sourcePage) {
	t.Helper()
	if err := h.a.applySourceFilters(p); err != nil {
		t.Fatal(err)
	}
	h.until("Filtered search complete", func() bool { return !p.loading })
	if p.err != nil {
		t.Fatal(p.err)
	}
}

func TestSourceFiltersApplyEmptyQueryAndKeepConditionsAcrossPages(t *testing.T) {
	h, p := sourceStateHarness(t)
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 1})
	setTestSourceFilter(t, p, []int{5}, sourceFilterValue{kind: sourceFilterSort, sort: &sourceSort{Index: 0, Ascending: false}})
	applyTestSourceFilters(t, h, p)
	if p.kind() != backend.Search || !p.searchActive || p.searched != "" || !slices.Contains(p.tabs(), zh.BrowseSearchResultsTab()) || p.page != 1 || len(p.items) == 0 || !p.more {
		t.Fatal("Empty-query filtering did not open paginated search results")
	}
	first := len(p.items)
	for p.more {
		h.a.loadSourcePage(p, false)
		h.until("next filtered page", func() bool { return !p.loading })
		if p.err != nil {
			t.Fatal(p.err)
		}
	}
	if len(p.items) <= first || p.page < 2 {
		t.Fatal("Filtered results were not paginated")
	}
	for i, m := range p.items {
		if m.id%2 != 0 || i > 0 && p.items[i-1].id <= m.id {
			t.Fatalf("Even-number or descending-order filter lost on page %d", m.id)
		}
	}
	p.tab = 0
	h.a.loadSourcePage(p, true)
	h.until("return to Popular", func() bool { return !p.loading })
	if p.items[0].id != 1 || p.page != 1 {
		t.Fatal("Popular retained filters or did not reset pagination")
	}
	p.tab = 1
	h.a.loadSourcePage(p, true)
	h.until("Latest", func() bool { return !p.loading })
	if !slices.ContainsFunc(p.items, func(m *manga) bool { return m.id%2 == 1 }) {
		t.Fatal("Latest still included the even-number filter")
	}
	p.tab = 2
	h.a.loadSourcePage(p, true)
	h.until("Return to filtered results", func() bool { return !p.loading })
	if p.items[0].id%2 != 0 {
		t.Fatal("Popular or Latest overwrote the applied filters")
	}
	requests := h.fake.Requests("FetchSourceManga")
	if p.more {
		h.a.loadSourcePage(p, false)
		h.a.loadSourcePage(p, false)
		h.until("Duplicate page entries merged", func() bool { return !p.loading })
		if h.fake.Requests("FetchSourceManga") != requests+1 {
			t.Fatal("The same page was fetched twice")
		}
	}
}

func TestSourceFiltersResetCancelApplyAndClearKeepQuery(t *testing.T) {
	h, p := sourceStateHarness(t)
	h.a.searchSource(p, "作品 61")
	h.until("keyword search", func() bool { return !p.loading })
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 1})
	applyTestSourceFilters(t, h, p)
	before := titles(p.items)
	h.a.openSourceFilters(p)
	p.resetSourceFilterDraft()
	if len(p.filters.applied) != 1 || !reflect.DeepEqual(before, titles(p.items)) {
		t.Fatal("Resetting the filter draft immediately affected the results")
	}
	p.cancelSourceFilters()
	h.a.openSourceFilters(p)
	if p.filters.draft["4"].index != 1 {
		t.Fatal("Cancel did not preserve the applied filters")
	}
	p.resetSourceFilterDraft()
	applyTestSourceFilters(t, h, p)
	if len(p.filters.applied) != 0 || p.searched != "作品 61" || p.page != 1 {
		t.Fatal("Applying defaults lost the query or page number")
	}
	for _, m := range p.items {
		if !strings.Contains(m.title, "作品 61") {
			t.Fatal("Clearing filters lost the query")
		}
	}
	h.a.openSourceFilters(p)
	setTestSourceFilter(t, p, []int{7, 1, 0}, sourceFilterValue{kind: sourceFilterCheckBox, checked: true})
	applyTestSourceFilters(t, h, p)
	for _, m := range p.items {
		if m.id%3 != 0 {
			t.Fatal("Nested filters did not take effect")
		}
	}
	h.a.clearSourceFilters(p)
	h.until("Applied filters cleared", func() bool { return !p.loading })
	if p.searched != "作品 61" || p.input != "作品 61" || len(p.filters.applied) != 0 || !slices.Contains(p.tabs(), zh.BrowseSearchResultsTab()) {
		t.Fatal("Clearing filters removed the query or search entry point")
	}
}

func TestSourceFiltersLoadFailurePreservesModelAndRetries(t *testing.T) {
	h, p := sourceStateHarness(t)
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 1})
	oldModel := p.filters.model
	h.fake.FailDownload("SourceFilters", 1)
	h.a.loadSourceFilters(p)
	h.until("Filter load failure", func() bool { return !p.filters.loading })
	if !p.filters.loaded || p.filters.err == nil || !reflect.DeepEqual(oldModel, p.filters.model) || p.filters.draft["4"].index != 1 {
		t.Fatal("The failed load cleared the old model or draft values")
	}
	if err := h.a.applySourceFilters(p); err == nil {
		t.Fatal("Filters could still be applied after a load failure")
	}
	h.a.loadSourceFilters(p)
	h.until("filter retry", func() bool { return !p.filters.loading })
	if !p.filters.loaded || p.filters.err != nil || p.filters.draft["4"].index != 1 {
		t.Fatal("Filters could not be reloaded or an unapplied draft was lost")
	}
	h.fake.SetSourceFilters("1", []map[string]any{})
	h.a.loadSourceFilters(p)
	h.until("valid empty filter", func() bool { return !p.filters.loading })
	if p.filters.err != nil || p.filters.model == nil || len(p.filters.model) != 0 {
		t.Fatal("A valid empty filter list failed to load")
	}
}

func TestSourceFiltersReloadPreservesDraftAndPrunesInvalidValues(t *testing.T) {
	h, p := sourceStateHarness(t)
	setTestSourceFilter(t, p, []int{1}, sourceFilterValue{kind: sourceFilterText, text: "未应用文本"})
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 1})
	var fields []map[string]any
	if err := json.Unmarshal([]byte(filterTestFields), &fields); err != nil {
		t.Fatal(err)
	}
	fields[4]["values"] = []string{"全部"}
	h.fake.SetSourceFilters("1", fields)
	h.a.loadSourceFilters(p)
	h.until("Filter structure updated", func() bool { return !p.filters.loading })
	if p.filters.err != nil || p.filters.draft["1"].text != "未应用文本" {
		t.Fatal("A still-valid draft was lost after the source update")
	}
	if _, exists := p.filters.draft["4"]; exists {
		t.Fatal("An out-of-range draft choice survived the source update")
	}
}

func TestSourceFiltersMalformedSourceAndTooDeepCannotApply(t *testing.T) {
	for _, body := range []string{`{"data":{"source":null}}`, `{"data":{"source":{"id":"其他图源","filters":[]}}}`} {
		t.Run(body, func(t *testing.T) {
			h, p := sourceStateHarness(t)
			extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
				if op != "SourceFilters" {
					return false
				}
				_, _ = io.WriteString(w, body)
				return true
			})
			h.a.loadSourceFilters(p)
			h.until("Malformed source response", func() bool { return !p.filters.loading })
			if p.filters.err == nil || len(p.filters.model) != 8 {
				t.Fatal("A malformed result overwrote the previous model")
			}
		})
	}
	h, p := sourceStateHarness(t)
	deep := map[string]any{"__typename": "TextFilter", "name": "末层", "textDefault": ""}
	for range 5 {
		deep = map[string]any{"__typename": "GroupFilter", "name": "过深", "filters": []map[string]any{deep}}
	}
	h.fake.SetSourceFilters("1", []map[string]any{deep})
	h.a.loadSourceFilters(p)
	h.until("filter depth limit", func() bool { return !p.filters.loading })
	requests := h.fake.Requests("FetchSourceManga")
	if err := h.a.applySourceFilters(p); err == nil || browseErrorText(zh, err) != zh.BrowseSourceFilterLoadIncomplete() {
		t.Fatal("Unexpanded groups at the deepest level were silently dropped")
	}
	if h.fake.Requests("FetchSourceManga") != requests {
		t.Fatal("A search was started with incomplete filters")
	}
}

func TestSourceOldPageCannotOverrideNewFilterConditions(t *testing.T) {
	h, p := sourceStateHarness(t)
	posted := countPostedResults(h)
	ready, release := gateDownloadResponse(t, h, "FetchSourceManga")
	h.a.searchSource(p, "作品 60")
	waitGatedResponse(t, ready)
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 2})
	applyTestSourceFilters(t, h, p)
	before := titles(p.items)
	close(release)
	h.until("old search result arrives", func() bool { return *posted >= 2 })
	if !reflect.DeepEqual(before, titles(p.items)) || p.page != 1 || p.err != nil {
		t.Fatal("A stale search response overwrote the newly filtered results")
	}
	for _, m := range p.items {
		if m.id%2 != 1 {
			t.Fatal("A stale page contaminated the new filtered results")
		}
	}
}

func TestSourceRequestsCaptureQueryAndFilterValues(t *testing.T) {
	h, p := sourceStateHarness(t)
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 1})
	applyTestSourceFilters(t, h, p)
	requests := make(chan map[string]any, 1)
	extensionProxy(h, func(op string, vars map[string]any, _ http.ResponseWriter) bool {
		if op == "FetchSourceManga" {
			requests <- vars
		}
		return false
	})
	h.a.searchSource(p, "作品 60")
	p.searched = "后来编辑"
	p.filters.applied["4/select"] = "2"
	h.until("Request with captured state complete", func() bool { return !p.loading })
	vars := <-requests
	filters := vars["filters"].([]any)
	if vars["query"] != "作品 60" || filters[0].(map[string]any)["selectState"] != float64(1) {
		t.Fatal("The background request read live edits instead of its snapshot")
	}
	for _, m := range p.items {
		if m.id%2 != 0 || !strings.Contains(m.title, "作品 60") {
			t.Fatal("The captured request state was not used")
		}
	}
}

func TestSourcePageFailureRetryAndMalformedPayload(t *testing.T) {
	for _, payload := range []string{"null", `{"hasNextPage":false,"mangas":null}`} {
		t.Run(payload, func(t *testing.T) {
			h, p := sourceStateHarness(t)
			var malformed atomic.Bool
			malformed.Store(true)
			extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
				if op != "FetchSourceManga" || !malformed.Load() {
					return false
				}
				_, _ = io.WriteString(w, `{"data":{"fetchSourceManga":`+payload+`}}`)
				return true
			})
			h.a.searchSource(p, "不存在的虚构作品")
			h.until("Invalid paginated response", func() bool { return !p.loading })
			if p.err == nil || p.page != 0 {
				t.Fatal("An invalid paginated response was accepted")
			}
			malformed.Store(false)
			h.a.loadSourcePage(p, false)
			h.until("Retry with a valid empty page", func() bool { return !p.loading })
			if p.err != nil || p.page != 1 || len(p.items) != 0 || p.more {
				t.Fatal("Could not retry a valid empty result")
			}
		})
	}
	h, p := sourceStateHarness(t)
	h.a.loadSourcePage(p, true)
	h.until("first Popular page", func() bool { return !p.loading })
	before := titles(p.items)
	h.fake.FailDownload("FetchSourceManga", 1)
	h.a.loadSourcePage(p, false)
	h.until("second page failed", func() bool { return !p.loading })
	if p.err == nil || p.page != 1 || !reflect.DeepEqual(before, titles(p.items)) {
		t.Fatal("A next-page failure corrupted results already shown")
	}
	h.a.loadSourcePage(p, false)
	h.until("second page retry", func() bool { return !p.loading })
	if p.err != nil || p.page != 2 || len(p.items) != 2*apitest.SourcePageSize {
		t.Fatal("Retrying the next page failed or lost results")
	}
}

func TestSourcePageEnglishChrome(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	p := &sourcePage{
		src:   source{id: "1", name: "Fictional Source", lang: "ja", version: "1.2.3", latest: true},
		page:  1,
		cols:  3,
		items: []*manga{{id: 1, title: "Fictional Title"}},
		inLib: map[int]bool{},
	}
	h.a.browse = &browse{open: p}
	h.tt = newTester(func() {
		h.a.sourceView(p)
		h.a.sourceBar(p)
	})
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, want := range []string{
		"Popular", "Latest", "Search in Fictional Source", "Filters",
		"Source settings", "Fictional Title", "Japanese · v1.2.3",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("The English source page is missing %q; UI text: %q", want, h.tt.Texts())
		}
	}
}

func TestCanceledSourceDropsQueuedResponse(t *testing.T) {
	conn := &pinBrowseFuncConn{browse: func(context.Context, backend.BrowseQuery) (backend.Page[backend.Manga], error) {
		return backend.Page[backend.Manga]{Items: []backend.Manga{{ID: 123, Title: "虚构作品"}}}, nil
	}}
	a, drain := newQueuedPinTestApp(t, conn)
	p := &sourcePage{src: source{id: "1"}}
	a.loadSourcePage(p, true)
	p.cancelRequest()
	drain(1)
	if p.loading || p.page != 0 || len(p.items) != 0 || p.err != nil {
		t.Fatal("canceled source accepted a late result")
	}
}
