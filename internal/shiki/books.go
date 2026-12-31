package shiki

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Shiki represents the default category as entries with no categories, rather than returning a separate category.
// Supply a local Default row with ID 0 for the UI. Shiki IDs start at 1, so do not send this synthetic ID to the server.
const defaultCategory = 0

func (s *Session) Library(ctx context.Context) (backend.Library, error) {
	c, epoch := s.conn()
	lib, meta, names, err := fetchWithLibraryContext(ctx, s, c, epoch, func(reqCtx context.Context, c *client.Client) (api.Library, error) {
		return c.Library(reqCtx)
	})
	if err != nil {
		return backend.Library{}, err
	}
	return buildLibrary(lib, meta, names), nil
}

func buildLibrary(lib api.Library, meta map[int64]map[string]string, names map[int64]string) backend.Library {
	out := backend.Library{Manga: make([]backend.Manga, len(lib.Entries))}
	for _, c := range categoriesOf(lib.Categories, meta) {
		out.Categories = append(out.Categories, c.Category)
	}
	presets := presetsOf(lib.Categories)
	for i, e := range lib.Entries {
		out.Manga[i] = libraryMangaOf(e, names, meta, presets)
	}
	return out
}

// fetchWithLibraryContext fetches a primary library endpoint alongside category metadata and source display names
// concurrently under a shared session epoch. A failure in the primary request or category metadata cancels sibling
// requests immediately; non-cancel, non-auth source name failures degrade to cached names without cancelling siblings.
func fetchWithLibraryContext[T any](ctx context.Context, s *Session, c *client.Client, epoch int, fetch func(context.Context, *client.Client) (T, error)) (T, map[int64]map[string]string, map[int64]string, error) {
	var (
		mainVal T
		meta    map[int64]map[string]string
		names   map[int64]string
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			mainVal, err = callOn(s, c, epoch, func(c *client.Client) (T, error) { return fetch(reqCtx, c) })
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			meta, err = s.categoryMetaOn(reqCtx, c, epoch)
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			names, err = s.sourceNamesOn(reqCtx, c, epoch)
			return err
		},
	); err != nil {
		var zero T
		return zero, nil, nil, err
	}
	return mainVal, meta, names, nil
}

func libraryMangaOf(e api.LibraryEntry, names map[int64]string, meta map[int64]map[string]string, presets map[int64]string) backend.Manga {
	m := mangaOf(e.MangaSummary, names)
	m.AddedAt = e.AddedAt.Unix()
	m.Categories = memberOf(e.Categories, meta, presets)
	return m
}

// memberOf returns category IDs, metadata and preset keys only. Empty membership represents the default category, as in Suwayomi.
func memberOf(ids []int64, meta map[int64]map[string]string, presets map[int64]string) []backend.Category {
	var out []backend.Category
	for _, id := range ids {
		out = append(out, backend.Category{ID: int(id), Meta: meta[id], Preset: presets[id]})
	}
	return out
}

func presetsOf(cats []api.Category) map[int64]string {
	out := map[int64]string{}
	for _, c := range cats {
		if c.Preset != "" {
			out[c.ID] = c.Preset
		}
	}
	return out
}

func mangaOf(sum api.MangaSummary, names map[int64]string) backend.Manga {
	mg := sum.Manga
	readAt := unix(sum.LastReadAt)
	first := sum.FirstUnreadChapter
	m := backend.Manga{
		ID: int(mg.ID), Title: mg.Title, Author: mg.Author, Artist: mg.Artist,
		Genre: mg.Genres, Status: backend.MangaStatus(mg.Status),
		SourceID: strconv.FormatInt(mg.SourceID, 10), SourceName: names[mg.SourceID],
		// The cover URL includes its version and changes when the cover changes.
		Cover: mg.Cover, CoverVersion: mg.Cover,
		InLibrary: sum.InLibrary, Chapters: sum.ChapterCount, Unread: sum.UnreadCount, Downloaded: sum.DownloadedCount,
		EverRead:         sum.EverRead || readAt > 0 || sum.LastReadChapter != nil || sum.ChapterCount > sum.UnreadCount || first != nil && first.State.LastPage > 0,
		LatestFetchedAt:  unix(sum.LatestFetchedAt),
		LatestUploadedAt: unix(sum.LatestUploadedAt),
	}
	if c := sum.LastReadChapter; c != nil && readAt > 0 {
		m.LastRead = &backend.ReadChapter{Name: c.Name, ReadAt: readAt}
	}
	return m
}

// sourceNamesOn fills in display names for entries that carry only a source ID.
// If a non-auth lookup fails while the request and session are still active, use the last known names or leave the names empty.
// Missing display names alone should not fail the library, Continue Reading, or download queue.
func (s *Session) sourceNamesOn(ctx context.Context, c *client.Client, epoch int) (map[int64]string, error) {
	sources, err := callOn(s, c, epoch, func(c *client.Client) ([]api.Source, error) { return c.Sources(ctx) })
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, backend.ErrNoToken) {
			return nil, err
		}
		s.mu.Lock()
		if s.epoch != epoch || s.lost {
			s.mu.Unlock()
			return nil, backend.ErrNoToken
		}
		cached := s.names.byID
		s.mu.Unlock()
		log.Printf("Could not fetch source names; using the previous names: %v", err)
		return cached, nil
	}
	return s.rememberSourceNames(epoch, sources)
}

type sourceNames struct {
	byID    map[int64]string
	managed string // The server's built-in local comics source, if visible.
}

func (s *Session) rememberSourceNames(epoch int, sources []api.Source) (map[int64]string, error) {
	names := sourceNames{byID: make(map[int64]string, len(sources))}
	for _, src := range sources {
		names.byID[src.ID] = src.Name
		if src.Kind == "local" {
			names.managed = strconv.FormatInt(src.ID, 10)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch || s.lost {
		return nil, backend.ErrNoToken
	}
	s.names = names
	return names.byID, nil
}

// IsManagedSource consults only the current session's directory. A missing
// directory is insufficient evidence to disable an ordinary download.
func (s *Session) IsManagedSource(sourceID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sourceID != "" && !s.lost && s.names.managed == sourceID
}

// MangaDetail refreshes an uninitialized title when its source is available, like Mihon opening a browse result that has only a title and cover.
// If that automatic refresh fails and there are no stored chapters, return the error rather than treating the placeholder as complete.
// Stored chapters, including restored ones or titles with a removed source, retain reading history and can still be shown.
func (s *Session) MangaDetail(ctx context.Context, id int, fromSource bool) (backend.MangaDetail, error) {
	d, err := call(ctx, s, func(c *client.Client) (api.MangaDetail, error) {
		if fromSource {
			return c.RefreshManga(ctx, int64(id))
		}
		d, err := c.Manga(ctx, int64(id))
		if err != nil || d.Manga.Initialized || !d.Source.Available {
			return d, err
		}
		fresh, err := c.RefreshManga(ctx, int64(id))
		// Fall back to stored chapters only for a source-side error. Pass authentication and other errors through the usual error handler.
		if len(d.Chapters) > 0 && (client.IsCode(err, api.CodeUpstream) || client.IsCode(err, api.CodeUnavailable)) {
			return d, nil
		}
		return fresh, err
	})
	if err != nil {
		return backend.MangaDetail{}, err
	}
	return detailOf(d), nil
}

// detailOf reverses Shiki's newest-first source sequence to match the client's oldest-first Suwayomi display, with Order starting at 1.
// Retain delisted chapters here because they can still carry reading history.
func detailOf(d api.MangaDetail) backend.MangaDetail {
	mg := d.Manga
	out := backend.MangaDetail{
		ID: int(mg.ID), Title: mg.Title, Author: mg.Author, Artist: mg.Artist, Description: mg.Description,
		Genre: mg.Genres, Status: backend.MangaStatus(mg.Status),
		SourceID: strconv.FormatInt(mg.SourceID, 10), SourceName: d.Source.Name, Local: d.Source.Kind == "local", WebURL: mg.WebURL,
		Chapters: make([]backend.Chapter, len(d.Chapters)),
	}
	var lastRead int64
	for i, ch := range slices.Backward(d.Chapters) {
		at := unix(ch.State.LastReadAt)
		if at > lastRead {
			lastRead, out.LastReadChapter = at, int(ch.ID)
		}
		out.Chapters[len(d.Chapters)-1-i] = backend.Chapter{
			ID: int(ch.ID), Order: len(d.Chapters) - i, Name: ch.Name, Number: backend.DecimalNumber(ch.Number), Scanlator: ch.Scanlator,
			UploadedAt: unix(ch.UploadedAt), Pages: ch.PageCount,
			PageBookmarks: backend.ParsePageBookmarks(ch.Meta[backend.PageBookmarksKey]),
			Missing:       ch.Missing,
			ChapterState: backend.ChapterState{
				Read: ch.State.Read, Bookmarked: ch.State.Bookmarked, Downloaded: ch.Downloaded,
				LastPage: ch.State.LastPage, LastReadAt: at,
			},
		}
	}
	return out
}

func (s *Session) ChapterPages(ctx context.Context, chapter int) ([]string, error) {
	pages, err := call(ctx, s, func(c *client.Client) ([]api.Page, error) { return c.Pages(ctx, int64(chapter)) })
	if err != nil {
		return nil, err
	}
	return pagePaths(pages)
}

func pagePaths(pages []api.Page) ([]string, error) {
	slices.SortFunc(pages, func(a, b api.Page) int { return a.Index - b.Index })
	out := make([]string, len(pages))
	for i, p := range pages {
		if p.Index != i {
			return nil, backend.ErrIncomplete
		}
		out[i] = p.URL
	}
	return out, nil
}

// SaveProgress records history and stats only with a positive reading timestamp. Read=false leaves the existing read flag unchanged.
func (s *Session) SaveProgress(ctx context.Context, p backend.Progress) (backend.Unread, error) {
	patch := api.PatchChapters{ChapterIDs: []int64{int64(p.Chapter)}, LastPage: &p.Page}
	if p.Read {
		patch.Read = &p.Read
	}
	if p.At > 0 {
		at := time.Unix(p.At, 0).UTC()
		patch.ReadAt = &at
	}
	unread, err := s.patchChapters(ctx, patch)
	if err != nil {
		return backend.Unread{}, err
	}
	if len(unread) != 1 {
		return backend.Unread{}, backend.ErrIncomplete
	}
	return unread[0], nil
}

// MarkChapters does not record a reading timestamp. Marking unread resets the page to zero.
func (s *Session) MarkChapters(ctx context.Context, ids []int, read bool) ([]backend.Unread, error) {
	patch := api.PatchChapters{ChapterIDs: ids64(ids), Read: &read}
	if !read {
		patch.LastPage = new(0)
	}
	return s.patchChapters(ctx, patch)
}

// patchChapters splits writes at Shiki's maximum chapter count per request, since a whole-library action can exceed it.
// When a title spans batches, use the unread count from its last response, keeping titles in order of first appearance.
// A failed batch does not roll back earlier batches. Shiki still publishes change events for titles already updated.
func (s *Session) patchChapters(ctx context.Context, p api.PatchChapters) ([]backend.Unread, error) {
	c, epoch := s.conn()
	var out []backend.Unread
	at := map[int64]int{}
	for chunk := range slices.Chunk(p.ChapterIDs, api.MaxBatch) {
		p.ChapterIDs = chunk
		unread, err := callOn(s, c, epoch, func(c *client.Client) ([]api.MangaUnread, error) { return c.PatchChapters(ctx, p) })
		if err != nil {
			return nil, err
		}
		for _, u := range unread {
			if i, ok := at[u.ID]; ok {
				out[i].Count = u.UnreadCount
				continue
			}
			at[u.ID] = len(out)
			out = append(out, backend.Unread{Manga: int(u.ID), Count: u.UnreadCount})
		}
	}
	return out, nil
}

// ChaptersOf skips chapters no longer listed upstream so bulk read marking and unread downloads do not touch them.
// They also do not count toward a title's chapter total or unread count.
func (s *Session) ChaptersOf(ctx context.Context, manga []int) ([]backend.ChapterOf, error) {
	chs, err := call(ctx, s, func(c *client.Client) ([]api.Chapter, error) { return c.ChaptersOf(ctx, ids64(manga)...) })
	if err != nil {
		return nil, err
	}
	out := make([]backend.ChapterOf, 0, len(chs))
	for _, ch := range chs {
		if ch.Missing {
			continue
		}
		out = append(out, backend.ChapterOf{ID: int(ch.ID), Manga: int(ch.MangaID), Number: backend.DecimalNumber(ch.Number),
			ChapterState: backend.ChapterState{Read: ch.State.Read, LastPage: ch.State.LastPage}})
	}
	return out, nil
}

func (s *Session) AddToLibrary(ctx context.Context, id int) (backend.Manga, error) {
	c, epoch := s.conn()
	if _, err := callOn(s, c, epoch, func(c *client.Client) (struct{}, error) {
		return struct{}{}, c.AddToLibrary(ctx, int64(id))
	}); err != nil {
		return backend.Manga{}, err
	}
	var (
		sums  []api.MangaSummary
		names map[int64]string
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			sums, err = callOn(s, c, epoch, func(c *client.Client) ([]api.MangaSummary, error) {
				return c.MangaSummaries(reqCtx, int64(id))
			})
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			names, err = s.sourceNamesOn(reqCtx, c, epoch)
			return err
		},
	); err != nil {
		return backend.Manga{}, err
	}
	if len(sums) != 1 || sums[0].Manga.ID != int64(id) || !sums[0].InLibrary {
		return backend.Manga{}, backend.ErrIncomplete
	}
	m := mangaOf(sums[0], names)
	if m.AddedAt == 0 {
		m.AddedAt = time.Now().Unix()
	}
	return m, nil
}

func (s *Session) RemoveFromLibrary(ctx context.Context, ids []int) error {
	return do(ctx, s, func(c *client.Client) error { return c.RemoveManyFromLibrary(ctx, ids64(ids)...) })
}

// ChangeCategories rereads the library after writing because Shiki does not return the resulting categories in the write response.
func (s *Session) ChangeCategories(ctx context.Context, manga, add, remove []int) ([]backend.MangaCategories, error) {
	c, epoch := s.conn()
	if _, err := callOn(s, c, epoch, func(c *client.Client) (struct{}, error) {
		return struct{}{}, c.ChangeCategories(ctx, api.ChangeCategories{MangaIDs: ids64(manga), Add: ids64(add), Remove: ids64(remove)})
	}); err != nil {
		return nil, err
	}
	var (
		lib  api.Library
		meta map[int64]map[string]string
	)
	if err := s.runConcurrentOn(ctx, epoch,
		func(reqCtx context.Context) error {
			var err error
			lib, err = callOn(s, c, epoch, func(c *client.Client) (api.Library, error) { return c.Library(reqCtx) })
			return err
		},
		func(reqCtx context.Context) error {
			var err error
			meta, err = s.categoryMetaOn(reqCtx, c, epoch)
			return err
		},
	); err != nil {
		return nil, err
	}
	want := make(map[int]struct{}, len(manga))
	for _, id := range manga {
		want[id] = struct{}{}
	}
	presets := presetsOf(lib.Categories)
	var out []backend.MangaCategories
	if len(manga) > 0 {
		out = make([]backend.MangaCategories, 0, len(manga))
	}
	for _, e := range lib.Entries {
		if _, ok := want[int(e.Manga.ID)]; ok {
			out = append(out, backend.MangaCategories{Manga: int(e.Manga.ID), Categories: memberOf(e.Categories, meta, presets)})
		}
	}
	if len(out) != len(manga) {
		return nil, backend.ErrIncomplete
	}
	return out, nil
}

func (s *Session) SetBookmarks(ctx context.Context, ids []int, bookmarked bool) error {
	_, err := s.patchChapters(ctx, api.PatchChapters{ChapterIDs: ids64(ids), Bookmarked: &bookmarked})
	return err
}

// SetPageBookmarks replaces the account's entire list for the chapter, deleting the metadata key when the list is empty.
func (s *Session) SetPageBookmarks(ctx context.Context, chapter int, pages []int) error {
	key := api.MetaKey{Scope: scopeChapter, Target: int64(chapter), Key: backend.PageBookmarksKey}
	return do(ctx, s, func(c *client.Client) error {
		if len(pages) == 0 {
			return c.DeleteMeta(ctx, key)
		}
		return c.SetMeta(ctx, api.MetaEntry{MetaKey: key, Value: backend.FormatPageBookmarks(pages)})
	})
}

func unix(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}

func ids64(ids []int) []int64 {
	out := make([]int64, len(ids))
	for i, id := range ids {
		out[i] = int64(id)
	}
	return out
}

func ints(ids []int64) []int {
	out := make([]int, len(ids))
	for i, id := range ids {
		out[i] = int(id)
	}
	return out
}
