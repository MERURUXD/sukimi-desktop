package suwayomi

import (
	"context"
	"slices"
	"sync"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
)

const maxTrackCopyConcurrency = 4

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
		chapters = make([]MigrationChapterFields, len(r.FetchMangaAndChapters.Chapters))
		for i, ch := range r.FetchMangaAndChapters.Chapters {
			chapters[i] = ch.MigrationChapterFields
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
		chapters = make([]MigrationChapterFields, len(r.Chapters.Nodes))
		for i, ch := range r.Chapters.Nodes {
			chapters[i] = ch.MigrationChapterFields
		}
	}
	return migrationBookFrom(id, manga, chapters)
}

func migrationBookFrom(id int, manga MigrationMangaFields, chapters []MigrationChapterFields) (backend.MigrationBook, error) {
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
		out.Chapters = append(out.Chapters, backend.MigrationChapter{ID: ch.Id, Number: backend.DecimalNumber(ch.ChapterNumber),
			Read: ch.User.IsRead, Bookmarked: ch.User.IsBookmarked, Downloaded: ch.User.IsDownloaded})
	}
	return out, nil
}

func migrationPair(ctx context.Context, client graphql.Client, from, to int) (backend.MigrationBook, backend.MigrationBook, error) {
	if err := ctx.Err(); err != nil {
		return backend.MigrationBook{}, backend.MigrationBook{}, err
	}
	r, err := MigrationPair(ctx, client, from, to)
	if err != nil {
		return backend.MigrationBook{}, backend.MigrationBook{}, err
	}
	if r.FromChapters.Nodes == nil || r.ToChapters.Nodes == nil {
		return backend.MigrationBook{}, backend.MigrationBook{}, backend.ErrIncomplete
	}
	fromChapters := make([]MigrationChapterFields, len(r.FromChapters.Nodes))
	for i, ch := range r.FromChapters.Nodes {
		fromChapters[i] = ch.MigrationChapterFields
	}
	old, err := migrationBookFrom(from, r.FromManga.MigrationMangaFields, fromChapters)
	if err != nil {
		return backend.MigrationBook{}, backend.MigrationBook{}, err
	}
	toChapters := make([]MigrationChapterFields, len(r.ToChapters.Nodes))
	for i, ch := range r.ToChapters.Nodes {
		toChapters[i] = ch.MigrationChapterFields
	}
	target, err := migrationBookFrom(to, r.ToManga.MigrationMangaFields, toChapters)
	if err != nil {
		return backend.MigrationBook{}, backend.MigrationBook{}, err
	}
	return old, target, nil
}

func (s *Session) MigratesAll() bool { return false }

// Migrate performs the move as separate steps because Suwayomi has no migration endpoint. Stop on a required step's failure,
// keeping previous writes. Remove the original only after the required steps are confirmed.
func (s *Session) Migrate(ctx context.Context, from, to int, opts backend.MigrateOptions, step func(backend.MigrateStep)) (out backend.MigrateResult, err error) {
	epoch := s.currentEpoch()
	client := s.clientAt(epoch)
	old, target, err := migrationPair(ctx, client, from, to)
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
		if s.currentEpoch() != epoch {
			return &backend.MigrateStepError{Step: at, Err: backend.ErrNoToken}
		}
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
		s.copyTracks(ctx, epoch, from, to, &out)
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
		if err := s.checkNotDownloading(ctx, client, from); err != nil {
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
		r, err := RemoveLibraryMangas(ctx, client, []int{from})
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

func migrationTrackState(ctx context.Context, client graphql.Client, from, to int) ([]backend.Tracker, []backend.Track, []backend.Track, error) {
	r, err := MigrationTrackState(ctx, client, from, to)
	if err != nil {
		return nil, nil, nil, err
	}
	if r.Trackers.Nodes == nil || r.From.Id != from || r.From.TrackRecords.Nodes == nil || r.To.Id != to || r.To.TrackRecords.Nodes == nil {
		return nil, nil, nil, backend.ErrIncomplete
	}
	trackers := make([]backend.Tracker, len(r.Trackers.Nodes))
	for i, n := range r.Trackers.Nodes {
		trackers[i] = trackerOf(n.TrackerFields)
	}
	old := make([]backend.Track, len(r.From.TrackRecords.Nodes))
	for i, n := range r.From.TrackRecords.Nodes {
		old[i] = trackOf(n.TrackRecordFields)
	}
	existing := make([]backend.Track, len(r.To.TrackRecords.Nodes))
	for i, n := range r.To.TrackRecords.Nodes {
		existing[i] = trackOf(n.TrackRecordFields)
	}
	return trackers, old, existing, nil
}

type trackCopySlot struct {
	failed bool
	name   string
}

type trackCopyTask struct {
	slot    int
	tracker backend.Tracker
	record  backend.Track
}

// copyTracks copies bindings without replacing a destination binding on the same tracker.
// Record unavailable or failed bindings in TrackFailures and skip the step if tracking data cannot be read. Suwayomi only accepts entries searched in this session,
// so search by title before binding. Independent trackers run with bounded concurrency while preserving the original traversal order for TrackFailures.
func (s *Session) copyTracks(ctx context.Context, epoch, from, to int, out *backend.MigrateResult) {
	trackClient := strict{s.clientAt(epoch)}
	trackers, old, existing, err := migrationTrackState(ctx, trackClient, from, to)
	if err != nil {
		out.Attempted, out.TracksSkipped = true, true
		return
	}
	taken := map[int]bool{}
	for _, t := range existing {
		taken[t.TrackerID] = true
	}
	slots := make([]trackCopySlot, 0, len(old))
	tasks := make([]trackCopyTask, 0, len(old))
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
			slots = append(slots, trackCopySlot{failed: true, name: name})
			continue
		}
		tracker := trackers[i]
		out.Attempted, out.TracksAttempted = true, true
		slots = append(slots, trackCopySlot{name: tracker.Name})
		tasks = append(tasks, trackCopyTask{slot: len(slots) - 1, tracker: tracker, record: record})
	}
	if len(tasks) > 0 {
		workers := min(len(tasks), maxTrackCopyConcurrency)
		jobs := make(chan trackCopyTask, len(tasks))
		for _, task := range tasks {
			jobs <- task
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for task := range jobs {
					if ctx.Err() != nil {
						continue
					}
					if !bindCopiedTrack(ctx, trackClient, to, task.tracker, task.record) {
						slots[task.slot].failed = true
					}
				}
			}()
		}
		wg.Wait()
	}
	for _, slot := range slots {
		if slot.failed {
			out.TrackFailures = append(out.TrackFailures, slot.name)
		}
	}
}

func bindCopiedTrack(ctx context.Context, client graphql.Client, to int, tracker backend.Tracker, record backend.Track) bool {
	results, err := searchTracker(ctx, client, tracker.ID, record.Title)
	if err != nil || !slices.ContainsFunc(results, func(r backend.TrackSearchResult) bool { return r.RemoteID == record.RemoteID }) {
		return false
	}
	var private *bool
	if tracker.SupportsPrivate {
		private = &record.Private
	}
	bound, err := bindTrack(ctx, client, to, tracker.ID, record.RemoteID, private)
	return err == nil && bound.ID > 0 && bound.MangaID == to && bound.TrackerID == tracker.ID && bound.RemoteID == record.RemoteID
}

// checkNotDownloading refuses deletion while a chapter is downloading, or queued with the downloader running, so the files are not immediately downloaded again.
func (s *Session) checkNotDownloading(ctx context.Context, client graphql.Client, manga int) error {
	r, err := Downloads(ctx, client)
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
