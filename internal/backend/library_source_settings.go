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
		return GlobalLibrarySourceSettingsPatch{}, errors.New("set a FlareSolverr URL before enabling it")
	}
	return patch, nil
}

func ValidateGlobalLibrarySourceSettingsPatch(patch GlobalLibrarySourceSettingsPatch) error {
	if patch.UpdateInterval != nil {
		value := *patch.UpdateInterval
		if math.IsNaN(value) || math.IsInf(value, 0) || !isLibraryUpdateInterval(value) {
			return errors.New("invalid automatic update check interval")
		}
	}
	if patch.MaxSourcesInParallel != nil && (*patch.MaxSourcesInParallel < 1 || *patch.MaxSourcesInParallel > 20) {
		return errors.New("source concurrency must be between 1 and 20")
	}
	if patch.LocalSourcePath != nil && strings.ContainsRune(*patch.LocalSourcePath, 0) {
		return errors.New("local source directory contains an invalid character")
	}

	flare := patch.FlareSolverrSettingsPatch
	if flare.URL != nil && *flare.URL != "" {
		u, err := url.Parse(*flare.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("the FlareSolverr URL must be a valid HTTP or HTTPS URL")
		}
	}
	if flare.Timeout != nil && (*flare.Timeout < 0 || *flare.Timeout > math.MaxInt32) {
		return errors.New("the FlareSolverr timeout must be a non-negative integer")
	}
	if flare.SessionName != nil && strings.ContainsRune(*flare.SessionName, 0) {
		return errors.New("the FlareSolverr session name contains an invalid character")
	}
	if flare.SessionTTL != nil && (*flare.SessionTTL < 0 || *flare.SessionTTL > math.MaxInt32) {
		return errors.New("the FlareSolverr session duration must be a non-negative integer")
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
