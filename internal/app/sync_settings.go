package app

import (
	"context"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type syncSettingsSnapshot struct {
	Access         backend.DownloadSettingsAccess
	Settings       backend.SyncSettings
	KoSyncStatus   backend.KoSyncStatus
	LastSyncStatus *backend.SyncStatus
}

type syncSettingsController struct {
	server backend.Sync
}

func (c *syncSettingsController) Load(ctx context.Context) (syncSettingsSnapshot, error) {
	access, err := c.server.ReadDownloadSettingsAccess(ctx)
	if err != nil {
		return syncSettingsSnapshot{}, newSettingError(settingsErrSyncAccess)
	}
	settings, err := c.server.ReadSyncSettings(ctx, access)
	if err != nil {
		return syncSettingsSnapshot{}, newSettingError(settingsErrSyncLoad)
	}
	koStatus, err := c.server.ReadKoSyncStatus(ctx, access)
	if err != nil {
		return syncSettingsSnapshot{}, newSettingError(settingsErrSyncKOLoad)
	}
	lastStatus, err := c.server.ReadLastSyncStatus(ctx, access)
	if err != nil {
		return syncSettingsSnapshot{}, newSettingError(settingsErrSyncLastLoad)
	}
	return syncSettingsSnapshot{
		Access:         access,
		Settings:       settings,
		KoSyncStatus:   koStatus,
		LastSyncStatus: lastStatus,
	}, nil
}

func (c *syncSettingsController) Save(ctx context.Context, access backend.DownloadSettingsAccess, patch backend.SyncSettingsPatch, newAPIKey *string) (backend.SyncSettings, error) {
	if patch.IsEmpty() && newAPIKey == nil {
		return backend.SyncSettings{}, newSettingError(settingsErrSyncEmpty)
	}
	if err := backend.ValidateSyncSettingsPatch(patch); err != nil {
		return backend.SyncSettings{}, newSettingError(settingsErrSyncInvalid)
	}
	if patch.SyncYomiHost != nil {
		host := strings.TrimSpace(*patch.SyncYomiHost)
		patch.SyncYomiHost = &host
	}
	if err := c.requireAccess(ctx, access); err != nil {
		return backend.SyncSettings{}, err
	}
	return c.server.SaveSyncSettings(ctx, access, patch, newAPIKey)
}

func (c *syncSettingsController) StartSync(ctx context.Context, access backend.DownloadSettingsAccess) (backend.StartSyncResult, error) {
	if err := c.requireAccess(ctx, access); err != nil {
		return "", err
	}
	return c.server.StartSync(ctx, access)
}

func (c *syncSettingsController) RefreshLastSyncStatus(ctx context.Context, access backend.DownloadSettingsAccess) (*backend.SyncStatus, error) {
	if err := c.requireAccess(ctx, access); err != nil {
		return nil, err
	}
	return c.server.ReadLastSyncStatus(ctx, access)
}

func (c *syncSettingsController) RefreshKoSyncStatus(ctx context.Context, access backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	if err := c.requireAccess(ctx, access); err != nil {
		return backend.KoSyncStatus{}, err
	}
	return c.server.ReadKoSyncStatus(ctx, access)
}

func (c *syncSettingsController) ConnectKoSync(ctx context.Context, access backend.DownloadSettingsAccess, credentials backend.KoSyncCredentials) (backend.KoSyncConnectResult, error) {
	if err := backend.ValidateKoSyncCredentials(credentials); err != nil {
		return backend.KoSyncConnectResult{}, newSettingError(settingsErrSyncKOIncomplete)
	}
	if err := c.requireAccess(ctx, access); err != nil {
		return backend.KoSyncConnectResult{}, err
	}
	return c.server.ConnectKoSync(ctx, access, credentials)
}

func (c *syncSettingsController) DisconnectKoSync(ctx context.Context, access backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	if err := c.requireAccess(ctx, access); err != nil {
		return backend.KoSyncStatus{}, err
	}
	return c.server.DisconnectKoSync(ctx, access)
}

func (c *syncSettingsController) requireAccess(ctx context.Context, expected backend.DownloadSettingsAccess) error {
	current, err := c.server.ReadDownloadSettingsAccess(ctx)
	if err != nil {
		return newSettingError(settingsErrSyncAccessBeforeSave)
	}
	if current != expected {
		return newSettingError(settingsErrSyncAccountChanged)
	}
	return nil
}
