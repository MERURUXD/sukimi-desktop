package app

import (
	"slices"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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
			// 网站或插件可能在错误里回显密码，较早的 Shiki 也不替它抹掉。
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

// 网站返回的错误可能包含凭据，脱敏必须在清空密码前完成。
// 按目录语言各留一份脱敏文本，切换语言时不再需要原始错误或凭据。
func sourceLoginFailure(err error, secrets []string) actionMessage {
	details := make(map[string]string)
	for _, lang := range locales.Catalog.Languages() {
		details[lang] = maskSecrets(browseErrorText(locales.In(lang), err), secrets)
	}
	return func(m locales.Messages) string { return m.BrowseSourceSignInFailed(details[m.CatalogLanguage()]) }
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
			for i := range p.login {
				f := &p.login[i]
				_, in := kitTextInput(&f.draft, kitInputOpts{
					Size: sizeSM, Label: f.title, Placeholder: f.summary, Password: f.secret,
					DisabledFn: live(func() bool { return p.writing }),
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

// reloadOpenSource 重新载入开着的这个图源的列表：登录、改设置后图源给的内容可能变了。
func (a *app) reloadOpenSource(id string) {
	if b := a.browse; b != nil && b.open != nil && b.open.src.id == id {
		a.loadSourcePage(b.open, true)
	}
}
