package main

import (
	"context"
	"errors"
	"slices"
	"sort"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type migrationMarks struct {
	values          map[string]string
	later, favorite bool
}

func readMigrationMarks(ctx context.Context, s *api.Session, pair migrationPair) (int, migrationMarks, error) {
	u, err := api.CurrentUser(ctx, trackingClient{s})
	if err != nil {
		return 0, migrationMarks{}, err
	}
	id := u.User.Id
	if id < 0 {
		return 0, migrationMarks{}, catalogError(locales.Messages.MigrationErrorCurrentAccountUnconfirmed)
	}
	keys := migration.MetadataKeys(id, pair.from, pair.to)
	r, err := api.MigrationMarks(ctx, s, wireMarkKeys(id, keys))
	if err != nil {
		return 0, migrationMarks{}, err
	}
	if r.Metas.Nodes == nil {
		return 0, migrationMarks{}, catalogError(locales.Messages.MigrationErrorMissingMarks)
	}
	got := migrationMarks{values: map[string]string{}}
	for _, n := range r.Metas.Nodes {
		if key, ok := api.MarkKeyOf(id, n.Key); ok && slices.Contains(keys, key) {
			got.values[key] = n.Value
		}
	}
	_, got.later = got.values[marks.Key(marks.Later, pair.from)]
	_, got.favorite = got.values[marks.Key(marks.Favorite, pair.from)]
	return id, got, nil
}

type migrationTracks struct {
	copy, existing []api.TrackRecordFields
	trackers       []api.TrackerFields
}

func readMigrationTracks(ctx context.Context, s *api.Session, pair migrationPair) (migrationTracks, error) {
	var out migrationTracks
	client := trackingClient{s}
	t, err := api.Trackers(ctx, client)
	if err != nil {
		return out, err
	}
	if t.Trackers.Nodes == nil {
		return out, catalogError(locales.Messages.MigrationErrorMissingTrackers)
	}
	for _, row := range t.Trackers.Nodes {
		out.trackers = append(out.trackers, row.TrackerFields)
	}
	old, err := api.MangaTracks(ctx, client, pair.from)
	if err != nil {
		return out, err
	}
	if old.Manga.Id != pair.from || old.Manga.TrackRecords.Nodes == nil {
		return out, catalogError(locales.Messages.MigrationErrorMissingOriginalTracks)
	}
	if len(old.Manga.TrackRecords.Nodes) == 0 {
		return out, nil
	}
	target, err := api.MangaTracks(ctx, client, pair.to)
	if err != nil {
		return out, err
	}
	if target.Manga.Id != pair.to || target.Manga.TrackRecords.Nodes == nil {
		return out, catalogError(locales.Messages.MigrationErrorMissingTargetTracks)
	}
	taken := map[int]bool{}
	for _, row := range target.Manga.TrackRecords.Nodes {
		out.existing = append(out.existing, row.TrackRecordFields)
		taken[row.TrackerId] = true
	}
	for _, row := range old.Manga.TrackRecords.Nodes {
		if _, err := usableTracker(out.trackers, row.TrackerId); err == nil && !taken[row.TrackerId] {
			out.copy = append(out.copy, row.TrackRecordFields)
			taken[row.TrackerId] = true
		}
	}
	return out, nil
}

type migrationResult struct {
	plannedBookmarks []int
	from, to         *migrationBook
	library          *backend.Library
	added            *manga
	deleted          []backend.Downloaded
	plannedRead      []int
	markedRead       []int
	unread           int
	bookmarked       []int
	cleanupKeys      []string
	attempted        bool
	removeAttempted  bool
	removed          bool
	tracksAttempted  bool
	warnings         []migrationText
	err, refreshErr  error
}

func (r migrationResult) readIDs() []int {
	return r.confirmedChapters(r.plannedRead, r.markedRead, func(c api.MigrationChapterFields) bool { return c.User.IsRead })
}

func (r migrationResult) bookmarkIDs() []int {
	return r.confirmedChapters(r.plannedBookmarks, r.bookmarked, func(c api.MigrationChapterFields) bool { return c.User.IsBookmarked })
}

func (r migrationResult) confirmedChapters(ids, fallback []int, hasFlag func(api.MigrationChapterFields) bool) []int {
	if r.to == nil {
		return fallback
	}
	planned := make(map[int]bool, len(ids))
	for _, id := range ids {
		planned[id] = true
	}
	var confirmed []int
	for _, ch := range r.to.chapters {
		if planned[ch.Id] && hasFlag(ch) {
			confirmed = append(confirmed, ch.Id)
		}
	}
	return confirmed
}

func (r *migrationResult) refresh(ctx context.Context, s *api.Session, pair migrationPair) {
	library, err := api.Library(ctx, s)
	if err == nil && (library.Categories.Nodes == nil || library.Mangas.Nodes == nil) {
		err = catalogError(locales.Messages.MigrationErrorIncompleteLibrary)
	}
	if err == nil {
		lib := s.LibraryOf(ctx, library)
		r.library = &lib
	} else {
		r.refreshErr = err
	}
	for _, dst := range []struct {
		id   int
		book **migrationBook
	}{{pair.from, &r.from}, {pair.to, &r.to}} {
		book, err := readMigrationBook(ctx, s, dst.id, false)
		if err != nil {
			r.refreshErr = errors.Join(r.refreshErr, err)
		} else {
			*dst.book = &book
		}
	}
	if r.removeAttempted && !r.removed {
		switch {
		case r.from != nil && r.to != nil:
			r.removed = !r.from.User.InLibrary && r.to.User.InLibrary
		case r.library != nil:
			has := func(id int) bool {
				for _, b := range r.library.Manga {
					if b.ID == id {
						return true
					}
				}
				return false
			}
			r.removed = !has(pair.from) && has(pair.to)
		}
	}
}

func (r migrationResult) removalNeedsRead() bool {
	return r.removeAttempted && !r.removed && r.library == nil &&
		(r.from == nil || !r.from.User.InLibrary && r.to == nil)
}

func executeMigration(ctx context.Context, s *api.Session, pair migrationPair, opts migrationOptions, progress func(migrationText)) (out migrationResult) {
	defer func() {
		if out.attempted && ctx.Err() == nil {
			progress(locales.Messages.MigrationReloadResult)
			out.refresh(ctx, s, pair)
		}
	}()
	from, err := readMigrationBook(ctx, s, pair.from, false)
	if err != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationReadOriginalFailed(errorDetail(m, err)) }, err}
		return
	}
	to, err := readMigrationBook(ctx, s, pair.to, false)
	if err != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationReadTargetFailed(errorDetail(m, err)) }, err}
		return
	}
	if out.err = validateMigrationPair(from, to, false); out.err != nil {
		return
	}
	p := makeMigrationPreview(from, to)
	user, marks, err := readMigrationMarks(ctx, s, pair)
	if err != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationReadMarksFailed(errorDetail(m, err)) }, err}
		return
	}
	meta := migration.PlanMetadata(user, pair.from, pair.to, marks.values, migration.MetadataOptions{Later: opts.later, Favorite: opts.favorite, KeepOld: opts.keepOld})
	out.cleanupKeys = slices.Clone(meta.Remove)
	for _, warning := range meta.Warnings {
		switch warning {
		case migration.OriginalTagsInvalid:
			out.warnings = append(out.warnings, locales.Messages.MigrationOriginalTagsInvalid)
		case migration.TargetTagsInvalid:
			out.warnings = append(out.warnings, locales.Messages.MigrationTargetTagsInvalid)
		}
	}
	run := func(name migrationText, action func() error) bool {
		if err := ctx.Err(); err != nil {
			out.err = err
			return false
		}
		progress(name)
		out.attempted = true
		if err := action(); err != nil {
			out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationStepFailed(name(m), errorDetail(m, err)) }, err}
			return false
		}
		return true
	}
	if len(meta.BeforeLibrary) > 0 && !run(locales.Messages.MigrationCopyAgeRating, func() error { return setMigrationMarks(ctx, s, user, meta.BeforeLibrary) }) {
		return
	}
	if !to.User.InLibrary && !run(locales.Messages.MigrationAddTarget, func() error {
		r, err := api.AddLibraryManga(ctx, s, pair.to)
		if err != nil {
			return err
		}
		if r.UpdateManga == nil || r.UpdateManga.Manga.Id != pair.to || !r.UpdateManga.Manga.User.InLibrary {
			return catalogError(locales.Messages.MigrationErrorAddUnconfirmed)
		}
		out.added = libraryManga(s.MangaOf(ctx, r.UpdateManga.Manga.LibraryMangaFields))
		return nil
	}) {
		return
	}
	categories := slices.Clone(p.shelves)
	if opts.categories {
		categories = append(categories, p.categories...)
	}
	if len(categories) > 0 && !run(locales.Messages.MigrationCopyCategories, func() error {
		r, err := api.SetLibraryCategories(ctx, s, []int{pair.to}, categories, nil)
		if err != nil {
			return err
		}
		if r.UpdateMangasCategories != nil {
			for _, b := range r.UpdateMangasCategories.Mangas {
				if b.Id != pair.to {
					continue
				}
				seen := map[int]bool{}
				for _, c := range b.Categories.Nodes {
					seen[c.Id] = true
				}
				if !slices.ContainsFunc(categories, func(id int) bool { return !seen[id] }) {
					return nil
				}
			}
		}
		return catalogError(locales.Messages.MigrationErrorCategoriesUnconfirmed)
	}) {
		return
	}
	if len(meta.Set) > 0 && !run(locales.Messages.MigrationCopyMarks, func() error { return setMigrationMarks(ctx, s, user, meta.Set) }) {
		return
	}
	if opts.tracks {
		progress(locales.Messages.MigrationCopyTracking)
		tracks, err := readMigrationTracks(ctx, s, pair)
		if err != nil {
			// 读不到追踪关联就跳过，旧书上的关联原样保留
			out.warnings = append(out.warnings, locales.Messages.MigrationTrackingSkipped)
			out.attempted = true
		}
		for _, record := range tracks.copy {
			if ctx.Err() != nil {
				out.err = ctx.Err()
				return
			}
			// 追踪网站退出登录或已卸载：不能带着 trackerID 0 去发绑定
			t, notice := usableTracker(tracks.trackers, record.TrackerId)
			if notice != nil {
				name := t.Name
				if name == "" {
					name = errorDetail(locales.In(""), notice)
				}
				out.warnings = append(out.warnings, func(msg locales.Messages) string {
					return msg.MigrationTrackCopyFailed(name)
				})
				continue
			}
			cmd := trackCommand{kind: trackBind, trackerID: t.Id, remoteID: record.RemoteId, keywords: []string{record.Title}}
			// 目标作品上已有同一条目的关联，再绑会被当成失败
			if slices.ContainsFunc(tracks.existing, func(e api.TrackRecordFields) bool {
				return e.TrackerId == t.Id && e.RemoteId == record.RemoteId
			}) {
				continue
			}
			if t.SupportsPrivateTracking {
				cmd.private = &record.Private
			}
			out.attempted, out.tracksAttempted = true, true
			r := runTrackCommand(ctx, s, pair.to, cmd, tracks.existing, true, tracks.trackers, true)
			if r.err != nil {
				out.warnings = append(out.warnings, func(msg locales.Messages) string { return msg.MigrationTrackCopyFailed(t.Name) })
			}
			if r.loaded {
				tracks.existing = r.records
			}
		}
	}
	if opts.read && len(p.chapters.Read) > 0 && !run(locales.Messages.MigrationCopyReadStatus, func() error {
		out.plannedRead = p.chapters.Read
		r, err := api.MarkChapters(ctx, s, p.chapters.Read, true, nil)
		if err != nil {
			return err
		}
		if err := confirmedTrackChapters(r, pair.to, p.chapters.Read); err != nil {
			return err
		}
		out.markedRead = p.chapters.Read
		out.unread = r.UpdateChapters.Chapters[0].Manga.User.UnreadCount
		return nil
	}) {
		return
	}
	if opts.bookmarks && len(p.chapters.Bookmarked) > 0 && !run(locales.Messages.MigrationCopyBookmarks, func() error {
		out.plannedBookmarks = p.chapters.Bookmarked
		r, err := api.SetBookmarks(ctx, s, p.chapters.Bookmarked, true)
		if err != nil {
			return err
		}
		seen := map[int]bool{}
		if r.UpdateChapters != nil {
			for _, ch := range r.UpdateChapters.Chapters {
				if ch.User.IsBookmarked {
					seen[ch.Id] = true
				}
			}
		}
		if slices.ContainsFunc(p.chapters.Bookmarked, func(id int) bool { return !seen[id] }) {
			return catalogError(locales.Messages.MigrationErrorBookmarksUnconfirmed)
		}
		out.bookmarked = p.chapters.Bookmarked
		return nil
	}) {
		return
	}
	if opts.keepOld {
		return
	}
	if opts.deleteDownloads {
		if err := checkMigrationDownloads(ctx, s, pair.from); err != nil {
			out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationDeleteFailed(errorDetail(m, err)) }, err}
			return
		}
	}
	if opts.deleteDownloads && len(p.downloaded) > 0 && !run(locales.Messages.MigrationDeleteDownloads, func() error {
		r, err := s.DeleteDownloads(ctx, p.downloaded)
		if errors.Is(err, backend.ErrIncomplete) {
			return catalogError(locales.Messages.MigrationErrorDeleteDownloadsUnconfirmed)
		}
		if err != nil {
			return err
		}
		seen := map[int]bool{}
		for _, ch := range r {
			if ch.Manga == pair.from && !ch.Downloaded {
				seen[ch.Chapter] = true
			}
		}
		if slices.ContainsFunc(p.downloaded, func(id int) bool { return !seen[id] }) {
			return catalogError(locales.Messages.MigrationErrorDeleteDownloadsUnconfirmed)
		}
		out.deleted = r
		return nil
	}) {
		return
	}
	if !run(locales.Messages.MigrationRemoveOriginal, func() error {
		out.removeAttempted = true
		r, err := api.RemoveLibraryMangas(ctx, s, []int{pair.from})
		if err != nil {
			return err
		}
		if r.UpdateMangas != nil {
			for _, b := range r.UpdateMangas.Mangas {
				if b.Id == pair.from && !b.User.InLibrary {
					out.removed = true
					return nil
				}
			}
		}
		return catalogError(locales.Messages.MigrationErrorRemovalUnconfirmed)
	}) {
		return
	}
	if len(meta.Remove) > 0 && !run(locales.Messages.MigrationCleanupMarkers, func() error {
		return removeMigrationMarks(ctx, s, user, meta.Remove)
	}) {
		return
	}
	return
}

func executeMigrationCleanup(ctx context.Context, s *api.Session, pair migrationPair, keys []string, progress func(migrationText)) (out migrationResult) {
	defer func() {
		if out.attempted && ctx.Err() == nil {
			progress(locales.Messages.MigrationReloadResult)
			out.refresh(ctx, s, pair)
		}
	}()
	from, err := readMigrationBook(ctx, s, pair.from, false)
	if err != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationReadOriginalFailed(errorDetail(m, err)) }, err}
		return
	}
	to, err := readMigrationBook(ctx, s, pair.to, false)
	if err != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationReadTargetFailed(errorDetail(m, err)) }, err}
		return
	}
	if out.err = validateMigrationPair(from, to, true); out.err != nil {
		return
	}
	if from.User.InLibrary {
		out.err = catalogError(locales.Messages.MigrationErrorOriginalStillInLibrary)
		return
	}
	out.removed = true
	user, marks, err := readMigrationMarks(ctx, s, pair)
	if err != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationReadMarksFailed(errorDetail(m, err)) }, err}
		return
	}
	remaining := make([]string, 0, len(keys))
	for _, key := range keys {
		if _, ok := marks.values[key]; ok {
			remaining = append(remaining, key)
		}
	}
	out.cleanupKeys = remaining
	if len(remaining) == 0 {
		out.attempted = true
		return
	}
	progress(locales.Messages.MigrationCleanupMarkers)
	out.attempted = true
	if err := removeMigrationMarks(ctx, s, user, remaining); err != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationCleanupFailed(errorDetail(m, err)) }, err}
	}
	return
}

// 迁移还直接发 Suwayomi 的请求：标记键（见 internal/marks）在线上要拼账号号。
func wireMarkKeys(user int, keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = api.WireMarkKey(user, k)
	}
	return out
}

func removeMigrationMarks(ctx context.Context, s *api.Session, user int, domain []string) error {
	keys := wireMarkKeys(user, domain)
	r, err := api.RemoveMigrationMarks(ctx, s, keys)
	if err != nil {
		return err
	}
	if r.DeleteGlobalMetas != nil {
		deleted := map[string]bool{}
		for _, m := range r.DeleteGlobalMetas.Metas {
			deleted[m.Key] = true
		}
		if !slices.ContainsFunc(keys, func(key string) bool { return !deleted[key] }) {
			return nil
		}
	}
	return catalogError(locales.Messages.MigrationErrorCleanupUnconfirmed)
}

func checkMigrationDownloads(ctx context.Context, s *api.Session, old int) error {
	r, err := api.Downloads(ctx, s)
	if err != nil {
		return err
	}
	d := r.DownloadStatus
	if d.Queue == nil || d.State != api.DownloaderStateStarted && d.State != api.DownloaderStateStopped {
		return catalogError(locales.Messages.MigrationErrorIncompleteQueue)
	}
	for _, q := range d.Queue {
		if q.Manga.Id == old && (q.State == api.DownloadStateDownloading || d.State == api.DownloaderStateStarted && q.State == api.DownloadStateQueued) {
			return catalogError(locales.Messages.MigrationErrorOriginalDownloading)
		}
	}
	return nil
}

func setMigrationMarks(ctx context.Context, s *api.Session, user int, values map[string]string) error {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	metas := make([]api.MetaInput, 0, len(values))
	for _, key := range keys {
		metas = append(metas, api.MetaInput{Key: api.WireMarkKey(user, key), Value: values[key]})
	}
	r, err := api.CopyMigrationMarks(ctx, s, metas)
	if err != nil {
		return err
	}
	if r.SetGlobalMetas == nil {
		return catalogError(locales.Messages.MigrationErrorMarksSaveUnconfirmed)
	}
	seen := map[string]bool{}
	for _, m := range r.SetGlobalMetas.Metas {
		key, mine := api.MarkKeyOf(user, m.Key)
		if v, ok := values[key]; mine && ok && v == m.Value {
			seen[key] = true
		}
	}
	if len(seen) != len(values) {
		return catalogError(locales.Messages.MigrationErrorAllMarksUnconfirmed)
	}
	return nil
}
