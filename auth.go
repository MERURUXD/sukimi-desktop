package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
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
		// 窗口矮、表单长（初始化页四栏）时整页能滚，不裁掉提交按钮；底下的版本说明跟着内容走，不压在表单上
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).MinHeight(size.H).AlignItems(ui.Center).Padding(64, 16, 22, 16).Children(func() {
				ui.Box(c).Grow(1)
				ui.Column(c).Width(360).Children(func() {
					ui.Text(c, "Sukimi").FontSize(fontTitle).Bold()
					ui.Text(c, title).FontSize(fontPage).Bold().LineHeight(1.25).Margin(26, 0, 6, 0)
					subtitle()
					body()
				})
				ui.Box(c).Grow(1).MinHeight(40)
				ui.Text(c, locales.In(c.Locale()).AuthVersionFootnote(appVersion, connect.SuwayomiMinVersion)).FontSize(fontSmall).
					TextColor(t.TextMuted).FontFeatures("tnum").TextAlign(ui.Center)
			})
		})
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
	msg, problem := a.authMessage(locales.In(c.Locale()))
	color := t.TextMuted
	if problem {
		color = errText(t)
	}
	ui.Text(c, msg).FontSize(fontBody).LineHeight(1.5).TextColor(color).Wrap().MinHeight(20).Margin(10, 0, 0, 0)
	text := label
	if a.busy {
		text = busyLabel
	}
	b := ui.ButtonBase(c.Key("submit")).Label(text).Height(48).Margin(10, 0, 0, 0).Radius(24).Gap(8).Center()
	if a.busy {
		b.Background(fillColor(t)).TextColor(t.TextMuted)
	} else {
		solidFace(c, b, t.Accent, 24).TextColor(t.AccentText)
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

func (a *app) submitSetup() {
	if !a.busy {
		a.setup()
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
		// 没有本机数据目录（演示模式、找不到用户目录）时内置 Shiki 起不来，不列这一项
		if a.dial.LocalDir() != "" {
			formLink(c, "run-local", m.AuthRunLocal(), a.busy, func() {
				a.server = connect.LocalAddr
				a.submitConnect()
			})
		}
	})
}

// formLink 是表单底下的次要入口。
func formLink(c *ui.Context, key, label string, off bool, do func()) {
	t := c.Theme()
	link := ui.ButtonBase(c.Key(key)).Label(label).Height(36).Padding(0, 16).Radius(18).
		Margin(12, 0, 0, 0).AlignSelf(ui.Center).Disabled(off).Children(func() {
		ui.Text(c, label).FontSize(fontBody).TextColor(t.TextMuted).SingleLine()
	})
	if link.Hovered() {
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

func (a *app) loginView(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	a.formFrame(c, m.AuthLogin(), func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconServer).Size(15, 15).Opacity(0.6).Shrink(0)
			ui.Text(c, fmt.Sprintf("%s · %s %s", serverHost(m, a.server), a.info.Name, a.info.Version)).FontSize(fontBody).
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
		formLink(c, "change-server", m.AuthChangeServer(), false, a.changeServer)
	})
}

// setupView 是还没有账号的 Shiki 的初始化页：建第一个管理员。
func (a *app) setupView(c *ui.Context) {
	t := c.Theme()
	m := locales.In(c.Locale())
	a.formFrame(c, m.AuthSetupTitle(), func() {
		ui.Column(c).Gap(6).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconServer).Size(15, 15).Opacity(0.6).Shrink(0)
				ui.Text(c, fmt.Sprintf("%s · %s %s", serverHost(m, a.server), a.info.Name, a.info.Version)).FontSize(fontBody).
					TextColor(t.TextMuted).SingleLine().MinWidth(0)
			})
			ui.Text(c, m.AuthSetupHint()).FontSize(fontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
		})
	}, func() {
		formInput(c, m.AuthSetupToken(), m.AuthSetupTokenHint(), func() ui.Element {
			return ui.TextInput(c.Key("setup-token"), &a.setupToken).Password().AutoFocus().Disabled(a.busy)
		})
		formInput(c, m.AuthAdminName(), "", func() ui.Element {
			return ui.TextInput(c.Key("username"), &a.username).Disabled(a.busy)
		})
		formInput(c, m.AuthPassword(), m.AuthPasswordLength(strconv.Itoa(backend.MinPasswordLen)), func() ui.Element {
			return ui.TextInput(c.Key("password"), &a.password).Password().Disabled(a.busy)
		})
		formInput(c, m.AuthPasswordAgain(), "", func() ui.Element {
			return ui.TextInput(c.Key("password-again"), &a.password2).Password().Disabled(a.busy).OnSubmit(a.submitSetup)
		})
		a.formSubmit(c, m.AuthSetupSubmit(), m.AuthSetupBusy(), a.submitSetup)
		formLink(c, "change-server", m.AuthChangeServer(), false, a.changeServer)
	})
}
