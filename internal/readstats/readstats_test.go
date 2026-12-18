package readstats

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var tz = time.FixedZone("UTC+8", 8*3600)

func at(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, tz) }

func day(t time.Time, minutes, chapters, pages int) backend.StatsDay {
	return backend.StatsDay{Date: t, Duration: time.Duration(minutes) * time.Minute, Chapters: chapters, Pages: pages}
}

// December 10, 2026 is a Thursday.
var now = time.Date(2026, 12, 10, 21, 0, 0, 0, tz)

func book() *Book {
	return NewBook([]backend.StatsDay{
		day(at(2025, 3, 2), 0, 4, 0), // Before session reporting, only completions were recorded.
		day(at(2026, 11, 3), 50, 3, 60),
		day(at(2026, 12, 1), 30, 2, 40),
		day(at(2026, 12, 8), 20, 1, 20),
		day(at(2026, 12, 9), 45, 3, 50),
		day(at(2026, 12, 10), 100, 4, 90),
	}, tz)
}

func TestCurrentAndStep(t *testing.T) {
	b := book()
	w := Current(Week, now, b.First())
	if !w.Start.Equal(at(2026, 12, 7)) || !w.End.Equal(at(2026, 12, 14)) || w.Days() != 7 || w.Elapsed(now) != 4 {
		t.Fatalf("Unexpected week range: %v to %v, %d days, %d elapsed", w.Start, w.End, w.Days(), w.Elapsed(now))
	}
	if w.HasNext(now) || !w.HasPrev(b.First()) {
		t.Fatal("The current week should allow stepping back but not forward")
	}
	if p := w.Step(-1); !p.Start.Equal(at(2026, 11, 30)) || !p.HasNext(now) {
		t.Fatalf("Unexpected previous week: %v", p.Start)
	}
	m := Current(Month, now, b.First())
	if !m.Start.Equal(at(2026, 12, 1)) || m.Days() != 31 || m.Step(-1).Days() != 30 {
		t.Fatalf("Unexpected current month: %v, %d days", m.Start, m.Days())
	}
	y := Current(Year, now, b.First())
	if y.Step(-1).HasPrev(b.First()) {
		t.Fatal("2025 is the earliest year; stepping back should not be possible")
	}
	all := Current(All, now, b.First())
	if !all.Start.Equal(at(2025, 1, 1)) || !all.End.Equal(at(2027, 1, 1)) || all.HasPrev(b.First()) || all.HasNext(now) {
		t.Fatalf("Unexpected all-time range: %v to %v", all.Start, all.End)
	}
	if empty := Current(All, now, time.Time{}); !empty.Start.Equal(at(2026, 1, 1)) || empty.HasPrev(time.Time{}) {
		t.Fatalf("Unexpected all-time range with no records: %v", empty.Start)
	}
}

func TestSummaryAndCompare(t *testing.T) {
	b := book()
	m := Current(Month, now, b.First())
	s := b.Summarize(m.Start, m.End)
	if s.Duration != 195*time.Minute || s.Chapters != 10 || s.Pages != 200 || s.ReadDays != 4 || s.UntimedDays != 0 {
		t.Fatalf("Unexpected summary for this month: %+v", s)
	}
	if s.PerChapter() != 195*time.Minute/10 || s.PerPage() != 195*time.Minute/200 {
		t.Fatalf("Unexpected reading rates: %v %v", s.PerChapter(), s.PerPage())
	}
	// Compare the first ten days of this month with the first ten days of the previous month.
	from, to, ok := m.Compare(now)
	if !ok || !from.Equal(at(2026, 11, 1)) || !to.Equal(at(2026, 11, 11)) {
		t.Fatalf("Unexpected comparison range: %v to %v", from, to)
	}
	if p := b.Summarize(from, to); p.Duration != 50*time.Minute {
		t.Fatalf("Unexpected summary for the same period last month: %+v", p)
	}
	// A completed period compares against the entire previous period.
	from, to, _ = m.Step(-1).Compare(now)
	if !from.Equal(at(2026, 10, 1)) || !to.Equal(at(2026, 11, 1)) {
		t.Fatalf("Unexpected comparison range for last month: %v to %v", from, to)
	}
	// Exclude days with completion counts but no timed reading from rate calculations.
	y := Current(Year, now, b.First()).Step(-1)
	old := b.Summarize(y.Start, y.End)
	if old.UntimedDays != 1 || old.Chapters != 4 || old.PerChapter() != 0 {
		t.Fatalf("Unexpected summary for 2025: %+v", old)
	}
	if _, _, ok := Current(All, now, b.First()).Compare(now); ok {
		t.Fatal("All time should have no comparison period")
	}
}

func TestBucketsAndStreaks(t *testing.T) {
	b := book()
	w := b.Buckets(Current(Week, now, b.First()), now)
	if len(w) != 7 || w[1].Duration != 20*time.Minute || w[3].Chapters != 4 || w[3].Future || !w[4].Future {
		t.Fatalf("Unexpected chart bars for this week: %+v", w)
	}
	y := b.Buckets(Current(Year, now, b.First()), now)
	if len(y) != 12 || y[10].Duration != 50*time.Minute || y[11].Duration != 195*time.Minute || y[11].ReadDays != 4 {
		t.Fatalf("Unexpected chart bars for this year: %+v", y)
	}
	all := b.Buckets(Current(All, now, b.First()), now)
	if len(all) != 2 || all[0].UntimedDays != 1 || all[1].Chapters != 13 {
		t.Fatalf("Unexpected all-time chart bars: %+v", all)
	}
	if n := b.Streak(now); n != 3 {
		t.Fatalf("Unexpected streak length: %d days", n)
	}
	// If today has no reads yet, start the streak at yesterday.
	if n := b.Streak(now.AddDate(0, 0, 1)); n != 3 {
		t.Fatalf("Unexpected streak length after a one-day interval: %d days", n)
	}
	if n := b.Streak(now.AddDate(0, 0, 2)); n != 0 {
		t.Fatalf("A two-day break still counted as a streak of %d days", n)
	}
	m := Current(Month, now, b.First())
	if n := b.Longest(m.Start, m.End); n != 3 {
		t.Fatalf("Unexpected longest streak for this month: %d days", n)
	}
}

func TestLevelsAndScale(t *testing.T) {
	for _, c := range []struct {
		d    Day
		want int
	}{
		{Day{}, 0},
		{Day{Chapters: 2}, -1},
		{Day{Duration: 10 * time.Minute}, 1},
		{Day{Duration: 40 * time.Minute}, 2},
		{Day{Duration: 99 * time.Minute}, 3},
		{Day{Duration: 3 * time.Hour}, 4},
	} {
		if got := Level(c.d); got != c.want {
			t.Errorf("%+v: got level %d, want %d", c.d, got, c.want)
		}
	}
	if LevelOf(time.Hour, time.Hour, false) != 4 || LevelOf(time.Minute, time.Hour, false) != 1 || LevelOf(0, time.Hour, true) != -1 || LevelOf(0, 0, false) != 0 {
		t.Fatal("Incorrect level for monthly buckets")
	}
	for v, want := range map[float64]float64{0: 1, 0.5: 0.5, 3: 5, 7: 10, 12: 20, 100: 100, 260: 500} {
		if got := NiceTop(v); got != want {
			t.Errorf("NiceTop(%v) = %v, want %v", v, got, want)
		}
	}
	for v, want := range map[float64]float64{0: 60, 15: 20, 45: 60, 100: 120, 150: 180, 601: 660} {
		if got := NiceMinutes(v); got != want {
			t.Errorf("NiceMinutes(%v) = %v, want %v", v, got, want)
		}
	}
}
