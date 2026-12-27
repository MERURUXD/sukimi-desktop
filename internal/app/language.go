package app

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// messages uses the effective display locale, not the picker selection.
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

func (a *app) languageSetting() {
	c := ui.Current()
	m := locales.In(c.Locale())
	label, shown, items := a.languageChoices(m)
	settingRow(label, "", func() { a.settingValueMenu("display-language", label, shown, false, items) })
}

// languagePicker uses the supplied menu anchor, for example the left edge of the offline shelf.
func (a *app) languagePicker(at s.Anchor) {
	c := ui.Current()
	m := locales.In(c.Locale())
	label, shown, items := a.languageChoices(m)
	a.pickButtonAt("display-language", label, shown, false, at, items)
}

// languageChoices checks the user preference. An empty choice means follow
// the system, even when the effective locale is a supported language.
func (a *app) languageChoices(m locales.Messages) (label, shown string, items []menuChoice) {
	chosen := a.shell.chosenLocale()
	opts := [...][2]string{{"", m.SettingsLanguageSystem()}, {"zh-Hans", "简体中文"}, {"en", "English"}}
	cur := max(0, slices.IndexFunc(opts[:], func(o [2]string) bool { return o[0] == chosen }))
	chosen = opts[cur][0]
	items = make([]menuChoice, len(opts))
	for i, o := range opts {
		items[i] = menuChoice{label: o[1], checkable: true, on: o[0] == chosen, do: func() { a.shell.setLocale(o[0]) }}
	}
	return m.SettingsLanguage(), opts[cur][1], items
}

// actionMessage keeps the result as a formatter so it follows locale changes
// for as long as it is visible.
type actionMessage func(locales.Messages) string

func (msg actionMessage) text(m locales.Messages) string {
	if msg == nil {
		return ""
	}
	return msg(m)
}

// catalogError formats an error when it is displayed. Error supplies an English
// diagnostic for logs; use errorDetail with the current locale for UI text.
type catalogError func(locales.Messages) string

func (e catalogError) Error() string                  { return e(locales.In("en")) }
func (e catalogError) text(m locales.Messages) string { return e(m) }

type catalogErrorWithCause struct {
	catalogError
	cause error
}

func (e catalogErrorWithCause) Unwrap() error { return e.cause }

type localizedError interface {
	text(locales.Messages) string
}

func errorDetail(m locales.Messages, err error) string {
	switch e := err.(type) {
	case nil:
		return ""
	case localizedError:
		return e.text(m)
	case *bookmarkmedia.ManifestError:
		if e == nil {
			return ""
		}
		return bookmarkMediaManifestErrorDetail(m, e)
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

// detailOf defers formatting an error until it is displayed.
func detailOf(err error) catalogError {
	return func(m locales.Messages) string { return errorDetail(m, err) }
}
