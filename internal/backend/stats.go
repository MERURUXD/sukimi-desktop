package backend

import (
	"context"
	"time"
)

// ReadingStats 汇总一段时间里的阅读：时长、读完的话数和页数按天给，另带按时长排的作品。
// 后端版本过旧、没有阅读会话时返回 ErrNotSupported。
type ReadingStats interface {
	ReadingStats(ctx context.Context, q StatsQuery) (StatsReport, error)
}

// StatsQuery 的 Since 含、Until 不含，零值不设边界；Offset 是本地与 UTC 的时差，决定一天从哪开始。
// Top 是排行取几项，0 用服务端的默认。WorkID、MangaID 只算一部作品或一个条目；
// 按作品要等后端支持作品阅读，不支持时返回 ErrNotSupported。
type StatsQuery struct {
	Since, Until time.Time
	Offset       time.Duration
	Top          int
	WorkID       int64
	MangaID      int64
}

type StatsReport struct {
	Duration    time.Duration
	Pages       int // 有页码记录的会话读过的页，重读再算
	UniquePages int // 不重复的页
	// ByWork 说排行已按作品合并了来源；旧服务端只能按来源排。
	ByWork bool
	Days   []StatsDay
	Top    []StatsWork
}

// StatsDay 是有阅读的一天，Date 为该日零点（StatsQuery.Offset 所在的时区）。
// Chapters 优先用会话记下的读完；没有会话上报的日子退回按最后阅读时间数的章节。
type StatsDay struct {
	Date     time.Time
	Duration time.Duration
	Chapters int
	Pages    int
}

// StatsWork 是排行里的一项：同一作品的多个来源已合并时 WorkID 非零，Manga 为它的主条目。
type StatsWork struct {
	WorkID   int64
	Manga    Manga
	Duration time.Duration
}
