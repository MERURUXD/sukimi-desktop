package suwayomi

import (
	"context"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func (s *Session) Kind() backend.Kind { return backend.Suwayomi }

func (s *Session) Library(ctx context.Context) (backend.Library, error) {
	epoch := s.currentEpoch()
	r, err := Library(ctx, s.clientAt(epoch))
	if err != nil {
		return backend.Library{}, err
	}
	if r == nil || r.Categories.Nodes == nil || r.Mangas.Nodes == nil {
		return backend.Library{}, backend.ErrIncomplete
	}
	acct := s.accountAt(ctx, epoch)
	lib := libraryOf(r, acct)
	if acct.sessionChanged() {
		return backend.Library{}, backend.ErrNoToken
	}
	return lib, nil
}

// LibraryOf converts query results into backend types.
func (s *Session) LibraryOf(ctx context.Context, r *LibraryResponse) backend.Library {
	return libraryOf(r, s.account(ctx))
}

func libraryOf(r *LibraryResponse, acct *account) backend.Library {
	lib := backend.Library{
		Categories: make([]backend.Category, len(r.Categories.Nodes)),
		Manga:      make([]backend.Manga, len(r.Mangas.Nodes)),
	}
	lib.AdultSources = make(map[string]bool)
	for _, src := range r.Sources.Nodes {
		if sourceRating(src.ContentWarning) == backend.Adult {
			lib.AdultSources[src.Id] = true
		}
	}
	for i, c := range r.Categories.Nodes {
		lib.Categories[i] = backend.Category{ID: c.Id, Name: c.Name, Default: c.Default, Meta: metaMap(c.Meta)}
	}
	positioned := make(map[int]bool, len(r.Positions.Nodes))
	for _, ch := range r.Positions.Nodes {
		if ch.User.LastPageRead > 0 {
			positioned[ch.MangaId] = true
		}
	}
	for i, n := range r.Mangas.Nodes {
		m := mangaOf(n.LibraryMangaFields, acct)
		m.EverRead = m.EverRead || positioned[n.Id]
		lib.Manga[i] = m
	}
	return lib
}

// MangaOf converts library entries and summaries by ID, including those used by Read Later and statistics.
func (s *Session) MangaOf(ctx context.Context, n LibraryMangaFields) backend.Manga {
	return mangaOf(n, s.account(ctx))
}

func mangaOf(n LibraryMangaFields, acct *account) backend.Manga {
	m := backend.Manga{
		ID: n.Id, Title: n.Title, Author: deref(n.Author), Artist: deref(n.Artist),
		Genre: n.Genre, Status: StatusOf(n.Status),
		Cover: deref(n.ThumbnailUrl), CoverVersion: deref(n.ThumbnailUrlLastFetched),
		InLibrary: n.User.InLibrary, AddedAt: seconds(n.User.InLibraryAt),
		Chapters: n.Chapters.TotalCount, Unread: n.User.UnreadCount, Downloaded: n.User.DownloadCount,
		EverRead: n.User.LatestReadChapter != nil || n.Chapters.TotalCount > n.User.UnreadCount,
	}
	if n.Source != nil {
		m.SourceID, m.SourceName = n.Source.Id, n.Source.DisplayName
	}
	for _, c := range n.Categories.Nodes {
		m.Categories = append(m.Categories, backend.Category{ID: c.Id, Meta: metaMap(c.Meta)})
	}
	if c := n.User.LastReadChapter; c != nil && seconds(c.User.LastReadAt) > 0 {
		m.LastRead = &backend.ReadChapter{Name: c.Name, ReadAt: seconds(c.User.LastReadAt), HiddenAt: acct.hiddenAt(metaMap(c.Meta))}
		m.EverRead = true
	}
	if c := n.LatestFetchedChapter; c != nil {
		m.LatestFetchedAt = seconds(c.FetchedAt)
	}
	if c := n.LatestUploadedChapter; c != nil {
		m.LatestUploadedAt = millis(c.UploadDate)
	}
	return m
}

func (s *Session) MangaDetail(ctx context.Context, id int, fromSource bool) (backend.MangaDetail, error) {
	epoch := s.currentEpoch()
	c := s.clientAt(epoch)
	if fromSource {
		if _, err := RefreshMangaDetail(ctx, c, id); err != nil {
			return backend.MangaDetail{}, err
		}
	}
	r, err := MangaDetail(ctx, c, id)
	if err != nil {
		return backend.MangaDetail{}, err
	}
	acct := s.accountAt(ctx, epoch)
	d := detailOf(r, acct)
	if acct.sessionChanged() {
		return backend.MangaDetail{}, backend.ErrNoToken
	}
	return d, nil
}

func detailOf(r *MangaDetailResponse, acct *account) backend.MangaDetail {
	mg := r.Manga
	d := backend.MangaDetail{
		ID: mg.Id, Title: mg.Title, Author: deref(mg.Author), Artist: deref(mg.Artist),
		Description: deref(mg.Description), Genre: mg.Genre, Status: StatusOf(mg.Status),
		WebURL:   deref(mg.RealUrl),
		Chapters: make([]backend.Chapter, len(r.Chapters.Nodes)),
	}
	if mg.Source != nil {
		d.SourceID, d.SourceName = mg.Source.Id, mg.Source.DisplayName
	}
	if c := mg.User.LastReadChapter; c != nil {
		d.LastReadChapter = c.Id
	}
	for i, n := range r.Chapters.Nodes {
		pages, err := acct.pageBookmarks(metaMap(n.Meta))
		d.PageBookmarksUnknown = d.PageBookmarksUnknown || err != nil
		d.Chapters[i] = backend.Chapter{
			ID: n.Id, Order: n.SourceOrder, Name: n.Name, Number: -1, Scanlator: deref(n.Scanlator),
			UploadedAt: millis(n.UploadDate), Pages: n.PageCount, PageBookmarks: pages,
			ChapterState: backend.ChapterState{
				Read: n.User.IsRead, Bookmarked: n.User.IsBookmarked, Downloaded: n.User.IsDownloaded,
				LastPage: n.User.LastPageRead, LastReadAt: seconds(n.User.LastReadAt),
			},
		}
	}
	return d
}

func (s *Session) ChapterPages(ctx context.Context, chapter int) ([]string, error) {
	r, err := ChapterPages(ctx, s, chapter)
	if err != nil {
		return nil, err
	}
	return r.FetchChapterPages.Pages, nil
}

// SaveProgress omits a reading timestamp because Suwayomi records its own time when applying the write.
func (s *Session) SaveProgress(ctx context.Context, p backend.Progress) (backend.Unread, error) {
	var read *bool
	if p.Read {
		read = &p.Read
	}
	r, err := SaveProgress(ctx, s, p.Chapter, p.Page, read)
	if err != nil {
		return backend.Unread{}, err
	}
	m := r.UpdateChapter.Chapter.Manga
	return backend.Unread{Manga: m.Id, Count: m.User.UnreadCount}, nil
}

func (s *Session) MarkChapters(ctx context.Context, ids []int, read bool) ([]backend.Unread, error) {
	var page *int
	if !read {
		zero := 0
		page = &zero
	}
	r, err := MarkChapters(ctx, s, ids, read, page)
	if err != nil {
		return nil, err
	}
	if !markedAll(r.UpdateChapters, ids, read) {
		return nil, backend.ErrIncomplete
	}
	var out []backend.Unread
	seen := map[int]int{}
	for _, ch := range r.UpdateChapters.Chapters {
		m := ch.Manga
		if i, ok := seen[m.Id]; ok {
			out[i].Count = m.User.UnreadCount
			continue
		}
		seen[m.Id] = len(out)
		out = append(out, backend.Unread{Manga: m.Id, Count: m.User.UnreadCount})
	}
	return out, nil
}

// markedAll requires confirmation for exactly the requested chapters, all in the requested state.
func markedAll(r *MarkChaptersUpdateChaptersUpdateChaptersPayload, ids []int, read bool) bool {
	if r == nil {
		return false
	}
	want := map[int]bool{}
	for _, id := range ids {
		want[id] = true
	}
	seen := map[int]bool{}
	for _, ch := range r.Chapters {
		if !want[ch.Id] || seen[ch.Id] || ch.User.IsRead != read {
			return false
		}
		seen[ch.Id] = true
	}
	return len(seen) == len(want)
}

func (s *Session) ChaptersOf(ctx context.Context, manga []int) ([]backend.ChapterOf, error) {
	r, err := LibraryChapterStates(ctx, s, manga)
	if err != nil {
		return nil, err
	}
	if r.Chapters.Nodes == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.ChapterOf, len(r.Chapters.Nodes))
	for i, ch := range r.Chapters.Nodes {
		out[i] = backend.ChapterOf{ID: ch.Id, Manga: ch.MangaId, Number: backend.DecimalNumber(ch.ChapterNumber), ChapterState: backend.ChapterState{Read: ch.User.IsRead, LastPage: ch.User.LastPageRead}}
	}
	return out, nil
}

func (s *Session) AddToLibrary(ctx context.Context, id int) (backend.Manga, error) {
	epoch := s.currentEpoch()
	r, err := AddLibraryManga(ctx, s.clientAt(epoch), id)
	if err != nil {
		return backend.Manga{}, err
	}
	if r.UpdateManga == nil || r.UpdateManga.Manga.Id != id || !r.UpdateManga.Manga.User.InLibrary {
		return backend.Manga{}, backend.ErrIncomplete
	}
	acct := s.accountAt(ctx, epoch)
	m := mangaOf(r.UpdateManga.Manga.LibraryMangaFields, acct)
	if acct.sessionChanged() {
		return backend.Manga{}, backend.ErrNoToken
	}
	return m, nil
}

func (s *Session) RemoveFromLibrary(ctx context.Context, ids []int) error {
	_, err := RemoveLibraryMangas(ctx, s, ids)
	return err
}

func (s *Session) ChangeCategories(ctx context.Context, manga, add, remove []int) ([]backend.MangaCategories, error) {
	r, err := SetLibraryCategories(ctx, s, manga, add, remove)
	if err != nil {
		return nil, err
	}
	if r.UpdateMangasCategories == nil {
		return nil, backend.ErrIncomplete
	}
	out := make([]backend.MangaCategories, len(r.UpdateMangasCategories.Mangas))
	for i, n := range r.UpdateMangasCategories.Mangas {
		out[i].Manga = n.Id
		for _, c := range n.Categories.Nodes {
			out[i].Categories = append(out[i].Categories, backend.Category{ID: c.Id, Meta: metaMap(c.Meta)})
		}
	}
	return out, nil
}

var statuses = map[MangaStatus]backend.MangaStatus{
	MangaStatusOngoing:            backend.StatusOngoing,
	MangaStatusCompleted:          backend.StatusCompleted,
	MangaStatusLicensed:           backend.StatusLicensed,
	MangaStatusPublishingFinished: backend.StatusPublishingFinished,
	MangaStatusCancelled:          backend.StatusCancelled,
	MangaStatusOnHiatus:           backend.StatusOnHiatus,
}

func StatusOf(s MangaStatus) backend.MangaStatus { return statuses[s] }

type metaEntry interface {
	GetKey() string
	GetValue() string
}

func metaMap[T any, P interface {
	*T
	metaEntry
}](entries []T) map[string]string {
	if len(entries) == 0 {
		return nil
	}
	m := make(map[string]string, len(entries))
	for i := range entries {
		e := P(&entries[i])
		m[e.GetKey()] = e.GetValue()
	}
	return m
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Suwayomi returns numeric strings for timestamps: fetchedAt, lastReadAt, inLibraryAt, and thumbnailUrlLastFetched are seconds; uploadDate is milliseconds.
func seconds(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func millis(s string) int64 { return seconds(s) / 1000 }
