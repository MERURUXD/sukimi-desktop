package shiki

import (
	"context"
	"log"
	"slices"
	"strconv"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Shiki 没有默认分类这一条：不在任何分类里的作品就在默认分类。界面要一条 Default 分类，
// 这里补一条 ID 为 0 的（Shiki 的分类 ID 从 1 起），只在本机出现，不发给服务端。
const defaultCategory = 0

func (s *Session) Library(ctx context.Context) (backend.Library, error) {
	lib, err := call(ctx, s, func(c *client.Client) (api.Library, error) { return c.Library(ctx) })
	if err != nil {
		return backend.Library{}, err
	}
	meta, err := s.categoryMeta(ctx)
	if err != nil {
		return backend.Library{}, err
	}
	names, err := s.sourceNames(ctx)
	if err != nil {
		return backend.Library{}, err
	}
	out := backend.Library{Manga: make([]backend.Manga, len(lib.Entries))}
	for _, c := range categoriesOf(lib.Categories, meta) {
		out.Categories = append(out.Categories, c.Category)
	}
	for i, e := range lib.Entries {
		out.Manga[i] = libraryMangaOf(e, names, meta)
	}
	return out, nil
}

func libraryMangaOf(e api.LibraryEntry, names map[int64]string, meta map[int64]map[string]string) backend.Manga {
	m := mangaOf(e.MangaSummary, names)
	m.AddedAt = e.AddedAt.Unix()
	m.Categories = memberOf(e.Categories, meta)
	return m
}

// memberOf 是作品所在的分类，只带 ID 与元数据；空的就是默认分类，同 Suwayomi。
func memberOf(ids []int64, meta map[int64]map[string]string) []backend.Category {
	var out []backend.Category
	for _, id := range ids {
		out = append(out, backend.Category{ID: int(id), Meta: meta[id]})
	}
	return out
}

func mangaOf(sum api.MangaSummary, names map[int64]string) backend.Manga {
	mg := sum.Manga
	m := backend.Manga{
		ID: int(mg.ID), Title: mg.Title, Author: mg.Author, Artist: mg.Artist,
		Genre: mg.Genres, Status: backend.MangaStatus(mg.Status),
		SourceID: strconv.FormatInt(mg.SourceID, 10), SourceName: names[mg.SourceID],
		// 封面路径里带着版本，换了封面路径就变
		Cover: mg.Cover, CoverVersion: mg.Cover,
		InLibrary: sum.InLibrary, Chapters: sum.ChapterCount, Unread: sum.UnreadCount, Downloaded: sum.DownloadedCount,
		// 只有已读标记、没有阅读时间的也算读过
		EverRead:         sum.LastReadChapter != nil || sum.ChapterCount > sum.UnreadCount,
		LatestFetchedAt:  unix(sum.LatestFetchedAt),
		LatestUploadedAt: unix(sum.LatestUploadedAt),
	}
	if c := sum.LastReadChapter; c != nil {
		m.LastRead = &backend.ReadChapter{Name: c.Name, ReadAt: unix(sum.LastReadAt)}
	}
	return m
}

// sourceNames 是各图源的名字：书库条目只带图源 ID。
// sourceNames 只给作品配上图源名，是附带的：图源列表一时取不到时用上次取到的（没有就不带名字），
// 不让书库、继续阅读、下载队列跟着整份报错。
func (s *Session) sourceNames(ctx context.Context) (map[int64]string, error) {
	sources, err := call(ctx, s, func(c *client.Client) ([]api.Source, error) { return c.Sources(ctx) })
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		log.Printf("取不到图源名，先用上次的：%v", err)
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.names, nil
	}
	names := make(map[int64]string, len(sources))
	for _, src := range sources {
		names[src.ID] = src.Name
	}
	s.mu.Lock()
	s.names = names
	s.mu.Unlock()
	return names, nil
}

// MangaDetail 遇到还没从图源取过详情的漫画（浏览里新出现的只有列表给的标题和封面）就去图源取，
// 同 Mihon 打开这样的漫画时一样；取不到又没有章节就报错，不把空壳当成详情。
// 已经存着章节的（备份恢复的、图源已卸的）取不到时照旧给存着的，阅读记录都在上面。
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
		// 只有图源这头出错才退回存着的；登录失效等错误照常交给 fail 处理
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

// detailOf 把章节排成从旧到新，Order 从 1 起：Shiki 同 Mihon 按源的顺序从新到旧给，
// 界面同 Suwayomi 按从旧到新排。源上消失的章节照常列出，阅读记录还在上面。
func detailOf(d api.MangaDetail) backend.MangaDetail {
	mg := d.Manga
	out := backend.MangaDetail{
		ID: int(mg.ID), Title: mg.Title, Author: mg.Author, Artist: mg.Artist, Description: mg.Description,
		Genre: mg.Genres, Status: backend.MangaStatus(mg.Status),
		SourceID: strconv.FormatInt(mg.SourceID, 10), SourceName: d.Source.Name, WebURL: mg.WebURL,
		Chapters: make([]backend.Chapter, len(d.Chapters)),
	}
	var lastRead int64
	for i, ch := range slices.Backward(d.Chapters) {
		at := unix(ch.State.LastReadAt)
		if at > lastRead {
			lastRead, out.LastReadChapter = at, int(ch.ID)
		}
		out.Chapters[len(d.Chapters)-1-i] = backend.Chapter{
			ID: int(ch.ID), Order: len(d.Chapters) - i, Name: ch.Name, Number: ch.Number, Scanlator: ch.Scanlator,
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

// SaveProgress 带上阅读时间才记历史与统计；Read 为假时不改已读。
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

// MarkChapters 不记阅读时间；标未读时把读到的页清零。
func (s *Session) MarkChapters(ctx context.Context, ids []int, read bool) ([]backend.Unread, error) {
	patch := api.PatchChapters{ChapterIDs: ids64(ids), Read: &read}
	if !read {
		patch.LastPage = new(0)
	}
	return s.patchChapters(ctx, patch)
}

// patchChapters 按 Shiki 一次最多收的章节数分批改（整个书库标已读很容易过万话）。
// 一部作品的章节跨了几批时，未读数取最后一批回的，那是全部改完后的数；作品按第一次出现的顺序列。
// 中途失败时已改的几批不回滚，服务端会推这些作品的变更。
func (s *Session) patchChapters(ctx context.Context, p api.PatchChapters) ([]backend.Unread, error) {
	var out []backend.Unread
	at := map[int64]int{}
	for chunk := range slices.Chunk(p.ChapterIDs, api.MaxBatch) {
		p.ChapterIDs = chunk
		unread, err := call(ctx, s, func(c *client.Client) ([]api.MangaUnread, error) { return c.PatchChapters(ctx, p) })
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

// ChaptersOf 不带源上已经消失的章节：批量标已读、下载未读都不该再碰它们，
// 作品的章节数与未读数也不算它们。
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
		out = append(out, backend.ChapterOf{ID: int(ch.ID), Manga: int(ch.MangaID), Number: ch.Number,
			ChapterState: backend.ChapterState{Read: ch.State.Read, LastPage: ch.State.LastPage}})
	}
	return out, nil
}

func (s *Session) AddToLibrary(ctx context.Context, id int) (backend.Manga, error) {
	sums, err := call(ctx, s, func(c *client.Client) ([]api.MangaSummary, error) {
		if err := c.AddToLibrary(ctx, int64(id)); err != nil {
			return nil, err
		}
		return c.MangaSummaries(ctx, int64(id))
	})
	if err != nil {
		return backend.Manga{}, err
	}
	if len(sums) != 1 || sums[0].Manga.ID != int64(id) || !sums[0].InLibrary {
		return backend.Manga{}, backend.ErrIncomplete
	}
	names, err := s.sourceNames(ctx)
	if err != nil {
		return backend.Manga{}, err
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

// ChangeCategories 改完再读一遍书库，带回这几部作品现在的分类：Shiki 改分类不回显。
func (s *Session) ChangeCategories(ctx context.Context, manga, add, remove []int) ([]backend.MangaCategories, error) {
	err := do(ctx, s, func(c *client.Client) error {
		return c.ChangeCategories(ctx, api.ChangeCategories{MangaIDs: ids64(manga), Add: ids64(add), Remove: ids64(remove)})
	})
	if err != nil {
		return nil, err
	}
	lib, err := call(ctx, s, func(c *client.Client) (api.Library, error) { return c.Library(ctx) })
	if err != nil {
		return nil, err
	}
	meta, err := s.categoryMeta(ctx)
	if err != nil {
		return nil, err
	}
	var out []backend.MangaCategories
	for _, e := range lib.Entries {
		if slices.Contains(manga, int(e.Manga.ID)) {
			out = append(out, backend.MangaCategories{Manga: int(e.Manga.ID), Categories: memberOf(e.Categories, meta)})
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

// SetPageBookmarks 整份覆盖；一页都没有时删掉这个键。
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
