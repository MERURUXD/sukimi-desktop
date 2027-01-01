package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestOfflineCoversFollowVisibleRows(t *testing.T) {
	resetEpoch()
	a, tt, covers := newOfflineShelfPerfHarness(t, 120, 2)
	defer tt.Close()
	shelf := a.off.shelf
	// No workers. Leave room for every title so a full queue can't hide extra requests.
	jobs := make(chan offlineCoverJob, len(shelf))
	a.offlineCoverJobs = jobs
	for _, w := range shelf {
		w.m.offlineCover = true
	}
	first, last := shelf[0].m, shelf[len(shelf)-1].m
	for range cap(jobs) {
		jobs <- offlineCoverJob{}
	}
	touchCovers()
	tt.Frame()
	if first.requested || first.coverPending != 0 {
		t.Fatal("full queue counted as a successful offline request")
	}
	for range cap(jobs) {
		<-jobs
	}
	touchCovers()
	tt.Frame()
	t.Logf("initial requests: %d of %d", len(jobs), len(shelf))
	if !first.requested || last.requested || len(jobs) >= len(shelf)/2 {
		t.Errorf("expected only the top of the shelf to load, got %d requests", len(jobs))
	}
	// Account this bitmap as a full cache. A cover notification while it
	// is far away must not prevent eviction or load it again immediately.
	first.coverPending = 0
	a.replaceCover(first, covers[0], coverBudget)
	touchCovers()
	tt.Frame()
	at := ui.Point{X: 640, Y: 400}
	tt.Scroll(at, 0, 1e6)
	tt.Frame()
	if !last.requested {
		t.Fatal("last row did not load after scrolling")
	}
	tt.Advance(coverKeep + time.Second)
	touchCovers()
	tt.Frame()
	a.trimCovers()
	touchCovers()
	tt.Frame()
	if first.image != nil || first.requested {
		t.Fatal("offscreen cover was kept alive or requested again")
	}
	tt.Scroll(at, 0, -1e6)
	tt.Frame()
	if !first.requested || first.coverPending != 1 {
		t.Fatal("returning to the top did not reload the evicted cover once")
	}
}

func pendingSearchCovers(tb testing.TB, jobs chan coverJob, reduced bool) (*app, *ui.Tester) {
	tb.Helper()
	resetEpoch()
	a := &app{
		cfg: &config{}, search: &search{q: "星图"}, section: sectionSearch,
		browse: &browse{srcState: loadState{loaded: true}}, stripsUnder: ui.NewSignal(0),
		coverJobs: jobs, reduceMotion: reduced,
	}
	for i := range searchLibraryMax {
		title := fmt.Sprintf("星图 %02d", i+1)
		a.mangas = append(a.mangas, &manga{id: i + 1, title: title, search: title, path: fmt.Sprintf("/cover/%d", i+1)})
	}
	tt := ui.NewTesterWith(a.searchView, 1280, 800, ui.TesterOptions{
		Now: time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC), Preferences: ui.Preferences{TextScale: 1, ReduceMotion: reduced},
	})
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Advance(400 * time.Millisecond)
	if a.search.lib.scroll == nil || a.search.lib.scroll.MaxX() <= 0 {
		tb.Fatal("missing horizontal search results")
	}
	return a, tt
}

func TestStripCoversRetryNearViewport(t *testing.T) {
	jobs := make(chan coverJob, searchLibraryMax)
	for range cap(jobs) {
		jobs <- coverJob{}
	}
	a, tt := pendingSearchCovers(t, jobs, true)
	first, last := a.mangas[0], a.mangas[len(a.mangas)-1]
	if first.requested {
		t.Fatal("full queue counted as a successful request")
	}
	for range cap(jobs) {
		<-jobs
	}
	touchCovers()
	tt.Frame()
	t.Logf("initial requests after retry: %d of %d", len(jobs), len(a.mangas))
	if !first.requested || last.requested || len(jobs) >= len(a.mangas)/2 {
		t.Errorf("expected only nearby search covers to retry, got %d requests", len(jobs))
	}
	scroll := a.search.lib.scroll
	scroll.ScrollTo(scroll.MaxX(), 0)
	tt.Frame()
	tt.Frame()
	if !last.requested || last.coverPending != 1 {
		t.Fatal("end of strip did not request the last cover")
	}
	checkRefreshCover(t, tt, last)
}

func TestPinnedCoversFollowHorizontalScroll(t *testing.T) {
	resetEpoch()
	src := source{id: "1", name: "虚构图源", lang: "zh"}
	row := &pinRow{items: benchLibrary(30)}
	for _, m := range row.items {
		m.path = fmt.Sprintf("/cover/%d", m.id)
	}
	b := &browse{pins: map[string]*pinRow{src.id: row}}
	a := &app{
		cfg: &config{PinnedSources: []string{src.id}}, section: sectionBrowse, browse: b, reduceMotion: true,
		coverJobs: make(chan coverJob, coverQueue), stripsUnder: ui.NewSignal(0), scale: 1,
	}
	tt := newTester(func() { a.pinRowView(zh, b, &src) })
	defer tt.Close()
	tt.Advance(100 * time.Millisecond)
	first, last := row.items[0], row.items[len(row.items)-1]
	if !first.requested || last.requested || row.scroll == nil || row.scroll.MaxX() <= 0 {
		t.Fatal("expected a scrollable pin row with the first cover requested and the last deferred")
	}
	first.coverPending = 0
	cached := makeSyntheticThumbBitmap(1)
	a.replaceCover(first, cached, 1024)
	touchCovers()
	tt.Frame()
	row.scroll.ScrollTo(row.scroll.MaxX(), 0)
	tt.Frame()
	tt.Frame()
	if !last.requested || last.coverPending != 1 {
		t.Fatal("missing or duplicate request for the last pinned cover")
	}
	checkRefreshCover(t, tt, last)

	// Keep the first thumbnail while a larger one is pending. Defer
	// the upgrade itself until the card is near the viewport again.
	a.scale = 2
	touchCovers()
	tt.Frame()
	if first.coverPending != 0 || first.image != cached {
		t.Fatal("offscreen scale change replaced or requested the first cover")
	}
	row.scroll.ScrollTo(0, 0)
	tt.Frame()
	tt.Frame()
	if first.coverPending != 1 || first.coverPx != a.thumbPx() || first.image != cached {
		t.Fatal("return did not request exactly one upgrade while keeping the old thumbnail")
	}
}

func TestPinnedSkeletonSleepsOffscreen(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduced=%t", reduced), func(t *testing.T) {
			resetEpoch()
			// Hold the first two listings empty and loading. Ordinary sources
			// below them give the real Browse list room to scroll.
			b := &browse{srcState: loadState{loaded: true}, pins: map[string]*pinRow{}}
			a := &app{cfg: &config{}, section: sectionBrowse, browse: b, stripsUnder: ui.NewSignal(0), reduceMotion: reduced}
			for i := range 24 {
				b.sources = append(b.sources, source{id: fmt.Sprint(i + 1), name: fmt.Sprintf("虚构图源 %02d", i+1), lang: "zh"})
			}
			pins := b.sources[:2]
			for _, src := range pins {
				a.cfg.PinnedSources = append(a.cfg.PinnedSources, src.id)
				b.pins[src.id] = &pinRow{loading: true}
			}
			const height = 800
			show := ui.NewSignal(false)
			tt := ui.NewTesterWith(func() { ui.Show(show.Get, a.browseView) }, 1280, height, ui.TesterOptions{
				Preferences: ui.Preferences{TextScale: 1, ReduceMotion: reduced},
			})
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			show.Set(true)
			check := func(hidden int) {
				t.Helper()
				tt.Frame()
				tt.Advance(2 * time.Second)
				for i, src := range pins {
					// Find must still see the whole strip in overscan. An
					// unmounted row would stop its timer even without InView.
					r, ok := tt.Find(joinDot(src.name, zh.BrowseActionPopular()))
					above, inside := r.Y+r.H <= 0, r.Y >= 0 && r.Y+r.H <= height
					if !ok || r.Empty() || i < hidden && !above || i >= hidden && !inside {
						t.Fatalf("%d hidden: unexpected strip %s bounds %v, mounted=%t", hidden, src.name, r, ok)
					}
				}
				want := len(pins) - hidden
				if reduced {
					want = 0
				}
				timers, before := tt.Timers(), tt.Stats()
				tt.Advance(shimmerPeriod)
				after := tt.Stats()
				bindings, frames := after.Bindings-before.Bindings, after.Frames-before.Frames
				if timers != want || tt.Timers() != want {
					t.Errorf("%d hidden: want %d timers, got %d then %d", hidden, want, timers, tt.Timers())
				}
				if want == 0 && (bindings != 0 || frames != 0) {
					t.Errorf("idle placeholders ran %d bindings and %d frames", bindings, frames)
				}
				if want > 0 && (bindings == 0 || frames == 0) {
					t.Errorf("%d visible loading strips stopped animating", want)
				}
			}
			check(0)
			for hidden := 1; hidden <= len(pins); hidden++ {
				// The toolbar and pinned heading precede the strips.
				b.list.ScrollTo(2+hidden, style.Start)
				check(hidden)
			}
			b.list.ScrollTo(0, style.Start)
			check(0)
			checkReactiveInvariants(t, tt)
		})
	}
}

func TestStripShimmerSleepsOffscreen(t *testing.T) {
	jobs := make(chan coverJob, searchLibraryMax)
	a, tt := pendingSearchCovers(t, jobs, false)
	active := tt.Timers()
	// At scale one the strip spans the window. Deliver the visible cards
	// but leave the first request beyond the right edge in flight.
	width := float32(tt.Image().Bounds().Dx())
	var edge ui.Rect
	var label string
	for _, m := range a.mangas {
		if !m.requested || m.coverPending != 1 {
			continue
		}
		name := zh.BrowseCardOpenLabel(m.title)
		r, ok := tt.Find(name)
		if !ok || r.Empty() {
			t.Fatalf("missing requested card %d", m.id)
		}
		if r.X >= width {
			edge, label = r, name
			break
		}
		m.image, m.coverPending = makeSyntheticThumbBitmap(byte(m.id)), 0
	}
	if edge.Empty() {
		t.Fatal("expected a prefetched card beyond the right edge")
	}
	touchCovers()
	checkIdle := func() {
		t.Helper()
		tt.Advance(coverFadeIn + time.Second)
		if r, ok := tt.Find(label); !ok || r.X < width {
			t.Fatalf("expected the pending card outside the window, got %v", r)
		}
		before := tt.Stats()
		tt.Advance(shimmerPeriod)
		after := tt.Stats()
		if tt.Timers() != 0 || after.Bindings != before.Bindings || after.Frames != before.Frames {
			t.Errorf("offscreen loading ran %d bindings and %d frames with %d timers", after.Bindings-before.Bindings, after.Frames-before.Frames, tt.Timers())
		}
	}
	checkSweep := func() {
		t.Helper()
		// A partially exposed card shows the sweep for only part of its cycle.
		visible := tt.Image()
		for range 8 {
			tt.Advance(shimmerPeriod / 8)
			if changedPixels(visible, tt.Image()) >= 100 {
				if resumed := tt.Timers(); active != 1 || resumed != active {
					t.Errorf("expected one shared timer, got %d initially and %d on return", active, resumed)
				}
				return
			}
		}
		t.Error("visible loading covers did not shimmer again")
	}
	checkIdle()
	scroll := a.search.lib.scroll
	scroll.ScrollTo(edge.X+edge.W/2-width, 0)
	tt.Advance(200 * time.Millisecond)
	if r, ok := tt.Find(label); !ok || r.X >= width || r.X+r.W <= width {
		t.Fatalf("expected a partially visible pending card, got %v", r)
	}
	checkSweep()
	scroll.ScrollTo(0, 0)
	checkIdle()
	scroll.ScrollTo(scroll.MaxX(), 0)
	tt.Advance(200 * time.Millisecond)
	checkSweep()
	checkReactiveInvariants(t, tt)
}

// Cover workers are still busy. Advance the clock as the visible loading sweeps run.
func BenchmarkSearchCoverLoading(b *testing.B) {
	jobs := make(chan coverJob, searchLibraryMax)
	_, tt := pendingSearchCovers(b, jobs, false)
	before := tt.Stats()
	b.ReportAllocs()
	for b.Loop() {
		tt.Frame()
	}
	b.ReportMetric(float64(len(jobs)), "requests")
	b.ReportMetric(float64(tt.Stats().Bindings-before.Bindings)/float64(b.N), "bindings/frame")
}
