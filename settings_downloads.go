package main

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// 读写由 download_settings.go 串行处理，一次仅写一组并以服务端读回为准。
func (a *app) downloadSettingsView(c *ui.Context) {
	m := locales.In(c.Locale())
	a.offlineSettings(c)

	s := a.downloadSettings
	if s == nil || a.settingsFresh && !s.loading && !s.saving {
		s = a.loadDownloadSettings()
	}
	if s == nil {
		return
	}
	if s.loading && s.global == nil && s.personal == nil {
		sectionHead(c, m.SettingsServerDownloads(), "", nil).Margin(30, 0, 6, 0)
		ui.Spinner(c).Margin(12, 0)
		return
	}
	if s.accountErr != nil {
		sectionHead(c, m.SettingsServerDownloads(), "", nil).Margin(30, 0, 6, 0)
		problemLine(c, settingsErrorMessage(m, s.accountErr), func() { a.loadDownloadSettings() })
		return
	}
	busy := s.loading || s.saving
	head := func(group settingsGroup, shared bool) {
		sectionHead(c, settingsGroupTitle(m, group), "", spinRight(c, s.saving && a.dlSaving == string(group))).Margin(30, 0, 6, 0)
		if shared {
			sharedNote(c, s.access.Legacy, s.access.CanManageGlobal)
		} else {
			personalNote(c, s.access.Legacy)
		}
		if s.saveErr != nil && !s.saving && a.dlSaving == string(group) {
			saveProblem(c, m.SettingsSaveFailed(settingsErrorMessage(m, s.saveErr)), func() {
				if err := a.retryDownloadSettingsSave(); err != nil {
					c.Toast(settingsErrorMessage(m, err))
				}
			})
		}
	}
	saveG := func(group settingsGroup, p api.GlobalDownloadSettingsPatch) error {
		a.dlSaving = string(group)
		return a.saveGlobalDownloadSettings(p)
	}
	saveP := func(group settingsGroup, p api.PersonalDownloadSettingsPatch) error {
		a.dlSaving = string(group)
		return a.savePersonalDownloadSettings(p)
	}
	toast := func(err error) {
		if err != nil {
			c.Toast(settingsErrorMessage(m, err))
		}
	}

	// 普通账号读不到共用的下载设置（服务端不给），只留说明
	ui.Row(c).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() { head(settingsGroupServerDownloads, true) })
		settingsSoftButton(c, "settings-view-download-queue", m.SettingsViewDownloadQueue()).Margin(30, 0, 0, 0).OnClick(func() { a.section = sectionDownload })
	})
	g := s.global
	if g == nil && s.globalErr != nil {
		problemLine(c, settingsErrorMessage(m, s.globalErr), func() { a.loadDownloadSettings() })
	}
	if g != nil {
		off := busy || !s.access.CanManageGlobal
		a.settingText(c, "dl-path", m.SettingsDownloadPath(), m.SettingsDownloadPathHint(), g.Path,
			textOpts{wide: true, placeholder: m.SettingsDefault(), off: off}, func(v string) error {
				return saveG(settingsGroupServerDownloads, api.GlobalDownloadSettingsPatch{Path: &v})
			})
		if settingSwitchKey(c, "settings-download-cbz", m.SettingsSaveCBZ(), m.SettingsSaveCBZHint(), g.CBZ, off) {
			v := !g.CBZ
			toast(saveG(settingsGroupServerDownloads, api.GlobalDownloadSettingsPatch{CBZ: &v}))
		}
	}

	p := s.personal
	if p == nil {
		if s.personalErr != nil {
			sectionHead(c, m.SettingsAutoDownloadChapters(), "", nil).Margin(30, 0, 6, 0)
			problemLine(c, settingsErrorMessage(m, s.personalErr), func() { a.loadDownloadSettings() })
		}
	} else {
		head(settingsGroupAutoDownload, false)
		if settingSwitchKey(c, "settings-auto-download", m.SettingsAutoDownloadChapters(), m.SettingsAutoDownloadHint(), p.Auto, busy) {
			v := !p.Auto
			toast(saveP(settingsGroupAutoDownload, api.PersonalDownloadSettingsPatch{Auto: &v}))
		}
		a.settingText(c, "dl-limit", m.SettingsAutoDownloadLimit(), m.SettingsAutoDownloadLimitHint(), strconv.Itoa(p.Limit),
			textOpts{number: true, unit: m.SettingsChapterUnit(), off: busy || !p.Auto}, func(v string) error {
				n, err := parseCount(m, v, m.SettingsAutoDownloadLimit())
				if err != nil {
					return err
				}
				return saveP(settingsGroupAutoDownload, api.PersonalDownloadSettingsPatch{Limit: &n})
			})
		if settingSwitchKey(c, "settings-download-skip-unread", m.SettingsSkipUnread(), "", p.SkipUnread, busy || !p.Auto) {
			v := !p.SkipUnread
			toast(saveP(settingsGroupAutoDownload, api.PersonalDownloadSettingsPatch{SkipUnread: &v}))
		}
		if settingSwitchKey(c, "settings-download-ignore-reuploads", m.SettingsIgnoreReuploads(), "", p.IgnoreReuploads, busy || !p.Auto) {
			v := !p.IgnoreReuploads
			toast(saveP(settingsGroupAutoDownload, api.PersonalDownloadSettingsPatch{IgnoreReuploads: &v}))
		}
	}

	if g != nil {
		head(settingsGroupConvertDownload, true)
		a.conversionRules(c, "dlconv", m.SettingsConversionWriteHint(), g.Conversions, busy || !s.access.CanManageGlobal, func(rules []api.DownloadConversion) {
			toast(saveG(settingsGroupConvertDownload, api.GlobalDownloadSettingsPatch{Conversions: &rules}))
		})
	}
	if p != nil {
		head(settingsGroupConvertRead, false)
		a.conversionRules(c, "serveconv", m.SettingsConversionReadHint(), p.Conversions, busy, func(rules []api.DownloadConversion) {
			toast(saveP(settingsGroupConvertRead, api.PersonalDownloadSettingsPatch{Conversions: &rules}))
		})
	}
}

// 源格式和目标格式，取值照 download_settings.go 的 prepareDownloadRules。
var (
	convSources = []string{"image/png", "image/jpeg", "image/webp", "image/avif", "image/heif", "image/gif", "default"}
	convTargets = []string{"image/jpeg", "image/png", "image/webp"}
)

// conversionRules：任一改动都会整份提交；服务端规则带超时、请求头等高级选项时只看不改，免得抹掉。
func (a *app) conversionRules(c *ui.Context, key, hint string, list api.DownloadConversionList, off bool, save func([]api.DownloadConversion)) {
	m := locales.In(c.Locale())
	t := c.Theme()
	if list.HasAdvancedOptions {
		settingHint(c, m.SettingsConversionAdvanced())
		off = true
	}
	if len(list.Rules) == 0 {
		settingHint(c, m.SettingsConversionEmpty())
	}
	with := func(i int, edit func(*api.DownloadConversion)) []api.DownloadConversion {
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
		settingRow(c, src, hint, func() {
			ui.Row(c.Key(rk)).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, m.SettingsConversionTo()).FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
				items := make([]menuChoice, 0, len(convTargets))
				for _, o := range convTargets {
					label := settingsConversionFormatLabel(m, o)
					items = append(items, menuChoice{label: label, on: o == r.Target, do: func() {
						if o != r.Target {
							save(with(i, func(x *api.DownloadConversion) { x.Target = o }))
						}
					}})
				}
				a.pickButton(c, rk+"-to", m.SettingsConversionTo(), settingsConversionFormatLabel(m, r.Target), off, items)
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
								c.Toast(m.SettingsConversionQualityError())
								return
							}
							f := float64(n) / 100
							qv = &f
						}
						save(with(i, func(x *api.DownloadConversion) { x.Quality = qv }))
					}
					in := ui.TextInput(c.Key("q"), &d.text).Label(m.SettingsConversionQuality(src)).Placeholder(m.SettingsConversionQualityDefault()).Width(64).Height(32).Radius(16).
						FontSize(fontBody).Disabled(off).OnSubmit(commit)
					if off {
						in.Opacity(0.45)
					}
					ui.Text(c, "%").FontSize(fontSmall).TextColor(t.TextMuted).Shrink(0)
					if d.text != d.base && !off {
						settingsSolidButton(c, "settings-conversion-quality-save-"+rk, m.SettingsActionSave(), false, commit)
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
	add := ui.ButtonBase(c.Key(key+"-add")).Label(m.SettingsActionAddSourceFormat()).Height(32).Padding(0, 14).Gap(6).Radius(16).
		AlignItems(ui.Center).AlignSelf(ui.Start).Margin(6, 0, 0, 0).Children(face)
	src := popSource{fill: ui.Transparent, glyph: func() { ui.Row(c).Padding(0, 14).Gap(6).AlignItems(ui.Center).Children(face) }}
	if add.Hovered() {
		add.Background(fillColor(t))
		src.fill = fillColor(t)
	}
	items := make([]menuChoice, 0, len(left))
	for _, o := range left {
		items = append(items, menuChoice{label: settingsConversionFormatLabel(m, o), do: func() {
			// 新加的默认转 WebP、质量用默认，和网页版一致
			save(append(cloneDownloadRules(list.Rules), api.DownloadConversion{MIMEType: o, Target: "image/webp"}))
		}})
	}
	a.choiceMenu(c, key+"-add", add, ui.AnchorTopStart, m.SettingsConversionAddSource(), src, items)
}
