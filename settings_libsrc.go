package main

import (
	"context"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

type libSrcSettings struct {
	ctrl     *LibrarySourceSettingsController
	loading  bool
	loaded   bool
	err      catalogError
	saving   string
	saveErr  catalogError
	failed   string
	retry    func()
	restart  bool
	access   backend.LibrarySourceSettingsAccess
	settings backend.LibrarySourceSettingsSnapshot
}

func (a *app) openLibSrc() *libSrcSettings {
	if server, ok := a.conn.(backend.LibrarySourceSettings); a.libSrc == nil && ok {
		a.libSrc = &libSrcSettings{ctrl: NewLibrarySourceSettingsController(server)}
		a.loadLibSrc()
	}
	return a.libSrc
}

func (a *app) loadLibSrc() {
	s := a.libSrc
	if s == nil || s.loading || s.saving != "" {
		return
	}
	s.loading, s.err = true, nil
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		err := ctrl.Load(ctx)
		access, _ := ctrl.Access()
		settings, ok := ctrl.Settings()
		return func() {
			s.loading = false
			if err != nil {
				s.err = func(m locales.Messages) string { return settingsErrorMessage(m, err) }
				return
			}
			s.loaded, s.access, s.settings = ok, access, settings
		}
	})
}

func (a *app) saveLibSrc(group settingsGroup, do func(context.Context, *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error)) {
	s := a.libSrc
	if s == nil || !s.loaded || s.saving != "" {
		return
	}
	s.saving, s.saveErr, s.failed = string(group), nil, ""
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		r, err := do(ctx, ctrl)
		return func() {
			s.saving = ""
			if err != nil {
				s.saveErr, s.failed = func(m locales.Messages) string { return settingsSaveErrorMessage(m, err) }, string(group)
				s.retry = func() { a.saveLibSrc(group, do) }
				return
			}
			s.settings = r.Settings
			s.restart = s.restart || r.KCEFRestartRequired
		}
	})
}

func (a *app) saveLibSrcGlobal(group settingsGroup, p backend.GlobalLibrarySourceSettingsPatch) {
	a.saveLibSrc(group, func(ctx context.Context, c *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error) {
		return c.SaveGlobal(ctx, p)
	})
}

func (a *app) saveLibSrcPersonal(group settingsGroup, p backend.PersonalLibraryUpdateSettingsPatch) {
	a.saveLibSrc(group, func(ctx context.Context, c *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error) {
		return c.SavePersonal(ctx, p)
	})
}

// libSrcSection 是书库与来源设置的一组：共用组标题下说明范围，保存失败的报错放在组首。
func (a *app) libSrcSection(s *libSrcSettings, group settingsGroup, shared bool, body func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	note := ""
	if shared {
		note = sharedNote(m, s.access.Legacy, s.access.CanManageGlobal)
	}
	settingsBusySection(settingsGroupTitle(m, group), note, s.saving == string(group), func() {
		if s.failed == string(group) {
			saveProblem(s.saveErr(m), s.retry)
		}
		body()
	})
}

// libSrcReady 在设置还没载入或载入失败时，用 title 占一组显示进度或报错，返回 false。
func libSrcReady(s *libSrcSettings, title string, reload func()) bool {
	c := ui.Current()
	if s == nil {
		return false
	}
	if s.loaded && s.err == nil {
		return true
	}
	settingsSection(title, "", func() {
		if s.err != nil {
			settingsProblem(s.err(locales.In(c.Locale())), reload)
		} else {
			settingsLoading()
		}
	})
	return false
}

var updateIntervals = []string{"0", "6", "12", "24", "48", "72", "168"}

func settingsUpdateIntervals(m locales.Messages) [][2]string {
	out := make([][2]string, 0, len(updateIntervals)+1)
	for _, value := range updateIntervals {
		out = append(out, [2]string{value, settingsUpdateIntervalLabel(m, value)})
	}
	return out
}

func (a *app) libraryUpdateSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingsFresh && a.libSrc != nil {
		a.loadLibSrc()
	}
	s := a.openLibSrc()
	if !libSrcReady(s, m.SettingsAutoCheckUpdates(), a.loadLibSrc) {
		return
	}
	busy := s.saving != ""
	autoCheck := settingsGroupAutoCheck
	a.libSrcSection(s, autoCheck, true, func() {
		g := s.settings.Global
		if g == nil {
			return
		}
		v := strconv.FormatFloat(g.UpdateInterval, 'f', -1, 64)
		opts := settingsUpdateIntervals(m)
		if !hasOption(opts, v) {
			opts = append(opts, [2]string{v, settingsUpdateIntervalLabel(m, v)})
		}
		a.settingPick("freq", m.SettingsCheckFrequency(), "", opts, v, busy || !s.access.CanManageGlobal, func(k string) {
			h, _ := strconv.ParseFloat(k, 64)
			a.saveLibSrcGlobal(autoCheck, backend.GlobalLibrarySourceSettingsPatch{UpdateInterval: &h})
		})
	})
	p := s.settings.Personal
	if p == nil {
		return
	}
	checking := settingsGroupCheck
	sw := func(key, label, hint string, v bool, patch func(*backend.PersonalLibraryUpdateSettingsPatch, *bool)) {
		if settingSwitchKey(key, label, hint, v, busy) {
			nv := !v
			var pp backend.PersonalLibraryUpdateSettingsPatch
			patch(&pp, &nv)
			a.saveLibSrcPersonal(checking, pp)
		}
	}
	a.libSrcSection(s, checking, false, func() {
		sw("settings-skip-unread-update", m.SettingsSkipUnread(), "", p.ExcludeUnreadChapters, func(pp *backend.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeUnreadChapters = v })
		sw("settings-skip-not-started", m.SettingsSkipNotStarted(), "", p.ExcludeNotStarted, func(pp *backend.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeNotStarted = v })
		sw("settings-skip-completed", m.SettingsSkipCompleted(), "", p.ExcludeCompleted, func(pp *backend.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeCompleted = v })
		sw("settings-refresh-manga", m.SettingsRefreshMangaInfo(), m.SettingsRefreshMangaInfoHint(), p.UpdateMangas, func(pp *backend.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.UpdateMangas = v })
	})
}

func hasOption(opts [][2]string, v string) bool {
	for _, o := range opts {
		if o[0] == v {
			return true
		}
	}
	return false
}

func (a *app) sourceServerSettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	if a.settingsFresh && a.libSrc != nil {
		a.loadLibSrc()
	}
	s := a.openLibSrc()
	if !libSrcReady(s, m.SettingsSourceSection(), a.loadLibSrc) {
		return
	}
	source := settingsGroupSources
	g := s.settings.Global
	off := s.saving != "" || g == nil || !s.access.CanManageGlobal
	save := func(group settingsGroup, p backend.GlobalLibrarySourceSettingsPatch) error {
		a.saveLibSrcGlobal(group, p)
		return nil
	}
	a.libSrcSection(s, source, true, func() {
		if g == nil {
			return // 普通账号读不到共用设置，只留说明
		}
		a.settingText("par", m.SettingsMaxSources(), m.SettingsMaxSourcesHint(),
			strconv.Itoa(g.MaxSourcesInParallel), textOpts{number: true, off: off}, func(v string) error {
				n, err := parseCount(m, v, m.SettingsSourceCount())
				if err != nil || n == 0 {
					return localizedSettingError(m.SettingsMaxSourcesError())
				}
				return save(source, backend.GlobalLibrarySourceSettingsPatch{MaxSourcesInParallel: &n})
			})
		a.settingText("localpath", m.SettingsLocalMangaPath(), m.SettingsLocalMangaPathHint(),
			g.LocalSourcePath, textOpts{wide: true, placeholder: m.SettingsDefault(), off: off}, func(v string) error {
				return save(source, backend.GlobalLibrarySourceSettingsPatch{LocalSourcePath: &v})
			})
		if settingSwitchKey("settings-kcef", m.SettingsKCEF(), m.SettingsKCEFHint(), g.KCEFEnabled, off) {
			v := !g.KCEFEnabled
			save(source, backend.GlobalLibrarySourceSettingsPatch{KCEFEnabled: &v})
		}
		if s.restart {
			settingsNote(m.SettingsKCEFRestart())
		}
	})
	if g == nil {
		return
	}

	flare := settingsGroupFlareSolverr
	f := g.FlareSolverr
	fp := func(p backend.FlareSolverrSettingsPatch) error {
		return save(flare, backend.GlobalLibrarySourceSettingsPatch{FlareSolverrSettingsPatch: p})
	}
	a.libSrcSection(s, flare, true, func() {
		if settingSwitchKey("settings-flare-enabled", m.SettingsUseFlareSolverr(), m.SettingsUseFlareSolverrHint(), f.Enabled, off) {
			v := !f.Enabled
			fp(backend.FlareSolverrSettingsPatch{Enabled: &v})
		}
		if !f.Enabled {
			return
		}
		settingsSub(func() {
			a.settingText("flare-url", m.SettingsFlareAddress(), "", f.URL, textOpts{wide: true, off: off}, func(v string) error {
				if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
					return localizedSettingError(m.SettingsFlareAddressError())
				}
				return fp(backend.FlareSolverrSettingsPatch{URL: &v})
			})
			a.settingText("flare-timeout", m.SettingsSettingTimeout(), "", strconv.Itoa(f.Timeout), textOpts{number: true, unit: m.SettingsSecondsUnit(), off: off}, func(v string) error {
				n, err := parseCount(m, v, m.SettingsTimeoutField())
				if err != nil {
					return err
				}
				return fp(backend.FlareSolverrSettingsPatch{Timeout: &n})
			})
			a.settingText("flare-session", m.SettingsSessionName(), "", f.SessionName, textOpts{off: off}, func(v string) error {
				return fp(backend.FlareSolverrSettingsPatch{SessionName: &v})
			})
			a.settingText("flare-ttl", m.SettingsSessionRetention(), "", strconv.Itoa(f.SessionTTL), textOpts{number: true, unit: m.SettingsMinutesUnit(), off: off}, func(v string) error {
				n, err := parseCount(m, v, m.SettingsSessionRetention())
				if err != nil {
					return err
				}
				return fp(backend.FlareSolverrSettingsPatch{SessionTTL: &n})
			})
			if settingSwitchKey("settings-flare-response", m.SettingsUseFlareResponse(), m.SettingsUseFlareResponseHint(), f.ResponseFallback, off) {
				v := !f.ResponseFallback
				fp(backend.FlareSolverrSettingsPatch{ResponseFallback: &v})
			}
		})
	})
}

func (a *app) librarySettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.categorySettings()
	a.libraryUpdateSettings()
	a.accountUpdateSettings()
	a.tagManager()
	settingsSection(m.SettingsLaterSection(), "", func() {
		settingRow(m.SettingsLaterAutoRemove(), m.SettingsLaterAutoRemoveHint(), func() {
			on := a.cfg.laterAutoRemove()
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if toggle(&on).Label(m.SettingsLaterAutoRemoveSwitch()).Changed() {
				a.cfg.LaterAutoRemove = onOff(on)
				a.saveConfig()
				a.sweepLater()
			}
		})
	})
}

func (a *app) sourceSettings() {
	if a.admin() {
		a.extensionSettings()
	}
	a.batchMigrationSettings()
	a.sourceServerSettings()
}
