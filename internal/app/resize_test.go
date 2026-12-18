package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// layoutOf waits for the view to settle and returns the name and bounds of every visible element.
func layoutOf(h *harness) []string {
	settled := func() bool {
		if h.a.inflight.Load() != 0 {
			return false
		}
		// Source icons use the cover workers, which don't count as inflight
		// calls. Wait before taking either baseline so fallback letters
		// aren't compared to icons that arrived in the meantime.
		for _, icon := range h.a.icons {
			if icon.requested && h.a.coverLoading(icon) {
				return false
			}
		}
		return true
	}
	var prev []string
	for range 40 {
		h.until("settled background tasks and source icons", settled)
		h.settle()
		now := shownLayout(h)
		if slices.Equal(prev, now) && settled() {
			break
		}
		prev = now
	}
	return prev
}

// resized advances frames after resizing without running background callbacks. Resizing itself must suffice,
// rather than relying on an unrelated state change to rebuild the view.
func resized(h *harness, w, ht float32) []string {
	h.tt.Resize(w, ht)
	for range 12 {
		h.tt.Advance(50 * time.Millisecond)
	}
	return shownLayout(h)
}

func shownLayout(h *harness) []string {
	var out []string
	for _, n := range h.tt.AccessAll() {
		if n.Bounds.W > 0 && n.Bounds.H > 0 {
			out = append(out, fmt.Sprintf("%v %q %.0f,%.0f %.0f×%.0f", n.Role, n.Name, n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H))
		}
	}
	slices.Sort(out)
	return out
}

func layoutDiff(got, want []string) string {
	count := map[string]int{}
	for _, s := range got {
		count[s]++
	}
	for _, s := range want {
		count[s]--
	}
	var stale, missing []string
	for s, n := range count {
		if n > 0 {
			stale = append(stale, s)
		} else if n < 0 {
			missing = append(missing, s)
		}
	}
	if len(stale)+len(missing) == 0 {
		return ""
	}
	slices.Sort(stale)
	slices.Sort(missing)
	cut := func(s []string) string { return strings.Join(s[:min(5, len(s))], "\n      ") }
	return fmt.Sprintf("缩放后多出 %d 个：\n      %s\n    应有而没有 %d 个：\n      %s", len(stale), cut(stale), len(missing), cut(missing))
}

// Resizing an open page should produce the same result as building it fresh at the target size.
// Column counts, widths, and heights captured at build time do not update. Individual assertions alone do not catch every such case.
func TestPagesFollowWindowResize(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 24
	h.connect()
	// The connection click leaves the pointer over the page. Keep hover tips out
	// of the layout comparison without excluding any accessibility nodes.
	h.tt.MoveTo(ui.Point{X: -1, Y: -1})
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	pages := []struct {
		name string
		open func()
	}{
		{"首页", func() { h.a.goTo(sectionHome) }},
		{"书库", func() { h.a.goTo(sectionLib) }},
		{"更新", func() { h.a.goTo(sectionUpdate) }},
		{"历史", func() { h.a.goTo(sectionHistory) }},
		{"下载", func() { h.a.goTo(sectionDownload) }},
		{"浏览", func() { h.a.goTo(sectionBrowse) }},
		{"图源页", func() {
			h.a.goTo(sectionBrowse)
			h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
		}},
		{"全部搜索", func() {
			// Use the same search results when reentering. Running a new search could change the order in which sources arrive.
			if h.a.search != nil {
				h.a.goTo(sectionSearch)
				return
			}
			h.a.searchInput = "作品"
			h.a.startSearch()
		}},
		{"详情", func() { h.a.goTo(sectionLib); h.a.openDetail(h.a.mangas[0]) }},
	}
	for _, tab := range settingsTabs {
		pages = append(pages, struct {
			name string
			open func()
		}{"设置 " + tab.id, func() { h.a.goTo(sectionSettings); h.a.settingsTab = tab.id }})
	}
	away := func() {
		h.a.goTo(sectionDownload)
		h.tt.Frame()
	}
	for _, p := range pages {
		for _, size := range [][2]float32{{820, 560}, {1600, 1000}} {
			// Open once at the target size first. Some content is visible only in a wide window and is fetched only once visible.
			h.tt.Resize(size[0], size[1])
			act(away)()
			act(p.open)()
			layoutOf(h)
			h.settleBangumi()
			h.tt.Resize(1200, 760)
			act(away)()
			act(p.open)()
			layoutOf(h)
			if p.name == "全部搜索" {
				h.until("search completion", func() bool {
					_, waiting, _ := h.a.search.shown()
					return !h.a.search.pending && waiting == 0
				})
				layoutOf(h)
			}
			h.settleBangumi()
			layoutOf(h)
			got := resized(h, size[0], size[1])
			act(away)()
			if p.name == "下载" {
				act(func() { h.a.goTo(sectionHistory) })()
				h.tt.Frame()
			}
			act(p.open)()
			if d := layoutDiff(got, layoutOf(h)); d != "" {
				t.Errorf("%s %.0f×%.0f：%s", p.name, size[0], size[1], d)
			}
		}
	}
}
