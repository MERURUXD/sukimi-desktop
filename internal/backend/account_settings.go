package backend

import "context"

// AccountSettings 是只管当前账号、由服务端照着做的个人设置（Shiki）。Conn 不一定实现，界面用类型断言取。
// Suwayomi 的同类设置在 LibrarySourceSettings 与 DownloadSettings 里，形状不同，不走这里。
type AccountSettings interface {
	AccountSettings(ctx context.Context) (Settings, error)
	// SetAccountSettings 只改 patch 里非 nil 的项，回的是服务端改后的全部设置。
	SetAccountSettings(ctx context.Context, patch SettingsPatch) (Settings, error)
}

type Settings struct {
	// 检查书库更新时跳过有未读的、一话没读的、已完结的作品。
	UpdateSkipUnread, UpdateSkipUnstarted, UpdateSkipCompleted bool
	// AutoDownload 检查到新章节时自动下载；其余几项只在它开着时起作用。
	AutoDownload                bool
	AutoDownloadSkipUnread      bool
	AutoDownloadIgnoreReuploads bool
	// AutoDownloadLimit 是一次至多下载几话（按话号数），0 为不限，至多 MaxAutoDownloadLimit。
	AutoDownloadLimit int
	// DeleteAfterRead 读完一话就删它的下载；下载是共用的，书库里有它的人都读完才删。
	DeleteAfterRead bool
}

const MaxAutoDownloadLimit = 1000

type SettingsPatch struct {
	UpdateSkipUnread, UpdateSkipUnstarted, UpdateSkipCompleted *bool
	AutoDownload                                               *bool
	AutoDownloadSkipUnread                                     *bool
	AutoDownloadIgnoreReuploads                                *bool
	AutoDownloadLimit                                          *int
	DeleteAfterRead                                            *bool
}
