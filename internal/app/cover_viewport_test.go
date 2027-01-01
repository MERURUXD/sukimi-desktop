package app

import (
	"fmt"
	"testing"
	"time"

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

func TestStripShimmerSleepsOffscreen(t *testing.T) {
	jobs := make(chan coverJob, searchLibraryMax)
	a, tt := pendingSearchCovers(t, jobs, false)
	active := tt.Timers()
	// The remaining covers to the right are still missing.
	for i, m := range a.mangas[:12] {
		m.image, m.coverPending = makeSyntheticThumbBitmap(byte(i+1)), 0
	}
	touchCovers()
	tt.Advance(coverFadeIn + time.Second)
	idle := tt.Timers()
	before := tt.Stats()
	tt.Advance(shimmerPeriod)
	if n := tt.Stats().Bindings - before.Bindings; n > 0 {
		t.Errorf("offscreen cover animations ran %d bindings", n)
	}
	scroll := a.search.lib.scroll
	scroll.ScrollTo(scroll.MaxX(), 0)
	tt.Advance(200 * time.Millisecond)
	visible := tt.Image()
	tt.Advance(shimmerPeriod / 3)
	if changedPixels(visible, tt.Image()) < 100 {
		t.Error("visible loading covers did not shimmer again")
	}
	if resumed := tt.Timers(); active != idle+1 || resumed != active {
		t.Errorf("expected one shared timer only while visible, got %d active, %d idle, %d resumed", active, idle, resumed)
	}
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
