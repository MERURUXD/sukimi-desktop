package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// accountSettings 是个人设置（backend.AccountSettings）的界面状态，书库与下载两栏共用。
// 一次只写一项，以服务端回的为准；写失败后不重发旧值，重读照现状显示。
type accountSettings struct {
	loading, loaded bool
	err             error
	saving          settingsGroup
	failed          settingsGroup
	saveErr         error
	v               backend.Settings
	// writes 每写一次加一：重读发出后又写过的，重读回来的是写之前的，不用
	writes int
	// reads 每读一次加一：读的途中服务端说又变了（applyChanges）就再读，前一份不用
	reads int
	// again：保存途中要重读的，等保存完再读。写的回包是服务端写后的整份，读和写不重叠，谁也盖不掉谁
	again bool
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
	s.loading = true
	s.reads++
	ctx, writes, reads := a.sessionCtx, s.writes, s.reads
	a.later(func() func() {
		v, err := server.AccountSettings(ctx)
		return func() {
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
	if s == nil || !ok || !s.loaded || s.saving != "" {
		return
	}
	s.saving, s.failed, s.saveErr = group, "", nil
	s.writes++
	ctx := a.sessionCtx
	a.later(func() func() {
		v, err := server.SetAccountSettings(ctx, p)
		return func() {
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

// accountSection 画账号设置的一组；没载入好时组里显示进度或报错，body 不画。
func (a *app) accountSection(c *ui.Context, s *accountSettings, group settingsGroup, body func()) {
	m := locales.In(c.Locale())
	settingsBusySection(c, settingsGroupTitle(m, group), "", s.saving == group, func() {
		switch {
		case !s.loaded && s.err != nil:
			settingsProblem(c, settingsErrorMessage(m, s.err), a.loadAccountSettings)
			return
		case !s.loaded:
			settingsLoading(c)
			return
		}
		if s.failed == group && s.saving == "" {
			saveProblem(c, settingsSaveErrorMessage(m, s.saveErr), nil)
		}
		body()
	})
}

// accountUpdateSettings 是书库栏里检查更新时跳过哪些作品。
func (a *app) accountUpdateSettings(c *ui.Context) {
	s := a.openAccountSettings()
	if s == nil {
		return
	}
	m := locales.In(c.Locale())
	a.accountSection(c, s, settingsGroupCheck, func() {
		busy := s.saving != ""
		v := s.v
		sw := func(key, label string, on bool, set func(*backend.SettingsPatch, *bool)) {
			if settingSwitchKey(c, key, label, "", on, busy) {
				nv := !on
				var p backend.SettingsPatch
				set(&p, &nv)
				a.saveAccountSettings(settingsGroupCheck, p)
			}
		}
		sw("settings-skip-unread-update", m.SettingsSkipUnread(), v.UpdateSkipUnread, func(p *backend.SettingsPatch, b *bool) { p.UpdateSkipUnread = b })
		sw("settings-skip-not-started", m.SettingsSkipNotStarted(), v.UpdateSkipUnstarted, func(p *backend.SettingsPatch, b *bool) { p.UpdateSkipUnstarted = b })
		sw("settings-skip-completed", m.SettingsSkipCompleted(), v.UpdateSkipCompleted, func(p *backend.SettingsPatch, b *bool) { p.UpdateSkipCompleted = b })
	})
}

// accountDownloadSettings 是下载栏里的服务端下载与自动下载。
func (a *app) accountDownloadSettings(c *ui.Context) {
	s := a.openAccountSettings()
	if s == nil {
		return
	}
	m := locales.In(c.Locale())
	busy := s.saving != ""
	v := s.v
	group := settingsGroupServerDownloads
	a.accountSection(c, s, group, func() {
		settingsLink(c, "settings-view-download-queue", m.SettingsViewDownloadQueue(), "", "", func() { a.goTo(sectionDownload) })
		if settingSwitchKey(c, "settings-delete-after-read", m.SettingsDeleteAfterRead(), m.SettingsDeleteAfterReadHint(), v.DeleteAfterRead, busy) {
			on := !v.DeleteAfterRead
			a.saveAccountSettings(group, backend.SettingsPatch{DeleteAfterRead: &on})
		}
	})
	if !s.loaded {
		return
	}

	auto := settingsGroupAutoDownload
	a.accountSection(c, s, auto, func() {
		if settingSwitchKey(c, "settings-auto-download", m.SettingsAutoDownloadChapters(), "", v.AutoDownload, busy) {
			on := !v.AutoDownload
			a.saveAccountSettings(auto, backend.SettingsPatch{AutoDownload: &on})
		}
		needsAuto := needsOn(m, v.AutoDownload, m.SettingsAutoDownloadChapters())
		settingsSub(func() {
			a.settingText(c, "dl-limit", m.SettingsAutoDownloadLimit(), m.SettingsAutoDownloadLimitHint(), strconv.Itoa(v.AutoDownloadLimit),
				textOpts{number: true, unit: m.SettingsChapterUnit(), off: busy, why: needsAuto}, func(text string) error {
					n, err := parseCount(m, text, m.SettingsAutoDownloadLimit())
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
			if settingSwitchWhy(c, "settings-download-skip-unread", m.SettingsSkipUnread(), "", v.AutoDownloadSkipUnread, busy, needsAuto) {
				on := !v.AutoDownloadSkipUnread
				a.saveAccountSettings(auto, backend.SettingsPatch{AutoDownloadSkipUnread: &on})
			}
			if settingSwitchWhy(c, "settings-download-ignore-reuploads", m.SettingsIgnoreReuploads(), "", v.AutoDownloadIgnoreReuploads, busy, needsAuto) {
				on := !v.AutoDownloadIgnoreReuploads
				a.saveAccountSettings(auto, backend.SettingsPatch{AutoDownloadIgnoreReuploads: &on})
			}
		})
	})
}
