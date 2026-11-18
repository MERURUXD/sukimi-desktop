package main

import (
	"slices"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func (a *app) messages() locales.Messages {
	if a.shell.locale == nil {
		return locales.In("")
	}
	return locales.In(a.shell.locale())
}

func windowTitle(m locales.Messages, demo bool) string {
	if demo {
		return m.AppDemoTitle()
	}
	return "Sukimi"
}

func (a *app) languageSetting(c *ui.Context) {
	if a.shell.setLocale == nil || a.shell.chosenLocale == nil {
		return
	}
	m := locales.In(c.Locale())
	tags := [...]string{"", "zh-Hans", "en"}
	current := max(0, slices.Index(tags[:], a.shell.chosenLocale()))
	settingRow(c, m.SettingsLanguage(), "", func() {
		tabs := capsuleTabs(c.Key("display-language"), &current, m.SettingsLanguageSystem(), "简体中文", "English")
		if tabs.Label(m.SettingsLanguage()).Changed() {
			a.shell.setLocale(tags[current])
		}
	})
}
