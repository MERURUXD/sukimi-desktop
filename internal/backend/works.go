package backend

import (
	"context"
	"time"
)

// Works manages work groups for the current account. Call WorksSupported to
// check the server version; implementing the interface is not enough.
type Works interface {
	WorksSupported(ctx context.Context) (bool, error)
	LibraryWorks(ctx context.Context) (WorkLibrary, error)
	Work(ctx context.Context, id int64) (Work, error)
	// WorkForManga returns ErrNotFound when the source entry is not grouped.
	WorkForManga(ctx context.Context, mangaID int) (Work, error)
	// LatestWorkChapter compares reading times at server precision. It
	// returns the zero value if no member has a reading timestamp.
	LatestWorkChapter(ctx context.Context, work Work) (WorkChapter, error)
	CreateWork(ctx context.Context, req WorkEdit) (Work, error)
	ReplaceWork(ctx context.Context, id int64, req WorkEdit) (Work, error)
	DeleteWork(ctx context.Context, id, revision int64) error
}

// Work groups source entries under one account-local identity. Keep the
// observed Revision when replacing or dissolving the group.
type Work struct {
	ID             int64
	Revision       int64
	PrimaryMangaID int
	MangaIDs       []int
}

// WorkEdit sets the full membership and preferred entry, not an incremental
// patch. Use the observed revision when replacing an existing work.
type WorkEdit struct {
	Revision       int64
	PrimaryMangaID int
	MangaIDs       []int
}

type WorkChapter struct {
	MangaID, ChapterID int
}

type WorkLibrary struct {
	Editor     WorkLibraryEditor // nil on older servers, which edit by source entry rather than by work.
	Categories []Category
	Shelves    []CategoryDetail // As in Library.Shelves, without counts.
	Entries    []WorkLibraryEntry
}

type WorkLibraryEntry struct {
	Work // ID and Revision are zero for an ungrouped entry.
	// Manga describes the preferred source. Categories and AddedAt come
	// from the grouped library view, but InLibrary describes only that
	// preferred entry and can be false even when the card is in the library.
	Manga Manga
}

// WorkBackupPreview reports how many work groups a Mihon backup omits and
// how many of those groups have work-level marks that will also be lost.
type WorkBackupPreview interface {
	WorkBackupOmissions(context.Context) (WorkBackupOmissions, error)
}

type WorkBackupOmissions struct {
	Groups, MarkedWorks int
}

// WorkReading reads history and statistics for a work's current members.
// Older servers return ErrNotSupported for those reads.
type WorkReading interface {
	WorkReadingSupported(ctx context.Context) (bool, error)
	WorkHistory(ctx context.Context, workID int64, q ReadsQuery) (Page[Read], error)
	WorkReadingStats(ctx context.Context, workID int64) (WorkReadingSummary, error)
}

type WorkReadingSummary struct {
	Duration          time.Duration
	ChaptersRead      int
	Sessions          int
	SessionsWithPages int
	UniquePages       int64
}

// WorkMarks returns membership and personal metadata from the same account snapshot.
type WorkMarks interface {
	WorkMarks(context.Context) (WorkMarkSnapshot, error)
	SetWorkMarks(context.Context, []WorkMarkEdit) error
	MergeWorks(context.Context, Work, Work) (Work, error)
	UndoWorkLink(context.Context, Work) error
}

type WorkMarkSnapshot struct {
	Groups       []WorkMarkGroup
	Values       map[string]string
	AdultSources map[string]bool
}

type WorkMarkGroup struct {
	Work
	Sources             map[int]string
	HiddenCoverMangaIDs []int
	Values              map[string]string
}

type WorkMarkEdit struct {
	MangaID      int
	WorkID       int64
	Feature      string
	Previous     string
	Value        string
	RequireUnset bool
}

// WorkLibraryEditor edits a batch of work cards atomically. The server
// resolves the members and checks the observed revisions in the same
// transaction as the edits. Do not expand targets to a cached member list.
// An effective change advances a grouped work's revision. A stale revision
// is allowed only for a no-op on the same work. Refresh before a new edit.
type WorkLibraryEditor interface {
	EditWorkLibrary(context.Context, WorkLibraryEdit) error
}

// WorkLibraryTarget identifies the card by a member's MangaID and the
// observed WorkID and Revision. For an ungrouped entry set only MangaID.
type WorkLibraryTarget struct {
	MangaID          int
	WorkID, Revision int64
}

// WorkLibraryEdit applies one action to every target. Category changes
// affect only library entries, not unfavorited alternates. "add" can add the
// preferred entry when no member is in the library. "remove" removes the
// card's library entries without changing work membership.
type WorkLibraryEdit struct {
	Targets            []WorkLibraryTarget
	Action             string
	Categories, Remove []int
}
