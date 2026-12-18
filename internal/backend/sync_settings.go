package backend

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
)

// Sync is an optional Conn capability for Suwayomi SyncYomi and KOReader synchronization.
// Each call carries the access observed when reading settings. Reject if the server account or permission changed.
type Sync interface {
	ReadDownloadSettingsAccess(ctx context.Context) (DownloadSettingsAccess, error)
	ReadSyncSettings(ctx context.Context, access DownloadSettingsAccess) (SyncSettings, error)
	// SaveSyncSettings also writes a new SyncYomi API key if newAPIKey is nonnil. The key is write-only.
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

// SyncSettingsPatch contains readable settings only. The save method takes the API key as a separate explicit argument.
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
	Status KoSyncStatus
}

type SyncStatus struct {
	State     SyncState
	StartDate time.Time
	EndDate   *time.Time
}

var (
	ErrSyncSettingsAccess       = errors.New("sync settings account or permissions could not be confirmed")
	ErrSyncSettingsResponse     = errors.New("incomplete sync settings response")
	ErrSyncSettingsRead         = errors.New("could not read sync settings")
	ErrSyncSettingsSave         = errors.New("could not save sync settings")
	ErrSyncSettingsUnconfirmed  = errors.New("server did not confirm saving sync settings")
	ErrSyncSettingsNoChanges    = errors.New("no sync settings changes to save")
	ErrInvalidSyncSettings      = errors.New("invalid sync settings")
	ErrKoSyncResponse           = errors.New("incomplete KOReader sync status response")
	ErrKoSyncRead               = errors.New("could not read KOReader sync status")
	ErrKoSyncConnect            = errors.New("could not connect the KOReader sync account")
	ErrKoSyncDisconnect         = errors.New("could not disconnect the KOReader sync account")
	ErrInvalidKoSyncCredentials = errors.New("incomplete KOReader sync credentials")
	ErrSyncTaskResponse         = errors.New("incomplete sync task response")
	ErrStartSync                = errors.New("could not start sync")
	ErrReadSyncStatus           = errors.New("could not read sync status")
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

// ValidSyncInterval checks for an ISO 8601 duration, such as PT30M.
func ValidSyncInterval(value string) bool {
	return value != "P" && value != "PT" && syncIntervalPattern.MatchString(value)
}
