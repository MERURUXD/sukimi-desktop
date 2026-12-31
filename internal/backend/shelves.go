package backend

import (
	"context"
	"errors"
)

// ErrShelfConflict reports that a shelf changed on the server since the
// caller read its Revision. Reload the shelf before retrying. This error is
// distinct from ErrRejected, which reports invalid shelf definitions or rules.
var ErrShelfConflict = errors.New("shelf revision conflict")

// SmartShelves manages account-local smart shelves and their evaluated library
// membership. Call SmartShelvesSupported to check the server version;
// implementing this interface does not imply server support.
//
// Smart shelves are completely distinct from Categories. Editing or deleting a
// smart shelf never modifies ordinary categories or library favorites.
type SmartShelves interface {
	// SetSmartShelfOverrides (Shiki API 21+) applies a mode to entire works.
	// On the NSFW system shelf this sets or clears the NSFW mark.
	SetSmartShelfOverrides(ctx context.Context, id int64, mangaIDs []int, mode string) error
	SmartShelvesSupported(ctx context.Context) (bool, error)
	// SmartShelves returns all shelf definitions sorted by Position (with ID as
	// tiebreaker) along with their evaluated library membership. Refresh after
	// library membership changes.
	SmartShelves(ctx context.Context) ([]SmartShelfResult, error)
	// CreateSmartShelf creates a new shelf definition and returns the stored
	// shelf with its assigned ID and initial Revision.
	CreateSmartShelf(ctx context.Context, def SmartShelfDefinition) (SmartShelf, error)
	// UpdateSmartShelf replaces the entire shelf definition when Revision matches
	// the server's current revision, returning ErrShelfConflict otherwise.
	UpdateSmartShelf(ctx context.Context, id, revision int64, def SmartShelfDefinition) (SmartShelf, error)
	// DeleteSmartShelf removes the shelf when Revision matches the server's
	// current revision, returning ErrShelfConflict otherwise. Ordinary
	// categories and favorites are unaffected.
	DeleteSmartShelf(ctx context.Context, id, revision int64) error
	// ReorderSmartShelves updates shelf positions from the provided ID, Revision,
	// and target Position values.
	//
	// Shiki has no atomic batch reorder endpoint: updating Position replaces the
	// full definition one shelf at a time. Implementations validate every target
	// exists and matches Revision before mutating, returning ErrShelfConflict
	// without writing if any revision is stale, and update only shelves whose
	// Position actually changed. If a later write fails mid-sequence, the
	// completed updates are returned alongside the error (except on session
	// invalidation). Callers must reload SmartShelves after any error.
	ReorderSmartShelves(ctx context.Context, items []SmartShelfOrder) ([]SmartShelf, error)
}

// SmartShelfRule defines one condition in a SmartShelfDefinition.
//
// Known operators and fields:
//   - "is" / "isNot" for boolean flags ("started", "favorite", "later", "nsfw"),
//     positive IDs ("category", "source"), and text ("author", "genre", "tag").
//     Note that "source" IDs travel as int64 in Number on the Shiki wire format
//     rather than as string SourceID values.
//   - "eq" / "gte" / "lte" for counts ("unread", "downloaded",
//     "downloadedUnread"), elapsed 24-hour periods ("lastReadDays",
//     "updatedDays"), and client-only "estimatedMinutes" using Number.
//
// Unknown observations never equal zero. Unknown future Field or Op values are
// preserved verbatim without being dropped.
type SmartShelfRule struct {
	Field  string
	Op     string
	Number int64
	Text   string
}

// SmartShelfDefinition describes the complete definition of a smart shelf.
// Match is "all" or "any". Position sorts ascending with ID as tiebreaker.
// A nil Policy keeps existing settings. A non-nil map replaces them.
type SmartShelfDefinition struct {
	Icon     string
	Policy   map[string]bool
	Name     string
	Position int
	Match    string
	Rules    []SmartShelfRule
}

// SmartShelf is a stored smart shelf definition with its server-assigned ID,
// optimistic concurrency Revision, and optional BackgroundBlock reason.
//
// A nonempty BackgroundBlock disables automatic downloads for the entire shelf,
// even when another branch of an "any" shelf would match. Known Shiki values:
//   - "missingCategory": a referenced category no longer exists
//   - "invalidRule": the stored definition or a rule is invalid
//   - "clientOnly": the shelf uses a client-only field such as "estimatedMinutes"
//   - "downloadDependent": the shelf depends on download state ("downloaded" or "downloadedUnread")
//
// Unknown future BackgroundBlock values are preserved verbatim.
type SmartShelf struct {
	ID       int64
	Revision int64
	SmartShelfDefinition
	// System is "nsfw" for the built-in shelf. Only name, icon, position
	// and policy are editable on system shelves.
	System          string
	BackgroundBlock string
}

// SmartShelfResult pairs a SmartShelf definition with its evaluated membership
// from the current account snapshot. Matched and Unknown contain primary manga
// IDs corresponding to LibraryWorks cards. Unknown entries are never confirmed
// matches.
type SmartShelfResult struct {
	SmartShelf
	Matched []int
	Unknown []int
	// A nil slice means the server did not distinguish unavailable
	// downloads from the other reasons a card can be undecided.
	UnverifiedDownloads []int
	// Included and Excluded are explicit overrides of rule membership.
	Included, Excluded []int
}

// SmartShelfPreviews evaluates conditions that are not saved yet.
type SmartShelfPreviews interface {
	SmartShelfPreviewSupported(ctx context.Context) (bool, error)
	// PreviewSmartShelf returns what the shelf would hold with these conditions.
	// id applies that shelf's overrides; zero stands for a new shelf.
	PreviewSmartShelf(ctx context.Context, id int64, match string, rules []SmartShelfRule) (SmartShelfPreview, error)
}

// DeviceSmartShelves evaluates download conditions with complete copies from
// the current account and instance. Chapter IDs belong to one read only.
type DeviceSmartShelves interface {
	// SmartShelfDeviceLimit returns zero if the server cannot use device copies.
	SmartShelfDeviceLimit(ctx context.Context) (int, error)
	SmartShelvesForDevice(ctx context.Context, chapterIDs []int) ([]SmartShelfResult, error)
	PreviewSmartShelfForDevice(ctx context.Context, id int64, match string, rules []SmartShelfRule, chapterIDs []int) (SmartShelfPreview, error)
}

// SmartShelfPreview holds primary manga IDs like SmartShelfResult, and one
// entry in Rules for each condition, in the order sent.
type SmartShelfPreview struct {
	Matched, Unknown    []int
	UnverifiedDownloads []int
	Rules               []SmartShelfRulePreview
}

// SmartShelfRulePreview counts the works that meet one condition alone.
type SmartShelfRulePreview struct {
	Matched int
	Unknown int
	// Without counts the works on the shelf if this condition were removed.
	// It is -1 for the only condition.
	Without int
	// Missing means the condition names a shelf that no longer exists.
	Missing bool
}

// SmartShelfOrder identifies a shelf, its observed Revision, and its desired
// Position for ReorderSmartShelves.
type SmartShelfOrder struct {
	ID       int64
	Revision int64
	Position int
}

// Modes for SetSmartShelfOverrides. Clear restores rule evaluation.
const (
	ShelfOverrideInclude = "include"
	ShelfOverrideExclude = "exclude"
	ShelfOverrideClear   = "clear"
)

// Policy keys accepted by both manual and smart shelves.
const (
	ShelfPolicyUpdateNotification = "updateNotification"
	ShelfPolicyShowOnHome         = "showOnHome"
	ShelfPolicyBlurCovers         = "blurCovers"
	ShelfPolicyHideFromHome       = "hideFromHome"
	ShelfPolicyQuickButton        = "quickButton"
	ShelfPolicyPinFirst           = "pinFirst"
)

// Only manual shelves accept these keys. AllowOutsideLibrary mirrors the
// category field and is unchanged when omitted from both places.
const (
	ShelfPolicyRemoveAfterRead     = "removeAfterRead"
	ShelfPolicyAllowOutsideLibrary = "allowOutsideLibrary"
)
