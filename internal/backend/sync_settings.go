package backend

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
)

// Sync 是 Suwayomi 的 SyncYomi 与 KOReader 同步。Conn 不一定实现，界面用类型断言取。
// 每个调用都带读设置时的 access，服务端账号或权限变了就拒绝。
type Sync interface {
	ReadDownloadSettingsAccess(ctx context.Context) (DownloadSettingsAccess, error)
	ReadSyncSettings(ctx context.Context, access DownloadSettingsAccess) (SyncSettings, error)
	// SaveSyncSettings 的 newAPIKey 非 nil 时一并写入新的 SyncYomi API key；key 读不回来。
	SaveSyncSettings(ctx context.Context, access DownloadSettingsAccess, patch SyncSettingsPatch, newAPIKey *string) (SyncSettings, error)
	ReadKoSyncStatus(ctx context.Context, access DownloadSettingsAccess) (KoSyncStatus, error)
	ConnectKoSync(ctx context.Context, access DownloadSettingsAccess, credentials KoSyncCredentials) (KoSyncConnectResult, error)
	DisconnectKoSync(ctx context.Context, access DownloadSettingsAccess) (KoSyncStatus, error)
	StartSync(ctx context.Context, access DownloadSettingsAccess) (StartSyncResult, error)
	ReadLastSyncStatus(ctx context.Context, access DownloadSettingsAccess) (*SyncStatus, error)
}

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
	SyncYomiEnabled                 *bool
	SyncYomiHost                    *string
	SyncInterval                    *string
	SyncDataManga                   *bool
	SyncDataChapters                *bool
	SyncDataHistory                 *bool
	SyncDataCategories              *bool
	SyncDataTracking                *bool
	KoreaderSyncChecksumMethod      *KoreaderSyncChecksumMethod
	KoreaderSyncPercentageTolerance *float64
	KoreaderSyncStrategyForward     *KoreaderSyncConflictStrategy
	KoreaderSyncStrategyBackward    *KoreaderSyncConflictStrategy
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

func ValidateSyncSettingsPatch(patch SyncSettingsPatch) error {
	if patch.SyncYomiHost != nil && strings.ContainsRune(*patch.SyncYomiHost, 0) {
		return ErrInvalidSyncSettings
	}
	if patch.SyncInterval != nil && !ValidSyncInterval(*patch.SyncInterval) {
		return ErrInvalidSyncSettings
	}
	if patch.KoreaderSyncChecksumMethod != nil && !patch.KoreaderSyncChecksumMethod.Valid() {
		return ErrInvalidSyncSettings
	}
	if patch.KoreaderSyncPercentageTolerance != nil {
		value := *patch.KoreaderSyncPercentageTolerance
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
			return ErrInvalidSyncSettings
		}
	}
	if patch.KoreaderSyncStrategyForward != nil && !patch.KoreaderSyncStrategyForward.Valid() {
		return ErrInvalidSyncSettings
	}
	if patch.KoreaderSyncStrategyBackward != nil && !patch.KoreaderSyncStrategyBackward.Valid() {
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

func (state SyncState) Valid() bool {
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

func (method KoreaderSyncChecksumMethod) Valid() bool {
	return method == KoreaderChecksumBinary || method == KoreaderChecksumFilename
}

func (strategy KoreaderSyncConflictStrategy) Valid() bool {
	switch strategy {
	case KoreaderConflictPrompt, KoreaderConflictKeepLocal, KoreaderConflictKeepRemote, KoreaderConflictDisabled:
		return true
	default:
		return false
	}
}

var syncIntervalPattern = regexp.MustCompile(`^P(?:[0-9]+(?:\.[0-9]+)?D)?(?:T(?:[0-9]+(?:\.[0-9]+)?H)?(?:[0-9]+(?:\.[0-9]+)?M)?(?:[0-9]+(?:\.[0-9]+)?S)?)?$`)

// ValidSyncInterval 判断同步间隔是不是 ISO 8601 时长（如 PT30M）。
func ValidSyncInterval(value string) bool {
	return value != "P" && value != "PT" && syncIntervalPattern.MatchString(value)
}
