package forecasts

import (
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func mustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q): %v", name, err)
	}
	return loc
}

func TestBuildCalendarDSTAndCrossDayLocalMidnight(t *testing.T) {
	ny := mustLoadLocation(t, "America/New_York")
	tokyo := mustLoadLocation(t, "Asia/Tokyo")

	t.Run("spring forward 23-hour day", func(t *testing.T) {
		// 2026-03-08 in America/New_York jumps 02:00 EST -> 03:00 EDT (23 hours total).
		since := time.Date(2026, 3, 7, 0, 0, 0, 0, ny)
		until := time.Date(2026, 3, 10, 0, 0, 0, 0, ny)
		if d := time.Date(2026, 3, 9, 0, 0, 0, 0, ny).Sub(time.Date(2026, 3, 8, 0, 0, 0, 0, ny)); d != 23*time.Hour {
			t.Fatalf("sanity check: expected 23h DST day, got %v", d)
		}

		// 2026-03-08 04:30 UTC is 2026-03-07 23:30 EST (still March 7 locally).
		lateMar7 := time.Date(2026, 3, 8, 4, 30, 0, 0, time.UTC)
		// 2026-03-08 05:15 UTC is 2026-03-08 00:15 EST (March 8 locally).
		earlyMar8 := time.Date(2026, 3, 8, 5, 15, 0, 0, time.UTC)
		// 2026-03-09 03:30 UTC is 2026-03-08 23:30 EDT (still March 8 locally; fixed 24h math would wrongly place this on March 9!).
		lateMar8 := time.Date(2026, 3, 9, 3, 30, 0, 0, time.UTC)
		// 2026-03-09 04:05 UTC is 2026-03-09 00:05 EDT (March 9 locally).
		earlyMar9 := time.Date(2026, 3, 9, 4, 5, 0, 0, time.UTC)

		items := []backend.UpdateForecast{{
			WorkID:         10,
			PrimaryMangaID: 100,
			History: []backend.ChapterRelease{
				{MangaID: 100, SourceID: "1", ChapterID: 1, At: lateMar7},
				{MangaID: 100, SourceID: "1", ChapterID: 2, At: earlyMar8},
				{MangaID: 100, SourceID: "1", ChapterID: 3, At: lateMar8},
				{MangaID: 100, SourceID: "1", ChapterID: 4, At: earlyMar9},
			},
			Predictions: []backend.UpdatePrediction{
				{
					MangaID:  100,
					SourceID: "1",
					// Window starts 23:00 EST Mar 7 and ends 00:00 EDT Mar 9 -> overlaps Mar 7 and Mar 8 only (NOT Mar 9).
					Start:   time.Date(2026, 3, 7, 23, 0, 0, 0, ny),
					End:     time.Date(2026, 3, 9, 0, 0, 0, 0, ny),
					Samples: 5,
				},
			},
		}}

		cal := BuildCalendar(items, since, until, ny)
		if len(cal.Days) != 3 {
			t.Fatalf("len(cal.Days) = %d, want 3: %+v", len(cal.Days), cal.Days)
		}

		d7, ok := cal.Day(time.Date(2026, 3, 7, 12, 0, 0, 0, ny))
		if !ok || len(d7.Actual) != 1 || d7.Actual[0].ChapterID != 1 {
			t.Fatalf("Mar 7 actual = %+v, want [ch 1]", d7.Actual)
		}
		if len(d7.Predicted) != 1 || !d7.Predicted[0].MultiDay || d7.Predicted[0].ContinuesFromPrev || !d7.Predicted[0].ContinuesToNext {
			t.Fatalf("Mar 7 predicted = %+v", d7.Predicted)
		}

		d8, ok := cal.Day(time.Date(2026, 3, 8, 12, 0, 0, 0, ny))
		if !ok || len(d8.Actual) != 2 || d8.Actual[0].ChapterID != 2 || d8.Actual[1].ChapterID != 3 {
			t.Fatalf("Mar 8 actual = %+v, want [ch 2, ch 3]", d8.Actual)
		}
		if len(d8.Predicted) != 1 || !d8.Predicted[0].MultiDay || !d8.Predicted[0].ContinuesFromPrev || d8.Predicted[0].ContinuesToNext {
			t.Fatalf("Mar 8 predicted = %+v", d8.Predicted)
		}

		d9, ok := cal.Day(time.Date(2026, 3, 9, 12, 0, 0, 0, ny))
		if !ok || len(d9.Actual) != 1 || d9.Actual[0].ChapterID != 4 {
			t.Fatalf("Mar 9 actual = %+v, want [ch 4]", d9.Actual)
		}
		if len(d9.Predicted) != 0 {
			t.Fatalf("Mar 9 predicted should be empty (exclusive midnight end), got %+v", d9.Predicted)
		}
	})

	t.Run("fall back 25-hour day", func(t *testing.T) {
		// 2026-11-01 in America/New_York repeats 01:00..02:00 (25 hours total).
		since := time.Date(2026, 11, 1, 0, 0, 0, 0, ny)
		until := time.Date(2026, 11, 3, 0, 0, 0, 0, ny)
		if d := time.Date(2026, 11, 2, 0, 0, 0, 0, ny).Sub(since); d != 25*time.Hour {
			t.Fatalf("sanity check: expected 25h DST day, got %v", d)
		}

		// 24h30m after local midnight is still 2026-11-01 23:30 EST!
		stillNov1 := since.Add(24*time.Hour + 30*time.Minute)
		// 25h10m after local midnight is 2026-11-02 00:10 EST.
		earlyNov2 := since.Add(25*time.Hour + 10*time.Minute)

		items := []backend.UpdateForecast{{
			WorkID:         11,
			PrimaryMangaID: 101,
			Predictions: []backend.UpdatePrediction{{
				MangaID:  101,
				SourceID: "2",
				Start:    since,
				End:      time.Date(2026, 11, 2, 0, 0, 0, 0, ny), // exact 25h single local day
				Samples:  4,
			}},
			History: []backend.ChapterRelease{
				{MangaID: 101, SourceID: "2", ChapterID: 10, At: stillNov1},
				{MangaID: 101, SourceID: "2", ChapterID: 11, At: earlyNov2},
			},
		}}

		cal := BuildCalendar(items, since, until, ny)
		if len(cal.Days) != 2 {
			t.Fatalf("len(cal.Days) = %d, want 2: %+v", len(cal.Days), cal.Days)
		}
		d1 := cal.Days[0]
		if len(d1.Actual) != 1 || d1.Actual[0].ChapterID != 10 {
			t.Fatalf("Nov 1 actual = %+v, want [ch 10]", d1.Actual)
		}
		if len(d1.Predicted) != 1 || d1.Predicted[0].MultiDay {
			t.Fatalf("25h full local day should be single-day prediction, got %+v", d1.Predicted)
		}
		d2 := cal.Days[1]
		if len(d2.Actual) != 1 || d2.Actual[0].ChapterID != 11 {
			t.Fatalf("Nov 2 actual = %+v, want [ch 11]", d2.Actual)
		}
		if len(d2.Predicted) != 0 {
			t.Fatalf("Nov 2 predicted = %+v, want empty", d2.Predicted)
		}
	})

	t.Run("cross-timezone UTC vs Tokyo", func(t *testing.T) {
		since := time.Date(2026, 5, 1, 0, 0, 0, 0, tokyo)
		until := time.Date(2026, 5, 3, 0, 0, 0, 0, tokyo)
		// 2026-05-01 16:00 UTC is 2026-05-02 01:00 JST.
		atUTC := time.Date(2026, 5, 1, 16, 0, 0, 0, time.UTC)

		cal := BuildCalendar([]backend.UpdateForecast{{
			WorkID:         1,
			PrimaryMangaID: 1,
			History:        []backend.ChapterRelease{{MangaID: 1, SourceID: "1", ChapterID: 99, At: atUTC}},
		}}, since, until, tokyo)

		if len(cal.Days) != 1 {
			t.Fatalf("len(cal.Days) = %d, want 1", len(cal.Days))
		}
		if y, m, d := cal.Days[0].Date.Date(); y != 2026 || m != 5 || d != 2 {
			t.Fatalf("date = %v, want 2026-05-02 JST", cal.Days[0].Date)
		}
	})
}

func TestBuildCalendarAdvancesAcrossNonexistentMidnight(t *testing.T) {
	// America/Havana jumps 00:00 CST -> 01:00 CDT on 2026-03-08, so that
	// day's midnight does not exist and starts at 01:00 CDT (05:00 UTC).
	havana := mustLoadLocation(t, "America/Havana")
	since := time.Date(2026, 3, 6, 0, 0, 0, 0, havana)
	until := time.Date(2026, 3, 11, 0, 0, 0, 0, havana)
	mar8Start := time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC)

	if got := nextLocalDay(time.Date(2026, 3, 7, 0, 0, 0, 0, havana), havana); !got.Equal(mar8Start) {
		t.Fatalf("nextLocalDay(Mar 7) = %v, want %v", got, mar8Start.In(havana))
	}
	if got := localMidnight(time.Date(2026, 3, 8, 12, 0, 0, 0, havana), havana); !got.Equal(mar8Start) {
		t.Fatalf("localMidnight(Mar 8 noon) = %v, want %v", got, mar8Start.In(havana))
	}

	items := []backend.UpdateForecast{{
		WorkID:         1,
		PrimaryMangaID: 10,
		History: []backend.ChapterRelease{
			// 01:30 CDT on March 8, just after the skipped midnight.
			{MangaID: 10, SourceID: "s1", ChapterID: 1, At: time.Date(2026, 3, 8, 5, 30, 0, 0, time.UTC)},
		},
		Predictions: []backend.UpdatePrediction{{
			MangaID:  10,
			SourceID: "s1",
			Start:    time.Date(2026, 3, 6, 12, 0, 0, 0, havana),
			End:      time.Date(2026, 3, 9, 12, 0, 0, 0, havana),
			Samples:  3,
		}},
	}}

	done := make(chan Calendar, 1)
	go func() { done <- BuildCalendar(items, since, until, havana) }()
	var cal Calendar
	select {
	case cal = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("BuildCalendar did not return: day iteration stalled at the skipped midnight")
	}

	if len(cal.Days) != 4 {
		t.Fatalf("len(cal.Days) = %d, want 4 (Mar 6-9): %+v", len(cal.Days), cal.Days)
	}
	for i, want := range []int{6, 7, 8, 9} {
		day := cal.Days[i]
		if y, m, d := day.Date.Date(); y != 2026 || m != 3 || d != want {
			t.Fatalf("day %d date = %v, want 2026-03-%02d", i, day.Date, want)
		}
		if len(day.Predicted) != 1 {
			t.Fatalf("Mar %d predicted = %+v, want one window", want, day.Predicted)
		}
	}
	d8, ok := cal.Day(time.Date(2026, 3, 8, 12, 0, 0, 0, havana))
	if !ok || !d8.Date.Equal(mar8Start) || len(d8.Actual) != 1 || d8.Actual[0].ChapterID != 1 {
		t.Fatalf("Mar 8 = %+v, want start %v with ch 1", d8, mar8Start.In(havana))
	}
	if d7, _ := cal.Day(time.Date(2026, 3, 7, 12, 0, 0, 0, havana)); len(d7.Actual) != 0 {
		t.Fatalf("Mar 7 actual = %+v, want none", d7.Actual)
	}
}

func TestBuildCalendarMultiDayWindowClippingAndEdgeCases(t *testing.T) {
	loc := mustLoadLocation(t, "UTC")
	since := time.Date(2026, 4, 10, 0, 0, 0, 0, loc)
	until := time.Date(2026, 4, 13, 0, 0, 0, 0, loc)

	items := []backend.UpdateForecast{
		{
			WorkID:         1,
			PrimaryMangaID: 10,
			Predictions: []backend.UpdatePrediction{
				// Spans [Apr 8, Apr 15) — clipped to Apr 10, 11, 12.
				{
					MangaID:  10,
					SourceID: "s1",
					Start:    time.Date(2026, 4, 8, 12, 0, 0, 0, loc),
					End:      time.Date(2026, 4, 15, 6, 0, 0, 0, loc),
					Samples:  3,
				},
				// Zero-width instant window on Apr 11 10:00.
				{
					MangaID:  11,
					SourceID: "s2",
					Start:    time.Date(2026, 4, 11, 10, 0, 0, 0, loc),
					End:      time.Date(2026, 4, 11, 10, 0, 0, 0, loc),
					Samples:  4,
				},
				// Malformed inverted window must be ignored.
				{
					MangaID:  12,
					SourceID: "s3",
					Start:    time.Date(2026, 4, 12, 12, 0, 0, 0, loc),
					End:      time.Date(2026, 4, 11, 12, 0, 0, 0, loc),
					Samples:  4,
				},
				// Partial window (only Start set) must be ignored.
				{
					MangaID:  13,
					SourceID: "s4",
					Start:    time.Date(2026, 4, 11, 0, 0, 0, 0, loc),
					Samples:  4,
				},
			},
		},
	}

	cal := BuildCalendar(items, since, until, loc)
	if len(cal.Days) != 3 {
		t.Fatalf("len(cal.Days) = %d, want 3", len(cal.Days))
	}
	for i, wantPreds := range []int{1, 2, 1} {
		if len(cal.Days[i].Predicted) != wantPreds {
			t.Fatalf("day %d predicted len = %d, want %d: %+v", i, len(cal.Days[i].Predicted), wantPreds, cal.Days[i].Predicted)
		}
	}
	if !cal.Days[0].Predicted[0].ContinuesFromPrev || !cal.Days[0].Predicted[0].ContinuesToNext {
		t.Fatalf("clipped day 0 flags = %+v", cal.Days[0].Predicted[0])
	}
	if cal.Days[1].Predicted[1].MultiDay {
		t.Fatalf("zero-width instant should not be MultiDay: %+v", cal.Days[1].Predicted[1])
	}

	// Invalid calendar bounds return empty without panic.
	if empty := BuildCalendar(items, until, since, loc); !empty.IsEmpty() {
		t.Fatalf("inverted query range should return empty calendar, got %+v", empty)
	}
	if empty := BuildCalendar(items, time.Time{}, until, loc); !empty.IsEmpty() {
		t.Fatalf("zero since should return empty calendar, got %+v", empty)
	}
}

func TestBuildCalendarNeverConflatesNextCheckWithReleaseWindow(t *testing.T) {
	loc := time.UTC
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, loc)
	until := time.Date(2026, 6, 30, 0, 0, 0, 0, loc)

	checkOnly := time.Date(2026, 6, 2, 6, 0, 0, 0, loc)
	predCheck := time.Date(2026, 6, 3, 6, 0, 0, 0, loc)
	predStart := time.Date(2026, 6, 10, 9, 0, 0, 0, loc)
	predEnd := time.Date(2026, 6, 10, 18, 0, 0, 0, loc)

	items := []backend.UpdateForecast{
		{
			WorkID:         1,
			PrimaryMangaID: 100,
			Predictions: []backend.UpdatePrediction{
				// Has NextCheck only (no release window) -> MUST NOT create a day bucket.
				{
					MangaID:   100,
					SourceID:  "src-a",
					Reason:    string(ReasonInsufficientSamples),
					Samples:   1,
					NextCheck: checkOnly,
				},
				// Has both NextCheck (June 3) and window (June 10) -> MUST only bucket on June 10.
				{
					MangaID:   101,
					SourceID:  "src-b",
					Start:     predStart,
					End:       predEnd,
					Samples:   8,
					NextCheck: predCheck,
				},
			},
		},
	}

	cal := BuildCalendar(items, since, until, loc)
	if len(cal.Days) != 1 {
		t.Fatalf("len(cal.Days) = %d, want 1 (June 10 only): %+v", len(cal.Days), cal.Days)
	}
	if _, ok := cal.Day(checkOnly); ok {
		t.Fatalf("NextCheck-only date %v leaked into Calendar.Days", checkOnly)
	}
	if _, ok := cal.Day(predCheck); ok {
		t.Fatalf("NextCheck date %v leaked into Calendar.Days", predCheck)
	}
	d10, ok := cal.Day(predStart)
	if !ok || len(d10.Predicted) != 1 || d10.Predicted[0].MangaID != 101 {
		t.Fatalf("June 10 day = %+v", d10)
	}
	if len(cal.ScheduledChecks) != 2 {
		t.Fatalf("len(ScheduledChecks) = %d, want 2: %+v", len(cal.ScheduledChecks), cal.ScheduledChecks)
	}
	if !cal.ScheduledChecks[0].NextCheck.Equal(checkOnly) || !cal.ScheduledChecks[1].NextCheck.Equal(predCheck) {
		t.Fatalf("ScheduledChecks order/values = %+v", cal.ScheduledChecks)
	}
}

func TestBuildCalendarActualVsPredictedBatchBackfillAndDedup(t *testing.T) {
	loc := time.UTC
	since := time.Date(2026, 7, 1, 0, 0, 0, 0, loc)
	until := time.Date(2026, 7, 31, 0, 0, 0, 0, loc)

	backfill := time.Date(2026, 1, 5, 10, 0, 0, 0, loc) // before since
	sameDay := time.Date(2026, 7, 12, 8, 0, 0, 0, loc)
	batch2 := time.Date(2026, 7, 12, 9, 0, 0, 0, loc)
	batch3 := time.Date(2026, 7, 12, 9, 30, 0, 0, loc)

	f := backend.UpdateForecast{
		WorkID:         42,
		PrimaryMangaID: 200,
		History: []backend.ChapterRelease{
			{MangaID: 200, SourceID: "s1", ChapterID: 1, At: backfill},
			{MangaID: 200, SourceID: "s1", ChapterID: 10, At: sameDay},
			{MangaID: 200, SourceID: "s1", ChapterID: 11, At: batch2},
			{MangaID: 200, SourceID: "s1", ChapterID: 12, At: batch3},
			// Duplicate of chapter 11 must collapse deterministically.
			{MangaID: 200, SourceID: "s1", ChapterID: 11, At: batch2},
		},
		Predictions: []backend.UpdatePrediction{
			{
				MangaID:  200,
				SourceID: "s1",
				Start:    time.Date(2026, 7, 12, 18, 0, 0, 0, loc),
				End:      time.Date(2026, 7, 12, 23, 0, 0, 0, loc),
				Samples:  6,
			},
			// Duplicate prediction must collapse.
			{
				MangaID:  200,
				SourceID: "s1",
				Start:    time.Date(2026, 7, 12, 18, 0, 0, 0, loc),
				End:      time.Date(2026, 7, 12, 23, 0, 0, 0, loc),
				Samples:  6,
			},
		},
	}

	// Pass f twice to verify cross-item deduplication as well.
	cal := BuildCalendar([]backend.UpdateForecast{f, f}, since, until, loc)
	if len(cal.Days) != 1 {
		t.Fatalf("len(cal.Days) = %d, want 1", len(cal.Days))
	}
	day := cal.Days[0]
	if len(day.Actual) != 3 {
		t.Fatalf("batch Actual len = %d, want 3 (deduped, backfill excluded): %+v", len(day.Actual), day.Actual)
	}
	if day.Actual[0].ChapterID != 10 || day.Actual[1].ChapterID != 11 || day.Actual[2].ChapterID != 12 {
		t.Fatalf("Actual order = %+v", day.Actual)
	}
	if len(day.Predicted) != 1 {
		t.Fatalf("Predicted len = %d, want 1 (deduped): %+v", len(day.Predicted), day.Predicted)
	}

	// WorkSummary retains out-of-window backfill chapter.
	sum := SummarizeWork(f, time.Date(2026, 7, 12, 12, 0, 0, 0, loc))
	if len(sum.History) != 4 {
		t.Fatalf("WorkSummary.History len = %d, want 4 (including backfill): %+v", len(sum.History), sum.History)
	}
	if sum.History[0].ChapterID != 1 || !sum.History[0].At.Equal(backfill) {
		t.Fatalf("oldest release = %+v, want backfill ch 1", sum.History[0])
	}
	latest, ok := sum.LatestRelease()
	if !ok || latest.ChapterID != 12 {
		t.Fatalf("LatestRelease = (%+v, %v), want ch 12", latest, ok)
	}
}

func TestSummarizeWorksStaggeredSourcesDedupAndWorkKeyCollision(t *testing.T) {
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)

	items := []backend.UpdateForecast{
		// Grouped work with WorkID == 7 and PrimaryMangaID == 100.
		{
			WorkID:         7,
			PrimaryMangaID: 100,
			Predictions: []backend.UpdatePrediction{
				{
					MangaID:   100,
					SourceID:  "src-slow",
					Start:     time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC),
					End:       time.Date(2026, 8, 16, 0, 0, 0, 0, time.UTC),
					Samples:   10,
					NextCheck: time.Date(2026, 8, 14, 0, 0, 0, 0, time.UTC),
				},
			},
		},
		// Second entry for the same grouped work (WorkID == 7) with an earlier staggered source.
		{
			WorkID:         7,
			PrimaryMangaID: 100,
			Predictions: []backend.UpdatePrediction{
				{
					MangaID:   101,
					SourceID:  "src-fast",
					Start:     time.Date(2026, 8, 8, 0, 0, 0, 0, time.UTC),
					End:       time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC),
					Reason:    string(ReasonOverdue),
					Samples:   12,
					NextCheck: time.Date(2026, 8, 10, 15, 0, 0, 0, time.UTC),
				},
				// Exact duplicate of src-slow must collapse.
				{
					MangaID:   100,
					SourceID:  "src-slow",
					Start:     time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC),
					End:       time.Date(2026, 8, 16, 0, 0, 0, 0, time.UTC),
					Samples:   10,
					NextCheck: time.Date(2026, 8, 14, 0, 0, 0, 0, time.UTC),
				},
			},
		},
		// Standalone manga with MangaID == 7 — MUST NOT merge with WorkID == 7!
		{
			WorkID:         0,
			PrimaryMangaID: 7,
			Predictions: []backend.UpdatePrediction{
				{
					MangaID:  7,
					SourceID: "src-solo",
					Reason:   string(ReasonInsufficientSamples),
					Samples:  1,
				},
			},
		},
	}

	got := SummarizeWorks(items, now)
	if len(got) != 2 {
		t.Fatalf("len(SummarizeWorks) = %d, want 2 (work 7 and standalone manga 7): %+v", len(got), got)
	}

	work := got[0]
	if work.Key != (WorkKey{WorkID: 7}) || work.WorkID != 7 || len(work.Editions) != 2 {
		t.Fatalf("grouped work summary = %+v", work)
	}
	if !work.HasWindow || !work.HasOverdue {
		t.Fatalf("grouped work flags: HasWindow=%v HasOverdue=%v, want true/true", work.HasWindow, work.HasOverdue)
	}
	earliest, ok := work.EarliestWindow()
	if !ok || earliest.MangaID != 101 || !earliest.IsOverdue {
		t.Fatalf("EarliestWindow = (%+v, %v), want overdue manga 101", earliest, ok)
	}
	if edSlow, ok := work.EditionByManga(100); !ok || edSlow.IsOverdue {
		t.Fatalf("slow edition = (%+v, %v), want non-overdue manga 100", edSlow, ok)
	}
	if nc, ok := work.NextScheduledCheck(); !ok || !nc.Equal(time.Date(2026, 8, 10, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("NextScheduledCheck = (%v, %v)", nc, ok)
	}

	solo := got[1]
	if solo.Key != (WorkKey{MangaID: 7}) || solo.WorkID != 0 || solo.PrimaryMangaID != 7 {
		t.Fatalf("standalone summary = %+v", solo)
	}
	if solo.HasWindow || solo.HasOverdue || !solo.HasReason(ReasonInsufficientSamples) {
		t.Fatalf("standalone flags/reason = %+v", solo)
	}
}

func TestReasonsKnownAndUnknownPassThroughAndOverdueRule(t *testing.T) {
	known := []Reason{
		ReasonCompleted,
		ReasonCancelled,
		ReasonHiatus,
		ReasonConflict,
		ReasonInsufficientSamples,
		ReasonBehind,
		ReasonMissingDate,
		ReasonIrregular,
		ReasonOverdue,
		ReasonStale,
	}
	for _, r := range known {
		if !r.Known() {
			t.Errorf("Reason(%q).Known() = false, want true", r)
		}
		if r.String() != string(r) {
			t.Errorf("Reason(%q).String() = %q", r, r.String())
		}
	}
	if ReasonNone.Known() {
		t.Error("ReasonNone.Known() = true, want false")
	}
	const unknown = Reason("future_reason_v99")
	if unknown.Known() || unknown.String() != "future_reason_v99" {
		t.Fatalf("unknown reason = (%q, known=%v)", unknown.String(), unknown.Known())
	}

	winStart := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	winEnd := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)

	f := backend.UpdateForecast{
		WorkID:         50,
		PrimaryMangaID: 500,
		Predictions: []backend.UpdatePrediction{
			{MangaID: 500, SourceID: "1", Reason: string(ReasonCompleted)},
			{MangaID: 501, SourceID: "2", Reason: string(ReasonHiatus)},
			{MangaID: 502, SourceID: "3", Reason: string(ReasonInsufficientSamples), Samples: 1},
			// Reason says "overdue" but has no server window: IsOverdue must remain false (never invent a date).
			{MangaID: 503, SourceID: "4", Reason: string(ReasonOverdue)},
			{MangaID: 504, SourceID: "5", Reason: "future_reason_v99", Start: winStart, End: winEnd, Samples: 5},
		},
	}

	// Exactly at winEnd: NOT overdue yet.
	atEnd := SummarizeWork(f, winEnd)
	if atEnd.HasOverdue {
		t.Fatalf("expected HasOverdue=false at exact window End, got true")
	}
	if ed, ok := atEnd.EditionByManga(504); !ok || ed.IsOverdue || ed.ReasonKnown || ed.Reason != unknown {
		t.Fatalf("edition 504 at End = (%+v, %v)", ed, ok)
	}
	if ed, ok := atEnd.EditionByManga(503); !ok || ed.HasWindow || ed.IsOverdue || ed.Reason != ReasonOverdue || !ed.ReasonKnown {
		t.Fatalf("edition 503 without window = (%+v, %v)", ed, ok)
	}

	// 1ns after winEnd: overdue strictly for edition 504.
	afterEnd := SummarizeWork(f, winEnd.Add(time.Nanosecond))
	if !afterEnd.HasOverdue {
		t.Fatalf("expected HasOverdue=true after window End")
	}
	if ed, ok := afterEnd.EditionByManga(504); !ok || !ed.IsOverdue {
		t.Fatalf("edition 504 after End = (%+v, %v)", ed, ok)
	}
	if ed, ok := afterEnd.EditionByManga(500); !ok || ed.HasWindow || ed.IsOverdue || !ed.ReasonKnown {
		t.Fatalf("completed edition = (%+v, %v)", ed, ok)
	}
}

func TestBuildCalendarAndSummarizeWorksAlignPredDedupOnNextCheck(t *testing.T) {
	loc := time.UTC
	since := time.Date(2026, 10, 1, 0, 0, 0, 0, loc)
	until := time.Date(2026, 10, 31, 0, 0, 0, 0, loc)
	start := time.Date(2026, 10, 10, 9, 0, 0, 0, loc)
	end := time.Date(2026, 10, 10, 18, 0, 0, 0, loc)
	check1 := time.Date(2026, 10, 2, 6, 0, 0, 0, loc)
	check2 := time.Date(2026, 10, 3, 6, 0, 0, 0, loc)

	items := []backend.UpdateForecast{{
		WorkID:         77,
		PrimaryMangaID: 700,
		Predictions: []backend.UpdatePrediction{
			{MangaID: 700, SourceID: "s1", Start: start, End: end, Samples: 5, NextCheck: check1},
			{MangaID: 700, SourceID: "s1", Start: start, End: end, Samples: 5, NextCheck: check2},
			// Exact duplicate of the first entry collapses in both projections.
			{MangaID: 700, SourceID: "s1", Start: start, End: end, Samples: 5, NextCheck: check1},
		},
	}}

	cal := BuildCalendar(items, since, until, loc)
	sum := SummarizeWorks(items, start.Add(-time.Hour))
	if len(sum) != 1 || len(sum[0].Editions) != 2 {
		t.Fatalf("SummarizeWorks editions = %+v, want 2 distinct NextCheck entries", sum)
	}
	if len(cal.Days) != 1 || len(cal.Days[0].Predicted) != len(sum[0].Editions) {
		t.Fatalf("Calendar predicted len (%d) should align with SummarizeWorks editions len (%d): %+v",
			len(cal.Days[0].Predicted), len(sum[0].Editions), cal.Days)
	}
	if len(cal.ScheduledChecks) != 2 {
		t.Fatalf("ScheduledChecks len = %d, want 2", len(cal.ScheduledChecks))
	}
	if _, ok := cal.Day(check1); ok {
		t.Fatalf("NextCheck %v leaked into Calendar.Days", check1)
	}
	if _, ok := cal.Day(check2); ok {
		t.Fatalf("NextCheck %v leaked into Calendar.Days", check2)
	}
}
