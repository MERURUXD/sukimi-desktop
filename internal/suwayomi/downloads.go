package suwayomi

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func (s *Session) DownloadQueue(ctx context.Context) (backend.DownloadQueue, error) {
	r, err := Downloads(ctx, s)
	if err != nil {
		return backend.DownloadQueue{}, err
	}
	queue := slices.Clone(r.DownloadStatus.Queue)
	slices.SortStableFunc(queue, func(x, y DownloadsDownloadStatusQueueDownloadType) int { return cmp.Compare(x.Position, y.Position) })
	out := backend.DownloadQueue{Running: r.DownloadStatus.State == DownloaderStateStarted, Items: make([]backend.Download, len(queue))}
	for i, n := range queue {
		out.Items[i] = backend.Download{
			Chapter: n.Chapter.Id, Manga: n.Manga.Id, Title: n.Manga.Title, Cover: deref(n.Manga.ThumbnailUrl), SourceID: n.Manga.SourceId,
			Name: n.Chapter.Name, Pages: max(n.Chapter.PageCount, 0), Progress: n.Progress, Tries: n.Tries,
			// Lowercasing Suwayomi's enum gives the matching backend state.
			State: backend.DownloadState(strings.ToLower(string(n.State))),
		}
	}
	return out, nil
}

func confirmed(err error, present bool) error {
	if err == nil && !present {
		return backend.ErrIncomplete
	}
	return err
}

func (s *Session) EnqueueDownloads(ctx context.Context, chapters []int) error {
	r, err := EnqueueDownloads(ctx, s, chapters)
	return confirmed(err, r != nil && r.EnqueueChapterDownloads != nil)
}

func (s *Session) EnqueueUnread(ctx context.Context, manga []int) (int, error) {
	return s.EnqueueUnreadTasks(ctx, manga, nil, nil)
}

func (s *Session) EnqueueUnreadTasks(ctx context.Context, manga []int, skip map[int]bool, accepted backend.DownloadAccepted) (int, error) {
	c := s.clientAt(s.currentEpoch())
	r, err := DownloadUnreadIds(ctx, c, manga)
	if err != nil {
		return 0, err
	}
	if r == nil || r.Chapters.Nodes == nil {
		return 0, backend.ErrIncomplete
	}
	var ids []int
	for _, n := range r.Chapters.Nodes {
		if !skip[n.Id] {
			ids = append(ids, n.Id)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	result, err := EnqueueDownloads(ctx, c, ids)
	if err = confirmed(err, result != nil && result.EnqueueChapterDownloads != nil); err != nil {
		return 0, err
	}
	if accepted != nil {
		accepted(backend.ChapterTasks(ids))
	}
	return len(ids), nil
}

func (s *Session) DequeueDownloads(ctx context.Context, chapters []int) error {
	r, err := DequeueDownloads(ctx, s, chapters)
	return confirmed(err, r != nil && r.DequeueChapterDownloads != nil)
}

func (s *Session) MoveDownload(ctx context.Context, chapter, to int) error {
	r, err := ReorderDownload(ctx, s, chapter, to)
	return confirmed(err, r != nil && r.ReorderChapterDownload != nil)
}

func (s *Session) SetDownloading(ctx context.Context, running bool) error {
	if running {
		r, err := StartDownloader(ctx, s)
		return confirmed(err, r != nil && r.StartDownloader != nil)
	}
	r, err := StopDownloader(ctx, s)
	return confirmed(err, r != nil && r.StopDownloader != nil)
}

func (s *Session) DeleteDownloads(ctx context.Context, chapters []int) ([]backend.Downloaded, error) {
	r, err := DeleteDownloads(ctx, s, chapters)
	if err = confirmed(err, r != nil && r.DeleteDownloadedChapters != nil); err != nil {
		return nil, err
	}
	out := make([]backend.Downloaded, len(r.DeleteDownloadedChapters.Chapters))
	for i, ch := range r.DeleteDownloadedChapters.Chapters {
		out[i] = backend.Downloaded{Chapter: ch.Id, Manga: ch.Manga.Id, Downloaded: ch.User.IsDownloaded, MangaDownloaded: ch.Manga.User.DownloadCount}
	}
	return out, nil
}
