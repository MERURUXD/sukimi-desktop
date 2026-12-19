package shiki

import (
	"context"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Reading records with an ID, end, completion, and page details are supported starting at this API level.
const readingSessionAPILevel = 5

var _ backend.ReadingSessions = (*Session)(nil)

// RecordReading reports cumulative totals for one session. The server ignores a deleted chapter rather than failing the write.
func (s *Session) RecordReading(ctx context.Context, r backend.ReadingSession) error {
	if r.ID == "" || r.Chapter <= 0 {
		return backend.ErrRejected
	}
	_, err := callAtAPILevel(ctx, s, readingSessionAPILevel, func(c *client.Client) (int, error) {
		return c.RecordReading(ctx, readingReport(r))
	})
	return err
}

func readingReport(r backend.ReadingSession) api.ReadingSession {
	out := api.ReadingSession{
		ChapterID: int64(r.Chapter), StartedAt: r.Started, DurationMs: r.Active.Milliseconds(), SessionID: r.ID,
	}
	if !r.Ended.IsZero() {
		out.EndedAt = new(r.Ended)
	}
	if !r.Completed.IsZero() {
		out.CompletedAt = new(r.Completed)
	}
	if r.PageCount > 0 {
		out.PageCount = new(r.PageCount)
	}
	if r.Pages != nil {
		pages := make([]api.PageRange, len(r.Pages))
		for i, p := range r.Pages {
			pages[i] = api.PageRange{Start: p.Start, End: p.End}
		}
		out.Pages = &pages
	}
	return out
}

// Batched reading samples are available starting at this API level.
const readingSamplesAPILevel = 13

var _ backend.ReadingSamples = (*Session)(nil)

// ReadingSamples returns recent visits with observed pages for the given manga.
// Empty input returns immediately without contacting the server; any non-positive
// ID is rejected with backend.ErrRejected before any batch is sent.
func (s *Session) ReadingSamples(ctx context.Context, manga []int) ([]backend.ReadingSample, error) {
	if len(manga) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(manga))
	for i, id := range manga {
		if id <= 0 {
			return nil, backend.ErrRejected
		}
		ids[i] = int64(id)
	}
	got, err := callAtAPILevel(ctx, s, readingSamplesAPILevel, func(c *client.Client) ([]api.ReadingSample, error) {
		return c.ReadingSamples(ctx, ids...)
	})
	if err != nil {
		return nil, err
	}
	out := make([]backend.ReadingSample, len(got))
	for i, g := range got {
		out[i] = backend.ReadingSample{
			Manga: int(g.MangaID), Chapter: int(g.ChapterID), Session: g.SessionID, Started: g.StartedAt,
			Active: time.Duration(g.DurationMs) * time.Millisecond, Pages: g.ObservedPages,
		}
		if g.PageCount != nil {
			out[i].PageCount = *g.PageCount
		}
	}
	return out, nil
}

var _ backend.ReadingLog = (*Session)(nil)

// ReadingLog lists recorded sessions and requires the same API level as session details.
func (s *Session) ReadingLog(ctx context.Context, q backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
	page, err := callAtAPILevel(ctx, s, readingSessionAPILevel, func(c *client.Client) (api.ReadingPage, error) {
		return c.ReadingSessions(ctx, client.ReadingQuery{Since: q.Since, Until: q.Until, Cursor: q.Cursor, Limit: q.Limit})
	})
	if err != nil {
		return backend.Page[backend.ReadingEntry]{}, err
	}
	out := backend.Page[backend.ReadingEntry]{Items: make([]backend.ReadingEntry, len(page.Entries)), Next: page.Next, Total: -1}
	for i, e := range page.Entries {
		r := backend.ReadingEntry{
			Manga: int(e.MangaID), Chapter: int(e.ChapterID), Started: e.StartedAt,
			Active: time.Duration(e.DurationMs) * time.Millisecond,
		}
		if e.CompletedAt != nil {
			r.Completed = *e.CompletedAt
		}
		out.Items[i] = r
	}
	return out, nil
}
