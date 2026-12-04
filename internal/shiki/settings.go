package shiki

import (
	"context"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var _ backend.ServerConfig = (*Session)(nil)

func (s *Session) ServerSettings(ctx context.Context) (backend.ServerSettings, error) {
	v, err := call(ctx, s, func(c *client.Client) (api.ServerSettings, error) { return c.ServerSettings(ctx) })
	return serverSettings(v), err
}

func (s *Session) SetServerSettings(ctx context.Context, p backend.ServerSettingsPatch) (backend.ServerSettings, error) {
	v, err := call(ctx, s, func(c *client.Client) (api.ServerSettings, error) {
		return c.UpdateServerSettings(ctx, api.ServerSettingsPatch{
			LibraryUpdateIntervalHours: p.LibraryUpdateHours,
			UpdateSourcesAtOnce:        p.UpdateSourcesAtOnce,
			DownloadsAtOnce:            p.DownloadsAtOnce,
			DownloadsMaxMiB:            p.DownloadsMaxMiB,
			ImageCacheMiB:              p.ImageCacheMiB,
			Proxy:                      p.Proxy,
			PluginFakeIP:               p.PluginFakeIP,
			BackupIntervalHours:        p.BackupHours,
			BackupKeep:                 p.BackupKeep,
		})
	})
	return serverSettings(v), err
}

func serverSettings(v api.ServerSettings) backend.ServerSettings {
	return backend.ServerSettings{
		LibraryUpdateHours:  v.LibraryUpdateIntervalHours,
		UpdateSourcesAtOnce: v.UpdateSourcesAtOnce,
		DownloadsAtOnce:     v.DownloadsAtOnce,
		DownloadsMaxMiB:     v.DownloadsMaxMiB,
		ImageCacheMiB:       v.ImageCacheMiB,
		Proxy:               v.Proxy,
		PluginFakeIP:        v.PluginFakeIP,
		BackupHours:         v.BackupIntervalHours,
		BackupKeep:          v.BackupKeep,
	}
}
