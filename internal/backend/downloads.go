package backend

import "context"

// DownloadState 是服务端下载队列里一话的状态。
type DownloadState string

const (
	DownloadQueued      DownloadState = "queued"
	DownloadDownloading DownloadState = "downloading"
	DownloadFinished    DownloadState = "finished" // 刚下完、还留在队列里的（Suwayomi 才有）
	DownloadFailed      DownloadState = "error"
)

// Download 是服务端下载队列里的一话。Progress 从 0 到 1。
type Download struct {
	Chapter, Manga int
	Title, Cover   string // 作品名与封面
	SourceID       string
	Name           string // 章节名
	Pages          int
	Progress       float64
	State          DownloadState
	Tries          int
}

// DownloadQueue 是下载队列，按下载的先后排好。下载队列是公共的，不分用户。
type DownloadQueue struct {
	Running bool
	// Full 是服务端的下载占用到了上限，排着的不再开始（只有 Shiki 有上限）
	Full  bool
	Items []Download
}

// Downloaded 是删除下载后一话的下载状态与它所在作品还下载着的话数。
type Downloaded struct {
	Chapter, Manga  int
	Downloaded      bool
	MangaDownloaded int
}

// Downloads 是服务端的下载队列。写操作没得到服务端确认时返回 ErrIncomplete。
type Downloads interface {
	DownloadQueue(ctx context.Context) (DownloadQueue, error)
	EnqueueDownloads(ctx context.Context, chapters []int) error
	// EnqueueUnread 把几部作品里没读也没下载的话按源的顺序排进队列，返回排进去几话；只看服务端已知的章节，不去图源刷新。
	EnqueueUnread(ctx context.Context, manga []int) (int, error)
	DequeueDownloads(ctx context.Context, chapters []int) error
	// MoveDownload 把一话挪到队列的第 to 位（从 0 起）。
	MoveDownload(ctx context.Context, chapter, to int) error
	SetDownloading(ctx context.Context, running bool) error
	// DeleteDownloads 删掉已下载的话，返回删后的下载状态。
	DeleteDownloads(ctx context.Context, chapters []int) ([]Downloaded, error)
}
