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

func (p *sourcePreferences) loginFilled() bool {
	return !slices.ContainsFunc(p.login, func(f sourceLoginField) bool { return strings.TrimSpace(f.draft) == "" })
}

func (a *app) loginSource() {
	p, ctx := a.sourcePrefs, a.sessionCtx
	logins, ok := a.conn.(backend.SourceLogins)
	if p == nil || !ok || p.writing || !p.state.loaded || len(p.login) == 0 || !p.loginFilled() {
		return
	}
	m := a.messages()
	values := map[string]string{}
	var secrets []string
	for _, f := range p.login {
		values[f.key] = f.draft
		if f.secret {
			secrets = append(secrets, f.draft)
		}
	}
	p.forgetSecrets()
	p.writing, p.actionText, p.actionFailed = true, m.BrowseSourceSigningIn(), false
	id := p.sourceID
	a.later(func() func() {
		r, err := logins.LoginSource(ctx, id, values)
		clear(values)
		var items []sourcePreference
		if err == nil {
			items, err = decodeSourcePreferences(r)
		}
		var failed string
		if err != nil {
			// 网站或插件可能在错误里回显密码，较早的 Shiki 也不替它抹掉。
			failed = maskSecrets(browseErrorText(m, err), secrets)
		}
		clear(secrets)
		return func() {
			if a.sourcePrefs != p {
				return
			}
			p.writing = false
			if err != nil {
				p.actionText, p.actionFailed = m.BrowseSourceSignInFailed(failed), true
				return
			}
			p.items, p.actionText = items, m.BrowseSourceSignedIn()
			a.reloadOpenSource(id)
		}
	})
}

// maskSecrets 把 text 里出现的每个凭据换成 ***，长的先换，免得一个凭据只被抹掉一半。
func maskSecrets(text string, secrets []string) string {
	sorted := slices.SortedFunc(slices.Values(secrets), func(a, b string) int { return len(b) - len(a) })
	for _, v := range sorted {
		if v != "" {
			text = strings.ReplaceAll(text, v, "***")
		}
	}
	return text
}

// 登录换回的凭据存在哪一项 secret 设置里，服务端没有说，所以这里不判断登没登录、也不一键退出
// （一并清掉别的凭据会丢用户填的 API key 之类）；凭据就在下面的设置里，清掉那一项即退出登录。
func (a *app) sourceLoginForm(c *ui.Context, p *sourcePreferences) {
	if _, ok := a.conn.(backend.SourceLogins); !ok || len(p.login) == 0 || !p.state.loaded {
		return
	}
	m := locales.In(c.Locale())
	ui.Column(c.Key("source-login")).Padding(10, 0).Gap(10).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, m.BrowseSourceAccount()).FontSize(fontBody).FontWeight(500)
			ui.Text(c, m.BrowseSourceAccountHint()).FontSize(fontSmall).LineHeight(1.5).TextColor(c.Theme().TextMuted).Wrap()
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
		ui.Row(c).Children(func() {
			ui.Box(c).Grow(1)
			settingsSolidButton(c, "source-sign-in", m.BrowseSourceSignIn(), p.writing || !p.loginFilled(), a.loginSource)
		})
	})
}

// reloadOpenSource 重新载入开着的这个图源的列表：登录、改设置后图源给的内容可能变了。
func (a *app) reloadOpenSource(id string) {
	if b := a.browse; b != nil && b.open != nil && b.open.src.id == id {
		a.loadSourcePage(b.open, true)
	}
}
