package backend

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// 领域类型里的时间一律是 Unix 秒，0 表示没有；ID 是服务端给的整数（Shiki 是 int64，amd64 上的 int 装得下）。
// 封面、页图这类文件只给不透明的服务端路径，经 Conn.Fetch 取。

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

// Manga 是书库条目，也是按 ID 查到的作品摘要（不在书库的 InLibrary 为假、没有分类与加入时间）。
// Categories 只保证 ID 与 Meta。
type Manga struct {
	ID     int         `json:"id"`
	Title  string      `json:"title"`
	Author string      `json:"author,omitempty"`
	Artist string      `json:"artist,omitempty"`
	Genre  []string    `json:"genre,omitempty"`
	Status MangaStatus `json:"status,omitempty"`
	// SourceID 按十进制字符串传：Suwayomi 的源 ID 超出 2^53。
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
	// LastRead 是最近读的一话（按阅读时间），没有阅读时间的已读不算；EverRead 连只有已读标记的也算。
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
	// PageBookmarksUnknown：有人记过页书签却查不到当前账号，各话的 PageBookmarks 不可信，不能按它改写。
	PageBookmarksUnknown bool `json:"pageBookmarksUnknown,omitempty"`
}

type Chapter struct {
	ID    int    `json:"id"`
	Order int    `json:"order"`
	Name  string `json:"name"`
	// Number 是服务端认出的话号，-1 为不知道（Suwayomi 的详情不取）。Shiki 会给没号的话插一个相邻两话之间的值，
	// 所以只能当位置提示，不能当这一话的身份。
	Number float64 `json:"number,omitempty"`
	// FetchedAt 是首次抓到这一话的时间，只有更新列表里有。
	FetchedAt  int64  `json:"fetchedAt,omitempty"`
	Scanlator  string `json:"scanlator,omitempty"`
	UploadedAt int64  `json:"uploadedAt,omitempty"`
	Pages      int    `json:"pages,omitempty"` // 服务端还没数过时为 0
	// HiddenAt 是当前账号把这一话移出历史的时刻：阅读时间不晚于它的记录不显示，0 为没移过。
	HiddenAt int64 `json:"hiddenAt,omitempty"`
	// PageBookmarks 是当前账号在这一话上的页书签（从第 0 页起，升序），只有详情里有。
	PageBookmarks []int `json:"pageBookmarks,omitempty"`
	// Missing 是图源上已经没有这一话（只有 Shiki 区分），只有详情里有。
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

// Progress 是一次阅读进度。At 是读的时间：服务端据此记历史与统计（Shiki 不带就不记）。
// Read 为假时不改已读：没读完不会把读过的话改回未读。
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

// Books 是书库、详情与阅读。写操作返回界面要更新的写后状态：服务端不回显时由实现另查。
type Books interface {
	Library(ctx context.Context) (Library, error)
	// MangaDetail 取详情；fromSource 为真时先让服务端从源刷新作品与章节。
	MangaDetail(ctx context.Context, id int, fromSource bool) (MangaDetail, error)
	// ChapterPages 返回各页的服务端路径（从第 0 页起）。
	ChapterPages(ctx context.Context, chapter int) ([]string, error)
	SaveProgress(ctx context.Context, p Progress) (Unread, error)
	// MarkChapters 标已读或未读，不记阅读时间；标未读同时把读到的页清零。
	MarkChapters(ctx context.Context, ids []int, read bool) ([]Unread, error)
	// ChaptersOf 读几部作品全部章节的状态。
	ChaptersOf(ctx context.Context, manga []int) ([]ChapterOf, error)
	AddToLibrary(ctx context.Context, id int) (Manga, error)
	RemoveFromLibrary(ctx context.Context, ids []int) error
	// ChangeCategories 把几部作品加进 add、移出 remove 里的分类，全有或全无。
	ChangeCategories(ctx context.Context, manga, add, remove []int) ([]MangaCategories, error)
	// SetBookmarks 给几话加上或去掉章节书签，服务端没确认全部时报 ErrBookmarkUnconfirmed。
	SetBookmarks(ctx context.Context, ids []int, bookmarked bool) error
	// SetPageBookmarks 整份覆盖当前账号在一话上的页书签，服务端没确认时报 ErrBookmarkUnconfirmed。
	SetPageBookmarks(ctx context.Context, chapter int, pages []int) error
}

var (
	// ErrAccountUnknown：服务端答了却没有当前账号，按账号存的东西（页书签、历史移除）不能写。
	// 账号查询本身失败（断网、超时）时报原来的错。
	ErrAccountUnknown      = errors.New("还没取得当前账号")
	ErrBookmarkUnconfirmed = errors.New("服务端没有确认书签已保存")
)

// PageBookmarksKey 是页书签的章节元数据键。Suwayomi 的章节元数据各账号共用，它的实现在键尾拼上账号号；
// Shiki 的元数据本来就按用户分，原样用这个键。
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
