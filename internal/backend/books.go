package backend

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// Integer timestamps in these types are Unix seconds; zero means absent.
// IDs are server-assigned. Fetch cover and page paths through Conn.Fetch.

// Kind 区分后端种类。本机快照、缓存按它分开，同一地址换了后端也不会读到另一种的数据。
type Kind string

const (
	Suwayomi Kind = "suwayomi"
	Shiki    Kind = "shiki"
)

// MangaStatus 用 Mihon 的编号（Shiki 原样给，Suwayomi 的枚举由它的实现换算）。
type MangaStatus int

const (
	StatusUnknown MangaStatus = iota
	StatusOngoing
	StatusCompleted
	StatusLicensed
	StatusPublishingFinished
	StatusCancelled
	StatusOnHiatus
)

// Category 是当前用户的分类。Default 是服务端的默认分类（不属于任何分类的作品在这里）。
type Category struct {
	ID      int               `json:"id"`
	Name    string            `json:"name"`
	Default bool              `json:"default,omitempty"`
	Meta    map[string]string `json:"meta,omitempty"`
}

// Manga describes a single source entry. Entries outside the library have
// InLibrary false and no categories or added time. Only category ID and
// Meta are guaranteed here. See WorkLibraryEntry for grouped cards.
type Manga struct {
	ID     int         `json:"id"`
	Title  string      `json:"title"`
	Author string      `json:"author,omitempty"`
	Artist string      `json:"artist,omitempty"`
	Genre  []string    `json:"genre,omitempty"`
	Status MangaStatus `json:"status,omitempty"`
	// SourceID is a decimal string because Suwayomi IDs can exceed 2^53.
	SourceID   string `json:"sourceId,omitempty"`
	SourceName string `json:"sourceName,omitempty"`
	Cover      string `json:"cover,omitempty"`
	// CoverVersion 变了说明封面可能换了，本机封面缓存以它为版本号。
	CoverVersion string     `json:"coverVersion,omitempty"`
	InLibrary    bool       `json:"inLibrary,omitempty"`
	AddedAt      int64      `json:"addedAt,omitempty"`
	Categories   []Category `json:"categories,omitempty"`
	Chapters     int        `json:"chapters,omitempty"`
	Unread       int        `json:"unread,omitempty"`
	Downloaded   int        `json:"downloaded,omitempty"`
	// LastRead requires a reading timestamp; EverRead also counts chapters
	// that were marked read without one.
	LastRead *ReadChapter `json:"lastRead,omitempty"`
	EverRead bool         `json:"everRead,omitempty"`
	// LatestFetchedAt 是最新一话首次抓到的时间，LatestUploadedAt 是源给的最新发布时间。
	LatestFetchedAt  int64 `json:"latestFetchedAt,omitempty"`
	LatestUploadedAt int64 `json:"latestUploadedAt,omitempty"`
}

type ReadChapter struct {
	Name     string `json:"name"`
	ReadAt   int64  `json:"readAt,omitempty"`
	HiddenAt int64  `json:"hiddenAt,omitempty"`
}

type Library struct {
	AdultSources map[string]bool `json:"adultSources"`
	Categories   []Category      `json:"categories"` // 按用户排的顺序
	Manga        []Manga         `json:"manga"`
}

// MangaDetail 是一部作品的详情与它的全部章节（按源的顺序）。
type MangaDetail struct {
	ID          int         `json:"id"`
	Title       string      `json:"title"`
	Author      string      `json:"author,omitempty"`
	Artist      string      `json:"artist,omitempty"`
	Description string      `json:"description,omitempty"`
	Genre       []string    `json:"genre,omitempty"`
	Status      MangaStatus `json:"status,omitempty"`
	SourceID    string      `json:"sourceId,omitempty"`
	SourceName  string      `json:"sourceName,omitempty"`
	// WebURL 是作品在站点上的网页，可在浏览器打开；源没给时为空。
	WebURL string `json:"webUrl,omitempty"`
	// LastReadChapter 是最近读的一话的 ID，0 为没有。
	LastReadChapter int       `json:"lastReadChapter,omitempty"`
	Chapters        []Chapter `json:"chapters"`
	// PageBookmarksUnknown means bookmarks exist but the account lookup failed.
	// Do not write back the lists in this response; they are not trustworthy.
	PageBookmarksUnknown bool `json:"pageBookmarksUnknown,omitempty"`
}

type Chapter struct {
	ID    int    `json:"id"`
	Order int    `json:"order"`
	Name  string `json:"name"`
	// Number is a position hint, not a chapter identity. -1 means unknown;
	// Suwayomi details do not fetch it, and Shiki can interpolate it between
	// adjacent chapters when the source does not supply a chapter number.
	Number float64 `json:"number,omitempty"`
	// FetchedAt 是首次抓到这一话的时间，只有更新列表里有。
	FetchedAt  int64  `json:"fetchedAt,omitempty"`
	Scanlator  string `json:"scanlator,omitempty"`
	UploadedAt int64  `json:"uploadedAt,omitempty"`
	Pages      int    `json:"pages,omitempty"` // 服务端还没数过时为 0
	// HiddenAt is the account's history cutoff for this chapter. A reading
	// timestamp at or before it is hidden. Zero means no cutoff.
	HiddenAt int64 `json:"hiddenAt,omitempty"`
	// PageBookmarks are this account's zero-based page indices in ascending
	// order. Only a details response supplies them.
	PageBookmarks []int `json:"pageBookmarks,omitempty"`
	// Missing indicates a chapter no longer listed by its source. Only Shiki
	// details distinguish such chapters.
	Missing bool `json:"missing,omitempty"`
	ChapterState
}

// ChapterState 是当前用户在一话上的状态。LastPage 从 0 起。
type ChapterState struct {
	Read       bool  `json:"read,omitempty"`
	Bookmarked bool  `json:"bookmarked,omitempty"`
	Downloaded bool  `json:"downloaded,omitempty"`
	LastPage   int   `json:"lastPage,omitempty"`
	LastReadAt int64 `json:"lastReadAt,omitempty"`
}

// ChapterOf 是批量读状态时的一话，状态只保证 Read 与 LastPage。Number 是话号，-1 为不知道。
type ChapterOf struct {
	ID, Manga int
	Number    float64
	ChapterState
}

// Progress records one chapter's reading position. Read=false leaves the
// chapter's read flag unchanged; use MarkChapters to mark it unread. At is
// the reading time. Shiki needs a nonzero value to record the read in
// history and stats; Suwayomi timestamps the write itself.
type Progress struct {
	Chapter, Page int
	Read          bool
	At            int64
}

// Unread 是写完之后一部作品的未读数。
type Unread struct {
	Manga, Count int
}

// MangaCategories 是改完分类后一部作品所在的分类（只保证 ID 与 Meta）。
type MangaCategories struct {
	Manga      int
	Categories []Category
}

// Books handles per-source library entries, details, and reading state.
// When a write returns updated state, the adapter may have to fetch it
// separately. A readback failure does not imply the mutation rolled back.
type Books interface {
	Library(ctx context.Context) (Library, error)
	// MangaDetail 取详情；fromSource 为真时先让服务端从源刷新作品与章节。
	MangaDetail(ctx context.Context, id int, fromSource bool) (MangaDetail, error)
	// ChapterPages 返回各页的服务端路径（从第 0 页起）。
	ChapterPages(ctx context.Context, chapter int) ([]string, error)
	SaveProgress(ctx context.Context, p Progress) (Unread, error)
	// MarkChapters changes read flags without setting a reading timestamp.
	// Marking unread also resets the page to zero.
	MarkChapters(ctx context.Context, ids []int, read bool) ([]Unread, error)
	// ChaptersOf 读几部作品全部章节的状态。
	ChaptersOf(ctx context.Context, manga []int) ([]ChapterOf, error)
	AddToLibrary(ctx context.Context, id int) (Manga, error)
	RemoveFromLibrary(ctx context.Context, ids []int) error
	// ChangeCategories applies the category additions and removals in one
	// batch to the selected source entries, not to work groups.
	ChangeCategories(ctx context.Context, manga, add, remove []int) ([]MangaCategories, error)
	// SetBookmarks adds or removes chapter bookmarks. An incomplete
	// acknowledgment yields ErrBookmarkUnconfirmed.
	SetBookmarks(ctx context.Context, ids []int, bookmarked bool) error
	// SetPageBookmarks replaces the current account's entire page bookmark
	// list for a chapter. An unconfirmed write yields ErrBookmarkUnconfirmed.
	SetPageBookmarks(ctx context.Context, chapter int, pages []int) error
}

var (
	// ErrAccountUnknown means the response did not identify the current
	// account. Do not write account-scoped data in that case. Transport or
	// timeout errors during lookup remain distinct.
	ErrAccountUnknown      = errors.New("还没取得当前账号")
	ErrBookmarkUnconfirmed = errors.New("服务端没有确认书签已保存")
)

// PageBookmarksKey is the base chapter metadata key. Suwayomi chapter
// metadata is shared, so its adapter appends the account ID. Shiki already
// scopes metadata by account and uses this key unchanged.
const PageBookmarksKey = "sukimi.pageBookmarks"

// ParsePageBookmarks 读页书签的值：逗号分隔的页号（从 0 起），同网页版容忍空格、重复与混进来的非数字。
func ParsePageBookmarks(value string) []int {
	var pages []int
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" || strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			continue
		}
		if page, err := strconv.Atoi(part); err == nil && !slices.Contains(pages, page) {
			pages = append(pages, page)
		}
	}
	slices.Sort(pages)
	return pages
}

// FormatPageBookmarks 是 ParsePageBookmarks 的反向，页号须已升序去重。
func FormatPageBookmarks(pages []int) string {
	values := make([]string, len(pages))
	for i, page := range pages {
		values[i] = strconv.Itoa(page)
	}
	return strings.Join(values, ",")
}
