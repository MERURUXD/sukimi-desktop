package main

import (
	"context"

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
	unported("settings_libsrc.go:app.libSrcSection")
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
	unported("settings_libsrc.go:app.libraryUpdateSettings")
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
	unported("settings_libsrc.go:app.sourceServerSettings")
}

func (a *app) librarySettings() {
	unported("settings_libsrc.go:app.librarySettings")
}

func (a *app) sourceSettings() {
	if a.admin() {
		a.extensionSettings()
	}
	a.batchMigrationSettings()
	a.sourceServerSettings()
}
