package shiki

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// maxFeedPage is Shiki's per-page limit for history and updates; request more via the cursor.
const maxFeedPage = 500

const jobLibraryUpdate = "library.update"

func feedLimit(n int) int {
	if n <= 0 || n > maxFeedPage {
		return maxFeedPage
	}
	return n
}

// HideHistory clears the selected chapters' reading timestamps in Shiki, also removing them from reading statistics, without changing read state, last page, or bookmarks.
// Shiki does not store a hide timestamp, so HiddenAt remains zero.
func (s *Session) HideHistory(ctx context.Context, chapters []int, at int64) error {
	if len(chapters) == 0 {
		return nil
	}
	return do(ctx, s, func(c *client.Client) error {
		_, err := c.DeleteHistory(ctx, api.HistoryDelete{ChapterIDs: ids64(chapters)})
		return err
	})
}

// History lists chapter reads without a total. The adapter applies Since as a cutoff: entries arrive newest first,
// so the first older entry also ends pagination.
func (s *Session) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	h, err := call(ctx, s, func(c *client.Client) (api.HistoryPage, error) {
		return c.ChapterHistory(ctx, q.Cursor, feedLimit(q.Limit))
	})
	if err != nil {
		return backend.Page[backend.Read]{}, err
	}
	return historyPageOf(h, q.Since), nil
}

func historyPageOf(h api.HistoryPage, since int64) backend.Page[backend.Read] {
	page := backend.Page[backend.Read]{Items: make([]backend.Read, 0, len(h.Entries)), Next: h.Next, Total: -1}
	for _, e := range h.Entries {
		r := readOf(e)
		if since > 0 && r.Chapter.LastReadAt < since {
			page.Next = ""
			break
		}
		page.Items = append(page.Items, r)
	}
	return page
}

func readOf(e api.HistoryEntry) backend.Read {
	ch, mg := e.Chapter, e.Manga
	return backend.Read{
		Chapter: backend.Chapter{ID: int(ch.ID), Name: ch.Name, Number: backend.DecimalNumber(ch.Number), Pages: ch.PageCount,
			ChapterState: backend.ChapterState{Read: ch.State.Read, LastPage: ch.State.LastPage, LastReadAt: unix(ch.State.LastReadAt)}},
		Manga: backend.Manga{ID: int(mg.ID), Title: mg.Title, Cover: mg.Cover, SourceID: strconv.FormatInt(mg.SourceID, 10)},
	}
}

// RecentReads enriches history with manga summaries and Shiki's first unread chapter (last unread in source order, excluding unavailable chapters; see minAPILevel).
func (s *Session) RecentReads(ctx context.Context) ([]backend.Read, error) {
	c, epoch := s.conn()
	h, err := callOn(s, c, epoch, func(c *client.Client) (api.HistoryPage, error) {
		return c.ChapterHistory(ctx, "", backend.RecentReadsLimit)
	})
	if err != nil {
		return nil, err
	}
	if len(h.Entries) == 0 {
		return []backend.Read{}, nil
	}
	var ids []int
	for _, e := range h.Entries {
		if !slices.Contains(ids, int(e.Manga.ID)) {
			ids = append(ids, int(e.Manga.ID))
		}
	}
	var (
		sums  []api.MangaSummary
		names map[int64]string
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			sums, err = s.summariesOn(reqCtx, c, epoch, ids)
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			names, err = s.sourceNamesOn(reqCtx, c, epoch)
			return err
		},
	); err != nil {
		return nil, err
	}
	out := make([]backend.Read, len(h.Entries))
	for i, e := range h.Entries {
		out[i] = readOf(e)
		j := slices.IndexFunc(sums, func(m api.MangaSummary) bool { return m.Manga.ID == e.Manga.ID })
		if j < 0 {
			continue
		}
		out[i].Manga = mangaOf(sums[j], names)
		if u := sums[j].FirstUnreadChapter; u != nil {
			out[i].FirstUnread = &backend.Chapter{ID: int(u.ID), Name: u.Name, Number: backend.DecimalNumber(u.Number), Pages: u.PageCount,
				ChapterState: backend.ChapterState{Bookmarked: u.State.Bookmarked, LastPage: u.State.LastPage, LastReadAt: unix(u.State.LastReadAt)}}
		}
	}
	return out, nil
}

// Updates relies on Shiki to exclude each manga's initial fetch; the update response has no AddedAt.
func (s *Session) Updates(ctx context.Context, q backend.UpdatesQuery) (backend.Page[backend.Update], error) {
	c, epoch := s.conn()
	var (
		u     api.UpdatesPage
		names map[int64]string
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			u, err = callOn(s, c, epoch, func(c *client.Client) (api.UpdatesPage, error) {
				return c.Updates(reqCtx, q.Cursor, feedLimit(q.Limit))
			})
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			names, err = s.sourceNamesOn(reqCtx, c, epoch)
			return err
		},
	); err != nil {
		return backend.Page[backend.Update]{}, err
	}
	page := backend.Page[backend.Update]{Items: make([]backend.Update, 0, len(u.Entries)), Next: u.Next, Total: -1}
	for _, e := range u.Entries {
		ch, mg := e.Chapter, e.Manga
		fetched := ch.FetchedAt.Unix()
		if q.Since > 0 && fetched < q.Since {
			page.Next = ""
			break
		}
		page.Items = append(page.Items, backend.Update{
			Chapter: backend.Chapter{ID: int(ch.ID), Name: ch.Name, FetchedAt: fetched,
				ChapterState: backend.ChapterState{Read: ch.State.Read, LastPage: ch.State.LastPage, Downloaded: ch.Downloaded}},
			Manga: backend.Manga{ID: int(mg.ID), Title: mg.Title, Cover: mg.Cover,
				SourceID: strconv.FormatInt(mg.SourceID, 10), SourceName: names[mg.SourceID]},
		})
	}
	return page, nil
}

func (s *Session) MangaSummaries(ctx context.Context, ids []int) ([]backend.Manga, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	c, epoch := s.conn()
	var (
		sums  []api.MangaSummary
		names map[int64]string
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			sums, err = s.summariesOn(reqCtx, c, epoch, ids)
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			names, err = s.sourceNamesOn(reqCtx, c, epoch)
			return err
		},
	); err != nil {
		return nil, err
	}
	out := make([]backend.Manga, len(sums))
	for i, sum := range sums {
		out[i] = mangaOf(sum, names)
	}
	return out, nil
}

func (s *Session) summariesOn(ctx context.Context, c *client.Client, epoch int, ids []int) ([]api.MangaSummary, error) {
	var sums []api.MangaSummary
	for chunk := range slices.Chunk(ids, api.MaxBatch) {
		got, err := callOn(s, c, epoch, func(c *client.Client) ([]api.MangaSummary, error) { return c.MangaSummaries(ctx, ids64(chunk)...) })
		if err != nil {
			return nil, err
		}
		sums = append(sums, got...)
	}
	return sums, nil
}

func (s *Session) status(ctx context.Context) (api.LibraryUpdateStatus, error) {
	return call(ctx, s, func(c *client.Client) (api.LibraryUpdateStatus, error) { return c.LibraryUpdateStatus(ctx) })
}

// UpdateStatus combines the progress of visible library checks, including this account's and scheduled server checks.
func (s *Session) UpdateStatus(ctx context.Context) (backend.UpdateJob, error) {
	st, err := s.status(ctx)
	if err != nil {
		return backend.UpdateJob{}, err
	}
	jobs := map[string]api.Job{}
	for _, j := range st.Running {
		jobs[j.ID] = j
	}
	return jobOf(jobs), nil
}

func jobOf(running map[string]api.Job) backend.UpdateJob {
	var out backend.UpdateJob
	for _, j := range running {
		out.Running = true
		out.Done += j.Done
		out.Total += j.Total
	}
	return out
}

func (s *Session) UpdateLibrary(ctx context.Context) (backend.UpdateJob, error) {
	if _, err := call(ctx, s, func(c *client.Client) (api.Job, error) {
		return c.UpdateLibrary(ctx, api.LibraryUpdateRequest{})
	}); err != nil {
		return backend.UpdateJob{}, err
	}
	return s.UpdateStatus(ctx)
}

func (s *Session) LastUpdate(ctx context.Context) (int64, error) {
	st, err := s.status(ctx)
	if err != nil {
		return 0, err
	}
	return unix(st.LastUpdatedAt), nil
}

// Back off before reconnecting after a dropped stream, increasing the delay up to retryMax.
var (
	retryFirst = time.Second
	retryMax   = 30 * time.Second
)

// Watch follows Shiki's library check and data change events. It seeds the job list from the status endpoint after connecting,
// Then apply job events. On reconnect, or when data was read before the first connection, invalidate all data after reseeding
// because events may have been missed. Stop on ErrNoToken.
func (s *Session) Watch(ctx context.Context, w backend.Watcher) {
	wait := retryFirst
	first := true
	for ctx.Err() == nil {
		c, epoch := s.conn()
		err, woke := s.watchOnce(ctx, c, w, &first, &wait)
		if errors.Is(s.fail(epoch, err), backend.ErrNoToken) {
			return
		}
		if woke {
			wait = retryFirst
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-w.Reconnect:
			timer.Stop()
			wait = retryFirst
			continue
		case <-timer.C:
		}
		wait = min(wait*2, retryMax)
	}
}

// watchOnce runs a single SSE subscription attempt under a dedicated cancellable context,
// ensuring the underlying stream and scanner goroutine exit before Watch backs off or reconnects.
func (s *Session) watchOnce(ctx context.Context, c *client.Client, w backend.Watcher, first *bool, wait *time.Duration) (err error, woke bool) {
	attemptCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wokeFlag atomic.Bool
	if w.Reconnect != nil {
		wakeDone := make(chan struct{})
		defer func() {
			cancel()
			<-wakeDone
			woke = wokeFlag.Load()
		}()
		go func() {
			defer close(wakeDone)
			select {
			case <-w.Reconnect:
				wokeFlag.Store(true)
				cancel()
			case <-attemptCtx.Done():
			}
		}()
	}
	events, err := c.Events(attemptCtx)
	if err != nil {
		return err, false
	}
	defer func() {
		cancel()
		for range events {
		}
	}()
	// A connection that closes immediately (for example, during shutdown or when a proxy cuts the stream) is not a recovery.
	// Reset the backoff only after it survives retryMax, so repeated short connections do not reload the library once a second.
	since := time.Now()
	missed := !*first || w.Loaded != nil && w.Loaded()
	if !*first || missed {
		s.mu.Lock()
		if !*first {
			// Reconnects can follow a server restart or upgrade. Drop the cached API capabilities on reconnect,
			// so subsequent calls re-probe instead of assuming features from the previous server version.
			s.capability = nil
		}
		// Drop cached download covers on reconnect or catch-up because manga cover events may have been missed.
		s.downloadCovers = nil
		s.downloadCoversGen++
		s.mu.Unlock()
	}
	w.Live(true)
	err = s.follow(attemptCtx, events, w, missed)
	*first = false
	w.Live(false)
	if time.Since(since) >= retryMax {
		*wait = retryFirst
	}
	return err, false
}

// follow handles events on one connection until it closes. The stream is already subscribed, so events can queue while status is fetched.
func (s *Session) follow(ctx context.Context, events <-chan api.Event, w backend.Watcher, missed bool) error {
	st, err := s.status(ctx)
	if err != nil {
		return err
	}
	running := map[string]api.Job{}
	for _, j := range st.Running {
		running[j.ID] = j
	}
	w.Job(jobOf(running))
	if missed && w.Changed != nil {
		w.Changed(backend.ChangedAll)
	}
	for ev := range events {
		if ev.Type == api.EventJob {
			if ev.Job == nil || ev.Job.Kind != jobLibraryUpdate {
				continue
			}
			if ev.Job.State == api.JobRunning {
				running[ev.Job.ID] = *ev.Job
			} else {
				delete(running, ev.Job.ID)
			}
			w.Job(jobOf(running))
			continue
		}
		if ch, ok := changeOf(ev); ok {
			s.invalidateDownloadCovers(ch)
			if w.Changed != nil {
				w.Changed(ch)
			}
		}
	}
	return nil
}

func changeOf(ev api.Event) (backend.Change, bool) {
	var ch backend.Change
	switch ev.Type {
	case api.EventLibrary:
		ch.Library = true
	case api.EventDownload:
		if ev.Download == nil || ev.Download.ChapterID != 0 && ev.Download.State != "done" {
			return ch, false
		}
		ch.Downloads = true
	case api.EventDownloader:
		ch.Downloads = true
	case api.EventManga:
		if ev.Changed == nil || len(ev.Changed.MangaIDs) == 0 {
			ch.AllManga = true
		} else {
			ch.Manga = ints(ev.Changed.MangaIDs)
		}
	case api.EventMeta:
		ch.Meta = true
	case api.EventSettings:
		ch.Settings = true
	case api.EventTrackers:
		ch.Trackers = true
	case api.EventSources:
		ch.Sources = true
	default:
		return ch, false
	}
	return ch, true
}
