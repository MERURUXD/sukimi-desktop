package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 读写由 download_settings.go 串行处理，一次仅写一组并以服务端读回为准。
func (a *app) downloadSettingsView(c *ui.Context) {
	m := locales.In(c.Locale())
	a.offlineSettings(c)
	a.accountDownloadSettings(c)

	s := a.downloadSettings
	if s == nil || a.settingsFresh && !s.loading && !s.saving {
		s = a.loadDownloadSettings()
	}
	if s == nil {
		return
	}
	if s.loading && s.global == nil && s.personal == nil {
		settingsSection(c, m.SettingsServerDownloads(), "", func() { settingsLoading(c) })
		return
	}
	if s.accountErr != nil {
		settingsSection(c, m.SettingsServerDownloads(), "", func() {
			settingsProblem(c, settingsErrorMessage(m, s.accountErr), func() { a.loadDownloadSettings() })
		})
		return
	}
	busy := s.loading || s.saving
	section := func(group settingsGroup, shared bool, body func()) {
		note := ""
		if shared {
			note = sharedNote(m, s.access.Legacy, s.access.CanManageGlobal)
		}
		settingsBusySection(c, settingsGroupTitle(m, group), note, s.saving && a.dlSaving == string(group), func() {
			if s.saveErr != nil && !s.saving && a.dlSaving == string(group) {
				saveProblem(c, m.SettingsSaveFailed(settingsErrorMessage(m, s.saveErr)), func() {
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
		settingsLink(c, "settings-view-download-queue", m.SettingsViewDownloadQueue(), "", "", func() { a.goTo(sectionDownload) })
		if g == nil {
			if s.globalErr != nil {
				settingsProblem(c, settingsErrorMessage(m, s.globalErr), func() { a.loadDownloadSettings() })
			}
			return
		}
		off := busy || !s.access.CanManageGlobal
		a.settingText(c, "dl-path", m.SettingsDownloadPath(), m.SettingsDownloadPathHint(), g.Path,
			textOpts{wide: true, placeholder: m.SettingsDefault(), off: off}, func(v string) error {
				return saveG(settingsGroupServerDownloads, backend.GlobalDownloadSettingsPatch{Path: &v})
			})
		if settingSwitchKey(c, "settings-download-cbz", m.SettingsSaveCBZ(), "", g.CBZ, off) {
			v := !g.CBZ
			toast(saveG(settingsGroupServerDownloads, backend.GlobalDownloadSettingsPatch{CBZ: &v}))
		}
	})

	p := s.personal
	if p == nil {
		if s.personalErr != nil {
			settingsSection(c, m.SettingsAutoDownloadGroup(), "", func() {
				settingsProblem(c, settingsErrorMessage(m, s.personalErr), func() { a.loadDownloadSettings() })
			})
		}
	} else {
		section(settingsGroupAutoDownload, false, func() {
			if settingSwitchKey(c, "settings-auto-download", m.SettingsAutoDownloadChapters(), "", p.Auto, busy) {
				v := !p.Auto
				toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{Auto: &v}))
			}
			needsAuto := needsOn(m, p.Auto, m.SettingsAutoDownloadChapters())
			settingsSub(func() {
				a.settingText(c, "dl-limit", m.SettingsAutoDownloadLimit(), m.SettingsAutoDownloadLimitHint(), strconv.Itoa(p.Limit),
					textOpts{number: true, unit: m.SettingsChapterUnit(), off: busy, why: needsAuto}, func(v string) error {
						n, err := parseCount(m, v, m.SettingsAutoDownloadLimit())
						if err != nil {
							return err
						}
						return saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{Limit: &n})
					})
				if settingSwitchWhy(c, "settings-download-skip-unread", m.SettingsSkipUnread(), "", p.SkipUnread, busy, needsAuto) {
					v := !p.SkipUnread
					toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{SkipUnread: &v}))
				}
				if settingSwitchWhy(c, "settings-download-ignore-reuploads", m.SettingsIgnoreReuploads(), "", p.IgnoreReuploads, busy, needsAuto) {
					v := !p.IgnoreReuploads
					toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{IgnoreReuploads: &v}))
				}
			})
		})
	}

	if g != nil {
		section(settingsGroupConvertDownload, true, func() {
			a.conversionRules(c, "dlconv", g.Conversions, busy || !s.access.CanManageGlobal, func(rules []backend.DownloadConversion) {
				toast(saveG(settingsGroupConvertDownload, backend.GlobalDownloadSettingsPatch{Conversions: &rules}))
			})
		})
	}
	if p != nil {
		section(settingsGroupConvertRead, false, func() {
			a.conversionRules(c, "serveconv", p.Conversions, busy, func(rules []backend.DownloadConversion) {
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
func (a *app) conversionRules(c *ui.Context, key string, list backend.DownloadConversionList, off bool, save func([]backend.DownloadConversion)) {
	m := locales.In(c.Locale())
	t := c.Theme()
	if list.HasAdvancedOptions {
		settingsNote(c, m.SettingsConversionAdvanced())
		off = true
	}
	if len(list.Rules) == 0 {
		settingsNote(c, m.SettingsConversionEmpty())
	}
	with := func(i int, edit func(*backend.DownloadConversion)) []backend.DownloadConversion {
		rules := cloneDownloadRules(list.Rules)
		if edit == nil {
			return append(rules[:i], rules[i+1:]...)
		}
		edit(&rules[i])
		return rules
	}
	for i, r := range list.Rules {
		rk := key + "-" + r.MIMEType
		src := settingsConversionFormatLabel(m, r.MIMEType)
		settingRow(c, src, "", func() {
			ui.Row(c.Key(rk)).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, m.SettingsConversionTo()).FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
				items := make([]menuChoice, 0, len(convTargets))
				for _, o := range convTargets {
					label := settingsConversionFormatLabel(m, o)
					items = append(items, menuChoice{label: label, on: o == r.Target, do: func() {
						if o != r.Target {
							save(with(i, func(x *backend.DownloadConversion) { x.Target = o }))
						}
					}})
				}
				a.settingValueMenu(c, rk+"-to", m.SettingsConversionTo(), settingsConversionFormatLabel(m, r.Target), off, items)
				if r.Target != "image/png" { // PNG 无损，没有质量可调
					q := ""
					if r.Quality != nil {
						q = strconv.Itoa(int(*r.Quality*100 + 0.5))
					}
					d := a.draftText(rk+"-q", q)
					commit := func() {
						if off || d.text == d.base {
							return
						}
						v := strings.TrimSpace(d.text)
						var qv *float64
						if v != "" {
							n, err := strconv.Atoi(v)
							if err != nil || n < 1 || n > 100 {
								d.err = locales.Messages.SettingsConversionQualityError
								d.errText = d.text
								return
							}
							f := float64(n) / 100
							qv = &f
						}
						d.clearErr()
						save(with(i, func(x *backend.DownloadConversion) { x.Quality = qv }))
					}
					_, in := kitTextInput(c.Key("q"), &d.text, kitInputOpts{Size: sizeSM, Width: 84, Label: m.SettingsConversionQuality(src),
						Placeholder: m.SettingsConversionQualityDefault(), Unit: "%", Disabled: off, Invalid: d.err != nil})
					in.OnSubmit(commit)
					if d.text != d.base && !off {
						softButton(c.Key("settings-conversion-quality-undo-"+rk), m.SettingsActionUndo()).OnClick(func() {
							d.text = d.base
							d.clearErr()
						})
						settingsSolidButton(c, "settings-conversion-quality-save-"+rk, m.SettingsActionSave(), false, commit)
					}
					if d.err != nil {
						ui.Text(c, d.err(m)).FontSize(fontSmall).TextColor(errText(t)).Wrap().MaxWidth(200)
					}
				}
				toolButton(c, "del", m.SettingsConversionDelete(src), iconTrash, off, func() { save(with(i, nil)) })
			})
		})
	}
	if off {
		return
	}
	var left []string
	for _, o := range convSources {
		used := false
		for _, r := range list.Rules {
			used = used || r.MIMEType == o
		}
		if !used {
			left = append(left, o)
		}
	}
	if len(left) == 0 {
		return
	}
	face := func() {
		ui.Icon(c, iconPlus).Size(14, 14).Opacity(0.75)
		ui.Text(c, m.SettingsActionAddSourceFormat()).FontSize(fontBody).SingleLine()
	}
	var add ui.Element
	src := popSource{tint: ui.Transparent, glyph: func() { ui.Row(c).Padding(0, 14).Gap(6).AlignItems(ui.Center).Children(face) }}
	settingsForm(c, func() {
		add = ui.ButtonBase(c.Key(key+"-add")).Label(m.SettingsActionAddSourceFormat()).Height(32).Padding(0, 14).Gap(6).Radius(16).
			AlignItems(ui.Center).Margin(0, 0, 0, -14).Children(face)
		if add.Hovered() {
			add.Background(fillColor(t))
			src.tint = fillColor(t)
		}
	})
	items := make([]menuChoice, 0, len(left))
	for _, o := range left {
		items = append(items, menuChoice{label: settingsConversionFormatLabel(m, o), do: func() {
			// 新加的默认转 WebP、质量用默认，和网页版一致
			save(append(cloneDownloadRules(list.Rules), backend.DownloadConversion{MIMEType: o, Target: "image/webp"}))
		}})
	}
	a.choiceMenu(c, key+"-add", add, ui.AnchorTopStart, m.SettingsConversionAddSource(), src, items)
}
