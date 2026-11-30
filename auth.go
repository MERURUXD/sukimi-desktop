package main

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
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
		a.authProblem = locales.Messages.AuthAddressRequired
		return
	}
	// 在离线书架上重连：书架原样留着，连上了（进主界面或登录页）才换掉；连不上还是它
	var shelf *offlineState
	if a.screen == screenOffline {
		shelf = a.off
	}
	a.resetSession()
	a.off = shelf
	a.server, a.busy = addr, true
	ctx, store := a.sessionCtx, a.store
	// 本机只存一台服务端的令牌；换了地址就删掉旧的，免得把 A 的令牌发给 B
	switched := a.cfg.Server != addr
	// 连不上时能不能看本机存的：只认上次连上的那台，退出登录后不给
	root, away := a.offlineRoot, !switched && !a.cfg.OfflineLocked
	a.later(func() func() {
		info, err := api.Probe(ctx, addr)
		var local *offline.Store
		if root != "" {
			if st, openErr := offline.Open(root, addr); openErr != nil {
				log.Printf("离线副本打不开：%v", openErr)
			} else {
				local = st
			}
		}
		if old, _ := api.ServerTooOld(info.Version); old {
			return func() {
				a.busy = false
				a.authProblem = func(m locales.Messages) string { return m.AuthServerTooOld(info.Version, api.MinServerVersion) }
			}
		}
		if err != nil {
			return func() {
				a.busy, a.authProblem = false, connectProblem(err)
				switch {
				case errors.Is(err, backend.ErrUnsupportedAuth):
				case shelf != nil:
					shelf.note, a.authProblem = a.authProblem, nil
				case away && local != nil && local.Count() > 0:
					a.showOffline(local, a.authProblem)
				}
			}
		}
		if switched {
			store.Clear()
			a.dropSnaps()
		}
		var s *api.Session
		s = api.NewSession(addr, info.Auth, store, func() { a.post(func() { a.expired(s) }) })
		err = s.Restore(ctx)
		return func() {
			a.busy, a.info, a.conn, a.off = false, info, s, nil
			if local != nil {
				a.off = &offlineState{store: local}
			}
			if a.cfg.Server != addr {
				// 提醒的基线是上一台服务端的钟，换了就重新记；离开时间对的是上一台的特别关心
				a.cfg.Server, a.cfg.NoticeSince, a.cfg.LeftAt = addr, 0, 0
				a.saveConfig()
			}
			switch {
			case err == nil:
				a.enterMain(true)
			case errors.Is(err, backend.ErrNoToken):
				a.screen = screenLogin
			default:
				a.authProblem = connectProblem(err)
				if shelf != nil {
					// 探测通了但会话没恢复：还留在书架上，书架按「没有会话」认离线
					a.conn, a.off = nil, shelf
				}
			}
		}
	})
}

func connectProblem(err error) catalogError {
	if errors.Is(err, backend.ErrUnsupportedAuth) {
		return locales.Messages.AuthUnsupportedMethod
	}
	return func(m locales.Messages) string { return m.AuthConnectFailed(errorDetail(m, err)) }
}

func (a *app) authMessage(m locales.Messages) string {
	if a.authProblem != nil {
		return a.authProblem(m)
	}
	return ""
}

func (a *app) login() {
	// 密码只在这次请求里用，马上从界面状态里清掉
	user, pw := strings.TrimSpace(a.username), a.password
	a.password = ""
	if user == "" || pw == "" {
		a.authProblem = locales.Messages.AuthCredentialsRequired
		return
	}
	a.busy, a.authProblem = true, nil
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		err := s.Login(ctx, user, pw)
		return func() {
			a.busy = false
			switch {
			case err == nil:
				a.dropSnaps()
				a.enterMain(false)
			case errors.Is(err, backend.ErrBadLogin):
				a.authProblem = locales.Messages.AuthBadCredentials
			case errors.Is(err, backend.ErrUnsupportedAuth):
				a.authProblem = locales.Messages.AuthUnsupportedMethod
			default:
				a.authProblem = func(m locales.Messages) string { return m.AuthLoginFailed(errorDetail(m, err)) }
			}
		}
	})
}

func (a *app) expired(s backend.Conn) {
	if s != a.conn || a.screen == screenLogin {
		return
	}
	a.resetSession()
	m := a.messages()
	a.screen, a.authProblem = screenLogin, locales.Messages.AuthExpired
	if a.shell.visible != nil && !a.shell.visible() && a.shell.notify != nil {
		a.shell.notify(noticeExpired, m.AuthExpiredTitle(), m.AuthExpiredBody(), nil)
	}
}

const noticeExpired = "login-expired"

func (a *app) signOut() {
	a.resetSession()
	a.conn.SignOut()
	a.dropSnaps()
	a.screen = screenLogin
	// 退出登录后连不上服务端也不给看本机存的，再登录上才放开（enterMain）
	a.cfg.OfflineLocked = true
	a.saveConfig()
}

func (a *app) changeServer() {
	a.resetSession()
	// 登录表单只属于旧服务端：留着会把没提交的用户名和密码带到新服务端的登录里
	a.conn, a.off, a.username, a.password = nil, nil, "", ""
	a.screen = screenConnect
}

func (a *app) formFrame(c *ui.Context, title string, subtitle, body func()) {
	t := c.Theme()
	root := ui.Box(c).Fill().Background(t.Background)
	size := root.LayoutBounds()
	root.Children(func() {
		for _, g := range []struct{ x, y, r, dark, light float32 }{{0.32, 0.3, 0.42, 0.16, 0.09}, {0.7, 0.72, 0.36, 0.08, 0.05}} {
			// 渐变到同色全透明而非 ui.Transparent（透明黑），避免边缘发灰
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).IgnoreInput(true).RadialGradient(ui.RadialGradient{
				Stops:  []ui.GradientStop{{Color: t.Text.Alpha(pickAlpha(t.Dark, g.dark, g.light))}, {Color: t.Text.Alpha(0), At: 1}},
				Center: ui.Point{X: g.x, Y: g.y},
				Radius: g.r * max(size.W, size.H),
			})
		}
		ui.Column(c).Fill().Center().Padding(64, 16).Children(func() {
			ui.Column(c).Width(360).Children(func() {
				ui.Text(c, "Sukimi").FontSize(fontTitle).Bold()
				ui.Text(c, title).FontSize(fontPage).Bold().LineHeight(1.25).Margin(26, 0, 6, 0)
				subtitle()
				body()
			})
		})
		ui.Text(c, locales.In(c.Locale()).AuthVersionFootnote(appVersion, api.MinServerVersion)).FontSize(fontSmall).
			TextColor(t.TextMuted).FontFeatures("tnum").TextAlign(ui.Center).Absolute().Left(0).Right(0).Bottom(22)
		if a.hasLanguagePicker() {
			ui.Row(c.Key("form-language")).Absolute().Left(24).Top(dragH + 4).Children(func() { a.languagePicker(c, ui.AnchorTopStart) })
		}
		a.windowChrome(c)
	})
}

func formInput(c *ui.Context, label, hint string, input func() ui.Element) {
	t := c.Theme()
	ui.Field(c, label, func() {
		// 预留 1.5 透明边框，聚焦时由 TextInput 替换为强调色避免跳动
		input().Label(label).Description(hint).Height(48).Padding(0, 20).Radius(24).FontSize(fontBody).
			Background(fillColor(t)).Border(1.5, t.Text.Alpha(0))
		if hint != "" {
			ui.Text(c, hint).FontSize(fontSmall).TextColor(t.TextMuted).Margin(2, 0, 0, 0)
		}
	}).FontSize(fontBody).Gap(8).Margin(26, 0, 0, 0)
}

func (a *app) formSubmit(c *ui.Context, label, busyLabel string, submit func()) {
	t := c.Theme()
	// 固定预留一行高度，错误信息出现时按钮不下跳
	ui.Text(c, a.authMessage(locales.In(c.Locale()))).FontSize(fontBody).LineHeight(1.5).TextColor(errText(t)).Wrap().MinHeight(20).Margin(10, 0, 0, 0)
	text := label
	if a.busy {
		text = busyLabel
	}
	b := ui.ButtonBase(c.Key("submit")).Label(text).Height(48).Margin(10, 0, 0, 0).Radius(24).Gap(8).Center()
	switch {
	case a.busy:
		b.Background(fillColor(t)).TextColor(t.TextMuted)
	case b.Hovered():
		b.Background(t.AccentHover).TextColor(t.AccentText)
	default:
		b.Background(t.Accent).TextColor(t.AccentText)
	}
	b.OnClick(submit).Children(func() {
		if a.busy {
			ui.Spinner(c).Size(16, 16)
		}
		ui.Text(c, text).FontSize(fontBody).FontWeight(600).SingleLine()
	})
}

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
	t := c.Theme()
	m := locales.In(c.Locale())
	a.formFrame(c, m.AuthConnectTitle(), func() {
		ui.Text(c, m.AuthConnectHint()).FontSize(fontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
	}, func() {
		formInput(c, m.AuthServerAddress(), m.AuthServerAddressHint(),
			func() ui.Element {
				return ui.TextInput(c.Key("server"), &a.server).Placeholder("https://suwayomi.example.com").AutoFocus().
					Disabled(a.busy).OnSubmit(a.submitConnect)
			})
		a.formSubmit(c, m.AuthConnect(), m.AuthConnecting(), a.submitConnect)
	})
}

func (a *app) loginView(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	a.formFrame(c, m.AuthLogin(), func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconServer).Size(15, 15).Opacity(0.6).Shrink(0)
			ui.Text(c, fmt.Sprintf("%s · %s %s", serverHost(a.server), a.info.Name, a.info.Version)).FontSize(fontBody).
				TextColor(t.TextMuted).SingleLine().MinWidth(0)
		})
	}, func() {
		formInput(c, m.AuthUsername(), "", func() ui.Element {
			return ui.TextInput(c.Key("username"), &a.username).AutoFocus().Disabled(a.busy)
		})
		formInput(c, m.AuthPassword(), m.AuthPasswordHint(),
			func() ui.Element {
				return ui.TextInput(c.Key("password"), &a.password).Password().Disabled(a.busy).OnSubmit(a.submitLogin)
			})
		a.formSubmit(c, m.AuthLogin(), m.AuthLoggingIn(), a.submitLogin)
		link := ui.ButtonBase(c.Key("change-server")).Label(m.AuthChangeServer()).Height(36).Padding(0, 16).Radius(18).
			Margin(12, 0, 0, 0).AlignSelf(ui.Center).Children(func() {
			ui.Text(c, m.AuthChangeServer()).FontSize(fontBody).TextColor(t.TextMuted).SingleLine()
		})
		if link.Hovered() {
			link.Background(rowHover)
		}
		link.OnClick(a.changeServer)
	})
}
