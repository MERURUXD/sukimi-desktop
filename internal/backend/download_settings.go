package backend

import "context"

// DownloadSettings 是 Suwayomi 的下载设置：全局部分管理员可改，个人部分按用户。
// Conn 不一定实现；界面用类型断言取，取不到就不显示这一节。legacy 为真时服务端还没有按用户的设置。
type DownloadSettings interface {
	ReadDownloadSettingsAccess(ctx context.Context) (DownloadSettingsAccess, error)
	ReadGlobalDownloadSettings(ctx context.Context) (GlobalDownloadSettings, error)
	ReadPersonalDownloadSettings(ctx context.Context, legacy bool) (PersonalDownloadSettings, error)
	SaveGlobalDownloadSettings(ctx context.Context, patch GlobalDownloadSettingsPatch) (GlobalDownloadSettings, error)
	SavePersonalDownloadSettings(ctx context.Context, legacy bool, patch PersonalDownloadSettingsPatch) (PersonalDownloadSettings, error)
}

type DownloadSettingsAccess struct {
	Legacy          bool
	CanManageGlobal bool
	UserID          int
}

type DownloadConversion struct {
	MIMEType string
	Target   string
	Quality  *float64
}

type DownloadConversionList struct {
	Rules              []DownloadConversion
	HasAdvancedOptions bool
}

type GlobalDownloadSettings struct {
	Path        string
	CBZ         bool
	Conversions DownloadConversionList
}

type PersonalDownloadSettings struct {
	Auto            bool
	SkipUnread      bool
	IgnoreReuploads bool
	Limit           int
	Conversions     DownloadConversionList
}

type GlobalDownloadSettingsPatch struct {
	Path        *string
	CBZ         *bool
	Conversions *[]DownloadConversion
}

type PersonalDownloadSettingsPatch struct {
	Auto            *bool
	SkipUnread      *bool
	IgnoreReuploads *bool
	Limit           *int
	Conversions     *[]DownloadConversion
}
