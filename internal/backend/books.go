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

// Kind identifies the backend. Local snapshots and caches are separated by kind, even if the same address later serves another backend.
type Kind string

const (
	Suwayomi Kind = "suwayomi"
	Shiki    Kind = "shiki"
)

// MangaStatus follows Mihon's numeric values. Shiki returns them directly; the Suwayomi adapter converts its enum.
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

// Category is a category for the active user. Default represents uncategorized library entries.
type Category struct {
	ID      int               `json:"id"`
	Name    string            `json:"name"`
	Default bool              `json:"default,omitempty"`
	Meta    map[string]string `json:"meta,omitempty"`
	// Preset is the stable key of a deletable Shiki default shelf
	// (PresetFavorite, PresetLater or PresetDiscarded), independent of Name.
	Preset string `json:"preset,omitempty"`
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
	// A change to CoverVersion can indicate a new cover; the local cover cache uses it as the version key.
	CoverVersion string     `json:"coverVersion,omitempty"`
	InLibrary    bool       `json:"inLibrary,omitempty"`
	AddedAt      int64      `json:"addedAt,omitempty"`
	Categories   []Category `json:"categories,omitempty"`
	Chapters     int        `json:"chapters,omitempty"`
	Unread       int        `json:"unread,omitempty"`
	Downloaded   int        `json:"downloaded,omitempty"`
	// LastRead requires a reading timestamp. EverRead also covers read flags
	// and saved page positions without a timestamp.
	LastRead *ReadChapter `json:"lastRead,omitempty"`
	EverRead bool         `json:"everRead,omitempty"`
	// LatestFetchedAt is when the latest fetched chapter was first seen; LatestUploadedAt is the latest release time reported by the source.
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
	Categories   []Category      `json:"categories"` // In the user's chosen order.
	Manga        []Manga         `json:"manga"`
	// Shelves defines the categories above on servers with shelf support, and is
	// nil otherwise. Snapshots on disk leave it out.
	Shelves []CategoryDetail `json:"-"`
}

// MangaDetail holds one source entry's details and full chapter list in forward reading order, oldest first in the source's ordering.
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
	Local       bool        `json:"local,omitempty"` // Managed originals are not server download jobs.
	// WebURL opens the title's page in a browser. It is empty if the source omitted it.
	WebURL string `json:"webUrl,omitempty"`
	// LastReadChapter is the most recently read chapter ID, or zero if absent.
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
	// FetchedAt is when the chapter was first fetched; only update feeds populate it.
	FetchedAt  int64  `json:"fetchedAt,omitempty"`
	Scanlator  string `json:"scanlator,omitempty"`
	UploadedAt int64  `json:"uploadedAt,omitempty"`
	Pages      int    `json:"pages,omitempty"` // Zero if the server has not counted pages.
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

// ChapterState is the active user's state for a chapter. LastPage is zero-based.
type ChapterState struct {
	Read       bool  `json:"read,omitempty"`
	Bookmarked bool  `json:"bookmarked,omitempty"`
	Downloaded bool  `json:"downloaded,omitempty"`
	LastPage   int   `json:"lastPage,omitempty"`
	LastReadAt int64 `json:"lastReadAt,omitempty"`
}

// ChapterOf is a row in a batch chapter-state read. Only Read and LastPage are guaranteed; Number is the chapter number, or -1 if unknown.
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

// Unread is a title's unread count after a write.
type Unread struct {
	Manga, Count int
}

// MangaCategories holds the title's categories after an edit; only category ID and Meta are guaranteed.
type MangaCategories struct {
	Manga      int
	Categories []Category
}

// Books handles per-source library entries, details, and reading state.
// When a write returns updated state, the adapter may have to fetch it
// separately. A readback failure does not imply the mutation rolled back.
type Books interface {
	Library(ctx context.Context) (Library, error)
	// MangaDetail reads details; fromSource asks the server to refresh the title and chapters from the source first.
	MangaDetail(ctx context.Context, id int, fromSource bool) (MangaDetail, error)
	// ChapterPages returns server paths in page order, starting at index zero.
	ChapterPages(ctx context.Context, chapter int) ([]string, error)
	SaveProgress(ctx context.Context, p Progress) (Unread, error)
	// MarkChapters changes read flags without setting a reading timestamp.
	// Marking unread also resets the page to zero.
	MarkChapters(ctx context.Context, ids []int, read bool) ([]Unread, error)
	// ChaptersOf reads chapter state for the requested source entries. The adapter may exclude chapters no longer listed by their source.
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
	ErrAccountUnknown      = errors.New("current account has not been identified")
	ErrBookmarkUnconfirmed = errors.New("server did not confirm saving bookmarks")
)

// PageBookmarksKey is the base chapter metadata key. Suwayomi chapter
// metadata is shared, so its adapter appends the account ID. Shiki already
// scopes metadata by account and uses this key unchanged.
const PageBookmarksKey = "sukimi.pageBookmarks"

// ParsePageBookmarks parses comma-separated zero-based page indices. Like the web client, it tolerates whitespace, duplicates, and invalid tokens.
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

// FormatPageBookmarks encodes the inverse representation. Supply sorted, unique page indices.
func FormatPageBookmarks(pages []int) string {
	values := make([]string, len(pages))
	for i, page := range pages {
		values[i] = strconv.Itoa(page)
	}
	return strings.Join(values, ",")
}
