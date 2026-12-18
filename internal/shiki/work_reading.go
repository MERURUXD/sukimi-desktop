package shiki

import (
	"context"
	"slices"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const workReadingAPILevel = 7

var _ backend.WorkReading = (*Session)(nil)

func (s *Session) WorkReadingSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= workReadingAPILevel, err
}

func (s *Session) LatestWorkChapter(ctx context.Context, work backend.Work) (backend.WorkChapter, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return backend.WorkChapter{}, err
	}
	if level < worksAPILevel {
		return backend.WorkChapter{}, backend.ErrNotSupported
	}
	return callOn(s, c, epoch, func(c *client.Client) (backend.WorkChapter, error) {
		if level >= workReadingAPILevel {
			page, err := c.WorkHistory(ctx, work.ID, "", 1)
			if err != nil || len(page.Entries) == 0 {
				return backend.WorkChapter{}, err
			}
			r := page.Entries[0]
			if !slices.Contains(work.MangaIDs, int(r.Manga.ID)) {
				return backend.WorkChapter{}, backend.ErrRejected
			}
			return backend.WorkChapter{MangaID: int(r.Manga.ID), ChapterID: int(r.Chapter.ID)}, nil
		}

		// Older servers have no work history endpoint. Detail fallback includes delisted chapters and preserves original timestamp precision.
		var latest backend.WorkChapter
		var lastRead time.Time
		for _, id := range work.MangaIDs {
			detail, err := c.Manga(ctx, int64(id))
			if err != nil {
				return backend.WorkChapter{}, err
			}
			for _, ch := range detail.Chapters {
				at := ch.State.LastReadAt
				if at != nil && (at.After(lastRead) || at.Equal(lastRead) && int(ch.ID) > latest.ChapterID) {
					latest, lastRead = backend.WorkChapter{MangaID: id, ChapterID: int(ch.ID)}, *at
				}
			}
		}
		return latest, nil
	})
}

func (s *Session) WorkHistory(ctx context.Context, workID int64, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	if workID <= 0 {
		return backend.Page[backend.Read]{}, backend.ErrRejected
	}
	h, err := callAtAPILevel(ctx, s, workReadingAPILevel, func(c *client.Client) (api.HistoryPage, error) {
		return c.WorkHistory(ctx, workID, q.Cursor, feedLimit(q.Limit))
	})
	if err != nil {
		return backend.Page[backend.Read]{}, err
	}
	return historyPageOf(h, q.Since), nil
}

func (s *Session) WorkReadingStats(ctx context.Context, workID int64) (backend.WorkReadingSummary, error) {
	if workID <= 0 {
		return backend.WorkReadingSummary{}, backend.ErrRejected
	}
	st, err := callAtAPILevel(ctx, s, workReadingAPILevel, func(c *client.Client) (api.Stats, error) {
		return c.Stats(ctx, client.StatsQuery{WorkID: workID})
	})
	if err != nil {
		return backend.WorkReadingSummary{}, err
	}
	return backend.WorkReadingSummary{
		Duration:          time.Duration(st.DurationMs) * time.Millisecond,
		ChaptersRead:      st.ChaptersRead,
		Sessions:          st.Sessions,
		SessionsWithPages: st.Reading.SessionsWithPages,
		UniquePages:       st.Reading.UniquePages,
	}, nil
}
