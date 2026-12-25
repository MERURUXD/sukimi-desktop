package backend

import (
	"context"
	"errors"
	"io"
)

// Backups is the optional export and restore capability for Tachiyomi/Mihon
// .tachibk files. Validate the file before asking the user to approve a
// restore. Validation, confirmation, and job handles are opaque and scoped
// to the issuing session. Do not fabricate them or reuse them after sign-in
// changes.
type Backups interface {
	// CreateBackup writes the exported file to dst. left counts manga
	// entries omitted from the file.
	CreateBackup(ctx context.Context, dst io.Writer) (left int, err error)
	// ValidateBackup returns no handle on failure.
	ValidateBackup(ctx context.Context, file io.ReadSeeker, name string) (ValidatedBackup, error)
	// ConfirmRestore requires the user's explicit approval. The returned
	// confirmation is for one attempt using this validation result.
	ConfirmRestore(v ValidatedBackup, options RestoreOptions) RestoreConfirmation
	// RestoreBackup verifies that the file matches the validated contents.
	// It returns no job handle on failure. ErrBackupRestoreUnconfirmed and
	// ErrBackupRestoreResult leave open whether the restore is running.
	RestoreBackup(ctx context.Context, v ValidatedBackup, file io.ReadSeeker, c RestoreConfirmation) (RestoreJob, error)
	RestoreStatus(ctx context.Context, job RestoreJob) (RestoreStatus, error)
}

// BackupSettings is Suwayomi's optional backup-settings capability.
// Only administrators can change automatic backup settings. Do not offer
// server or personal settings restoration without this capability; legacy
// Suwayomi also lacks the personal settings option.
type BackupSettings interface {
	ReadBackupSettingsAccess(ctx context.Context) (BackupSettingsAccess, error)
	ReadAutoBackupSettings(ctx context.Context, access BackupSettingsAccess) (AutoBackupSettings, error)
	SaveAutoBackupSettings(ctx context.Context, access BackupSettingsAccess, patch AutoBackupSettingsPatch) (AutoBackupSettings, error)
}

// ValidatedBackup is the result of successful validation.
type ValidatedBackup interface {
	Name() string
	Size() int64
	MissingSources() []MissingBackupSource
	MissingTrackers() []MissingBackupTracker
	// MetaAccounts lists source Suwayomi account IDs for per-account page
	// bookmarks, in ascending order. It is empty if the backup or server
	// does not report them. With several accounts, the user must pick one
	// to adopt its bookmarks; otherwise all remain unclaimed.
	MetaAccounts() []int
}

// BackupPreference is optionally implemented by a ValidatedBackup. Without
// it, offer no RestoreOptions.PreferBackup.
type BackupPreference interface {
	// CanPreferBackup reports whether the server keeps the account's own
	// values by default and replaces them only on request.
	CanPreferBackup() bool
}

type RestoreConfirmation interface {
	Options() RestoreOptions
}

type RestoreJob interface {
	ID() string
}

var (
	ErrBackupNoSession        = errors.New("backup operations require a connected session")
	ErrBackupSettingsAccess   = errors.New("could not read backup settings permissions")
	ErrBackupSettings         = errors.New("could not read automatic backup settings")
	ErrBackupPermission       = errors.New("the current account cannot manage server settings")
	ErrBackupSettingsChanged  = errors.New("backup settings permissions or account have changed; reload settings")
	ErrBackupLegacyUserSwitch = errors.New("legacy server cannot restore personal settings")
	ErrBackupInvalidPatch     = errors.New("invalid automatic backup settings")
	ErrBackupNoChanges        = errors.New("no automatic backup settings changes to save")
	ErrBackupNotConfirmed     = errors.New("server did not confirm saving automatic backup settings")
	ErrBackupRequestFailed    = errors.New("backup request to the server failed")
	ErrBackupResponseTooLarge = errors.New("backup response from the server is too large")
	ErrBackupURL              = errors.New("server returned an invalid backup URL")
	ErrBackupCrossOrigin      = errors.New("backup URL does not belong to the current server")
	ErrBackupDownloadFailed   = errors.New("could not download backup")
	ErrBackupDownloadWrite    = errors.New("could not write backup file")
	ErrBackupTooLarge         = errors.New("backup file exceeds the size limit")
	ErrBackupEmpty            = errors.New("backup file is empty")
	ErrBackupUnreadable       = errors.New("file is not a readable backup")
	ErrBackupChanged          = errors.New("backup file changed after validation")
	ErrBackupSessionChanged   = errors.New("connection session changed; validate the backup again")
	ErrBackupValidation       = errors.New("could not validate backup")
	ErrBackupValidationResult = errors.New("incomplete backup validation result")
	ErrBackupConfirmation     = errors.New("backup validation result must be confirmed before restore")
	ErrBackupUploadFailed     = errors.New("could not upload backup")
	ErrBackupUploadUnauth     = errors.New("sign-in expired; validate the backup again")
	ErrBackupRestoreFailed    = errors.New("could not start restoring backup")
	// ErrBackupRestoreUnconfirmed means the server received the whole file but its answer was lost, so a restore may be running.
	ErrBackupRestoreUnconfirmed = errors.New("server did not confirm whether the restore started")
	ErrBackupRestoreResult      = errors.New("incomplete restore job response")
	ErrBackupRestoreStatus      = errors.New("could not read restore progress")
	ErrBackupRestoreState       = errors.New("server returned an unknown restore state")
)

// BackupSettingsAccess describes the current permissions. Legacy Suwayomi
// has no account lookup and is treated as an administrator.
type BackupSettingsAccess struct {
	Legacy          bool
	CanManageGlobal bool
	UserID          int
}

type AutoBackupSettings struct {
	Interval              int
	Time                  string
	TTL                   int
	Path                  string
	IncludeManga          bool
	IncludeCategories     bool
	IncludeChapters       bool
	IncludeHistory        bool
	IncludeTracking       bool
	IncludeClientData     bool
	IncludeServerSettings bool
	IncludeUserSettings   *bool
}

type AutoBackupSettingsPatch struct {
	BackupInterval        *int
	BackupTime            *string
	BackupTTL             *int
	BackupPath            *string
	IncludeManga          *bool
	IncludeCategories     *bool
	IncludeChapters       *bool
	IncludeHistory        *bool
	IncludeTracking       *bool
	IncludeClientData     *bool
	IncludeServerSettings *bool
	IncludeUserSettings   *bool
}

type MissingBackupSource struct {
	ID   string
	Name string
}

type MissingBackupTracker struct {
	Name string
}

type RestoreOptions struct {
	IncludeServerSettings bool
	IncludeUserSettings   bool
	// SuwayomiAccount is the account ID from the source server, not the
	// destination account. Only that account's bookmarks are adopted.
	// When nil, the server decides based on the accounts in the file.
	SuwayomiAccount *int
	// PreferBackup replaces the account's tags, marks, and reader settings
	// with the backup's where both have a value. Offer it only when the
	// validation result implements BackupPreference and allows it.
	PreferBackup bool
}

type RestoreState string

const (
	RestoreIdle         RestoreState = "idle"
	RestoreSuccess      RestoreState = "success"
	RestoreFailure      RestoreState = "failure"
	RestoreCategories   RestoreState = "restoring_categories"
	RestoreManga        RestoreState = "restoring_manga"
	RestoreMeta         RestoreState = "restoring_meta"
	RestoreSettings     RestoreState = "restoring_settings"
	RestoreUserSettings RestoreState = "restoring_user_settings"
)

type RestoreStatus struct {
	State         RestoreState
	MangaProgress int
	TotalManga    int
	// Failed counts manga entries that could not be restored even when the
	// restore job succeeds.
	Failed int
	// UnclaimedMetaAccounts lists the bookmark owners left unclaimed when
	// there were multiple source accounts and the user did not pick one.
	UnclaimedMetaAccounts []int
	// MetaAccountMissing means the backup contains per-account page bookmarks,
	// but none belong to the selected account. No other account was substituted.
	MetaAccountMissing bool
}

func (s RestoreStatus) Terminal() bool {
	return s.State == RestoreSuccess || s.State == RestoreFailure
}

func (s RestoreStatus) Succeeded() bool {
	return s.State == RestoreSuccess
}
