package app

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// accountSettings stores shared UI state for backend.AccountSettings in Library and Downloads.
// Write one setting at a time and take the server response as authoritative. On failure reread instead of retrying the old value.
type accountSettings struct {
	loading, loaded bool
	err             error
	saving          settingsGroup
	failed          settingsGroup
	saveErr         error
	v               backend.Settings
	// Increment writes per write. Ignore a reread overtaken by a write because it reflects older values.
	writes int
	// Increment reads per fetch. On changes received during loading (applyChanges), start a new read and ignore the previous result.
	reads int
	// again defers a reread until saving ends. The write returns the entire post-write state, and reads cannot overwrite it mid-save.
	again bool
}

func (s *accountSettings) reloading() bool {
	return s.loading && s.failed != ""
}

func (a *app) openAccountSettings() *accountSettings {
	if _, ok := a.conn.(backend.AccountSettings); !ok {
		return nil
	}
	if a.accountSettings == nil {
		a.accountSettings = &accountSettings{}
		a.loadAccountSettings()
	} else if a.settingsFresh {
		a.loadAccountSettings()
	}
	return a.accountSettings
}

func (a *app) loadAccountSettings() {
	s := a.accountSettings
	server, ok := a.conn.(backend.AccountSettings)
	if s == nil || !ok {
		return
	}
	if s.saving != "" {
		s.again = true
		return
	}
	s.loading, s.err = true, nil
	s.reads++
	ctx, writes, reads := a.sessionCtx, s.writes, s.reads
	a.later(func() func() {
		v, err := server.AccountSettings(ctx)
		return func() {
			if a.accountSettings != s {
				return
			}
			if reads != s.reads {
				return
			}
			s.loading = false
			if writes != s.writes {
				return
			}
			s.err = err
			if err == nil {
				s.v, s.loaded = v, true
			}
		}
	})
}

func (a *app) saveAccountSettings(group settingsGroup, p backend.SettingsPatch) {
	s := a.accountSettings
	server, ok := a.conn.(backend.AccountSettings)
	if s == nil || !ok || !s.loaded || s.saving != "" || s.reloading() || s.err != nil {
		return
	}
	s.saving, s.failed, s.saveErr = group, "", nil
	s.writes++
	ctx := a.sessionCtx
	a.later(func() func() {
		v, err := server.SetAccountSettings(ctx, p)
		return func() {
			if a.accountSettings != s {
				return
			}
			s.saving = ""
			again := s.again
			s.again = false
			if err != nil {
				s.failed, s.saveErr = group, err
				a.loadAccountSettings()
				return
			}
			s.v = v
			if again {
				a.loadAccountSettings()
			}
		}
	})
}

// accountSection renders an account settings group. Show loading or error instead of invoking body until the settings are ready.
func (a *app) accountSection(s *accountSettings, group settingsGroup, body func()) {
	c := ui.Current()
	m := locales.In(c.Locale())
	settingsBusySection(settingsGroupTitle(m, group), "", live(func() bool {
		return s.saving == group || s.loading && s.failed == group || group == settingsGroupCheck && a.smartUpdatesSaving()
	}), func() {
		switch {
		case !s.loaded && s.err != nil:
			settingsProblem(settingsErrorMessage(m, s.err), a.loadAccountSettings)
			return
		case !s.loaded:
			settingsLoading()
			return
		}
		showReadErr := group == settingsGroupCheck ||
			(group == settingsGroupAutoDownload && s.failed == settingsGroupAutoDownload) ||
			(group == settingsGroupServerDownloads && s.failed != settingsGroupAutoDownload)
		if showReadErr && s.err != nil {
			settingsProblem(settingsErrorMessage(m, s.err), a.loadAccountSettings)
		}
		ui.DynamicOn(live(func() string {
			if s.failed == group && s.saving == "" && s.saveErr != nil {
				return settingsSaveErrorMessage(m, s.saveErr)
			}
			return ""
		}), func(msg string) {
			saveProblem(msg, nil)
		})
		body()
	})
}

// accountUpdateSettings shows which library titles to skip during update checks.
func (a *app) accountUpdateSettings() {
	c := ui.Current()
	s := a.openAccountSettings()
	if s == nil {
		return
	}
	m := locales.In(c.Locale())
	a.openSmartUpdates()
	type accKey struct {
		loaded    bool
		hasErr    bool
		reloading bool
		failed    settingsGroup
	}
	ui.DynamicOn(live(func() accKey { return accKey{s.loaded, s.err != nil, s.reloading(), s.failed} }), func(_ accKey) {
		a.accountSection(s, settingsGroupCheck, func() {
			busy := live(func() bool { return s.saving != "" || s.reloading() || s.err != nil })
			sw := func(key, label string, get func() bool, set func(*backend.SettingsPatch, *bool)) {
				settingSwitchKey(key, label, "", live(get), busy, func(nv bool) {
					var p backend.SettingsPatch
					set(&p, &nv)
					a.saveAccountSettings(settingsGroupCheck, p)
				})
			}
			sw("settings-skip-unread-update", m.SettingsSkipUnread(), func() bool { return s.v.UpdateSkipUnread }, func(p *backend.SettingsPatch, b *bool) { p.UpdateSkipUnread = b })
			sw("settings-skip-not-started", m.SettingsSkipNotStarted(), func() bool { return s.v.UpdateSkipUnstarted }, func(p *backend.SettingsPatch, b *bool) { p.UpdateSkipUnstarted = b })
			sw("settings-skip-completed", m.SettingsSkipCompleted(), func() bool { return s.v.UpdateSkipCompleted }, func(p *backend.SettingsPatch, b *bool) { p.UpdateSkipCompleted = b })
			a.smartUpdatesRow(m)
		})
	})
}

// accountDownloadSettings shows server download and automatic-download settings.
func (a *app) accountDownloadSettings() {
	c := ui.Current()
	s := a.openAccountSettings()
	if s == nil {
		return
	}
	m := locales.In(c.Locale())
	a.openDownloadPolicy()
	type accDLKey struct {
		policy    bool
		loaded    bool
		hasErr    bool
		reloading bool
		saving    settingsGroup
		failed    settingsGroup
		autoDL    bool
		dlLimit   int
		skipUnr   bool
		skipReup  bool
	}
	ui.DynamicOn(live(func() accDLKey {
		return accDLKey{
			policy:    a.downloadPolicyShown(),
			loaded:    s.loaded,
			hasErr:    s.err != nil,
			reloading: s.reloading(),
			saving:    s.saving,
			failed:    s.failed,
			autoDL:    s.v.AutoDownload,
			dlLimit:   s.v.AutoDownloadLimit,
			skipUnr:   s.v.AutoDownloadSkipUnread,
			skipReup:  s.v.AutoDownloadIgnoreReuploads,
		}
	}), func(k accDLKey) {
		deleteHint := m.SettingsDeleteAfterReadHint()
		if k.policy {
			deleteHint = m.SettingsDeleteAfterReadKeptHint()
		}
		busy := live(func() bool { return s.saving != "" || s.reloading() || s.err != nil })
		v := s.v
		group := settingsGroupServerDownloads
		a.accountSection(s, group, func() {
			settingsLink("settings-view-download-queue", m.SettingsViewDownloadQueue(), "", "", func() { a.goTo(sectionDownload) })
			settingSwitchTip("settings-delete-after-read", m.SettingsDeleteAfterRead(), staticTip("delete-after-read", deleteHint),
				live(func() bool { return s.v.DeleteAfterRead }), busy, func(on bool) {
					a.saveAccountSettings(group, backend.SettingsPatch{DeleteAfterRead: &on})
				})
		})
		if !s.loaded {
			return
		}

		auto := settingsGroupAutoDownload
		a.accountSection(s, auto, func() {
			settingSwitchKey("settings-auto-download", m.SettingsAutoDownloadChapters(), "",
				live(func() bool { return s.v.AutoDownload }), busy, func(on bool) {
					a.saveAccountSettings(auto, backend.SettingsPatch{AutoDownload: &on})
				})
			needsAuto := needsOn(m, v.AutoDownload, m.SettingsAutoDownloadChapters())
			needsAutoFn := live(func() string { return needsOn(m, s.v.AutoDownload, m.SettingsAutoDownloadChapters()) })
			settingsSub(func() {
				a.settingText("dl-limit", m.SettingsAutoDownloadLimit(), m.SettingsAutoDownloadLimitHint(), strconv.Itoa(v.AutoDownloadLimit),
					textOpts{number: true, unit: m.SettingsChapterUnit(), offFn: busy, why: needsAuto}, func(text string) error {
						n, err := parseCount(text, locales.Messages.SettingsAutoDownloadLimit)
						if err != nil {
							return err
						}
						if n > backend.MaxAutoDownloadLimit {
							return catalogError(func(m locales.Messages) string {
								return m.SettingsAutoDownloadLimitTooMany(strconv.Itoa(backend.MaxAutoDownloadLimit))
							})
						}
						a.saveAccountSettings(auto, backend.SettingsPatch{AutoDownloadLimit: &n})
						return nil
					})
				settingSwitchWhy("settings-download-skip-unread", m.SettingsSkipUnread(), "",
					live(func() bool { return s.v.AutoDownloadSkipUnread }), busy, needsAutoFn, func(on bool) {
						a.saveAccountSettings(auto, backend.SettingsPatch{AutoDownloadSkipUnread: &on})
					})
				settingSwitchWhy("settings-download-ignore-reuploads", m.SettingsIgnoreReuploads(), "",
					live(func() bool { return s.v.AutoDownloadIgnoreReuploads }), busy, needsAutoFn, func(on bool) {
						a.saveAccountSettings(auto, backend.SettingsPatch{AutoDownloadIgnoreReuploads: &on})
					})
			})
			if k.policy {
				a.downloadPolicyRows(m)
			}
		})
	})
}
