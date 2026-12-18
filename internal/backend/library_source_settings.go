package backend

import (
	"context"
	"errors"
	"math"
	"net/url"
	"strings"
)

// LibrarySourceSettings is an optional Conn capability for Suwayomi library updates and source settings, including FlareSolverr and KCEF.
type LibrarySourceSettings interface {
	ReadLibrarySourceSettingsAccess(ctx context.Context) (LibrarySourceSettingsAccess, error)
	ReadLibrarySourceSettings(ctx context.Context, access LibrarySourceSettingsAccess) (LibrarySourceSettingsSnapshot, error)
	SaveGlobalLibrarySourceSettings(ctx context.Context, patch GlobalLibrarySourceSettingsPatch) (GlobalLibrarySourceSettings, error)
	SavePersonalLibraryUpdateSettings(ctx context.Context, legacy bool, patch PersonalLibraryUpdateSettingsPatch) (PersonalLibraryUpdateSettings, error)
}

type LibrarySourceSettingsAccess struct {
	Legacy          bool
	CanManageGlobal bool
	UserID          int
}

type FlareSolverrSettings struct {
	Enabled          bool
	URL              string
	Timeout          int
	SessionName      string
	SessionTTL       int
	ResponseFallback bool
}

type GlobalLibrarySourceSettings struct {
	UpdateInterval       float64
	MaxSourcesInParallel int
	LocalSourcePath      string
	KCEFEnabled          bool
	FlareSolverr         FlareSolverrSettings
}

type PersonalLibraryUpdateSettings struct {
	ExcludeUnreadChapters bool
	ExcludeNotStarted     bool
	ExcludeCompleted      bool
	UpdateMangas          bool
}

type LibrarySourceSettingsSnapshot struct {
	Global   *GlobalLibrarySourceSettings
	Personal *PersonalLibraryUpdateSettings
}

type FlareSolverrSettingsPatch struct {
	Enabled          *bool
	URL              *string
	Timeout          *int
	SessionName      *string
	SessionTTL       *int
	ResponseFallback *bool
}

type GlobalLibrarySourceSettingsPatch struct {
	UpdateInterval       *float64
	MaxSourcesInParallel *int
	LocalSourcePath      *string
	KCEFEnabled          *bool
	FlareSolverrSettingsPatch
}

type PersonalLibraryUpdateSettingsPatch struct {
	ExcludeUnreadChapters *bool
	ExcludeNotStarted     *bool
	ExcludeCompleted      *bool
	UpdateMangas          *bool
}

func NormalizeGlobalLibrarySourceSettingsPatch(current GlobalLibrarySourceSettings, patch GlobalLibrarySourceSettingsPatch) (GlobalLibrarySourceSettingsPatch, error) {
	if patch.LocalSourcePath != nil {
		value := strings.TrimSpace(*patch.LocalSourcePath)
		patch.LocalSourcePath = &value
	}
	if patch.URL != nil {
		value := strings.TrimSpace(*patch.URL)
		patch.URL = &value
	}
	if patch.SessionName != nil {
		value := strings.TrimSpace(*patch.SessionName)
		patch.SessionName = &value
	}
	if err := ValidateGlobalLibrarySourceSettingsPatch(patch); err != nil {
		return GlobalLibrarySourceSettingsPatch{}, err
	}

	enabled := current.FlareSolverr.Enabled
	if patch.Enabled != nil {
		enabled = *patch.Enabled
	}
	flareURL := current.FlareSolverr.URL
	if patch.URL != nil {
		flareURL = *patch.URL
	}
	if (patch.Enabled != nil || patch.URL != nil) && enabled && flareURL == "" {
		return GlobalLibrarySourceSettingsPatch{}, errors.New("启用 FlareSolverr 前请填写地址")
	}
	return patch, nil
}

func ValidateGlobalLibrarySourceSettingsPatch(patch GlobalLibrarySourceSettingsPatch) error {
	if patch.UpdateInterval != nil {
		value := *patch.UpdateInterval
		if math.IsNaN(value) || math.IsInf(value, 0) || !isLibraryUpdateInterval(value) {
			return errors.New("自动检查更新间隔无效")
		}
	}
	if patch.MaxSourcesInParallel != nil && (*patch.MaxSourcesInParallel < 1 || *patch.MaxSourcesInParallel > 20) {
		return errors.New("图源并发数须在 1 到 20 之间")
	}
	if patch.LocalSourcePath != nil && strings.ContainsRune(*patch.LocalSourcePath, 0) {
		return errors.New("本机图源目录包含无效字符")
	}

	flare := patch.FlareSolverrSettingsPatch
	if flare.URL != nil && *flare.URL != "" {
		u, err := url.Parse(*flare.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("FlareSolverr 地址须是有效的 HTTP 或 HTTPS 地址")
		}
	}
	if flare.Timeout != nil && (*flare.Timeout < 0 || *flare.Timeout > math.MaxInt32) {
		return errors.New("FlareSolverr 超时须为非负整数")
	}
	if flare.SessionName != nil && strings.ContainsRune(*flare.SessionName, 0) {
		return errors.New("FlareSolverr 会话名包含无效字符")
	}
	if flare.SessionTTL != nil && (*flare.SessionTTL < 0 || *flare.SessionTTL > math.MaxInt32) {
		return errors.New("FlareSolverr 会话时长须为非负整数")
	}
	return nil
}

func isLibraryUpdateInterval(value float64) bool {
	switch value {
	case 0, 6, 12, 24, 48, 72, 168:
		return true
	default:
		return false
	}
}
