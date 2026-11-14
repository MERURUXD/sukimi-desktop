package main

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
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
	// 在离线书架上重连：书架原样留着，连上了（进主界面或登录页）才换掉；连不上还是它
	var shelf *offlineState
	if a.screen == screenOffline {
		shelf = a.off
	}
	a.resetSession()
	a.off = shelf
	a.server, a.busy, a.message = addr, true, ""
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
			// 太旧的服务端缺字段，进去也是一串报错，先说清楚要升级
			return func() {
				a.busy, a.message = false, "服务端版本 "+info.Version+" 太旧，Sukimi 需要 "+api.MinServerVersion+" 或更新的版本，请先升级服务端"
			}
		}
		if err != nil {
			return func() {
				a.busy, a.message = false, connectError(err)
				switch {
				case errors.Is(err, api.ErrUnsupportedAuth):
				case shelf != nil:
					shelf.note, a.message = a.message, ""
				case away && local != nil && local.Count() > 0:
					a.showOffline(local, a.message)
				}
			}
		}
		if switched {
			store.Clear()
		}
		var s *api.Session
		s = api.NewSession(addr, info.Auth, store, func() { a.post(func() { a.expired(s) }) })
		err = s.Restore(ctx)
		return func() {
			a.busy, a.info, a.session, a.off = false, info, s, nil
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
				a.enterMain()
			case errors.Is(err, api.ErrNoToken):
				a.screen = screenLogin
			default:
				a.message = connectError(err)
				if shelf != nil {
					// 探测通了但会话没恢复：还留在书架上，书架按「没有会话」认离线
					a.session, a.off = nil, shelf
				}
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
	// 退出登录后连不上服务端也不给看本机存的，再登录上才放开（enterMain）
	a.cfg.OfflineLocked = true
	a.saveConfig()
}

func (a *app) changeServer() {
	a.resetSession()
	a.session, a.off = nil, nil
	a.screen, a.message = screenConnect, ""
}

// formFrame 是连接页和登录页共用的样子：居中一栏，底下垫两团中性的氛围光（没有封面可取色），
// 窗口底部写着版本和要求的服务端版本。
func (a *app) formFrame(c *ui.Context, title string, subtitle, body func()) {
	t := c.Theme()
	root := ui.Box(c).Fill().Background(t.Background)
	size := root.LayoutBounds()
	root.Children(func() {
		for _, g := range []struct{ x, y, r, dark, light float32 }{{0.32, 0.3, 0.42, 0.16, 0.09}, {0.7, 0.72, 0.36, 0.08, 0.05}} {
			// 渐变到同色的全透明，不到 ui.Transparent（黑的），免得边上发灰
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
		ui.Text(c, "Sukimi "+appVersion+" · 需要 Suwayomi "+api.MinServerVersion+" 或更新").FontSize(fontSmall).
			TextColor(t.TextMuted).FontFeatures("tnum").TextAlign(ui.Center).Absolute().Left(0).Right(0).Bottom(22)
		a.windowChrome(c)
	})
}

// formInput 是表单里的一个输入框：上方可见的小标签（ui.Field，点它也聚焦输入框），胶囊形，有焦点时描边；
// 下面一行提示。
func formInput(c *ui.Context, label, hint string, input func() ui.Element) {
	t := c.Theme()
	ui.Field(c, label, func() {
		// 边一直留着 1.5 宽，有焦点时 TextInput 自己把它换成强调色，没焦点时透明
		input().Label(label).Description(hint).Height(48).Padding(0, 20).Radius(24).FontSize(fontBody).
			Background(fillColor(t)).Border(1.5, t.Text.Alpha(0))
		if hint != "" {
			ui.Text(c, hint).FontSize(fontSmall).TextColor(t.TextMuted).Margin(2, 0, 0, 0)
		}
	}).FontSize(fontBody).Gap(8).Margin(26, 0, 0, 0)
}

// formSubmit 是表单底下的提示和主按钮。提示固定至少占一行，出现时按钮不跳；
// 忙时按钮里转圈、点不动（submit 自己挡着重复提交）。
func (a *app) formSubmit(c *ui.Context, label, busyLabel string, submit func()) {
	t := c.Theme()
	ui.Text(c, a.message).FontSize(fontBody).LineHeight(1.5).TextColor(t.Danger).Wrap().MinHeight(20).Margin(10, 0, 0, 0)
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
	t := c.Theme()
	a.formFrame(c, "连接服务端", func() {
		ui.Text(c, "Sukimi 读的是你自己架的 Suwayomi 服务端，先填上它的地址").FontSize(fontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
	}, func() {
		formInput(c, "服务端地址", "没写 http:// 或 https:// 时按 https:// 连接",
			func() ui.Element {
				return ui.TextInput(c.Key("server"), &a.server).Placeholder("https://suwayomi.example.com").AutoFocus().
					Disabled(a.busy).OnSubmit(a.submitConnect)
			})
		a.formSubmit(c, "连接", "正在连接…", a.submitConnect)
	})
}

func (a *app) loginView(c *ui.Context) {
	t := c.Theme()
	a.formFrame(c, "登录", func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconServer).Size(15, 15).Opacity(0.6).Shrink(0)
			ui.Text(c, fmt.Sprintf("%s · %s %s", serverHost(a.server), a.info.Name, a.info.Version)).FontSize(fontBody).
				TextColor(t.TextMuted).SingleLine().MinWidth(0)
		})
	}, func() {
		formInput(c, "用户名", "", func() ui.Element {
			return ui.TextInput(c.Key("username"), &a.username).AutoFocus().Disabled(a.busy)
		})
		formInput(c, "密码", "密码只用来换登录凭据，不会存在这台电脑上",
			func() ui.Element {
				return ui.TextInput(c.Key("password"), &a.password).Password().Disabled(a.busy).OnSubmit(a.submitLogin)
			})
		a.formSubmit(c, "登录", "正在登录…", a.submitLogin)
		link := ui.ButtonBase(c.Key("换一个服务端")).Label("换一个服务端").Height(36).Padding(0, 16).Radius(18).
			Margin(12, 0, 0, 0).AlignSelf(ui.Center).Children(func() {
			ui.Text(c, "换一个服务端").FontSize(fontBody).TextColor(t.TextMuted).SingleLine()
		})
		if link.Hovered() {
			link.Background(rowHover)
		}
		link.OnClick(a.changeServer)
	})
}
