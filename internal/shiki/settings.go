package shiki

import (
	"context"
	"errors"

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

var _ backend.ServerBackups = (*Session)(nil)

// Starting at backupStatusAPILevel, the server reports failed backups and takes the installed version of a damaged plugin again.
const backupStatusAPILevel = 27

func (s *Session) ServerBackupFailure(ctx context.Context) (*backend.BackupFailure, error) {
	st, err := callAtAPILevel(ctx, s, backupStatusAPILevel, func(c *client.Client) (api.ServerBackupStatus, error) { return c.ServerBackupStatus(ctx) })
	if errors.Is(err, backend.ErrNotSupported) {
		return nil, nil
	}
	if err != nil || st.LastFailure == nil {
		return nil, err
	}
	out := &backend.BackupFailure{At: st.LastFailure.At}
	if len(st.LastFailure.DamagedPlugins) == 0 {
		return out, nil
	}
	plugins, err := call(ctx, s, func(c *client.Client) ([]api.Plugin, error) { return c.Plugins(ctx) })
	if err != nil {
		return nil, err
	}
	for _, id := range st.LastFailure.DamagedPlugins {
		for _, p := range plugins {
			if p.ID == id { // One uninstalled since no longer stops backups.
				out.Damaged = append(out.Damaged, backend.DamagedExtension{ID: id, Name: extensionOf(p.ID, p.Version, p.IconURL, p.Sources).Name, FromFile: p.RepoID == 0})
			}
		}
	}
	if len(out.Damaged) == 0 {
		return nil, nil
	}
	return out, nil
}

func (s *Session) RepairExtension(ctx context.Context, id string) error {
	return s.ChangeExtension(ctx, backend.Extension{ID: id}, backend.UpdateExtension)
}
