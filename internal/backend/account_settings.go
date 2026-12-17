package backend

import "context"

// AccountSettings is Shiki's optional server-managed preference interface
// for the current account. Suwayomi exposes the corresponding settings
// through LibrarySourceSettings and DownloadSettings instead.
type AccountSettings interface {
	AccountSettings(ctx context.Context) (Settings, error)
	// SetAccountSettings changes only non-nil patch fields and returns all
	// settings as stored by the server after the write.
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
	// DeleteAfterRead can remove a download after a chapter is read. Downloads
	// are shared, so all users with the manga in their library must have read
	// the chapter before it is removed.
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
