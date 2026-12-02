package shiki

import (
	"context"
	"strconv"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// MigrationBook 列出全部章节，源上消失的也列：它们带着阅读记录，迁移照样按话号带过去。
// 未读、已下载数同书库一样只数源上还列着的。
func (s *Session) MigrationBook(ctx context.Context, id int, fromSource bool) (backend.MigrationBook, error) {
	d, err := call(ctx, s, func(c *client.Client) (api.MangaDetail, error) {
		if fromSource {
			return c.RefreshManga(ctx, int64(id))
		}
		return c.Manga(ctx, int64(id))
	})
	if err != nil {
		return backend.MigrationBook{}, err
	}
	meta, err := s.categoryMeta(ctx)
	if err != nil {
		return backend.MigrationBook{}, err
	}
	out := backend.MigrationBook{ID: int(d.Manga.ID), Title: d.Manga.Title, InLibrary: d.InLibrary,
		SourceID: strconv.FormatInt(d.Manga.SourceID, 10), SourceName: d.Source.Name, SourceInstalled: d.Source.Available,
		Categories: memberOf(d.Categories, meta), Chapters: make([]backend.MigrationChapter, len(d.Chapters))}
	for i, ch := range d.Chapters {
		out.Chapters[i] = backend.MigrationChapter{ID: int(ch.ID), Number: ch.Number,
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

func (s *Session) MigratesAll() bool { return true }

// Migrate 交给 Shiki 的迁移接口一次做完：入库、分类、追踪、各话状态与元数据都带，按话号对上章节，
// 在一个事务里；不删下载（下载是公共的）。选项里只看 KeepOld。
// 结果里的已读、书签是迁移前后目标作品上新标上的。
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
	// 迁移已经做完；读不到结果时由界面重读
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
