package app

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type migrationMarks struct {
	values          map[string]string
	later, favorite bool
	serverMarks     bool
}

func serverMigratesMarks(ctx context.Context, s backend.Conn) (bool, error) {
	m, ok := s.(backend.MigrationMarks)
	if !ok {
		return false, nil
	}
	return m.ServerMigratesMarks(ctx)
}

func readMigrationPair(ctx context.Context, s backend.Conn, pair migrationPair, refreshTo bool) (from, to backend.MigrationBook, fromErr, toErr error) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		to, toErr = readMigrationBook(ctx, s, pair.to, refreshTo)
	}()
	from, fromErr = readMigrationBook(ctx, s, pair.from, false)
	wg.Wait()
	return from, to, fromErr, toErr
}

func checkMigrationWorkLinks(ctx context.Context, s backend.Conn, pair migrationPair) error {
	works, ok := s.(backend.Works)
	if !ok {
		return nil
	}
	var (
		fromWork, toWork backend.Work
		fromErr, toErr   error
		wg               sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		toWork, toErr = works.WorkForManga(ctx, pair.to)
	}()
	fromWork, fromErr = works.WorkForManga(ctx, pair.from)
	wg.Wait()
	for _, res := range []struct {
		work   backend.Work
		err    error
		linked catalogError
	}{
		{fromWork, fromErr, locales.Messages.MigrationErrorOriginalLinked},
		{toWork, toErr, locales.Messages.MigrationErrorTargetLinked},
	} {
		if errors.Is(res.err, backend.ErrNotSupported) {
			return nil
		}
		if res.err != nil && !errors.Is(res.err, backend.ErrNotFound) {
			return migrationMarksReadError(res.err)
		}
		if res.work.ID != 0 {
			return catalogErrorWithCause{res.linked, backend.ErrRejected}
		}
	}
	return nil
}

func readMigrationMarks(ctx context.Context, s backend.Conn, pair migrationPair) (migrationMarks, error) {
	if err := checkMigrationWorkLinks(ctx, s, pair); err != nil {
		return migrationMarks{}, err
	}
	serverMarks, err := serverMigratesMarks(ctx, s)
	if err != nil {
		return migrationMarks{}, migrationMarksReadError(err)
	}
	if serverMarks {
		return migrationMarks{serverMarks: true}, nil
	}
	values, err := s.GlobalMetaKeys(ctx, migration.MetadataKeys(pair.from, pair.to))
	if err != nil {
		return migrationMarks{}, migrationMarksReadError(markError(err, locales.Messages.MigrationErrorMissingMarks))
	}
	got := migrationMarks{values: values}
	_, got.later = values[marks.Key(marks.Later, pair.from)]
	_, got.favorite = values[marks.Key(marks.Favorite, pair.from)]
	return got, nil
}

func migrationMarksReadError(err error) error {
	return catalogErrorWithCause{func(m locales.Messages) string {
		return m.MigrationReadMarksFailed(errorDetail(m, err))
	}, err}
}

// markError gives unconfirmed mark reads or writes the message for the current migration step.
func markError(err error, unconfirmed catalogError) error {
	switch {
	case errors.Is(err, backend.ErrAccountUnknown):
		return catalogError(locales.Messages.MigrationErrorCurrentAccountUnconfirmed)
	case errors.Is(err, backend.ErrIncomplete), errors.Is(err, backend.ErrMetaUnconfirmed):
		return unconfirmed
	}
	return err
}

func setMigrationMarks(ctx context.Context, s backend.Conn, values map[string]string) error {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	entries := make([]backend.MetaEntry, len(keys))
	for i, key := range keys {
		entries[i] = backend.MetaEntry{Key: key, Value: values[key]}
	}
	return markError(s.SetGlobalMeta(ctx, entries), locales.Messages.MigrationErrorAllMarksUnconfirmed)
}

func removeMigrationMarks(ctx context.Context, s backend.Conn, keys []string) error {
	return markError(s.DeleteGlobalMeta(ctx, keys), locales.Messages.MigrationErrorCleanupUnconfirmed)
}

// countMigrationTracks counts bindings that can be copied: the tracker is usable and not already bound at the destination.
func countMigrationTracks(ctx context.Context, s backend.Conn, pair migrationPair) (int, error) {
	trackers, err := s.Trackers(ctx)
	if err != nil {
		return 0, err
	}
	old, err := s.Tracks(ctx, pair.from)
	if err != nil || len(old) == 0 {
		return 0, err
	}
	existing, err := s.Tracks(ctx, pair.to)
	if err != nil {
		return 0, err
	}
	taken := map[int]bool{}
	for _, row := range existing {
		taken[row.TrackerID] = true
	}
	n := 0
	for _, row := range old {
		if _, err := usableTracker(s, trackers, row.TrackerID); err == nil && !taken[row.TrackerID] {
			n++
			taken[row.TrackerID] = true
		}
	}
	return n, nil
}

type migrationResult struct {
	plannedBookmarks []int
	from, to         *backend.MigrationBook
	library          *backend.Library
	added            *manga
	deleted          []backend.Downloaded
	plannedRead      []int
	markedRead       []int
	unread           int
	bookmarked       []int
	cleanupKeys      []string
	marks            map[string]string // Marks written to the target.
	attempted        bool
	removeAttempted  bool
	removed          bool
	tracksAttempted  bool
	warnings         []migrationText
	err, refreshErr  error
}

func (r migrationResult) readIDs() []int {
	return r.confirmedChapters(r.plannedRead, r.markedRead, func(c backend.MigrationChapter) bool { return c.Read })
}

func (r migrationResult) bookmarkIDs() []int {
	return r.confirmedChapters(r.plannedBookmarks, r.bookmarked, func(c backend.MigrationChapter) bool { return c.Bookmarked })
}

func (r migrationResult) confirmedChapters(ids, fallback []int, hasFlag func(backend.MigrationChapter) bool) []int {
	if r.to == nil {
		return fallback
	}
	planned := make(map[int]bool, len(ids))
	for _, id := range ids {
		planned[id] = true
	}
	var confirmed []int
	for _, ch := range r.to.Chapters {
		if planned[ch.ID] && hasFlag(ch) {
			confirmed = append(confirmed, ch.ID)
		}
	}
	return confirmed
}

func (r *migrationResult) refresh(ctx context.Context, s backend.Conn, pair migrationPair) {
	r.refreshWithLibrary(ctx, s, pair, true)
}

func (r *migrationResult) refreshWithLibrary(ctx context.Context, s backend.Conn, pair migrationPair, refreshLibrary bool) {
	var (
		lib     backend.Library
		libErr  error
		hasLib  bool
		from    backend.MigrationBook
		to      backend.MigrationBook
		fromErr error
		toErr   error
	)
	if refreshLibrary {
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			from, to, fromErr, toErr = readMigrationPair(ctx, s, pair, false)
		}()
		lib, libErr = s.Library(ctx)
		hasLib = true
		wg.Wait()
	} else {
		from, to, fromErr, toErr = readMigrationPair(ctx, s, pair, false)
	}
	if fromErr == nil {
		r.from = &from
	}
	if toErr == nil {
		r.to = &to
	}
	// When skipping per-title full library refresh in batch mode, fall back immediately
	// to a full Library reread if either book reread failed, the move errored, or the
	// target entered the library without a confirmed Added payload for incremental apply.
	if !hasLib && (fromErr != nil || toErr != nil || r.err != nil || (r.to != nil && r.to.InLibrary && r.added == nil)) {
		lib, libErr = s.Library(ctx)
		hasLib = true
	}
	if hasLib {
		if libErr == nil {
			r.library = &lib
		} else {
			r.refreshErr = incomplete(libErr, locales.Messages.MigrationErrorIncompleteLibrary)
		}
	}
	if fromErr != nil {
		r.refreshErr = errors.Join(r.refreshErr, fromErr)
	}
	if toErr != nil {
		r.refreshErr = errors.Join(r.refreshErr, toErr)
	}
	if r.removeAttempted && !r.removed {
		switch {
		case r.from != nil && r.to != nil:
			r.removed = !r.from.InLibrary && r.to.InLibrary
		case r.library != nil:
			has := func(id int) bool {
				return slices.ContainsFunc(r.library.Manga, func(b backend.Manga) bool { return b.ID == id })
			}
			r.removed = !has(pair.from) && has(pair.to)
		}
	}
}

// targetInLibrary checks destination membership after a move. Prefer the reread; if unavailable, use a confirmed add
// or a move that completed without an error.
func (r migrationResult) targetInLibrary(to int) bool {
	switch {
	case r.to != nil:
		return r.to.InLibrary
	case r.library != nil:
		return slices.ContainsFunc(r.library.Manga, func(b backend.Manga) bool { return b.ID == to })
	}
	return r.added != nil || r.err == nil
}

func (r migrationResult) removalNeedsRead() bool {
	return r.removeAttempted && !r.removed && r.library == nil &&
		(r.from == nil || !r.from.InLibrary && r.to == nil)
}

var migrationSteps = [...]migrationText{
	backend.MigrateAddTarget:       locales.Messages.MigrationAddTarget,
	backend.MigrateCategories:      locales.Messages.MigrationCopyCategories,
	backend.MigrateTracks:          locales.Messages.MigrationCopyTracking,
	backend.MigrateRead:            locales.Messages.MigrationCopyReadStatus,
	backend.MigrateBookmarks:       locales.Messages.MigrationCopyBookmarks,
	backend.MigrateDeleteDownloads: locales.Messages.MigrationDeleteDownloads,
	backend.MigrateRemoveOld:       locales.Messages.MigrationRemoveOriginal,
}

// migrationUnconfirmed holds step-specific messages for writes the server did not confirm.
var migrationUnconfirmed = [...]catalogError{
	backend.MigrateAddTarget:       locales.Messages.MigrationErrorAddUnconfirmed,
	backend.MigrateCategories:      locales.Messages.MigrationErrorCategoriesUnconfirmed,
	backend.MigrateTracks:          nil,
	backend.MigrateRead:            nil,
	backend.MigrateBookmarks:       locales.Messages.MigrationErrorBookmarksUnconfirmed,
	backend.MigrateDeleteDownloads: locales.Messages.MigrationErrorDeleteDownloadsUnconfirmed,
	backend.MigrateRemoveOld:       locales.Messages.MigrationErrorRemovalUnconfirmed,
}

func migrateError(err error) error {
	var failed *backend.MigrateStepError
	if !errors.As(err, &failed) || int(failed.Step) >= len(migrationSteps) {
		return err
	}
	cause := failed.Err
	unconfirmed := migrationUnconfirmed[failed.Step]
	switch {
	case errors.Is(cause, backend.ErrStillDownloading):
		cause = catalogError(locales.Messages.MigrationErrorOriginalDownloading)
	case unconfirmed != nil && (errors.Is(cause, backend.ErrIncomplete) || errors.Is(cause, backend.ErrBookmarkUnconfirmed)):
		cause = unconfirmed
	}
	name := migrationSteps[failed.Step]
	return catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationStepFailed(name(m), errorDetail(m, cause)) }, failed.Err}
}

func executeMigration(ctx context.Context, s backend.Conn, pair migrationPair, opts migrationOptions, progress func(migrationText)) (out migrationResult) {
	from, to, fromErr, toErr := readMigrationPair(ctx, s, pair, false)
	if fromErr != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationReadOriginalFailed(errorDetail(m, fromErr)) }, fromErr}
		return
	}
	if toErr != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationReadTargetFailed(errorDetail(m, toErr)) }, toErr}
		return
	}
	if out.err = validateMigrationPair(from, to, false); out.err != nil {
		return
	}
	return executeMigrationBooks(ctx, s, pair, from, to, opts, progress, true)
}

func executeMigrationBooks(ctx context.Context, s backend.Conn, pair migrationPair, from, to backend.MigrationBook, opts migrationOptions, progress func(migrationText), refreshLibrary bool) (out migrationResult) {
	defer func() {
		if out.attempted && ctx.Err() == nil {
			progress(locales.Messages.MigrationReloadResult)
			out.refreshWithLibrary(ctx, s, pair, refreshLibrary)
		}
	}()
	p := makeMigrationPreview(from, to)
	got, err := readMigrationMarks(ctx, s, pair)
	if err != nil {
		out.err = err
		return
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
	// Servers that support mark migration transfer and roll back entry marks atomically inside Migrate.
	var meta migration.MetadataPlan
	if !got.serverMarks {
		meta = migration.PlanMetadata(pair.from, pair.to, got.values, migration.MetadataOptions{Later: opts.later, Favorite: opts.favorite, KeepOld: opts.keepOld})
		out.cleanupKeys = slices.Clone(meta.Remove)
		for _, warning := range meta.Warnings {
			switch warning {
			case migration.OriginalTagsInvalid:
				out.warnings = append(out.warnings, locales.Messages.MigrationOriginalTagsInvalid)
			case migration.TargetTagsInvalid:
				out.warnings = append(out.warnings, locales.Messages.MigrationTargetTagsInvalid)
			}
		}
		// Write destination marks before the backend move. Otherwise a failed mark write after source removal would leave them only on the removed entry.
		// Delete old marks only after removal of the old library entry is confirmed.
		if len(meta.BeforeLibrary) > 0 && !run(locales.Messages.MigrationCopyAgeRating, func() error { return setMigrationMarks(ctx, s, meta.BeforeLibrary) }) {
			return
		}
		if len(meta.Set) > 0 && !run(locales.Messages.MigrationCopyMarks, func() error { return setMigrationMarks(ctx, s, meta.Set) }) {
			return
		}
		out.marks = meta.Set
	}
	categories := slices.Clone(p.shelves)
	if opts.categories {
		categories = append(categories, p.categories...)
	}
	r, err := s.Migrate(ctx, pair.from, pair.to, backend.MigrateOptions{
		Read: opts.read, Bookmarks: opts.bookmarks, Tracks: opts.tracks, Categories: categories,
		KeepOld: opts.keepOld, DeleteDownloads: opts.deleteDownloads,
	}, func(step backend.MigrateStep) {
		if int(step) < len(migrationSteps) {
			progress(migrationSteps[step])
		}
	})
	out.attempted = out.attempted || r.Attempted
	if r.Added != nil {
		out.added = libraryManga(*r.Added)
	}
	out.plannedRead, out.markedRead, out.unread = r.PlannedRead, r.Read, r.Unread
	out.plannedBookmarks, out.bookmarked = r.PlannedBookmarks, r.Bookmarked
	out.deleted = r.Deleted
	out.removeAttempted, out.removed, out.tracksAttempted = r.RemoveAttempted, r.Removed, r.TracksAttempted
	if r.TracksSkipped {
		// Leave the original tracker bindings intact when they could not be read.
		out.warnings = append(out.warnings, locales.Messages.MigrationTrackingSkipped)
	}
	for _, name := range r.TrackFailures {
		out.warnings = append(out.warnings, func(m locales.Messages) string {
			if name == "" {
				name = m.TrackingErrorTrackerUnavailable()
			}
			return m.MigrationTrackCopyFailed(name)
		})
	}
	if err != nil {
		out.err = migrateError(err)
		return
	}
	if !got.serverMarks && out.removed && len(meta.Remove) > 0 {
		run(locales.Messages.MigrationCleanupMarkers, func() error { return removeMigrationMarks(ctx, s, meta.Remove) })
	}
	return
}

func executeMigrationCleanup(ctx context.Context, s backend.Conn, pair migrationPair, keys []string, progress func(migrationText)) (out migrationResult) {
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
	if from.InLibrary {
		out.err = catalogError(locales.Messages.MigrationErrorOriginalStillInLibrary)
		return
	}
	out.removed = true
	if err := checkMigrationWorkLinks(ctx, s, pair); err != nil {
		out.err = err
		return
	}
	var values map[string]string
	if len(keys) > 0 {
		values, err = s.GlobalMetaKeys(ctx, keys)
		if err != nil {
			out.err = migrationMarksReadError(markError(err, locales.Messages.MigrationErrorMissingMarks))
			return
		}
	}
	remaining := make([]string, 0, len(keys))
	for _, key := range keys {
		if _, ok := values[key]; ok {
			remaining = append(remaining, key)
		}
	}
	out.cleanupKeys = remaining
	out.attempted = true
	if len(remaining) == 0 {
		return
	}
	progress(locales.Messages.MigrationCleanupMarkers)
	if err := removeMigrationMarks(ctx, s, remaining); err != nil {
		out.err = catalogErrorWithCause{func(m locales.Messages) string { return m.MigrationCleanupFailed(errorDetail(m, err)) }, err}
	}
	return
}
