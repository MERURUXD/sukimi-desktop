package shiki

import (
	"context"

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
