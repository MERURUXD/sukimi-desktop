package shiki

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Shiki shares the download queue across accounts. Any user can enqueue, cancel, or pause it; only admins can delete downloaded chapters.

var downloadStates = map[string]backend.DownloadState{
	api.DownloadQueued:      backend.DownloadQueued,
	api.DownloadDownloading: backend.DownloadDownloading,
	api.DownloadDone:        backend.DownloadFinished,
	api.DownloadFailed:      backend.DownloadFailed,
}

// downloadState treats an unknown server state as queued so the chapter stays visible and counts as unfinished.
func downloadState(s string) backend.DownloadState {
	if st, ok := downloadStates[s]; ok {
		return st
	}
	return backend.DownloadQueued
}

// DownloadQueue reports Running when not paused; Shiki has no separate stopped-but-unpaused state.
// Fetch Downloads and Downloader concurrently under a shared epoch, then fill covers from the session cache
// and request manga summaries only for uncached manga IDs.
func (s *Session) DownloadQueue(ctx context.Context) (backend.DownloadQueue, error) {
	c, epoch := s.conn()
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		errMu    sync.Mutex
		firstErr error
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		cancel()
	}

	var (
		d  api.Downloader
		wg sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		got, err := callOn(s, c, epoch, func(c *client.Client) (api.Downloader, error) { return c.Downloader(reqCtx) })
		if err != nil {
			recordErr(err)
			return
		}
		d = got
	}()

	q, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Download, error) { return c.Downloads(reqCtx) })
	if err != nil {
		recordErr(err)
	}
	wg.Wait()
	if s.current() != epoch {
		return backend.DownloadQueue{}, backend.ErrNoToken
	}
	if firstErr != nil {
		return backend.DownloadQueue{}, firstErr
	}

	var covers map[int]string
	if len(q) > 0 {
		seen := make(map[int]struct{})
		covers = make(map[int]string)
		var missing []int

		s.mu.Lock()
		if s.epoch != epoch {
			s.mu.Unlock()
			return backend.DownloadQueue{}, backend.ErrNoToken
		}
		gen := s.downloadCoversGen
		cached := s.downloadCovers
		if s.downloadCoversEpoch != epoch {
			cached = nil
		}
		for _, x := range q {
			id := int(x.MangaID)
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			if cover, ok := cached[id]; ok {
				covers[id] = cover
			} else {
				missing = append(missing, id)
			}
		}
		s.mu.Unlock()

		if len(missing) > 0 {
			sums, err := s.summariesOn(ctx, c, epoch, missing)
			if err != nil {
				return backend.DownloadQueue{}, err
			}
			for _, m := range sums {
				covers[int(m.Manga.ID)] = m.Manga.Cover
			}
			s.mu.Lock()
			if s.epoch != epoch {
				s.mu.Unlock()
				return backend.DownloadQueue{}, backend.ErrNoToken
			}
			if s.downloadCoversGen == gen && len(sums) > 0 {
				if s.downloadCoversEpoch != epoch || len(s.downloadCovers)+len(sums) > downloadCoverCacheCap {
					s.downloadCovers = nil
					s.downloadCoversEpoch = epoch
				}
				if s.downloadCovers == nil {
					s.downloadCovers = make(map[int]string, min(len(sums), downloadCoverCacheCap))
					s.downloadCoversEpoch = epoch
				}
				for _, m := range sums {
					id := int(m.Manga.ID)
					if _, exists := s.downloadCovers[id]; exists || len(s.downloadCovers) < downloadCoverCacheCap {
						s.downloadCovers[id] = m.Manga.Cover
					}
				}
			}
			s.mu.Unlock()
		}
	}

	out := backend.DownloadQueue{Running: !d.Paused, Full: d.Full, FilesMissing: d.FilesMissing, Items: make([]backend.Download, len(q))}
	for i, x := range q {
		out.Items[i] = backend.Download{TaskID: x.TaskID, Chapter: int(x.ChapterID), Manga: int(x.MangaID), Title: x.MangaTitle,
			Cover: covers[int(x.MangaID)], SourceID: strconv.FormatInt(x.SourceID, 10), Name: x.ChapterName,
			Pages: x.Pages, State: downloadState(x.State), Tries: x.Tries}
		if x.Pages > 0 {
			out.Items[i].Progress = float64(x.Done) / float64(x.Pages)
		}
	}
	return out, nil
}

// batches limits each request to Shiki's maximum batch size.
func batches(ctx context.Context, s *Session, ids []int, fn func(*client.Client, []int64) error) error {
	c, epoch := s.conn()
	return batchesOn(s, c, epoch, ids, fn)
}

func batchesOn(s *Session, c *client.Client, epoch int, ids []int, fn func(*client.Client, []int64) error) error {
	for chunk := range slices.Chunk(ids, api.MaxBatch) {
		if err := doOn(s, c, epoch, func(c *client.Client) error { return fn(c, ids64(chunk)) }); err != nil {
			return err
		}
	}
	return nil
}

// EnqueueDownloads queues chapters the user picked. Where the server supports
// it, they are kept from delete-after-read, unlike automatic downloads.
func (s *Session) EnqueueDownloads(ctx context.Context, chapters []int) error {
	_, err := s.QueueDownloads(ctx, chapters, false, nil)
	return err
}

// RetryDownloads preserves the existing retention policy.
func (s *Session) RetryDownloads(ctx context.Context, chapters []int) error {
	_, err := s.QueueDownloads(ctx, chapters, true, nil)
	return err
}

func (s *Session) QueueDownloads(ctx context.Context, chapters []int, retry bool, accepted backend.DownloadAccepted) (int, error) {
	c, epoch := s.conn()
	return s.enqueueOn(ctx, c, epoch, chapters, retry, accepted)
}

func (s *Session) enqueueOn(ctx context.Context, c *client.Client, epoch int, chapters []int, retry bool, accepted backend.DownloadAccepted) (int, error) {
	level, err := s.apiLevel(ctx, c, epoch)
	if err != nil {
		return 0, err
	}
	return s.queueChunks(ctx, c, epoch, chapters, !retry && level >= downloadPolicyAPILevel, level, accepted)
}

// Commit each chunk's receipts only after the epoch check. A later server
// error must not erase earlier successes or claim the rejected suffix.
func (s *Session) queueChunks(ctx context.Context, c *client.Client, epoch int, chapters []int, keep bool, level int, accepted backend.DownloadAccepted) (int, error) {
	for _, id := range chapters {
		if id <= 0 {
			return 0, backend.ErrRejected
		}
	}
	queued := 0
	for chunk := range slices.Chunk(chapters, api.MaxBatch) {
		r, err := callOn(s, c, epoch, func(c *client.Client) (api.DownloadEnqueued, error) {
			return c.QueueDownloads(ctx, keep, ids64(chunk)...)
		})
		if errors.Is(err, backend.ErrNoToken) {
			return 0, err
		}
		if err != nil {
			return queued, err
		}
		if r.Queued < 0 || r.Queued > len(chunk) {
			return queued, backend.ErrIncomplete
		}
		var tasks []backend.DownloadTask
		if level < downloadCollectionAPILevel {
			// The legacy count cannot identify which chapters were already in
			// another client's queue. Only a fully accepted chunk is ours.
			if accepted != nil && r.Queued == len(chunk) {
				tasks = backend.ChapterTasks(chunk)
			}
		} else {
			if len(r.Tasks) != r.Queued {
				return queued, backend.ErrIncomplete
			}
			requested := make(map[int]bool, len(chunk))
			for _, id := range chunk {
				requested[id] = true
			}
			tasks = make([]backend.DownloadTask, 0, r.Queued)
			for _, task := range r.Tasks {
				id := int(task.ChapterID)
				if !requested[id] || task.TaskID == "" {
					return queued, backend.ErrIncomplete
				}
				delete(requested, id)
				tasks = append(tasks, backend.DownloadTask{Chapter: id, TaskID: task.TaskID})
			}
		}
		if accepted != nil && len(tasks) != 0 {
			accepted(tasks)
		}
		queued += r.Queued
	}
	return queued, nil
}

// EnqueueUnread queues chapters still listed by their source that are unread and not downloaded, oldest first per manga, and returns the number newly queued.
func (s *Session) EnqueueUnread(ctx context.Context, manga []int) (int, error) {
	return s.EnqueueUnreadTasks(ctx, manga, nil, nil)
}

func (s *Session) EnqueueUnreadTasks(ctx context.Context, manga []int, skip map[int]bool, accepted backend.DownloadAccepted) (int, error) {
	c, epoch := s.conn()
	byManga := map[int][]int{}
	for chunk := range slices.Chunk(manga, api.MaxChaptersOf) {
		chapters, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Chapter, error) { return c.ChaptersOf(ctx, ids64(chunk)...) })
		if err != nil {
			return 0, err
		}
		// The server lists each manga's chapters newest first; traverse backward to queue oldest first.
		for _, ch := range slices.Backward(chapters) {
			if !ch.Missing && !ch.State.Read && !ch.Downloaded && !skip[int(ch.ID)] {
				byManga[int(ch.MangaID)] = append(byManga[int(ch.MangaID)], int(ch.ID))
			}
		}
	}
	var ids []int
	owners := make(map[int]int)
	for _, m := range manga {
		for _, id := range byManga[m] {
			owners[id] = m
		}
		ids = append(ids, byManga[m]...)
		delete(byManga, m)
	}
	if len(ids) == 0 {
		if s.current() != epoch {
			return 0, backend.ErrNoToken
		}
		return 0, nil
	}
	return s.enqueueOn(ctx, c, epoch, ids, false, func(tasks []backend.DownloadTask) {
		if accepted == nil {
			return
		}
		for i := range tasks {
			if tasks[i].TaskID == "" {
				tasks[i].Manga = owners[tasks[i].Chapter]
			}
		}
		accepted(tasks)
	})
}

func (s *Session) DequeueDownloads(ctx context.Context, chapters []int) error {
	return batches(ctx, s, chapters, func(c *client.Client, ids []int64) error { return c.CancelDownloads(ctx, ids...) })
}

func (s *Session) MoveDownload(ctx context.Context, chapter, to int) error {
	return do(ctx, s, func(c *client.Client) error { return c.MoveDownload(ctx, int64(chapter), to) })
}

func (s *Session) SetDownloading(ctx context.Context, running bool) error {
	err := do(ctx, s, func(c *client.Client) error { return c.SetDownloadsPaused(ctx, !running) })
	if running && client.IsCode(err, api.CodeConflict) {
		return backend.ErrDownloadsMissing
	}
	return err
}

const missingDownloadsAPILevel = 26

func (s *Session) ForgetMissingDownloads(ctx context.Context) (int, error) {
	return callAtAPILevel(ctx, s, missingDownloadsAPILevel, func(c *client.Client) (int, error) { return c.ForgetMissingDownloads(ctx) })
}

// A stale menu must not remove a new job for the same chapter. There is
// no safe fallback to unconditional deletion on an older server.
func (s *Session) DeleteCompletedDownload(ctx context.Context, task backend.DownloadTask) (backend.Downloaded, error) {
	const conditionalDeleteAPILevel = 30
	rows, err := callAtAPILevel(ctx, s, conditionalDeleteAPILevel, func(c *client.Client) ([]api.MangaDownloads, error) {
		return c.DeleteCompletedDownload(ctx, api.DownloadTask{ChapterID: int64(task.Chapter), TaskID: task.TaskID})
	})
	if client.IsCode(err, api.CodeConflict) {
		return backend.Downloaded{}, backend.ErrDownloadChanged
	}
	if err != nil {
		return backend.Downloaded{}, err
	}
	if len(rows) != 1 || rows[0].ID < 1 || rows[0].DownloadedCount < 0 ||
		len(rows[0].ChapterIDs) != 1 || rows[0].ChapterIDs[0] != int64(task.Chapter) {
		return backend.Downloaded{}, backend.ErrIncomplete
	}
	return backend.Downloaded{Manga: int(rows[0].ID), Chapter: task.Chapter, MangaDownloaded: rows[0].DownloadedCount}, nil
}

// DeleteDownloads reports removed copies and omits chapters unknown to the server.
// If a later batch fails, results from completed batches are still returned, except
// when the session is superseded (backend.ErrNoToken), in which case nil is returned
// so stale session results are not applied.
func (s *Session) DeleteDownloads(ctx context.Context, chapters []int) ([]backend.Downloaded, error) {
	var out []backend.Downloaded
	err := batches(ctx, s, chapters, func(c *client.Client, ids []int64) error {
		manga, err := c.DeleteDownloads(ctx, ids...)
		for _, m := range manga {
			for _, ch := range m.ChapterIDs {
				out = append(out, backend.Downloaded{Chapter: int(ch), Manga: int(m.ID), MangaDownloaded: m.DownloadedCount})
			}
		}
		return err
	})
	if errors.Is(err, backend.ErrNoToken) {
		return nil, err
	}
	return out, err
}
