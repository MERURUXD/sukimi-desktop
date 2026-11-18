package main

import (
	"context"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

type syncSettingsSnapshot struct {
	Access         api.DownloadSettingsAccess
	Settings       api.SyncSettings
	KoSyncStatus   api.KoSyncStatus
	LastSyncStatus *api.SyncStatus
}

type syncSettingsBackend interface {
	ReadAccess(context.Context) (api.DownloadSettingsAccess, error)
	ReadSettings(context.Context, api.DownloadSettingsAccess) (api.SyncSettings, error)
	SaveSettings(context.Context, api.DownloadSettingsAccess, api.SyncSettingsPatch, *string) (api.SyncSettings, error)
	ReadKoSyncStatus(context.Context, api.DownloadSettingsAccess) (api.KoSyncStatus, error)
	ConnectKoSync(context.Context, api.DownloadSettingsAccess, api.KoSyncCredentials) (api.KoSyncConnectResult, error)
	DisconnectKoSync(context.Context, api.DownloadSettingsAccess) (api.KoSyncStatus, error)
	StartSync(context.Context, api.DownloadSettingsAccess) (api.StartSyncResult, error)
	ReadLastSyncStatus(context.Context, api.DownloadSettingsAccess) (*api.SyncStatus, error)
}

type graphqlSyncSettingsBackend struct {
	client graphql.Client
}

func (b graphqlSyncSettingsBackend) ReadAccess(ctx context.Context) (api.DownloadSettingsAccess, error) {
	return api.ReadDownloadSettingsAccess(ctx, b.client)
}

func (b graphqlSyncSettingsBackend) ReadSettings(ctx context.Context, access api.DownloadSettingsAccess) (api.SyncSettings, error) {
	return api.ReadSyncSettings(ctx, b.client, access)
}

func (b graphqlSyncSettingsBackend) SaveSettings(ctx context.Context, access api.DownloadSettingsAccess, patch api.SyncSettingsPatch, newAPIKey *string) (api.SyncSettings, error) {
	return api.SaveSyncSettings(ctx, b.client, access, patch, newAPIKey)
}

func (b graphqlSyncSettingsBackend) ReadKoSyncStatus(ctx context.Context, access api.DownloadSettingsAccess) (api.KoSyncStatus, error) {
	return api.ReadKoSyncStatus(ctx, b.client, access)
}

func (b graphqlSyncSettingsBackend) ConnectKoSync(ctx context.Context, access api.DownloadSettingsAccess, credentials api.KoSyncCredentials) (api.KoSyncConnectResult, error) {
	return api.ConnectKoSync(ctx, b.client, access, credentials)
}

func (b graphqlSyncSettingsBackend) DisconnectKoSync(ctx context.Context, access api.DownloadSettingsAccess) (api.KoSyncStatus, error) {
	return api.DisconnectKoSync(ctx, b.client, access)
}

func (b graphqlSyncSettingsBackend) StartSync(ctx context.Context, access api.DownloadSettingsAccess) (api.StartSyncResult, error) {
	return api.StartSync(ctx, b.client, access)
}

func (b graphqlSyncSettingsBackend) ReadLastSyncStatus(ctx context.Context, access api.DownloadSettingsAccess) (*api.SyncStatus, error) {
	return api.ReadLastSyncStatus(ctx, b.client, access)
}

type syncSettingsController struct {
	backend syncSettingsBackend
}

func newSyncSettingsController(client graphql.Client) *syncSettingsController {
	return newSyncSettingsControllerWithBackend(graphqlSyncSettingsBackend{client: client})
}

func newSyncSettingsControllerWithBackend(backend syncSettingsBackend) *syncSettingsController {
	return &syncSettingsController{backend: backend}
}

func (c *syncSettingsController) Load(ctx context.Context) (syncSettingsSnapshot, error) {
	access, err := c.backend.ReadAccess(ctx)
	if err != nil {
		return syncSettingsSnapshot{}, newSettingError(settingsErrSyncAccess, "未能确认同步设置权限")
	}
	settings, err := c.backend.ReadSettings(ctx, access)
	if err != nil {
		return syncSettingsSnapshot{}, newSettingError(settingsErrSyncLoad, "未能载入同步设置")
	}
	koStatus, err := c.backend.ReadKoSyncStatus(ctx, access)
	if err != nil {
		return syncSettingsSnapshot{}, newSettingError(settingsErrSyncKOLoad, "未能载入 KOReader 同步状态")
	}
	lastStatus, err := c.backend.ReadLastSyncStatus(ctx, access)
	if err != nil {
		return syncSettingsSnapshot{}, newSettingError(settingsErrSyncLastLoad, "未能载入上次同步状态")
	}
	return syncSettingsSnapshot{
		Access:         access,
		Settings:       settings,
		KoSyncStatus:   koStatus,
		LastSyncStatus: lastStatus,
	}, nil
}

func (c *syncSettingsController) Save(ctx context.Context, access api.DownloadSettingsAccess, patch api.SyncSettingsPatch, newAPIKey *string) (api.SyncSettings, error) {
	if patch.IsEmpty() && newAPIKey == nil {
		return api.SyncSettings{}, newSettingError(settingsErrSyncEmpty, "没有要保存的同步设置")
	}
	if err := api.ValidateSyncSettingsPatch(patch); err != nil {
		return api.SyncSettings{}, newSettingError(settingsErrSyncInvalid, "同步设置值无效")
	}
	if patch.SyncYomiHost != nil {
		host := strings.TrimSpace(*patch.SyncYomiHost)
		patch.SyncYomiHost = &host
	}
	if err := c.requireAccess(ctx, access); err != nil {
		return api.SyncSettings{}, err
	}
	return c.backend.SaveSettings(ctx, access, patch, newAPIKey)
}

func (c *syncSettingsController) StartSync(ctx context.Context, access api.DownloadSettingsAccess) (api.StartSyncResult, error) {
	if err := c.requireAccess(ctx, access); err != nil {
		return "", err
	}
	return c.backend.StartSync(ctx, access)
}

func (c *syncSettingsController) RefreshLastSyncStatus(ctx context.Context, access api.DownloadSettingsAccess) (*api.SyncStatus, error) {
	if err := c.requireAccess(ctx, access); err != nil {
		return nil, err
	}
	return c.backend.ReadLastSyncStatus(ctx, access)
}

func (c *syncSettingsController) RefreshKoSyncStatus(ctx context.Context, access api.DownloadSettingsAccess) (api.KoSyncStatus, error) {
	if err := c.requireAccess(ctx, access); err != nil {
		return api.KoSyncStatus{}, err
	}
	return c.backend.ReadKoSyncStatus(ctx, access)
}

func (c *syncSettingsController) ConnectKoSync(ctx context.Context, access api.DownloadSettingsAccess, credentials api.KoSyncCredentials) (api.KoSyncConnectResult, error) {
	if err := api.ValidateKoSyncCredentials(credentials); err != nil {
		return api.KoSyncConnectResult{}, newSettingError(settingsErrSyncKOIncomplete, "KOReader 同步账号信息不完整")
	}
	if err := c.requireAccess(ctx, access); err != nil {
		return api.KoSyncConnectResult{}, err
	}
	return c.backend.ConnectKoSync(ctx, access, credentials)
}

func (c *syncSettingsController) DisconnectKoSync(ctx context.Context, access api.DownloadSettingsAccess) (api.KoSyncStatus, error) {
	if err := c.requireAccess(ctx, access); err != nil {
		return api.KoSyncStatus{}, err
	}
	return c.backend.DisconnectKoSync(ctx, access)
}

func (c *syncSettingsController) requireAccess(ctx context.Context, expected api.DownloadSettingsAccess) error {
	current, err := c.backend.ReadAccess(ctx)
	if err != nil {
		return newSettingError(settingsErrSyncAccessBeforeSave, "未能确认同步设置权限，未发出请求")
	}
	if current != expected {
		return newSettingError(settingsErrSyncAccountChanged, "同步设置账号或权限已变化，请重新载入")
	}
	return nil
}
