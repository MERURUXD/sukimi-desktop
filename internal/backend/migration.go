package backend

import (
	"context"
	"errors"
	"fmt"
)

// MigrationBook is a title snapshot before or after migration, including the active account's library membership, categories, and chapter state.
type MigrationBook struct {
	ID        int
	Title     string
	InLibrary bool
	SourceID  string
	// An empty SourceName with SourceInstalled false means the source is unavailable and cannot be a destination.
	SourceName      string
	SourceInstalled bool
	// Only ID, Default, and Meta are guaranteed on Categories.
	Categories         []Category
	Unread, Downloaded int
	Chapters           []MigrationChapter
}

// MigrationChapter holds a chapter number (-1 if unknown), the active account's read and bookmark state, and a download flag that may be shared across accounts.
type MigrationChapter struct {
	ID                           int
	Number                       float64
	Read, Bookmarked, Downloaded bool
}

// MigrateOptions controls what to copy. Backends with MigratesAll enabled honor only KeepOld.
type MigrateOptions struct {
	Read, Bookmarks, Tracks bool
	// Categories lists the categories to add to the destination. The UI decides whether to include the shelved category.
	Categories []int
	// KeepOld retains the original library entry and skips deletion. Otherwise, remove it after copying, deleting its downloads first if DeleteDownloads is set.
	KeepOld, DeleteDownloads bool
}

// MigrateStep identifies a migration stage for the progress UI.
type MigrateStep int

const (
	MigrateAddTarget MigrateStep = iota
	MigrateCategories
	MigrateTracks
	MigrateRead
	MigrateBookmarks
	MigrateDeleteDownloads
	MigrateRemoveOld
)

// MigrateResult records how far the migration got, even on error, so the UI can reconcile local state and decide how to retry.
type MigrateResult struct {
	// Attempted indicates the server may have changed; reread to reconcile rather than assuming a failed request made no changes.
	Attempted bool
	// Added is the destination entry newly added to the library, when available.
	Added *Manga
	// PlannedRead and PlannedBookmarks list intended updates; Read and Bookmarked list updates confirmed by the server.
	PlannedRead, Read            []int
	PlannedBookmarks, Bookmarked []int
	// Unread is the destination's unread count after marking chapters.
	Unread  int
	Deleted []Downloaded
	// RemoveAttempted records a removal request; Removed means the server confirmed removal.
	RemoveAttempted, Removed bool
	// TracksAttempted indicates a binding attempt. TracksSkipped means tracking state could not be read, leaving the original bindings untouched.
	TracksAttempted, TracksSkipped bool
	// TrackFailures contains the tracker names for bindings that could not be copied.
	TrackFailures []string
}

// MigrateStepError identifies the migration stage that failed.
type MigrateStepError struct {
	Step MigrateStep
	Err  error
}

func (e *MigrateStepError) Error() string {
	return fmt.Sprintf("migration step %d failed: %v", e.Step, e.Err)
}
func (e *MigrateStepError) Unwrap() error { return e.Err }

// ErrStillDownloading means the original title is downloading or queued with the downloader running; download deletion and library removal were not attempted.
var ErrStillDownloading = errors.New("chapters from the original manga are being downloaded")

// Migration moves a title between sources. Unless MigrationMarks reports that the server transfers entry-level marks itself, the UI copies marks such as Read Later through Meta.
type Migration interface {
	// MigrationBook reads the title and chapters; fromSource first asks the server to refresh them from the source.
	MigrationBook(ctx context.Context, id int, fromSource bool) (MigrationBook, error)
	// Migrate copies the active account's library membership, categories, tracking, read state, and bookmarks from the original to the destination, matching chapters by number.
	// When requested, remove from only after the required copies succeed. Suwayomi reports skipped or failed tracking copies separately. The step callback may run on any goroutine.
	Migrate(ctx context.Context, from, to int, opts MigrateOptions, step func(MigrateStep)) (MigrateResult, error)
	// MigratesAll reports that the server always copies read state, bookmarks, categories, and tracking and never deletes downloads, so the UI does not offer those options.
	MigratesAll() bool
}

// MigrationMarks is optionally implemented by backends whose server can transfer entry-level marks
// (Read Later, Favorite, tags, and NSFW) inside Migrate.
type MigrationMarks interface {
	// ServerMigratesMarks reports whether the connected server transfers entry-level marks itself during Migrate.
	// Return an error if the server capability cannot be determined so migration stops instead of risking mark loss.
	ServerMigratesMarks(ctx context.Context) (bool, error)
}
