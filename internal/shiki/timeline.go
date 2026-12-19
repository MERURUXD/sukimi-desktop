package shiki

import (
	"context"
	"strconv"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const readingSamplesAPILevel = 13

var (
	_ backend.ReadingTimeline = (*Session)(nil)
	_ backend.ReadingSamples  = (*Session)(nil)
)

func (s *Session) ReadingTimelineSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= readingSessionAPILevel, err
}

func (s *Session) ReadingSamplesSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= readingSamplesAPILevel, err
}

// Bind the probe and all client-side batches to one sign-in. Cancellation
// stops pending requests; the epoch check also covers late responses.
func readingCall[T any](ctx context.Context, s *Session, minLevel int, fn func(context.Context, *client.Client) (T, error)) (T, error) {
	s.mu.Lock()
	c, epoch, lifetime := s.c, s.epoch, s.readingCtx
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	var zero T
	level, err := s.apiLevel(ctx, c, epoch)
	if err == nil && level < minLevel {
		err = backend.ErrNotSupported
	}
	var result T
	if err == nil {
		result, err = callOn(s, c, epoch, func(c *client.Client) (T, error) { return fn(ctx, c) })
	}
	if s.current() != epoch {
		return zero, backend.ErrNoToken
	}
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	return result, err
}

func (s *Session) ReadingTimeline(ctx context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
	var out backend.Page[backend.ReadingVisit]
	if q.WorkID < 0 || q.MangaID < 0 || (q.WorkID == 0) == (q.MangaID == 0) {
		return out, backend.ErrRejected
	}
	minLevel := readingSessionAPILevel
	if q.WorkID != 0 {
		minLevel = workReadingAPILevel
	}
	page, err := readingCall(ctx, s, minLevel, func(ctx context.Context, c *client.Client) (api.ReadingPage, error) {
		return c.ReadingSessions(ctx, client.ReadingQuery{WorkID: q.WorkID, MangaID: int64(q.MangaID), Since: q.Since, Until: q.Until, Cursor: q.Cursor, Limit: q.Limit})
	})
	if err != nil {
		return out, err
	}
	out.Total, out.Next = -1, page.Next
	for _, e := range page.Entries {
		r := backend.ReadingSession{ID: e.SessionID, Chapter: int(e.ChapterID), Started: e.StartedAt, Active: time.Duration(e.DurationMs) * time.Millisecond}
		if e.CompletedAt != nil {
			r.Completed = *e.CompletedAt
		}
		if e.EndedAt != nil {
			r.Ended = *e.EndedAt
		}
		if e.PageCount != nil {
			r.PageCount = *e.PageCount
		}
		if e.Pages != nil {
			r.Pages = make([]backend.PageRange, len(*e.Pages))
			for i, p := range *e.Pages {
				r.Pages[i] = backend.PageRange{Start: p.Start, End: p.End}
			}
		}
		out.Items = append(out.Items, backend.ReadingVisit{ReadingSession: r, MangaID: int(e.MangaID), SourceID: strconv.FormatInt(e.SourceID, 10)})
	}
	return out, nil
}

func (s *Session) ReadingSamples(ctx context.Context, mangaIDs ...int) ([]backend.ReadingSample, error) {
	ids := make([]int64, len(mangaIDs))
	for i, id := range mangaIDs {
		if id <= 0 {
			return nil, backend.ErrRejected
		}
		ids[i] = int64(id)
	}
	samples, err := readingCall(ctx, s, readingSamplesAPILevel, func(ctx context.Context, c *client.Client) ([]api.ReadingSample, error) {
		return c.ReadingSamples(ctx, ids...)
	})
	if err != nil {
		return nil, err
	}
	out := make([]backend.ReadingSample, len(samples))
	for i, e := range samples {
		out[i] = backend.ReadingSample{MangaID: int(e.MangaID), ChapterID: int(e.ChapterID), SourceID: strconv.FormatInt(e.SourceID, 10), SessionID: e.SessionID, Started: e.StartedAt, Active: time.Duration(e.DurationMs) * time.Millisecond, ObservedPages: e.ObservedPages}
		if e.PageCount != nil {
			out[i].PageCount = *e.PageCount
		}
	}
	return out, nil
}
