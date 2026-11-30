package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type KoreaderSyncChecksumMethod string

const (
	KoreaderChecksumBinary   KoreaderSyncChecksumMethod = "BINARY"
	KoreaderChecksumFilename KoreaderSyncChecksumMethod = "FILENAME"
)

type KoreaderSyncConflictStrategy string

const (
	KoreaderConflictPrompt     KoreaderSyncConflictStrategy = "PROMPT"
	KoreaderConflictKeepLocal  KoreaderSyncConflictStrategy = "KEEP_LOCAL"
	KoreaderConflictKeepRemote KoreaderSyncConflictStrategy = "KEEP_REMOTE"
	KoreaderConflictDisabled   KoreaderSyncConflictStrategy = "DISABLED"
)

type SyncState string

const (
	SyncStateStarted        SyncState = "STARTED"
	SyncStateCreatingBackup SyncState = "CREATING_BACKUP"
	SyncStateDownloading    SyncState = "DOWNLOADING"
	SyncStateMerging        SyncState = "MERGING"
	SyncStateUploading      SyncState = "UPLOADING"
	SyncStateRestoring      SyncState = "RESTORING"
	SyncStateSuccess        SyncState = "SUCCESS"
	SyncStateError          SyncState = "ERROR"
)

type StartSyncResult string

const (
	StartSyncSuccess    StartSyncResult = "SUCCESS"
	StartSyncInProgress StartSyncResult = "SYNC_IN_PROGRESS"
	StartSyncDisabled   StartSyncResult = "SYNC_DISABLED"
)

type SyncDataSelection struct {
	Manga      bool
	Chapters   bool
	History    bool
	Categories bool
	Tracking   bool
}

type SyncYomiSettings struct {
	Enabled  bool
	Host     string
	Interval string
	Data     SyncDataSelection
}

type KoreaderSettings struct {
	ChecksumMethod      KoreaderSyncChecksumMethod
	PercentageTolerance float64
	StrategyForward     KoreaderSyncConflictStrategy
	StrategyBackward    KoreaderSyncConflictStrategy
}

type SyncSettings struct {
	SyncYomi SyncYomiSettings
	KOReader KoreaderSettings
}

// SyncSettingsPatch 只包含可读取的设置。API key 通过保存函数的独立参数显式写入。
type SyncSettingsPatch struct {
	SyncYomiEnabled                 *bool                         `json:"syncYomiEnabled,omitempty"`
	SyncYomiHost                    *string                       `json:"syncYomiHost,omitempty"`
	SyncInterval                    *string                       `json:"syncInterval,omitempty"`
	SyncDataManga                   *bool                         `json:"syncDataManga,omitempty"`
	SyncDataChapters                *bool                         `json:"syncDataChapters,omitempty"`
	SyncDataHistory                 *bool                         `json:"syncDataHistory,omitempty"`
	SyncDataCategories              *bool                         `json:"syncDataCategories,omitempty"`
	SyncDataTracking                *bool                         `json:"syncDataTracking,omitempty"`
	KoreaderSyncChecksumMethod      *KoreaderSyncChecksumMethod   `json:"koreaderSyncChecksumMethod,omitempty"`
	KoreaderSyncPercentageTolerance *float64                      `json:"koreaderSyncPercentageTolerance,omitempty"`
	KoreaderSyncStrategyForward     *KoreaderSyncConflictStrategy `json:"koreaderSyncStrategyForward,omitempty"`
	KoreaderSyncStrategyBackward    *KoreaderSyncConflictStrategy `json:"koreaderSyncStrategyBackward,omitempty"`
}

func (p SyncSettingsPatch) IsEmpty() bool {
	return p.SyncYomiEnabled == nil &&
		p.SyncYomiHost == nil &&
		p.SyncInterval == nil &&
		p.SyncDataManga == nil &&
		p.SyncDataChapters == nil &&
		p.SyncDataHistory == nil &&
		p.SyncDataCategories == nil &&
		p.SyncDataTracking == nil &&
		p.KoreaderSyncChecksumMethod == nil &&
		p.KoreaderSyncPercentageTolerance == nil &&
		p.KoreaderSyncStrategyForward == nil &&
		p.KoreaderSyncStrategyBackward == nil
}

type KoSyncCredentials struct {
	ServerAddress string
	Username      string
	Password      string
}

type KoSyncStatus struct {
	IsLoggedIn    bool
	ServerAddress *string
	Username      *string
}

type KoSyncConnectResult struct {
	Status         KoSyncStatus
	FailureMessage string
}

type SyncStatus struct {
	State          SyncState
	StartDate      time.Time
	EndDate        *time.Time
	FailureMessage string
}

var (
	ErrSyncSettingsAccess       = errors.New("同步设置的账号或权限不明确")
	ErrSyncSettingsResponse     = errors.New("同步设置响应不完整")
	ErrSyncSettingsRead         = errors.New("读取同步设置失败")
	ErrSyncSettingsSave         = errors.New("保存同步设置失败")
	ErrSyncSettingsUnconfirmed  = errors.New("服务端未确认同步设置已保存")
	ErrSyncSettingsNoChanges    = errors.New("没有要保存的同步设置")
	ErrInvalidSyncSettings      = errors.New("同步设置值无效")
	ErrKoSyncResponse           = errors.New("KOReader 同步状态响应不完整")
	ErrKoSyncRead               = errors.New("读取 KOReader 同步状态失败")
	ErrKoSyncConnect            = errors.New("连接 KOReader 同步账号失败")
	ErrKoSyncDisconnect         = errors.New("断开 KOReader 同步账号失败")
	ErrInvalidKoSyncCredentials = errors.New("KOReader 同步账号信息不完整")
	ErrSyncTaskResponse         = errors.New("同步任务响应不完整")
	ErrStartSync                = errors.New("启动同步失败")
	ErrReadSyncStatus           = errors.New("读取同步状态失败")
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

func ReadSyncSettings(ctx context.Context, c graphql.Client, access DownloadSettingsAccess) (SyncSettings, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return SyncSettings{}, err
	}

	if access.Legacy {
		var data syncSettingsLegacyReadResponse
		err := c.MakeRequest(ctx, &graphql.Request{
			OpName: "SyncSettingsLegacyRead",
			Query:  syncSettingsLegacyReadOperation,
		}, &graphql.Response{Data: &data})
		if err != nil {
			return SyncSettings{}, syncSettingsError(err, ErrSyncSettingsRead)
		}
		return syncSettingsFromWire(data.Settings)
	}

	var data syncSettingsUserReadResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "SyncSettingsUserRead",
		Query:  syncSettingsUserReadOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return SyncSettings{}, syncSettingsError(err, ErrSyncSettingsRead)
	}
	return syncSettingsFromWire(data.UserSettings)
}

func SaveSyncSettings(
	ctx context.Context,
	c graphql.Client,
	access DownloadSettingsAccess,
	patch SyncSettingsPatch,
	newAPIKey *string,
) (SyncSettings, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return SyncSettings{}, err
	}
	if err := ValidateSyncSettingsPatch(patch); err != nil {
		return SyncSettings{}, err
	}
	if patch.IsEmpty() && newAPIKey == nil {
		return SyncSettings{}, ErrSyncSettingsNoChanges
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
			return SyncSettings{}, syncSettingsError(err, ErrSyncSettingsSave)
		}
		if data.SetSettings == nil {
			return SyncSettings{}, ErrSyncSettingsResponse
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
			return SyncSettings{}, syncSettingsError(err, ErrSyncSettingsSave)
		}
		if data.SetUserSettings == nil {
			return SyncSettings{}, ErrSyncSettingsResponse
		}
		settings = data.SetUserSettings.UserSettings
	}

	value, err := syncSettingsFromWire(settings)
	if err != nil {
		return SyncSettings{}, err
	}
	if !matchesSyncSettingsPatch(value, patch) {
		return SyncSettings{}, ErrSyncSettingsUnconfirmed
	}
	return value, nil
}

func ReadKoSyncStatus(ctx context.Context, c graphql.Client, access DownloadSettingsAccess) (KoSyncStatus, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return KoSyncStatus{}, err
	}
	var data koSyncStatusResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "KoSyncStatus",
		Query:  koSyncStatusOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return KoSyncStatus{}, syncSettingsError(err, ErrKoSyncRead)
	}
	return koSyncStatusFromWire(data.KoSyncStatus)
}

func ConnectKoSync(ctx context.Context, c graphql.Client, access DownloadSettingsAccess, credentials KoSyncCredentials) (KoSyncConnectResult, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return KoSyncConnectResult{}, err
	}
	if err := ValidateKoSyncCredentials(credentials); err != nil {
		return KoSyncConnectResult{}, err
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
		return KoSyncConnectResult{}, syncSettingsError(err, ErrKoSyncConnect)
	}
	if data.ConnectKoSyncAccount == nil {
		return KoSyncConnectResult{}, ErrKoSyncResponse
	}
	status, err := koSyncStatusFromWire(data.ConnectKoSyncAccount.Status)
	if err != nil {
		return KoSyncConnectResult{}, err
	}
	result := KoSyncConnectResult{Status: status}
	if !status.IsLoggedIn {
		result.FailureMessage = "连接 KOReader 同步账号失败"
	}
	return result, nil
}

func DisconnectKoSync(ctx context.Context, c graphql.Client, access DownloadSettingsAccess) (KoSyncStatus, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return KoSyncStatus{}, err
	}
	var data disconnectKoSyncResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "DisconnectKoSync",
		Query:  disconnectKoSyncOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return KoSyncStatus{}, syncSettingsError(err, ErrKoSyncDisconnect)
	}
	if data.LogoutKoSyncAccount == nil {
		return KoSyncStatus{}, ErrKoSyncResponse
	}
	return koSyncStatusFromWire(data.LogoutKoSyncAccount.Status)
}

func StartSync(ctx context.Context, c graphql.Client, access DownloadSettingsAccess) (StartSyncResult, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return "", err
	}
	var data startSyncResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "StartSync",
		Query:  startSyncOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return "", syncSettingsError(err, ErrStartSync)
	}
	if data.StartSync == nil || data.StartSync.Result == nil {
		return "", ErrSyncTaskResponse
	}
	result := StartSyncResult(*data.StartSync.Result)
	switch result {
	case StartSyncSuccess, StartSyncInProgress, StartSyncDisabled:
		return result, nil
	default:
		return "", ErrSyncTaskResponse
	}
}

func ReadLastSyncStatus(ctx context.Context, c graphql.Client, access DownloadSettingsAccess) (*SyncStatus, error) {
	if err := validateSyncSettingsAccess(access); err != nil {
		return nil, err
	}
	var data lastSyncStatusResponse
	err := c.MakeRequest(ctx, &graphql.Request{
		OpName: "LastSyncStatus",
		Query:  lastSyncStatusOperation,
	}, &graphql.Response{Data: &data})
	if err != nil {
		return nil, syncSettingsError(err, ErrReadSyncStatus)
	}
	if data.LastSyncStatus == nil {
		return nil, ErrSyncTaskResponse
	}
	if bytes.Equal(bytes.TrimSpace(data.LastSyncStatus), []byte("null")) {
		return nil, nil
	}
	var wire syncStatusWire
	if err := json.Unmarshal(data.LastSyncStatus, &wire); err != nil {
		return nil, ErrSyncTaskResponse
	}
	status, err := wire.value()
	if err != nil {
		return nil, err
	}
	return &status, nil
}

func ValidateSyncSettingsPatch(patch SyncSettingsPatch) error {
	if patch.SyncYomiHost != nil && strings.ContainsRune(*patch.SyncYomiHost, 0) {
		return ErrInvalidSyncSettings
	}
	if patch.SyncInterval != nil && !validSyncInterval(*patch.SyncInterval) {
		return ErrInvalidSyncSettings
	}
	if patch.KoreaderSyncChecksumMethod != nil && !validKoreaderChecksumMethod(*patch.KoreaderSyncChecksumMethod) {
		return ErrInvalidSyncSettings
	}
	if patch.KoreaderSyncPercentageTolerance != nil {
		value := *patch.KoreaderSyncPercentageTolerance
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
			return ErrInvalidSyncSettings
		}
	}
	if patch.KoreaderSyncStrategyForward != nil && !validKoreaderConflictStrategy(*patch.KoreaderSyncStrategyForward) {
		return ErrInvalidSyncSettings
	}
	if patch.KoreaderSyncStrategyBackward != nil && !validKoreaderConflictStrategy(*patch.KoreaderSyncStrategyBackward) {
		return ErrInvalidSyncSettings
	}
	return nil
}

func ValidateKoSyncCredentials(credentials KoSyncCredentials) error {
	if strings.TrimSpace(credentials.ServerAddress) == "" ||
		strings.TrimSpace(credentials.Username) == "" ||
		credentials.Password == "" {
		return ErrInvalidKoSyncCredentials
	}
	return nil
}

func validateSyncSettingsAccess(access DownloadSettingsAccess) error {
	if access.Legacy {
		if !access.CanManageGlobal {
			return ErrSyncSettingsAccess
		}
		return nil
	}
	if access.UserID <= 0 {
		return ErrSyncSettingsAccess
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

func syncSettingsFromWire(wire *syncSettingsWire) (SyncSettings, error) {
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
		return SyncSettings{}, ErrSyncSettingsResponse
	}

	checksum := KoreaderSyncChecksumMethod(*wire.KoreaderSyncChecksumMethod)
	forward := KoreaderSyncConflictStrategy(*wire.KoreaderSyncStrategyForward)
	backward := KoreaderSyncConflictStrategy(*wire.KoreaderSyncStrategyBackward)
	tolerance := *wire.KoreaderSyncPercentageTolerance
	if !validKoreaderChecksumMethod(checksum) ||
		!validKoreaderConflictStrategy(forward) ||
		!validKoreaderConflictStrategy(backward) ||
		!validSyncInterval(*wire.SyncInterval) ||
		math.IsNaN(tolerance) ||
		math.IsInf(tolerance, 0) ||
		tolerance < 0 ||
		tolerance > 1 {
		return SyncSettings{}, ErrSyncSettingsResponse
	}

	return SyncSettings{
		SyncYomi: SyncYomiSettings{
			Enabled:  *wire.SyncYomiEnabled,
			Host:     *wire.SyncYomiHost,
			Interval: *wire.SyncInterval,
			Data: SyncDataSelection{
				Manga:      *wire.SyncDataManga,
				Chapters:   *wire.SyncDataChapters,
				History:    *wire.SyncDataHistory,
				Categories: *wire.SyncDataCategories,
				Tracking:   *wire.SyncDataTracking,
			},
		},
		KOReader: KoreaderSettings{
			ChecksumMethod:      checksum,
			PercentageTolerance: tolerance,
			StrategyForward:     forward,
			StrategyBackward:    backward,
		},
	}, nil
}

func syncSettingsPatchVariables(patch SyncSettingsPatch, newAPIKey *string) map[string]any {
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

func matchesSyncSettingsPatch(settings SyncSettings, patch SyncSettingsPatch) bool {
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

func koSyncStatusFromWire(wire *koSyncStatusWire) (KoSyncStatus, error) {
	if wire == nil || wire.IsLoggedIn == nil || wire.ServerAddress == nil || wire.Username == nil {
		return KoSyncStatus{}, ErrKoSyncResponse
	}
	serverAddress, err := syncNullableString(wire.ServerAddress)
	if err != nil {
		return KoSyncStatus{}, ErrKoSyncResponse
	}
	username, err := syncNullableString(wire.Username)
	if err != nil {
		return KoSyncStatus{}, ErrKoSyncResponse
	}
	if *wire.IsLoggedIn &&
		(serverAddress == nil || strings.TrimSpace(*serverAddress) == "" ||
			username == nil || strings.TrimSpace(*username) == "") {
		return KoSyncStatus{}, ErrKoSyncResponse
	}
	return KoSyncStatus{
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

func (wire syncStatusWire) value() (SyncStatus, error) {
	if wire.State == nil || wire.StartDate == nil || wire.EndDate == nil {
		return SyncStatus{}, ErrSyncTaskResponse
	}
	state := SyncState(*wire.State)
	if !validSyncState(state) {
		return SyncStatus{}, ErrSyncTaskResponse
	}
	start, err := syncTimestamp(*wire.StartDate)
	if err != nil {
		return SyncStatus{}, ErrSyncTaskResponse
	}
	endText, err := syncNullableString(wire.EndDate)
	if err != nil {
		return SyncStatus{}, ErrSyncTaskResponse
	}
	var end *time.Time
	if endText != nil {
		value, err := syncTimestamp(*endText)
		if err != nil || value.Before(start) {
			return SyncStatus{}, ErrSyncTaskResponse
		}
		end = &value
	}
	failureMessage := ""
	if state == SyncStateError {
		failureMessage = "同步失败，请稍后重试"
	}
	return SyncStatus{State: state, StartDate: start, EndDate: end, FailureMessage: failureMessage}, nil
}

func syncNullableString(raw json.RawMessage) (*string, error) {
	if raw == nil {
		return nil, ErrSyncSettingsResponse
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
		return time.Time{}, ErrSyncTaskResponse
	}
	return time.UnixMilli(millis), nil
}

func syncSettingsError(err, fallback error) error {
	if errors.Is(err, backend.ErrNoToken) {
		fallback = backend.ErrNoToken
	}
	return categorizedRequestError{kind: fallback, cause: err}
}

func validSyncState(state SyncState) bool {
	switch state {
	case SyncStateStarted,
		SyncStateCreatingBackup,
		SyncStateDownloading,
		SyncStateMerging,
		SyncStateUploading,
		SyncStateRestoring,
		SyncStateSuccess,
		SyncStateError:
		return true
	default:
		return false
	}
}

func validKoreaderChecksumMethod(method KoreaderSyncChecksumMethod) bool {
	return method == KoreaderChecksumBinary || method == KoreaderChecksumFilename
}

func validKoreaderConflictStrategy(strategy KoreaderSyncConflictStrategy) bool {
	switch strategy {
	case KoreaderConflictPrompt, KoreaderConflictKeepLocal, KoreaderConflictKeepRemote, KoreaderConflictDisabled:
		return true
	default:
		return false
	}
}

var syncIntervalPattern = regexp.MustCompile(`^P(?:[0-9]+(?:\.[0-9]+)?D)?(?:T(?:[0-9]+(?:\.[0-9]+)?H)?(?:[0-9]+(?:\.[0-9]+)?M)?(?:[0-9]+(?:\.[0-9]+)?S)?)?$`)

func validSyncInterval(value string) bool {
	return value != "P" && value != "PT" && syncIntervalPattern.MatchString(value)
}
