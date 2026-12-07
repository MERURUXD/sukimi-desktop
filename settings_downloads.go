package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 读写由 download_settings.go 串行处理，一次仅写一组并以服务端读回为准。
func (a *app) downloadSettingsView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.offlineSettings()
	a.accountDownloadSettings()

	s := a.downloadSettings
	if s == nil || a.settingsFresh && !s.loading && !s.saving {
		s = a.loadDownloadSettings()
	}
	if s == nil {
		return
	}
	if s.loading && s.global == nil && s.personal == nil {
		settingsSection(m.SettingsServerDownloads(), "", func() { settingsLoading() })
		return
	}
	if s.accountErr != nil {
		settingsSection(m.SettingsServerDownloads(), "", func() {
			settingsProblem(settingsErrorMessage(m, s.accountErr), func() { a.loadDownloadSettings() })
		})
		return
	}
	busy := s.loading || s.saving
	section := func(group settingsGroup, shared bool, body func()) {
		note := ""
		if shared {
			note = sharedNote(m, s.access.Legacy, s.access.CanManageGlobal)
		}
		settingsBusySection(settingsGroupTitle(m, group), note, s.saving && a.dlSaving == string(group), func() {
			if s.saveErr != nil && !s.saving && a.dlSaving == string(group) {
				saveProblem(m.SettingsSaveFailed(settingsErrorMessage(m, s.saveErr)), func() {
					if err := a.retryDownloadSettingsSave(); err != nil {
						a.fail(settingsErrorMessage(m, err))
					}
				})
			}
			body()
		})
	}
	saveG := func(group settingsGroup, p backend.GlobalDownloadSettingsPatch) error {
		a.dlSaving = string(group)
		return a.saveGlobalDownloadSettings(p)
	}
	saveP := func(group settingsGroup, p backend.PersonalDownloadSettingsPatch) error {
		a.dlSaving = string(group)
		return a.savePersonalDownloadSettings(p)
	}
	toast := func(err error) {
		if err != nil {
			a.fail(settingsErrorMessage(m, err))
		}
	}

	// 普通账号读不到共用的下载设置（服务端不给），只留说明
	g := s.global
	section(settingsGroupServerDownloads, true, func() {
		settingsLink("settings-view-download-queue", m.SettingsViewDownloadQueue(), "", "", func() { a.goTo(sectionDownload) })
		if g == nil {
			if s.globalErr != nil {
				settingsProblem(settingsErrorMessage(m, s.globalErr), func() { a.loadDownloadSettings() })
			}
			return
		}
		off := busy || !s.access.CanManageGlobal
		a.settingText("dl-path", m.SettingsDownloadPath(), m.SettingsDownloadPathHint(), g.Path,
			textOpts{wide: true, placeholder: m.SettingsDefault(), off: off}, func(v string) error {
				return saveG(settingsGroupServerDownloads, backend.GlobalDownloadSettingsPatch{Path: &v})
			})
		if settingSwitchKey("settings-download-cbz", m.SettingsSaveCBZ(), "", g.CBZ, off) {
			v := !g.CBZ
			toast(saveG(settingsGroupServerDownloads, backend.GlobalDownloadSettingsPatch{CBZ: &v}))
		}
	})

	p := s.personal
	if p == nil {
		if s.personalErr != nil {
			settingsSection(m.SettingsAutoDownloadGroup(), "", func() {
				settingsProblem(settingsErrorMessage(m, s.personalErr), func() { a.loadDownloadSettings() })
			})
		}
	} else {
		section(settingsGroupAutoDownload, false, func() {
			if settingSwitchKey("settings-auto-download", m.SettingsAutoDownloadChapters(), "", p.Auto, busy) {
				v := !p.Auto
				toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{Auto: &v}))
			}
			needsAuto := needsOn(m, p.Auto, m.SettingsAutoDownloadChapters())
			settingsSub(func() {
				a.settingText("dl-limit", m.SettingsAutoDownloadLimit(), m.SettingsAutoDownloadLimitHint(), strconv.Itoa(p.Limit),
					textOpts{number: true, unit: m.SettingsChapterUnit(), off: busy, why: needsAuto}, func(v string) error {
						n, err := parseCount(m, v, m.SettingsAutoDownloadLimit())
						if err != nil {
							return err
						}
						return saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{Limit: &n})
					})
				if settingSwitchWhy("settings-download-skip-unread", m.SettingsSkipUnread(), "", p.SkipUnread, busy, needsAuto) {
					v := !p.SkipUnread
					toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{SkipUnread: &v}))
				}
				if settingSwitchWhy("settings-download-ignore-reuploads", m.SettingsIgnoreReuploads(), "", p.IgnoreReuploads, busy, needsAuto) {
					v := !p.IgnoreReuploads
					toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{IgnoreReuploads: &v}))
				}
			})
		})
	}

	if g != nil {
		section(settingsGroupConvertDownload, true, func() {
			a.conversionRules("dlconv", g.Conversions, busy || !s.access.CanManageGlobal, func(rules []backend.DownloadConversion) {
				toast(saveG(settingsGroupConvertDownload, backend.GlobalDownloadSettingsPatch{Conversions: &rules}))
			})
		})
	}
	if p != nil {
		section(settingsGroupConvertRead, false, func() {
			a.conversionRules("serveconv", p.Conversions, busy, func(rules []backend.DownloadConversion) {
				toast(saveP(settingsGroupConvertRead, backend.PersonalDownloadSettingsPatch{Conversions: &rules}))
			})
		})
	}
}

// 源格式和目标格式，取值照 download_settings.go 的 prepareDownloadRules。
var (
	convSources = []string{"image/png", "image/jpeg", "image/webp", "image/avif", "image/heif", "image/gif", "default"}
	convTargets = []string{"image/jpeg", "image/png", "image/webp"}
)

// conversionRules：任一改动都会整份提交；服务端规则带超时、请求头等高级选项时只看不改，免得抹掉。
func (a *app) conversionRules(key string, list backend.DownloadConversionList, off bool, save func([]backend.DownloadConversion)) {
	unported("settings_downloads.go:app.conversionRules")
}
