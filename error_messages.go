package main

import (
	"errors"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

var localizedDomainErrors = []struct {
	kind    error
	message func(locales.Messages) string
}{
	{api.ErrSyncSettingsAccess, locales.Messages.SettingsErrorSyncSettingsAccountAccess},
	{api.ErrSyncSettingsResponse, locales.Messages.SettingsErrorSyncSettingsResponse},
	{api.ErrSyncSettingsRead, locales.Messages.SettingsErrorSyncLoad},
	{api.ErrSyncSettingsSave, locales.Messages.SettingsErrorSyncSettingsWrite},
	{api.ErrSyncSettingsUnconfirmed, locales.Messages.SettingsErrorSyncSettingsUnconfirmed},
	{api.ErrSyncSettingsNoChanges, locales.Messages.SettingsErrorSyncEmpty},
	{api.ErrInvalidSyncSettings, locales.Messages.SettingsErrorSyncInvalid},
	{api.ErrKoSyncResponse, locales.Messages.SettingsErrorSyncKOResponse},
	{api.ErrKoSyncRead, locales.Messages.SettingsErrorSyncKOLoad},
	{api.ErrKoSyncConnect, locales.Messages.SettingsErrorSyncKOConnect},
	{api.ErrKoSyncDisconnect, locales.Messages.SettingsErrorSyncKODisconnect},
	{api.ErrInvalidKoSyncCredentials, locales.Messages.SettingsErrorSyncKOIncomplete},
	{api.ErrSyncTaskResponse, locales.Messages.SettingsErrorSyncTaskResponse},
	{api.ErrStartSync, locales.Messages.SettingsErrorSyncTaskStart},
	{api.ErrReadSyncStatus, locales.Messages.SettingsErrorSyncLastLoad},
	{backend.ErrNoToken, locales.Messages.ErrorNoToken},
	{backend.ErrInvalidFilePath, locales.Messages.ErrorServerFilePath},
	{errNoMarkUser, locales.Messages.LibraryErrorNoMarkUser},
	{bangumi.ErrInvalidInput, locales.Messages.TrackingErrorBgmInput},
	{bangumi.ErrMissing, locales.Messages.TrackingErrorBgmMissing},
	{bangumi.ErrInvalidResponse, locales.Messages.TrackingErrorBgmResponse},
	{bangumi.ErrResponseTooLarge, locales.Messages.TrackingErrorBgmResponseSize},
	{bangumi.ErrRateLimited, locales.Messages.TrackingErrorBgmRateLimit},
	{bangumi.ErrPersistence, locales.Messages.TrackingErrorBgmCache},
}

func domainErrorDetail(m locales.Messages, err error) string {
	if detail, ok := offlineStoreErrorDetail(m, err); ok {
		return detail
	}
	var auth *backend.AuthResponseError
	var fetch *backend.FileStatusError
	var token *backend.TokenSaveError
	var bgm *bangumi.HTTPError
	var request *bangumi.RequestError
	switch {
	case errors.As(err, &auth):
		if auth.StatusCode != 0 {
			return m.ErrorAuthHTTPStatus(strconv.Itoa(auth.StatusCode))
		}
		return m.ErrorAuthResponse()
	case errors.As(err, &fetch):
		return m.ErrorServerFileStatus(fetch.Path, fetch.Status)
	case errors.As(err, &token):
		return m.ErrorTokenSave(errorDetail(m, token.Unwrap()))
	case errors.As(err, &bgm):
		return m.TrackingErrorBgmHTTP(strconv.Itoa(bgm.StatusCode))
	case errors.As(err, &request):
		detail := errorDetail(m, request.Unwrap())
		if request.Reading {
			return m.TrackingErrorBgmResponseRead(detail)
		}
		return m.TrackingErrorBgmRequest(detail)
	}
	for _, entry := range localizedDomainErrors {
		if errors.Is(err, entry.kind) {
			return entry.message(m)
		}
	}
	return err.Error()
}
