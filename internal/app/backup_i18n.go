package app

import (
	"errors"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

var backupErrorMessages = [...]struct {
	kind    error
	message catalogError
}{
	{backend.ErrBackupNoSession, locales.Messages.SettingsBackupErrorNoSession},
	{backend.ErrBackupSettingsAccess, locales.Messages.SettingsBackupErrorSettingsAccess},
	{backend.ErrBackupSettings, locales.Messages.SettingsBackupErrorSettings},
	{backend.ErrBackupPermission, locales.Messages.SettingsBackupErrorPermission},
	{backend.ErrBackupSettingsChanged, locales.Messages.SettingsBackupErrorSettingsChanged},
	{backend.ErrBackupLegacyUserSwitch, locales.Messages.SettingsBackupErrorLegacyUserSwitch},
	{backend.ErrBackupInvalidPatch, locales.Messages.SettingsBackupErrorInvalidPatch},
	{backend.ErrBackupNoChanges, locales.Messages.SettingsBackupErrorNoChanges},
	{backend.ErrBackupNotConfirmed, locales.Messages.SettingsBackupErrorNotConfirmed},
	{backend.ErrBackupRequestFailed, locales.Messages.SettingsBackupErrorRequestFailed},
	{backend.ErrBackupResponseTooLarge, locales.Messages.SettingsBackupErrorResponseTooLarge},
	{backend.ErrBackupURL, locales.Messages.SettingsBackupErrorURL},
	{backend.ErrBackupCrossOrigin, locales.Messages.SettingsBackupErrorCrossOrigin},
	{backend.ErrBackupDownloadFailed, locales.Messages.SettingsBackupErrorDownloadFailed},
	{backend.ErrBackupDownloadWrite, locales.Messages.SettingsBackupErrorDownloadWrite},
	{backend.ErrBackupTooLarge, locales.Messages.SettingsBackupErrorTooLarge},
	{backend.ErrBackupEmpty, locales.Messages.SettingsBackupErrorEmpty},
	{backend.ErrBackupChanged, locales.Messages.SettingsBackupErrorChanged},
	{backend.ErrBackupSessionChanged, locales.Messages.SettingsBackupErrorSessionChanged},
	{backend.ErrBackupValidation, locales.Messages.SettingsBackupErrorValidation},
	{backend.ErrBackupUnreadable, locales.Messages.SettingsBackupErrorUnreadable},
	{backend.ErrBackupValidationResult, locales.Messages.SettingsBackupErrorValidationResult},
	{backend.ErrBackupConfirmation, locales.Messages.SettingsBackupErrorConfirmation},
	{backend.ErrBackupUploadFailed, locales.Messages.SettingsBackupErrorUploadFailed},
	{backend.ErrBackupUploadUnauth, locales.Messages.SettingsBackupErrorUploadUnauth},
	{backend.ErrBackupRestoreFailed, locales.Messages.SettingsBackupErrorRestoreFailed},
	{backend.ErrBackupRestoreUnconfirmed, locales.Messages.SettingsRestoreUnconfirmed},
	{backend.ErrBackupRestoreResult, locales.Messages.SettingsBackupErrorRestoreResult},
	{backend.ErrBackupRestoreStatus, locales.Messages.SettingsBackupErrorRestoreStatus},
	{backend.ErrBackupRestoreState, locales.Messages.SettingsBackupErrorRestoreState},
}

func backupErrorDetail(m locales.Messages, err error) string {
	for _, entry := range backupErrorMessages {
		if errors.Is(err, entry.kind) {
			return entry.message(m)
		}
	}
	return errorDetail(m, err)
}
