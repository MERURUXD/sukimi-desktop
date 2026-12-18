package backend

import (
	"context"
	"time"
)

// ReadingStats reports time, chapter completions, and pages by day, plus entries ranked by duration.
// Backends too old to support reading sessions return ErrNotSupported.
type ReadingStats interface {
	ReadingStats(ctx context.Context, q StatsQuery) (StatsReport, error)
}

// StatsQuery includes Since and excludes Until; zero means no bound. Offset is the UTC offset used to group days.
// Top limits ranking entries; zero uses the server default. WorkID or MangaID restricts the report to one work or source entry.
// Work-level queries require work-reading support, otherwise they return ErrNotSupported.
type StatsQuery struct {
	Since, Until time.Time
	Offset       time.Duration
	Top          int
	WorkID       int64
	MangaID      int64
}

type StatsReport struct {
	Duration    time.Duration
	Pages       int // Pages read in sessions with page records, including repeated reads.
	UniquePages int // Distinct pages read.
	// ByWork means the ranking merges sources by work. Older servers rank individual source entries.
	ByWork bool
	Days   []StatsDay
	Top    []StatsWork
}

// StatsDay is a day with reading activity. Date is midnight at StatsQuery.Offset.
// Chapters uses completion events on days with reported sessions or completions. Otherwise, count chapters by last-read time.
type StatsDay struct {
	Date     time.Time
	Duration time.Duration
	Chapters int
	Pages    int
}

// StatsWork is a ranked entry. When grouped by work, WorkID is nonzero and Manga is the primary source entry.
type StatsWork struct {
	WorkID   int64
	Manga    Manga
	Duration time.Duration
}
