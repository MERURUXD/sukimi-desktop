package app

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
	restart  bool
	access   backend.LibrarySourceSettingsAccess
	settings backend.LibrarySourceSettingsSnapshot
}

func (s *libSrcSettings) reloading() bool {
	return s.loading && s.failed != ""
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
			if a.libSrc != s {
				return
			}
			s.loading = false
			if err != nil {
				s.err = func(m locales.Messages) string { return settingsErrorMessage(m, err) }
				return
			}
			if s.loaded && s.settings.Global != nil && settings.Global != nil && s.settings.Global.KCEFEnabled != settings.Global.KCEFEnabled {
				s.restart = true
			}
			s.loaded, s.access, s.settings = ok, access, settings
		}
	})
}

// saveLibSrc runs one write. done may be nil. The result is false, and done is never called, when no write can start now.
func (a *app) saveLibSrc(group settingsGroup, do func(context.Context, *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error), done func(ok bool)) bool {
	s := a.libSrc
	if s == nil || !s.loaded || s.reloading() || s.saving != "" || s.err != nil {
		return false
	}
	s.saving, s.saveErr, s.failed = string(group), nil, ""
	ctx, ctrl := a.sessionCtx, s.ctrl
	a.later(func() func() {
		r, err := do(ctx, ctrl)
		return func() {
			if a.libSrc != s {
				return
			}
			s.saving = ""
			if done != nil {
				defer done(err == nil)
			}
			if err != nil {
				s.saveErr, s.failed = func(m locales.Messages) string { return settingsSaveErrorMessage(m, err) }, string(group)
				a.loadLibSrc()
				return
			}
			s.settings = r.Settings
			s.restart = s.restart || r.KCEFRestartRequired
		}
	})
	return true
}

func (a *app) saveLibSrcGlobal(group settingsGroup, p backend.GlobalLibrarySourceSettingsPatch) {
	a.saveLibSrc(group, func(ctx context.Context, c *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error) {
		return c.SaveGlobal(ctx, p)
	}, nil)
}

func (a *app) saveLibSrcPersonal(group settingsGroup, p backend.PersonalLibraryUpdateSettingsPatch) {
	a.saveLibSrc(group, func(ctx context.Context, c *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error) {
		return c.SavePersonal(ctx, p)
	}, nil)
}

// libSrcSection builds a library and source settings group. Explain the scope below the heading and place save errors at the top.
func (a *app) libSrcSection(s *libSrcSettings, group settingsGroup, shared bool, body func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	note := ""
	if shared {
		note = sharedNote(m, s.access.Legacy, s.access.CanManageGlobal)
	}
	isTop := group == settingsGroupAutoCheck || group == settingsGroupSources
	settingsBusySection(settingsGroupTitle(m, group), note, live(func() bool { return s.saving == string(group) || (s.loading && s.failed == string(group)) }), func() {
		if isTop && s.err != nil {
			settingsProblem(s.err(m), a.loadLibSrc)
		}
		ui.DynamicOn(live(func() string {
			if s.failed == string(group) && s.saveErr != nil {
				return s.saveErr(m)
			}
			return ""
		}), func(errText string) {
			saveProblem(errText, nil)
		})
		body()
	})
}

// libSrcReady renders a group with title and loading or error feedback when settings are unavailable, and returns false.
func libSrcReady(s *libSrcSettings, title string, reload func()) bool {
	c := ui.Current()
	if s == nil {
		return false
	}
	if s.loaded {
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
	if s == nil {
		return
	}
	type libState struct {
		loaded    bool
		reloading bool
		hasErr    bool
		saving    string
		hasG      bool
		hasP      bool
		freq      float64
	}
	ui.DynamicOn(live(func() libState {
		var freq float64
		if s.settings.Global != nil {
			freq = s.settings.Global.UpdateInterval
		}
		return libState{
			loaded:    s.loaded,
			reloading: s.reloading(),
			hasErr:    s.err != nil,
			saving:    s.saving,
			hasG:      s.settings.Global != nil,
			hasP:      s.settings.Personal != nil,
			freq:      freq,
		}
	}), func(_ libState) {
		if !libSrcReady(s, m.SettingsAutoCheckUpdates(), a.loadLibSrc) {
			return
		}
		busy := live(func() bool { return s.reloading() || s.saving != "" || s.err != nil })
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
			a.settingPick("freq", m.SettingsCheckFrequency(), "", opts, v, s.reloading() || s.saving != "" || !s.access.CanManageGlobal || s.err != nil, func(k string) {
				h, _ := strconv.ParseFloat(k, 64)
				a.saveLibSrcGlobal(autoCheck, backend.GlobalLibrarySourceSettingsPatch{UpdateInterval: &h})
			})
		})
		if s.settings.Personal == nil {
			return
		}
		checking := settingsGroupCheck
		sw := func(key, label, hint string, get func() bool, patch func(*backend.PersonalLibraryUpdateSettingsPatch, *bool)) {
			settingSwitchKey(key, label, hint, live(get), busy, func(nv bool) {
				var pp backend.PersonalLibraryUpdateSettingsPatch
				patch(&pp, &nv)
				a.saveLibSrcPersonal(checking, pp)
			})
		}
		a.libSrcSection(s, checking, false, func() {
			sw("settings-skip-unread-update", m.SettingsSkipUnread(), "", func() bool { return s.settings.Personal.ExcludeUnreadChapters }, func(pp *backend.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeUnreadChapters = v })
			sw("settings-skip-not-started", m.SettingsSkipNotStarted(), "", func() bool { return s.settings.Personal.ExcludeNotStarted }, func(pp *backend.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeNotStarted = v })
			sw("settings-skip-completed", m.SettingsSkipCompleted(), "", func() bool { return s.settings.Personal.ExcludeCompleted }, func(pp *backend.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.ExcludeCompleted = v })
			sw("settings-refresh-manga", m.SettingsRefreshMangaInfo(), m.SettingsRefreshMangaInfoHint(), func() bool { return s.settings.Personal.UpdateMangas }, func(pp *backend.PersonalLibraryUpdateSettingsPatch, v *bool) { pp.UpdateMangas = v })
		})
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
	if s == nil {
		return
	}
	// Rows follow their values live, as in serverConfSettings.
	type srcState struct {
		loaded  bool
		hasErr  bool
		hasG    bool
		restart bool
		flareOn bool
	}
	global := func() backend.GlobalLibrarySourceSettings {
		if g := s.settings.Global; g != nil {
			return *g
		}
		return backend.GlobalLibrarySourceSettings{}
	}
	ui.DynamicOn(live(func() srcState {
		return srcState{loaded: s.loaded, hasErr: s.err != nil, hasG: s.settings.Global != nil, restart: s.restart, flareOn: global().FlareSolverr.Enabled}
	}), func(_ srcState) {
		if !libSrcReady(s, m.SettingsSourceSection(), a.loadLibSrc) {
			return
		}
		source := settingsGroupSources
		g := s.settings.Global
		offFn := live(func() bool {
			return s.reloading() || s.saving != "" || s.settings.Global == nil || !s.access.CanManageGlobal || s.err != nil
		})
		save := func(group settingsGroup, p backend.GlobalLibrarySourceSettingsPatch) error {
			a.saveLibSrcGlobal(group, p)
			return nil
		}
		a.libSrcSection(s, source, true, func() {
			if g == nil {
				return // Regular accounts cannot load shared settings; show the explanation without editable controls.
			}
			a.settingStepper("max-sources", m.SettingsMaxSources(), m.SettingsMaxSourcesHint(), settingStepOpts{
				min: 1, max: 20, value: func() int { return global().MaxSourcesInParallel },
				off: func() bool { return s.settings.Global == nil || !s.access.CanManageGlobal || s.err != nil },
				save: func(n int, done func(bool)) bool {
					return a.saveLibSrc(source, func(ctx context.Context, c *LibrarySourceSettingsController) (LibrarySourceSettingsSaveResult, error) {
						return c.SaveGlobal(ctx, backend.GlobalLibrarySourceSettingsPatch{MaxSourcesInParallel: &n})
					}, done)
				},
			})
			a.settingTextLive("localpath", m.SettingsLocalMangaPath(), m.SettingsLocalMangaPathHint(),
				func() string { return global().LocalSourcePath }, textOpts{wide: true, placeholder: m.SettingsDefault(), offFn: offFn}, func(v string) error {
					return save(source, backend.GlobalLibrarySourceSettingsPatch{LocalSourcePath: &v})
				})
			settingSwitchKey("settings-kcef", m.SettingsKCEF(), m.SettingsKCEFHint(), live(func() bool { return s.settings.Global != nil && s.settings.Global.KCEFEnabled }), offFn, func(v bool) {
				save(source, backend.GlobalLibrarySourceSettingsPatch{KCEFEnabled: &v})
			})
			if s.restart {
				settingsNote(m.SettingsKCEFRestart())
			}
		})
		if g == nil {
			return
		}

		flare := settingsGroupFlareSolverr
		fp := func(p backend.FlareSolverrSettingsPatch) error {
			return save(flare, backend.GlobalLibrarySourceSettingsPatch{FlareSolverrSettingsPatch: p})
		}
		a.libSrcSection(s, flare, true, func() {
			settingSwitchKey("settings-flare-enabled", m.SettingsUseFlareSolverr(), m.SettingsUseFlareSolverrHint(),
				live(func() bool { return s.settings.Global != nil && s.settings.Global.FlareSolverr.Enabled }), offFn, func(v bool) {
					fp(backend.FlareSolverrSettingsPatch{Enabled: &v})
				})
			if !g.FlareSolverr.Enabled {
				return
			}
			settingsSub(func() {
				a.settingTextLive("flare-url", m.SettingsFlareAddress(), "", func() string { return global().FlareSolverr.URL }, textOpts{wide: true, offFn: offFn}, func(v string) error {
					if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
						return catalogError(locales.Messages.SettingsFlareAddressError)
					}
					return fp(backend.FlareSolverrSettingsPatch{URL: &v})
				})
				a.settingTextLive("flare-timeout", m.SettingsSettingTimeout(), "", func() string { return strconv.Itoa(global().FlareSolverr.Timeout) }, textOpts{number: true, unit: m.SettingsSecondsUnit(), offFn: offFn}, func(v string) error {
					n, err := parseCount(v, locales.Messages.SettingsTimeoutField)
					if err != nil {
						return err
					}
					return fp(backend.FlareSolverrSettingsPatch{Timeout: &n})
				})
				a.settingTextLive("flare-session", m.SettingsSessionName(), "", func() string { return global().FlareSolverr.SessionName }, textOpts{offFn: offFn}, func(v string) error {
					return fp(backend.FlareSolverrSettingsPatch{SessionName: &v})
				})
				a.settingTextLive("flare-ttl", m.SettingsSessionRetention(), "", func() string { return strconv.Itoa(global().FlareSolverr.SessionTTL) }, textOpts{number: true, unit: m.SettingsMinutesUnit(), offFn: offFn}, func(v string) error {
					n, err := parseCount(v, locales.Messages.SettingsSessionRetention)
					if err != nil {
						return err
					}
					return fp(backend.FlareSolverrSettingsPatch{SessionTTL: &n})
				})
				settingSwitchKey("settings-flare-response", m.SettingsUseFlareResponse(), m.SettingsUseFlareResponseHint(),
					live(func() bool { return s.settings.Global != nil && s.settings.Global.FlareSolverr.ResponseFallback }), offFn, func(v bool) {
						fp(backend.FlareSolverrSettingsPatch{ResponseFallback: &v})
					})
			})
		})
	})
}

func (a *app) librarySettings() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.shelfSettings()
	a.libraryUpdateSettings()
	a.accountUpdateSettings()
	a.tagManager()
	ui.DynamicOn(live(a.managesShelves), func(shelves bool) {
		if !shelves { // Otherwise an option of the shelf.
			a.laterSettings(m)
		}
	})
}

func (a *app) laterSettings(m locales.Messages) {
	settingsSection(m.SettingsLaterSection(), "", func() {
		settingRow(m.SettingsLaterAutoRemove(), m.SettingsLaterAutoRemoveHint(), func() {
			toggle(live(func() bool { return a.cfg.laterAutoRemove() }), func(on bool) {
				a.cfg.LaterAutoRemove = onOff(on)
				a.saveConfig()
				a.sweepLater()
			}).Label(m.SettingsLaterAutoRemoveSwitch())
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
