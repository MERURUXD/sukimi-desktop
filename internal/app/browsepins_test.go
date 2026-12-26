package app

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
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

type pinBrowseFuncConn struct {
	backend.Conn
	browse func(context.Context, backend.BrowseQuery) (backend.Page[backend.Manga], error)
}

func (c *pinBrowseFuncConn) Kind() backend.Kind { return "" }

func (c *pinBrowseFuncConn) Browse(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
	return c.browse(ctx, q)
}

func newQueuedPinTestApp(t *testing.T, conn backend.Conn) (*app, func(int)) {
	t.Helper()
	var (
		mu      sync.Mutex
		pending []func()
		posted  = make(chan struct{}, 64)
	)
	a := newApp(&config{}, nil, func(fn func()) {
		mu.Lock()
		pending = append(pending, fn)
		mu.Unlock()
		select {
		case posted <- struct{}{}:
		default:
		}
	})
	t.Cleanup(a.stop)
	a.conn = conn
	a.now = time.Unix(1_700_000_000, 0)
	a.browse = &browse{srcState: loadState{loaded: true}}

	drain := func(want int) {
		t.Helper()
		done := 0
		deadline := time.After(5 * time.Second)
		for done < want {
			mu.Lock()
			if len(pending) > 0 {
				fn := pending[0]
				pending = pending[1:]
				mu.Unlock()
				fn()
				done++
				continue
			}
			mu.Unlock()
			select {
			case <-posted:
			case <-deadline:
				t.Fatalf("timed out waiting for %d UI callbacks (got %d)", want, done)
			}
		}
	}
	return a, drain
}

func TestBrowsePinUnpinReclaimsRowsStraysCoversAndHeap(t *testing.T) {
	const (
		warmupRounds = 2
		cycleRounds  = 20
		itemsPerSrc  = 10
		coverW       = 128
		coverH       = 192 // 128*192*4 = 98,304 B (~96 KiB) per cover; 20*10 = ~19.2 MB
	)

	var nextID atomic.Int64
	conn := &pinBrowseFuncConn{
		browse: func(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
			base := int(nextID.Add(itemsPerSrc)) - itemsPerSrc + 50_000
			items := make([]backend.Manga, itemsPerSrc)
			for i := range itemsPerSrc {
				id := base + i
				items[i] = backend.Manga{
					ID:    id,
					Title: "虚构固定作品 " + strconv.Itoa(id),
					Cover: "/cover/" + strconv.Itoa(id),
				}
			}
			return backend.Page[backend.Manga]{Items: items}, nil
		},
	}
	a, drain := newQueuedPinTestApp(t, conn)

	runCycle := func(idx int) {
		src := source{id: "pin-src-" + strconv.Itoa(idx), name: "虚构图源 " + strconv.Itoa(idx), latest: true}
		a.togglePin(src.id)
		r := a.pinRowOf(a.browse, src)
		drain(1)
		if len(r.items) != itemsPerSrc {
			t.Fatalf("round %d: loaded %d items, want %d", idx, len(r.items), itemsPerSrc)
		}
		for _, m := range r.items {
			bmp, sz := syntheticCoverBitmap(coverW, coverH)
			m.requested = true
			a.replaceCover(m, bmp, sz)
		}
		a.togglePin(src.id)
	}

	for i := range warmupRounds {
		runCycle(i)
	}
	a.pruneStrays()
	a.trimCovers()
	a.now = a.now.Add(5 * time.Minute)
	a.trimCovers()
	warmMS := doubleGC()

	for i := range cycleRounds {
		runCycle(warmupRounds + i)
	}
	a.pruneStrays()
	a.trimCovers()
	a.now = a.now.Add(5 * time.Minute)
	a.trimCovers()
	idleMS := doubleGC()

	heapDelta := int64(idleMS.HeapAlloc) - int64(warmMS.HeapAlloc)
	t.Logf("after %d pin/unpin cycles + 5m idle GC: pins=%d strays=%d covers=%d coverBytes=%d (%.2f MiB) heapDelta=%+d B (%.2f MiB)",
		cycleRounds, len(a.browse.pins), len(a.strays), len(a.covers), a.coverBytes, float64(a.coverBytes)/(1<<20), heapDelta, float64(heapDelta)/(1<<20))

	if len(a.browse.pins) != 0 {
		t.Errorf("len(a.browse.pins) = %d, want 0", len(a.browse.pins))
	}
	if len(a.strays) != 0 {
		t.Errorf("len(a.strays) = %d, want 0", len(a.strays))
	}
	if len(a.covers) != 0 {
		t.Errorf("len(a.covers) = %d, want 0", len(a.covers))
	}
	if a.coverBytes != 0 {
		t.Errorf("a.coverBytes = %d, want 0", a.coverBytes)
	}
	const maxAllowedDelta = 8 << 20
	if heapDelta > maxAllowedDelta {
		t.Errorf("HeapAlloc grew by %+d B (%.2f MiB) after idle GC, want <= %d B", heapDelta, float64(heapDelta)/(1<<20), maxAllowedDelta)
	}
}

func TestBrowsePinUnpinCancelsInFlightLoadAndDropsOrphan(t *testing.T) {
	t.Run("cancels_in_flight_context", func(t *testing.T) {
		started := make(chan struct{}, 1)
		var sourceCanceled atomic.Int32
		conn := &pinBrowseFuncConn{
			browse: func(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
				started <- struct{}{}
				select {
				case <-ctx.Done():
					sourceCanceled.Add(1)
					return backend.Page[backend.Manga]{}, ctx.Err()
				case <-time.After(500 * time.Millisecond):
					items := make([]backend.Manga, 10)
					for i := range items {
						items[i] = backend.Manga{ID: 61000 + i, Title: "迟到作品 " + strconv.Itoa(i), Cover: "/c/" + strconv.Itoa(i)}
					}
					return backend.Page[backend.Manga]{Items: items}, nil
				}
			},
		}
		a, drain := newQueuedPinTestApp(t, conn)
		src := source{id: "src-inflight", name: "在途图源", latest: true}
		a.togglePin(src.id)
		r := a.pinRowOf(a.browse, src)

		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Browse to start")
		}

		// Unpin while loadPinRow is in-flight.
		a.togglePin(src.id)
		drain(1)

		t.Logf("in-flight unpin: sourceCanceled=%d orphanedRowItems=%d pins=%d strays=%d",
			sourceCanceled.Load(), len(r.items), len(a.browse.pins), len(a.strays))

		if sourceCanceled.Load() != 1 {
			t.Errorf("sourceCanceled = %d, want 1", sourceCanceled.Load())
		}
		if len(r.items) != 0 {
			t.Errorf("orphanedRowItems = %d, want 0", len(r.items))
		}
		if len(a.browse.pins) != 0 {
			t.Errorf("len(a.browse.pins) = %d, want 0", len(a.browse.pins))
		}
		if len(a.strays) != 0 {
			t.Errorf("len(a.strays) = %d, want 0", len(a.strays))
		}
	})

	t.Run("drops_late_success_callback_after_unpin", func(t *testing.T) {
		conn := &pinBrowseFuncConn{
			browse: func(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
				items := make([]backend.Manga, 10)
				for i := range items {
					items[i] = backend.Manga{ID: 62000 + i, Title: "已返回但回调晚到 " + strconv.Itoa(i), Cover: "/c/" + strconv.Itoa(i)}
				}
				return backend.Page[backend.Manga]{Items: items}, nil
			},
		}
		a, drain := newQueuedPinTestApp(t, conn)
		src := source{id: "src-late", name: "晚到回调图源", latest: true}
		a.togglePin(src.id)
		r := a.pinRowOf(a.browse, src)

		// Unpin before the already-completed Browse callback is drained on UI thread.
		a.togglePin(src.id)
		drain(1)

		if len(r.items) != 0 {
			t.Errorf("orphanedRowItems = %d, want 0", len(r.items))
		}
		if len(a.browse.pins) != 0 {
			t.Errorf("len(a.browse.pins) = %d, want 0", len(a.browse.pins))
		}
		if len(a.strays) != 0 {
			t.Errorf("len(a.strays) = %d, want 0", len(a.strays))
		}
	})
}

func TestBrowseTakeSourcesPrunesRemovedPinsAndPreservesOnError(t *testing.T) {
	started := make(chan struct{}, 1)
	var goneCanceled atomic.Int32
	conn := &pinBrowseFuncConn{
		browse: func(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
			if q.Source == "src-gone" {
				started <- struct{}{}
				select {
				case <-ctx.Done():
					goneCanceled.Add(1)
					return backend.Page[backend.Manga]{}, ctx.Err()
				case <-time.After(500 * time.Millisecond):
					return backend.Page[backend.Manga]{Items: []backend.Manga{{ID: 63002, Title: "已卸载图源作品"}}}, nil
				}
			}
			return backend.Page[backend.Manga]{Items: []backend.Manga{{ID: 63001, Title: "保留图源作品", Cover: "/c/63001"}}}, nil
		},
	}
	a, drain := newQueuedPinTestApp(t, conn)

	keepSrc := source{id: "src-keep", name: "保留图源", latest: true}
	goneSrc := source{id: "src-gone", name: "已卸载图源", latest: true}
	unavailSrc := source{id: "src-unavail", name: "失效图源", latest: true}

	a.togglePin(keepSrc.id)
	a.togglePin(goneSrc.id)
	a.togglePin(unavailSrc.id)

	keepRow := a.pinRowOf(a.browse, keepSrc)
	drain(1)
	keepBmp, keepSz := syntheticCoverBitmap(64, 96)
	keepRow.items[0].requested = true
	a.replaceCover(keepRow.items[0], keepBmp, keepSz)

	// Seed an unavailable pinned row with an item and cover.
	unavailM := a.strayFrom(a.mangaRef(63003, "失效图源作品", "/c/63003"), unavailSrc.id)
	unavailBmp, unavailSz := syntheticCoverBitmap(64, 96)
	unavailM.requested = true
	a.replaceCover(unavailM, unavailBmp, unavailSz)
	a.browse.pins[unavailSrc.id] = &pinRow{items: []*manga{unavailM}}

	// Start in-flight load for src-gone.
	a.pinRowOf(a.browse, goneSrc)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for src-gone Browse to start")
	}

	// Error refresh must NOT delete existing b.pins or cancel in-flight requests.
	a.takeSources(a.browse, nil, errors.New("synthetic transient error"))
	if len(a.browse.pins) != 3 {
		t.Fatalf("error takeSources mutated b.pins: len=%d, want 3", len(a.browse.pins))
	}
	if goneCanceled.Load() != 0 {
		t.Fatalf("error takeSources unexpectedly canceled in-flight pin load")
	}

	// Successful refresh removes src-gone and marks src-unavail as Unavailable.
	a.takeSources(a.browse, []backend.Source{
		{ID: keepSrc.id, Name: keepSrc.name, Latest: true},
		{ID: unavailSrc.id, Name: unavailSrc.name, Latest: true, Unavailable: true},
	}, nil)
	drain(1)

	if goneCanceled.Load() != 1 {
		t.Errorf("goneCanceled = %d, want 1", goneCanceled.Load())
	}
	if len(a.browse.pins) != 1 || a.browse.pins[keepSrc.id] != keepRow {
		t.Errorf("b.pins after takeSources = %v, want only %q", a.browse.pins, keepSrc.id)
	}
	if a.strays[63001] == nil || a.covers[keepBmp] == nil || a.coverBytes != keepSz {
		t.Errorf("kept pinned source lost state: stray=%v cover=%v coverBytes=%d (want %d)",
			a.strays[63001] != nil, a.covers[keepBmp] != nil, a.coverBytes, keepSz)
	}
	if a.strays[63002] != nil || a.strays[63003] != nil || a.covers[unavailBmp] != nil {
		t.Errorf("removed/unavailable sources not pruned: stray63002=%v stray63003=%v unavailCover=%v",
			a.strays[63002] != nil, a.strays[63003] != nil, a.covers[unavailBmp] != nil)
	}
}

func TestBrowsePinRapidUnpinRepinDropsStaleCallback(t *testing.T) {
	firstStarted := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	var calls atomic.Int32

	conn := &pinBrowseFuncConn{
		browse: func(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
			n := calls.Add(1)
			if n == 1 {
				firstStarted <- struct{}{}
				// Simulate a backend that finishes with stale data despite cancellation before callback runs.
				<-releaseFirst
				return backend.Page[backend.Manga]{
					Items: []backend.Manga{{ID: 64001, Title: "旧请求作品", Cover: "/c/64001"}},
				}, nil
			}
			return backend.Page[backend.Manga]{
				Items: []backend.Manga{{ID: 64002, Title: "新请求作品", Cover: "/c/64002"}},
			}, nil
		},
	}
	a, drain := newQueuedPinTestApp(t, conn)
	src := source{id: "src-race", name: "竞态图源", latest: true}

	// Pin #1 and start in-flight load #1.
	a.togglePin(src.id)
	row1 := a.pinRowOf(a.browse, src)
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first Browse")
	}

	// Rapidly unpin and re-pin, creating a new *pinRow and starting load #2.
	a.togglePin(src.id)
	a.togglePin(src.id)
	row2 := a.pinRowOf(a.browse, src)
	if row2 == row1 {
		t.Fatal("expected a fresh *pinRow after unpin + re-pin")
	}

	// Let load #2 complete first.
	drain(1)
	if len(row2.items) != 1 || row2.items[0].id != 64002 {
		t.Fatalf("row2 items = %+v, want [64002]", row2.items)
	}

	// Now release load #1's stale response and drain its late UI callback.
	close(releaseFirst)
	drain(1)

	if a.browse.pins[src.id] != row2 {
		t.Fatalf("b.pins[%q] was overwritten", src.id)
	}
	if len(row2.items) != 1 || row2.items[0].id != 64002 {
		t.Errorf("row2 items polluted by stale callback: %+v", row2.items)
	}
	if len(row1.items) != 0 {
		t.Errorf("stale row1 received items: %+v", row1.items)
	}
	if a.strays[64001] != nil {
		t.Errorf("stale item 64001 leaked into a.strays")
	}
	if a.strays[64002] == nil {
		t.Errorf("fresh item 64002 missing from a.strays")
	}
}

func TestBrowsePinUnpinProtectsOfflineAndOtherActiveViews(t *testing.T) {
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)
	a.now = time.Unix(1_700_000_000, 0)
	a.browse = &browse{srcState: loadState{loaded: true}}

	makeCoveredStray := func(id int) (*manga, *ui.Bitmap, int) {
		m := a.strayFrom(a.mangaRef(id, "虚构作品 "+strconv.Itoa(id), "/c/"+strconv.Itoa(id)), "src-shared")
		bmp, sz := syntheticCoverBitmap(48, 64)
		m.requested = true
		a.replaceCover(m, bmp, sz)
		return m, bmp, sz
	}

	// Offline copy in a.off.
	offM := &manga{id: 65001, title: "离线漫画", path: "/c/65001"}
	offBmp, offSz := syntheticCoverBitmap(48, 64)
	offM.requested = true
	a.off = &offlineState{shelf: []offlineWork{{m: offM}}}
	a.replaceCover(offM, offBmp, offSz)

	// Library manga.
	libM := &manga{id: 65002, title: "书架漫画", path: "/c/65002"}
	libBmp, libSz := syntheticCoverBitmap(48, 64)
	libM.requested = true
	a.mangas = []*manga{libM}
	a.replaceCover(libM, libBmp, libSz)

	// Shared with detail, reader, search.
	detailM, detailBmp, detailSz := makeCoveredStray(65003)
	a.detail = &detail{m: detailM}
	readerM, readerBmp, readerSz := makeCoveredStray(65004)
	a.reader = &reader{d: &detail{m: readerM}}
	searchM, searchBmp, searchSz := makeCoveredStray(65005)
	a.search = &search{hits: []*searchHit{{items: []*manga{searchM}}}}

	// Pin-only item.
	pinOnlyM, pinOnlyBmp, _ := makeCoveredStray(65006)

	a.cfg.PinnedSources = []string{"src-shared"}
	a.browse.pins = map[string]*pinRow{
		"src-shared": {items: []*manga{libM, detailM, readerM, searchM, pinOnlyM}},
	}

	// Unpin src-shared.
	a.togglePin("src-shared")

	if a.strays[pinOnlyM.id] != nil || a.covers[pinOnlyBmp] != nil {
		t.Errorf("pin-only item was not reclaimed: stray=%v cover=%v", a.strays[pinOnlyM.id] != nil, a.covers[pinOnlyBmp] != nil)
	}
	wantBytes := offSz + libSz + detailSz + readerSz + searchSz
	if a.coverBytes != wantBytes {
		t.Errorf("a.coverBytes = %d, want %d", a.coverBytes, wantBytes)
	}
	if len(a.off.shelf) != 1 || a.off.shelf[0].m != offM || offM.image != offBmp || a.covers[offBmp] == nil {
		t.Errorf("offline copy was affected by unpin")
	}
	for _, tc := range []struct {
		name string
		m    *manga
		bmp  *ui.Bitmap
	}{
		{"library", libM, libBmp},
		{"detail", detailM, detailBmp},
		{"reader", readerM, readerBmp},
		{"search", searchM, searchBmp},
	} {
		if tc.m.image != tc.bmp || a.covers[tc.bmp] == nil {
			t.Errorf("%s cover was affected by unpin", tc.name)
		}
	}
	for _, id := range []int{detailM.id, readerM.id, searchM.id} {
		if a.strays[id] == nil {
			t.Errorf("active view stray %d was mistakenly pruned", id)
		}
	}

	// Defensive fallback: an orphaned entry in a.browse.pins whose ID is not in
	// a.cfg.PinnedSources must not protect strays/covers or pass hasCoverManga.
	orphanM, orphanBmp, _ := makeCoveredStray(65007)
	a.browse.pins["src-orphan"] = &pinRow{items: []*manga{orphanM}}
	a.pruneStrays()
	a.trimCovers()
	if a.strays[orphanM.id] != nil {
		t.Errorf("orphaned pinRow stray was not pruned by defensive fallback")
	}
	if a.covers[orphanBmp] != nil {
		t.Errorf("orphaned pinRow cover was not trimmed by defensive fallback")
	}
	if a.hasCoverManga(orphanM) {
		t.Errorf("hasCoverManga returned true for orphaned unpinned row item")
	}
}
