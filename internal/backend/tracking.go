package backend

import "context"

// Tracker 是一个追踪网站（AniList、Bangumi 等）在当前账号下的样子。
type Tracker struct {
	ID   int
	Name string
	// LoggedIn 为假时要先在服务端登录这个网站；TokenExpired 是登录过但网站不再认。
	LoggedIn, TokenExpired bool
	// AuthURL 是去网站登录的地址（实现了 TrackerLogins 才有），网站把用户送回的地址交给 LoginTracker；
	// 空为服务端没在这个网站注册应用，只能贴令牌。
	AuthURL string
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

// WorkTracking 是多来源作品的作品级追踪（Shiki）：作品在一个网站上只绑一个条目，写操作对网站只调一次、
// 写给每个成员。Conn 不一定实现，界面用类型断言取；服务端过旧时 WorkTrackingSupported 为假。
// 条目用 tracker 与 remoteID 指明：成员绑了不同条目（冲突）时，除了 UnbindWorkTrack 都报 ErrRejected。
type WorkTracking interface {
	WorkTrackingSupported(ctx context.Context) (bool, error)
	WorkTracks(ctx context.Context, work int64) ([]WorkTrack, error)
	// BindWorkTrack 把网站条目补到 progress（界面按统一章节算的进度，服务端不比不同来源的话号）。
	BindWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, private *bool, progress float64) (WorkTrack, error)
	UpdateWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, p TrackPatch) (WorkTrack, error)
	RefreshWorkTrack(ctx context.Context, work int64, tracker int, remoteID string) (WorkTrack, error)
	// AdvanceWorkTrack 只往前推：服务端先取网站上的进度，不比它高就不写，用户从列表删掉的条目不再加回。
	AdvanceWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, progress float64) (WorkTrack, error)
	UnbindWorkTrack(ctx context.Context, work int64, tracker int, remoteID string, deleteRemote bool) error
}

// WorkTrack 是作品在一个网站上绑的一个条目：Track 取首选成员的那条（没有就取另一个成员的），
// MangaIDs 是绑着它的成员。同一网站出现两条是冲突。
type WorkTrack struct {
	Track
	MangaIDs []int
}

// TrackerLogins 是在服务端上登录、退出追踪网站（Shiki）。Conn 不一定实现，界面用类型断言取。
type TrackerLogins interface {
	// LoginTracker 用网站送回的地址（callbackURL）或用户贴的令牌（token）登录，二者只给一个。
	// 都是凭据：不保存、不进日志与错误信息。
	LoginTracker(ctx context.Context, tracker int, callbackURL, token string) error
	LogoutTracker(ctx context.Context, tracker int) error
}
