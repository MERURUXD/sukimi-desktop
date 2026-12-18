package backend

import "context"

// DownloadState is the server queue status of a single chapter.
type DownloadState string

const (
	DownloadQueued      DownloadState = "queued"
	DownloadDownloading DownloadState = "downloading"
	DownloadFinished    DownloadState = "finished" // Recently completed and retained in Suwayomi's queue.
	DownloadFailed      DownloadState = "error"
)

// Download is a chapter in the server queue. Progress ranges from 0 to 1.
type Download struct {
	Chapter, Manga int
	Title, Cover   string // Manga title and cover.
	SourceID       string
	Name           string // Chapter title.
	Pages          int
	Progress       float64
	State          DownloadState
	Tries          int
}

// DownloadQueue is ordered by download priority and shared across accounts.
type DownloadQueue struct {
	Running bool
	// Full means the server storage cap prevents queued downloads from starting (Shiki only).
	Full  bool
	Items []Download
}

// Downloaded reports a chapter's download status after deletion and the remaining downloaded chapter count for its manga.
type Downloaded struct {
	Chapter, Manga  int
	Downloaded      bool
	MangaDownloaded int
}

// Downloads exposes the server's download queue. Write operations return ErrIncomplete if the server does not confirm them.
type Downloads interface {
	DownloadQueue(ctx context.Context) (DownloadQueue, error)
	EnqueueDownloads(ctx context.Context, chapters []int) error
	// EnqueueUnread queues unread, undownloaded chapters in source order and returns the count. It uses chapters already known to the server without refreshing the source.
	EnqueueUnread(ctx context.Context, manga []int) (int, error)
	DequeueDownloads(ctx context.Context, chapters []int) error
	// MoveDownload moves a chapter to the zero-based position to.
	MoveDownload(ctx context.Context, chapter, to int) error
	SetDownloading(ctx context.Context, running bool) error
	// DeleteDownloads removes downloaded chapters and returns their post-deletion status.
	DeleteDownloads(ctx context.Context, chapters []int) ([]Downloaded, error)
}
