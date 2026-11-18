package main

import (
	"errors"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

var backupErrorMessages = [...]struct {
	kind    error
	message catalogError
}{
	{api.ErrBackupNoSession, locales.Messages.SettingsBackupErrorNoSession},
	{api.ErrBackupSettingsAccess, locales.Messages.SettingsBackupErrorSettingsAccess},
	{api.ErrBackupSettings, locales.Messages.SettingsBackupErrorSettings},
	{api.ErrBackupPermission, locales.Messages.SettingsBackupErrorPermission},
	{api.ErrBackupSettingsChanged, locales.Messages.SettingsBackupErrorSettingsChanged},
	{api.ErrBackupLegacyUserSwitch, locales.Messages.SettingsBackupErrorLegacyUserSwitch},
	{api.ErrBackupInvalidPatch, locales.Messages.SettingsBackupErrorInvalidPatch},
	{api.ErrBackupNoChanges, locales.Messages.SettingsBackupErrorNoChanges},
	{api.ErrBackupNotConfirmed, locales.Messages.SettingsBackupErrorNotConfirmed},
	{api.ErrBackupRequestFailed, locales.Messages.SettingsBackupErrorRequestFailed},
	{api.ErrBackupResponseTooLarge, locales.Messages.SettingsBackupErrorResponseTooLarge},
	{api.ErrBackupURL, locales.Messages.SettingsBackupErrorURL},
	{api.ErrBackupCrossOrigin, locales.Messages.SettingsBackupErrorCrossOrigin},
	{api.ErrBackupDownloadFailed, locales.Messages.SettingsBackupErrorDownloadFailed},
	{api.ErrBackupDownloadWrite, locales.Messages.SettingsBackupErrorDownloadWrite},
	{api.ErrBackupTooLarge, locales.Messages.SettingsBackupErrorTooLarge},
	{api.ErrBackupEmpty, locales.Messages.SettingsBackupErrorEmpty},
	{api.ErrBackupChanged, locales.Messages.SettingsBackupErrorChanged},
	{api.ErrBackupSessionChanged, locales.Messages.SettingsBackupErrorSessionChanged},
	{api.ErrBackupValidation, locales.Messages.SettingsBackupErrorValidation},
	{api.ErrBackupValidationResult, locales.Messages.SettingsBackupErrorValidationResult},
	{api.ErrBackupConfirmation, locales.Messages.SettingsBackupErrorConfirmation},
	{api.ErrBackupUploadFailed, locales.Messages.SettingsBackupErrorUploadFailed},
	{api.ErrBackupUploadUnauth, locales.Messages.SettingsBackupErrorUploadUnauth},
	{api.ErrBackupRestoreFailed, locales.Messages.SettingsBackupErrorRestoreFailed},
	{api.ErrBackupRestoreResult, locales.Messages.SettingsBackupErrorRestoreResult},
	{api.ErrBackupRestoreStatus, locales.Messages.SettingsBackupErrorRestoreStatus},
	{api.ErrBackupRestoreState, locales.Messages.SettingsBackupErrorRestoreState},
}

func backupErrorDetail(m locales.Messages, err error) string {
	for _, entry := range backupErrorMessages {
		if errors.Is(err, entry.kind) {
			return entry.message(m)
		}
	}
	return errorDetail(m, err)
}
