package readspeed

import (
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
