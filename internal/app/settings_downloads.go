package app

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// download_settings.go serializes loads and saves, writing one settings group at a time and using the server's read-back as authoritative.
func (a *app) downloadSettingsView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	settingsSection("", "", func() {
		settingsLink("storage", m.SettingsOfflineReading(), m.SettingsOfflineInStorage(), "", func() { a.settingsTab = "storage"; a.openSettingsPage(pageOfflineStorage) })
	})
	a.accountDownloadSettings()

	s := a.downloadSettings
	if s == nil || a.settingsFresh && !s.loading && !s.saving {
		s = a.loadDownloadSettings()
	}
	if s == nil {
		return
	}
	// A reload replaces the settings state; late results stay on the old instance. Bind the view to the current instance.
	ui.DynamicOn(live(func() *downloadSettingsState { return a.downloadSettings }), func(s *downloadSettingsState) {
		if s != nil {
			a.serverDownloadSettings(m, s)
		}
	})
}

func (a *app) serverDownloadSettings(m locales.Messages, s *downloadSettingsState) {
	type dlViewKey struct {
		loading    bool
		saving     bool
		hasAccErr  bool
		hasG       bool
		hasP       bool
		hasGErr    bool
		hasPErr    bool
		canManage  bool
		gPath      string
		gCBZ       bool
		gConvLen   int
		pAuto      bool
		pLimit     int
		pConvLen   int
		hasSaveErr bool
		dlSaving   string
	}
	ui.DynamicOn(live(func() dlViewKey {
		k := dlViewKey{
			loading:    s.loading,
			saving:     s.saving,
			hasAccErr:  s.accountErr != nil,
			hasG:       s.global != nil,
			hasP:       s.personal != nil,
			hasGErr:    s.globalErr != nil,
			hasPErr:    s.personalErr != nil,
			canManage:  s.access.CanManageGlobal,
			hasSaveErr: s.saveErr != nil,
			dlSaving:   a.dlSaving,
		}
		if s.global != nil {
			k.gPath = s.global.Path
			k.gCBZ = s.global.CBZ
			k.gConvLen = len(s.global.Conversions.Rules)
		}
		if s.personal != nil {
			k.pAuto = s.personal.Auto
			k.pLimit = s.personal.Limit
			k.pConvLen = len(s.personal.Conversions.Rules)
		}
		return k
	}), func(_ dlViewKey) {
		hasData := s.global != nil || s.personal != nil
		if !hasData && s.accountErr != nil {
			settingsSection(m.SettingsServerDownloads(), "", func() {
				settingsProblem(settingsErrorMessage(m, s.accountErr), func() { a.loadDownloadSettings() })
			})
			return
		}
		if !hasData && s.loading {
			settingsSection(m.SettingsServerDownloads(), "", func() { settingsLoading() })
			return
		}
		busy := s.loading || s.saving
		globalOff := busy || !s.access.CanManageGlobal || s.accountErr != nil || s.globalErr != nil
		globalOffFn := live(func() bool {
			return s.loading || s.saving || !s.access.CanManageGlobal || s.accountErr != nil || s.globalErr != nil
		})
		personalOff := busy || s.accountErr != nil || s.personalErr != nil
		personalOffFn := live(func() bool {
			return s.loading || s.saving || s.accountErr != nil || s.personalErr != nil
		})
		section := func(group settingsGroup, shared bool, body func()) {
			note := ""
			if shared {
				note = sharedNote(m, s.access.Legacy, s.access.CanManageGlobal)
			}
			settingsBusySection(settingsGroupTitle(m, group), note, live(func() bool { return (s.saving || (s.loading && s.saveErr != nil)) && a.dlSaving == string(group) }), func() {
				if group == settingsGroupServerDownloads && s.accountErr != nil {
					settingsProblem(settingsErrorMessage(m, s.accountErr), func() { a.loadDownloadSettings() })
				}
				if s.saveErr != nil && !s.saving && a.dlSaving == string(group) {
					saveProblem(m.SettingsSaveFailed(settingsErrorMessage(m, s.saveErr)), nil)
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

		// The server does not expose global download settings to non-admin accounts.
		g := s.global
		section(settingsGroupServerDownloads, true, func() {
			if g != nil && s.globalErr != nil {
				settingsProblem(settingsErrorMessage(m, s.globalErr), func() { a.loadDownloadSettings() })
			}
			settingsLink("settings-view-download-queue", m.SettingsViewDownloadQueue(), "", "", func() { a.goTo(sectionDownload) })
			if g == nil {
				if s.globalErr != nil {
					settingsProblem(settingsErrorMessage(m, s.globalErr), func() { a.loadDownloadSettings() })
				}
				return
			}
			a.settingText("dl-path", m.SettingsDownloadPath(), "", g.Path,
				textOpts{wide: true, placeholder: m.SettingsDefault(), off: globalOff, tip: staticTip("dl-path", m.SettingsDownloadPathHint())}, func(v string) error {
					return saveG(settingsGroupServerDownloads, backend.GlobalDownloadSettingsPatch{Path: &v})
				})
			settingSwitchKey("settings-download-cbz", m.SettingsSaveCBZ(), "",
				live(func() bool { return s.global != nil && s.global.CBZ }), globalOffFn, func(v bool) {
					toast(saveG(settingsGroupServerDownloads, backend.GlobalDownloadSettingsPatch{CBZ: &v}))
				})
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
				if s.personalErr != nil {
					settingsProblem(settingsErrorMessage(m, s.personalErr), func() { a.loadDownloadSettings() })
				}
				settingSwitchKey("settings-auto-download", m.SettingsAutoDownloadChapters(), "",
					live(func() bool { return s.personal != nil && s.personal.Auto }), personalOffFn, func(v bool) {
						toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{Auto: &v}))
					})
				needsAuto := needsOn(m, p.Auto, m.SettingsAutoDownloadChapters())
				needsAutoFn := live(func() string {
					if s.personal == nil {
						return ""
					}
					return needsOn(m, s.personal.Auto, m.SettingsAutoDownloadChapters())
				})
				settingsSub(func() {
					a.settingText("dl-limit", m.SettingsAutoDownloadLimit(), m.SettingsAutoDownloadLimitHint(), strconv.Itoa(p.Limit),
						textOpts{number: true, unit: m.SettingsChapterUnit(), off: personalOff, why: needsAuto}, func(v string) error {
							n, err := parseCount(v, locales.Messages.SettingsAutoDownloadLimit)
							if err != nil {
								return err
							}
							return saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{Limit: &n})
						})
					settingSwitchWhy("settings-download-skip-unread", m.SettingsSkipUnread(), "",
						live(func() bool { return s.personal != nil && s.personal.SkipUnread }), personalOffFn, needsAutoFn, func(v bool) {
							toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{SkipUnread: &v}))
						})
					settingSwitchWhy("settings-download-ignore-reuploads", m.SettingsIgnoreReuploads(), "",
						live(func() bool { return s.personal != nil && s.personal.IgnoreReuploads }), personalOffFn, needsAutoFn, func(v bool) {
							toast(saveP(settingsGroupAutoDownload, backend.PersonalDownloadSettingsPatch{IgnoreReuploads: &v}))
						})
				})
			})
		}

		if g != nil {
			section(settingsGroupConvertDownload, true, func() {
				a.conversionRules("dlconv", g.Conversions, globalOff, func(rules []backend.DownloadConversion) {
					toast(saveG(settingsGroupConvertDownload, backend.GlobalDownloadSettingsPatch{Conversions: &rules}))
				})
			})
		}
		if p != nil {
			section(settingsGroupConvertRead, false, func() {
				a.conversionRules("serveconv", p.Conversions, personalOff, func(rules []backend.DownloadConversion) {
					toast(saveP(settingsGroupConvertRead, backend.PersonalDownloadSettingsPatch{Conversions: &rules}))
				})
			})
		}
	})
}

// Keep the source and target formats aligned with validation in prepareDownloadRules.
var (
	convSources = []string{"image/png", "image/jpeg", "image/webp", "image/avif", "image/heif", "image/gif", "default"}
	convTargets = []string{"image/jpeg", "image/png", "image/webp"}
)

// conversionRules saves the entire list, so a list with advanced options such as timeouts or request headers stays read-only to avoid losing them.
func (a *app) conversionRules(key string, list backend.DownloadConversionList, off bool, save func([]backend.DownloadConversion)) {
	c := ui.Current()
	m := locales.In(c.Locale())
	t := ui.Untrack(c.Theme)
	if list.HasAdvancedOptions {
		settingsNote(m.SettingsConversionAdvanced())
		off = true
	}
	if len(list.Rules) == 0 {
		settingsNote(m.SettingsConversionEmpty())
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
		i, r := i, r
		rk := key + "-" + r.MIMEType
		src := settingsConversionFormatLabel(m, r.MIMEType)
		var d *textDraft
		if r.Target != "image/png" { // PNG is lossless and has no quality setting.
			q := ""
			if r.Quality != nil {
				q = strconv.Itoa(int(*r.Quality*100 + 0.5))
			}
			d = a.draftText(rk+"-q", q)
		}
		settingRow(src, "", func() {
			ui.Column().Style(style.Align(style.End), style.Gap(4), style.NoShrink(true)).Children(func() {
				ui.Row().Key(rk).Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					// Undo and Save come first, so the controls stay in place as they appear.
					var commit func()
					if d != nil {
						commit = act(func() {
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
						})
						ui.Show(live(func() bool { return d.text != d.base && !off }), func() {
							settingsTextButton(m.SettingsActionUndo()).OnClick(act(func() {
								d.text = d.base
								d.clearErr()
							}))
							settingsSolidButton("settings-conversion-quality-save-"+rk, m.SettingsActionSave(), false, commit)
						})
					}
					tk := kitTokens()
					ui.Text(m.SettingsConversionTo()).Style(style.FontSize(fontSmall), mutedTextStyle(tk), style.NoShrink(true))
					items := make([]menuChoice, 0, len(convTargets))
					for _, o := range convTargets {
						o := o
						label := settingsConversionFormatLabel(m, o)
						items = append(items, menuChoice{label: label, checkable: true, on: o == r.Target, do: func() {
							if o != r.Target {
								save(with(i, func(x *backend.DownloadConversion) { x.Target = o }))
							}
						}})
					}
					a.settingValueMenu(rk+"-to", m.SettingsConversionTo(), settingsConversionFormatLabel(m, r.Target), off, items)
					if d != nil {
						_, in := kitTextInput(&d.text, kitInputOpts{
							Size: sizeSM, Width: 84, Label: m.SettingsConversionQuality(src),
							Placeholder: m.SettingsConversionQualityDefault(), Unit: "%", Disabled: off,
							InvalidFn: live(func() bool {
								if d.err != nil && (d.text != d.errText || d.text == d.base) {
									d.clearErr()
								}
								return d.err != nil && !off
							}),
						})
						in.OnSubmit(commit)
					}
					toolButton("del", m.SettingsConversionDelete(src), iconTrash, off, func() { save(with(i, nil)) })
				})
				if d != nil {
					ui.Show(live(func() bool {
						if d.err != nil && (d.text != d.errText || d.text == d.base) {
							d.clearErr()
						}
						return d.err != nil && !off
					}), func() {
						ui.DynamicOn(live(func() string {
							if d.err == nil {
								return ""
							}
							return d.err(m)
						}), func(msg string) {
							if msg != "" {
								ui.Text(msg).Style(style.FontSize(fontSmall), style.TextColor(errText(t)), style.MaxWidth(280))
							}
						})
					})
				}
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
	label := func() {
		ui.Text(m.SettingsActionAddSourceFormat()).Style(style.FontSize(fontBody), style.SingleLine(true))
	}
	var add ui.Element
	var hovBool bool
	addHov := ui.NewSignal(false)
	src := popSource{tint: style.Transparent, hovered: &hovBool, glyph: func() {
		ui.Row().Style(style.Padding(0, 14), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(iconPlus).Style(style.Width(14), style.Height(14), style.Opacity(0.75))
			label()
		})
	}}
	settingsForm(func() {
		add = ui.ButtonBase().Key(key+"-add").Label(m.SettingsActionAddSourceFormat()).Style(
			style.Height(32), style.Padding(0, 14), style.Gap(6), style.Radius(16),
			style.Align(style.Center), style.Margin(0, 0, 0, -14),
			style.Hover(style.Background(fillColor(t))),
		).Children(func() {
			animIcon(iconPlus, 14, iconAnimOpts{Hovered: addHov.Get, Opacity: 0.75})
			label()
		})
		add.OnHover(func(in bool) {
			hovBool = in
			addHov.Set(in)
		})
	})
	items := make([]menuChoice, 0, len(left))
	for _, o := range left {
		o := o
		items = append(items, menuChoice{label: settingsConversionFormatLabel(m, o), do: func() {
			// Match the server web UI: new rules use WebP and default quality.
			save(append(cloneDownloadRules(list.Rules), backend.DownloadConversion{MIMEType: o, Target: "image/webp"}))
		}})
	}
	a.choiceMenu(key+"-add", add, style.AnchorTopStart, m.SettingsConversionAddSource(), src, items)
}
