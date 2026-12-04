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
		settingRow(c, m.SettingsLanguage(), "", func() { a.languagePicker(c, ui.AnchorTopEnd) })
	}
}

// at 同 pickButtonAt：设置页靠右往左展开，连接、登录和离线书架靠左往右展开。
func (a *app) languagePicker(c *ui.Context, at ui.Anchor) {
	m := locales.In(c.Locale())
	chosen := a.shell.chosenLocale()
	opts := [...][2]string{{"", m.SettingsLanguageSystem()}, {"zh-Hans", "简体中文"}, {"en", "English"}}
	cur := max(0, slices.IndexFunc(opts[:], func(o [2]string) bool { return o[0] == chosen }))
	chosen = opts[cur][0]
	items := make([]menuChoice, len(opts))
	for i, o := range opts {
		items[i] = menuChoice{label: o[1], on: o[0] == chosen, do: func() { a.shell.setLocale(o[0]) }}
	}
	a.pickButtonAt(c, "display-language", m.SettingsLanguage(), opts[cur][1], false, at, items)
}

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
	case nil:
		return ""
	case interface{ text(locales.Messages) string }:
		return e.text(m)
	case interface{ Unwrap() []error }:
		var parts []string
		for _, cause := range e.Unwrap() {
			parts = append(parts, errorDetail(m, cause))
		}
		return strings.Join(parts, "\n")
	default:
		return domainErrorDetail(m, err)
	}
}

// detailOf 把错误留到显示时再按当时的界面语言转成文字。
func detailOf(err error) catalogError {
	return func(m locales.Messages) string { return errorDetail(m, err) }
}
