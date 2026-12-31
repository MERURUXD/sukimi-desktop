package backend

import "context"

// CompletedDownload identifies a retained file by its actual source edition.
// CompletedAt is zero if the server exposes no completion timestamp.
type CompletedDownload struct {
	TaskID                         string // Opaque receipt when the server identifies jobs.
	Chapter, Manga                 int
	Name, Title, SourceID, Cover   string
	Order, Pages                   int // Order increases from oldest to newest within this edition.
	Number                         float64
	Scanlator                      string
	FetchedAt, CompletedAt         int64
	Missing, Retained, Unavailable bool
}

// DownloadTask ties a request to a completion in a shared queue. TaskID
// stays empty on servers that can only identify the chapter.
type DownloadTask struct {
	Manga   int // For looking up completions on servers without a global inventory.
	Chapter int
	TaskID  string
}

// DownloadPages describes a transfer from a particular server download.
// On older servers, Confirm rechecks the task before publishing the local file.
type DownloadPages struct {
	Paths   []string
	Confirm func(context.Context) error
}

type DownloadPageReader interface {
	CompletedDownloadPages(ctx context.Context, task DownloadTask) (DownloadPages, error)
}

func ChapterTasks(ids []int) []DownloadTask {
	tasks := make([]DownloadTask, len(ids))
	for i, id := range ids {
		tasks[i].Chapter = id
	}
	return tasks
}

// DownloadAccepted runs synchronously after each successful request and
// before submitting another chunk. It owns the slice. A nil callback skips
// recording. Counts may exceed receipts on servers without task IDs.
type DownloadAccepted func([]DownloadTask)

// A retry preserves the original retention policy.
type DownloadReceipts interface {
	QueueDownloads(ctx context.Context, chapters []int, retry bool, accepted DownloadAccepted) (queued int, err error)
}

// UnreadDownloadTasks identifies chapters submitted by one explicit batch.
// Skip contains chapters already available to an embedded server's user on this device.
type UnreadDownloadTasks interface {
	EnqueueUnreadTasks(ctx context.Context, manga []int, skip map[int]bool, accepted DownloadAccepted) (queued int, err error)
}

// DownloadDetail reads the backend's saved chapter listing and progress.
// Some providers initialize new books from a source during MangaDetail,
// even when a refresh was not requested. Opening a download must not do so.
func DownloadDetail(ctx context.Context, conn Books, manga int) (MangaDetail, error) {
	if s, ok := conn.(interface {
		StoredMangaDetail(context.Context, int) (MangaDetail, error)
	}); ok {
		return s.StoredMangaDetail(ctx, manga)
	}
	return conn.MangaDetail(ctx, manga, false)
}

// DownloadListings reads stored live chapters, oldest first. It never
// contacts a source to initialize a book.
type DownloadListings interface {
	DownloadListings(ctx context.Context, manga []int) (map[int][]Chapter, error)
}

// DownloadCollection lists saved chapters, independently of the transient queue.
// An unsupported or failed read must not be interpreted as an empty collection.
type DownloadCollection interface {
	CompletedDownloads(context.Context) ([]CompletedDownload, error)
}
