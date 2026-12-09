package main

import (
	"os"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func sourcePanelHarness(t *testing.T) (*harness, *sourcePage) {
	t.Helper()
	return sourcePanelHarnessWith(t, nil)
}

// filters 非空时换掉假图源的筛选项（面板等「顺序」出现，换的筛选里须有这一项）。
func sourcePanelHarnessWith(t *testing.T, filters []map[string]any) (*harness, *sourcePage) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	if filters != nil {
		h.fake.SetSourceFilters("1", filters)
	}
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.section = sectionBrowse
	h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
	p := h.a.browse.open
	h.until("图源作品", func() bool { return !p.loading && len(p.items) > 0 })
	h.click(zh.BrowseFilter())
	h.until("筛选面板", func() bool { return h.tt.HasText("顺序") })
	return h, p
}

func TestSourceFilterPanelEditsDraftAndApplies(t *testing.T) {
	h, p := sourcePanelHarness(t)
	for _, want := range []string{zh.BrowseFilterPanel("虚构图源"), "书名包含", "仅书库", "已完结", "编号", "更多", "编号条件", "三的倍数"} {
		if !h.tt.HasText(want) {
			t.Fatalf("面板里没有 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	h.click(zh.BrowseTriStateNeutral("已完结"))
	h.until("包含", func() bool { return p.filters.draft["3"].tri == backend.TriInclude })
	h.click(zh.BrowseTriStateIncluded("已完结"))
	h.until("排除", func() bool { return p.filters.draft["3"].tri == backend.TriExclude })
	h.click(zh.BrowseTriStateExcluded("已完结"))
	h.until("取消", func() bool { return p.filters.draft["3"].tri == backend.TriIgnore })

	// 标题与输入框同名，坐标下移以点中输入框。
	r, _ := h.tt.Find("书名包含")
	h.tt.ClickAt(ui.Point{X: r.X + 40, Y: r.Y + r.H + 8 + 17})
	h.tt.Frame()
	typeKeys(h.tt, "雾")
	h.until("文字草稿", func() bool { return p.filters.draft["1"].text == "雾" })
	h.click(zh.BrowseFilterReset())
	h.until("重置", func() bool { return len(p.filters.draft) == 0 && !h.tt.HasText("雾") })

	h.click("偶数")
	h.click(zh.BrowseSortBy("编号"))
	h.until("排序草稿", func() bool { s := p.filters.draft["5"].sort; return s != nil && !s.Ascending })
	if len(p.filters.applied) != 0 {
		t.Fatal("没点显示结果就生效了")
	}
	h.click(zh.BrowseFilterShowResults())
	h.until("筛选结果", func() bool { return !p.filters.editing && !p.loading && p.page == 1 })
	if p.tab != 2 || len(p.filters.applied) != 2 || len(p.items) == 0 {
		t.Fatalf("筛选没有生效：tab %d，条件 %d 项，%d 部", p.tab, len(p.filters.applied), len(p.items))
	}
	for i, m := range p.items {
		if m.id%2 != 0 || i > 0 && p.items[i-1].id <= m.id {
			t.Fatalf("结果不是偶数降序：%d", m.id)
		}
	}
	if !h.tt.HasText(zh.BrowseFilterWithCount(2)) && !hasLabel(h, zh.BrowseFilterWithCount(2)) {
		t.Fatal("筛选按钮没标出设了几项")
	}
}

func TestSourceFilterPanelCloseDiscardsDraft(t *testing.T) {
	h, p := sourcePanelHarness(t)
	h.click("奇数")
	h.until("草稿", func() bool { return p.filters.draft["4"].index == 2 })
	// 面板覆盖原按钮，改用 Esc 关闭。
	h.tt.Key(0, ui.KeyEscape)
	h.until("关掉", func() bool { return !p.filters.editing })
	if len(p.filters.applied) != 0 || p.tab != 0 {
		t.Fatal("关掉面板却应用了草稿")
	}
	// 面板可能还在收起，按钮上盖着代它接点击的一块，按位置点
	r, ok := h.tt.Find(zh.BrowseFilter())
	if !ok {
		t.Fatal("找不到筛选按钮")
	}
	h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.until("重新打开", func() bool { return h.tt.HasText("顺序") })
	if _, ok := p.filters.draft["4"]; ok {
		t.Fatal("重新打开还留着上次没应用的草稿")
	}
}

// 选项多的单选收进下拉：在筛选面板里打开下拉选一项，面板不能跟着关掉，选的只进草稿。
func TestSourceFilterLongSelectIsPicker(t *testing.T) {
	h, p := sourcePanelHarnessWith(t, []map[string]any{
		{"__typename": "SelectFilter", "name": "题材", "values": []string{"全部", "热血", "恋爱", "悬疑", "日常", "科幻"}, "selectDefault": 0},
		{"__typename": "SortFilter", "name": "顺序", "values": []string{"编号"}, "sortDefault": nil},
	})
	if h.tt.HasText("悬疑") {
		t.Fatal("六个选项不该铺开成胶囊")
	}
	h.click(zh.SettingsPickerAria("题材", "全部"))
	h.until("下拉", func() bool { return h.tt.HasText("悬疑") })
	saveShot(t, h, "source-filter-select.png")
	h.click("悬疑")
	h.until("草稿", func() bool { return p.filters.draft["0"].index == 3 })
	h.tt.Advance(time.Second)
	if !p.filters.editing || !h.tt.HasText("顺序") {
		t.Fatal("在下拉里选了一项，筛选面板却关了")
	}
	if !hasLabel(h, zh.SettingsPickerAria("题材", "悬疑")) {
		t.Fatalf("下拉按钮没显示选中的值；界面文字 %q", h.tt.Texts())
	}
	if len(p.filters.applied) != 0 {
		t.Fatal("没点显示结果就生效了")
	}
}

func hasLabel(h *harness, label string) bool {
	_, ok := h.tt.Find(label)
	return ok
}

func TestSourceFilterPanelVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	h, _ := sourcePanelHarness(t)
	h.click(zh.BrowseTriStateNeutral("已完结"))
	h.click(zh.BrowseTriStateIncluded("已完结"))
	h.click("偶数")
	h.click(zh.BrowseSortBy("编号"))
	saveShot(t, h, "source-filters.png")
	h.tt.SetDark(true)
	saveShot(t, h, "source-filters-dark.png")
}

func TestSourceFilterPanelEnglish(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	p := &sourcePage{
		src:     source{id: "1", name: "Fictional Source"},
		filters: sourceFilterState{loaded: true, model: []sourceFilter{}},
	}
	h.a.browse = &browse{open: p}
	h.tt = newTester(func() {
		h.a.sourceFilterButton(p)
		h.a.sourceFilterPanel(p)
	})
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, want := range []string{"Filters", "This source has no filters.", "Reset", "Show results"} {
		if !h.tt.HasText(want) {
			t.Errorf("英文筛选面板缺少 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("reset-filters") {
		t.Errorf("界面显示了内部按钮标识；界面文字 %q", h.tt.Texts())
	}
}
