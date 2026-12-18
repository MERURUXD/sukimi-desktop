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

// CreateBackup exports with the server defaults. Its first result is zero because Suwayomi does not report an omission count, not because the export was verified complete.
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

// Unrecognized concrete handle types become invalid zero values. The backup client separately checks recognized handles against the session where required.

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
