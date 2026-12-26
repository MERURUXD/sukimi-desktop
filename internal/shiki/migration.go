package shiki

import (
	"context"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// MigrationBook includes delisted chapters because they may carry reading records that can still be matched by chapter number.
// Unread and downloaded counts cover only chapters currently listed by the source, as in the library.
func (s *Session) MigrationBook(ctx context.Context, id int, fromSource bool) (backend.MigrationBook, error) {
	c, epoch := s.conn()
	var (
		d    api.MangaDetail
		meta map[int64]map[string]string
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			d, err = callOn(s, c, epoch, func(c *client.Client) (api.MangaDetail, error) {
				if fromSource {
					return c.RefreshManga(reqCtx, int64(id))
				}
				return c.Manga(reqCtx, int64(id))
			})
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			meta, err = s.categoryMetaOn(reqCtx, c, epoch)
			return err
		},
	); err != nil {
		return backend.MigrationBook{}, err
	}
	out := backend.MigrationBook{ID: int(d.Manga.ID), Title: d.Manga.Title, InLibrary: d.InLibrary,
		SourceID: strconv.FormatInt(d.Manga.SourceID, 10), SourceName: d.Source.Name, SourceInstalled: d.Source.Available,
		Categories: memberOf(d.Categories, meta, nil), Chapters: make([]backend.MigrationChapter, len(d.Chapters))}
	for i, ch := range d.Chapters {
		out.Chapters[i] = backend.MigrationChapter{ID: int(ch.ID), Number: backend.DecimalNumber(ch.Number),
			Read: ch.State.Read, Bookmarked: ch.State.Bookmarked, Downloaded: ch.Downloaded}
		if ch.Missing {
			continue
		}
		if !ch.State.Read {
			out.Unread++
		}
		if ch.Downloaded {
			out.Downloaded++
		}
	}
	return out, nil
}

// Server-side mark migration was added during API level 24 without bumping the level,
// so only API level 25 and above guarantee that Migrate transfers entry-level marks.
const migrationMarksAPILevel = 25

var _ backend.MigrationMarks = (*Session)(nil)

func (s *Session) MigratesAll() bool { return true }

func (s *Session) ServerMigratesMarks(ctx context.Context) (bool, error) {
	c, epoch := s.conn()
	level, err := s.apiLevel(ctx, c, epoch)
	return err == nil && level >= migrationMarksAPILevel, err
}

// Migrate delegates copying library membership, categories, tracking, chapter state, and metadata to Shiki, matching by chapter number.
// The server runs the move in one transaction and keeps shared downloads. Only KeepOld is used.
// The result contains read flags and bookmarks newly set on the destination.
func (s *Session) Migrate(ctx context.Context, from, to int, opts backend.MigrateOptions, step func(backend.MigrateStep)) (backend.MigrateResult, error) {
	var out backend.MigrateResult
	before, err := s.MigrationBook(ctx, to, false)
	if err != nil {
		return out, err
	}
	step(backend.MigrateAddTarget)
	out.Attempted, out.RemoveAttempted = true, !opts.KeepOld
	if _, err := call(ctx, s, func(c *client.Client) (api.MigrateResult, error) {
		return c.Migrate(ctx, int64(from), api.MigrateRequest{TargetID: int64(to), RemoveOld: !opts.KeepOld})
	}); err != nil {
		return out, err
	}
	out.Removed, out.TracksAttempted = out.RemoveAttempted, true
	// The move already finished. Let the UI reread if the result could not be loaded.
	after, err := s.MigrationBook(ctx, to, false)
	if err != nil {
		return out, nil
	}
	was := map[int]backend.MigrationChapter{}
	for _, ch := range before.Chapters {
		was[ch.ID] = ch
	}
	for _, ch := range after.Chapters {
		if ch.Read && !was[ch.ID].Read {
			out.Read = append(out.Read, ch.ID)
		}
		if ch.Bookmarked && !was[ch.ID].Bookmarked {
			out.Bookmarked = append(out.Bookmarked, ch.ID)
		}
	}
	out.PlannedRead, out.PlannedBookmarks, out.Unread = out.Read, out.Bookmarked, after.Unread
	if !before.InLibrary && after.InLibrary {
		if added, err := s.MangaSummaries(ctx, []int{to}); err == nil && len(added) == 1 {
			out.Added = &added[0]
		}
	}
	return out, nil
}
