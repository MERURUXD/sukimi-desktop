package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo/ui"
)

func normalizeServer(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s != "" && !strings.Contains(s, "://") {
		s = "https://" + s
	}
	return s
}

func (a *app) connect() {
	addr := normalizeServer(a.server)
	if addr == "" {
		a.message = "请填写服务端地址"
		return
	}
	a.resetSession()
	a.server, a.busy, a.message = addr, true, ""
	ctx, store := a.sessionCtx, a.store
	// 本机只存一台服务端的令牌；换了地址就删掉旧的，免得把 A 的令牌发给 B
	switched := a.cfg.Server != addr
	a.later(func() func() {
		info, err := api.Probe(ctx, addr)
		if old, _ := api.ServerTooOld(info.Version); old {
			// 太旧的服务端缺字段，进去也是一串报错，先说清楚要升级
			return func() {
				a.busy, a.message = false, "服务端版本 "+info.Version+" 太旧，Sukimi 需要 "+api.MinServerVersion+" 或更新的版本，请先升级服务端"
			}
		}
		if err != nil {
			return func() { a.busy, a.message = false, connectError(err) }
		}
		if switched {
			store.Clear()
		}
		var s *api.Session
		s = api.NewSession(addr, info.Auth, store, func() { a.post(func() { a.expired(s) }) })
		err = s.Restore(ctx)
		return func() {
			a.busy, a.info, a.session = false, info, s
			if a.cfg.Server != addr {
				a.cfg.Server = addr
				a.saveConfig()
			}
			switch {
			case err == nil:
				a.enterMain()
			case errors.Is(err, api.ErrNoToken):
				a.screen = screenLogin
			default:
				a.message = connectError(err)
			}
		}
	})
}

func connectError(err error) string {
	if errors.Is(err, api.ErrUnsupportedAuth) {
		return err.Error()
	}
	return "连不上服务端：" + err.Error()
}

func (a *app) login() {
	// 密码只在这次请求里用，马上从界面状态里清掉
	user, pw := strings.TrimSpace(a.username), a.password
	a.password = ""
	if user == "" || pw == "" {
		a.message = "请填写用户名和密码"
		return
	}
	a.busy, a.message = true, ""
	s, ctx := a.session, a.sessionCtx
	a.later(func() func() {
		err := s.Login(ctx, user, pw)
		return func() {
			a.busy = false
			switch {
			case err == nil:
				a.enterMain()
			case errors.Is(err, api.ErrBadLogin), errors.Is(err, api.ErrUnsupportedAuth):
				a.message = err.Error()
			default:
				a.message = "登录失败：" + err.Error()
			}
		}
	})
}

// expired 在续期令牌失效时调用，回到登录页。窗口缩在托盘里时看不到，再发一条系统通知。
func (a *app) expired(s *api.Session) {
	if s != a.session || a.screen == screenLogin {
		return
	}
	a.resetSession()
	a.screen, a.message = screenLogin, "登录已过期，请重新登录"
	if a.shell.visible != nil && !a.shell.visible() && a.shell.notify != nil {
		a.shell.notify(noticeExpired, "Sukimi 需要重新登录", "登录已过期，点这里打开 Sukimi 重新登录")
	}
}

// noticeExpired 是「登录已过期」通知的 id，点了它打开窗口。
const noticeExpired = "login-expired"

func (a *app) signOut() {
	a.resetSession()
	a.session.SignOut()
	a.screen, a.message = screenLogin, ""
}

func (a *app) changeServer() {
	a.resetSession()
	a.session = nil
	a.screen, a.message = screenConnect, ""
}

func (a *app) formFrame(c *ui.Context, body func()) {
	t := c.Theme()
	ui.Box(c).Fill().Background(t.Background).Children(func() {
		ui.Column(c).Fill().Center().Children(func() {
			ui.Column(c).Width(300).Gap(12).Children(func() {
				ui.Text(c, "Sukimi").FontSize(24).Bold()
				body()
				if a.message != "" {
					ui.Text(c, a.message).TextColor(t.Danger).Wrap()
				}
			})
		})
		a.windowChrome(c)
	})
}

// 正在连接或登录时回车不重复提交
func (a *app) submitConnect() {
	if !a.busy {
		a.connect()
	}
}

func (a *app) submitLogin() {
	if !a.busy {
		a.login()
	}
}

func (a *app) connectView(c *ui.Context) {
	a.formFrame(c, func() {
		ui.Text(c, "连接到你的 Suwayomi 服务端").TextColor(c.Theme().TextMuted)
		ui.TextInput(c.Key("server"), &a.server).Label("服务端地址").Placeholder("https://suwayomi.example.com").AutoFocus().OnSubmit(a.submitConnect)
		if a.busy {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "正在连接…")
			})
			return
		}
		ui.PrimaryButton(c, "连接").OnClick(a.connect)
	})
}

func (a *app) loginView(c *ui.Context) {
	a.formFrame(c, func() {
		ui.Text(c, fmt.Sprintf("%s %s", a.info.Name, a.info.Version)).TextColor(c.Theme().TextMuted)
		ui.TextInput(c.Key("username"), &a.username).Label("用户名").Placeholder("用户名").AutoFocus()
		ui.TextInput(c.Key("password"), &a.password).Label("密码").Placeholder("密码").Password().OnSubmit(a.submitLogin)
		if a.busy {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "正在登录…")
			})
			return
		}
		ui.PrimaryButton(c, "登录").OnClick(a.login)
		ui.Button(c, "换一个服务端").OnClick(a.changeServer)
	})
}
