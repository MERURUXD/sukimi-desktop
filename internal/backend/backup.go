package backend

import (
	"context"
	"errors"
	"io"
)

// Backups 是备份与恢复：备份是与 Tachiyomi / Mihon 通用的 .tachibk，恢复要先校验、再由用户确认。
// Conn 不一定实现，界面用类型断言取。ValidatedBackup、RestoreConfirmation、RestoreJob 都由实现生成，
// 实现只认自己发出的值，别处造的一律拒绝。
type Backups interface {
	// CreateBackup 让服务端生成一份备份并写进 dst，left 是没能写进备份的漫画数。
	CreateBackup(ctx context.Context, dst io.Writer) (left int, err error)
	// ValidateBackup 出错时返回 nil。
	ValidateBackup(ctx context.Context, file io.ReadSeeker, name string) (ValidatedBackup, error)
	// ConfirmRestore 在用户明确确认后调用，得到只能用一次的确认。
	ConfirmRestore(v ValidatedBackup, options RestoreOptions) RestoreConfirmation
	// RestoreBackup 核对 file 仍是校验过的那份，出错时返回 nil。
	RestoreBackup(ctx context.Context, v ValidatedBackup, file io.ReadSeeker, c RestoreConfirmation) (RestoreJob, error)
	RestoreStatus(ctx context.Context, job RestoreJob) (RestoreStatus, error)
}

// BackupSettings 是 Suwayomi 备份里带的服务端设置：自动备份设置只有管理员能改，
// 恢复时能选带不带服务端设置与个人设置（RestoreOptions）。没实现它的后端，恢复没有这些选项。
type BackupSettings interface {
	ReadBackupSettingsAccess(ctx context.Context) (BackupSettingsAccess, error)
	ReadAutoBackupSettings(ctx context.Context, access BackupSettingsAccess) (AutoBackupSettings, error)
	SaveAutoBackupSettings(ctx context.Context, access BackupSettingsAccess, patch AutoBackupSettingsPatch) (AutoBackupSettings, error)
}

// ValidatedBackup 是一次成功校验的结果。
type ValidatedBackup interface {
	Name() string
	Size() int64
	MissingSources() []MissingBackupSource
	MissingTrackers() []MissingBackupTracker
	// MetaAccounts 是备份里按账号存的页书签涉及的 Suwayomi 账号号，升序；
	// 不按账号存或服务端不报时为空。有好几个时要在恢复时选一个，不然哪个都不会成为自己的书签。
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

// BackupSettingsAccess：旧版服务端没有账号时按管理员处理。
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
	// SuwayomiAccount 是备份取自 Suwayomi 时那边的账号号：备份里按账号存的页书签只把这个账号的当作自己的。
	// nil 表示不知道（从文件恢复），由服务端按备份里有几个账号定。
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
	// Failed 是恢复成功时没能恢复的漫画数。
	Failed int
	// UnclaimedMetaAccounts 是恢复没选账号、备份里又有好几个账号的页书签时，这些账号的号：
	// 它们原样留在服务端，没有成为自己的书签。
	UnclaimedMetaAccounts []int
	// MetaAccountMissing：选了的账号在备份里没有页书签，而别的账号有，别人的没有当作自己的。
	MetaAccountMissing bool
}

func (s RestoreStatus) Terminal() bool {
	return s.State == RestoreSuccess || s.State == RestoreFailure
}

func (s RestoreStatus) Succeeded() bool {
	return s.State == RestoreSuccess
}
