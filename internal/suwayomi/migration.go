package suwayomi

import (
	"context"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
)

var _ backend.Migration = (*Session)(nil)

func (s *Session) MigrationBook(ctx context.Context, id int, fromSource bool) (backend.MigrationBook, error) {
	if err := ctx.Err(); err != nil {
		return backend.MigrationBook{}, err
	}
	var manga MigrationMangaFields
	var chapters []MigrationChapterFields
	if fromSource {
		r, err := MigrationTarget(ctx, s, id)
		if err != nil {
			return backend.MigrationBook{}, err
		}
		if r.FetchMangaAndChapters == nil || r.FetchMangaAndChapters.Chapters == nil {
			return backend.MigrationBook{}, backend.ErrIncomplete
		}
		manga = r.FetchMangaAndChapters.Manga.MigrationMangaFields
		for _, ch := range r.FetchMangaAndChapters.Chapters {
			chapters = append(chapters, ch.MigrationChapterFields)
		}
	} else {
		r, err := MigrationManga(ctx, s, id)
		if err != nil {
			return backend.MigrationBook{}, err
		}
		if r.Chapters.Nodes == nil {
			return backend.MigrationBook{}, backend.ErrIncomplete
		}
		manga = r.Manga.MigrationMangaFields
		for _, ch := range r.Chapters.Nodes {
			chapters = append(chapters, ch.MigrationChapterFields)
		}
	}
	if manga.Id != id || manga.SourceId == "" || manga.Categories.Nodes == nil {
		return backend.MigrationBook{}, backend.ErrIncomplete
	}
	out := backend.MigrationBook{ID: manga.Id, Title: manga.Title, InLibrary: manga.User.InLibrary, SourceID: manga.SourceId,
		Unread: manga.User.UnreadCount, Downloaded: manga.User.DownloadCount}
	if manga.Source != nil {
		out.SourceName, out.SourceInstalled = manga.Source.DisplayName, true
	}
	for _, c := range manga.Categories.Nodes {
		out.Categories = append(out.Categories, backend.Category{ID: c.Id, Default: c.Default, Meta: metaMap(c.Meta)})
	}
	for _, ch := range chapters {
		out.Chapters = append(out.Chapters, backend.MigrationChapter{ID: ch.Id, Number: ch.ChapterNumber,
			Read: ch.User.IsRead, Bookmarked: ch.User.IsBookmarked, Downloaded: ch.User.IsDownloaded})
	}
	return out, nil
}

func (s *Session) MigratesAll() bool { return false }

// Migrate 在 Suwayomi 上一步步做：服务端没有迁移接口。哪一步失败就停在哪一步，
// 已做的不回滚，旧作品只在别的都确认了之后才移出。
func (s *Session) Migrate(ctx context.Context, from, to int, opts backend.MigrateOptions, step func(backend.MigrateStep)) (out backend.MigrateResult, err error) {
	old, err := s.MigrationBook(ctx, from, false)
	if err != nil {
		return out, err
	}
	target, err := s.MigrationBook(ctx, to, false)
	if err != nil {
		return out, err
	}
	plan := migration.PlanChapters(chapterPlan(old), chapterPlan(target))
	run := func(at backend.MigrateStep, action func() error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		step(at)
		out.Attempted = true
		if err := action(); err != nil {
			return &backend.MigrateStepError{Step: at, Err: err}
		}
		return nil
	}
	if !target.InLibrary {
		if err := run(backend.MigrateAddTarget, func() error {
			m, err := s.AddToLibrary(ctx, to)
			if err == nil {
				out.Added = &m
			}
			return err
		}); err != nil {
			return out, err
		}
	}
	if len(opts.Categories) > 0 {
		if err := run(backend.MigrateCategories, func() error { return s.addCategories(ctx, to, opts.Categories) }); err != nil {
			return out, err
		}
	}
	if opts.Tracks {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		step(backend.MigrateTracks)
		s.copyTracks(ctx, from, to, &out)
	}
	if opts.Read && len(plan.Read) > 0 {
		out.PlannedRead = plan.Read
		if err := run(backend.MigrateRead, func() error {
			unread, err := s.MarkChapters(ctx, plan.Read, true)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(unread, func(u backend.Unread) bool { return u.Manga == to })
			if i < 0 {
				return backend.ErrIncomplete
			}
			out.Read, out.Unread = plan.Read, unread[i].Count
			return nil
		}); err != nil {
			return out, err
		}
	}
	if opts.Bookmarks && len(plan.Bookmarked) > 0 {
		out.PlannedBookmarks = plan.Bookmarked
		if err := run(backend.MigrateBookmarks, func() error {
			if err := s.SetBookmarks(ctx, plan.Bookmarked, true); err != nil {
				return err
			}
			out.Bookmarked = plan.Bookmarked
			return nil
		}); err != nil {
			return out, err
		}
	}
	if opts.KeepOld {
		return out, nil
	}
	if opts.DeleteDownloads {
		var downloaded []int
		for _, ch := range old.Chapters {
			if ch.Downloaded {
				downloaded = append(downloaded, ch.ID)
			}
		}
		if err := s.checkNotDownloading(ctx, from); err != nil {
			return out, &backend.MigrateStepError{Step: backend.MigrateDeleteDownloads, Err: err}
		}
		if len(downloaded) > 0 {
			if err := run(backend.MigrateDeleteDownloads, func() error { return s.deleteOldDownloads(ctx, from, downloaded, &out) }); err != nil {
				return out, err
			}
		}
	}
	err = run(backend.MigrateRemoveOld, func() error {
		out.RemoveAttempted = true
		r, err := RemoveLibraryMangas(ctx, s, []int{from})
		if err != nil {
			return err
		}
		if r.UpdateMangas != nil && slices.ContainsFunc(r.UpdateMangas.Mangas, func(b RemoveLibraryMangasUpdateMangasUpdateMangasPayloadMangasMangaType) bool {
			return b.Id == from && !b.User.InLibrary
		}) {
			out.Removed = true
			return nil
		}
		return backend.ErrIncomplete
	})
	return out, err
}

func chapterPlan(b backend.MigrationBook) []migration.Chapter {
	out := make([]migration.Chapter, len(b.Chapters))
	for i, ch := range b.Chapters {
		out[i] = migration.Chapter{ID: ch.ID, Number: ch.Number, Read: ch.Read, Bookmarked: ch.Bookmarked}
	}
	return out
}

func (s *Session) addCategories(ctx context.Context, manga int, categories []int) error {
	r, err := s.ChangeCategories(ctx, []int{manga}, categories, nil)
	if err != nil {
		return err
	}
	for _, b := range r {
		if b.Manga != manga {
			continue
		}
		seen := map[int]bool{}
		for _, c := range b.Categories {
			seen[c.ID] = true
		}
		if !slices.ContainsFunc(categories, func(id int) bool { return !seen[id] }) {
			return nil
		}
	}
	return backend.ErrIncomplete
}

// copyTracks 把旧作品上的追踪绑到目标作品上：目标已绑同一网站的不动，网站没登录的、
// 绑不上的记在 TrackFailures 里，读不到追踪就整步跳过。Suwayomi 只认这次会话里搜到过的条目，
// 所以先按标题搜一次。
func (s *Session) copyTracks(ctx context.Context, from, to int, out *backend.MigrateResult) {
	trackers, err := s.Trackers(ctx)
	var old, existing []backend.Track
	if err == nil {
		old, err = s.Tracks(ctx, from)
	}
	if err == nil && len(old) > 0 {
		existing, err = s.Tracks(ctx, to)
	}
	if err != nil {
		out.Attempted, out.TracksSkipped = true, true
		return
	}
	taken := map[int]bool{}
	for _, t := range existing {
		taken[t.TrackerID] = true
	}
	for _, record := range old {
		if taken[record.TrackerID] || ctx.Err() != nil {
			continue
		}
		taken[record.TrackerID] = true
		i := slices.IndexFunc(trackers, func(t backend.Tracker) bool { return t.ID == record.TrackerID })
		if i < 0 || !trackers[i].LoggedIn || trackers[i].TokenExpired {
			name := ""
			if i >= 0 {
				name = trackers[i].Name
			}
			out.TrackFailures = append(out.TrackFailures, name)
			continue
		}
		tracker := trackers[i]
		out.Attempted, out.TracksAttempted = true, true
		if !s.bindCopiedTrack(ctx, to, tracker, record) {
			out.TrackFailures = append(out.TrackFailures, tracker.Name)
		}
	}
}

func (s *Session) bindCopiedTrack(ctx context.Context, to int, tracker backend.Tracker, record backend.Track) bool {
	results, err := s.SearchTracker(ctx, tracker.ID, record.Title)
	if err != nil || !slices.ContainsFunc(results, func(r backend.TrackSearchResult) bool { return r.RemoteID == record.RemoteID }) {
		return false
	}
	var private *bool
	if tracker.SupportsPrivate {
		private = &record.Private
	}
	bound, err := s.BindTrack(ctx, to, tracker.ID, record.RemoteID, private)
	return err == nil && bound.ID > 0 && bound.MangaID == to && bound.TrackerID == tracker.ID && bound.RemoteID == record.RemoteID
}

// checkNotDownloading：旧作品有章节正在下（或下载器开着时排着队）就不删，免得删完又下回来。
func (s *Session) checkNotDownloading(ctx context.Context, manga int) error {
	r, err := Downloads(ctx, s)
	if err != nil {
		return err
	}
	d := r.DownloadStatus
	if d.Queue == nil || d.State != DownloaderStateStarted && d.State != DownloaderStateStopped {
		return backend.ErrIncomplete
	}
	for _, q := range d.Queue {
		if q.Manga.Id == manga && (q.State == DownloadStateDownloading || d.State == DownloaderStateStarted && q.State == DownloadStateQueued) {
			return backend.ErrStillDownloading
		}
	}
	return nil
}

func (s *Session) deleteOldDownloads(ctx context.Context, manga int, chapters []int, out *backend.MigrateResult) error {
	r, err := s.DeleteDownloads(ctx, chapters)
	if err != nil {
		return err
	}
	gone := map[int]bool{}
	for _, ch := range r {
		if ch.Manga == manga && !ch.Downloaded {
			gone[ch.Chapter] = true
		}
	}
	if slices.ContainsFunc(chapters, func(id int) bool { return !gone[id] }) {
		return backend.ErrIncomplete
	}
	out.Deleted = r
	return nil
}
