package shiki

import (
	"context"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var _ backend.AccountSettings = (*Session)(nil)

func (s *Session) AccountSettings(ctx context.Context) (backend.Settings, error) {
	v, err := call(ctx, s, func(c *client.Client) (api.UserSettings, error) { return c.Settings(ctx) })
	return settingsOf(v), err
}

func (s *Session) SetAccountSettings(ctx context.Context, p backend.SettingsPatch) (backend.Settings, error) {
	v, err := call(ctx, s, func(c *client.Client) (api.UserSettings, error) {
		return c.UpdateSettings(ctx, api.UserSettingsPatch{
			UpdateSkipUnread:            p.UpdateSkipUnread,
			UpdateSkipUnstarted:         p.UpdateSkipUnstarted,
			UpdateSkipCompleted:         p.UpdateSkipCompleted,
			AutoDownload:                p.AutoDownload,
			AutoDownloadSkipUnread:      p.AutoDownloadSkipUnread,
			AutoDownloadIgnoreReuploads: p.AutoDownloadIgnoreReuploads,
			AutoDownloadLimit:           p.AutoDownloadLimit,
			DeleteAfterRead:             p.DeleteAfterRead,
		})
	})
	return settingsOf(v), err
}

func settingsOf(v api.UserSettings) backend.Settings {
	return backend.Settings{
		UpdateSkipUnread:            v.UpdateSkipUnread,
		UpdateSkipUnstarted:         v.UpdateSkipUnstarted,
		UpdateSkipCompleted:         v.UpdateSkipCompleted,
		AutoDownload:                v.AutoDownload,
		AutoDownloadSkipUnread:      v.AutoDownloadSkipUnread,
		AutoDownloadIgnoreReuploads: v.AutoDownloadIgnoreReuploads,
		AutoDownloadLimit:           v.AutoDownloadLimit,
		DeleteAfterRead:             v.DeleteAfterRead,
	}
}
