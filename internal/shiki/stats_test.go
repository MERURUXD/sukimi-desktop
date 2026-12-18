package shiki_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// Day totals for time, pages, and completions use the caller's UTC offset. Ranking entries include work identity, title, and cover.
func TestReadingStatsByDay(t *testing.T) {
	srv := shikitest.Start(t)
	srv.Import(srv.Admin(), library())
	se := login(t, srv, &backend.MemoryTokens{}, nil)
	ctx := t.Context()
	lib, err := se.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	star := byTitle(t, lib, "星海")
	detail, err := se.MangaDetail(ctx, star.ID, false)
	if err != nil || len(detail.Chapters) < 2 {
		t.Fatalf("Unexpected details: %+v, %v", detail, err)
	}
	// A session starting at 20:00 UTC is already on the next day in UTC+08:00.
	base := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3).Add(20 * time.Hour)
	first := backend.ReadingSession{ID: "a", Chapter: detail.Chapters[0].ID, Started: base, Active: 4 * time.Minute,
		PageCount: 5, Pages: []backend.PageRange{{Start: 0, End: 5}}, Completed: base.Add(5 * time.Minute), Ended: base.Add(5 * time.Minute)}
	second := backend.ReadingSession{ID: "b", Chapter: detail.Chapters[1].ID, Started: base.Add(24 * time.Hour), Active: 6 * time.Minute,
		PageCount: 5, Pages: []backend.PageRange{{Start: 0, End: 3}}, Ended: base.Add(24*time.Hour + 7*time.Minute)}
	for _, r := range []backend.ReadingSession{first, second} {
		if err := se.RecordReading(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	east := 8 * time.Hour
	got, err := se.ReadingStats(ctx, backend.StatsQuery{Offset: east, Top: 5})
	if err != nil {
		t.Fatal(err)
	}
	// On the fixture's older day with no session, count the read from its last-read timestamp without duration.
	if got.Duration != 10*time.Minute || got.Pages != 8 || got.UniquePages != 8 || len(got.Days) != 3 {
		t.Fatalf("Unexpected summary: %+v", got)
	}
	if old := got.Days[0]; old.Duration != 0 || old.Chapters != 1 || old.Pages != 0 {
		t.Fatalf("Unexpected stats for the earlier day: %+v", old)
	}
	day := base.Add(east)
	want := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.FixedZone("", int(east/time.Second)))
	d0, d1 := got.Days[1], got.Days[2]
	if !d0.Date.Equal(want) || d0.Duration != 4*time.Minute || d0.Chapters != 1 || d0.Pages != 5 {
		t.Fatalf("Day 1 = %+v, want %v", d0, want)
	}
	// The second day has a session but no completion, so report zero completions instead of using history.
	if !d1.Date.Equal(want.AddDate(0, 0, 1)) || d1.Duration != 6*time.Minute || d1.Chapters != 0 || d1.Pages != 3 {
		t.Fatalf("Unexpected day 2 stats: %+v", d1)
	}
	if !got.ByWork || len(got.Top) != 1 || got.Top[0].Manga.ID != star.ID || got.Top[0].Manga.Title != "星海" || got.Top[0].Duration != 10*time.Minute {
		t.Fatalf("Rankings: %+v", got.Top)
	}

	// A bounded interval includes Since and excludes Until.
	part, err := se.ReadingStats(ctx, backend.StatsQuery{Since: want.AddDate(0, 0, 1), Until: want.AddDate(0, 0, 2), Offset: east})
	if err != nil || len(part.Days) != 1 || part.Duration != 6*time.Minute {
		t.Fatalf("Unexpected stats for the range: %+v, %v", part, err)
	}
}

// Before API level 5, return ErrNotSupported without requesting reading statistics.
func TestReadingStatsRequiresLevelFive(t *testing.T) {
	var unexpected atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			json.NewEncoder(w).Encode(api.ServerInfo{APILevel: 4})
			return
		}
		unexpected.Add(1)
		http.NotFound(w, r)
	}))
	_, err := se.ReadingStats(t.Context(), backend.StatsQuery{})
	if !errors.Is(err, backend.ErrNotSupported) || unexpected.Load() != 0 {
		t.Fatalf("API level 4: %v, %d unexpected requests", err, unexpected.Load())
	}
}
