package app

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func pinnedRow(h *harness, name string) *pinRow {
	h.t.Helper()
	var id string
	for _, s := range h.a.browse.sources {
		if s.name == name {
			id = s.id
		}
	}
	h.until("pinned row loaded", func() bool {
		r := h.a.browse.pins[id]
		return r != nil && !r.loading && len(r.items) > 0
	})
	h.settle()
	return h.a.browse.pins[id]
}

func TestBrowsePinnedSourceShowsLatestRow(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	r := pinnedRow(h, "竹林书屋")
	// The fake server returns Popular in reverse order for Latest, so higher IDs come first.
	if first, last := r.items[0].id, r.items[len(r.items)-1].id; first < last {
		t.Errorf("pinned row should show the latest entries; first and last are %d…%d", first, last)
	}
	if got := browseShown(h)[:2]; !slices.Equal(got, []string{"#" + zh.BrowseGroupPinned(), "竹林书屋"}) {
		t.Errorf("unexpected pinned group: %q", got)
	}
	first := zh.BrowseCardOpenLabel(r.items[0].title)
	card, ok := h.tt.AccessNamed(first)
	if !ok {
		t.Fatalf("pinned row is missing %q", first)
	}
	if card.Bounds.X < pageLeft-1 {
		t.Errorf("unscrolled pinned row should start at the left edge of the content area; first card x=%v", card.Bounds.X)
	}

	// Vertical scrolling moves the page rather than the row.
	at := card.Bounds.Center()
	h.tt.Scroll(at, 0, 60)
	if r.scroll.X() != 0 || h.a.browse.list.state().Y() == 0 {
		t.Errorf("vertical wheel input should scroll the page; row x=%v, page y=%v", r.scroll.X(), h.a.browse.list.state().Y())
	}
	h.tt.Scroll(at, 0, -60)

	// Only horizontal scrolling (for example, a trackpad swipe) moves the row, and cards pass underneath the sidebar.
	card, _ = h.tt.AccessNamed(first)
	h.tt.Scroll(card.Bounds.Center(), 300, 0)
	if r.scroll.X() < 299 {
		t.Fatalf("horizontal input did not scroll the pinned row; x=%v", r.scroll.X())
	}
	card, _ = h.tt.AccessNamed(first)
	if card.Bounds.X >= sideRoom {
		t.Fatalf("after scrolling, the first card should be under the sidebar; x=%v", card.Bounds.X)
	}
	// Cards underneath the sidebar are not clickable; the sidebar receives the click.
	h.tt.ClickAt(ui.Point{X: sideRoom - 20, Y: card.Bounds.Center().Y})
	h.settle()
	if h.a.shownDetail() != nil {
		t.Fatal("click reached a card behind the sidebar")
	}

	// Returning from details preserves the row's scroll position.
	scrolled := r.scroll.X()
	h.click(zh.BrowseCardOpenLabel(r.items[4].title))
	h.until("manga details", func() bool { return h.a.shownDetail() != nil })
	h.tt.Key(0, ui.KeyEscape)
	h.until("return to Browse", func() bool { return h.a.shownDetail() == nil })
	h.settle()
	if r.scroll.X() != scrolled {
		t.Errorf("horizontal offset after returning from details is %v; want it to remain %v", r.scroll.X(), scrolled)
	}
	if card, ok := h.tt.AccessNamed(zh.BrowseCardOpenLabel(r.items[4].title)); !ok || card.Bounds.X < sideRoom {
		t.Errorf("the card moved after returning from details: %+v", card.Bounds)
	}

	// Hover reveals arrows at both ends; a click scrolls by one viewport.
	h.tt.MoveTo(ui.Point{X: 700, Y: card.Bounds.Center().Y})
	before := r.scroll.X()
	h.click(zh.BrowsePinRowMore("竹林书屋"))
	h.settle()
	if r.scroll.X() <= before {
		t.Errorf("next page did not scroll right: %v → %v", before, r.scroll.X())
	}
	h.click(zh.BrowsePinRowBack("竹林书屋"))
	h.settle()
	h.click(zh.BrowsePinRowBack("竹林书屋"))
	h.settle()
	if r.scroll.X() != 0 {
		t.Errorf("previous page should scroll back to the start; x=%v", r.scroll.X())
	}

	// View All opens Latest for the source.
	h.click(zh.BrowseViewAllIn("竹林书屋"))
	h.until("source page", func() bool { p := h.a.browse.open; return p != nil && p.kind() == backend.Latest })
	h.post(act(h.a.closeSource))
	h.until("return to Browse", func() bool { return h.a.browse.open == nil })

	// Unpin from the header to return the source to its language group.
	h.click(zh.BrowseUnpinSource("竹林书屋"))
	h.settle()
	if len(h.a.cfg.PinnedSources) != 0 || slices.Contains(browseShown(h), "#"+zh.BrowseGroupPinned()) {
		t.Errorf("pinned row is still visible after unpinning: %q", browseShown(h))
	}
}

// Pinned sources without Latest show Popular, including in the row header.
func TestBrowsePinnedSourceWithoutLatestShowsPopular(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("本地漫画"))
	r := pinnedRow(h, "本地漫画")
	if first, last := r.items[0].id, r.items[len(r.items)-1].id; first > last {
		t.Errorf("pinned row should show popular entries; first and last are %d…%d", first, last)
	}
	if h.shownText(joinDot(zh.BrowseLanguageMultiple(), zh.BrowseActionPopular())) == "" {
		t.Error("row heading should use the Popular label")
	}
}

// Export screenshots for design comparison: SUKIMI_UI_ARTIFACTS=/path/to/output go test ./internal/app -run TestBrowsePinnedVisual
func TestBrowsePinnedVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	h.click(zh.BrowsePinSource("月見書房"))
	pinnedRow(h, "竹林书屋")
	r := pinnedRow(h, "月見書房")
	h.until("cover", h.coversLoaded)
	for _, c := range []struct {
		name string
		w, h float32
		dark bool
	}{{"browse-pins-1280-dark.png", 1280, 800, true}, {"browse-pins-1280-light.png", 1280, 800, false}, {"browse-pins-900-dark.png", 900, 760, true}} {
		h.tt.Resize(c.w, c.h)
		h.tt.SetDark(c.dark)
		r.scroll.ScrollTo(0, 0)
		h.settle()
		saveShot(t, h, c.name)
	}
	h.tt.Resize(1280, 800)
	h.tt.SetDark(true)
	r.scroll.ScrollTo(380, 0)
	h.settle()
	card, _ := h.tt.AccessNamed(zh.BrowseCardOpenLabel(r.items[3].title))
	h.tt.MoveTo(card.Bounds.Center())
	h.settle()
	saveShot(t, h, "browse-pins-scrolled-dark.png")
}

// Returning to Browse refreshes a stale pinned row while keeping the last results visible.
func TestBrowsePinnedRowRefreshesWhenStale(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	r := pinnedRow(h, "竹林书屋")
	gen := r.gen
	revisit := func() {
		h.click(zh.NavLibrary())
		h.settle()
		h.click(zh.NavBrowse())
		h.tt.Frame()
	}
	revisit()
	if r.gen != gen {
		t.Fatal("row was reloaded even though it was still fresh")
	}
	r.at = r.at.Add(-pinRowStale - time.Minute)
	revisit()
	if r.gen == gen || !r.loading {
		t.Fatal("stale row was not refreshed on returning to Browse")
	}
	if _, ok := h.tt.AccessNamed(zh.BrowseCardOpenLabel(r.items[0].title)); !ok {
		t.Error("refresh should keep the previous titles visible")
	}
	pinnedRow(h, "竹林书屋")
}

func TestCoverStripFocusRevealsArrowsAndScrolls(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowsePinSource("竹林书屋"))
	r := pinnedRow(h, "竹林书屋")

	// Move pointer away from the strip so hover is inactive.
	h.tt.MoveTo(ui.Point{X: 2, Y: 2})
	h.tt.Frame()
	moreLabel := zh.BrowsePinRowMore("竹林书屋")
	backLabel := zh.BrowsePinRowBack("竹林书屋")
	if _, ok := h.tt.AccessNamed(moreLabel); ok {
		t.Fatalf("next arrow %q should be hidden without hover or focus", moreLabel)
	}

	tabTo := func(label string) ui.AccessInfo {
		t.Helper()
		for range 80 {
			h.tt.Key(0, ui.KeyTab)
			for _, a := range h.tt.AccessAll() {
				if a.Focused && a.Name == label {
					return a
				}
			}
		}
		t.Fatalf("Tab never reached %q", label)
		return ui.AccessInfo{}
	}

	// Focusing the first card inside the strip mounts the next arrow without mouse hover.
	firstCard := zh.BrowseCardOpenLabel(r.items[0].title)
	tabTo(firstCard)
	if _, ok := h.tt.AccessNamed(moreLabel); !ok {
		t.Fatalf("focusing %q did not reveal next arrow %q", firstCard, moreLabel)
	}
	if _, ok := h.tt.AccessNamed(backLabel); ok {
		t.Fatalf("prev arrow %q should stay hidden at scroll.X()==0", backLabel)
	}

	// Tab to the next arrow and activate it via Enter to scroll right.
	tabTo(moreLabel)
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if r.scroll.X() <= 0 {
		t.Fatalf("activating next arrow did not scroll right; scroll.X()=%v", r.scroll.X())
	}
	if _, ok := h.tt.AccessNamed(backLabel); !ok {
		t.Fatalf("scrolling right did not reveal prev arrow %q", backLabel)
	}

	// Activate prev arrow via keyboard to scroll back toward the start.
	scrolled := r.scroll.X()
	tabTo(backLabel)
	h.tt.Key(0, ui.KeyEnter)
	h.settle()
	if r.scroll.X() >= scrolled {
		t.Fatalf("activating prev arrow did not scroll left: %v -> %v", scrolled, r.scroll.X())
	}
}

func TestBrowsePinnedRowFailureKeepsRetryInViewport(t *testing.T) {
	h := browseHarness(t)
	longName := "星尘固定虚构超长图源名称测试-Mirror-Cluster-Alpha-Beta-Gamma-Delta-Epsilon"
	longErr := func(m locales.Messages) string {
		return m.BrowseSourceNoResponse("https://mirror.example.invalid/api/v2/catalog/latest/very-long-unbroken-endpoint-path-timeout-504-gateway-error")
	}

	var src source
	for _, s := range h.a.browse.sources {
		if s.name == "竹林书屋" {
			src = s
			break
		}
	}
	if src.id == "" {
		t.Fatal("missing fixture source 竹林书屋")
	}

	act(func() {
		for i := range h.a.browse.sources {
			if h.a.browse.sources[i].id == src.id {
				h.a.browse.sources[i].name = longName
				src = h.a.browse.sources[i]
				break
			}
		}
		h.a.cfg.PinnedSources = []string{src.id}
		if h.a.browse.pins == nil {
			h.a.browse.pins = map[string]*pinRow{}
		}
		h.a.browse.pins[src.id] = &pinRow{
			err: longErr,
		}
	})()
	h.settle()

	for _, tc := range []struct {
		w, h   float32
		locale string
		dark   bool
	}{
		{860, 720, "zh-Hans", false},
		{860, 720, "zh-Hans", true},
		{860, 720, "en", false},
		{1100, 720, "zh-Hans", false},
		{1100, 720, "en", true},
	} {
		h.tt.Resize(tc.w, tc.h)
		h.tt.SetLocale(tc.locale)
		h.tt.SetDark(tc.dark)
		h.settle()

		m := locales.In(tc.locale)
		viewAll, ok := h.tt.AccessNamed(m.BrowseViewAllIn(longName))
		if !ok {
			t.Fatalf("%gx%g %s dark=%v: missing pinned View All button", tc.w, tc.h, tc.locale, tc.dark)
		}
		if viewAll.Bounds.X < 0 || viewAll.Bounds.W <= 0 || viewAll.Bounds.X+viewAll.Bounds.W > tc.w {
			t.Errorf("%gx%g %s dark=%v: pinned View All overflows viewport: bounds=%+v winW=%v", tc.w, tc.h, tc.locale, tc.dark, viewAll.Bounds, tc.w)
		}

		retry, ok := h.tt.AccessByRole(ui.RoleButton, m.CommonRetry())
		if !ok {
			t.Fatalf("%gx%g %s dark=%v: missing pinned Retry button", tc.w, tc.h, tc.locale, tc.dark)
		}
		if retry.Bounds.X < 0 || retry.Bounds.W <= 0 || retry.Bounds.X+retry.Bounds.W > tc.w {
			t.Errorf("%gx%g %s dark=%v: pinned Retry overflows viewport: bounds=%+v winW=%v", tc.w, tc.h, tc.locale, tc.dark, retry.Bounds, tc.w)
		}
	}

	// Clicking Retry at 860x720 reloads the pinned row and switches back to the cover strip.
	h.tt.Resize(860, 720)
	h.tt.SetLocale("zh-Hans")
	h.tt.SetDark(false)
	h.settle()

	retry, ok := h.tt.AccessByRole(ui.RoleButton, zh.CommonRetry())
	if !ok {
		t.Fatal("missing pinned Retry button before click")
	}
	h.tt.ClickAt(retry.Bounds.Center())
	r := pinnedRow(h, longName)
	if len(r.items) == 0 {
		t.Fatal("pinned row did not load items after clicking Retry")
	}
	if _, ok := h.tt.AccessNamed(zh.BrowseCardOpenLabel(r.items[0].title)); !ok {
		t.Fatal("cover strip card not rendered after pinned row recovered from error")
	}
}
