package shiki

import (
	"context"
	"slices"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const downloadCollectionAPILevel = 29
const downloadPagesAPILevel = 31

var _ backend.DownloadCollection = (*Session)(nil)
var _ backend.DownloadListings = (*Session)(nil)
var _ backend.DownloadPageReader = (*Session)(nil)

// StoredMangaDetail skips source initialization for downloaded books.
func (s *Session) StoredMangaDetail(ctx context.Context, manga int) (backend.MangaDetail, error) {
	d, err := call(ctx, s, func(c *client.Client) (api.MangaDetail, error) {
		return c.Manga(ctx, int64(manga))
	})
	if err != nil {
		return backend.MangaDetail{}, err
	}
	return detailOf(d), nil
}

// DownloadListings supplies the complete context needed for edition alignment
// and for the limited inventory on servers predating the completed endpoint.
func (s *Session) DownloadListings(ctx context.Context, manga []int) (map[int][]backend.Chapter, error) {
	c, epoch := s.conn()
	out := make(map[int][]backend.Chapter, len(manga))
	for _, id := range manga {
		out[id] = nil
	}
	for chunk := range slices.Chunk(manga, api.MaxChaptersOf) {
		rows, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Chapter, error) {
			return c.ChaptersOf(ctx, ids64(chunk)...)
		})
		if err != nil {
			return nil, err
		}
		for _, ch := range slices.Backward(rows) {
			id := int(ch.MangaID)
			if _, ok := out[id]; !ok || ch.ID <= 0 {
				return nil, backend.ErrIncomplete
			}
			out[id] = append(out[id], backend.Chapter{
				ID: int(ch.ID), Name: ch.Name, Scanlator: ch.Scanlator, Number: backend.DecimalNumber(ch.Number),
				Order: -ch.SourceOrder, Pages: ch.PageCount, Missing: ch.Missing,
				ChapterState: backend.ChapterState{Downloaded: ch.Downloaded, Read: ch.State.Read,
					LastPage: ch.State.LastPage, LastReadAt: unix(ch.State.LastReadAt)},
			})
		}
	}
	return out, nil
}

func (s *Session) CompletedDownloads(ctx context.Context) ([]backend.CompletedDownload, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return nil, err
	}
	if level < downloadCollectionAPILevel {
		return nil, backend.ErrNotSupported
	}

	return s.downloadFiles(ctx, c, epoch, 0)
}

// A transfer from a level 29 or 30 server only needs one receipt.
// Stop the walk once it is found instead of retaining a second inventory.
func (s *Session) downloadFiles(ctx context.Context, c *client.Client, epoch, chapter int) ([]backend.CompletedDownload, error) {
	const limit = 200
	out := make([]backend.CompletedDownload, 0)
	chapters := make(map[int64]bool)
	cursors := make(map[string]bool)
	for cursor := ""; ; {
		page, err := callOn(s, c, epoch, func(c *client.Client) (api.CompletedDownloadPage, error) {
			return c.CompletedDownloads(ctx, cursor, limit)
		})
		if err != nil {
			if client.IsCode(err, api.CodeConflict) {
				return nil, backend.ErrDownloadsMissing
			}
			return nil, err
		}
		if page.Items == nil || len(page.Items) > limit || page.Next != "" && (len(page.Items) == 0 || cursors[page.Next]) {
			return nil, backend.ErrIncomplete
		}
		for _, d := range page.Items {
			if d.ChapterID <= 0 || d.MangaID <= 0 || d.SourceID <= 0 || d.Pages < 0 || chapters[d.ChapterID] {
				return nil, backend.ErrIncomplete
			}
			chapters[d.ChapterID] = true
			if chapter == 0 {
				out = append(out, completedDownloadOf(d))
			} else if d.ChapterID == int64(chapter) {
				return []backend.CompletedDownload{completedDownloadOf(d)}, nil
			}
		}
		if page.Next == "" {
			return out, nil
		}
		cursor = page.Next
		cursors[cursor] = true
	}
}

// A conflict on this endpoint means the download volume is offline.
// Only a changed task or snapshot requires a new selection.
func downloadTransferProblem(err error) error {
	switch {
	case client.IsCode(err, api.CodeDownloadChanged):
		return backend.ErrDownloadChanged
	case client.IsCode(err, api.CodeConflict):
		return backend.ErrDownloadsMissing
	case client.IsCode(err, api.CodeDownloadUnreadable):
		return backend.ErrDownloadUnreadable
	}
	return nil
}

// CompletedDownloadPages keeps a queued transfer tied to the user's original
// selection. Never retry a failed task-specific request as a source download.
func (s *Session) CompletedDownloadPages(ctx context.Context, task backend.DownloadTask) (backend.DownloadPages, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return backend.DownloadPages{}, err
	}
	var result backend.DownloadPages
	if level >= downloadPagesAPILevel {
		pages, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Page, error) {
			return c.CompletedDownloadPages(ctx, api.DownloadTask{ChapterID: int64(task.Chapter), TaskID: task.TaskID})
		})
		if err != nil {
			if problem := downloadTransferProblem(err); problem != nil {
				return result, problem
			}
			return result, err
		}
		result.Paths, err = pagePaths(pages)
		return result, err
	}
	if level >= downloadCollectionAPILevel {
		// Older versions know the task but expose pages by chapter only.
		// A replacement during the copy must discard the uncommitted bytes.
		result.Confirm = func(ctx context.Context) error {
			files, err := s.downloadFiles(ctx, c, epoch, task.Chapter)
			if err != nil {
				return err
			}
			if len(files) != 1 || files[0].TaskID != task.TaskID {
				return backend.ErrDownloadChanged
			}
			if files[0].Unavailable {
				return backend.ErrDownloadUnreadable
			}
			return nil
		}
		if err := result.Confirm(ctx); err != nil {
			return backend.DownloadPages{}, err
		}
	} else if task.TaskID != "" {
		return backend.DownloadPages{}, backend.ErrDownloadChanged
	}
	pages, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Page, error) { return c.Pages(ctx, int64(task.Chapter)) })
	if err != nil {
		return backend.DownloadPages{}, err
	}
	result.Paths, err = pagePaths(pages)
	return result, err
}

func completedDownloadOf(d api.CompletedDownload) backend.CompletedDownload {
	item := backend.CompletedDownload{
		TaskID:  d.TaskID,
		Chapter: int(d.ChapterID), Manga: int(d.MangaID), SourceID: strconv.FormatInt(d.SourceID, 10),
		Title: d.MangaTitle, Cover: d.Cover, Name: d.ChapterName, Scanlator: d.Scanlator,
		// Shiki numbers newest first. Only a subset of the title may be downloaded.
		Order: -d.SourceOrder, Number: backend.DecimalNumber(d.Number), Pages: d.Pages,
		Missing: d.Missing, Retained: d.Retained, Unavailable: d.Unavailable,
	}
	if !d.FetchedAt.IsZero() {
		item.FetchedAt = d.FetchedAt.Unix()
	}
	if !d.CompletedAt.IsZero() {
		item.CompletedAt = d.CompletedAt.Unix()
	}
	return item
}
