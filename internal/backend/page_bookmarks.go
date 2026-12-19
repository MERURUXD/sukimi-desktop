package backend

import (
	"context"
	"time"
)

// PageBookmarks lists the current account's saved pages across works, newest
// first. Call PageBookmarksSupported to check the server API level; older
// servers return ErrNotSupported.
//
// Writes reuse the existing Books.SetPageBookmarks / PageBookmarksKey chapter
// metadata path. NEVER overwrite a chapter's full bookmark set with a partial
// gallery page returned by this interface.
//
// The response omits cover paths and original images; callers batch-fetch
// MangaSummaries if thumbnails are needed. Original images stay outside the
// API. Callers MUST apply privacy-hidden work filtering before showing titles
// or previews.
type PageBookmarks interface {
	// PageBookmarksSupported reports whether the server supports cross-work
	// page bookmark queries (Shiki API level 14 or newer).
	PageBookmarksSupported(ctx context.Context) (bool, error)
	// PageBookmarks returns one cursor page of saved pages matching q.
	// Total is -1. Server privacy or hidden-source filters may skip an entire
	// database page and yield len(Items) == 0 with a non-empty Next cursor;
	// callers MUST stop only when Next == "".
	PageBookmarks(ctx context.Context, q PageBookmarkQuery) (Page[PageBookmark], error)
}

// PageBookmarkQuery filters and pages through cross-work page bookmarks.
// Optional WorkID and MangaID filters intersect; zero omits a filter.
// Limit zero uses the server default. Keep filters unchanged when passing
// Next back as Cursor.
type PageBookmarkQuery struct {
	WorkID  int64
	MangaID int
	Cursor  string
	Limit   int
}

// PageBookmark locates a saved page on its original edition, including for
// missing chapters and unavailable sources.
type PageBookmark struct {
	// WorkID is zero for a standalone manga that does not belong to a work.
	WorkID         int64
	MangaID        int
	Title          string
	ChapterID      int
	ChapterName    string
	ChapterMissing bool
	// SourceID is a decimal string to preserve IDs larger than 2^53.
	SourceID        string
	SourceName      string
	SourceAvailable bool
	// Page is zero-based.
	Page int
	// CreatedAt is zero for undated legacy bookmarks that predate time tracking.
	CreatedAt time.Time
}
