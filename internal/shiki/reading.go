package shiki

import (
	"context"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// 带编号和明细（结束、读完、页）的阅读记录从这一级起才收。
const readingSessionAPILevel = 5

var _ backend.ReadingSessions = (*Session)(nil)

// RecordReading 报一次阅读到当时为止的累计。章节已从服务端删掉时服务端略过它，不算出错。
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

var _ backend.ReadingLog = (*Session)(nil)

// ReadingLog 列出记下的阅读会话；会话的明细和这份列表同一级起才有。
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
