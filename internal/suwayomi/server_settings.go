package suwayomi

import (
	"context"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var (
	_ backend.DownloadSettings      = (*Session)(nil)
	_ backend.LibrarySourceSettings = (*Session)(nil)
	_ backend.Sync                  = (*Session)(nil)
)

func (s *Session) ReadDownloadSettingsAccess(ctx context.Context) (backend.DownloadSettingsAccess, error) {
	return ReadDownloadSettingsAccess(ctx, s)
}

func (s *Session) ReadGlobalDownloadSettings(ctx context.Context) (backend.GlobalDownloadSettings, error) {
	return ReadGlobalDownloadSettings(ctx, s)
}

func (s *Session) ReadPersonalDownloadSettings(ctx context.Context, legacy bool) (backend.PersonalDownloadSettings, error) {
	return ReadPersonalDownloadSettings(ctx, s, legacy)
}

func (s *Session) SaveGlobalDownloadSettings(ctx context.Context, p backend.GlobalDownloadSettingsPatch) (backend.GlobalDownloadSettings, error) {
	return SaveGlobalDownloadSettings(ctx, s, p)
}

func (s *Session) SavePersonalDownloadSettings(ctx context.Context, legacy bool, p backend.PersonalDownloadSettingsPatch) (backend.PersonalDownloadSettings, error) {
	return SavePersonalDownloadSettings(ctx, s, legacy, p)
}

func (s *Session) ReadLibrarySourceSettingsAccess(ctx context.Context) (backend.LibrarySourceSettingsAccess, error) {
	return ReadLibrarySourceSettingsAccess(ctx, s)
}

func (s *Session) ReadLibrarySourceSettings(ctx context.Context, access backend.LibrarySourceSettingsAccess) (backend.LibrarySourceSettingsSnapshot, error) {
	return ReadLibrarySourceSettings(ctx, s, access)
}

func (s *Session) SaveGlobalLibrarySourceSettings(ctx context.Context, p backend.GlobalLibrarySourceSettingsPatch) (backend.GlobalLibrarySourceSettings, error) {
	return SaveGlobalLibrarySourceSettings(ctx, s, p)
}

func (s *Session) SavePersonalLibraryUpdateSettings(ctx context.Context, legacy bool, p backend.PersonalLibraryUpdateSettingsPatch) (backend.PersonalLibraryUpdateSettings, error) {
	return SavePersonalLibraryUpdateSettings(ctx, s, legacy, p)
}

func (s *Session) ReadSyncSettings(ctx context.Context, access backend.DownloadSettingsAccess) (backend.SyncSettings, error) {
	return ReadSyncSettings(ctx, s, access)
}

func (s *Session) SaveSyncSettings(ctx context.Context, access backend.DownloadSettingsAccess, p backend.SyncSettingsPatch, newAPIKey *string) (backend.SyncSettings, error) {
	return SaveSyncSettings(ctx, s, access, p, newAPIKey)
}

func (s *Session) ReadKoSyncStatus(ctx context.Context, access backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	return ReadKoSyncStatus(ctx, s, access)
}

func (s *Session) ConnectKoSync(ctx context.Context, access backend.DownloadSettingsAccess, credentials backend.KoSyncCredentials) (backend.KoSyncConnectResult, error) {
	return ConnectKoSync(ctx, s, access, credentials)
}

func (s *Session) DisconnectKoSync(ctx context.Context, access backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	return DisconnectKoSync(ctx, s, access)
}

func (s *Session) StartSync(ctx context.Context, access backend.DownloadSettingsAccess) (backend.StartSyncResult, error) {
	return StartSync(ctx, s, access)
}

func (s *Session) ReadLastSyncStatus(ctx context.Context, access backend.DownloadSettingsAccess) (*backend.SyncStatus, error) {
	return ReadLastSyncStatus(ctx, s, access)
}
