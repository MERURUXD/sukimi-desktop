package app

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type downloadSettingsState struct {
	access      backend.DownloadSettingsAccess
	global      *backend.GlobalDownloadSettings
	personal    *backend.PersonalDownloadSettings
	loading     bool
	saving      bool
	accountErr  error
	globalErr   error
	personalErr error
	saveErr     error
	failed      *downloadSettingsChange
}

type downloadSettingsChange struct {
	global   *backend.GlobalDownloadSettingsPatch
	personal *backend.PersonalDownloadSettingsPatch
	base     []backend.DownloadConversion
}

var errDownloadSettingsBusy = newSettingError(settingsErrDownloadBusy)

func (a *app) loadDownloadSettings() *downloadSettingsState {
	client, ok := a.conn.(backend.DownloadSettings)
	if !ok {
		return nil
	}
	s := a.downloadSettings
	if s != nil && (s.loading || s.saving) {
		return s
	}
	if s == nil || s.global == nil && s.personal == nil {
		s = &downloadSettingsState{}
		a.downloadSettings = s
	}
	s.loading = true
	s.accountErr, s.globalErr, s.personalErr = nil, nil, nil
	ctx := a.sessionCtx
	a.later(func() func() {
		access, accountErr := client.ReadDownloadSettingsAccess(ctx)
		var global *backend.GlobalDownloadSettings
		var personal *backend.PersonalDownloadSettings
		var globalErr, personalErr error
		if accountErr == nil {
			p, err := client.ReadPersonalDownloadSettings(ctx, access.Legacy)
			if err == nil {
				personal = &p
			} else {
				personalErr = newSettingError(settingsErrDownloadPersonalLoad)
			}
			if access.CanManageGlobal {
				g, err := client.ReadGlobalDownloadSettings(ctx)
				if err == nil {
					global = &g
				} else {
					globalErr = newSettingError(settingsErrDownloadGlobalLoad)
				}
			}
		}
		return func() {
			s.loading = false
			if accountErr != nil {
				s.accountErr = newSettingError(settingsErrDownloadAccessLoad)
				return
			}
			s.accountErr = nil
			s.access = access
			s.globalErr, s.personalErr = globalErr, personalErr
			if global != nil {
				s.global = global
				if s.failed != nil && s.failed.global != nil {
					s.saveErr, s.failed = nil, nil
				}
			} else if !access.CanManageGlobal {
				s.global = nil
				if s.failed != nil && s.failed.global != nil {
					s.saveErr, s.failed = nil, nil
				}
			}
			if personal != nil {
				s.personal = personal
				if s.failed != nil && s.failed.personal != nil {
					s.saveErr, s.failed = nil, nil
				}
			}
			if globalErr == nil && personalErr == nil {
				s.saveErr, s.failed = nil, nil
			}
		}
	})
	return s
}

func (a *app) saveGlobalDownloadSettings(p backend.GlobalDownloadSettingsPatch) error {
	s := a.downloadSettings
	if a.conn == nil || s == nil || s.global == nil || !s.access.CanManageGlobal {
		return newSettingError(settingsErrDownloadGlobalMissing)
	}
	if s.loading || s.saving {
		return errDownloadSettingsBusy
	}
	if s.accountErr != nil {
		return s.accountErr
	}
	if s.globalErr != nil {
		return s.globalErr
	}
	p.Path, p.CBZ = copySetting(p.Path), copySetting(p.CBZ)
	if p.Path != nil {
		*p.Path = strings.TrimSpace(*p.Path)
		if strings.ContainsRune(*p.Path, 0) {
			return newSettingError(settingsErrDownloadPathInvalid)
		}
	}
	rules, err := prepareDownloadRules(s.global.Conversions, p.Conversions)
	if err != nil {
		return err
	}
	p.Conversions = rules
	if p.Path == nil && p.CBZ == nil && rules == nil {
		return nil
	}
	a.startDownloadSettingsSave(s, downloadSettingsChange{global: &p, base: cloneDownloadRules(s.global.Conversions.Rules)})
	return nil
}

func (a *app) savePersonalDownloadSettings(p backend.PersonalDownloadSettingsPatch) error {
	s := a.downloadSettings
	if a.conn == nil || s == nil || s.personal == nil {
		return newSettingError(settingsErrDownloadPersonalMissing)
	}
	if s.loading || s.saving {
		return errDownloadSettingsBusy
	}
	if s.accountErr != nil {
		return s.accountErr
	}
	if s.personalErr != nil {
		return s.personalErr
	}
	p.Auto, p.SkipUnread = copySetting(p.Auto), copySetting(p.SkipUnread)
	p.IgnoreReuploads, p.Limit = copySetting(p.IgnoreReuploads), copySetting(p.Limit)
	if p.Limit != nil && (*p.Limit < 0 || *p.Limit > math.MaxInt32) {
		return newSettingError(settingsErrDownloadLimitInvalid)
	}
	rules, err := prepareDownloadRules(s.personal.Conversions, p.Conversions)
	if err != nil {
		return err
	}
	p.Conversions = rules
	if p.Auto == nil && p.SkipUnread == nil && p.IgnoreReuploads == nil && p.Limit == nil && rules == nil {
		return nil
	}
	a.startDownloadSettingsSave(s, downloadSettingsChange{personal: &p, base: cloneDownloadRules(s.personal.Conversions.Rules)})
	return nil
}

func (a *app) retryDownloadSettingsSave() error {
	s := a.downloadSettings
	if a.conn == nil || s == nil || s.failed == nil {
		return newSettingError(settingsErrDownloadNoRetry)
	}
	if s.loading || s.saving {
		return errDownloadSettingsBusy
	}
	if s.accountErr != nil {
		return s.accountErr
	}
	if s.failed.global != nil && s.globalErr != nil {
		return s.globalErr
	}
	if s.failed.personal != nil && s.personalErr != nil {
		return s.personalErr
	}
	a.startDownloadSettingsSave(s, *s.failed)
	return nil
}

func (a *app) startDownloadSettingsSave(s *downloadSettingsState, c downloadSettingsChange) {
	s.saving, s.saveErr, s.failed = true, nil, nil
	client, _ := a.conn.(backend.DownloadSettings)
	ctx, access := a.sessionCtx, s.access
	a.later(func() func() {
		global, personal, err := c.save(ctx, client, access)
		return func() {
			s.saving = false
			if err != nil {
				s.saveErr, s.failed = err, &c
				return
			}
			if global != nil {
				s.global = global
			}
			if personal != nil {
				s.personal = personal
			}
		}
	})
}

func (c downloadSettingsChange) save(ctx context.Context, client backend.DownloadSettings, access backend.DownloadSettingsAccess) (*backend.GlobalDownloadSettings, *backend.PersonalDownloadSettings, error) {
	now, err := client.ReadDownloadSettingsAccess(ctx)
	if err != nil {
		return nil, nil, newSettingError(settingsErrDownloadAccess)
	}
	if now != access || c.global != nil && !now.CanManageGlobal {
		return nil, nil, newSettingError(settingsErrDownloadAccessChanged)
	}
	unsaved := newSettingError(settingsErrDownloadSaveUnconfirmed)
	if p := c.global; p != nil {
		if p.Conversions != nil {
			fresh, err := client.ReadGlobalDownloadSettings(ctx)
			if err != nil {
				return nil, nil, newSettingError(settingsErrDownloadConversionCheck)
			}
			if err := c.checkRules(fresh.Conversions, *p.Conversions); err != nil {
				return nil, nil, err
			}
		}
		g, err := client.SaveGlobalDownloadSettings(ctx, *p)
		if err != nil || !matchesSetting(p.Path, g.Path) || !matchesSetting(p.CBZ, g.CBZ) || !matchesDownloadRules(p.Conversions, g.Conversions) {
			return nil, nil, unsaved
		}
		return &g, nil, nil
	}
	p := c.personal
	if p.Conversions != nil {
		fresh, err := client.ReadPersonalDownloadSettings(ctx, now.Legacy)
		if err != nil {
			return nil, nil, newSettingError(settingsErrDownloadReadCheck)
		}
		if err := c.checkRules(fresh.Conversions, *p.Conversions); err != nil {
			return nil, nil, err
		}
	}
	u, err := client.SavePersonalDownloadSettings(ctx, now.Legacy, *p)
	if err != nil || !matchesSetting(p.Auto, u.Auto) || !matchesSetting(p.SkipUnread, u.SkipUnread) || !matchesSetting(p.Limit, u.Limit) ||
		!matchesSetting(p.IgnoreReuploads, u.IgnoreReuploads) || !matchesDownloadRules(p.Conversions, u.Conversions) {
		return nil, nil, unsaved
	}
	return nil, &u, nil
}

func (c downloadSettingsChange) checkRules(current backend.DownloadConversionList, next []backend.DownloadConversion) error {
	if current.HasAdvancedOptions {
		return newSettingError(settingsErrDownloadCustomHeaders)
	}
	if !slices.EqualFunc(c.base, current.Rules, equalDownloadRule) && !slices.EqualFunc(next, current.Rules, equalDownloadRule) {
		return newSettingError(settingsErrDownloadRulesChanged)
	}
	return nil
}

func copySetting[T any](v *T) *T {
	if v == nil {
		return nil
	}
	copy := *v
	return &copy
}

func matchesSetting[T comparable](expected *T, got T) bool {
	return expected == nil || *expected == got
}

func equalDownloadRule(a, b backend.DownloadConversion) bool {
	return a.MIMEType == b.MIMEType && a.Target == b.Target &&
		(a.Quality == nil && b.Quality == nil || a.Quality != nil && b.Quality != nil && *a.Quality == *b.Quality)
}

func matchesDownloadRules(expected *[]backend.DownloadConversion, got backend.DownloadConversionList) bool {
	return expected == nil || !got.HasAdvancedOptions && slices.EqualFunc(*expected, got.Rules, equalDownloadRule)
}

func cloneDownloadRules(rules []backend.DownloadConversion) []backend.DownloadConversion {
	out := make([]backend.DownloadConversion, len(rules))
	for i, rule := range rules {
		rule.Quality = copySetting(rule.Quality)
		out[i] = rule
	}
	return out
}

func prepareDownloadRules(current backend.DownloadConversionList, proposed *[]backend.DownloadConversion) (*[]backend.DownloadConversion, error) {
	if proposed == nil {
		return nil, nil
	}
	if current.HasAdvancedOptions {
		return nil, newSettingError(settingsErrDownloadCustomHeaders)
	}
	previous := make(map[string]backend.DownloadConversion, len(current.Rules))
	for _, rule := range current.Rules {
		previous[rule.MIMEType] = rule
	}
	seen := make(map[string]bool, len(*proposed))
	next := cloneDownloadRules(*proposed)
	for _, rule := range next {
		if seen[rule.MIMEType] {
			return nil, newSettingError(settingsErrDownloadDuplicate)
		}
		seen[rule.MIMEType] = true
		old, existed := previous[rule.MIMEType]
		switch rule.MIMEType {
		case "default", "image/webp", "image/avif", "image/heif", "image/png", "image/jpeg", "image/gif":
		default:
			if rule.MIMEType == "" || !existed {
				return nil, newSettingError(settingsErrDownloadSource)
			}
		}
		switch rule.Target {
		case "image/jpeg", "image/png", "image/webp":
		default:
			if rule.Target == "" || !existed || old.Target != rule.Target {
				return nil, newSettingError(settingsErrDownloadTarget)
			}
		}
		if q := rule.Quality; q != nil && !(0 <= *q && *q <= 1) &&
			(!existed || old.Quality == nil || *old.Quality != *q) {
			return nil, newSettingError(settingsErrDownloadQuality)
		}
	}
	return &next, nil
}
