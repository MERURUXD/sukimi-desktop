package main

import (
	"context"
	"io"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type backupController struct {
	client backend.Backups
}

type backupSettingsSnapshot struct {
	Access   backend.BackupSettingsAccess
	Settings backend.AutoBackupSettings
}

func (c *backupController) loadSettings(ctx context.Context) (backupSettingsSnapshot, error) {
	access, err := c.client.ReadBackupSettingsAccess(ctx)
	if err != nil {
		return backupSettingsSnapshot{}, err
	}
	if !access.CanManageGlobal {
		return backupSettingsSnapshot{Access: access}, nil
	}
	settings, err := c.client.ReadAutoBackupSettings(ctx, access)
	if err != nil {
		return backupSettingsSnapshot{}, err
	}
	return backupSettingsSnapshot{Access: access, Settings: settings}, nil
}

func (c *backupController) saveSettings(
	ctx context.Context,
	access backend.BackupSettingsAccess,
	patch backend.AutoBackupSettingsPatch,
) (backend.AutoBackupSettings, error) {
	return c.client.SaveAutoBackupSettings(ctx, access, patch)
}

func (c *backupController) createAndDownload(ctx context.Context, dst io.Writer) (string, error) {
	return c.client.CreateBackup(ctx, dst)
}

func (c *backupController) validate(
	ctx context.Context,
	file io.ReadSeeker,
	name string,
) (backend.ValidatedBackup, error) {
	return c.client.ValidateBackup(ctx, file, name)
}

func (c *backupController) confirm(validated backend.ValidatedBackup, options backend.RestoreOptions) backend.RestoreConfirmation {
	return c.client.ConfirmRestore(validated, options)
}

func (c *backupController) restore(
	ctx context.Context,
	validated backend.ValidatedBackup,
	file io.ReadSeeker,
	confirmation backend.RestoreConfirmation,
) (backend.RestoreJob, error) {
	return c.client.RestoreBackup(ctx, validated, file, confirmation)
}

func (c *backupController) status(ctx context.Context, job backend.RestoreJob) (backend.RestoreStatus, error) {
	return c.client.RestoreStatus(ctx, job)
}
