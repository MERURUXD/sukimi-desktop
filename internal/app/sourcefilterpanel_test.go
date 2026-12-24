package app

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func sourcePanelHarness(t *testing.T) (*harness, *sourcePage) {
	t.Helper()
	return sourcePanelHarnessWith(t, nil)
}

// When nonempty, filters overrides the fake source's filters. Include the Sort item because the panel waits for it.
func sourcePanelHarnessWith(t *testing.T, filters []map[string]any) (*harness, *sourcePage) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	if filters != nil {
		h.fake.SetSourceFilters("1", filters)
	}
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.section = sectionBrowse
	h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
	p := h.a.browse.open
	h.until("source manga", func() bool { return !p.loading && len(p.items) > 0 })
	h.click(zh.BrowseFilter())
	h.until("filter panel", func() bool { return h.tt.HasText("顺序") })
	return h, p
}

func TestSourceFilterPanelEditsDraftAndApplies(t *testing.T) {
	h, p := sourcePanelHarness(t)
	for _, want := range []string{zh.BrowseFilterPanel("虚构图源"), "书名包含", "仅书库", "已完结", "编号", "更多"} {
		if !h.tt.HasText(want) {
			t.Fatalf("The panel is missing %q; UI text: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("三的倍数") {
		t.Fatal("Grouped filters belong in a subpanel, not on the top level")
	}
	h.click(zh.BrowseTriStateNeutral("已完结"))
	h.until("include", func() bool { return p.filters.draft["3"].tri == backend.TriInclude })
	h.click(zh.BrowseTriStateIncluded("已完结"))
	h.until("exclude", func() bool { return p.filters.draft["3"].tri == backend.TriExclude })
	h.click(zh.BrowseTriStateExcluded("已完结"))
	h.until("cancellation", func() bool { return p.filters.draft["3"].tri == backend.TriIgnore })

	h.click("书名包含")
	typeKeys(h.tt, "雾")
	h.until("draft text", func() bool { return p.filters.draft["1"].text == "雾" })
	h.click(zh.BrowseFilterReset())
	h.until("reset", func() bool { return len(p.filters.draft) == 0 && !h.tt.HasText("雾") })

	h.click("偶数")
	h.click(zh.FilterOpenRow("顺序", zh.BrowseFilterAny()))
	h.click(zh.BrowseSortBy("编号"))
	h.until("draft sort order", func() bool { s := p.filters.draft["5"].sort; return s != nil && !s.Ascending })
	// Click the selected item again to switch ascending and descending order.
	h.click(zh.BrowseSortActive("编号", zh.BrowseSortDescending()))
	h.until("ascending order", func() bool { s := p.filters.draft["5"].sort; return s != nil && s.Ascending })
	h.click(zh.BrowseSortActive("编号", zh.BrowseSortAscending()))
	h.until("descending order", func() bool { s := p.filters.draft["5"].sort; return s != nil && !s.Ascending })
	h.click(zh.FilterBack())
	h.until("return to the first level", func() bool { return hasLabel(h, zh.FilterOpenRow("顺序", "编号 ↓")) })
	if len(p.filters.applied) != 0 {
		t.Fatal("The filters took effect before clicking Show Results")
	}
	h.click(zh.BrowseFilterShowResults())
	h.until("filtered results", func() bool { return !p.filters.editing && !p.loading && p.page == 1 })
	if p.tab != 2 || len(p.filters.applied) != 2 || len(p.items) == 0 {
		t.Fatalf("Filters did not take effect: tab %d, %d conditions, %d titles", p.tab, len(p.filters.applied), len(p.items))
	}
	for i, m := range p.items {
		if m.id%2 != 0 || i > 0 && p.items[i-1].id <= m.id {
			t.Fatalf("Results are not even-numbered and descending: %d", m.id)
		}
	}
	if !h.tt.HasText(zh.BrowseFilterWithCount(2)) && !hasLabel(h, zh.BrowseFilterWithCount(2)) {
		t.Fatal("Filter button did not show the number of applied filters")
	}
}

func TestSourceFilterPanelCloseDiscardsDraft(t *testing.T) {
	h, p := sourcePanelHarness(t)
	h.click("奇数")
	h.until("draft", func() bool { return p.filters.draft["4"].index == 2 })
	// The panel covers the original button; close it with Esc instead.
	h.tt.Key(0, ui.KeyEscape)
	h.until("closed state", func() bool { return !p.filters.editing })
	if len(p.filters.applied) != 0 || p.tab != 0 {
		t.Fatal("Closing the panel applied the draft")
	}
	// The panel may still be closing, with a proxy over the button handling clicks, so click by position.
	r, ok := h.tt.Find(zh.BrowseFilter())
	if !ok {
		t.Fatal("Could not find the filter button")
	}
	h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.until("reopened", func() bool { return h.tt.HasText("顺序") })
	if _, ok := p.filters.draft["4"]; ok {
		t.Fatal("Reopening the panel retained its previous unapplied draft")
	}
}

// A single-choice filter with many options uses a dropdown. Selecting an option must leave the filter panel open and update only its draft.
func TestSourceFilterLongSelectIsPicker(t *testing.T) {
	h, p := sourcePanelHarnessWith(t, []map[string]any{
		{"__typename": "SelectFilter", "name": "题材", "values": []string{"全部", "热血", "恋爱", "悬疑", "日常", "科幻"}, "selectDefault": 0},
		{"__typename": "SortFilter", "name": "顺序", "values": []string{"编号"}, "sortDefault": nil},
	})
	if h.tt.HasText("悬疑") {
		t.Fatal("Six choices should not be laid out as chips")
	}
	h.click(zh.FilterOpenRow("题材", "全部"))
	h.until("second level", func() bool { return h.tt.HasText("悬疑") })
	h.click("悬疑")
	h.until("draft", func() bool { return p.filters.draft["0"].index == 3 })
	h.tt.Advance(time.Second)
	if !p.filters.editing || !h.tt.HasText("顺序") {
		t.Fatal("Choosing an item in the subpanel closed the filter panel")
	}
	if !hasLabel(h, zh.FilterOpenRow("题材", "悬疑")) {
		t.Fatalf("Choosing an item did not return to the top level or the selected value was missing there; UI text: %q", h.tt.Texts())
	}
	if len(p.filters.applied) != 0 {
		t.Fatal("The filters took effect before clicking Show Results")
	}
	h.click(zh.FilterOpenRow("题材", "悬疑"))
	saveShot(t, h, "source-filter-select.png")
}

// Enter a group, then a nested group. Esc and Back each pop only one level without closing the panel.
func TestSourceFilterGroupDrillsAndClears(t *testing.T) {
	h, p := sourcePanelHarness(t)
	h.click(zh.FilterOpenRow("更多", zh.BrowseFilterAny()))
	h.until("More", func() bool { return h.tt.HasText("另一个关键词") })
	h.click(zh.FilterOpenRow("编号条件", zh.BrowseFilterAny()))
	h.until("number criterion", func() bool { return h.tt.HasText("三的倍数") })
	h.click("三的倍数")
	h.until("selection checked", func() bool { return p.filters.draft["7.1.0"].checked })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to More", func() bool { return hasLabel(h, zh.FilterOpenRow("编号条件", "三的倍数")) })
	if !p.filters.editing {
		t.Fatal("Esc in the subpanel closed the entire panel")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to the first level", func() bool { return hasLabel(h, zh.FilterOpenRow("更多", "三的倍数")) })
	h.click(zh.FilterOpenRow("更多", "三的倍数"))
	h.click(zh.FilterClearGroup("更多"))
	h.until("cleared", func() bool { _, ok := p.filters.draft["7.1.0"]; return !ok })
	h.click(zh.FilterBack())
	h.until("first level", func() bool { return hasLabel(h, zh.FilterOpenRow("更多", zh.BrowseFilterAny())) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("closed state", func() bool { return !p.filters.editing })
}

// Changing a tri-state option from the source's default Include to Any still counts as an edit: show it in the group summary and allow clearing it inside the group.
func TestSourceFilterGroupNeutralOverrideCounts(t *testing.T) {
	h, p := sourcePanelHarnessWith(t, []map[string]any{
		{"__typename": "GroupFilter", "name": "题材", "filters": []map[string]any{
			{"__typename": "TriStateFilter", "name": "热血", "triStateDefault": "INCLUDE"},
		}},
		{"__typename": "SortFilter", "name": "顺序", "values": []string{"编号"}, "sortDefault": nil},
	})
	h.click(zh.FilterOpenRow("题材", zh.BrowseFilterAny()))
	h.click(zh.BrowseTriStateIncluded("热血"))
	h.click(zh.BrowseTriStateExcluded("热血"))
	h.until("reset to no limit", func() bool { v, ok := p.filters.draft["0.0"]; return ok && v.tri == backend.TriIgnore })
	if !hasLabel(h, zh.FilterClearGroup("题材")) {
		t.Fatal("Restoring Any did not clear the subpanel's active state")
	}
	h.click(zh.FilterBack())
	h.until("first level", func() bool { return hasLabel(h, zh.FilterOpenRow("题材", zh.FilterValueNeutral("热血"))) })
	h.click(zh.FilterOpenRow("题材", zh.FilterValueNeutral("热血")))
	h.click(zh.FilterClearGroup("题材"))
	h.until("cleared", func() bool { _, ok := p.filters.draft["0.0"]; return !ok })
}

func hasLabel(h *harness, label string) bool {
	_, ok := h.tt.Find(label)
	return ok
}

func TestSourceFilterPanelVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h, _ := sourcePanelHarness(t)
	h.click(zh.BrowseTriStateNeutral("已完结"))
	h.click(zh.BrowseTriStateIncluded("已完结"))
	h.click("偶数")
	saveShot(t, h, "source-filters.png")
	h.click(zh.FilterOpenRow("更多", zh.BrowseFilterAny()))
	h.tt.Advance(time.Second)
	saveShot(t, h, "source-filters-group.png")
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
			t.Errorf("The English filter panel is missing %q; UI text: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("reset-filters") {
		t.Errorf("The UI exposed an internal button identifier; UI text: %q", h.tt.Texts())
	}
}

const (
	testFilterErrShort = "upstream unavailable"
	testFilterErrLong  = `Post "https://example.invalid/api/graphql": context deadline exceeded while waiting for upstream source filter schema from fictional-gateway-node-01 (Client.Timeout exceeded while awaiting headers)`
)

func testFilterErrVeryLong() string {
	var b strings.Builder
	b.WriteString(testFilterErrLong)
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&b, " | attempt %d failed: dial tcp 198.51.100.%d:443: i/o timeout while fetching filter group metadata from fictional mirror", i, i)
	}
	return b.String()
}

func openSourceFilterErrorHarness(t *testing.T, errMsg string) (*harness, *sourcePage, *string) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	activeErr := errMsg
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "SourceFilters" || activeErr == "" {
			return false
		}
		payload, _ := json.Marshal(map[string]any{
			"errors": []map[string]any{{"message": activeErr}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
		return true
	})
	h.a.section = sectionBrowse
	h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
	p := h.a.browse.open
	h.until("source manga", func() bool { return !p.loading && len(p.items) > 0 })
	return h, p, &activeErr
}

func TestSourceFilterPanelErrorRetryVisible(t *testing.T) {
	viewports := []struct {
		name   string
		w, h   float32
		dark   bool
		locale string
	}{
		{name: "860x720-light-zh", w: 860, h: 720, dark: false, locale: "zh-Hans"},
		{name: "860x720-light-en", w: 860, h: 720, dark: false, locale: "en"},
		{name: "1100x720-dark-zh", w: 1100, h: 720, dark: true, locale: "zh-Hans"},
		{name: "1100x720-dark-en", w: 1100, h: 720, dark: true, locale: "en"},
	}
	errCases := []struct {
		name string
		msg  string
	}{
		{name: "short", msg: testFilterErrShort},
		{name: "long", msg: testFilterErrLong},
		{name: "very-long", msg: testFilterErrVeryLong()},
	}

	h, p, activeErr := openSourceFilterErrorHarness(t, testFilterErrShort)
	h.click(zh.BrowseFilter())
	h.until("initial filter error", func() bool { return !p.filters.loading && p.filters.err != nil })

	for _, vp := range viewports {
		h.tt.Resize(vp.w, vp.h)
		h.tt.SetDark(vp.dark)
		h.tt.SetLocale(vp.locale)
		h.tt.Frame()
		m := locales.In(vp.locale)
		panelLabel := m.BrowseFilterPanel("虚构图源")
		retryLabel := m.CommonRetry()
		maxH := filterBodyMaxHeight(ui.Size{Width: vp.w, Height: vp.h})

		for _, ec := range errCases {
			*activeErr = ec.msg
			beforeGen := p.filters.gen
			h.a.loadSourceFilters(p)
			h.until("filter error loaded", func() bool { return p.filters.gen > beforeGen && !p.filters.loading && p.filters.err != nil })
			h.settle()

			panelRect, ok := h.tt.Find(panelLabel)
			if !ok {
				t.Fatalf("%s/%s: filter panel %q not found", vp.name, ec.name, panelLabel)
			}
			retryRect, ok := h.tt.Find(retryLabel)
			if !ok {
				t.Fatalf("%s/%s: retry button %q not found", vp.name, ec.name, retryLabel)
			}
			if math.Abs(float64(retryRect.H-32)) > 0.5 {
				t.Errorf("%s/%s: retry button height = %.2f, want 32 (panel=%+v retry=%+v)", vp.name, ec.name, retryRect.H, panelRect, retryRect)
			}
			if retryRect.W <= 0 ||
				retryRect.X < panelRect.X-0.5 ||
				retryRect.Y < panelRect.Y-0.5 ||
				retryRect.X+retryRect.W > panelRect.X+panelRect.W+0.5 ||
				retryRect.Y+retryRect.H > panelRect.Y+panelRect.H+0.5 {
				t.Errorf("%s/%s: retry button %+v is clipped outside panel %+v", vp.name, ec.name, retryRect, panelRect)
			}
			if panelRect.H > maxH+1 {
				t.Errorf("%s/%s: panel height %.2f exceeds filterBodyMaxHeight %.2f", vp.name, ec.name, panelRect.H, maxH)
			}
			if panelRect.Y+panelRect.H > vp.h+1 {
				t.Errorf("%s/%s: panel bottom %.2f exceeds viewport height %.2f", vp.name, ec.name, panelRect.Y+panelRect.H, vp.h)
			}
			// Verify clicking Retry triggers a new loadSourceFilters request.
			prevGen := p.filters.gen
			if err := h.tt.Click(retryLabel); err != nil {
				t.Errorf("%s/%s: clicking retry failed: %v", vp.name, ec.name, err)
				continue
			}
			h.until("retry re-triggered", func() bool { return p.filters.gen > prevGen && !p.filters.loading })
		}
	}

	// Verify Retry recovers cleanly when the server succeeds.
	*activeErr = ""
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	if err := h.tt.Click(zh.CommonRetry()); err != nil {
		t.Fatalf("clicking retry for recovery failed: %v", err)
	}
	h.until("recovered filters", func() bool {
		return p.filters.loaded && !p.filters.loading && p.filters.err == nil && h.tt.HasText("顺序")
	})
}

func TestSourceFilterPanelErrorScrollPreservedOnTouch(t *testing.T) {
	h, p, activeErr := openSourceFilterErrorHarness(t, testFilterErrVeryLong())
	h.tt.Resize(860, 720)
	h.click(zh.BrowseFilter())
	h.until("very long filter error", func() bool { return !p.filters.loading && p.filters.err != nil })
	h.settle()

	errText := p.filters.err(zh)
	panelRect, ok := h.tt.Find(zh.BrowseFilterPanel("虚构图源"))
	if !ok {
		t.Fatalf("filter panel not found")
	}
	retryRect, ok := h.tt.Find(zh.CommonRetry())
	if !ok {
		t.Fatalf("retry button not found")
	}
	beforeRect, ok := h.tt.Find(errText)
	if !ok {
		t.Fatalf("error text not found")
	}

	scrollAt := ui.Point{X: panelRect.X + panelRect.W/2, Y: (panelRect.Y + retryRect.Y) / 2}
	h.tt.Scroll(scrollAt, 0, 120)
	h.tt.Frame()

	scrolledRect, ok := h.tt.Find(errText)
	if !ok {
		t.Fatalf("error text not found after scroll")
	}
	if scrolledRect.Y >= beforeRect.Y-10 {
		t.Fatalf("error text did not scroll down: beforeY=%.2f scrolledY=%.2f", beforeRect.Y, scrolledRect.Y)
	}

	// Unrelated refreshes (e.g. cover arrival or toast dismissal) must not rebuild the scroll view.
	touch()
	h.tt.Frame()
	afterTouchRect, ok := h.tt.Find(errText)
	if !ok {
		t.Fatalf("error text not found after unrelated touch")
	}
	if math.Abs(float64(afterTouchRect.Y-scrolledRect.Y)) > 0.5 {
		t.Errorf("unrelated touch reset error scroll position: scrolledY=%.2f afterTouchY=%.2f (beforeY=%.2f)", scrolledRect.Y, afterTouchRect.Y, beforeRect.Y)
	}

	// Updating to a new error message must still rebuild and render the new text.
	*activeErr = testFilterErrShort
	beforeGen := p.filters.gen
	h.a.loadSourceFilters(p)
	h.until("updated filter error", func() bool { return p.filters.gen > beforeGen && !p.filters.loading && p.filters.err != nil })
	h.settle()
	if !h.tt.HasText(p.filters.err(zh)) {
		t.Errorf("updated error text %q not rendered", p.filters.err(zh))
	}
}

func TestSourceFilterPanelErrorShots(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	prefix := os.Getenv("SUKIMI_SHOT_PREFIX")
	if prefix == "" {
		prefix = "source-filter-error"
	}
	h, p, _ := openSourceFilterErrorHarness(t, testFilterErrLong)
	h.click(zh.BrowseFilter())
	h.until("long filter error", func() bool { return !p.filters.loading && p.filters.err != nil })

	shots := []struct {
		name   string
		w, h   float32
		dark   bool
		locale string
	}{
		{name: "860x720-light-zh", w: 860, h: 720, dark: false, locale: "zh-Hans"},
		{name: "860x720-light-en", w: 860, h: 720, dark: false, locale: "en"},
		{name: "1100x720-dark-zh", w: 1100, h: 720, dark: true, locale: "zh-Hans"},
		{name: "1100x720-dark-en", w: 1100, h: 720, dark: true, locale: "en"},
	}
	for _, sc := range shots {
		h.tt.Resize(sc.w, sc.h)
		h.tt.SetDark(sc.dark)
		h.tt.SetLocale(sc.locale)
		h.tt.Frame()
		saveShot(t, h, fmt.Sprintf("%s-%s.png", prefix, sc.name))
	}
}
