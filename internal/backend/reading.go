package backend

import (
	"context"
	"time"
)

// ReadingSessions is the optional per-visit recording capability (Shiki).
// ErrNotSupported means the server is too old. Drop a checkpoint rejected
// with ErrRejected rather than replaying it unchanged.
type ReadingSessions interface {
	RecordReading(ctx context.Context, s ReadingSession) error
}

// ReadingSession is one reading visit to a chapter, not a progress write.
// Keep ID, Chapter, and Started unchanged across checkpoints. Each update is
// cumulative: the server keeps the longest duration and takes the union of
// page ranges rather than adding up successive reports.
type ReadingSession struct {
	ID      string    `json:"id"`
	Chapter int       `json:"chapter"`
	Started time.Time `json:"started"`
	// Active excludes time while the window was in the background or the
	// reading timer was paused.
	Active time.Duration `json:"active"`
	// Ended records an observed end (switching chapters, closing the
	// reader, or quitting). Zero means the end was not observed.
	Ended time.Time `json:"ended,omitzero"`
	// Completed is the time this visit reached the last page. Zero means
	// it did not reach the end.
	Completed time.Time `json:"completed,omitzero"`
	// PageCount is zero when the chapter's page count is unknown.
	PageCount int `json:"pageCount,omitempty"`
	// Pages lists viewed zero-based pages in sorted, nonoverlapping
	// [Start, End) ranges. A nil slice means unknown, not zero pages.
	Pages []PageRange `json:"pages"`
}

type PageRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// ReadingSamples lists recent visits with observed pages for the given
// manga, up to 20 per manga, for reading-speed estimates. Older servers
// return ErrNotSupported.
type ReadingSamples interface {
	ReadingSamples(ctx context.Context, manga []int) ([]ReadingSample, error)
}

// ReadingSample pairs one visit's active time with the number of distinct
// pages it showed. PageCount is zero when the chapter size was unknown.
type ReadingSample struct {
	Manga, Chapter int
	Session        string
	Started        time.Time
	Active         time.Duration
	Pages          int
	PageCount      int
}

// ReadingLog lists recorded visits newest first, with pagination.
// Older servers return ErrNotSupported.
type ReadingLog interface {
	ReadingLog(ctx context.Context, q ReadingLogQuery) (Page[ReadingEntry], error)
}

// ReadingLogQuery filters by visit start time in [Since, Until). A zero
// bound is open. An empty cursor starts at the newest visit.
type ReadingLogQuery struct {
	Since, Until time.Time
	Cursor       string
	Limit        int
}

// ReadingEntry represents one recorded visit. Imported aggregate durations
// have no per-visit record and do not appear in this log.
type ReadingEntry struct {
	Manga     int
	Chapter   int
	Started   time.Time
	Active    time.Duration
	Completed time.Time // zero if the visit did not reach the last page.
}

// ReadingTimeline lists individual visits to one manga or one work, newest first.
// Single-manga queries require API level 5; work queries require API level 7.
type ReadingTimeline interface {
	ReadingTimelineSupported(ctx context.Context) (bool, error)
	ReadingTimeline(ctx context.Context, q ReadingTimelineQuery) (Page[ReadingVisit], error)
}

// ReadingTimelineQuery selects visits for a single manga or a whole work.
// Set exactly one positive WorkID or MangaID (otherwise ErrRejected is returned).
// Since is inclusive and Until is exclusive ([Since, Until)) on visit start time;
// a zero bound is open. Keep the same IDs and [Since, Until) bounds when advancing
// Cursor with the previous page's Next. Use local midnight boundaries via AddDate
// for calendar days. Limit 0 uses the server default (50); the maximum is 500,
// and negative values return ErrRejected.
type ReadingTimelineQuery struct {
	WorkID       int64
	MangaID      int
	Since, Until time.Time
	Cursor       string
	Limit        int
}

// ReadingVisit is the full-detail record for one recorded visit, unlike the
// lighter ReadingEntry returned by ReadingLog. Embedded ReadingSession.Pages
// uses nil to mean unknown and a non-nil empty slice to mean explicitly zero
// pages viewed. SourceID (decimal string) and Chapter identify the original edition.
type ReadingVisit struct {
	ReadingSession
	MangaID  int
	SourceID string
}
