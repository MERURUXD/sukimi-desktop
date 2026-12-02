package suwayomi

import (
	"context"
	"io"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var (
	_ backend.Backups        = (*Session)(nil)
	_ backend.BackupSettings = (*Session)(nil)
)

func (s *Session) ReadBackupSettingsAccess(ctx context.Context) (backend.BackupSettingsAccess, error) {
	return NewBackupClient(s).ReadSettingsAccess(ctx)
}

func (s *Session) ReadAutoBackupSettings(ctx context.Context, access backend.BackupSettingsAccess) (backend.AutoBackupSettings, error) {
	return NewBackupClient(s).ReadAutoBackupSettings(ctx, access)
}

func (s *Session) SaveAutoBackupSettings(ctx context.Context, access backend.BackupSettingsAccess, patch backend.AutoBackupSettingsPatch) (backend.AutoBackupSettings, error) {
	return NewBackupClient(s).SaveAutoBackupSettings(ctx, access, patch)
}

// CreateBackup：Suwayomi 的备份不会漏下漫画。
func (s *Session) CreateBackup(ctx context.Context, dst io.Writer) (int, error) {
	c := NewBackupClient(s)
	artifact, err := c.CreateBackup(ctx, nil)
	if err != nil {
		return 0, err
	}
	return 0, c.DownloadBackup(ctx, artifact, dst)
}

func (s *Session) ValidateBackup(ctx context.Context, file io.ReadSeeker, name string) (backend.ValidatedBackup, error) {
	v, err := NewBackupClient(s).ValidateBackup(ctx, file, name)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// 别处造的 ValidatedBackup、RestoreConfirmation、RestoreJob 断言出零值，BackupClient 认出零值无效就拒绝。

func (s *Session) ConfirmRestore(v backend.ValidatedBackup, options backend.RestoreOptions) backend.RestoreConfirmation {
	validated, _ := v.(ValidatedBackup)
	return validated.Confirm(options)
}

func (s *Session) RestoreBackup(ctx context.Context, v backend.ValidatedBackup, file io.ReadSeeker, c backend.RestoreConfirmation) (backend.RestoreJob, error) {
	validated, _ := v.(ValidatedBackup)
	confirmation, _ := c.(RestoreConfirmation)
	job, err := NewBackupClient(s).RestoreBackup(ctx, validated, file, confirmation)
	if err != nil {
		return nil, err
	}
	return job, nil
}

func (s *Session) RestoreStatus(ctx context.Context, job backend.RestoreJob) (backend.RestoreStatus, error) {
	restore, _ := job.(RestoreJob)
	return NewBackupClient(s).RestoreStatus(ctx, restore)
}
