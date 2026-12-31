package readahead

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

func seqChapters(start, count, idBase int) []workch.Chapter {
	out := make([]workch.Chapter, count)
	for i := range count {
		num := start + i
		out[i] = workch.Chapter{
			ID:   idBase + num,
			Name: fmt.Sprintf("第%d话", num),
		}
	}
	return out
}

func TestClamp(t *testing.T) {
	tests := []struct {
		in, want int
	}{
		{-100, 0},
		{-1, 0},
		{0, 0},
		{1, 1},
		{3, 3},
		{backend.MaxDownloadAhead, backend.MaxDownloadAhead},
		{backend.MaxDownloadAhead + 1, backend.MaxDownloadAhead},
		{1000, backend.MaxDownloadAhead},
	}
	for _, tc := range tests {
		if got := Clamp(tc.in); got != tc.want {
			t.Errorf("Clamp(%d) = %d; want %d", tc.in, got, tc.want)
		}
	}
}

func TestPlanMultiWindowShiftAndIdempotency(t *testing.T) {
	u := workch.Unify(1, []workch.Source{
		{Manga: 1, Title: "Test", Chapters: seqChapters(10, 8, 0)},
	}, nil)

	ch10 := workch.Ref{Manga: 1, Chapter: 10}
	p10 := workch.Start(u, ch10)
	plan10 := PlanMulti(u, p10, ch10, 3, nil, nil)
	if plan10.Stop != StopCountReached {
		t.Fatalf("plan10.Stop = %v; want %v", plan10.Stop, StopCountReached)
	}
	want10 := []int{11, 12, 13}
	if plan10.Window.Anchor != 10 || !slices.Equal(plan10.Window.Chapters, want10) {
		t.Fatalf("plan10.Window = %+v; want anchor=10 chapters=%v", plan10.Window, want10)
	}
	// Verify input path was NOT mutated.
	if got := p10.Steps(); len(got) != 1 || got[0].Ref != ch10 || p10.Stable() != 1 {
		t.Fatalf("input path mutated: steps=%v stable=%d", got, p10.Stable())
	}

	// Re-planning the same chapter yields Unchanged: true.
	plan10Again := PlanMulti(u, p10, ch10, 3, nil, nil)
	dSame := Diff(plan10.Window, plan10Again.Window)
	if !dSame.Unchanged || len(dSame.Added) != 0 || len(dSame.Removed) != 0 {
		t.Fatalf("Diff(same) = %+v; want Unchanged=true", dSame)
	}

	// Entering ch 11 shifts window to ch 12-14: only ch 14 is new.
	ch11 := workch.Ref{Manga: 1, Chapter: 11}
	p11 := p10.Enter(u, workch.Step{Ref: ch11, Via: workch.Continue})
	plan11 := PlanMulti(u, p11, ch11, 3, nil, nil)
	want11 := []int{12, 13, 14}
	if plan11.Window.Anchor != 11 || !slices.Equal(plan11.Window.Chapters, want11) {
		t.Fatalf("plan11.Window = %+v; want anchor=11 chapters=%v", plan11.Window, want11)
	}
	dShift := Diff(plan10.Window, plan11.Window)
	if dShift.Unchanged || !slices.Equal(dShift.Added, []int{14}) || !slices.Equal(dShift.Removed, []int{11}) {
		t.Fatalf("Diff(ch10->ch11) = %+v; want added=[14] removed=[11]", dShift)
	}
}

func TestPlanMultiZeroAndClamp(t *testing.T) {
	u := workch.Unify(1, []workch.Source{
		{Manga: 1, Title: "Test", Chapters: seqChapters(1, 60, 0)},
	}, nil)
	at := workch.Ref{Manga: 1, Chapter: 1}
	p := workch.Start(u, at)

	zero := PlanMulti(u, p, at, 0, nil, nil)
	if zero.Window.Anchor != 0 || len(zero.Window.Chapters) != 0 || zero.Stop != StopCountReached {
		t.Fatalf("count=0 plan = %+v; want empty cleared window", zero)
	}

	neg := PlanMulti(u, p, at, -5, nil, nil)
	if neg.Window.Anchor != 0 || len(neg.Window.Chapters) != 0 || neg.Stop != StopCountReached {
		t.Fatalf("count=-5 plan = %+v; want empty cleared window", neg)
	}

	big := PlanMulti(u, p, at, 999, nil, nil)
	if len(big.Window.Chapters) != backend.MaxDownloadAhead || big.Stop != StopCountReached {
		t.Fatalf("count=999 len=%d stop=%v; want %d %v",
			len(big.Window.Chapters), big.Stop, backend.MaxDownloadAhead, StopCountReached)
	}
}

func TestPlanMultiDoesNotMutatePathWithExistingTail(t *testing.T) {
	u := workch.Unify(1, []workch.Source{
		{Manga: 1, Title: "Test", Chapters: seqChapters(1, 6, 0)},
	}, nil)
	ch1 := workch.Ref{Manga: 1, Chapter: 1}
	ch2 := workch.Ref{Manga: 1, Chapter: 2}
	p := workch.Start(u, ch1).Enter(u, workch.Step{Ref: ch2, Via: workch.Continue})
	before := slices.Clone(p.Steps())
	stableBefore := p.Stable()

	plan := PlanMulti(u, p, ch1, 4, nil, nil)
	if !slices.Equal(plan.Window.Chapters, []int{2, 3, 4, 5}) {
		t.Fatalf("plan chapters = %v; want [2 3 4 5]", plan.Window.Chapters)
	}
	if !slices.Equal(p.Steps(), before) || p.Stable() != stableBefore {
		t.Fatalf("input path mutated: before=%v after=%v", before, p.Steps())
	}
}

func TestPlanMultiStopEnd(t *testing.T) {
	u := workch.Unify(1, []workch.Source{
		{Manga: 1, Title: "Test", Chapters: seqChapters(10, 3, 0)},
	}, nil)
	at := workch.Ref{Manga: 1, Chapter: 10}
	p := workch.Start(u, at)

	plan := PlanMulti(u, p, at, 5, nil, nil)
	if plan.Stop != StopEnd || !slices.Equal(plan.Window.Chapters, []int{11, 12}) {
		t.Fatalf("plan = %+v; want StopEnd with [11 12]", plan)
	}
}

func TestPlanMultiStopAskReasons(t *testing.T) {
	t.Run("Conflict", func(t *testing.T) {
		u := workch.Unify(1, []workch.Source{
			{Manga: 1, Title: "T", Chapters: []workch.Chapter{
				{ID: 101, Name: "第1话"},
				{ID: 103, Name: "第3话"},
			}},
			{Manga: 2, Title: "T", Chapters: []workch.Chapter{
				{ID: 201, Name: "第1话"},
				{ID: 202, Name: "第2话"},
				{ID: 222, Name: "第2话 修正"},
				{ID: 203, Name: "第3话"},
			}},
		}, nil)
		at := workch.Ref{Manga: 1, Chapter: 101}
		plan := PlanMulti(u, workch.Start(u, at), at, 5, nil, nil)
		if plan.Stop != StopAsk || plan.Why != workch.Conflict {
			t.Fatalf("Conflict plan = %+v; want StopAsk/Conflict", plan)
		}
		if len(plan.Window.Chapters) != 0 {
			t.Fatalf("expected no chapters queued past conflict, got %v", plan.Window.Chapters)
		}
	})

	t.Run("Boundary", func(t *testing.T) {
		u := workch.Unify(1, []workch.Source{
			{Manga: 1, Title: "T", Chapters: []workch.Chapter{
				{ID: 101, Name: "第1话"},
				{ID: 103, Name: "第3话"},
			}},
			{Manga: 2, Title: "T", Chapters: []workch.Chapter{
				{ID: 201, Name: "第1话"},
				{ID: 202, Name: "番外"},
				{ID: 203, Name: "第3话"},
			}},
		}, nil)
		// Replace with an unrecognized row between 1 and 3 to trigger Boundary.
		u = workch.Unify(1, []workch.Source{
			{Manga: 1, Title: "T", Chapters: []workch.Chapter{
				{ID: 101, Name: "第1话"},
				{ID: 104, Name: "第4话"},
			}},
			{Manga: 2, Title: "T", Chapters: []workch.Chapter{
				{ID: 201, Name: "第1话"},
				{ID: 299, Name: "神秘章节"},
				{ID: 204, Name: "第4话"},
			}},
		}, nil)
		at := workch.Ref{Manga: 1, Chapter: 101}
		plan := PlanMulti(u, workch.Start(u, at), at, 5, nil, nil)
		if plan.Stop != StopAsk || plan.Why != workch.Boundary {
			t.Fatalf("Boundary plan = %+v; want StopAsk/Boundary", plan)
		}
	})

	t.Run("Choice", func(t *testing.T) {
		u := workch.Unify(1, []workch.Source{
			{Manga: 1, Title: "T", Chapters: []workch.Chapter{
				{ID: 101, Name: "第1话"},
				{ID: 103, Name: "第3话"},
			}},
			{Manga: 2, Title: "T", Chapters: []workch.Chapter{
				{ID: 201, Name: "第1话"},
				{ID: 202, Name: "第2话"},
				{ID: 203, Name: "第3话"},
			}},
			{Manga: 3, Title: "T", Chapters: []workch.Chapter{
				{ID: 301, Name: "第1话"},
				{ID: 302, Name: "第2话"},
				{ID: 303, Name: "第3话"},
			}},
		}, nil)
		at := workch.Ref{Manga: 1, Chapter: 101}
		plan := PlanMulti(u, workch.Start(u, at), at, 5, nil, nil)
		if plan.Stop != StopAsk || plan.Why != workch.Choice {
			t.Fatalf("Choice plan = %+v; want StopAsk/Choice", plan)
		}
	})
}

func TestPlanMultiStopPartial(t *testing.T) {
	t.Run("GoNoticeWhenPartial", func(t *testing.T) {
		u := workch.Unify(1, []workch.Source{
			{Manga: 1, Title: "T", Chapters: []workch.Chapter{
				{ID: 101, Name: "第1话"},
				{ID: 103, Name: "第3话"},
			}},
			{Manga: 2, Title: "T", Chapters: []workch.Chapter{
				{ID: 201, Name: "第1话"},
				{ID: 202, Name: "第2话"},
				{ID: 203, Name: "第3话"},
			}},
		}, []int{3}) // member 3 missing -> Partial=true
		at := workch.Ref{Manga: 1, Chapter: 101}
		plan := PlanMulti(u, workch.Start(u, at), at, 3, nil, nil)
		if plan.Stop != StopPartial || len(plan.Window.Chapters) != 0 {
			t.Fatalf("GoNotice partial plan = %+v; want StopPartial empty", plan)
		}
	})

	t.Run("NumberGapWhenPartial", func(t *testing.T) {
		u := workch.Unify(1, []workch.Source{
			{Manga: 1, Title: "T", Chapters: []workch.Chapter{
				{ID: 101, Name: "第1话"},
				{ID: 102, Name: "第2话"},
				{ID: 104, Name: "第4话"}, // gap > 1000
			}},
		}, []int{2})
		at := workch.Ref{Manga: 1, Chapter: 101}
		plan := PlanMulti(u, workch.Start(u, at), at, 5, nil, nil)
		if plan.Stop != StopPartial || !slices.Equal(plan.Window.Chapters, []int{102}) {
			t.Fatalf("NumberGap partial plan = %+v; want StopPartial with [102]", plan)
		}
	})

	t.Run("EndWhenPartial", func(t *testing.T) {
		u := workch.Unify(1, []workch.Source{
			{Manga: 1, Title: "T", Chapters: seqChapters(1, 3, 100)},
		}, []int{2})
		at := workch.Ref{Manga: 1, Chapter: 101}
		plan := PlanMulti(u, workch.Start(u, at), at, 5, nil, nil)
		if plan.Stop != StopPartial || !slices.Equal(plan.Window.Chapters, []int{102, 103}) {
			t.Fatalf("End partial plan = %+v; want StopPartial with [102 103]", plan)
		}
	})
}

func TestPlanMultiStopExtras(t *testing.T) {
	u := workch.Unify(1, []workch.Source{
		{Manga: 1, Title: "T", Chapters: []workch.Chapter{
			{ID: 101, Name: "第1话"},
			{ID: 102, Name: "第2话"},
		}},
		{Manga: 2, Title: "T", Chapters: []workch.Chapter{
			{ID: 201, Name: "第1话"},
			{ID: 299, Name: "番外"},
			{ID: 202, Name: "第2话"},
		}},
	}, nil)
	at := workch.Ref{Manga: 1, Chapter: 101}
	plan := PlanMulti(u, workch.Start(u, at), at, 5, nil, nil)
	if plan.Stop != StopExtras || len(plan.Extras) == 0 || len(plan.Window.Chapters) != 0 {
		t.Fatalf("Extras plan = %+v; want StopExtras with extras and no chapters", plan)
	}
}

func TestPlanMultiStopUnavailable(t *testing.T) {
	u := workch.Unify(1, []workch.Source{
		{Manga: 1, Title: "T", Chapters: seqChapters(10, 5, 0)},
	}, nil)
	at := workch.Ref{Manga: 1, Chapter: 10}
	p := workch.Start(u, at)

	plan := PlanMulti(u, p, at, 4, nil, func(r workch.Ref) bool {
		return r.Chapter != 12
	})
	if plan.Stop != StopUnavailable || !slices.Equal(plan.Window.Chapters, []int{11}) {
		t.Fatalf("Unavailable plan = %+v; want StopUnavailable with [11]", plan)
	}

	// Empty path or missing anchor.
	empty := PlanMulti(u, workch.Path{}, at, 3, nil, nil)
	if empty.Stop != StopUnavailable {
		t.Fatalf("empty path stop = %v; want StopUnavailable", empty.Stop)
	}
	missing := PlanMulti(u, p, workch.Ref{Manga: 1, Chapter: 999}, 3, nil, nil)
	if missing.Stop != StopUnavailable {
		t.Fatalf("missing anchor stop = %v; want StopUnavailable", missing.Stop)
	}
}

func TestDiffUnifiedSameLogicalChapter(t *testing.T) {
	u := workch.Unify(1, []workch.Source{
		{Manga: 1, Title: "T", Chapters: seqChapters(10, 5, 100)},
		{Manga: 2, Title: "T", Chapters: seqChapters(10, 5, 200)},
	}, nil)

	ref1 := workch.Ref{Manga: 1, Chapter: 110}
	ref2 := workch.Ref{Manga: 2, Chapter: 210}
	plan1 := PlanMulti(u, workch.Start(u, ref1), ref1, 3, nil, nil)
	plan2 := PlanMulti(u, workch.Start(u, ref2), ref2, 3, nil, nil)

	if !slices.Equal(plan1.Window.Chapters, []int{111, 112, 113}) {
		t.Fatalf("plan1 chapters = %v; want [111 112 113]", plan1.Window.Chapters)
	}
	if !slices.Equal(plan2.Window.Chapters, []int{211, 212, 213}) {
		t.Fatalf("plan2 chapters = %v; want [211 212 213]", plan2.Window.Chapters)
	}

	// Switching source to the same logical chapter (Same row in Unified) is unchanged.
	d := DiffUnified(u, plan1.Window, plan2.Window)
	if !d.Unchanged || len(d.Added) != 0 || len(d.Removed) != 0 {
		t.Fatalf("DiffUnified(Same source switch) = %+v; want Unchanged=true", d)
	}

	// Moving forward to ch 11 is NOT unchanged.
	refNext := workch.Ref{Manga: 2, Chapter: 211}
	planNext := PlanMulti(u, workch.Start(u, refNext), refNext, 3, nil, nil)
	dNext := DiffUnified(u, plan1.Window, planNext.Window)
	if dNext.Unchanged {
		t.Fatalf("DiffUnified(ch10->ch11) unexpectedly Unchanged=true")
	}
}

func TestWindowSkipSavedPreservesAnchorAndSource(t *testing.T) {
	u := workch.Unify(1, []workch.Source{
		{Manga: 1, Title: "T", Chapters: seqChapters(10, 5, 100)},
		{Manga: 2, Title: "T", Chapters: seqChapters(10, 5, 200)},
	}, nil)
	cur := workch.Ref{Manga: 1, Chapter: 110}
	w := PlanMulti(u, workch.Start(u, cur), cur, 3, nil, nil).Window
	w.SkipSaved(func(id int) bool { return id == 110 || id == 112 })
	if w.Anchor != cur.Chapter || w.AnchorRef != cur || !slices.Equal(w.Chapters, []int{111, 113}) ||
		!slices.Equal(w.Refs, []workch.Ref{{Manga: 1, Chapter: 111}, {Manga: 1, Chapter: 113}}) {
		t.Fatalf("saved successor broke the window: %+v", w)
	}
	w.SkipSaved(func(int) bool { return true })
	if w.Anchor != cur.Chapter || len(w.Chapters) != 0 || len(w.Refs) != 0 {
		t.Fatalf("empty window must retain its anchor: %+v", w)
	}
}

func TestPlanSingle(t *testing.T) {
	tests := []struct {
		name     string
		anchor   int
		ordered  []int
		count    int
		resolve  func(int) bool
		wantCh   []int
		wantStop StopReason
	}{
		{"normal", 10, []int{9, 10, 11, 12, 13, 14}, 3, nil, []int{11, 12, 13}, StopCountReached},
		{"end", 10, []int{10, 11, 12}, 5, nil, []int{11, 12}, StopEnd},
		{"zero_clears", 10, []int{10, 11, 12}, 0, nil, nil, StopCountReached},
		{"cycle", 10, []int{10, 11, 10, 12}, 3, nil, []int{11}, StopCycle},
		{"dup_successor_cycle", 10, []int{10, 11, 11, 12}, 3, nil, []int{11}, StopCycle},
		{"unavailable_mid", 10, []int{10, 11, 12, 13}, 3, func(id int) bool { return id != 12 }, []int{11}, StopUnavailable},
		{"unavailable_anchor", 10, []int{10, 11}, 3, func(id int) bool { return id != 10 }, nil, StopUnavailable},
		{"missing_anchor", 99, []int{10, 11}, 3, nil, nil, StopUnavailable},
		{"invalid_id", 10, []int{10, 0, 12}, 3, nil, nil, StopUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PlanSingle(tc.anchor, tc.ordered, tc.count, tc.resolve)
			if got.Stop != tc.wantStop || !slices.Equal(got.Window.Chapters, tc.wantCh) {
				t.Fatalf("PlanSingle = %+v; want stop=%v chapters=%v", got, tc.wantStop, tc.wantCh)
			}
		})
	}
}

func TestPlanMultiPropertyInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(371))
	for trial := range 100 {
		nCh := 1 + rng.Intn(65)
		src1 := workch.Source{Manga: 1, Title: "Prop", Chapters: seqChapters(1, nCh, 1000)}
		src2 := workch.Source{Manga: 2, Title: "Prop", Chapters: seqChapters(1, nCh, 2000)}
		u := workch.Unify(1, []workch.Source{src1, src2}, nil)

		anchorNum := 1 + rng.Intn(nCh)
		at := workch.Ref{Manga: 1, Chapter: 1000 + anchorNum}
		p := workch.Start(u, at)
		stepsBefore := slices.Clone(p.Steps())
		count := rng.Intn(backend.MaxDownloadAhead + 20)

		plan := PlanMulti(u, p, at, count, nil, nil)

		if len(plan.Window.Chapters) > Clamp(count) {
			t.Fatalf("trial %d: len=%d > Clamp(%d)=%d", trial, len(plan.Window.Chapters), count, Clamp(count))
		}
		if !slices.Equal(p.Steps(), stepsBefore) {
			t.Fatalf("trial %d: path mutated", trial)
		}
		seen := map[int]bool{at.Chapter: true}
		for _, id := range plan.Window.Chapters {
			if seen[id] {
				t.Fatalf("trial %d: duplicate or anchor id %d in %v", trial, id, plan.Window.Chapters)
			}
			seen[id] = true
		}
		if d := Diff(plan.Window, plan.Window); !d.Unchanged {
			t.Fatalf("trial %d: Diff(w, w) not Unchanged: %+v", trial, d)
		}
	}
}

// Read-ahead must name the versions the reader will open, including downloaded ones from another source, even while a source is unavailable.
func TestPlanMultiFollowsPreferredVersions(t *testing.T) {
	var srcs []workch.Source
	for m := 1; m <= 2; m++ {
		s := workch.Source{Manga: m, Title: "虚构"}
		for n := 1; n <= 4; n++ {
			s.Chapters = append(s.Chapters, workch.Chapter{ID: m*100 + n, Name: fmt.Sprintf("第%d话", n)})
		}
		srcs = append(srcs, s)
	}
	prefer := func(vs []workch.Ref) []workch.Ref {
		return slices.DeleteFunc(slices.Clone(vs), func(v workch.Ref) bool { return v.Chapter != 202 })
	}
	at := workch.Ref{Manga: 1, Chapter: 101}
	for _, missing := range [][]int{nil, {3}} {
		u := workch.Unify(1, srcs, missing)
		plan := PlanMulti(u, workch.Start(u, at), at, 3, prefer, nil)
		if want := []int{202, 103, 104}; !slices.Equal(plan.Window.Chapters, want) {
			t.Errorf("missing %v: %v (stop %v); want %v", missing, plan.Window.Chapters, plan.Stop, want)
		}
	}
}
