package main

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func sourceStateHarness(t *testing.T) (*harness, *sourcePage) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.a.conn = api.NewSession(h.url, backend.AuthNone, h.store, nil)
	p := &sourcePage{src: source{id: "1", name: "虚构图源", latest: true}}
	h.a.openSourceFilters(p)
	h.until("图源筛选模型", func() bool { return !p.filters.loading })
	if !p.filters.loaded || p.filters.err != "" {
		t.Fatalf("载入筛选失败 %s", p.filters.err)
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
	h.until("筛选搜索完成", func() bool { return !p.loading })
	if p.err != "" {
		t.Fatal(p.err)
	}
}

func TestSourceFiltersApplyEmptyQueryAndKeepConditionsAcrossPages(t *testing.T) {
	h, p := sourceStateHarness(t)
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 1})
	setTestSourceFilter(t, p, []int{5}, sourceFilterValue{kind: sourceFilterSort, sort: &api.SortSelectionInput{Index: 0, Ascending: false}})
	applyTestSourceFilters(t, h, p)
	if p.kind() != api.FetchSourceMangaTypeSearch || !p.searchActive || p.searched != "" || !slices.Contains(p.tabs(), zh.BrowseSearchResultsTab()) || p.page != 1 || len(p.items) == 0 || !p.more {
		t.Fatal("空关键词筛选没有进入可分页的搜索结果")
	}
	first := len(p.items)
	for p.more {
		h.a.loadSourcePage(p, false)
		h.until("筛选下一页", func() bool { return !p.loading })
		if p.err != "" {
			t.Fatal(p.err)
		}
	}
	if len(p.items) <= first || p.page < 2 {
		t.Fatal("筛选结果没有分页")
	}
	for i, m := range p.items {
		if m.id%2 != 0 || i > 0 && p.items[i-1].id <= m.id {
			t.Fatalf("跨页丢失偶数或降序条件 %d", m.id)
		}
	}
	p.tab = 0
	h.a.loadSourcePage(p, true)
	h.until("回到热门", func() bool { return !p.loading })
	if p.items[0].id != 1 || p.page != 1 {
		t.Fatal("热门仍携带筛选或未重置分页")
	}
	p.tab = 1
	h.a.loadSourcePage(p, true)
	h.until("最新", func() bool { return !p.loading })
	if !slices.ContainsFunc(p.items, func(m *manga) bool { return m.id%2 == 1 }) {
		t.Fatal("最新仍携带偶数筛选")
	}
	p.tab = 2
	h.a.loadSourcePage(p, true)
	h.until("返回筛选结果", func() bool { return !p.loading })
	if p.items[0].id%2 != 0 {
		t.Fatal("热门和最新覆盖了已应用条件")
	}
	requests := h.fake.Requests("FetchSourceManga")
	if p.more {
		h.a.loadSourcePage(p, false)
		h.a.loadSourcePage(p, false)
		h.until("重复翻页合并", func() bool { return !p.loading })
		if h.fake.Requests("FetchSourceManga") != requests+1 {
			t.Fatal("重复取同一页")
		}
	}
}

func TestSourceFiltersResetCancelApplyAndClearKeepQuery(t *testing.T) {
	h, p := sourceStateHarness(t)
	h.a.searchSource(p, "作品 61")
	h.until("关键词搜索", func() bool { return !p.loading })
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 1})
	applyTestSourceFilters(t, h, p)
	before := titles(p.items)
	h.a.openSourceFilters(p)
	p.resetSourceFilterDraft()
	if len(p.filters.applied) != 1 || !reflect.DeepEqual(before, titles(p.items)) {
		t.Fatal("重置草稿立即影响了结果")
	}
	p.cancelSourceFilters()
	h.a.openSourceFilters(p)
	if p.filters.draft["4"].index != 1 {
		t.Fatal("取消未保留应用条件")
	}
	p.resetSourceFilterDraft()
	applyTestSourceFilters(t, h, p)
	if len(p.filters.applied) != 0 || p.searched != "作品 61" || p.page != 1 {
		t.Fatal("应用默认值丢失关键词或页码")
	}
	for _, m := range p.items {
		if !strings.Contains(m.title, "作品 61") {
			t.Fatal("清筛选后失去关键词")
		}
	}
	h.a.openSourceFilters(p)
	setTestSourceFilter(t, p, []int{7, 1, 0}, sourceFilterValue{kind: sourceFilterCheckBox, checked: true})
	applyTestSourceFilters(t, h, p)
	for _, m := range p.items {
		if m.id%3 != 0 {
			t.Fatal("嵌套条件没有生效")
		}
	}
	h.a.clearSourceFilters(p)
	h.until("清空应用条件", func() bool { return !p.loading })
	if p.searched != "作品 61" || p.input != "作品 61" || len(p.filters.applied) != 0 || !slices.Contains(p.tabs(), zh.BrowseSearchResultsTab()) {
		t.Fatal("清空过滤丢失关键词或搜索入口")
	}
}

func TestSourceFiltersLoadFailurePreservesModelAndRetries(t *testing.T) {
	h, p := sourceStateHarness(t)
	setTestSourceFilter(t, p, []int{4}, sourceFilterValue{kind: sourceFilterSelect, index: 1})
	oldModel := p.filters.model
	h.fake.FailDownload("SourceFilters", 1)
	h.a.loadSourceFilters(p)
	h.until("筛选载入失败", func() bool { return !p.filters.loading })
	if !p.filters.loaded || p.filters.err == "" || !reflect.DeepEqual(oldModel, p.filters.model) || p.filters.draft["4"].index != 1 {
		t.Fatal("加载失败清除了旧模型或编辑值")
	}
	if err := h.a.applySourceFilters(p); err == nil {
		t.Fatal("载入失败仍能应用")
	}
	h.a.loadSourceFilters(p)
	h.until("筛选重试", func() bool { return !p.filters.loading })
	if !p.filters.loaded || p.filters.err != "" || p.filters.draft["4"].index != 1 {
		t.Fatal("筛选不能重试或丢失了未应用草稿")
	}
	h.fake.SetSourceFilters("1", []map[string]any{})
	h.a.loadSourceFilters(p)
	h.until("合法空筛选", func() bool { return !p.filters.loading })
	if p.filters.err != "" || p.filters.model == nil || len(p.filters.model) != 0 {
		t.Fatal("合法空筛选载入失败")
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
	h.until("筛选结构更新", func() bool { return !p.filters.loading })
	if p.filters.err != "" || p.filters.draft["1"].text != "未应用文本" {
		t.Fatal("图源更新后丢失了仍有效的草稿")
	}
	if _, exists := p.filters.draft["4"]; exists {
		t.Fatal("图源更新后保留了越界的草稿选项")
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
			h.until("异常图源响应", func() bool { return !p.filters.loading })
			if p.filters.err == "" || len(p.filters.model) != 8 {
				t.Fatal("异常结果覆盖了旧模型")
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
	h.until("过深筛选", func() bool { return !p.filters.loading })
	requests := h.fake.Requests("FetchSourceManga")
	if err := h.a.applySourceFilters(p); err == nil || !strings.Contains(err.Error(), "未载入") {
		t.Fatal("未展开的末层分组被静默丢弃")
	}
	if h.fake.Requests("FetchSourceManga") != requests {
		t.Fatal("不完整筛选仍然发起搜索")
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
	h.until("旧搜索到达", func() bool { return *posted >= 2 })
	if !reflect.DeepEqual(before, titles(p.items)) || p.page != 1 || p.err != "" {
		t.Fatal("旧搜索响应覆盖新筛选结果")
	}
	for _, m := range p.items {
		if m.id%2 != 1 {
			t.Fatal("新条件被旧页污染")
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
	*p.filters.applied[0].SelectState = 2
	h.until("快照请求完成", func() bool { return !p.loading })
	vars := <-requests
	filters := vars["filters"].([]any)
	if vars["query"] != "作品 60" || filters[0].(map[string]any)["selectState"] != float64(1) {
		t.Fatal("后台请求读到了编辑中的状态")
	}
	for _, m := range p.items {
		if m.id%2 != 0 || !strings.Contains(m.title, "作品 60") {
			t.Fatal("请求快照没有生效")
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
			h.until("无效分页响应", func() bool { return !p.loading })
			if p.err == "" || p.page != 0 {
				t.Fatal("无效分页响应被接受")
			}
			malformed.Store(false)
			h.a.loadSourcePage(p, false)
			h.until("合法空页重试", func() bool { return !p.loading })
			if p.err != "" || p.page != 1 || len(p.items) != 0 || p.more {
				t.Fatal("合法空结果无法重试")
			}
		})
	}
	h, p := sourceStateHarness(t)
	h.a.loadSourcePage(p, true)
	h.until("热门第一页", func() bool { return !p.loading })
	before := titles(p.items)
	h.fake.FailDownload("FetchSourceManga", 1)
	h.a.loadSourcePage(p, false)
	h.until("第二页失败", func() bool { return !p.loading })
	if p.err == "" || p.page != 1 || !reflect.DeepEqual(before, titles(p.items)) {
		t.Fatal("下一页失败损坏已显示的结果")
	}
	h.a.loadSourcePage(p, false)
	h.until("第二页重试", func() bool { return !p.loading })
	if p.err != "" || p.page != 2 || len(p.items) != 2*apitest.SourcePageSize {
		t.Fatal("下一页重试失败或丢失结果")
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
	h.tt = newTester(func(c *ui.Context) {
		h.a.sourceView(c, p)
		h.a.sourceBar(c, p)
	})
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, want := range []string{
		"Popular", "Latest", "Search in Fictional Source", "Filters",
		"Source settings", "Fictional Title", "Japanese · v1.2.3",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("英文图源页缺少 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
}
