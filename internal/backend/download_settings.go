package backend

import "context"

// DownloadSettings is Suwayomi's optional download settings capability. Admins can edit global settings; personal settings are per account.
// Hide this settings section if Conn does not implement the interface. Legacy indicates a server without per-account settings.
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
