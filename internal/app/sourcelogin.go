package app

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sourceLoginField is a source sign-in input. Clear password drafts on submit or dismissal; never persist or log them.
type sourceLoginField struct {
	key, title, summary string
	secret              bool
	draft               string
}

func decodeSourceLogin(fields []backend.Setting) []sourceLoginField {
	out := make([]sourceLoginField, 0, len(fields))
	for _, f := range fields {
		field := sourceLoginField{key: f.Key, title: f.Name, summary: f.Summary, secret: f.Type == backend.SettingSecret}
		if !field.secret {
			field.draft = f.Value
		}
		out = append(out, field)
	}
	return out
}

// forgetSecrets clears unsaved password and credential inputs.
func (p *sourcePreferences) forgetSecrets() {
	for i := range p.login {
		if p.login[i].secret {
			p.login[i].draft = ""
		}
	}
	for i := range p.items {
		if p.items[i].kind == sourcePrefSecret {
			p.items[i].draft = ""
		}
	}
}

func (p *sourcePreferences) loginFilled() bool {
	return !slices.ContainsFunc(p.login, func(f sourceLoginField) bool { return strings.TrimSpace(f.draft) == "" })
}

func (a *app) loginSource() {
	p, ctx := a.sourcePrefs, a.sessionCtx
	logins, ok := a.conn.(backend.SourceLogins)
	if p == nil || !ok || p.writing || !p.state.loaded || len(p.login) == 0 || !p.loginFilled() {
		return
	}
	values := map[string]string{}
	var secrets []string
	for _, f := range p.login {
		values[f.key] = f.draft
		if f.secret {
			secrets = append(secrets, f.draft)
		}
	}
	p.forgetSecrets()
	p.writing, p.actionStatus, p.actionFailed = true, locales.Messages.BrowseSourceSigningIn, false
	id := p.sourceID
	a.later(func() func() {
		r, err := logins.LoginSource(ctx, id, values)
		clear(values)
		var items []sourcePreference
		if err == nil {
			items, err = decodeSourcePreferences(r)
		}
		var failed actionMessage
		if err != nil {
			// A site or plugin can echo credentials that older Shiki versions do not redact.
			failed = sourceLoginFailure(err, secrets)
		}
		clear(secrets)
		return func() {
			if a.sourcePrefs != p {
				return
			}
			p.writing = false
			if failed != nil {
				p.actionStatus, p.actionFailed = failed, true
				return
			}
			p.items, p.actionStatus = items, locales.Messages.BrowseSourceSignedIn
			a.reloadOpenSource(id)
		}
	})
}

// sourceLoginFailure redacts credentials before the caller clears them.
// Keep one safe detail per catalog language so a locale change never needs
// the original error or credentials.
func sourceLoginFailure(err error, secrets []string) actionMessage {
	details := make(map[string]string)
	for _, lang := range locales.Catalog.Languages() {
		details[lang] = maskSecrets(browseErrorText(locales.In(lang), err), secrets)
	}
	return func(m locales.Messages) string { return m.BrowseSourceSignInFailed(details[m.CatalogLanguage()]) }
}

// maskSecrets replaces each credential with ***. Replace longer matches first
// so an overlapping shorter credential cannot leave part of a secret intact.
func maskSecrets(text string, secrets []string) string {
	sorted := slices.SortedFunc(slices.Values(secrets), func(a, b string) int { return len(b) - len(a) })
	for _, v := range sorted {
		if v != "" {
			text = strings.ReplaceAll(text, v, "***")
		}
	}
	return text
}

// The server does not identify which secret setting receives the login token.
// Do not infer login state or clear all secrets on logout: unrelated settings
// can contain API keys. Sign out by clearing the specific setting below.
func (a *app) sourceLoginForm(p *sourcePreferences) {
	_, ok := a.conn.(backend.SourceLogins)
	ui.Show(live(func() bool { return ok && len(p.login) > 0 && p.state.loaded }), func() {
		c := ui.Current()
		m := locales.In(c.Locale())
		ui.Column().Key("source-login").Style(style.Padding(10, 0), style.Gap(10)).Children(func() {
			ui.Column().Style(style.Gap(2)).Children(func() {
				ui.Text(m.BrowseSourceAccount()).Style(style.FontSize(fontBody), style.FontWeight(500))
				ui.Text(m.BrowseSourceAccountHint()).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Wrap(true))
			})
			assignedUser := false
			for i := range p.login {
				f := &p.login[i]
				var autofill ui.AutofillKind
				if f.secret {
					autofill = ui.AutofillPassword
				} else if !assignedUser {
					autofill = ui.AutofillUsername
					assignedUser = true
				}
				_, in := kitFormField(f.title, &f.draft, kitFieldOpts{
					Input: kitInputOpts{
						Size: sizeSM, Placeholder: f.summary, Password: f.secret, Autofill: autofill,
						DisabledFn: live(func() bool { return p.writing }),
					},
				})
				in.Key("login-" + f.key)
				in.OnSubmit(act(a.loginSource))
			}
			ui.Row().Children(func() {
				ui.Box().Style(style.Grow(1))
				settingsSolidButtonLive("source-sign-in", func() string { return m.BrowseSourceSignIn() },
					live(func() bool { return p.writing || !p.loginFilled() }), a.loginSource)
			})
		})
	})
}

// reloadOpenSource reloads the currently open source listing after sign-in or preference changes that can affect its content.
func (a *app) reloadOpenSource(id string) {
	if b := a.browse; b != nil && b.open != nil && b.open.src.id == id {
		a.loadSourcePage(b.open, true)
	}
}
