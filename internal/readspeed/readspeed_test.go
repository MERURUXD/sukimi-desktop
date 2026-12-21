package readspeed

import (
	"sync"
	"testing"
	"time"
)

func sample(manga int, mode string, secs, pages int) Sample {
	return Sample{Manga: manga, Session: SessionID(mode), Active: time.Duration(secs) * time.Second, Pages: pages}
}

func inWork(ids ...int) func(int) bool {
	return func(m int) bool {
		for _, id := range ids {
			if id == m {
				return true
			}
		}
		return false
	}
}

func TestSessionIDKeepsMode(t *testing.T) {
	for _, mode := range []string{Paged, Strip, ""} {
		if got := ModeOf(SessionID(mode)); got != mode {
			t.Errorf("ModeOf(SessionID(%q)) = %q", mode, got)
		}
	}
	if len(SessionID(Strip)) > 128 {
		t.Error("ID longer than the server allows")
	}
}

func TestEstimateFallsBackByLevel(t *testing.T) {
	work := []Sample{sample(1, Paged, 60, 20), sample(2, Paged, 60, 20), sample(1, Paged, 90, 30)}
	other := []Sample{sample(9, Paged, 200, 20), sample(9, Paged, 200, 20), sample(9, Paged, 200, 20)}
	p, ok := Estimate(append(work, other...), inWork(1, 2), Paged)
	if !ok || p.Basis != BasisWork || p.PerPage != 3*time.Second {
		t.Fatalf("this work's own pace should win: %+v %v", p, ok)
	}
	p, ok = Estimate(append(work, other...), inWork(1, 2), Strip)
	if !ok || p.Basis != BasisAll {
		t.Fatalf("without strip samples, use everything: %+v %v", p, ok)
	}
	strip := []Sample{sample(9, Strip, 40, 20), sample(9, Strip, 40, 20), sample(9, Strip, 40, 20)}
	p, ok = Estimate(append(work, strip...), inWork(1, 2), Strip)
	if !ok || p.Basis != BasisMode || p.PerPage != 2*time.Second {
		t.Fatalf("strip should use strip samples from other works: %+v %v", p, ok)
	}
}

func TestEstimateDropsBadSamples(t *testing.T) {
	bad := []Sample{
		sample(1, Paged, 60, 2),    // too few pages
		sample(1, Paged, 0, 20),    // no active time
		sample(1, Paged, 10, 30),   // jumping through pages
		sample(1, Paged, 4000, 20), // a long pause
		{Manga: 1, Pages: 20},      // unknown mode, no time
	}
	if _, ok := Estimate(bad, inWork(1), Paged); ok {
		t.Fatal("unusable samples should not give a pace")
	}
	dup := sample(1, Paged, 60, 20)
	if _, ok := Estimate([]Sample{dup, dup, dup}, inWork(1), Paged); ok {
		t.Fatal("the same visit reported three times is one sample")
	}
	if _, ok := Estimate(nil, inWork(1), Paged); ok {
		t.Fatal("no samples, no pace")
	}
}

func TestTypicalPages(t *testing.T) {
	s := []Sample{{PageCount: 20}, {PageCount: 0}, {PageCount: 30}, {PageCount: 24}}
	if got := TypicalPages(s); got != 24 {
		t.Fatalf("TypicalPages = %d", got)
	}
	if TypicalPages(nil) != 0 {
		t.Fatal("no samples should give 0")
	}
}

func TestTypicalPagesFor(t *testing.T) {
	dup := Sample{Manga: 1, Session: "p-dup", PageCount: 100}
	s := []Sample{
		dup,
		dup,
		dup,
		{Manga: 1, Session: "p-1", PageCount: 18},
		{Manga: 1, Session: "p-zero", PageCount: 0},
		{Manga: 1, Session: "p-neg", PageCount: -5},
		{Manga: 2, Session: "p-2", PageCount: 20},
		// Empty session IDs are not deduplicated.
		{Manga: 3, PageCount: 40},
		{Manga: 3, PageCount: 42},
		{Manga: 3, PageCount: 44},
		// Duplicate where the first entry lacks PageCount still keeps the positive count.
		{Manga: 4, Session: "p-late", PageCount: 0},
		{Manga: 4, Session: "p-late", PageCount: 26},
	}
	// Work {1, 2} has deduped page counts [18, 20, 100] -> 20.
	if got := TypicalPagesFor(s, inWork(1, 2)); got != 20 {
		t.Fatalf("work TypicalPagesFor = %d, want 20", got)
	}
	// Work {9} has no usable PageCount -> falls back to global [18, 20, 26, 40, 42, 44, 100] -> 40.
	if got := TypicalPagesFor(s, inWork(9)); got != 40 {
		t.Fatalf("fallback TypicalPagesFor = %d, want 40", got)
	}
	if got := TypicalPagesFor(s, nil); got != 40 {
		t.Fatalf("nil inWork TypicalPagesFor = %d, want 40", got)
	}
	if got := TypicalPagesFor(s, inWork(4)); got != 26 {
		t.Fatalf("late positive PageCount = %d, want 26", got)
	}
	if got := TypicalPagesFor([]Sample{{Manga: 1, PageCount: 0}, {Manga: 1, PageCount: -1}}, inWork(1)); got != 0 {
		t.Fatalf("only non-positive PageCount = %d, want 0", got)
	}
	if got := TypicalPagesFor(nil, inWork(1)); got != 0 {
		t.Fatalf("nil samples = %d, want 0", got)
	}
}

func TestEstimateRemaining(t *testing.T) {
	pace := Pace{PerPage: 10 * time.Second, Basis: BasisWork, Samples: 3}

	tests := []struct {
		name     string
		pace     Pace
		chapters []ChapterRemaining
		typical  int
		want     time.Duration
		wantOK   bool
	}{
		{
			name:   "invalid zero pace",
			pace:   Pace{},
			wantOK: false,
		},
		{
			name:   "invalid negative pace",
			pace:   Pace{PerPage: -time.Second},
			wantOK: false,
		},
		{
			name:     "empty chapters with valid pace",
			pace:     pace,
			chapters: nil,
			want:     0,
			wantOK:   true,
		},
		{
			name: "all read skips unknown page counts",
			pace: pace,
			chapters: []ChapterRemaining{
				{Pages: 0, Read: true},
				{Pages: -1, Read: true},
			},
			typical: 0,
			want:    0,
			wantOK:  true,
		},
		{
			name: "known and resumed chapters clamp LastPage",
			pace: pace,
			chapters: []ChapterRemaining{
				{Pages: 20, LastPage: 0},
				{Pages: 20, LastPage: 5},
				{Pages: 20, LastPage: -3}, // clamps to 0 -> 20 left
				{Pages: 20, LastPage: 25}, // clamps to 0 left
				{Pages: 30, Read: true},
			},
			typical: 0,
			want:    (20 + 15 + 20) * 10 * time.Second,
			wantOK:  true,
		},
		{
			name: "unknown size uses typicalPages",
			pace: pace,
			chapters: []ChapterRemaining{
				{Pages: 10, LastPage: 2},
				{Pages: 0, LastPage: 4},
				{Pages: -2, LastPage: 0},
			},
			typical: 18,
			want:    (8 + 14 + 18) * 10 * time.Second,
			wantOK:  true,
		},
		{
			name: "unknown size without typicalPages fails",
			pace: pace,
			chapters: []ChapterRemaining{
				{Pages: 10, LastPage: 0},
				{Pages: 0, LastPage: 0},
			},
			typical: 0,
			want:    0,
			wantOK:  false,
		},
		{
			name: "unknown size with negative typicalPages fails",
			pace: pace,
			chapters: []ChapterRemaining{
				{Pages: 0, LastPage: 0},
			},
			typical: -5,
			want:    0,
			wantOK:  false,
		},
		{
			name: "all unread finished at LastPage returns zero true",
			pace: pace,
			chapters: []ChapterRemaining{
				{Pages: 12, LastPage: 12},
			},
			typical: 0,
			want:    0,
			wantOK:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := EstimateRemaining(tc.pace, tc.chapters, tc.typical)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("EstimateRemaining() = (%v, %v), want (%v, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestIndexMatchesEstimateAndTypicalPages(t *testing.T) {
	dup := Sample{Manga: 1, Session: SessionID(Paged), Active: 60 * time.Second, Pages: 20, PageCount: 22}
	samples := []Sample{
		dup, dup, dup,
		{Manga: 1, Session: SessionID(Paged), Active: 80 * time.Second, Pages: 20, PageCount: 24},
		{Manga: 2, Session: SessionID(Paged), Active: 100 * time.Second, Pages: 20, PageCount: 26},
		// Bad samples that must be filtered out identically.
		{Manga: 1, Session: SessionID(Paged), Active: 60 * time.Second, Pages: 2, PageCount: 0},
		{Manga: 1, Session: SessionID(Paged), Active: 0, Pages: 20, PageCount: -4},
		{Manga: 1, Session: SessionID(Paged), Active: 10 * time.Second, Pages: 30},
		{Manga: 1, Session: SessionID(Paged), Active: 4000 * time.Second, Pages: 20},
		// Strip samples on another work (BasisMode for Strip on work {1, 2}).
		{Manga: 9, Session: SessionID(Strip), Active: 40 * time.Second, Pages: 20, PageCount: 30},
		{Manga: 9, Session: SessionID(Strip), Active: 60 * time.Second, Pages: 20, PageCount: 32},
		{Manga: 10, Session: SessionID(Strip), Active: 80 * time.Second, Pages: 20, PageCount: 34},
		// Legacy sample without mode prefix.
		{Manga: 11, Session: "legacy-1", Active: 120 * time.Second, Pages: 20, PageCount: 40},
		// Extra manga to exercise the large-slice dedup branch in uniqueIDs.
		{Manga: 20, Session: SessionID(Paged), Active: 200 * time.Second, Pages: 20, PageCount: 50},
	}
	idx := NewIndex(samples)

	var nilIdx *Index
	if _, ok := nilIdx.Estimate([]int{1}, Paged); ok || nilIdx.TypicalPages([]int{1}) != 0 {
		t.Fatal("nil Index should return zero values")
	}

	largeWithDup := []int{1, 2, 1, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 20}
	cases := []struct {
		name      string
		ids       []int
		mode      string
		wantBasis Basis
	}{
		{"work paged multi", []int{1, 2}, Paged, BasisWork},
		{"work paged duplicate id", []int{1, 1}, Paged, BasisMode},
		{"work single strip", []int{9}, Strip, BasisMode},
		{"work single paged fallback mode", []int{9}, Paged, BasisMode},
		{"work empty mode", []int{99}, "", BasisAll},
		{"empty ids paged", nil, Paged, BasisMode},
		{"large work with duplicates", largeWithDup, Paged, BasisWork},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantPace, wantOK := Estimate(samples, inWork(tc.ids...), tc.mode)
			gotPace, gotOK := idx.Estimate(tc.ids, tc.mode)
			if gotOK != wantOK || gotPace != wantPace {
				t.Fatalf("Index.Estimate = (%+v, %v), want (%+v, %v)", gotPace, gotOK, wantPace, wantOK)
			}
			if gotOK && gotPace.Basis != tc.wantBasis {
				t.Fatalf("Index.Estimate basis = %v, want %v", gotPace.Basis, tc.wantBasis)
			}
			wantPages := TypicalPagesFor(samples, inWork(tc.ids...))
			gotPages := idx.TypicalPages(tc.ids)
			if gotPages != wantPages {
				t.Fatalf("Index.TypicalPages = %d, want %d", gotPages, wantPages)
			}
		})
	}

	// Empty index returns no pace and 0 typical pages.
	empty := NewIndex(nil)
	if _, ok := empty.Estimate([]int{1}, Paged); ok || empty.TypicalPages([]int{1}) != 0 {
		t.Fatal("empty Index should return no pace and 0 pages")
	}

	// All-level fallback when no mode has MinSamples.
	mixed := NewIndex([]Sample{
		sample(1, Paged, 60, 20),
		sample(2, Strip, 40, 20),
		{Manga: 3, Session: "old-1", Active: 80 * time.Second, Pages: 20},
	})
	if p, ok := mixed.Estimate([]int{1}, Paged); !ok || p.Basis != BasisAll || p.PerPage != 3*time.Second || p.Samples != 3 {
		t.Fatalf("mixed fallback = (%+v, %v), want BasisAll 3s/page n=3", p, ok)
	}

	// Concurrent reads on the immutable Index must be race-free.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				idx.Estimate([]int{1, 2}, Paged)
				idx.Estimate([]int{9}, Strip)
				idx.Estimate([]int{99}, "")
				idx.TypicalPages([]int{1, 2})
				idx.TypicalPages(nil)
				idx.EstimateWorkOnly([]int{1, 2}, Paged)
				idx.TypicalPagesWorkOnly([]int{1, 2})
			}
		})
	}
	wg.Wait()
}

func TestWorkOnlyEstimateAndTypicalPagesNeverFallbackGlobal(t *testing.T) {
	otherSamples := []Sample{
		{Manga: 99, Session: SessionID(Paged), Active: 300 * time.Second, Pages: 10, PageCount: 24},
		{Manga: 99, Session: SessionID(Paged), Active: 300 * time.Second, Pages: 10, PageCount: 24},
		{Manga: 99, Session: SessionID(Paged), Active: 300 * time.Second, Pages: 10, PageCount: 24},
		{Manga: 99, Session: SessionID(Strip), Active: 150 * time.Second, Pages: 10, PageCount: 24},
		{Manga: 99, Session: SessionID(Strip), Active: 150 * time.Second, Pages: 10, PageCount: 24},
		{Manga: 99, Session: SessionID(Strip), Active: 150 * time.Second, Pages: 10, PageCount: 24},
	}

	// Only other works have samples -> work-only returns no pace and 0 typical pages.
	idx := NewIndex(otherSamples)
	if _, ok := idx.EstimateWorkOnly([]int{1}, Paged); ok {
		t.Fatal("EstimateWorkOnly must not fall back to other works")
	}
	if got := idx.TypicalPagesWorkOnly([]int{1}); got != 0 {
		t.Fatalf("TypicalPagesWorkOnly = %d, want 0 when work has no page counts", got)
	}
	if _, ok := (*Index)(nil).EstimateWorkOnly([]int{1}, Paged); ok || (*Index)(nil).TypicalPagesWorkOnly([]int{1}) != 0 {
		t.Fatal("nil Index must return no pace and 0 pages")
	}
	if _, ok := idx.EstimateWorkOnly(nil, Paged); ok || idx.TypicalPagesWorkOnly(nil) != 0 {
		t.Fatal("empty mangaIDs must return no pace and 0 pages")
	}

	// Same work with mixed/unrecorded modes (>= MinSamples) falls back to BasisWorkAll, never to 99.
	mixed := append(append([]Sample{}, otherSamples...),
		Sample{Manga: 1, Session: SessionID(Paged), Active: 100 * time.Second, Pages: 10},
		Sample{Manga: 1, Session: SessionID(Strip), Active: 80 * time.Second, Pages: 10},
		Sample{Manga: 1, Session: "legacy-1", Active: 120 * time.Second, Pages: 10},
	)
	idxMixed := NewIndex(mixed)
	p, ok := idxMixed.EstimateWorkOnly([]int{1}, Paged)
	if !ok || p.Basis != BasisWorkAll || p.PerPage != 10*time.Second || p.Samples != 3 {
		t.Fatalf("EstimateWorkOnly(mixed same work) = (%+v, %v), want BasisWorkAll 10s/p n=3", p, ok)
	}
	if got := idxMixed.TypicalPagesWorkOnly([]int{1}); got != 0 {
		t.Fatalf("TypicalPagesWorkOnly(work without PageCount) = %d, want 0", got)
	}

	// Multi-source work aggregates across unique member IDs.
	multi := append(append([]Sample{}, otherSamples...),
		Sample{Manga: 10, Session: SessionID(Paged), Active: 150 * time.Second, Pages: 10, PageCount: 16},
		Sample{Manga: 10, Session: SessionID(Paged), Active: 180 * time.Second, Pages: 10, PageCount: 20},
		Sample{Manga: 20, Session: SessionID(Paged), Active: 210 * time.Second, Pages: 10, PageCount: 22},
		Sample{Manga: 20, Session: SessionID(Strip), Active: 50 * time.Second, Pages: 10, PageCount: 40},
	)
	idxMulti := NewIndex(multi)
	p, ok = idxMulti.EstimateWorkOnly([]int{10, 20, 10}, Paged)
	if !ok || p.Basis != BasisWork || p.PerPage != 18*time.Second || p.Samples != 3 {
		t.Fatalf("EstimateWorkOnly(multi with dup ID) = (%+v, %v), want BasisWork 18s/p n=3", p, ok)
	}
	if got := idxMulti.TypicalPagesWorkOnly([]int{10, 20, 10}); got != 22 {
		t.Fatalf("TypicalPagesWorkOnly(multi with dup ID) = %d, want 22", got)
	}
}
