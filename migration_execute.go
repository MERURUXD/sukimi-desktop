package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/migration"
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
		return 0, migrationMarks{}, errors.New("服务端未确认当前账号")
	}
	keys := migration.MetadataKeys(id, pair.from, pair.to)
	r, err := api.MigrationMarks(ctx, s, keys)
	if err != nil {
		return 0, migrationMarks{}, err
	}
	if r.Metas.Nodes == nil {
		return 0, migrationMarks{}, errors.New("服务端未返回作品标记")
	}
	got := migrationMarks{values: map[string]string{}}
	for _, n := range r.Metas.Nodes {
		if slices.Contains(keys, n.Key) {
			got.values[n.Key] = n.Value
		}
	}
	_, got.later = got.values[marks.Key(marks.Later, id, pair.from)]
	_, got.favorite = got.values[marks.Key(marks.Favorite, id, pair.from)]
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
		return out, errors.New("服务端未返回追踪网站列表")
	}
	for _, row := range t.Trackers.Nodes {
		out.trackers = append(out.trackers, row.TrackerFields)
	}
	old, err := api.MangaTracks(ctx, client, pair.from)
	if err != nil {
		return out, err
	}
	if old.Manga.Id != pair.from || old.Manga.TrackRecords.Nodes == nil {
		return out, errors.New("服务端未返回旧作品的追踪列表")
	}
	if len(old.Manga.TrackRecords.Nodes) == 0 {
		return out, nil
	}
	target, err := api.MangaTracks(ctx, client, pair.to)
	if err != nil {
		return out, err
	}
	if target.Manga.Id != pair.to || target.Manga.TrackRecords.Nodes == nil {
		return out, errors.New("服务端未返回目标的追踪列表")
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
	library          *api.LibraryResponse
	added            *manga
	deleted          *api.DeleteDownloadsResponse
	plannedRead      []int
	markedRead       []int
	unread           int
	bookmarked       []int
	cleanupKeys      []string
	attempted        bool
	removeAttempted  bool
	removed          bool
	tracksAttempted  bool
	warnings         []string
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
		err = errors.New("服务端未返回完整书库")
	}
	if err == nil {
		r.library = library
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
				for _, b := range r.library.Mangas.Nodes {
					if b.Id == id {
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

func executeMigration(ctx context.Context, s *api.Session, pair migrationPair, opts migrationOptions, progress func(string)) (out migrationResult) {
	defer func() {
		if out.attempted && ctx.Err() == nil {
			progress("重读迁移结果")
			out.refresh(ctx, s, pair)
		}
	}()
	from, err := readMigrationBook(ctx, s, pair.from, false)
	if err != nil {
		out.err = fmt.Errorf("旧作品没载入：%w", err)
		return
	}
	to, err := readMigrationBook(ctx, s, pair.to, false)
	if err != nil {
		out.err = fmt.Errorf("目标作品没载入：%w", err)
		return
	}
	if out.err = validateMigrationPair(from, to, false); out.err != nil {
		return
	}
	p := makeMigrationPreview(from, to)
	user, marks, err := readMigrationMarks(ctx, s, pair)
	if err != nil {
		out.err = fmt.Errorf("没能核对作品标记：%w", err)
		return
	}
	meta := migration.PlanMetadata(user, pair.from, pair.to, marks.values, migration.MetadataOptions{Later: opts.later, Favorite: opts.favorite, KeepOld: opts.keepOld})
	out.cleanupKeys = slices.Clone(meta.Remove)
	out.warnings = append(out.warnings, meta.Warnings...)
	run := func(name string, action func() error) bool {
		if err := ctx.Err(); err != nil {
			out.err = err
			return false
		}
		progress(name)
		out.attempted = true
		if err := action(); err != nil {
			out.err = fmt.Errorf("%s没完成：%w", name, err)
			return false
		}
		return true
	}
	if len(meta.BeforeLibrary) > 0 && !run("复制手动分级标记", func() error { return setMigrationMarks(ctx, s, meta.BeforeLibrary) }) {
		return
	}
	if !to.User.InLibrary && !run("将目标加入书库", func() error {
		r, err := api.AddLibraryManga(ctx, s, pair.to)
		if err != nil {
			return err
		}
		if r.UpdateManga == nil || r.UpdateManga.Manga.Id != pair.to || !r.UpdateManga.Manga.User.InLibrary {
			return errors.New("服务端未确认入库")
		}
		out.added = libraryManga(r.UpdateManga.Manga.LibraryMangaFields)
		return nil
	}) {
		return
	}
	categories := slices.Clone(p.shelves)
	if opts.categories {
		categories = append(categories, p.categories...)
	}
	if len(categories) > 0 && !run("复制分类", func() error {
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
		return errors.New("服务端未确认全部分类")
	}) {
		return
	}
	if len(meta.Set) > 0 && !run("复制作品标记", func() error { return setMigrationMarks(ctx, s, meta.Set) }) {
		return
	}
	if opts.tracks {
		progress("复制追踪关联")
		tracks, err := readMigrationTracks(ctx, s, pair)
		if err != nil {
			out.warnings = append(out.warnings, "没能读取追踪关联，旧关联保留")
		}
		for _, record := range tracks.copy {
			if ctx.Err() != nil {
				out.err = ctx.Err()
				return
			}
			t, _ := usableTracker(tracks.trackers, record.TrackerId)
			cmd := trackCommand{kind: trackBind, trackerID: t.Id, remoteID: record.RemoteId, keywords: []string{record.Title}}
			if t.SupportsPrivateTracking {
				cmd.private = &record.Private
			}
			out.attempted, out.tracksAttempted = true, true
			r := runTrackCommand(ctx, s, pair.to, cmd, tracks.existing, true, tracks.trackers, true)
			if r.err != nil {
				out.warnings = append(out.warnings, t.Name+"未关联成功，旧关联保留")
			}
			if r.loaded {
				tracks.existing = r.records
			}
		}
	}
	if opts.read && len(p.chapters.Read) > 0 && !run("复制已读进度", func() error {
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
	if opts.bookmarks && len(p.chapters.Bookmarked) > 0 && !run("复制章节书签", func() error {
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
			return errors.New("服务端未确认全部书签")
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
			out.err = fmt.Errorf("删除旧下载没完成：%w", err)
			return
		}
	}
	if opts.deleteDownloads && len(p.downloaded) > 0 && !run("删除旧下载", func() error {
		r, err := api.DeleteDownloads(ctx, s, p.downloaded)
		if err != nil {
			return err
		}
		seen := map[int]bool{}
		if r.DeleteDownloadedChapters != nil {
			for _, ch := range r.DeleteDownloadedChapters.Chapters {
				if ch.Manga.Id == pair.from && !ch.User.IsDownloaded {
					seen[ch.Id] = true
				}
			}
		}
		if slices.ContainsFunc(p.downloaded, func(id int) bool { return !seen[id] }) {
			return errors.New("服务端未确认全部下载已删除")
		}
		out.deleted = r
		return nil
	}) {
		return
	}
	if !run("移出旧作品", func() error {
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
		return errors.New("服务端未确认旧作品已移出")
	}) {
		return
	}
	if len(meta.Remove) > 0 && !run("清理已迁移的旧标记", func() error {
		return removeMigrationMarks(ctx, s, meta.Remove)
	}) {
		return
	}
	return
}

func executeMigrationCleanup(ctx context.Context, s *api.Session, pair migrationPair, keys []string, progress func(string)) (out migrationResult) {
	defer func() {
		if out.attempted && ctx.Err() == nil {
			progress("重读迁移结果")
			out.refresh(ctx, s, pair)
		}
	}()
	from, err := readMigrationBook(ctx, s, pair.from, false)
	if err != nil {
		out.err = fmt.Errorf("旧作品没载入：%w", err)
		return
	}
	to, err := readMigrationBook(ctx, s, pair.to, false)
	if err != nil {
		out.err = fmt.Errorf("目标作品没载入：%w", err)
		return
	}
	if out.err = validateMigrationPair(from, to, true); out.err != nil {
		return
	}
	if from.User.InLibrary {
		out.err = errors.New("旧作品仍在书库，请重新迁移")
		return
	}
	out.removed = true
	_, marks, err := readMigrationMarks(ctx, s, pair)
	if err != nil {
		out.err = fmt.Errorf("没能核对作品标记：%w", err)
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
	progress("清理已迁移的旧标记")
	out.attempted = true
	if err := removeMigrationMarks(ctx, s, remaining); err != nil {
		out.err = fmt.Errorf("清理已迁移的旧标记没完成：%w", err)
	}
	return
}

func removeMigrationMarks(ctx context.Context, s *api.Session, keys []string) error {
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
	return errors.New("服务端未确认全部旧标记已清理")
}

func checkMigrationDownloads(ctx context.Context, s *api.Session, old int) error {
	r, err := api.Downloads(ctx, s)
	if err != nil {
		return err
	}
	d := r.DownloadStatus
	if d.Queue == nil || d.State != api.DownloaderStateStarted && d.State != api.DownloaderStateStopped {
		return errors.New("服务端未返回完整下载队列")
	}
	for _, q := range d.Queue {
		if q.Manga.Id == old && (q.State == api.DownloadStateDownloading || d.State == api.DownloaderStateStarted && q.State == api.DownloadStateQueued) {
			return errors.New("旧作品还有下载正在处理，请等待或暂停队列后重试")
		}
	}
	return nil
}

func setMigrationMarks(ctx context.Context, s *api.Session, values map[string]string) error {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	metas := make([]api.MetaInput, 0, len(values))
	for _, key := range keys {
		metas = append(metas, api.MetaInput{Key: key, Value: values[key]})
	}
	r, err := api.CopyMigrationMarks(ctx, s, metas)
	if err != nil {
		return err
	}
	if r.SetGlobalMetas == nil {
		return errors.New("服务端未确认标记保存")
	}
	seen := map[string]bool{}
	for _, m := range r.SetGlobalMetas.Metas {
		if v, ok := values[m.Key]; ok && v == m.Value {
			seen[m.Key] = true
		}
	}
	if len(seen) != len(values) {
		return errors.New("服务端未确认全部标记")
	}
	return nil
}
