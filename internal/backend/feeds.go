package backend

import "context"

// Read pairs a chapter from reading history with its manga, populated only with fields available in the list response.
type Read struct {
	Chapter Chapter
	Manga   Manga
	// FirstUnread gives the manga's first unread chapter, when supplied by RecentReads.
	FirstUnread *Chapter
}

// ReadsQuery pages through history from newest to oldest by read time. An empty Cursor starts at the beginning.
type ReadsQuery struct {
	Cursor string
	Limit  int
	// A positive Since is an inclusive lower bound on read time. In this mode only the manga ID is guaranteed.
	Since int64
}

// Page holds one list page. An empty Next means the end; Total covers the full list or is -1 when unknown.
type Page[T any] struct {
	Items []T
	Next  string
	Total int
}

// Update pairs a newly fetched library chapter with its manga. When AddedAt is provided, the UI uses it to omit chapters fetched with the library addition.
type Update struct {
	Chapter Chapter
	Manga   Manga
}

// UpdatesQuery pages through newly fetched library chapters, newest first. A positive Since is an inclusive lower bound on fetch time.
type UpdatesQuery struct {
	Cursor string
	Limit  int
	Since  int64
}

// RecentReadsLimit caps RecentReads; the Suwayomi query uses the same first value.
const RecentReadsLimit = 150

// UpdateJob reports library update progress. Done and Total count manga entries, not chapters.
type UpdateJob struct {
	Running     bool
	Done, Total int
}

// Feeds serves the History, Updates, and Home lists and manages library update checks.
type Feeds interface {
	// CurrentUser returns the current account ID. Do not assume account 0
	// when lookup fails; an unauthenticated server may not identify a user.
	CurrentUser(ctx context.Context) (int, error)
	// HideHistory removes records for the given chapters from this account's
	// history. Suwayomi stores at as a cutoff; Shiki clears the reading
	// timestamps and ignores at. Neither marks the chapters unread.
	// If Suwayomi's account response lacks an ID, it returns
	// ErrAccountUnknown without writing.
	HideHistory(ctx context.Context, chapters []int, at int64) error
	History(ctx context.Context, q ReadsQuery) (Page[Read], error)
	// RecentReads serves up to RecentReadsLimit recently read chapters for Home, with unread counts and first unread chapters when available.
	RecentReads(ctx context.Context) ([]Read, error)
	Updates(ctx context.Context, q UpdatesQuery) (Page[Update], error)
	// MangaSummaries looks up summaries by manga ID and omits IDs it cannot find.
	MangaSummaries(ctx context.Context, ids []int) ([]Manga, error)
	UpdateStatus(ctx context.Context) (UpdateJob, error)
	UpdateLibrary(ctx context.Context) (UpdateJob, error)
	// LastUpdate reports when the library was last checked for updates, or zero if unknown.
	LastUpdate(ctx context.Context) (int64, error)
	// Watch subscribes until ctx is canceled and reconnects on transport
	// loss. Implementations may stop after losing authentication.
	// Callbacks run in the background and must not block.
	Watch(ctx context.Context, w Watcher)
}

// Watcher holds callbacks for Feeds.Watch.
type Watcher struct {
	// Live reports whether the push connection is up.
	Live func(up bool)
	// Job reports library update progress.
	Job func(UpdateJob)
	// Changed invalidates data after local or remote changes. A reconnect
	// invalidates everything because events may have been missed. Backends
	// without change events, such as Suwayomi, do not call it.
	Changed func(Change)
	// Loaded reports whether data has already been read. Changes made between
	// that read and the first connection were not pushed, so such a connection
	// invalidates everything like a reconnect. It is optional and is called
	// from the watching goroutine.
	Loaded func() bool
	// Reconnect asks Watch to drop the current stream and reconnect immediately
	// without backoff, e.g. after system wake when a TCP socket may be half-open.
	// It is optional: backends with their own heartbeat (such as Suwayomi) may
	// ignore it. Producers should send non-blockingly on a buffered channel and
	// must not close it, since every receive triggers an immediate reconnect.
	Reconnect <-chan struct{}
}

// Change is an invalidation event; several categories can be present at once.
type Change struct {
	// Library invalidates library entries or categories, including default-category settings.
	Library bool
	// Downloads invalidates saved-file membership, independently of transfer progress.
	Downloads bool
	// Manga lists entries whose details, chapters, read state, history, or tracking changed. AllManga means the affected IDs are unknown.
	Manga    []int
	AllManga bool
	// Meta invalidates metadata such as work marks and page bookmarks.
	Meta bool
	// Settings invalidates the current account's preferences.
	Settings bool
	// Trackers indicates tracker sign-in, sign-out, or token expiry.
	Trackers bool
	// Sources indicates changes to extensions, sources, or source settings. Reload the source and extension lists.
	Sources bool
}

func (c Change) IsZero() bool {
	return !c.Library && !c.Downloads && !c.AllManga && len(c.Manga) == 0 && !c.Meta && !c.Settings && !c.Trackers && !c.Sources
}

// ChangedAll means any data may have changed.
var ChangedAll = Change{Library: true, Downloads: true, AllManga: true, Meta: true, Settings: true, Trackers: true, Sources: true}
