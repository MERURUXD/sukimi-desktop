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
	// It returns no job handle on failure.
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

type RestoreConfirmation interface {
	Options() RestoreOptions
}

type RestoreJob interface {
	ID() string
}

var (
	ErrBackupNoSession        = errors.New("备份功能需要已连接的会话")
	ErrBackupSettingsAccess   = errors.New("读取备份设置权限失败")
	ErrBackupSettings         = errors.New("读取自动备份设置失败")
	ErrBackupPermission       = errors.New("当前账号没有管理服务端设置的权限")
	ErrBackupSettingsChanged  = errors.New("备份设置权限或账号已变化，请重新载入")
	ErrBackupLegacyUserSwitch = errors.New("旧版服务端不支持恢复个人设置")
	ErrBackupInvalidPatch     = errors.New("自动备份设置无效")
	ErrBackupNoChanges        = errors.New("没有要保存的自动备份设置")
	ErrBackupNotConfirmed     = errors.New("服务端未确认自动备份设置已保存")
	ErrBackupRequestFailed    = errors.New("备份服务端请求失败")
	ErrBackupResponseTooLarge = errors.New("备份服务端响应过大")
	ErrBackupURL              = errors.New("服务端返回的备份地址无效")
	ErrBackupCrossOrigin      = errors.New("备份地址不属于当前服务端")
	ErrBackupDownloadFailed   = errors.New("下载备份失败")
	ErrBackupDownloadWrite    = errors.New("写入备份文件失败")
	ErrBackupTooLarge         = errors.New("备份文件超过大小上限")
	ErrBackupEmpty            = errors.New("备份文件为空")
	ErrBackupUnreadable       = errors.New("文件不是能读的备份")
	ErrBackupChanged          = errors.New("备份文件在校验后发生了变化")
	ErrBackupSessionChanged   = errors.New("连接会话已变化，请重新校验备份")
	ErrBackupValidation       = errors.New("校验备份失败")
	ErrBackupValidationResult = errors.New("备份校验结果不完整")
	ErrBackupConfirmation     = errors.New("恢复备份前需要确认本次校验结果")
	ErrBackupUploadFailed     = errors.New("上传备份失败")
	ErrBackupUploadUnauth     = errors.New("登录已失效，请重新校验备份")
	ErrBackupRestoreFailed    = errors.New("开始恢复备份失败")
	ErrBackupRestoreResult    = errors.New("恢复任务响应不完整")
	ErrBackupRestoreStatus    = errors.New("读取恢复进度失败")
	ErrBackupRestoreState     = errors.New("服务端返回了未知的恢复状态")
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
