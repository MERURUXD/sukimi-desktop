package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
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

func (a *app) appIconSetting() {
	unported("appicon.go:app.appIconSetting")
}
