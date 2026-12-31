package suwayomi

import (
	"context"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// The queue may forget completed chapters. Enumerate the caller's saved
// chapters, including those outside the library, under one login.
func (s *Session) CompletedDownloads(ctx context.Context) ([]backend.CompletedDownload, error) {
	c := s.clientAt(s.currentEpoch())
	var out []backend.CompletedDownload
	var after *string
	cursors := map[string]bool{}
	for {
		r, err := SavedChapters(ctx, c, 200, after)
		if err != nil {
			return nil, err
		}
		if r == nil || r.Chapters.Nodes == nil {
			return nil, backend.ErrIncomplete
		}
		for _, ch := range r.Chapters.Nodes {
			m := ch.Manga
			if ch.Id <= 0 || m.Id <= 0 {
				return nil, backend.ErrIncomplete
			}
			out = append(out, backend.CompletedDownload{
				Chapter: ch.Id, Manga: m.Id, Title: m.Title, Cover: deref(m.ThumbnailUrl), SourceID: m.SourceId,
				Name: ch.Name, Pages: max(0, ch.PageCount), Number: ch.ChapterNumber, Scanlator: deref(ch.Scanlator),
				Order: ch.SourceOrder, FetchedAt: seconds(ch.FetchedAt),
			})
		}
		page := r.Chapters.PageInfo
		if !page.HasNextPage {
			return out, nil
		}
		after = page.EndCursor
		if after == nil || *after == "" || cursors[*after] || len(r.Chapters.Nodes) == 0 {
			return nil, backend.ErrIncomplete
		}
		cursors[*after] = true
	}
}
