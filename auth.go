package main

import (
	"context"
	"errors"

	"log"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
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
	ctx, keys := a.sessionCtx, a.keys
	switched := a.cfg.Server != addr
	// 连不上时能不能看本机存的：只认上次连上的那台上的那个账号，退出登录后不给
	root, away, last := a.activeOfflineRoot(), !switched && !a.cfg.OfflineLocked, a.cfg.lastAccount()
	cur := a.offStore()
	dial := a.dial
	a.later(func() func() {
		if addr != connect.LocalAddr {
			// 换去别的服务端：内置的没人看着了，关掉它，别让定时更新还在跑
			stopLocal(dial)
		}
		info, err := dial.Probe(ctx, addr)
		// 还没有账号的 Shiki 照常开会话，去初始化页建第一个管理员
		setup := errors.Is(err, backend.ErrSetupRequired)
		if setup {
			err = nil
		}
		if info.TooOld {
			return func() {
				a.busy, a.authProblem = false, tooOldProblem(info)
			}
		}
		if err != nil {
			var local *offline.Store
			var openErr error
			if away && shelf == nil {
				local, openErr = openShelf(root, last, addr)
			}
			return func() {
				a.busy, a.authProblem = false, connectProblem(err)
				a.noteOfflineOpen(openErr)
				switch {
				case errors.Is(err, backend.ErrUnsupportedAuth):
				case shelf != nil:
					shelf.note, a.authProblem = a.authProblem, nil
				case away && local != nil && local.Count() > 0:
					a.showOffline(local, a.authProblem)
				}
				if a.screen == screenConnect {
					a.dropLocalAddr()
				}
			}
		}
		// 令牌按地址与实例分槽：换了一台不删旧的（切回来不用重新登录），也不会把 A 的令牌发给 B。
		// 同一地址换了后端或重装了服务端，也是另一台
		other := switched || info.Instance != last.Instance
		if other {
			a.dropSnaps()
		}
		store := keys.For(addr, info.Instance)
		var s backend.Conn
		s = dial.Open(addr, info, store, func() { a.post(func() { a.expired(s) }) })
		err = backend.ErrNoToken
		if !setup {
			err = s.Restore(ctx)
		}
		var acct backend.Account
		var local *offline.Store
		var openErr error
		if err == nil {
			acct, local, openErr = openAccount(ctx, s, info.Instance, addr, root, cur)
		}
		return func() {
			// 本机副本与账号等会话恢复或登录后再换上（useAccount），登录页上不开
			a.busy, a.info, a.conn, a.off, a.account = false, info, s, nil, backend.Account{}
			if other {
				// 提醒的基线是上一台服务端的钟，换了就重新记；离开时间对的是上一台的特别关心
				if addr == connect.LocalAddr && a.cfg.Server != connect.LocalAddr {
					a.cfg.LastRemote = a.cfg.Server
				}
				a.cfg.Server, a.cfg.NoticeSince, a.cfg.LeftAt = addr, 0, 0
				a.cfg.Account = &backend.Account{Instance: info.Instance}
				a.saveConfig()
			}
			switch {
			case err == nil:
				a.useAccount(acct, local, root, openErr)
				a.enterMain(true)
			case setup:
				a.screen = screenSetup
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

// openAccount 在会话恢复或登录后查出账号、打开它的离线副本，在后台跑。cur 是手里的副本，同一个账号的接着用。
// 查不到账号的这次连接不开按账号存的本机数据。返回的 error 只说离线副本打不开，账号照样换上。
func openAccount(ctx context.Context, s backend.Conn, server backend.Instance, addr, root string, cur *offline.Store) (backend.Account, *offline.Store, error) {
	user, err := s.CurrentUser(ctx)
	if err != nil {
		log.Printf("查不到当前账号，这次不开本机副本：%v", err)
		return backend.Account{}, nil, nil
	}
	acct := backend.AccountOf(server, user)
	switch {
	case !acct.Resolved():
		return backend.Account{}, nil, nil
	case cur != nil && cur.Owner() == acct:
		return acct, cur, nil
	case root == "":
		return acct, nil, nil
	case offline.WouldClaim(cur, acct):
		// 书架开着升级前的目录，这时认领会从它脚下改名；这次不开，下次连上时再认领
		log.Printf("本机副本正被书架占用，这次不认领")
		return acct, nil, nil
	}
	st, err := openOffline(root, acct, addr)
	return acct, st, err
}

// openShelf 打开连不上时给看的离线副本：上次连上的那个账号的。
func openShelf(root string, last backend.Account, addr string) (*offline.Store, error) {
	if root == "" || !last.Resolved() {
		return nil, nil
	}
	return openOffline(root, last, addr)
}

// noteOfflineOpen 记下离线副本这次打没打开：打不开时提示一次，原因留在「设置 › 离线阅读」里。
func (a *app) noteOfflineOpen(err error) {
	a.offlineOpenErr = err
	if err != nil {
		log.Printf("离线副本打不开：%v", err)
		m := a.messages()
		a.fail(m.OfflineStoreOpenFailed(offlineErrorText(m, err)))
	}
}

// useAccount 换上这次会话的账号和它的离线副本，并记下账号供连不上时找离线副本。
// root 是打开 st 时用的位置：认证途中离线目录迁移过（或迁完了）的话它已过时，按现在的位置重开。
func (a *app) useAccount(acct backend.Account, st *offline.Store, root string, openErr error) {
	a.account = acct
	switch {
	case root != a.activeOfflineRoot():
		a.off = nil
		if !a.offlineMoving {
			a.reopenOffline(backend.Account{}, false)
		}
	case st == nil:
		a.off = nil
		a.noteOfflineOpen(openErr)
	case a.off == nil || a.off.store != st:
		a.off = &offlineState{store: st}
	}
	if st != nil {
		a.offlineOpenErr = nil
	}
	if acct.Resolved() && a.cfg.lastAccount() != acct {
		a.cfg.Account = &acct
		a.saveConfig()
	}
}

// tooOldProblem：Shiki 的版本号比不出新旧（开发版是 dev），只说要升级。
func tooOldProblem(info backend.ServerInfo) catalogError {
	if info.Instance.Kind == backend.Shiki {
		return locales.Messages.AuthShikiTooOld
	}
	return func(m locales.Messages) string { return m.AuthServerTooOld(info.Version, info.MinVersion) }
}

// localProblem 说内置 Shiki 为什么起不来、怎么办；别的原因带原话。
func localProblem(e *connect.LocalError) catalogError {
	switch e.Kind {
	case connect.LocalInUse:
		return locales.Messages.AuthLocalInUse
	case connect.LocalTooNew:
		return locales.Messages.AuthLocalTooNew
	case connect.LocalNotShiki:
		return locales.Messages.AuthLocalNotShiki
	case connect.LocalRestoreInterrupted:
		return func(m locales.Messages) string { return m.AuthLocalRestoreInterrupted(e.Aside, e.Dir) }
	}
	return func(m locales.Messages) string { return m.AuthLocalFailed(errorDetail(m, e.Err)) }
}

func connectProblem(err error) catalogError {
	var local *connect.LocalError
	switch {
	case errors.Is(err, backend.ErrUnsupportedAuth):
		return locales.Messages.AuthUnsupportedMethod
	case errors.Is(err, connect.ErrNoLocal):
		return locales.Messages.AuthLocalNoDataDir
	case errors.As(err, &local):
		return localProblem(local)
	}
	return func(m locales.Messages) string { return m.AuthConnectFailed(errorDetail(m, err)) }
}

func (a *app) authMessage(m locales.Messages) (text string, problem bool) {
	switch {
	case a.authProblem != nil:
		return a.authProblem(m), true
	case a.authNotice != nil:
		return a.authNotice(m), false
	}
	return "", false
}

func (a *app) login() {
	// 密码只在这次请求里用，马上从界面状态里清掉
	user, pw := strings.TrimSpace(a.username), a.password
	a.password = ""
	if user == "" || pw == "" {
		a.authProblem = locales.Messages.AuthCredentialsRequired
		return
	}
	a.signIn(func(ctx context.Context, s backend.Conn) error { return s.Login(ctx, user, pw) }, func(err error) catalogError {
		switch {
		case errors.Is(err, backend.ErrBadLogin):
			return locales.Messages.AuthBadCredentials
		case errors.Is(err, backend.ErrUnsupportedAuth):
			return locales.Messages.AuthUnsupportedMethod
		}
		return func(m locales.Messages) string { return m.AuthLoginFailed(errorDetail(m, err)) }
	})
}

// setup 在还没有账号的 Shiki 上建第一个管理员并登录。令牌与密码发出即清，失败了要重填。
func (a *app) setup() {
	accounts, ok := a.conn.(backend.Accounts)
	token, user, pw, again := strings.TrimSpace(a.setupToken), strings.TrimSpace(a.username), a.password, a.password2
	a.setupToken, a.password, a.password2 = "", "", ""
	switch {
	case !ok:
		a.authProblem = locales.Messages.ErrorNotSupported
		return
	case token == "" || user == "" || pw == "":
		a.authProblem = locales.Messages.AuthSetupFieldsRequired
		return
	case len(pw) < backend.MinPasswordLen:
		a.authProblem = func(m locales.Messages) string { return m.AuthPasswordTooShort(strconv.Itoa(backend.MinPasswordLen)) }
		return
	case pw != again:
		a.authProblem = locales.Messages.AuthPasswordMismatch
		return
	}
	a.signIn(func(ctx context.Context, _ backend.Conn) error {
		err := accounts.Setup(ctx, token, user, pw)
		// 账号已建好，表单再交一次只会被拒：照常进去，只说令牌没存上
		var save *backend.TokenSaveError
		if errors.As(err, &save) {
			return signedIn{save.Err}
		}
		return err
	}, func(err error) catalogError {
		if errors.Is(err, backend.ErrForbidden) {
			return locales.Messages.AuthSetupBadToken
		}
		return func(m locales.Messages) string { return m.AuthSetupFailed(errorDetail(m, err)) }
	})
}

// signedIn 是已登录上、只是有件事没成的结果：照常进主界面，再用提示条说 err。
type signedIn struct{ err error }

func (e signedIn) Error() string { return e.err.Error() }

// signIn 跑登录或初始化，成功了换上账号进主界面，失败按 problem 说。
func (a *app) signIn(do func(context.Context, backend.Conn) error, problem func(error) catalogError) {
	a.busy, a.authProblem, a.authNotice = true, nil, nil
	s, ctx, server, addr, root, cur := a.conn, a.sessionCtx, a.info.Instance, a.cfg.Server, a.activeOfflineRoot(), a.offStore()
	a.later(func() func() {
		err := do(ctx, s)
		var warn signedIn
		if errors.As(err, &warn) {
			err = nil
		}
		var acct backend.Account
		var local *offline.Store
		var openErr error
		if err == nil {
			acct, local, openErr = openAccount(ctx, s, server, addr, root, cur)
		}
		return func() {
			a.busy = false
			switch {
			case err == nil:
				a.dropSnaps()
				a.useAccount(acct, local, root, openErr)
				a.enterMain(false)
				if warn.err != nil {
					m := a.messages()
					a.fail(m.AuthTokenNotSaved(errorDetail(m, warn.err)))
				}
			default:
				a.authProblem = problem(err)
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
	err := a.conn.SignOut()
	a.dropSnaps()
	a.screen = screenLogin
	if err != nil {
		// 会话已作废，只是本机令牌还在：说清下次启动可能又登录上，让用户知道要处理
		log.Printf("退出登录时删不掉本机令牌：%v", err)
		a.authProblem = func(m locales.Messages) string { return m.AuthSignOutTokenKept(errorDetail(m, err)) }
	}
	// 退出登录后连不上服务端也不给看本机存的，再登录上才放开（enterMain）
	a.cfg.OfflineLocked = true
	a.saveConfig()
}

func (a *app) changeServer() {
	a.resetSession()
	// 登录表单只属于旧服务端：留着会把没提交的用户名和密码带到新服务端的登录里
	a.conn, a.off, a.account, a.username, a.password = nil, nil, backend.Account{}, "", ""
	a.setupToken, a.password2 = "", ""
	a.screen = screenConnect
	a.dropLocalAddr()
}

// dropLocalAddr 换掉地址框里内置 Shiki 的地址：它不是网址，留着用户只能在后面接着打字。
// 填回最近连的那台网络服务端，切回去不用重打地址。
func (a *app) dropLocalAddr() {
	if a.server == connect.LocalAddr {
		a.server = a.cfg.LastRemote
		if a.cfg.Server != connect.LocalAddr {
			// 还没换成内置（起不来）：最近连的就是 Server
			a.server = a.cfg.Server
		}
	}
}

func (a *app) formFrame(title string, subtitle, body func()) {
	c := ui.Current()
	t := c.Theme()
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	size := root.LayoutBounds()
	root.Children(func() {
		for _, g := range []struct{ x, y, r, dark, light float32 }{{0.32, 0.3, 0.42, 0.16, 0.09}, {0.7, 0.72, 0.36, 0.08, 0.05}} {
			// 渐变到同色全透明而非 ui.Transparent（透明黑），避免边缘发灰
			// TODO(mygo 1.0): .RadialGradient(ui.RadialGradient{Stops: []ui.GradientStop{{Color: style.Palette.Text.Alpha(pickAlpha(t.Dark, g.dark, g.light))}, {Color: style.Palette.Text.Alpha(0), At: 1}}, Center: ui.Point{X: g.x, Y: g.y}, Radius: g.r * max(size.W, size.H)}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.RadialGradient(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.RadialGradient{
				Stops: []ui.GradientStop{{Color: style.Palette.
					Text.Alpha(pickAlpha(t.Dark, g.dark, g.light))}, {Color: style.Palette.
					Text.Alpha(0), At: 1}},
				Center: ui.Point{X: g.x, Y: g.y},
				Radius: g.r * max(size.W, size.H),
			})).IgnoreInput(true)

		}
		// 窗口矮、表单长（初始化页四栏）时整页能滚，不裁掉提交按钮；底下的版本说明跟着内容走，不压在表单上
		ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			// TODO(mygo 1.0): .MinHeight(size.H) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.MinHeight(size.H), style.Align(style.Center), style.Padding(64, 16, 22, 16)).Children(func() {
				ui.Box().Style(style.Grow(1))
				ui.Column().Style(style.Width(360)).Children(func() {
					ui.Text("Sukimi").Style(style.FontSize(fontTitle), style.FontWeight(style.Bold))
					ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.LineHeight(1.25), style.Margin(26, 0, 6, 0))
					subtitle()
					body()
				})
				ui.Box().Style(style.Grow(1), style.MinHeight(40))
				ui.Text(locales.In(c.Locale()).AuthVersionFootnote(appVersion, connect.SuwayomiMinVersion)).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.
					TextMuted), style.FontFeatures("tnum"), style.TextAlign(style.Center))
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.hasLanguagePicker() {
			ui.Row().Key("form-language").Style(style.Position(style.Absolute), style.Left(24), style.Top(dragH+4)).Children(func() { a.languagePicker(style.AnchorTopStart) })
		}
		a.windowChrome()
	})
}

func formInput(label, hint string, input func() ui.Element) {
	c := ui.Current()
	t := c.Theme()
	ui.Field(label, func() {
		// 预留 1.5 透明边框，聚焦时由 TextInput 替换为强调色避免跳动
		input().Label(label).Description(hint).Height(48).Padding(0, 20).Radius(24).FontSize(fontBody).
			Background(fillColor(t)).Border(1.5, style.Palette.Text.Alpha(0))
		if hint != "" {
			ui.Text(hint).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.Margin(2, 0, 0, 0))
		}
	}).Style(style.FontSize(fontBody), style.Gap(8), style.Margin(26, 0, 0, 0))
}

func (a *app) formSubmit(label, busyLabel string, submit func()) {
	c := ui.Current()
	t := c.Theme()
	// 固定预留一行高度，错误信息出现时按钮不下跳
	msg, problem := a.authMessage(locales.In(c.Locale()))
	color := style.Palette.TextMuted
	if problem {
		color = errText(t)
	}
	ui.Text(msg).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(color), style.MinHeight(20), style.Margin(10, 0, 0, 0))
	text := label
	if a.busy {
		text = busyLabel
	}
	b := ui.ButtonBase().Key("submit").Label(text).Style(style.Height(48), style.Margin(10, 0, 0, 0), style.Radius(24), style.Gap(8), style.Align(style.Center), style.Justify(style.Center))
	if a.busy {
		// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(fillColor(t)).TextColor(style.Palette.TextMuted)
	} else {
		solidFace(b, style.Palette.Accent, 24).Style(style.TextColor(style.Palette.AccentText))
	}
	b.OnClick(submit).Children(func() {
		if a.busy {
			spinner().Size(16, 16)
		}
		ui.Text(text).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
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

func (a *app) submitSetup() {
	if !a.busy {
		a.setup()
	}
}

func (a *app) connectView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.formFrame(m.AuthConnectTitle(), func() {
		ui.Text(m.AuthConnectHint()).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted))
	}, func() {
		formInput(m.AuthServerAddress(), m.AuthServerAddressHint(),
			func() ui.Element {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.server in a *ui.Signal and pass it
				return ui.TextInput(&a.server).Placeholder("https://suwayomi.example.com").
					OnSubmit(a.submitConnect).Key("server").AutoFocus().
					Disabled(a.busy)
			})
		a.formSubmit(m.AuthConnect(), m.AuthConnecting(), a.submitConnect)
		// 没有本机数据目录（演示模式、找不到用户目录）时内置 Shiki 起不来，不列这一项
		if a.dial.LocalDir() != "" {
			formLink("run-local", m.AuthRunLocal(), a.busy, func() {
				a.server = connect.LocalAddr
				a.submitConnect()
			})
		}
	})
}

// formLink 是表单底下的次要入口。
func formLink(key, label string, off bool, do func()) {
	link := ui.ButtonBase().Key(key).Label(label).Style(style.Height(36), style.Padding(0, 16), style.Radius(18), style.Margin(12, 0, 0, 0), style.AlignSelf(style.Center)).Disabled(off).Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if link.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		link.Background(rowHover)
	}
	link.OnClick(do)
}

// stopLocal 关内置 Shiki，最多等手里的请求 10 秒。
func stopLocal(d *connect.Dialer) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.StopLocal(ctx); err != nil {
		log.Printf("内置 Shiki 没有好好关上：%v", err)
	}
}

func (a *app) loginView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.formFrame(m.AuthLogin(), func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Icon(iconServer).Size(15, 15).Style(style.Opacity(0.6), style.NoShrink(true))
			ui.Textf("%s · %s %s", serverHost(m, a.server), a.info.Name, a.info.Version).Style(style.FontSize(fontBody), style.TextColor(style.Palette.
				TextMuted), style.SingleLine(true), style.MinWidth(0))
		})
	}, func() {
		formInput(m.AuthUsername(), "", func() ui.Element {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.username in a *ui.Signal and pass it
			return ui.TextInput(&a.username).Key("username").AutoFocus().Disabled(a.busy)
		})
		formInput(m.AuthPassword(), m.AuthPasswordHint(),
			func() ui.Element {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.password in a *ui.Signal and pass it
				return ui.TextInput(&a.password).Password(true).OnSubmit(a.submitLogin).Key("password").Disabled(a.busy)
			})
		a.formSubmit(m.AuthLogin(), m.AuthLoggingIn(), a.submitLogin)
		formLink("change-server", m.AuthChangeServer(), false, a.changeServer)
	})
}

// setupView 是还没有账号的 Shiki 的初始化页：建第一个管理员。
func (a *app) setupView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.formFrame(m.AuthSetupTitle(), func() {
		ui.Column().Style(style.Gap(6)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Icon(iconServer).Size(15, 15).Style(style.Opacity(0.6), style.NoShrink(true))
				ui.Textf("%s · %s %s", serverHost(m, a.server), a.info.Name, a.info.Version).Style(style.FontSize(fontBody), style.TextColor(style.Palette.
					TextMuted), style.SingleLine(true), style.MinWidth(0))
			})
			ui.Text(m.AuthSetupHint()).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted))
		})
	}, func() {
		formInput(m.AuthSetupToken(), m.AuthSetupTokenHint(), func() ui.Element {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.setupToken in a *ui.Signal and pass it
			return ui.TextInput(&a.setupToken).Password(true).Key("setup-token").AutoFocus().Disabled(a.busy)
		})
		formInput(m.AuthAdminName(), "", func() ui.Element {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.username in a *ui.Signal and pass it
			return ui.TextInput(&a.username).Key("username").Disabled(a.busy)
		})
		formInput(m.AuthPassword(), m.AuthPasswordLength(strconv.Itoa(backend.MinPasswordLen)), func() ui.Element {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.password in a *ui.Signal and pass it
			return ui.TextInput(&a.password).Password(true).Key("password").Disabled(a.busy)
		})
		formInput(m.AuthPasswordAgain(), "", func() ui.Element {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.password2 in a *ui.Signal and pass it
			return ui.TextInput(&a.password2).Password(true).OnSubmit(a.submitSetup).Key("password-again").Disabled(a.busy)
		})
		a.formSubmit(m.AuthSetupSubmit(), m.AuthSetupBusy(), a.submitSetup)
		formLink("change-server", m.AuthChangeServer(), false, a.changeServer)
	})
}
