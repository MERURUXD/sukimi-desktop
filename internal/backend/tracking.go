package backend

import "context"

// Tracker 是一个追踪网站（AniList、Bangumi 等）在当前账号下的样子。
type Tracker struct {
	ID   int
	Name string
	// LoggedIn 为假时要先在服务端登录这个网站；TokenExpired 是登录过但网站不再认。
	LoggedIn, TokenExpired bool
	// Scores 是能打的分（网站自己的计分方式，低分在前）。
	Scores               []string
	Statuses             []TrackStatus
	SupportsPrivate      bool
	SupportsReadingDates bool
	SupportsDeletion     bool
}

type TrackStatus struct {
	Value int
	Name  string
}

// Track 把当前账号的一部作品绑到网站上的一个条目。
type Track struct {
	ID, MangaID, TrackerID int
	// RemoteID 是网站上的条目编号，原样当字符串（Suwayomi 给的超过 53 位）。
	RemoteID        string
	Title, URL      string
	Status          int
	LastChapterRead float64
	TotalChapters   int // 0 为不知道
	// Score 是网站自己的分制下的分，DisplayScore 是它在 Tracker.Scores 里的写法。
	Score        float64
	DisplayScore string
	// StartDate、FinishDate 是日历日 YYYY-MM-DD，空为没有。
	StartDate, FinishDate string
	Private               bool
}

// TrackSearchResult 是能绑的一个网站条目。StartDate 按网站给的原样。
type TrackSearchResult struct {
	RemoteID                                           string
	Title, PublishingType, PublishingStatus, StartDate string
	TotalChapters                                      int // 0 为不知道
}

// TrackPatch 改一条绑定，nil 的不动。Score 是 Tracker.Scores 之一。
type TrackPatch struct {
	Status          *int
	LastChapterRead *float64
	Score           *string
	Private         *bool
}

// Tracking 是追踪网站与绑定。服务端回了成功却没确认（缺数据、记录对不上）时报 ErrIncomplete。
// 进度不由服务端自动推：读完以后由界面按自己的话号判断推、拉。
type Tracking interface {
	Trackers(ctx context.Context) ([]Tracker, error)
	Tracks(ctx context.Context, manga int) ([]Track, error)
	// TrackedMangas 是几部作品里绑过追踪的那些。
	TrackedMangas(ctx context.Context, manga []int) ([]int, error)
	SearchTracker(ctx context.Context, tracker int, query string) ([]TrackSearchResult, error)
	// BindTrack 绑上网站条目；private 为 nil 时用网站上的设置。Suwayomi 只认这次会话里
	// SearchTracker 搜到过的 remoteID，所以先搜一次再绑。
	BindTrack(ctx context.Context, manga, tracker int, remoteID string, private *bool) (Track, error)
	UpdateTrack(ctx context.Context, track int, p TrackPatch) (Track, error)
	// RefreshTrack 从网站重新取这条绑定。
	RefreshTrack(ctx context.Context, track int) (Track, error)
	// UnbindTrack 解除绑定；deleteRemote 时也删掉网站上的条目。
	UnbindTrack(ctx context.Context, track int, deleteRemote bool) error
}
