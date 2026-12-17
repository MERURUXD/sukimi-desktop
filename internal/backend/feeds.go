package backend

import "context"

// Read 是一条阅读记录：读过的一话和它的作品。作品只填列表查得到的字段。
type Read struct {
	Chapter Chapter
	Manga   Manga
	// FirstUnread 是这部作品最先没读的一话，只有 RecentReads 给。
	FirstUnread *Chapter
}

// ReadsQuery 按阅读时间从新到旧分页取阅读记录。Cursor 为空从头取。
type ReadsQuery struct {
	Cursor string
	Limit  int
	// Since 大于 0 时只要阅读时间不早于它的，作品只填 ID。
	Since int64
}

// Page 是一页列表。Next 为空表示没有更多；Total 是全部条数，-1 表示不知道。
type Page[T any] struct {
	Items []T
	Next  string
	Total int
}

// Update 是书库里新抓到的一话。作品带 AddedAt：加入书库那一刻一并抓到的不算更新，由界面去掉。
type Update struct {
	Chapter Chapter
	Manga   Manga
}

// UpdatesQuery 按抓到的时间从新到旧分页取书库的新章节；Since 同 ReadsQuery。
type UpdatesQuery struct {
	Cursor string
	Limit  int
	Since  int64
}

// RecentReadsLimit 是 RecentReads 至多给的条数（Suwayomi 查询里的 first 与它一致）。
const RecentReadsLimit = 150

// UpdateJob 是书库更新检查的进度，Done 与 Total 按作品计。
type UpdateJob struct {
	Running     bool
	Done, Total int
}

// Feeds 是历史、更新与首页要的列表和书库更新检查。
type Feeds interface {
	// CurrentUser returns the current account ID. Do not assume account 0
	// when lookup fails; an unauthenticated server may not identify a user.
	CurrentUser(ctx context.Context) (int, error)
	// HideHistory removes records for the given chapters from this account's
	// history. Suwayomi stores at as a cutoff; Shiki clears the reading
	// timestamps and ignores at. Neither marks the chapters unread.
	// If Suwayomi's account response lacks an ID, it returns
	// ErrAccountUnknown without writing.
	HideHistory(ctx context.Context, chapters []int, at int64) error
	History(ctx context.Context, q ReadsQuery) (Page[Read], error)
	// RecentReads 是首页用的最近阅读：最近 RecentReadsLimit 话，作品带未读数与最先没读的一话。
	RecentReads(ctx context.Context) ([]Read, error)
	Updates(ctx context.Context, q UpdatesQuery) (Page[Update], error)
	// MangaSummaries 按 ID 取作品摘要，查不到的不返回。
	MangaSummaries(ctx context.Context, ids []int) ([]Manga, error)
	UpdateStatus(ctx context.Context) (UpdateJob, error)
	UpdateLibrary(ctx context.Context) (UpdateJob, error)
	// LastUpdate 是上次检查书库更新的时间，0 为不知道。
	LastUpdate(ctx context.Context) (int64, error)
	// Watch subscribes until ctx is canceled and reconnects on transport
	// loss. Implementations may stop after losing authentication.
	// Callbacks run in the background and must not block.
	Watch(ctx context.Context, w Watcher)
}

// Watcher 是 Feeds.Watch 的回调。
type Watcher struct {
	// Live 报告推送通没通。
	Live func(up bool)
	// Job 是书库更新检查的进度。
	Job func(UpdateJob)
	// Changed invalidates data after local or remote changes. A reconnect
	// invalidates everything because events may have been missed. Backends
	// without change events, such as Suwayomi, do not call it.
	Changed func(Change)
}

// Change 是一次变更通知，几类可以同时为真。
type Change struct {
	// Library：书库里的作品或分类变了（含分类的「默认」设置）。
	Library bool
	// Manga：这几部作品的详情、章节列表、已读、历史或追踪变了；AllManga 为不知道是哪几部。
	Manga    []int
	AllManga bool
	// Meta：作品标记、页书签等元数据变了。
	Meta bool
	// Settings：当前账号的个人设置变了。
	Settings bool
	// Trackers：追踪网站登录、退出或令牌失效。
	Trackers bool
	// Sources：插件、图源或图源设置变了（别的设备装卸、更新插件或改图源设置），图源与扩展列表要重取。
	Sources bool
}

func (c Change) IsZero() bool {
	return !c.Library && !c.AllManga && len(c.Manga) == 0 && !c.Meta && !c.Settings && !c.Trackers && !c.Sources
}

// ChangedAll 是什么都可能变了。
var ChangedAll = Change{Library: true, AllManga: true, Meta: true, Settings: true, Trackers: true, Sources: true}
