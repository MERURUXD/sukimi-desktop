package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

var localizedDomainErrors = []struct {
	kind    error
	message func(locales.Messages) string
}{
	{backend.ErrFileTooLarge, locales.Messages.ErrorFileTooLarge},
	{backend.ErrResponseTooLarge, locales.Messages.ErrorResponseTooLarge},
	{backend.ErrNoStoreKey, locales.Messages.ErrorStoreNoKey},
	{errImageTooLarge, locales.Messages.ErrorImageTooLarge},
	{backend.ErrSyncSettingsAccess, locales.Messages.SettingsErrorSyncSettingsAccountAccess},
	{backend.ErrSyncSettingsResponse, locales.Messages.SettingsErrorSyncSettingsResponse},
	{backend.ErrSyncSettingsRead, locales.Messages.SettingsErrorSyncLoad},
	{backend.ErrSyncSettingsSave, locales.Messages.SettingsErrorSyncSettingsWrite},
	{backend.ErrSyncSettingsUnconfirmed, locales.Messages.SettingsErrorSyncSettingsUnconfirmed},
	{backend.ErrSyncSettingsNoChanges, locales.Messages.SettingsErrorSyncEmpty},
	{backend.ErrInvalidSyncSettings, locales.Messages.SettingsErrorSyncInvalid},
	{backend.ErrKoSyncResponse, locales.Messages.SettingsErrorSyncKOResponse},
	{backend.ErrKoSyncRead, locales.Messages.SettingsErrorSyncKOLoad},
	{backend.ErrKoSyncConnect, locales.Messages.SettingsErrorSyncKOConnect},
	{backend.ErrKoSyncDisconnect, locales.Messages.SettingsErrorSyncKODisconnect},
	{backend.ErrInvalidKoSyncCredentials, locales.Messages.SettingsErrorSyncKOIncomplete},
	{backend.ErrSyncTaskResponse, locales.Messages.SettingsErrorSyncTaskResponse},
	{backend.ErrStartSync, locales.Messages.SettingsErrorSyncTaskStart},
	{backend.ErrReadSyncStatus, locales.Messages.SettingsErrorSyncLastLoad},
	{backend.ErrNoToken, locales.Messages.ErrorNoToken},
	{backend.ErrTokenSlotTaken, locales.Messages.ErrorTokenSlotTaken},
	{backend.ErrAccountUnknown, locales.Messages.ErrorAccountUnknown},
	{backend.ErrBookmarkUnconfirmed, locales.Messages.ErrorBookmarkUnconfirmed},
	{backend.ErrBadLogin, locales.Messages.AuthBadCredentials},
	{backend.ErrUnsupportedAuth, locales.Messages.AuthUnsupportedMethod},
	{backend.ErrNameTaken, locales.Messages.ErrorAccountNameTaken},
	{backend.ErrNotSupported, locales.Messages.ErrorNotSupported},
	{backend.ErrSetupRequired, locales.Messages.ErrorSetupRequired},
	{backend.ErrTooManyLogins, locales.Messages.ErrorTooManyLogins},
	{backend.ErrInvalidFilePath, locales.Messages.ErrorServerFilePath},
	{backend.ErrDefaultCategory, locales.Messages.LibraryErrorDefaultCategory},
	{backend.ErrInvalidSourceFilter, locales.Messages.BrowseFilterPathInvalid},
	{backend.ErrForbidden, locales.Messages.ErrorServerForbidden},
	{backend.ErrNotFound, locales.Messages.ErrorServerNotFound},
	{backend.ErrUnavailable, locales.Messages.ErrorServerUnavailable},
	{backend.ErrRejected, locales.Messages.ErrorServerRejectedNoDetail},
	{backend.ErrUpstream, locales.Messages.ErrorServerUpstreamNoDetail},
	{backend.ErrServerBusy, locales.Messages.ErrorServerBusy},
	{backend.ErrServer, locales.Messages.ErrorServerFailed},
	{errShelfNotReady, locales.Messages.ShelfErrorNotReady},
	{errShelfNeedsLibrary, locales.Messages.ShelfErrorNeedsLibrary},
	{errShelfWorkChanged, locales.Messages.ShelfErrorWorkChanged},
	{errNoMarkUser, locales.Messages.LibraryErrorNoMarkUser},
	{bangumi.ErrInvalidInput, locales.Messages.TrackingErrorBgmInput},
	{bangumi.ErrMissing, locales.Messages.TrackingErrorBgmMissing},
	{bangumi.ErrInvalidResponse, locales.Messages.TrackingErrorBgmResponse},
	{bangumi.ErrResponseTooLarge, locales.Messages.TrackingErrorBgmResponseSize},
	{bangumi.ErrRateLimited, locales.Messages.TrackingErrorBgmRateLimit},
	{bangumi.ErrPersistence, locales.Messages.TrackingErrorBgmCache},
}

func bookmarkMediaManifestErrorDetail(m locales.Messages, err *bookmarkmedia.ManifestError) string {
	switch {
	case err.UnsupportedVer:
		return m.BookmarkMediaUnsupportedVersion()
	case err.Quarantined:
		return m.BookmarkMediaCorrupt()
	default:
		return m.BookmarkMediaQuarantineFailed()
	}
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
	var server *backend.ServerError
	var changed *backend.StoreKeyChangedError
	var manifestErr *bookmarkmedia.ManifestError
	switch {
	case errors.As(err, &manifestErr) && manifestErr != nil:
		return bookmarkMediaManifestErrorDetail(m, manifestErr)
	case errors.As(err, &changed):
		return m.ErrorStoreKeyChanged()
	// Preserve the server detail here because it explains the upstream failure
	// or tells the user why the request was rejected.
	case errors.As(err, &server) && server.Kind == backend.ErrUpstream && strings.TrimSpace(server.Detail) != "":
		return m.ErrorServerUpstream(server.Detail)
	case errors.As(err, &server) && server.Kind == backend.ErrRejected && strings.TrimSpace(server.Detail) != "":
		return m.ErrorServerRejected(server.Detail)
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
	// A single wrapper must not force a local message back to its diagnostic
	// language. Leave joined errors to their existing handling.
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
		if localized, ok := cause.(localizedError); ok {
			return localized.text(m)
		}
	}
	for _, entry := range localizedDomainErrors {
		if errors.Is(err, entry.kind) {
			return entry.message(m)
		}
	}
	var netErr net.Error
	var urlErr *url.Error
	var syntaxErr *json.SyntaxError
	var unmarshalErr *json.UnmarshalTypeError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return m.ErrorNetworkTimeout()
	case errors.Is(err, context.Canceled):
		return m.ErrorRequestCanceled()
	// Check filesystem errors before net.Error because syscall.Errno implements net.Error.
	case errors.Is(err, fs.ErrPermission):
		return m.ErrorPermissionDenied()
	case errors.Is(err, fs.ErrNotExist):
		return m.ErrorPathNotFound()
	case errors.As(err, &urlErr) || errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return m.ErrorNetworkUnavailable()
	case errors.As(err, &syntaxErr) || errors.As(err, &unmarshalErr):
		return m.ErrorInvalidResponse()
	// Keep specific errors higher priority than these confirmation fallbacks.
	case errors.Is(err, backend.ErrMetaUnconfirmed):
		return m.ErrorMetaUnconfirmed()
	case errors.Is(err, backend.ErrIncomplete):
		return m.ErrorIncompleteResponse()
	}
	return err.Error()
}
