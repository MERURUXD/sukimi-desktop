package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestSearchEmptyLongQuery(t *testing.T) {
	for _, page := range []string{"history", "source"} {
		t.Run(page, func(t *testing.T) {
			var h *harness
			var p *sourcePage
			query := strings.Repeat("x", 150)
			if page == "history" {
				h = historyHarness(t, nil)
				h.fillInto(zh.HistorySearch(), query)
			} else {
				h = browseHarness(t)
				query = strings.Repeat("W", 60)
				h.click(zh.BrowseOpenSource("青空漫画"))
				p = h.a.browse.open
				h.until("source ready", func() bool { return p != nil && !p.loading && len(p.items) > 0 })
				h.fillInto(zh.BrowseSearchInSource(p.src.name), query)
				h.tt.Key(0, ui.KeyEnter)
				h.until("empty source search", func() bool { return !p.loading && p.err == nil && p.searched == query && len(p.items) == 0 })
			}
			const width = 688
			h.tt.Resize(width, 540)
			for _, lang := range []string{"zh-Hans", "en"} {
				m := locales.In(lang)
				h.tt.SetLocale(lang)
				setPrefs(h.tt, ui.Preferences{TextScale: 1.5, ReduceMotion: true})
				h.tt.Advance(time.Second)
				name := m.HistorySearch()
				if p != nil {
					name = m.BrowseSearchInSource(p.src.name)
				}
				if field, ok := h.tt.AccessByRole(ui.RoleTextField, name); !ok || field.Value != query {
					t.Fatalf("%s: search did not retain the full query", lang)
				}
				n, ok := h.tt.AccessByRole(ui.RoleStatus, m.CommonNoSearchResults())
				if !ok {
					t.Fatalf("%s: no search status", lang)
				}
				r := n.UnclippedBounds
				if r.X < pageLeft || r.X+r.W > width-shelfRight || r.H > 2*fontBody {
					t.Errorf("%s: search status does not fit on one line: %+v", lang, r)
				}
				// The source's accessibility bounds can fit while its text paints across both margins.
				left := ui.Rect{X: sideRoom, Y: r.Y, W: pageLeft - sideRoom, H: r.H}
				right := ui.Rect{X: width - shelfRight, Y: r.Y, W: shelfRight, H: r.H}
				if minLumaInRect(h.tt, r) >= 180 || minLumaInRect(h.tt, left) < 180 || minLumaInRect(h.tt, right) < 180 {
					t.Errorf("%s: status ink is missing or spills into a margin", lang)
				}
			}
		})
	}
}

func TestLibrarySearchEmptyActions(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		filter      shelfFilter
		clearSearch bool
		want        string
	}{
		{"search", "no such title", shelfFilter{}, true, "虚构作品 1"},
		{"filters", "", shelfFilter{sources: "missing"}, false, "虚构作品 1"},
		{"keep filters", "虚构作品 1", shelfFilter{done: triOnly}, true, "虚构作品 2"},
		{"keep search", "虚构作品 1", shelfFilter{done: triOnly}, false, "虚构作品 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := isolatedLibraryHarness(t)
			act(func() {
				h.a.screen = screenMain
				h.a.shelf.query = tc.query
				h.a.shelf.filter = tc.filter
				h.a.filterDraft = tc.filter
			})()
			const width = 688
			h.tt.Resize(width, 540)
			h.tt.SetLocale("en")
			setPrefs(h.tt, ui.Preferences{TextScale: 1.5, ReduceMotion: true})
			h.tt.Advance(time.Second)
			en := locales.In("en")
			r, ok := h.tt.Find(en.LibraryNoMatch())
			if !ok {
				t.Fatal("no zero-results message")
			}
			if math.Abs(float64(r.X+r.W/2-(pageLeft+width-shelfRight)/2)) > 1 || r.Y > 270 {
				t.Errorf("expected upper center of the results area, got %+v", r)
			}
			search, filter := en.CommonClearSearch(), en.LibraryClearFilters()
			if h.tt.HasExactText(search) != (tc.query != "") || h.tt.HasExactText(filter) != (tc.filter != (shelfFilter{})) {
				t.Fatalf("wrong empty-state actions: %q", h.tt.Texts())
			}
			target := filter
			if tc.clearSearch {
				target = search
			}
			node, ok := tabToAccessContaining(t, h.tt, 32, func(n ui.AccessInfo) bool {
				return n.Role == ui.RoleButton && n.Name == target && n.Bounds.Y >= r.Y+r.H
			})
			if !ok || node.Bounds.X < pageLeft || node.Bounds.X+node.Bounds.W > width-shelfRight {
				t.Fatalf("cannot reach %q in the results by Tab: %+v", target, node.Bounds)
			}
			touch()
			h.tt.Frame()
			h.tt.Key(0, ui.KeyEnter)
			h.tt.Frame()
			if !h.tt.HasExactText(tc.want) {
				t.Fatalf("%q did not restore %q", target, tc.want)
			}
			if tc.clearSearch {
				if h.a.shelf.filter != tc.filter || h.a.shelf.query != "" {
					t.Fatal("clearing search must preserve all filters")
				}
			} else if h.a.shelf.query != tc.query || h.a.shelf.filter != (shelfFilter{}) || h.a.filterDraft != (shelfFilter{}) {
				t.Fatal("clearing filters must preserve the search and reset the draft")
			}
		})
	}
}

func TestLibraryEmptyShelfBeforeSearch(t *testing.T) {
	h := isolatedLibraryHarness(t)
	act(func() {
		h.a.screen = screenMain
		h.a.shelf.query = "nothing"
		h.a.shelf.filter = shelfFilter{done: triOnly}
		h.a.shelf.key = onFavorite
	})()
	h.tt.Frame()
	if !h.tt.HasExactText(zh.ShelfEmpty(zh.LibraryFavorite())) || len(accessButtonsByName(h.tt, zh.CommonClearSearch())) > 1 || h.tt.HasExactText(zh.LibraryClearFilters()) {
		t.Error("an empty shelf must keep its own instructions")
	}
	act(func() {
		s := h.a.ensureSmartShelves()
		s.raw = []backend.SmartShelfResult{{
			SmartShelf: backend.SmartShelf{ID: 7, SmartShelfDefinition: backend.SmartShelfDefinition{Name: "迷雾"}},
			Unknown:    []int{1, 2},
		}}
		s.rebuildViews()
		h.a.shelf.key = shelfKey{shelfSmart, 7}
	})()
	h.tt.Frame()
	if !h.tt.HasExactText(zh.ShelfPreviewUnknown(2)) || h.tt.HasExactText(zh.ShelfSmartEmpty()) || h.tt.HasExactText(zh.LibraryNoMatch()) {
		t.Error("unknown shelf membership is not an empty search or a known empty shelf")
	}
	act(func() {
		h.a.shelf.key = allShelves
		h.a.mangas = nil
		h.a.libraryRev++
	})()
	h.tt.Frame()
	if !h.tt.HasExactText(zh.LibraryEmpty()) || !h.tt.HasExactText(zh.LibraryEmptyAction()) || h.tt.HasExactText(zh.LibraryNoMatch()) {
		t.Error("an empty library must offer browsing even with a previous search")
	}
}
