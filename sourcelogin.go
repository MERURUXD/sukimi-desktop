package main

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// sourceLoginField 是图源登录表单的一格。密码类的草稿发出即清，面板关上也清，不存盘、不进日志。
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

// forgetSecrets 清掉表单里的密码与凭据类设置还没保存的输入。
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

// signedIn：图源存着凭据。登录换回的凭据存成 secret 设置，所以有存着值的 secret 设置就算登录着。
func (p *sourcePreferences) signedIn() bool {
	return slices.ContainsFunc(p.items, func(s sourcePreference) bool { return s.kind == sourcePrefSecret && s.set })
}

func (p *sourcePreferences) loginFilled() bool {
	return !slices.ContainsFunc(p.login, func(f sourceLoginField) bool { return strings.TrimSpace(f.draft) == "" })
}

func (a *app) loginSource() {
	a.sourceLoginWrite(true)
}

func (a *app) logoutSource() {
	a.sourceLoginWrite(false)
}

func (a *app) sourceLoginWrite(login bool) {
	p, ctx := a.sourcePrefs, a.sessionCtx
	logins, ok := a.conn.(backend.SourceLogins)
	if p == nil || !ok || p.writing || !p.state.loaded || login && (len(p.login) == 0 || !p.loginFilled()) {
		return
	}
	m := a.messages()
	values := map[string]string{}
	if login {
		for _, f := range p.login {
			values[f.key] = f.draft
		}
		p.actionText = m.BrowseSourceSigningIn()
	} else {
		p.actionText = m.BrowseSourceSigningOut()
	}
	p.forgetSecrets()
	p.writing, p.actionFailed = true, false
	id := p.sourceID
	a.later(func() func() {
		var r []backend.Setting
		var err error
		if login {
			r, err = logins.LoginSource(ctx, id, values)
		} else {
			r, err = logins.LogoutSource(ctx, id)
		}
		clear(values)
		var items []sourcePreference
		if err == nil {
			items, err = decodeSourcePreferences(r)
		}
		return func() {
			if a.sourcePrefs != p {
				return
			}
			p.writing = false
			switch {
			case err != nil && login:
				p.actionText, p.actionFailed = m.BrowseSourceSignInFailed(browseErrorText(m, err)), true
			case err != nil:
				p.actionText, p.actionFailed = m.BrowseSourceSignOutFailed(browseErrorText(m, err)), true
			case login:
				p.items, p.actionText = items, m.BrowseSourceSignedIn()
			default:
				p.items, p.actionText = items, m.BrowseSourceSignedOut()
			}
		}
	})
}

func (a *app) sourceLoginForm(c *ui.Context, p *sourcePreferences) {
	if _, ok := a.conn.(backend.SourceLogins); !ok || len(p.login) == 0 || !p.state.loaded {
		return
	}
	t, m := c.Theme(), locales.In(c.Locale())
	in := p.signedIn()
	ui.Column(c.Key("source-login")).Padding(10, 0).Gap(10).Children(func() {
		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, m.BrowseSourceAccount()).FontSize(fontBody).FontWeight(500)
				state := m.BrowseSourceNotSignedIn()
				if in {
					state = m.BrowseSourceSignedIn()
				}
				ui.Text(c, state).FontSize(fontSmall).TextColor(t.TextMuted).Wrap()
			})
			if in {
				softButton(c.Key("source-sign-out"), m.BrowseSourceSignOut()).Disabled(p.writing).OnClick(a.logoutSource)
			}
		})
		for i := range p.login {
			f := &p.login[i]
			field := ui.TextInput(c.Key("login-"+f.key), &f.draft).Label(f.title).Height(36).Radius(18).MinWidth(0).
				Disabled(p.writing).OnSubmit(a.loginSource)
			if f.summary != "" {
				field.Placeholder(f.summary)
			}
			if f.secret {
				field.Password()
			}
		}
		label := m.BrowseSourceSignIn()
		if in {
			label = m.BrowseSourceSignInAgain()
		}
		ui.Row(c).Children(func() {
			ui.Box(c).Grow(1)
			settingsSolidButton(c, "source-sign-in", label, p.writing || !p.loginFilled(), a.loginSource)
		})
	})
}
