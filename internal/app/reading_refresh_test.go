package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func TestReadingAckRefreshesVisibleTimeline(t *testing.T) {
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	c := &fakeTimelineConn{queryFn: func(_ context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
		v := backend.ReadingVisit{MangaID: 5, ReadingSession: backend.ReadingSession{ID: "visit", Chapter: 11, Started: now, Active: time.Duration(calls.Add(1)) * time.Minute}}
		return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{v}, Next: "more"}, nil
	}}
	env := newTimelineTestEnv(t, c, now)
	a := env.a
	a.screen, a.section, a.detail = screenMain, sectionLib, &detail{m: &manga{id: 5}}
	span := timelineRange{Since: now.Add(-time.Hour), Until: now.Add(time.Hour)}
	a.loadTimeline(timelineScopeManga(5), span, 5)
	old := env.waitPost()
	a.readingSent(readingEntry{}, nil)
	env.runOne() // Apply the replacement before delivering the canceled response.
	old()
	env.waitInflight()
	if a.timeline.stale || a.timeline.timeline.TotalActive != 2*time.Minute {
		t.Fatal("late first page replaced the refreshed timeline")
	}
	a.loadMoreTimeline()
	old = env.waitPost()
	// Keep unrelated library and chapter requests out of this ordering.
	a.libraryWriting, a.detail.refreshing = true, true
	a.changes.Change = backend.Change{Manga: []int{5}}
	a.applyChanges()
	old()
	env.waitInflight()
	_, qs := c.recorded()
	if len(qs) != 4 || qs[2].Cursor != "more" || qs[3] != qs[0] || a.timeline.timeline.TotalActive != 4*time.Minute {
		t.Fatalf("stale pagination did not restart the same range: %+v", qs)
	}
}

type readingStatsConn struct {
	*statsSliceStubConn
	results chan error
}

func (c *readingStatsConn) RecordReading(ctx context.Context, _ backend.ReadingSession) error {
	select {
	case err := <-c.results:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestReadingAckRefreshesStatsOnce(t *testing.T) {
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	var books, logs atomic.Int32
	c := &readingStatsConn{&statsSliceStubConn{}, make(chan error, 2)}
	c.onStats = func(_ context.Context, q backend.StatsQuery) (backend.StatsReport, error) {
		if !q.Since.IsZero() {
			return backend.StatsReport{}, nil
		}
		// The retry changes the session log without changing the daily totals.
		duration := time.Duration(min(books.Add(1), 2)) * time.Minute
		return backend.StatsReport{Days: []backend.StatsDay{{Date: now, Duration: duration}}}, nil
	}
	c.onLog = func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
		logs.Add(1)
		return backend.Page[backend.ReadingEntry]{}, nil
	}
	env := newTimelineTestEnv(t, c, now)
	a := env.a
	a.screen, a.section = screenMain, sectionStats
	p := a.openStats()
	// Hold the pre-ack snapshot until the new book request has started.
	old := env.waitPost()
	a.reading.outbox = []readingEntry{{s: backend.ReadingSession{ID: "a"}}, {s: backend.ReadingSession{ID: "b"}}}
	a.sendReading()
	c.results <- nil
	env.runOne()
	if !a.reading.sending || a.inflight.Load() != 2 {
		t.Fatal("refreshed before the second report settled")
	}
	c.results <- errors.New("temporary")
	env.runOne()
	env.runOne()
	old()
	env.waitInflight()
	if books.Load() != 2 || logs.Load() != 1 || p.book == nil || p.book.On(now).Duration != 2*time.Minute || len(a.reading.outbox) != 1 {
		t.Fatal("partial send lost the confirmed report or accepted the old snapshot")
	}
	a.section = sectionLib
	a.sendReading()
	c.results <- nil
	env.waitInflight()
	if books.Load() != 2 {
		t.Fatal("hidden stats fetched eagerly")
	}
	a.section = sectionStats
	a.openStats()
	env.waitInflight()
	if books.Load() != 3 || logs.Load() != 2 || p.book.On(now).Duration != 2*time.Minute {
		t.Fatal("cooldown hid the confirmed report")
	}
}
