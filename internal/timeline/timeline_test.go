package timeline

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func loadNY(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load America/New_York: %v", err)
	}
	return loc
}

func TestDayAndRangeBoundsDST(t *testing.T) {
	ny := loadNY(t)
	// Spring-forward day in New York: 2025-03-09 has 23 hours.
	spring := time.Date(2025, 3, 9, 23, 30, 0, 0, ny)
	since, until := DayBounds(spring, ny)
	wantSince := time.Date(2025, 3, 9, 0, 0, 0, 0, ny)
	wantUntil := time.Date(2025, 3, 10, 0, 0, 0, 0, ny)
	if !since.Equal(wantSince) || !until.Equal(wantUntil) {
		t.Fatalf("spring bounds = [%v, %v), want [%v, %v)", since, until, wantSince, wantUntil)
	}
	if d := until.Sub(since); d != 23*time.Hour {
		t.Fatalf("spring day duration = %v, want 23h", d)
	}

	// Fall-back day in New York: 2025-11-02 has 25 hours.
	fall := time.Date(2025, 11, 2, 1, 30, 0, 0, ny)
	since, until = DayBounds(fall, ny)
	wantSince = time.Date(2025, 11, 2, 0, 0, 0, 0, ny)
	wantUntil = time.Date(2025, 11, 3, 0, 0, 0, 0, ny)
	if !since.Equal(wantSince) || !until.Equal(wantUntil) {
		t.Fatalf("fall bounds = [%v, %v), want [%v, %v)", since, until, wantSince, wantUntil)
	}
	if d := until.Sub(since); d != 25*time.Hour {
		t.Fatalf("fall day duration = %v, want 25h", d)
	}

	// Open range bounds stay zero.
	s, u := RangeBounds(time.Time{}, fall, ny)
	if !s.IsZero() || !u.Equal(wantUntil) {
		t.Fatalf("RangeBounds(zero, fall) = [%v, %v), want [zero, %v)", s, u, wantUntil)
	}
	s, u = RangeBounds(spring, time.Time{}, ny)
	if !s.Equal(time.Date(2025, 3, 9, 0, 0, 0, 0, ny)) || !u.IsZero() {
		t.Fatalf("RangeBounds(spring, zero) = [%v, %v)", s, u)
	}
}

func TestBuildCrossDayAndDSTGrouping(t *testing.T) {
	ny := loadNY(t)
	tokyo := time.FixedZone("UTC+9", 9*3600)

	// 2025-03-09 23:30 EST (EDT actually, -04:00) is 2025-03-10 12:30 in UTC+9.
	vLateNY := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{
			ID:      "ny-late",
			Chapter: 1,
			Started: time.Date(2025, 3, 9, 23, 30, 0, 0, ny),
			Active:  2 * time.Minute,
		},
		MangaID:  10,
		SourceID: "1",
	}
	// 2025-03-10 00:05 EDT (25 minutes later in wall time on the next NY day).
	vEarlyNextNY := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{
			ID:      "ny-next",
			Chapter: 2,
			Started: time.Date(2025, 3, 10, 0, 5, 0, 0, ny),
			Active:  3 * time.Minute,
		},
		MangaID:  10,
		SourceID: "1",
	}
	// Fall-back day: 2025-11-02 00:30 EDT and 2025-11-02 23:50 EST are the same local day.
	fallStart := time.Date(2025, 11, 2, 0, 30, 0, 0, ny)
	fallEnd := time.Date(2025, 11, 2, 23, 50, 0, 0, ny)
	vFall1 := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{ID: "fall-1", Chapter: 3, Started: fallStart, Active: time.Minute},
		MangaID:        11,
		SourceID:       "2",
	}
	vFall2 := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{ID: "fall-2", Chapter: 4, Started: fallEnd, Active: 4 * time.Minute},
		MangaID:        11,
		SourceID:       "2",
	}

	tlNY := Build([]backend.ReadingVisit{vLateNY, vEarlyNextNY, vFall1, vFall2}, Options{Location: ny, Complete: true})
	if len(tlNY.Days) != 3 {
		t.Fatalf("NY days = %d, want 3: %+v", len(tlNY.Days), tlNY.Days)
	}
	// Newest day first: 2025-11-02, 2025-03-10, 2025-03-09.
	if tlNY.Days[0].TotalActive != 5*time.Minute || len(tlNY.Days[0].Visits) != 2 {
		t.Fatalf("fall day mismatch: %+v", tlNY.Days[0])
	}
	if tlNY.Days[0].Visits[0].ID != "fall-2" || tlNY.Days[0].Visits[1].ID != "fall-1" {
		t.Fatalf("fall day order mismatch: %+v", tlNY.Days[0].Visits)
	}
	if got := tlNY.Days[1].Date; !got.Equal(time.Date(2025, 3, 10, 0, 0, 0, 0, ny)) {
		t.Fatalf("day[1].Date = %v", got)
	}
	if got := tlNY.Days[2].Date; !got.Equal(time.Date(2025, 3, 9, 0, 0, 0, 0, ny)) {
		t.Fatalf("day[2].Date = %v", got)
	}

	// Same instants in UTC+9 collapse ny-late and ny-next onto 2025-03-10.
	tlTokyo := Build([]backend.ReadingVisit{vLateNY, vEarlyNextNY}, Options{Location: tokyo, Complete: true})
	if len(tlTokyo.Days) != 1 || tlTokyo.Days[0].TotalActive != 5*time.Minute {
		t.Fatalf("Tokyo days = %+v, want 1 day with 5m", tlTokyo.Days)
	}
}

func TestDedupeAndOfflineSyncMerge(t *testing.T) {
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	origPages := []backend.PageRange{{Start: 2, End: 5}}
	a := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{
			ID:        "sess-1",
			Chapter:   100,
			Started:   base.Add(time.Second),
			Active:    30 * time.Second,
			Ended:     base.Add(time.Minute),
			Completed: base.Add(40 * time.Second),
			PageCount: 10,
			Pages:     origPages,
		},
		MangaID:  7,
		SourceID: "123",
	}
	b := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{
			ID:        "sess-1",
			Chapter:   100,
			Started:   base,
			Active:    90 * time.Second,
			Ended:     base.Add(3 * time.Minute),
			Completed: base.Add(2 * time.Minute),
			PageCount: 12,
			Pages:     []backend.PageRange{{Start: 5, End: 8}, {Start: 0, End: 1}},
		},
		MangaID:  7,
		SourceID: "123",
	}
	// Empty Session.ID visits must never be deduplicated.
	noID1 := backend.ReadingVisit{ReadingSession: backend.ReadingSession{Chapter: 200, Started: base, Active: time.Second}, MangaID: 7}
	noID2 := backend.ReadingVisit{ReadingSession: backend.ReadingSession{Chapter: 200, Started: base, Active: 2 * time.Second}, MangaID: 7}

	tl := Build([]backend.ReadingVisit{a, b, noID1, noID2}, Options{Location: time.UTC, Complete: true})
	if tl.TotalVisits != 3 {
		t.Fatalf("TotalVisits = %d, want 3", tl.TotalVisits)
	}
	// Mutate caller's slice to ensure Build cloned it.
	origPages[0].End = 99

	var merged *Visit
	for i := range tl.Days[0].Visits {
		if tl.Days[0].Visits[i].ID == "sess-1" {
			merged = &tl.Days[0].Visits[i]
		}
	}
	if merged == nil {
		t.Fatal("merged sess-1 not found")
	}
	if !merged.Started.Equal(base) {
		t.Errorf("Started = %v, want %v", merged.Started, base)
	}
	if merged.Active != 90*time.Second {
		t.Errorf("Active = %v, want 90s", merged.Active)
	}
	if !merged.Ended.Equal(base.Add(3 * time.Minute)) {
		t.Errorf("Ended = %v, want %v", merged.Ended, base.Add(3*time.Minute))
	}
	if !merged.Completed.Equal(base.Add(2 * time.Minute)) {
		t.Errorf("Completed = %v, want %v", merged.Completed, base.Add(2*time.Minute))
	}
	if merged.PageCount != 12 {
		t.Errorf("PageCount = %d, want 12", merged.PageCount)
	}
	wantPages := []backend.PageRange{{Start: 0, End: 1}, {Start: 2, End: 8}}
	if !slices.Equal(merged.Pages, wantPages) {
		t.Errorf("Pages = %+v, want %+v", merged.Pages, wantPages)
	}
	// Deduplicated session must not be flagged as a reread.
	if merged.Reread {
		t.Errorf("deduplicated single session must not be marked Reread")
	}
	if merged.Target != (Target{MangaID: 7, SourceID: "123", ChapterID: 100, Page: 0, HasPage: true}) {
		t.Errorf("Target = %+v", merged.Target)
	}
}

func TestPagesNilVsEmptySemantics(t *testing.T) {
	base := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		a, b      []backend.PageRange
		wantNil   bool
		wantPages []backend.PageRange
		wantHasPg bool
		wantPage  int
	}{
		{name: "nil+nil", a: nil, b: nil, wantNil: true, wantHasPg: false},
		{name: "nil+empty", a: nil, b: []backend.PageRange{}, wantNil: false, wantPages: []backend.PageRange{}, wantHasPg: false},
		{name: "empty+nil", a: []backend.PageRange{}, b: nil, wantNil: false, wantPages: []backend.PageRange{}, wantHasPg: false},
		{name: "empty+empty", a: []backend.PageRange{}, b: []backend.PageRange{}, wantNil: false, wantPages: []backend.PageRange{}, wantHasPg: false},
		{name: "nil+nonempty", a: nil, b: []backend.PageRange{{Start: 3, End: 5}}, wantNil: false, wantPages: []backend.PageRange{{Start: 3, End: 5}}, wantHasPg: true, wantPage: 3},
		{name: "empty+nonempty", a: []backend.PageRange{}, b: []backend.PageRange{{Start: 2, End: 4}}, wantNil: false, wantPages: []backend.PageRange{{Start: 2, End: 4}}, wantHasPg: true, wantPage: 2},
		{name: "invalid-range-only", a: []backend.PageRange{{Start: 4, End: 4}}, b: nil, wantNil: false, wantPages: []backend.PageRange{}, wantHasPg: false},
		{name: "negative-start-clamped", a: []backend.PageRange{{Start: -2, End: 3}}, b: nil, wantNil: false, wantPages: []backend.PageRange{{Start: 0, End: 3}}, wantHasPg: true, wantPage: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			va := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "x", Chapter: 1, Started: base, Pages: tc.a}, MangaID: 1}
			vb := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "x", Chapter: 1, Started: base, Pages: tc.b}, MangaID: 1}
			tl := Build([]backend.ReadingVisit{va, vb}, Options{Location: time.UTC, Complete: true})
			got := tl.Days[0].Visits[0]
			if (got.Pages == nil) != tc.wantNil {
				t.Fatalf("Pages==nil is %v, want %v (Pages=%#v)", got.Pages == nil, tc.wantNil, got.Pages)
			}
			if !tc.wantNil && !slices.Equal(got.Pages, tc.wantPages) {
				t.Fatalf("Pages = %#v, want %#v", got.Pages, tc.wantPages)
			}
			if got.Target.HasPage != tc.wantHasPg || got.Target.Page != tc.wantPage {
				t.Fatalf("Target = %+v, want HasPage=%v Page=%d", got.Target, tc.wantHasPg, tc.wantPage)
			}
		})
	}
}

func TestRereadHonestyAndFirstReadDate(t *testing.T) {
	base := time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)
	v1 := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "v1", Chapter: 10, Started: base, Active: time.Minute}, MangaID: 1, SourceID: "1"}
	v2 := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "v2", Chapter: 10, Started: base.Add(time.Hour), Active: time.Minute}, MangaID: 1, SourceID: "1"}
	v3 := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "v3", Chapter: 20, Started: base.Add(2 * time.Hour), Active: time.Minute}, MangaID: 1, SourceID: "1"}

	// Partial/bounded history: FirstReadKnown MUST be false, and visits without
	// a loaded predecessor MUST report RereadUnknown == true.
	partial := Build([]backend.ReadingVisit{v1, v2, v3}, Options{Location: time.UTC, Complete: false})
	if partial.FirstReadKnown || !partial.FirstReadAt.IsZero() {
		t.Fatalf("partial history fabricated first-read date: known=%v at=%v", partial.FirstReadKnown, partial.FirstReadAt)
	}
	byID := map[string]Visit{}
	for _, v := range partial.Days[0].Visits {
		byID[v.ID] = v
	}
	if byID["v1"].Reread || !byID["v1"].RereadUnknown {
		t.Errorf("v1 partial = %+v, want Reread=false RereadUnknown=true", byID["v1"])
	}
	if !byID["v2"].Reread || byID["v2"].RereadUnknown {
		t.Errorf("v2 partial = %+v, want Reread=true RereadUnknown=false", byID["v2"])
	}
	if byID["v3"].Reread || !byID["v3"].RereadUnknown {
		t.Errorf("v3 partial = %+v, want Reread=false RereadUnknown=true", byID["v3"])
	}

	// Complete history: FirstReadKnown is true and RereadUnknown is false everywhere.
	full := Build([]backend.ReadingVisit{v1, v2, v3}, Options{Location: time.UTC, Complete: true})
	if !full.FirstReadKnown || !full.FirstReadAt.Equal(base) {
		t.Fatalf("full first-read = (known=%v, at=%v), want (true, %v)", full.FirstReadKnown, full.FirstReadAt, base)
	}
	for _, v := range full.Days[0].Visits {
		if v.RereadUnknown {
			t.Errorf("complete history left RereadUnknown=true on %s", v.ID)
		}
	}

	// Empty complete history still has FirstReadKnown == false.
	empty := Build(nil, Options{Location: time.UTC, Complete: true})
	if empty.FirstReadKnown || !empty.FirstReadAt.IsZero() || len(empty.Days) != 0 {
		t.Fatalf("empty timeline = %+v", empty)
	}

	// Complete history containing only zero-start visits must not claim FirstReadKnown
	// and must place those visits in Undated rather than creating a bogus calendar day.
	zeroStart := Build([]backend.ReadingVisit{
		{ReadingSession: backend.ReadingSession{ID: "z2", Chapter: 2, Active: 2 * time.Second}, MangaID: 1},
		{ReadingSession: backend.ReadingSession{ID: "z1", Chapter: 1, Active: time.Second}, MangaID: 1},
	}, Options{Location: time.UTC, Complete: true})
	if zeroStart.FirstReadKnown || !zeroStart.FirstReadAt.IsZero() {
		t.Fatalf("zero-start timeline = %+v", zeroStart)
	}
	if len(zeroStart.Days) != 0 || len(zeroStart.Undated) != 2 || zeroStart.TotalVisits != 2 || zeroStart.TotalActive != 3*time.Second {
		t.Fatalf("zero-start undated grouping mismatch: days=%d undated=%d total=%d active=%v", len(zeroStart.Days), len(zeroStart.Undated), zeroStart.TotalVisits, zeroStart.TotalActive)
	}
	if zeroStart.Undated[0].ID != "z1" || zeroStart.Undated[1].ID != "z2" {
		t.Fatalf("undated tie-breaker order = [%s %s], want [z1 z2]", zeroStart.Undated[0].ID, zeroStart.Undated[1].ID)
	}

	// Mixed dated + undated visits keep dated visits in Days and undated in Undated.
	mixed := Build([]backend.ReadingVisit{
		v1,
		{ReadingSession: backend.ReadingSession{ID: "u1", Chapter: 30, Active: 5 * time.Second}, MangaID: 1},
	}, Options{Location: time.UTC, Complete: true})
	if len(mixed.Days) != 1 || len(mixed.Undated) != 1 || mixed.Undated[0].ID != "u1" {
		t.Fatalf("mixed timeline mismatch: days=%d undated=%+v", len(mixed.Days), mixed.Undated)
	}
	if !mixed.FirstReadKnown || !mixed.FirstReadAt.Equal(base) {
		t.Fatalf("mixed FirstRead = (%v, %v), want (true, %v)", mixed.FirstReadKnown, mixed.FirstReadAt, base)
	}
}

func TestMultiSourcePreservationAndTieBreaker(t *testing.T) {
	at := time.Date(2026, 8, 2, 15, 0, 0, 0, time.UTC)
	vA := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{ID: "b", Chapter: 5, Started: at, Active: time.Minute, Pages: []backend.PageRange{{Start: 4, End: 7}}},
		MangaID:        20,
		SourceID:       "200",
	}
	vB := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{ID: "a", Chapter: 5, Started: at, Active: 2 * time.Minute, Pages: []backend.PageRange{{Start: 1, End: 3}}},
		MangaID:        10,
		SourceID:       "100",
	}
	tl := Build([]backend.ReadingVisit{vA, vB}, Options{Location: time.UTC, Complete: true})
	day := tl.Days[0]
	if !slices.Equal(day.MangaIDs, []int{10, 20}) {
		t.Fatalf("MangaIDs = %v, want [10 20]", day.MangaIDs)
	}
	if !slices.Equal(day.SourceIDs, []string{"100", "200"}) {
		t.Fatalf("SourceIDs = %v, want [100 200]", day.SourceIDs)
	}
	// Tie-breaker orders ID "a" before "b", preserving each edition's own target.
	if day.Visits[0].ID != "a" || day.Visits[0].Target != (Target{MangaID: 10, SourceID: "100", ChapterID: 5, Page: 1, HasPage: true}) {
		t.Fatalf("visit[0] = %+v", day.Visits[0])
	}
	if day.Visits[1].ID != "b" || day.Visits[1].Target != (Target{MangaID: 20, SourceID: "200", ChapterID: 5, Page: 4, HasPage: true}) {
		t.Fatalf("visit[1] = %+v", day.Visits[1])
	}
	// Distinct MangaID editions with the same Chapter ID do not falsely trigger reread.
	if day.Visits[0].Reread || day.Visits[1].Reread {
		t.Fatalf("different manga editions falsely marked reread: %+v", day.Visits)
	}
}

func TestMergeVisitsAcrossCursorPages(t *testing.T) {
	base := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	page1 := []backend.ReadingVisit{
		{ReadingSession: backend.ReadingSession{ID: "p1", Chapter: 1, Started: base.Add(time.Minute), Active: 10 * time.Second, Pages: []backend.PageRange{{Start: 0, End: 2}}}, MangaID: 1, SourceID: "10"},
		{ReadingSession: backend.ReadingSession{ID: "dup", Chapter: 2, Started: base, Active: 20 * time.Second, Pages: nil}, MangaID: 1, SourceID: "10"},
	}
	page2 := []backend.ReadingVisit{
		{ReadingSession: backend.ReadingSession{ID: "dup", Chapter: 2, Started: base, Active: 50 * time.Second, Pages: []backend.PageRange{{Start: 2, End: 4}}}, MangaID: 1, SourceID: "10"},
		{ReadingSession: backend.ReadingSession{ID: "p2", Chapter: 3, Started: base.Add(-time.Minute), Active: 5 * time.Second, Pages: []backend.PageRange{}}, MangaID: 2, SourceID: "20"},
	}
	merged := MergeVisits(page1, page2)
	if len(merged) != 3 {
		t.Fatalf("merged len = %d, want 3: %+v", len(merged), merged)
	}
	if merged[0].ID != "p1" || merged[1].ID != "dup" || merged[2].ID != "p2" {
		t.Fatalf("merged order = [%s %s %s]", merged[0].ID, merged[1].ID, merged[2].ID)
	}
	if merged[1].Active != 50*time.Second || !slices.Equal(merged[1].Pages, []backend.PageRange{{Start: 2, End: 4}}) {
		t.Fatalf("merged dup = %+v", merged[1])
	}
	if merged[2].Pages == nil || len(merged[2].Pages) != 0 {
		t.Fatalf("p2 empty Pages lost non-nil status: %#v", merged[2].Pages)
	}
	// Original page1 must be unchanged.
	if page1[1].Active != 20*time.Second || page1[1].Pages != nil {
		t.Fatalf("MergeVisits mutated input: %+v", page1[1])
	}
}

// An undated visit sorts first for display but may have happened at any time,
// so it is no evidence that a dated visit to the same chapter was a reread.
func TestRereadIgnoresUndatedVisitOrder(t *testing.T) {
	base := time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)
	dated := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "d1", Chapter: 10, Started: base, Active: time.Minute}, MangaID: 1, SourceID: "1"}
	later := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "d2", Chapter: 10, Started: base.Add(time.Hour), Active: time.Minute}, MangaID: 1, SourceID: "1"}
	undated := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "u1", Chapter: 10, Active: time.Minute}, MangaID: 1, SourceID: "1"}
	alone := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "u2", Chapter: 20, Active: time.Minute}, MangaID: 1, SourceID: "1"}

	for _, complete := range []bool{false, true} {
		tl := Build([]backend.ReadingVisit{later, undated, dated, alone}, Options{Location: time.UTC, Complete: complete})
		byID := map[string]Visit{}
		for _, d := range tl.Days {
			for _, v := range d.Visits {
				byID[v.ID] = v
			}
		}
		for _, v := range tl.Undated {
			byID[v.ID] = v
		}
		want := map[string][2]bool{ // Reread, RereadUnknown
			"d1": {false, true},      // the undated visit may have come first
			"d2": {true, false},      // d1 started before it
			"u1": {false, true},      // either dated visit may have come first
			"u2": {false, !complete}, // the only visit to its chapter
		}
		for id, w := range want {
			if v := byID[id]; v.Reread != w[0] || v.RereadUnknown != w[1] {
				t.Errorf("complete=%v %s: Reread=%v RereadUnknown=%v, want %v %v", complete, id, v.Reread, v.RereadUnknown, w[0], w[1])
			}
		}
	}
}
