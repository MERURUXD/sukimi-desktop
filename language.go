package main

import (
	"slices"
	"strings"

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

func (a *app) hasLanguagePicker() bool {
	return a.shell.setLocale != nil && a.shell.chosenLocale != nil
}

func (a *app) languageSetting(c *ui.Context) {
	if a.hasLanguagePicker() {
		m := locales.In(c.Locale())
		settingRow(c, m.SettingsLanguage(), "", func() { a.languagePicker(c) })
	}
}

func (a *app) languagePicker(c *ui.Context) {
	m := locales.In(c.Locale())
	tags := [...]string{"", "zh-Hans", "en"}
	current := max(0, slices.Index(tags[:], a.shell.chosenLocale()))
	tabs := capsuleTabs(c.Key("display-language"), &current, m.SettingsLanguageSystem(), "简体中文", "English")
	if tabs.Label(m.SettingsLanguage()).Changed() {
		a.shell.setLocale(tags[current])
	}
}

// 业务错误携带消息函数。Error 保留源语言诊断，用户提示按当前语言格式化。
type catalogError func(locales.Messages) string

func (e catalogError) Error() string                  { return e(locales.In("")) }
func (e catalogError) text(m locales.Messages) string { return e(m) }

type catalogErrorWithCause struct {
	catalogError
	cause error
}

func (e catalogErrorWithCause) Unwrap() error { return e.cause }

func errorDetail(m locales.Messages, err error) string {
	switch e := err.(type) {
	case interface{ text(locales.Messages) string }:
		return e.text(m)
	case interface{ Unwrap() []error }:
		var parts []string
		for _, cause := range e.Unwrap() {
			parts = append(parts, errorDetail(m, cause))
		}
		return strings.Join(parts, "\n")
	default:
		return err.Error()
	}
}
