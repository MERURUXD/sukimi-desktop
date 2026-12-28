package suwayomi

import (
	"context"
	"encoding/json"
	"log"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Suwayomi paginates by offset, using the decimal offset as its cursor.
func offsetOf(cursor string) int {
	n, _ := strconv.Atoi(cursor)
	return n
}

func nextCursor(offset, got int, more bool) string {
	if !more {
		return ""
	}
	return strconv.Itoa(offset + got)
}

// sinceArg passes since-1 to the exclusive greaterThan filter so the second represented by since is included.
func sinceArg(since int64) string { return strconv.FormatInt(since-1, 10) }

func (s *Session) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	offset := offsetOf(q.Cursor)
	if q.Since > 0 {
		return s.readsSince(ctx, q, offset)
	}
	epoch := s.currentEpoch()
	r, err := History(ctx, s.clientAt(epoch), q.Limit, offset)
	if err != nil {
		return backend.Page[backend.Read]{}, err
	}
	c, acct := r.Chapters, s.accountAt(ctx, epoch)
	page := backend.Page[backend.Read]{Items: make([]backend.Read, len(c.Nodes)), Total: c.TotalCount,
		Next: nextCursor(offset, len(c.Nodes), c.PageInfo.HasNextPage)}
	for i, n := range c.Nodes {
		page.Items[i] = backend.Read{
			Chapter: backend.Chapter{ID: n.Id, Name: n.Name, Pages: max(n.PageCount, 0), HiddenAt: acct.hiddenAt(metaMap(n.Meta)),
				ChapterState: backend.ChapterState{Read: n.User.IsRead, LastPage: n.User.LastPageRead, LastReadAt: seconds(n.User.LastReadAt)}},
			Manga: backend.Manga{ID: n.Manga.Id, Title: n.Manga.Title, Cover: deref(n.Manga.ThumbnailUrl), SourceID: n.Manga.SourceId},
		}
	}
	if acct.sessionChanged() {
		return backend.Page[backend.Read]{}, backend.ErrNoToken
	}
	return page, nil
}

func (s *Session) readsSince(ctx context.Context, q backend.ReadsQuery, offset int) (backend.Page[backend.Read], error) {
	epoch := s.currentEpoch()
	r, err := ReadStats(ctx, s.clientAt(epoch), q.Limit, offset, sinceArg(q.Since))
	if err != nil {
		return backend.Page[backend.Read]{}, err
	}
	c, acct := r.Chapters, s.accountAt(ctx, epoch)
	page := backend.Page[backend.Read]{Items: make([]backend.Read, len(c.Nodes)), Total: -1,
		Next: nextCursor(offset, len(c.Nodes), c.PageInfo.HasNextPage)}
	for i, n := range c.Nodes {
		page.Items[i] = backend.Read{
			Chapter: backend.Chapter{HiddenAt: acct.hiddenAt(metaMap(n.Meta)),
				ChapterState: backend.ChapterState{Read: n.User.IsRead, LastReadAt: seconds(n.User.LastReadAt)}},
			Manga: backend.Manga{ID: n.MangaId},
		}
	}
	if acct.sessionChanged() {
		return backend.Page[backend.Read]{}, backend.ErrNoToken
	}
	return page, nil
}

func (s *Session) RecentReads(ctx context.Context) ([]backend.Read, error) {
	epoch := s.currentEpoch()
	r, err := RecentReads(ctx, s.clientAt(epoch))
	if err != nil {
		return nil, err
	}
	reads, acct := make([]backend.Read, len(r.Chapters.Nodes)), s.accountAt(ctx, epoch)
	for i, n := range r.Chapters.Nodes {
		mg := n.Manga
		x := backend.Read{
			Chapter: backend.Chapter{ID: n.Id, Name: n.Name, Number: backend.DecimalNumber(n.ChapterNumber), Pages: max(n.PageCount, 0), HiddenAt: acct.hiddenAt(metaMap(n.Meta)),
				ChapterState: backend.ChapterState{Read: n.User.IsRead, LastPage: n.User.LastPageRead, LastReadAt: seconds(n.User.LastReadAt)}},
			Manga: backend.Manga{ID: mg.Id, Title: mg.Title, Cover: deref(mg.ThumbnailUrl), Author: deref(mg.Author),
				Status: StatusOf(mg.Status), InLibrary: mg.User.InLibrary, Unread: mg.User.UnreadCount},
		}
		if mg.Source != nil {
			x.Manga.SourceID, x.Manga.SourceName = mg.Source.Id, mg.Source.DisplayName
		}
		if u := mg.User.FirstUnreadChapter; u != nil {
			x.FirstUnread = &backend.Chapter{ID: u.Id, Name: u.Name, Number: backend.DecimalNumber(u.ChapterNumber), Pages: max(u.PageCount, 0),
				ChapterState: backend.ChapterState{LastPage: u.User.LastPageRead, LastReadAt: seconds(u.User.LastReadAt)}}
		}
		reads[i] = x
	}
	if acct.sessionChanged() {
		return nil, backend.ErrNoToken
	}
	return reads, nil
}

func (s *Session) Updates(ctx context.Context, q backend.UpdatesQuery) (backend.Page[backend.Update], error) {
	offset := offsetOf(q.Cursor)
	if q.Since > 0 {
		return s.updatesSince(ctx, q, offset)
	}
	r, err := UpdatesFeed(ctx, s, q.Limit, offset)
	if err != nil {
		return backend.Page[backend.Update]{}, err
	}
	c := r.Chapters
	page := backend.Page[backend.Update]{Items: make([]backend.Update, len(c.Nodes)), Total: c.TotalCount,
		Next: nextCursor(offset, len(c.Nodes), c.PageInfo.HasNextPage)}
	for i, n := range c.Nodes {
		u := backend.Update{
			Chapter: backend.Chapter{ID: n.Id, Name: n.Name, FetchedAt: seconds(n.FetchedAt),
				ChapterState: backend.ChapterState{Read: n.User.IsRead, Downloaded: n.User.IsDownloaded}},
			Manga: backend.Manga{ID: n.Manga.Id, Title: n.Manga.Title, Cover: deref(n.Manga.ThumbnailUrl), AddedAt: seconds(n.Manga.User.InLibraryAt)},
		}
		if src := n.Manga.Source; src != nil {
			u.Manga.SourceID, u.Manga.SourceName = src.Id, src.DisplayName
		}
		page.Items[i] = u
	}
	return page, nil
}

func (s *Session) updatesSince(ctx context.Context, q backend.UpdatesQuery, offset int) (backend.Page[backend.Update], error) {
	r, err := WeekUpdates(ctx, s, q.Limit, offset, sinceArg(q.Since))
	if err != nil {
		return backend.Page[backend.Update]{}, err
	}
	c := r.Chapters
	page := backend.Page[backend.Update]{Items: make([]backend.Update, len(c.Nodes)), Total: -1,
		Next: nextCursor(offset, len(c.Nodes), c.PageInfo.HasNextPage)}
	for i, n := range c.Nodes {
		page.Items[i] = backend.Update{
			Chapter: backend.Chapter{ID: n.Id, Name: n.Name, FetchedAt: seconds(n.FetchedAt),
				ChapterState: backend.ChapterState{Read: n.User.IsRead}},
			Manga: backend.Manga{ID: n.Manga.Id, Title: n.Manga.Title, Cover: deref(n.Manga.ThumbnailUrl), AddedAt: seconds(n.Manga.User.InLibraryAt)},
		}
	}
	return page, nil
}

func (s *Session) MangaSummaries(ctx context.Context, ids []int) ([]backend.Manga, error) {
	epoch := s.currentEpoch()
	r, err := MangasByIds(ctx, s.clientAt(epoch), ids)
	if err != nil {
		return nil, err
	}
	if r == nil || r.Mangas.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out, acct := make([]backend.Manga, len(r.Mangas.Nodes)), s.accountAt(ctx, epoch)
	for i, n := range r.Mangas.Nodes {
		out[i] = mangaOf(n.LibraryMangaFields, acct)
	}
	if acct.sessionChanged() {
		return nil, backend.ErrNoToken
	}
	return out, nil
}

func (s *Session) UpdateStatus(ctx context.Context) (backend.UpdateJob, error) {
	r, err := UpdateStatus(ctx, s)
	if err != nil {
		return backend.UpdateJob{}, err
	}
	j := r.LibraryUpdateStatus.JobsInfo
	return backend.UpdateJob{Running: j.IsRunning, Done: j.FinishedJobs, Total: j.TotalJobs}, nil
}

func (s *Session) UpdateLibrary(ctx context.Context) (backend.UpdateJob, error) {
	r, err := UpdateLibrary(ctx, s)
	if err != nil {
		return backend.UpdateJob{}, err
	}
	j := r.UpdateLibrary.UpdateStatus.JobsInfo
	return backend.UpdateJob{Running: j.IsRunning, Done: j.FinishedJobs, Total: j.TotalJobs}, nil
}

// LastUpdate's server timestamp is in milliseconds.
func (s *Session) LastUpdate(ctx context.Context) (int64, error) {
	r, err := LastUpdate(ctx, s)
	if err != nil {
		return 0, err
	}
	return millis(r.LastUpdateTimestamp.Timestamp), nil
}

func (s *Session) Watch(ctx context.Context, w backend.Watcher) {
	l := s.Live()
	l.OnState = w.Live
	l.Subscribe(ctx, LibraryUpdateStatus_Operation, nil, func(data json.RawMessage) {
		var r LibraryUpdateStatusResponse
		if err := json.Unmarshal(data, &r); err != nil {
			log.Printf("Could not decode the library update event: %v; payload %.200s", err, data)
			return
		}
		j := r.LibraryUpdateStatusChanged.JobsInfo
		w.Job(backend.UpdateJob{Running: j.IsRunning, Done: j.FinishedJobs, Total: j.TotalJobs})
	})
}
