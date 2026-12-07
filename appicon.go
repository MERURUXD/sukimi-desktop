package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func appIconOptions(m locales.Messages) []option {
	return []option{
		{value: appIconSakura, label: m.SettingsAppIconSakura()},
		{value: appIconInk, label: m.SettingsAppIconInk()},
		{value: appIconPaper, label: m.SettingsAppIconPaper()},
	}
}

func (a *app) setAppIcon(id string) {
	id = appIcons[pick(appIcons, id)].value
	if id == a.cfg.appIcon() {
		return
	}
	if a.shell.setAppIcon != nil {
		if err := a.shell.setAppIcon(id); err != nil {
			m := a.messages()
			a.fail(m.SettingsAppIconFailed(errorDetail(m, err)))
			return
		}
	}
	a.cfg.AppIcon = id
	a.saveConfig()
}

func (a *app) appIconSetting(c *ui.Context) {
	m := locales.In(c.Locale())
	cur := a.cfg.appIcon()
	settingRow(c, m.SettingsAppIcon(), forOS(m.SettingsAppIconHintMac(), m.SettingsAppIconHint()), func() {
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			for _, opt := range appIconOptions(m) {
				on := opt.value == cur
				b := ui.ButtonBase(c.Key("settings-app-icon-"+opt.value)).Label(opt.label).Tooltip(opt.label).
					Checked(on).Padding(8, 12).Radius(16)
				switch {
				case on:
					b.Background(kitTokens(c).SurfaceSelected).Border(2, kitTokens(c).BorderStrong)
				case b.Hovered():
					b.Background(rowHover).Border(2, ui.Transparent)
				default:
					b.Border(2, ui.Transparent)
				}
				bmp := appIconPreview(opt.value)
				b.Children(func() {
					ui.Column(c).Gap(4).AlignItems(ui.Center).Children(func() {
						if bmp != nil {
							ui.Image(c, bmp).Size(44, 44).Fit(ui.Contain)
						} else {
							ui.Box(c).Size(44, 44)
						}
						ui.Text(c, opt.label).FontSize(fontSmall).SingleLine()
					})
				}).OnClick(func() { a.setAppIcon(opt.value) })
			}
		})
	})
}
