package main

import (
	"context"
	"io"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
)

// backupController 是设置页将来接入备份功能时的窄适配层，不把备份状态塞进 app。
type backupController struct {
	client *api.BackupClient
}

type backupSettingsSnapshot struct {
	Access   api.BackupSettingsAccess
	Settings api.AutoBackupSettings
}

func newBackupController(session *api.Session) *backupController {
	return &backupController{client: api.NewBackupClient(session)}
}

func (c *backupController) loadSettings(ctx context.Context) (backupSettingsSnapshot, error) {
	access, err := c.client.ReadSettingsAccess(ctx)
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
	access api.BackupSettingsAccess,
	patch api.AutoBackupSettingsPatch,
) (api.AutoBackupSettings, error) {
	return c.client.SaveAutoBackupSettings(ctx, access, patch)
}

func (c *backupController) createAndDownload(ctx context.Context, dst io.Writer) (string, error) {
	artifact, err := c.client.CreateBackup(ctx, nil)
	if err != nil {
		return "", err
	}
	if err := c.client.DownloadBackup(ctx, artifact, dst); err != nil {
		return "", err
	}
	return artifact.Name(), nil
}

func (c *backupController) validate(
	ctx context.Context,
	file io.ReadSeeker,
	name string,
) (api.ValidatedBackup, error) {
	return c.client.ValidateBackup(ctx, file, name)
}

func (c *backupController) confirm(validated api.ValidatedBackup, options api.RestoreOptions) api.RestoreConfirmation {
	return validated.Confirm(options)
}

func (c *backupController) restore(
	ctx context.Context,
	validated api.ValidatedBackup,
	file io.ReadSeeker,
	confirmation api.RestoreConfirmation,
) (api.RestoreJob, error) {
	return c.client.RestoreBackup(ctx, validated, file, confirmation)
}

func (c *backupController) status(ctx context.Context, job api.RestoreJob) (api.RestoreStatus, error) {
	return c.client.RestoreStatus(ctx, job)
}
