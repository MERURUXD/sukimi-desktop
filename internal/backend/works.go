package backend

import (
	"context"
	"time"
)

// Works 是当前账号的可选作品分组能力。
type Works interface {
	WorksSupported(ctx context.Context) (bool, error)
	LibraryWorks(ctx context.Context) (WorkLibrary, error)
	Work(ctx context.Context, id int64) (Work, error)
	// WorkForManga 在条目没有归组时返回 ErrNotFound。
	WorkForManga(ctx context.Context, mangaID int) (Work, error)
	// LatestWorkChapter 保留服务端时间精度。没有读过时返回零值。
	LatestWorkChapter(ctx context.Context, work Work) (WorkChapter, error)
	CreateWork(ctx context.Context, req WorkEdit) (Work, error)
	ReplaceWork(ctx context.Context, id int64, req WorkEdit) (Work, error)
	DeleteWork(ctx context.Context, id, revision int64) error
}

type Work struct {
	ID             int64
	Revision       int64
	PrimaryMangaID int
	MangaIDs       []int
}

type WorkEdit struct {
	Revision       int64
	PrimaryMangaID int
	MangaIDs       []int
}

type WorkChapter struct {
	MangaID, ChapterID int
}

type WorkLibrary struct {
	Editor     WorkLibraryEditor // 旧服务端只提供逐来源写入。
	Categories []Category
	Entries    []WorkLibraryEntry
}

type WorkLibraryEntry struct {
	Work // 未归组条目的 ID 和 Revision 为 0。
	// Manga 是首选条目的摘要。分类和加入时间来自分组投影，InLibrary 是首选条目自身的收藏状态。
	Manga Manga
}

// WorkBackupPreview 预估 Mihon 备份无法保留多少组作品关系。
type WorkBackupPreview interface {
	WorkBackupOmissions(context.Context) (WorkBackupOmissions, error)
}

type WorkBackupOmissions struct {
	Groups, MarkedWorks int
}

// WorkReading 按作品当前成员读取历史与统计。后端版本过旧时返回 ErrNotSupported。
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

// WorkLibraryEditor 接收用户看到的作品版本。未分组的条目只填 MangaID。
type WorkLibraryEditor interface {
	EditWorkLibrary(context.Context, WorkLibraryEdit) error
}

type WorkLibraryTarget struct {
	MangaID          int
	WorkID, Revision int64
}

type WorkLibraryEdit struct {
	Targets            []WorkLibraryTarget
	Action             string
	Categories, Remove []int
}
