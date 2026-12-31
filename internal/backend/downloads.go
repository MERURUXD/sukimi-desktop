package backend

import (
	"context"
	"errors"
)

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
	TaskID         string // Opaque server task, independent of the chapter ID.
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
	Full bool
	// FilesMissing means the server found none of its downloaded files, as when their disk is not mounted, and holds the queue
	// until they are back or MissingDownloads confirms that they are gone (Shiki only).
	FilesMissing bool
	Items        []Download
}

// ErrDownloadsMissing means the queue cannot resume because the server still finds none of its downloaded files.
var ErrDownloadsMissing = errors.New("the downloaded files are still missing on the server")

// ErrDownloadChanged means a confirmation no longer describes the current file.
var ErrDownloadChanged = errors.New("the completed download changed")

// ErrDownloadUnreadable means the volume is available but this file isn't.
var ErrDownloadUnreadable = errors.New("cannot read the downloaded file")

// CompletedDownloadRemover only deletes the exact task shown at confirmation.
// An empty task ID matches a legacy completion, never a new task.
type CompletedDownloadRemover interface {
	DeleteCompletedDownload(context.Context, DownloadTask) (Downloaded, error)
}

// MissingDownloads confirms that the files of a queue with FilesMissing are gone. The server then forgets the downloads whose
// files it cannot find, which cannot be undone, and returns how many. Only admins may do this.
type MissingDownloads interface {
	ForgetMissingDownloads(ctx context.Context) (int, error)
}

// Downloaded reports a chapter's download status after deletion and the remaining downloaded chapter count for its manga.
type Downloaded struct {
	Chapter, Manga  int
	Downloaded      bool
	MangaDownloaded int
}

// DownloadRetrier is an optional capability to requeue failed downloads in
// place. Without it, a retry removes them from the queue and adds them again.
type DownloadRetrier interface {
	RetryDownloads(ctx context.Context, chapters []int) error
}

// Downloads exposes the server's download queue. Write operations return ErrIncomplete if the server does not confirm them.
type Downloads interface {
	DownloadQueue(ctx context.Context) (DownloadQueue, error)
	// EnqueueDownloads and EnqueueUnread queue the user's own choices, which a server with DownloadPolicy keeps from automatic cleanup.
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
