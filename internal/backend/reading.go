package backend

import (
	"context"
	"time"
)

// ReadingSessions 由能按次记阅读的后端实现（Shiki）。服务端太旧时报 ErrNotSupported；
// 某一次记录服务端不收（章节页数对不上、时间不合理）时报 ErrRejected，这一次不必再发。
type ReadingSessions interface {
	RecordReading(ctx context.Context, s ReadingSession) error
}

// ReadingSession 是进入某一话读的一次。同一次的 ID、Chapter、Started 不变，
// 期间多次上报的是到当时为止的累计：服务端取最长的时长，页取并集。
type ReadingSession struct {
	ID      string    `json:"id"`
	Chapter int       `json:"chapter"`
	Started time.Time `json:"started"`
	// Active 是窗口在前台、有人在读的时长，不含切到后台和停表的时间。
	Active time.Duration `json:"active"`
	// Ended 是看到的结束时刻（换话、关阅读器、退出），还在读或没看到结束时为零值。
	Ended time.Time `json:"ended,omitzero"`
	// Completed 是这一次看到这一话最后一页的时刻，没读到最后为零值。
	Completed time.Time `json:"completed,omitzero"`
	// PageCount 是这一话的页数，不知道时为 0。
	PageCount int `json:"pageCount,omitempty"`
	// Pages 是进过画面的页（从 0 起，[Start, End)，从小到大不重叠）；nil 为不知道。
	Pages []PageRange `json:"pages"`
}

type PageRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// ReadingLog 列出记下的阅读会话，从新到旧分页（Shiki）。服务端太旧时报 ErrNotSupported。
type ReadingLog interface {
	ReadingLog(ctx context.Context, q ReadingLogQuery) (Page[ReadingEntry], error)
}

// ReadingLogQuery 的 Since 含、Until 不含，按会话开始的时间；零值不设边界。Cursor 为空从最新的取。
type ReadingLogQuery struct {
	Since, Until time.Time
	Cursor       string
	Limit        int
}

// ReadingEntry 是记下的一次阅读。导入的累计时长没有单次记录，不在这里。
type ReadingEntry struct {
	Manga     int
	Chapter   int
	Started   time.Time
	Active    time.Duration
	Completed time.Time // 没读到最后为零值
}
