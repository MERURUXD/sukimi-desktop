package readspeed

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

func sampleWithPages(manga int, mode string, secs, pages, pageCount int) Sample {
	return Sample{
		Manga:     manga,
		Session:   SessionID(mode),
		Active:    time.Duration(secs) * time.Second,
		Pages:     pages,
		PageCount: pageCount,
	}
}

func TestWorkSnapshotChapterEstimates(t *testing.T) {
	samples := []Sample{
		// Work 1 paged: 30s/page, typical 20 pages.
		sampleWithPages(1, Paged, 300, 10, 20),
		sampleWithPages(1, Paged, 300, 10, 20),
		sampleWithPages(1, Paged, 300, 10, 20),
		// Work 2 strip: 10s/page, typical 40 pages.
		sampleWithPages(2, Strip, 100, 10, 40),
		sampleWithPages(2, Strip, 100, 10, 40),
		sampleWithPages(2, Strip, 100, 10, 40),
	}
	idx := NewIndex(samples)

	paged := idx.NewWorkSnapshot([]int{1}, Paged)
	if !paged.HasPace || paged.Pace.Basis != BasisWork || paged.Pace.PerPage != 30*time.Second || paged.Typical != 20 {
		t.Fatalf("unexpected paged snapshot: %+v", paged)
	}

	// Single chapter total with explicit page count.
	est, ok := paged.EstimateChapter(12)
	if !ok || !est.OK() || est.Pages != 12 || est.Duration != 6*time.Minute {
		t.Fatalf("EstimateChapter(12) = (%+v, %v), want 6m/12p", est, ok)
	}

	// Unknown page count falls back to work typical (20).
	est, ok = paged.EstimateChapter(0)
	if !ok || est.Pages != 20 || est.Duration != 10*time.Minute {
		t.Fatalf("EstimateChapter(0) = (%+v, %v), want 10m/20p", est, ok)
	}

	// Open chapter on page 0 (1 / 10): 9 pages left.
	est, ok = paged.EstimateChapterRemaining(ChapterInput{Pages: 10}, 0)
	if !ok || est.Pages != 9 || est.Duration != 270*time.Second {
		t.Fatalf("open page 0 = (%+v, %v), want 270s/9p", est, ok)
	}

	// Open double-page spread showing pages 2-3 (3-4 / 10): lastVisible=3 -> 6 pages left.
	est, ok = paged.EstimateChapterRemaining(ChapterInput{Pages: 10}, 3)
	if !ok || est.Pages != 6 || est.Duration != 180*time.Second {
		t.Fatalf("open spread lastVisible=3 = (%+v, %v), want 180s/6p", est, ok)
	}

	// Open final page (lastVisible=9 of 10): genuine 0 with ok=true.
	est, ok = paged.EstimateChapterRemaining(ChapterInput{Pages: 10}, 9)
	if !ok || !est.OK() || est.Pages != 0 || est.Duration != 0 {
		t.Fatalf("open final page = (%+v, %v), want (0, true)", est, ok)
	}

	// Unopened/list chapter (lastVisible < 0) resumes from saved LastPage.
	est, ok = paged.EstimateChapterRemaining(ChapterInput{Pages: 10, LastPage: 6}, -1)
	if !ok || est.Pages != 4 || est.Duration != 120*time.Second {
		t.Fatalf("saved LastPage=6 = (%+v, %v), want 120s/4p", est, ok)
	}

	// Read chapter returns genuine 0 with ok=true even if Pages is unknown.
	est, ok = paged.EstimateChapterRemaining(ChapterInput{Pages: 0, Read: true}, -1)
	if !ok || !est.OK() || est.Duration != 0 {
		t.Fatalf("read chapter = (%+v, %v), want (0, true)", est, ok)
	}

	// Strip mode uses strip samples, not paged samples.
	strip := idx.NewWorkSnapshot([]int{2}, Strip)
	if !strip.HasPace || strip.Pace.Basis != BasisWork || strip.Pace.PerPage != 10*time.Second || strip.Typical != 40 {
		t.Fatalf("unexpected strip snapshot: %+v", strip)
	}

	// Empty index returns unknown, never 0/ok=true even for read chapters.
	empty := NewIndex(nil).NewWorkSnapshot([]int{1}, Paged)
	if _, ok := empty.EstimateChapter(10); ok {
		t.Fatal("empty index EstimateChapter should be false")
	}
	if _, ok := empty.EstimateChapterRemaining(ChapterInput{Pages: 10, Read: true}, -1); ok {
		t.Fatal("empty index EstimateChapterRemaining on read chapter should be false")
	}

	// Pace known, no page count anywhere (neither chapter nor typical) -> ok=false.
	noTypical := NewIndex([]Sample{
		sample(1, Paged, 300, 10),
		sample(1, Paged, 300, 10),
		sample(1, Paged, 300, 10),
	}).NewWorkSnapshot([]int{1}, Paged)
	if _, ok := noTypical.EstimateChapter(0); ok {
		t.Fatal("unknown page count without typical should be false")
	}
	if _, ok := noTypical.EstimateChapterRemaining(ChapterInput{Pages: 0}, -1); ok {
		t.Fatal("unknown unread chapter without typical should be false")
	}
}

func TestAggregateUnifiedDedupAndIsolation(t *testing.T) {
	// 1) Real workch.Unify: two sources with matching chapters produce workch.Same rows.
	u := workch.Unify(10, []workch.Source{
		{
			Manga: 10,
			Chapters: []workch.Chapter{
				{ID: 101, Name: "第 1 话"},
				{ID: 102, Name: "第 2 话"},
				{ID: 103, Name: "第 3 话"},
			},
		},
		{
			Manga: 20,
			Chapters: []workch.Chapter{
				{ID: 201, Name: "第 1 话"},
				{ID: 202, Name: "第 2 话"},
				{ID: 203, Name: "第 3 话"},
			},
		},
	}, nil)
	if len(u.Sequences) != 1 {
		t.Fatalf("expected 1 unified sequence, got %d", len(u.Sequences))
	}
	for _, e := range u.Sequences[0].Entries {
		if e.Match != workch.Same {
			t.Fatalf("expected Same match for aligned chapters, got %v", e.Match)
		}
	}

	byRef := map[workch.Ref]ChapterInput{
		// Ch 1: read on source 20, unread on source 10 -> logical chapter is READ.
		{Manga: 10, Chapter: 101}: {ID: 101, Pages: 20, LastPage: 2, Read: false},
		{Manga: 20, Chapter: 201}: {ID: 201, Pages: 22, LastPage: 0, Read: true},
		// Ch 2: unread on both; source 10 has unknown pages (0), source 20 has 24 pages;
		// source 10 has LastPage 5, source 20 has LastPage 9 -> 24 - 9 = 15 pages left.
		{Manga: 10, Chapter: 102}: {ID: 102, Pages: 0, LastPage: 5, Read: false},
		{Manga: 20, Chapter: 202}: {ID: 202, Pages: 24, LastPage: 9, Read: false},
		// Ch 3: source 10 has 18 pages, source 20 has 20 pages, neither started -> 20 pages left.
		{Manga: 10, Chapter: 103}: {ID: 103, Pages: 18, LastPage: 0, Read: false},
		{Manga: 20, Chapter: 203}: {ID: 203, Pages: 20, LastPage: 0, Read: false},
	}

	idx := NewIndex([]Sample{
		sample(10, Paged, 100, 10),
		sample(10, Paged, 100, 10),
		sample(10, Paged, 100, 10),
	})
	snap := idx.NewWorkSnapshot([]int{10, 20}, Paged)
	est, ok := snap.EstimateWorkCatchUp(u, byRef)
	if !ok || est.Pages != 35 || est.Duration != 350*time.Second {
		t.Fatalf("unified catch-up = (%+v, %v), want 35p / 350s", est, ok)
	}
}

func TestAggregateUnifiedNeverMergesAmbiguousOrCrossSequence(t *testing.T) {
	sharedKey := workch.Key{Kind: workch.Regular, Num: 500} // Same key across both sequences.
	rA1 := workch.Ref{Manga: 1, Chapter: 1}
	rA2 := workch.Ref{Manga: 2, Chapter: 2}
	rSeq0 := workch.Ref{Manga: 1, Chapter: 5}
	rSeq1 := workch.Ref{Manga: 3, Chapter: 5}

	u := workch.Unified{
		Sequences: []workch.Sequence{
			{
				Members: []int{1, 2},
				Entries: []workch.Entry{
					// Two Ambiguous rows sharing the same Conflict ID and Key.Num must NOT merge.
					{Key: workch.Key{Kind: workch.Regular, Num: 100, Ref: rA1}, Match: workch.Ambiguous, Conflict: 1, Versions: []workch.Ref{rA1}},
					{Key: workch.Key{Kind: workch.Regular, Num: 100, Ref: rA2}, Match: workch.Ambiguous, Conflict: 1, Versions: []workch.Ref{rA2}},
					// Single row in sequence 0 with sharedKey.
					{Key: sharedKey, Match: workch.Single, Versions: []workch.Ref{rSeq0}},
				},
			},
			{
				Members: []int{3},
				Entries: []workch.Entry{
					// Single row in sequence 1 with the exact same Key must NOT merge with sequence 0.
					{Key: sharedKey, Match: workch.Single, Versions: []workch.Ref{rSeq1}},
				},
			},
		},
	}

	byRef := map[workch.Ref]ChapterInput{
		// Reading rA1 must NOT mark rA2 read.
		rA1: {ID: 1, Pages: 10, Read: true},
		rA2: {ID: 2, Pages: 12, LastPage: 2, Read: false}, // 10 left
		// Reading rSeq0 must NOT mark rSeq1 read.
		rSeq0: {ID: 5, Pages: 20, LastPage: 5, Read: false}, // 15 left
		rSeq1: {ID: 5, Pages: 14, LastPage: 4, Read: false}, // 10 left
	}

	idx := NewIndex([]Sample{
		sample(1, Paged, 100, 10),
		sample(1, Paged, 100, 10),
		sample(1, Paged, 100, 10),
	})
	snap := idx.NewWorkSnapshot([]int{1, 2, 3}, Paged)
	est, ok := snap.EstimateWorkCatchUp(u, byRef)
	if !ok || est.Pages != 35 || est.Duration != 350*time.Second {
		t.Fatalf("ambiguous/cross-seq catch-up = (%+v, %v), want 35p / 350s", est, ok)
	}
}

func TestAggregateUnifiedMissingRefNeverUndercounts(t *testing.T) {
	r1 := workch.Ref{Manga: 1, Chapter: 1}
	r2 := workch.Ref{Manga: 2, Chapter: 2}
	idx := NewIndex([]Sample{
		sampleWithPages(1, Paged, 100, 10, 20), // Typical=20 must NOT mask missing refs!
		sampleWithPages(1, Paged, 100, 10, 20),
		sampleWithPages(1, Paged, 100, 10, 20),
	})
	snap := idx.NewWorkSnapshot([]int{1, 2}, Paged)
	if snap.Typical != 20 {
		t.Fatalf("expected Typical=20, got %d", snap.Typical)
	}

	// Same row: neither ref present -> ok=false even with Typical > 0.
	sameU := workch.Unified{
		Sequences: []workch.Sequence{
			{
				Members: []int{1, 2},
				Entries: []workch.Entry{
					{Key: workch.Key{Kind: workch.Regular, Num: 100}, Match: workch.Same, Versions: []workch.Ref{r1, r2}},
				},
			},
		},
	}
	if _, ok := AggregateUnified(sameU, map[workch.Ref]ChapterInput{}); ok {
		t.Fatal("AggregateUnified should return false when Same row has no present refs")
	}
	if _, ok := snap.EstimateWorkCatchUp(sameU, map[workch.Ref]ChapterInput{}); ok {
		t.Fatal("missing refs with Typical > 0 should return ok=false")
	}

	// Same row: only r1 present and UNREAD -> r2 missing could be read or have better pages -> ok=false.
	if _, ok := snap.EstimateWorkCatchUp(sameU, map[workch.Ref]ChapterInput{
		r1: {ID: 1, Pages: 10, Read: false},
	}); ok {
		t.Fatal("unread Same row with missing sibling ref should return ok=false even with Typical > 0")
	}

	// Same row: only r1 present and READ -> logical chapter counts as read (0, ok=true).
	est, ok := snap.EstimateWorkCatchUp(sameU, map[workch.Ref]ChapterInput{
		r1: {ID: 1, Pages: 10, Read: true},
	})
	if !ok || est.Duration != 0 {
		t.Fatalf("read r1 should yield (0, true), got (%+v, %v)", est, ok)
	}

	// Single and Ambiguous rows with missing ref -> ok=false even with Typical > 0.
	for _, kind := range []workch.MatchKind{workch.Single, workch.Ambiguous} {
		u := workch.Unified{
			Sequences: []workch.Sequence{
				{
					Members: []int{1},
					Entries: []workch.Entry{
						{Key: workch.Key{Kind: workch.Regular, Num: 100, Ref: r1}, Match: kind, Versions: []workch.Ref{r1}},
					},
				},
			},
		}
		if _, ok := snap.EstimateWorkCatchUp(u, map[workch.Ref]ChapterInput{}); ok {
			t.Fatalf("match kind %v with missing ref and Typical > 0 should return ok=false", kind)
		}
	}
}

func TestEstimateContinueAndBatchHelpers(t *testing.T) {
	idx := NewIndex([]Sample{
		sample(1, Paged, 300, 10), // 30s/page, no PageCount -> typical=0
		sample(1, Paged, 300, 10),
		sample(1, Paged, 300, 10),
	})
	snap := idx.NewWorkSnapshot([]int{1}, Paged)

	// Target known (10 - 4 = 6 pages = 3m), another chapter has unknown pages (0) -> CatchUp unknown.
	cont, ok := snap.EstimateContinue(
		ChapterInput{ID: 1, Pages: 10, LastPage: 4},
		WorkInput{MangaIDs: []int{1}, Mode: Paged, Chapters: []ChapterInput{
			{ID: 1, Pages: 10, LastPage: 4},
			{ID: 2, Pages: 0},
		}},
	)
	if !ok || !cont.Chapter.OK() || cont.Chapter.Duration != 3*time.Minute {
		t.Fatalf("continue chapter = (%+v, %v), want 3m", cont.Chapter, ok)
	}
	if cont.CatchUp.OK() {
		t.Fatalf("continue catch-up should be unknown when a chapter lacks pages: %+v", cont.CatchUp)
	}

	// Target unknown -> ok=false.
	if _, ok := snap.EstimateContinue(ChapterInput{ID: 1, Pages: 0}, WorkInput{}); ok {
		t.Fatal("continue with unknown target pages should return ok=false")
	}

	// Batch lookup omits unknown works and preserves genuine 0 for all-read works.
	batch := idx.EstimateWorks(map[int]WorkInput{
		1: {MangaIDs: []int{1}, Mode: Paged, Chapters: []ChapterInput{{ID: 1, Pages: 10, Read: false}}},
		2: {MangaIDs: []int{1}, Mode: Paged, Chapters: []ChapterInput{{ID: 2, Pages: 10, Read: true}}},
		3: {MangaIDs: []int{1}, Mode: Paged, Chapters: []ChapterInput{{ID: 3, Pages: 0, Read: false}}},
	})
	if len(batch) != 2 {
		t.Fatalf("batch len = %d, want 2 (unknown omitted): %+v", len(batch), batch)
	}
	if _, exists := batch[3]; exists {
		t.Fatal("unknown work 3 must not be present in batch map")
	}
	if mins, ok := EstimatedMinutes(batch[1]); !ok || mins != 5 {
		t.Fatalf("EstimatedMinutes(5m) = (%d, %v), want (5, true)", mins, ok)
	}
	if mins, ok := EstimatedMinutes(batch[2]); !ok || mins != 0 {
		t.Fatalf("EstimatedMinutes(all read) = (%d, %v), want (0, true)", mins, ok)
	}

	// Canonical DurationMinutes contract (shared with smart shelves #370).
	for _, tc := range []struct {
		name   string
		d      time.Duration
		want   int
		wantOK bool
	}{
		{"negative", -time.Second, 0, false},
		{"0s", 0, 0, true},
		{"30s", 30 * time.Second, 1, true},
		{"59s", 59 * time.Second, 1, true},
		{"1m", time.Minute, 1, true},
		{"10m01s", 10*time.Minute + time.Second, 10, true},
		{"10m20s", 10*time.Minute + 20*time.Second, 10, true},
		{"10m30s", 10*time.Minute + 30*time.Second, 11, true},
	} {
		t.Run("DurationMinutes/"+tc.name, func(t *testing.T) {
			got, ok := DurationMinutes(tc.d)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("DurationMinutes(%v) = (%d, %v), want (%d, %v)", tc.d, got, ok, tc.want, tc.wantOK)
			}
			estGot, estOK := EstimatedMinutes(WorkEstimate{Status: EstimateReady, Duration: tc.d})
			if estOK != tc.wantOK || estGot != tc.want {
				t.Fatalf("EstimatedMinutes(%v) = (%d, %v), want (%d, %v)", tc.d, estGot, estOK, tc.want, tc.wantOK)
			}
		})
	}

	// Unknown EstimatedMinutes returns (0, false).
	if got, ok := EstimatedMinutes(WorkEstimate{Status: EstimateUnknown}); ok || got != 0 {
		t.Fatalf("EstimatedMinutes(unknown) = (%d, %v), want (0, false)", got, ok)
	}
}

func TestWorkOnlySnapshotBehavior(t *testing.T) {
	idx := NewIndex([]Sample{
		// Global samples on another manga with known pace and PageCount.
		{Manga: 99, Session: SessionID(Paged), Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: 99, Session: SessionID(Paged), Active: 300 * time.Second, Pages: 10, PageCount: 20},
		{Manga: 99, Session: SessionID(Paged), Active: 300 * time.Second, Pages: 10, PageCount: 20},
		// Work 1 has enough pace samples across modes, but no PageCount.
		{Manga: 1, Session: SessionID(Paged), Active: 100 * time.Second, Pages: 10},
		{Manga: 1, Session: SessionID(Strip), Active: 100 * time.Second, Pages: 10},
		{Manga: 1, Session: "legacy-1", Active: 100 * time.Second, Pages: 10},
	})

	snap := idx.NewWorkOnlySnapshot([]int{1}, Paged)
	if !snap.HasPace || snap.Pace.Basis != BasisWorkAll || snap.Pace.PerPage != 10*time.Second {
		t.Fatalf("snap = %+v, want BasisWorkAll 10s/p", snap)
	}
	if snap.Typical != 0 {
		t.Fatalf("snap.Typical = %d, want 0", snap.Typical)
	}
	if _, ok := snap.EstimateCatchUp([]ChapterInput{{ID: 1, Pages: 0}}); ok {
		t.Fatal("unknown-page chapter must not borrow global TypicalPages in work-only snapshot")
	}
	est, ok := snap.EstimateCatchUp([]ChapterInput{{ID: 1, Pages: 12}})
	if !ok || est.Duration != 2*time.Minute || est.Pace.Basis != BasisWorkAll {
		t.Fatalf("known-page catch-up = (%+v, %v), want 2m BasisWorkAll", est, ok)
	}
}
