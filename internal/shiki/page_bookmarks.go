package shiki

import (
	"context"
	"strconv"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const pageBookmarksAPILevel = 14

var _ backend.PageBookmarks = (*Session)(nil)

func (s *Session) PageBookmarksSupported(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= pageBookmarksAPILevel, err
}

func (s *Session) PageBookmarks(ctx context.Context, q backend.PageBookmarkQuery) (backend.Page[backend.PageBookmark], error) {
	if q.WorkID < 0 || q.MangaID < 0 || q.Limit < 0 {
		return backend.Page[backend.PageBookmark]{}, backend.ErrRejected
	}
	p, err := callAtAPILevel(ctx, s, pageBookmarksAPILevel, func(c *client.Client) (api.PageBookmarkPage, error) {
		return c.PageBookmarks(ctx, client.PageBookmarkQuery{
			WorkID:  q.WorkID,
			MangaID: int64(q.MangaID),
			Cursor:  q.Cursor,
			Limit:   q.Limit,
		})
	})
	if err != nil {
		return backend.Page[backend.PageBookmark]{}, err
	}
	return pageBookmarkPageOf(p), nil
}

func pageBookmarkPageOf(p api.PageBookmarkPage) backend.Page[backend.PageBookmark] {
	items := make([]backend.PageBookmark, 0, len(p.Entries))
	for _, e := range p.Entries {
		var createdAt time.Time
		if e.CreatedAt != nil {
			createdAt = *e.CreatedAt
		}
		items = append(items, backend.PageBookmark{
			WorkID:          e.WorkID,
			MangaID:         int(e.MangaID),
			Title:           e.Title,
			ChapterID:       int(e.ChapterID),
			ChapterName:     e.ChapterName,
			ChapterMissing:  e.ChapterMissing,
			SourceID:        strconv.FormatInt(e.SourceID, 10),
			SourceName:      e.SourceName,
			SourceAvailable: e.SourceAvailable,
			Page:            e.Page,
			CreatedAt:       createdAt,
		})
	}
	return backend.Page[backend.PageBookmark]{
		Items: items,
		Next:  p.Next,
		Total: -1,
	}
}
