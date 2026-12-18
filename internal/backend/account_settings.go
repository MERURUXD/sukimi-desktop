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
	// When updating the library, skip entries with unread chapters, never-read entries, or completed titles as configured.
	UpdateSkipUnread, UpdateSkipUnstarted, UpdateSkipCompleted bool
	// AutoDownload downloads new chapters found by an update. The remaining auto-download options apply only when it is enabled.
	AutoDownload                bool
	AutoDownloadSkipUnread      bool
	AutoDownloadIgnoreReuploads bool
	// AutoDownloadLimit caps how many chapters are downloaded at a time, counted by chapter number. Zero means unlimited; the maximum is MaxAutoDownloadLimit.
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
