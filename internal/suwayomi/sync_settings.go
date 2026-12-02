package suwayomi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const syncSettingsSelection = `
  syncYomiEnabled
  syncYomiHost
  syncInterval
  syncDataManga
  syncDataChapters
  syncDataHistory
  syncDataCategories
  syncDataTracking
  koreaderSyncChecksumMethod
  koreaderSyncPercentageTolerance
  koreaderSyncStrategyForward
  koreaderSyncStrategyBackward
`

const syncSettingsUserReadOperation = `
query SyncSettingsUserRead {
  userSettings {
` + syncSettingsSelection + `
  }
}
`

const syncSettingsLegacyReadOperation = `
query SyncSettingsLegacyRead {
  settings {
` + syncSettingsSelection + `
  }
}
`

const syncSettingsUserSaveOperation = `
mutation SyncSettingsUserSave($patch: PartialUserSettingsTypeInput!) {
  setUserSettings(input: {userSettings: $patch}) {
    userSettings {
` + syncSettingsSelection + `
    }
  }
}
`

const syncSettingsLegacySaveOperation = `
mutation SyncSettingsLegacySave($patch: PartialSettingsTypeInput!) {
  setSettings(input: {settings: $patch}) {
    settings {
` + syncSettingsSelection + `
    }
  }
}
`

const koSyncStatusOperation = `
query KoSyncStatus {
  koSyncStatus {
    isLoggedIn
    serverAddress
    username
  }
}
`

const connectKoSyncOperation = `
mutation ConnectKoSync($input: ConnectKoSyncAccountInput!) {
  connectKoSyncAccount(input: $input) {
    status {
      isLoggedIn
      serverAddress
      username
    }
  }
}
`

const disconnectKoSyncOperation = `
mutation DisconnectKoSync {
  logoutKoSyncAccount(input: {}) {
    status {
      isLoggedIn
      serverAddress
      username
    }
  }
}
`

const startSyncOperation = `
mutation StartSync {
  startSync(input: {}) {
    result
  }
}
`

const lastSyncStatusOperation = `
query LastSyncStatus {
  lastSyncStatus {
    state
    startDate
    endDate
  }
}
`

func ReadSyncSettings(ctx context.Context, c graphql.Client, access backend.DownloadSettingsAccess) (backend.SyncSettings, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return backend.SyncSettings{}, err
	}

	if access.Legacy {
		var data syncSettingsLegacyReadResponse
		err := c.MakeRequest(ctx, &graphql.Request{
			OpName: "SyncSettingsLegacyRead",
			Query:  syncSettingsLegacyReadOperation,
		}, &graphql.Response{Data: &data})
		if err != nil {
			return backend.SyncSettings{}, syncSettingsError(err, backend.ErrSyncSettingsRead)
		}
		return syncSettingsFromWire(data.Settings)
	}

	var data syncSettingsUserReadResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "SyncSettingsUserRead",
		Query:  syncSettingsUserReadOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return backend.SyncSettings{}, syncSettingsError(err, backend.ErrSyncSettingsRead)
	}
	return syncSettingsFromWire(data.UserSettings)
}

func SaveSyncSettings(
	ctx context.Context,
	c graphql.Client,
	access backend.DownloadSettingsAccess,
	patch backend.SyncSettingsPatch,
	newAPIKey *string,
) (backend.SyncSettings, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return backend.SyncSettings{}, err
	}
	if err := backend.ValidateSyncSettingsPatch(patch); err != nil {
		return backend.SyncSettings{}, err
	}
	if patch.IsEmpty() && newAPIKey == nil {
		return backend.SyncSettings{}, backend.ErrSyncSettingsNoChanges
	}

	variables := syncSettingsPatchVariables(patch, newAPIKey)
	var settings *syncSettingsWire
	if access.Legacy {
		var data syncSettingsLegacySaveResponse
		err := c.MakeRequest(ctx, &graphql.Request{
			OpName:    "SyncSettingsLegacySave",
			Query:     syncSettingsLegacySaveOperation,
			Variables: map[string]any{"patch": variables},
		}, &graphql.Response{Data: &data})
		if err != nil {
			return backend.SyncSettings{}, syncSettingsError(err, backend.ErrSyncSettingsSave)
		}
		if data.SetSettings == nil {
			return backend.SyncSettings{}, backend.ErrSyncSettingsResponse
		}
		settings = data.SetSettings.Settings
	} else {
		var data syncSettingsUserSaveResponse
		err := c.MakeRequest(ctx, &graphql.Request{
			OpName:    "SyncSettingsUserSave",
			Query:     syncSettingsUserSaveOperation,
			Variables: map[string]any{"patch": variables},
		}, &graphql.Response{Data: &data})
		if err != nil {
			return backend.SyncSettings{}, syncSettingsError(err, backend.ErrSyncSettingsSave)
		}
		if data.SetUserSettings == nil {
			return backend.SyncSettings{}, backend.ErrSyncSettingsResponse
		}
		settings = data.SetUserSettings.UserSettings
	}

	value, err := syncSettingsFromWire(settings)
	if err != nil {
		return backend.SyncSettings{}, err
	}
	if !matchesSyncSettingsPatch(value, patch) {
		return backend.SyncSettings{}, backend.ErrSyncSettingsUnconfirmed
	}
	return value, nil
}

func ReadKoSyncStatus(ctx context.Context, c graphql.Client, access backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return backend.KoSyncStatus{}, err
	}
	var data koSyncStatusResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "KoSyncStatus",
		Query:  koSyncStatusOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return backend.KoSyncStatus{}, syncSettingsError(err, backend.ErrKoSyncRead)
	}
	return koSyncStatusFromWire(data.KoSyncStatus)
}

func ConnectKoSync(ctx context.Context, c graphql.Client, access backend.DownloadSettingsAccess, credentials backend.KoSyncCredentials) (backend.KoSyncConnectResult, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return backend.KoSyncConnectResult{}, err
	}
	if err := backend.ValidateKoSyncCredentials(credentials); err != nil {
		return backend.KoSyncConnectResult{}, err
	}

	var data connectKoSyncResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "ConnectKoSync",
		Query:  connectKoSyncOperation,
		Variables: map[string]any{"input": map[string]any{
			"serverAddress": credentials.ServerAddress,
			"username":      credentials.Username,
			"password":      credentials.Password,
		}},
	}, &graphql.Response{Data: &data})
	if err != nil {
		return backend.KoSyncConnectResult{}, syncSettingsError(err, backend.ErrKoSyncConnect)
	}
	if data.ConnectKoSyncAccount == nil {
		return backend.KoSyncConnectResult{}, backend.ErrKoSyncResponse
	}
	status, err := koSyncStatusFromWire(data.ConnectKoSyncAccount.Status)
	if err != nil {
		return backend.KoSyncConnectResult{}, err
	}
	result := backend.KoSyncConnectResult{Status: status}
	if !status.IsLoggedIn {
		result.FailureMessage = "连接 KOReader 同步账号失败"
	}
	return result, nil
}

func DisconnectKoSync(ctx context.Context, c graphql.Client, access backend.DownloadSettingsAccess) (backend.KoSyncStatus, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return backend.KoSyncStatus{}, err
	}
	var data disconnectKoSyncResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "DisconnectKoSync",
		Query:  disconnectKoSyncOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return backend.KoSyncStatus{}, syncSettingsError(err, backend.ErrKoSyncDisconnect)
	}
	if data.LogoutKoSyncAccount == nil {
		return backend.KoSyncStatus{}, backend.ErrKoSyncResponse
	}
	return koSyncStatusFromWire(data.LogoutKoSyncAccount.Status)
}

func StartSync(ctx context.Context, c graphql.Client, access backend.DownloadSettingsAccess) (backend.StartSyncResult, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return "", err
	}
	var data startSyncResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "StartSync",
		Query:  startSyncOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return "", syncSettingsError(err, backend.ErrStartSync)
	}
	if data.StartSync == nil || data.StartSync.Result == nil {
		return "", backend.ErrSyncTaskResponse
	}
	result := backend.StartSyncResult(*data.StartSync.Result)
	switch result {
	case backend.StartSyncSuccess, backend.StartSyncInProgress, backend.StartSyncDisabled:
		return result, nil
	default:
		return "", backend.ErrSyncTaskResponse
	}
}

func ReadLastSyncStatus(ctx context.Context, c graphql.Client, access backend.DownloadSettingsAccess) (*backend.SyncStatus, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return nil, err
	}
	var data lastSyncStatusResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "LastSyncStatus",
		Query:  lastSyncStatusOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return nil, syncSettingsError(err, backend.ErrReadSyncStatus)
	}
	if data.LastSyncStatus == nil {
		return nil, backend.ErrSyncTaskResponse
	}
	if bytes.Equal(bytes.TrimSpace(data.LastSyncStatus), []byte("null")) {
		return nil, nil
	}
	var wire syncStatusWire
	if err := json.Unmarshal(data.LastSyncStatus, &wire); err != nil {
		return nil, backend.ErrSyncTaskResponse
	}
	status, err := wire.value()
	if err != nil {
		return nil, err
	}
	return &status, nil
}

func validateSyncSettingsAccess(access backend.DownloadSettingsAccess) error {
	if access.Legacy {
		if !access.CanManageGlobal {
			return backend.ErrSyncSettingsAccess
		}
		return nil
	}
	if access.UserID <= 0 {
		return backend.ErrSyncSettingsAccess
	}
	return nil
}

type syncSettingsUserReadResponse struct {
	UserSettings *syncSettingsWire `json:"userSettings"`
}

type syncSettingsLegacyReadResponse struct {
	Settings *syncSettingsWire `json:"settings"`
}

type syncSettingsUserSaveResponse struct {
	SetUserSettings *struct {
		UserSettings *syncSettingsWire `json:"userSettings"`
	} `json:"setUserSettings"`
}

type syncSettingsLegacySaveResponse struct {
	SetSettings *struct {
		Settings *syncSettingsWire `json:"settings"`
	} `json:"setSettings"`
}

type syncSettingsWire struct {
	SyncYomiEnabled                 *bool    `json:"syncYomiEnabled"`
	SyncYomiHost                    *string  `json:"syncYomiHost"`
	SyncInterval                    *string  `json:"syncInterval"`
	SyncDataManga                   *bool    `json:"syncDataManga"`
	SyncDataChapters                *bool    `json:"syncDataChapters"`
	SyncDataHistory                 *bool    `json:"syncDataHistory"`
	SyncDataCategories              *bool    `json:"syncDataCategories"`
	SyncDataTracking                *bool    `json:"syncDataTracking"`
	KoreaderSyncChecksumMethod      *string  `json:"koreaderSyncChecksumMethod"`
	KoreaderSyncPercentageTolerance *float64 `json:"koreaderSyncPercentageTolerance"`
	KoreaderSyncStrategyForward     *string  `json:"koreaderSyncStrategyForward"`
	KoreaderSyncStrategyBackward    *string  `json:"koreaderSyncStrategyBackward"`
}

func syncSettingsFromWire(wire *syncSettingsWire) (backend.SyncSettings, error) {
	if wire == nil ||
		wire.SyncYomiEnabled == nil ||
		wire.SyncYomiHost == nil ||
		wire.SyncInterval == nil ||
		wire.SyncDataManga == nil ||
		wire.SyncDataChapters == nil ||
		wire.SyncDataHistory == nil ||
		wire.SyncDataCategories == nil ||
		wire.SyncDataTracking == nil ||
		wire.KoreaderSyncChecksumMethod == nil ||
		wire.KoreaderSyncPercentageTolerance == nil ||
		wire.KoreaderSyncStrategyForward == nil ||
		wire.KoreaderSyncStrategyBackward == nil {
		return backend.SyncSettings{}, backend.ErrSyncSettingsResponse
	}

	checksum := backend.KoreaderSyncChecksumMethod(*wire.KoreaderSyncChecksumMethod)
	forward := backend.KoreaderSyncConflictStrategy(*wire.KoreaderSyncStrategyForward)
	backward := backend.KoreaderSyncConflictStrategy(*wire.KoreaderSyncStrategyBackward)
	tolerance := *wire.KoreaderSyncPercentageTolerance
	if !checksum.Valid() ||
		!forward.Valid() ||
		!backward.Valid() ||
		!backend.ValidSyncInterval(*wire.SyncInterval) ||
		math.IsNaN(tolerance) ||
		math.IsInf(tolerance, 0) ||
		tolerance < 0 ||
		tolerance > 1 {
		return backend.SyncSettings{}, backend.ErrSyncSettingsResponse
	}

	return backend.SyncSettings{
		SyncYomi: backend.SyncYomiSettings{
			Enabled:  *wire.SyncYomiEnabled,
			Host:     *wire.SyncYomiHost,
			Interval: *wire.SyncInterval,
			Data: backend.SyncDataSelection{
				Manga:      *wire.SyncDataManga,
				Chapters:   *wire.SyncDataChapters,
				History:    *wire.SyncDataHistory,
				Categories: *wire.SyncDataCategories,
				Tracking:   *wire.SyncDataTracking,
			},
		},
		KOReader: backend.KoreaderSettings{
			ChecksumMethod:      checksum,
			PercentageTolerance: tolerance,
			StrategyForward:     forward,
			StrategyBackward:    backward,
		},
	}, nil
}

func syncSettingsPatchVariables(patch backend.SyncSettingsPatch, newAPIKey *string) map[string]any {
	variables := map[string]any{}
	if patch.SyncYomiEnabled != nil {
		variables["syncYomiEnabled"] = *patch.SyncYomiEnabled
	}
	if patch.SyncYomiHost != nil {
		variables["syncYomiHost"] = *patch.SyncYomiHost
	}
	if patch.SyncInterval != nil {
		variables["syncInterval"] = *patch.SyncInterval
	}
	if patch.SyncDataManga != nil {
		variables["syncDataManga"] = *patch.SyncDataManga
	}
	if patch.SyncDataChapters != nil {
		variables["syncDataChapters"] = *patch.SyncDataChapters
	}
	if patch.SyncDataHistory != nil {
		variables["syncDataHistory"] = *patch.SyncDataHistory
	}
	if patch.SyncDataCategories != nil {
		variables["syncDataCategories"] = *patch.SyncDataCategories
	}
	if patch.SyncDataTracking != nil {
		variables["syncDataTracking"] = *patch.SyncDataTracking
	}
	if patch.KoreaderSyncChecksumMethod != nil {
		variables["koreaderSyncChecksumMethod"] = string(*patch.KoreaderSyncChecksumMethod)
	}
	if patch.KoreaderSyncPercentageTolerance != nil {
		variables["koreaderSyncPercentageTolerance"] = *patch.KoreaderSyncPercentageTolerance
	}
	if patch.KoreaderSyncStrategyForward != nil {
		variables["koreaderSyncStrategyForward"] = string(*patch.KoreaderSyncStrategyForward)
	}
	if patch.KoreaderSyncStrategyBackward != nil {
		variables["koreaderSyncStrategyBackward"] = string(*patch.KoreaderSyncStrategyBackward)
	}
	if newAPIKey != nil {
		variables["syncYomiApiKey"] = *newAPIKey
	}
	return variables
}

func matchesSyncSettingsPatch(settings backend.SyncSettings, patch backend.SyncSettingsPatch) bool {
	return (patch.SyncYomiEnabled == nil || settings.SyncYomi.Enabled == *patch.SyncYomiEnabled) &&
		(patch.SyncYomiHost == nil || settings.SyncYomi.Host == *patch.SyncYomiHost) &&
		(patch.SyncInterval == nil || settings.SyncYomi.Interval == *patch.SyncInterval) &&
		(patch.SyncDataManga == nil || settings.SyncYomi.Data.Manga == *patch.SyncDataManga) &&
		(patch.SyncDataChapters == nil || settings.SyncYomi.Data.Chapters == *patch.SyncDataChapters) &&
		(patch.SyncDataHistory == nil || settings.SyncYomi.Data.History == *patch.SyncDataHistory) &&
		(patch.SyncDataCategories == nil || settings.SyncYomi.Data.Categories == *patch.SyncDataCategories) &&
		(patch.SyncDataTracking == nil || settings.SyncYomi.Data.Tracking == *patch.SyncDataTracking) &&
		(patch.KoreaderSyncChecksumMethod == nil || settings.KOReader.ChecksumMethod == *patch.KoreaderSyncChecksumMethod) &&
		(patch.KoreaderSyncPercentageTolerance == nil || settings.KOReader.PercentageTolerance == *patch.KoreaderSyncPercentageTolerance) &&
		(patch.KoreaderSyncStrategyForward == nil || settings.KOReader.StrategyForward == *patch.KoreaderSyncStrategyForward) &&
		(patch.KoreaderSyncStrategyBackward == nil || settings.KOReader.StrategyBackward == *patch.KoreaderSyncStrategyBackward)
}

type koSyncStatusResponse struct {
	KoSyncStatus *koSyncStatusWire `json:"koSyncStatus"`
}

type connectKoSyncResponse struct {
	ConnectKoSyncAccount *struct {
		Status *koSyncStatusWire `json:"status"`
	} `json:"connectKoSyncAccount"`
}

type disconnectKoSyncResponse struct {
	LogoutKoSyncAccount *struct {
		Status *koSyncStatusWire `json:"status"`
	} `json:"logoutKoSyncAccount"`
}

type koSyncStatusWire struct {
	IsLoggedIn    *bool           `json:"isLoggedIn"`
	ServerAddress json.RawMessage `json:"serverAddress"`
	Username      json.RawMessage `json:"username"`
}

func koSyncStatusFromWire(wire *koSyncStatusWire) (backend.KoSyncStatus, error) {
	if wire == nil || wire.IsLoggedIn == nil || wire.ServerAddress == nil || wire.Username == nil {
		return backend.KoSyncStatus{}, backend.ErrKoSyncResponse
	}
	serverAddress, err := syncNullableString(wire.ServerAddress)
	if err != nil {
		return backend.KoSyncStatus{}, backend.ErrKoSyncResponse
	}
	username, err := syncNullableString(wire.Username)
	if err != nil {
		return backend.KoSyncStatus{}, backend.ErrKoSyncResponse
	}
	if *wire.IsLoggedIn &&
		(serverAddress == nil || strings.TrimSpace(*serverAddress) == "" ||
			username == nil || strings.TrimSpace(*username) == "") {
		return backend.KoSyncStatus{}, backend.ErrKoSyncResponse
	}
	return backend.KoSyncStatus{
		IsLoggedIn:    *wire.IsLoggedIn,
		ServerAddress: serverAddress,
		Username:      username,
	}, nil
}

type startSyncResponse struct {
	StartSync *struct {
		Result *string `json:"result"`
	} `json:"startSync"`
}

type lastSyncStatusResponse struct {
	LastSyncStatus json.RawMessage `json:"lastSyncStatus"`
}

type syncStatusWire struct {
	State     *string         `json:"state"`
	StartDate *string         `json:"startDate"`
	EndDate   json.RawMessage `json:"endDate"`
}

func (wire syncStatusWire) value() (backend.SyncStatus, error) {
	if wire.State == nil || wire.StartDate == nil || wire.EndDate == nil {
		return backend.SyncStatus{}, backend.ErrSyncTaskResponse
	}
	state := backend.SyncState(*wire.State)
	if !state.Valid() {
		return backend.SyncStatus{}, backend.ErrSyncTaskResponse
	}
	start, err := syncTimestamp(*wire.StartDate)
	if err != nil {
		return backend.SyncStatus{}, backend.ErrSyncTaskResponse
	}
	endText, err := syncNullableString(wire.EndDate)
	if err != nil {
		return backend.SyncStatus{}, backend.ErrSyncTaskResponse
	}
	var end *time.Time
	if endText != nil {
		value, err := syncTimestamp(*endText)
		if err != nil || value.Before(start) {
			return backend.SyncStatus{}, backend.ErrSyncTaskResponse
		}
		end = &value
	}
	failureMessage := ""
	if state == backend.SyncStateError {
		failureMessage = "同步失败，请稍后重试"
	}
	return backend.SyncStatus{State: state, StartDate: start, EndDate: end, FailureMessage: failureMessage}, nil
}

func syncNullableString(raw json.RawMessage) (*string, error) {
	if raw == nil {
		return nil, backend.ErrSyncSettingsResponse
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return &value, nil
}

func syncTimestamp(value string) (time.Time, error) {
	millis, err := json.Number(value).Int64()
	if err != nil || millis <= 0 {
		return time.Time{}, backend.ErrSyncTaskResponse
	}
	return time.UnixMilli(millis), nil
}

func syncSettingsError(err, fallback error) error {
	if errors.Is(err, backend.ErrNoToken) {
		fallback = backend.ErrNoToken
	}
	return categorizedRequestError{kind: fallback, cause: err}
}
