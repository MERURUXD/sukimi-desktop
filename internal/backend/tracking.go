package backend

import "context"

// Tracker is a tracking service (such as AniList or Bangumi) as seen by the current account.
type Tracker struct {
	ID   int
	Name string
	// Sign in on the server if LoggedIn is false. TokenExpired means the tracker no longer accepts the existing login.
	LoggedIn, TokenExpired bool
	// AuthURL is the sign-in page for TrackerLogins. Pass the resulting redirect URL to LoginTracker.
	// If empty on such a connection, the server has no registered app on the tracker and requires a pasted token.
	AuthURL string
	// Scores lists the scores available in the tracker's own scoring format, lowest first.
	Scores               []string
	Statuses             []TrackStatus
	SupportsPrivate      bool
	SupportsReadingDates bool
	SupportsDeletion     bool
}

type TrackStatus struct {
	Value int
	Name  string
}

// Track links a manga in the current account to an entry on a tracker.
type Track struct {
	ID, MangaID, TrackerID int
	// RemoteID is the tracker entry ID. Keep it as a string: Suwayomi IDs may exceed 53 bits of precision.
	RemoteID        string
	Title, URL      string
	Status          int
	LastChapterRead float64
	TotalChapters   int // Zero if unknown.
	// Score uses the tracker's own scale; DisplayScore is the corresponding label in Tracker.Scores.
	Score        float64
	DisplayScore string
	// StartDate and FinishDate are YYYY-MM-DD calendar dates. Empty means unset.
	StartDate, FinishDate string
	Private               bool
}

// TrackSearchResult is an entry that can be linked. StartDate is preserved as returned by the tracker.
type TrackSearchResult struct {
	RemoteID                                           string
	Title, PublishingType, PublishingStatus, StartDate string
	CoverURL                                           string // On the tracker's public image host; empty if none.
	TotalChapters                                      int    // Zero if unknown.
}

// TrackPatch changes a binding, leaving nil fields unchanged. Score is one of Tracker.Scores.
type TrackPatch struct {
	Status          *int
	LastChapterRead *float64
	Score           *string
	Private         *bool
}

// Tracking exposes trackers and their bindings. Missing or mismatched data in a success response is ErrIncomplete.
// The server does not push progress after reading. The client uses chapter numbers to decide what to push or pull.
type Tracking interface {
	Trackers(ctx context.Context) ([]Tracker, error)
	Tracks(ctx context.Context, manga int) ([]Track, error)
	// TracksOf returns the bindings the server has for the supplied manga, without asking the trackers. With work-level tracking,
	// a manga also has the bindings of its siblings, under its own MangaID. Fields other than the IDs and title may be unset.
	TracksOf(ctx context.Context, manga []int) ([]Track, error)
	// TrackedMangas returns the tracked subset of the supplied manga IDs.
	TrackedMangas(ctx context.Context, manga []int) ([]int, error)
	SearchTracker(ctx context.Context, tracker int, query string) ([]TrackSearchResult, error)
	// BindTrack links a tracker entry. A nil private keeps the privacy setting on the tracker.
	// Suwayomi requires that SearchTracker has returned this remoteID in the current session.
	BindTrack(ctx context.Context, manga, tracker int, remoteID string, private *bool) (Track, error)
	UpdateTrack(ctx context.Context, track int, p TrackPatch) (Track, error)
	// RefreshTrack reloads the binding from the tracker.
	RefreshTrack(ctx context.Context, track int) (Track, error)
	// UnbindTrack removes the binding. With deleteRemote it also removes the entry from the user's list if supported.
	UnbindTrack(ctx context.Context, track int, deleteRemote bool) error
}

// WorkTracking provides work-level tracking on Shiki: a work links to one entry per tracker. Apply a tracker-side mutation once for the work instead of once per member;
// apply the confirmed result across members. Conn can omit this interface, and older servers report false from WorkTrackingSupported.
// Conflicting entries cause ErrRejected on bind, update, refresh, and advance. UnbindWorkTrack can resolve the conflict.
type WorkTracking interface {
	WorkTrackingSupported(ctx context.Context) (bool, error)
	WorkTracks(ctx context.Context, work int64) ([]WorkTrack, error)
	// BindWorkTrack advances the remote entry to at least progress without rewinding. The client calculates progress from unified chapters; the server cannot compare chapter numbers across sources.
	BindWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, private *bool, progress float64) (WorkTrack, error)
	UpdateWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, p TrackPatch) (WorkTrack, error)
	RefreshWorkTrack(ctx context.Context, work int64, tracker int, remoteID string) (WorkTrack, error)
	// AdvanceWorkTrack reads remote progress first, only writes remotely to move it forward, and does not re-add deleted entries.
	AdvanceWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, progress float64) (WorkTrack, error)
	UnbindWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, deleteRemote bool) error
}

// WorkTrack is one tracker entry for a work. Track comes from the preferred member if bound, or another bound member.
// MangaIDs lists the members bound to this entry. Two entries on the same tracker indicate a conflict.
type WorkTrack struct {
	Track
	MangaIDs []int
}

// TrackerLogins is an optional Conn capability for signing in to and out of trackers on the server (Shiki).
type TrackerLogins interface {
	// LoginTracker accepts either the URL the tracker redirected to (callbackURL) or a pasted token, not both.
	// The client must not persist either credential or include it in logs or errors.
	LoginTracker(ctx context.Context, tracker int, callbackURL, token string) error
	LogoutTracker(ctx context.Context, tracker int) error
}
