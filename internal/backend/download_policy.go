package backend

import "context"

// MaxDownloadAhead is the maximum number of successor chapters accepted in one
// read-ahead window request.
const MaxDownloadAhead = 50

// DownloadPolicy is an optional capability for server-side automatic download
// scoping, explicit retention of shared downloads, and client-triggered
// read-ahead windows (Shiki API level 16 or newer).
//
// Policy layers are distinct:
//   - Server-executed policy (AutoDownload in AccountSettings, plus Favorites,
//     ShelfID, DefaultCategory, and per-category Inclusion here) chooses which
//     new chapters the server queues after a library or manga refresh.
//   - Client-triggered read-ahead (SetDownloadAhead) replaces the account's
//     transient window of upcoming chapters to download ahead of reading.
//   - Explicit retention (KeepDownloads) protects shared server downloads from
//     automatic cleanup (such as DeleteAfterRead); admin deletion still removes
//     them.
//   - Local offline copies (internal/offline) and transient image caches are
//     managed strictly on the client and are unaffected by this interface.
//
// Precedence: an explicit InclusionExclude on a manga's category (or on
// DefaultCategory when the manga has no categories) ALWAYS takes precedence
// over Favorites, ShelfID, InclusionInclude, and read-ahead (SetDownloadAhead).
//
// Sharing: download scope settings share /api/v1/me/settings (Change.Settings)
// with AccountSettings, and per-category download inclusion shares categories
// with Categories.
type DownloadPolicy interface {
	// DownloadPolicySupported reports whether the connected server supports
	// download policy, explicit retention, and read-ahead windows.
	DownloadPolicySupported(ctx context.Context) (bool, error)
	// DownloadScope returns the account's automatic download scope across
	// favorites, smart shelf, default category, and non-default categories.
	DownloadScope(ctx context.Context) (DownloadScope, error)
	// SetDownloadScope updates only non-nil patch fields and returns the
	// resulting scope. ShelfID must be >= 0 (0 disables); Shiki validates only
	// the sign, so callers should check SmartShelf.BackgroundBlock before
	// selecting a shelf.
	SetDownloadScope(ctx context.Context, patch DownloadScopePatch) (DownloadScope, error)
	// SetCategoryDownload sets automatic download inclusion for categoryID.
	// Use 0 for the default category (manga in no category). Returns
	// ErrIncomplete if the server does not confirm the written value.
	SetCategoryDownload(ctx context.Context, categoryID int, include Inclusion) error
	// KeepDownloads enqueues chapters with explicit retention, protecting
	// shared downloads (including already queued or finished ones) from
	// automatic cleanup. Empty input is a no-op returning (0, nil). On Shiki,
	// requests are chunked by api.MaxBatch; if a later batch fails, the count
	// accumulated from completed batches is returned alongside the error
	// (matching DeleteDownloads).
	KeepDownloads(ctx context.Context, chapters []int) (int, error)
	// SetDownloadAhead replaces the account's current read-ahead window with up
	// to MaxDownloadAhead successor chapters of anchor in reading order. An
	// empty chapters slice clears the window; its anchor is the open chapter,
	// whose running download the server may finish, or 0 when none is open. A
	// non-empty slice requires anchor > 0.
	SetDownloadAhead(ctx context.Context, anchor int, chapters []int) (DownloadWindow, error)
}

// DownloadScope describes which library manga are eligible for server-executed
// automatic downloads. When Favorites, ShelfID, or any category (including
// DefaultCategory) is set to InclusionInclude, only matching manga qualify;
// explicit InclusionExclude always wins over every inclusion rule.
type DownloadScope struct {
	Favorites       bool
	ShelfID         int64 // 0 disables smart-shelf scoping.
	DefaultCategory Inclusion
	// Categories maps each non-default category ID to its download inclusion.
	Categories map[int]Inclusion
}

// DownloadScopePatch updates only non-nil fields of the account's automatic
// download scope.
type DownloadScopePatch struct {
	Favorites       *bool
	ShelfID         *int64
	DefaultCategory *Inclusion
}

// DownloadWindow is the server's response to SetDownloadAhead.
type DownloadWindow struct {
	// Queued counts only newly queued download jobs.
	Queued int
	// Chapters maps 1:1 to the requested chapters with the concrete edition
	// ID to open for each. A 0 entry means that chapter is unavailable. An
	// empty slice means the title is excluded or the window was cleared.
	Chapters []int
}
