package app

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
	// Keep the shelf during reconnect. Replace it only when entering the
	// main screen or an authentication screen.
	var shelf *offlineState
	if a.screen == screenOffline {
		shelf = a.off
	}
	a.resetSession()
	a.off = shelf
	a.server, a.busy = addr, true
	ctx, keys := a.sessionCtx, a.keys
	switched := a.cfg.Server != addr
	// Offline fallback is only for the last account at this server address,
	// and is disabled after sign-out.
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
		// Scope saved tokens by address and server instance. A different backend
		// kind or instance ID (for example, a new Shiki ID) uses a different slot,
		// even at the same address. Leave the old slot intact for a later return.
		other := switched || info.Instance != last.Instance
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
			// Do not attach account data on the sign-in screen. useAccount runs
			// after session restore or successful sign-in.
			a.busy, a.info, a.conn, a.off, a.account = false, info, s, nil, backend.Account{}
			if other {
				// Clearing snapshots also resets widget state on the UI thread.
				// Do it before the new session writes its snapshots and widgets.
				a.dropSnaps()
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

// openAccount resolves the signed-in account in the background and reuses
// cur only if that account owns it. An unresolved account cannot open
// account-scoped local data. A store error does not prevent switching accounts.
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
		// Claiming the legacy directory would rename it under the open shelf.
		// Defer the claim until a later connection.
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

// useAccount installs the session account and its offline store, and records
// the account for offline fallback. If the storage root changed during auth,
// drop the old store handle without deleting files. Reopen once migration permits it.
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

// setup creates the first Shiki administrator and signs in. It clears the
// setup token and password fields on submission, so a retry needs fresh input.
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
		// The account exists even if saving the token failed. Enter the app
		// and show a warning instead of asking the user to resubmit setup.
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

// signedIn carries a warning from an otherwise successful sign-in. The
// caller enters the main screen and displays err in a toast.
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
	a.syncWidgetStatus()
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
		// The saved token may still be used on the next launch. Warn the user
		// rather than implying that the local token was removed.
		log.Printf("退出登录时删不掉本机令牌：%v", err)
		a.authProblem = func(m locales.Messages) string { return m.AuthSignOutTokenKept(errorDetail(m, err)) }
	}
	// Disable offline fallback after sign-out until enterMain unlocks it.
	a.cfg.OfflineLocked = true
	a.saveConfig()
}

func (a *app) changeServer() {
	a.resetSession()
	a.clearWidgets()
	// Discard unsubmitted credentials so the next server does not inherit them.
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

// 认证页的版式：左边一栏是书页，右边一栏是表单，整体在窗口里居中。
const (
	formW      = 356
	formGap    = 16 // 书页一栏与表单之间
	formRight  = 28 // 表单右侧留白；三栏加起来正好是窗口最窄的 860
	formFooter = 44 // 窗口底部放语言按钮的一条
)

func (a *app) formFrame(title string, subtitle, body func()) {
	c := ui.Current()
	// 换了一页表单，之前输入过的痕迹不再算作已经回应了错误
	a.authEdited = false
	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	winSize := root.Size()
	book := newBookMotion()
	a.authBook = book
	root.OnPointerMove(func(x, y float32) {
		sz := ui.Untrack(winSize.Get)
		book.point(x, y, sz.Width, sz.Height)
	})
	root.OnHover(func(in bool) {
		if !in {
			book.point(0, 0, 0, 0)
		}
	})
	var form ui.Element
	root.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.Center)).Children(func() {
			book.stage().Style(
				style.Width(bookStageW), style.Height(style.Fill), style.NoShrink(true),
				style.Cursor(func() style.CursorShape {
					if p := c.Preferences(); p.ReduceTransparency || p.HighContrast {
						return style.CursorDefault
					}
					return style.CursorGrab
				}),
			)
			// 窗口矮、表单长（初始化页四栏）时表单这一栏整栏滚动，书页不动，也不压住提交按钮。
			// 滚动区底下让出语言按钮那一条，滚到一半也不会从按钮底下穿过；上下留白差同样的量，表单仍按整窗居中
			ui.Column().Style(style.Width(formGap+formW+formRight), style.Height(style.Fill), style.Padding(0, 0, formFooter, 0), style.NoShrink(true)).Children(func() {
				ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
					form = ui.Column().Style(
						style.MinHeight(func() style.Length { return style.Px(winSize.Get().Height - formFooter) }),
						style.Padding(56, formRight, 56-formFooter, formGap),
					).Children(func() {
						ui.Box().Style(style.Grow(1))
						ui.Column().Style(style.Width(formW), style.NoShrink(true)).Children(func() {
							formRise(300*time.Millisecond, func() {
								ui.Text("Sukimi").Style(style.FontSize(fontTitle), style.FontWeight(style.Bold))
							})
							formRise(360*time.Millisecond, func() {
								ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.LineHeight(1.25), style.Margin(20, 0, 6, 0))
							})
							formRise(420*time.Millisecond, subtitle)
							formRise(500*time.Millisecond, body)
						})
						ui.Box().Style(style.Grow(1), style.MinHeight(16))
					})
				})
			})
		})
		if a.hasLanguagePicker() {
			ui.Row().Key("form-language").Style(style.Position(style.Absolute), style.Right(16), style.Bottom(8)).Children(a.formLanguagePicker)
		}
		a.windowChrome()
	})
	book.follow(live(func() bookPose {
		switch {
		case a.busy:
			return bookBusy
		case a.authFailing():
			return bookFailed
		case form.FocusWithin():
			return bookFocus
		}
		return bookIdle
	}))
}

// authFailing 报告表单刚出了错、用户还没改过输入：书页合上，输入框描红。
func (a *app) authFailing() bool {
	return a.authProblem != nil && !a.busy && !a.authEdited
}

// formRise 让表单的一块在进场时从下方淡入，各块按 delay 错开。
func formRise(delay time.Duration, body func()) {
	k := ui.Keyframes([]ui.Keyframe{
		{At: 0, Value: 0},
		{At: delay, Value: 0},
		{At: delay + 800*time.Millisecond, Value: 1, Ease: bookRise},
	})
	ui.Column().Style(
		ui.LivePose(func() style.Transform { return style.Transform{Y: 14 * (1 - k.Get())} }),
		ui.LiveOpacity(k),
	).Children(body)
}

// formLanguagePicker 是认证页右下角的界面语言：平时只是一行浅字，悬停才显出底色，菜单向上展开。
func (a *app) formLanguagePicker() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	label, shown, items := a.languageChoices(m)
	hov := ui.NewSignal(false)
	var hovBool bool
	ink := func() style.Color {
		if hov.Get() {
			return style.Palette.Text
		}
		return style.Palette.TextMuted
	}
	row := func(ink func() style.Color) {
		ui.Icon(iconGlobe).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.TextColor(ink))
		ui.Text(shown).Style(style.FontSize(fontSmall), style.SingleLine(true), style.TextColor(ink))
		ui.Icon(iconChevronDown).Style(style.Width(10), style.Height(10), style.NoShrink(true), style.Rotate(180), style.TextColor(ink))
	}
	b := ui.ButtonBase().Key("display-language").Label(m.SettingsPickerAria(label, shown)).Style(
		style.Height(28), style.Padding(0, 9, 0, 8), style.Radius(14), style.Gap(5),
		style.Align(style.Center), style.NoShrink(true),
		style.Background(func() style.Color {
			if hov.Get() {
				return fillColor(t)
			}
			return style.Transparent
		}),
	)
	b.OnHover(func(in bool) { hovBool = in; hov.Set(in) })
	b.Children(func() { row(ink) })
	glyph := func() {
		ui.Row().Style(style.Height(28), style.Padding(0, 9, 0, 8), style.Gap(5), style.Align(style.Center)).Children(func() {
			row(func() style.Color { return style.Palette.Text })
		})
	}
	a.choiceMenu("display-language", b, style.AnchorBottomEnd, label, popSource{hovered: &hovBool, glyph: glyph}, items)
}

func (a *app) formInput(label, hint string, input func() ui.Element) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	f := ui.Field(label, func() {
		// 预留 1.5 透明边框，聚焦时由 TextInput 替换为强调色避免跳动；出错时描红，改了输入就恢复
		input().Label(label).OnChange(act(func() { a.authEdited = true })).Style(
			style.Height(48), style.Padding(0, 20), style.Radius(24), style.FontSize(fontBody),
			style.Background(fillColor(t)), style.BorderWidth(1.5),
			style.BorderColor(live(func() style.Color {
				if a.authFailing() {
					return errText(t)
				}
				return style.Palette.Text.Alpha(0)
			})),
		)
	})
	if hint != "" {
		f.Description(hint)
	}
	f.Style(style.FontSize(fontBody), style.Gap(8), style.Margin(26, 0, 0, 0))
}

func (a *app) formSubmit(label, busyLabel string, submit func()) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	m := locales.In(c.Locale())
	// 固定预留一行高度，错误信息出现时按钮不下跳
	ui.Text(live(func() string {
		msg, _ := a.authMessage(m)
		return msg
	})).Style(
		style.FontSize(fontBody), style.LineHeight(1.5), style.MinHeight(20), style.Margin(10, 0, 0, 0),
		style.TextColor(live(func() style.Color {
			if _, problem := a.authMessage(m); problem {
				return errText(t)
			}
			return t.TextMuted
		})),
	)
	btnText := live(func() string {
		if a.busy {
			return busyLabel
		}
		return label
	})
	b := ui.ButtonBase().Key("submit").Label(btnText).Style(
		style.Height(48), style.Margin(10, 0, 0, 0), style.Radius(24), style.Gap(8),
		style.Align(style.Center), style.Justify(style.Center),
	)
	b.Style(style.Dynamic(func() style.Attr {
		epoch.Get()
		if a.busy {
			return style.Of(style.Background(fillColor(t)), style.TextColor(t.TextMuted))
		}
		return style.Of(style.Background(t.Accent), style.TextColor(t.AccentText))
	}))
	b.OnClick(act(submit)).Children(func() {
		ui.Show(live(func() bool { return a.busy }), func() {
			spinner().Style(style.Width(16), style.Height(16))
		})
		ui.Text(btnText).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
	})
}

func (a *app) submitConnect() {
	if !a.busy {
		a.authEdited = false
		a.connect()
	}
}

func (a *app) submitLogin() {
	if !a.busy {
		a.authEdited = false
		a.login()
	}
}

func (a *app) submitSetup() {
	if !a.busy {
		a.authEdited = false
		a.setup()
	}
}

func (a *app) connectView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	serverSig := bridge(&a.server)
	busy := live(func() bool { return a.busy })
	a.formFrame(m.AuthConnectTitle(), func() {
		ui.Text(m.AuthConnectHint()).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted))
	}, func() {
		a.formInput(m.AuthServerAddress(), m.AuthServerAddressHint(), func() ui.Element {
			in := ui.TextInput(serverSig).Placeholder("https://suwayomi.example.com").OnSubmit(act(a.submitConnect))
			return in.Key("server").Disabled(busy)
		})
		a.formSubmit(m.AuthConnect(), m.AuthConnecting(), a.submitConnect)
		// 没有本机数据目录（演示模式、找不到用户目录）时内置 Shiki 起不来，不列这一项
		ui.Show(live(func() bool { return a.dial.LocalDir() != "" }), func() {
			formLink("run-local", m.AuthRunLocal(), busy, func() {
				a.server = connect.LocalAddr
				a.submitConnect()
			})
		})
	})
}

// formLink 是表单底下的次要入口。
func formLink(key, label string, off func() bool, do func()) {
	if off == nil {
		off = func() bool { return false }
	}
	link := ui.ButtonBase().Key(key).Label(label).Disabled(off).Style(
		style.Height(36), style.Padding(0, 16), style.Radius(18),
		style.Margin(12, 0, 0, 0), style.AlignSelf(style.Center),
		style.Hover(style.Background(rowHover)),
	)
	link.Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})
	link.OnClick(act(do))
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
	userSig := bridge(&a.username)
	passSig := bridge(&a.password)
	busy := live(func() bool { return a.busy })
	a.formFrame(m.AuthLogin(), func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Icon(iconServer).Style(style.Width(15), style.Height(15), style.Opacity(0.6), style.NoShrink(true))
			ui.Text(live(func() string {
				return serverHost(m, a.server) + " · " + a.info.Name + " " + a.info.Version
			})).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
		})
	}, func() {
		a.formInput(m.AuthUsername(), "", func() ui.Element {
			return ui.TextInput(userSig).Key("username").Disabled(busy)
		})
		a.formInput(m.AuthPassword(), m.AuthPasswordHint(), func() ui.Element {
			// 禁用会丢焦点：在密码框里回车提交的，登录失败后把焦点还回来，不用再点就能重输
			refocus := false
			in := ui.TextInput(passSig).Password(true).OnSubmit(act(func() {
				refocus = true
				a.submitLogin()
			})).Key("password").Disabled(busy)
			ui.Watch(busy, func(now, _ bool) {
				if !now && refocus {
					refocus = false
					in.Focus()
				}
			})
			return in
		})
		a.formSubmit(m.AuthLogin(), m.AuthLoggingIn(), a.submitLogin)
		formLink("change-server", m.AuthChangeServer(), nil, a.changeServer)
	})
}

// setupView 是还没有账号的 Shiki 的初始化页：建第一个管理员。
func (a *app) setupView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	tokenSig := bridge(&a.setupToken)
	userSig := bridge(&a.username)
	passSig := bridge(&a.password)
	pass2Sig := bridge(&a.password2)
	busy := live(func() bool { return a.busy })
	a.formFrame(m.AuthSetupTitle(), func() {
		ui.Column().Style(style.Gap(6)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Icon(iconServer).Style(style.Width(15), style.Height(15), style.Opacity(0.6), style.NoShrink(true))
				ui.Text(live(func() string {
					return serverHost(m, a.server) + " · " + a.info.Name + " " + a.info.Version
				})).Style(style.FontSize(fontBody), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
			})
			ui.Text(m.AuthSetupHint()).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted))
		})
	}, func() {
		a.formInput(m.AuthSetupToken(), m.AuthSetupTokenHint(), func() ui.Element {
			return ui.TextInput(tokenSig).Password(true).Key("setup-token").Disabled(busy)
		})
		a.formInput(m.AuthAdminName(), "", func() ui.Element {
			return ui.TextInput(userSig).Key("username").Disabled(busy)
		})
		a.formInput(m.AuthPassword(), m.AuthPasswordLength(strconv.Itoa(backend.MinPasswordLen)), func() ui.Element {
			return ui.TextInput(passSig).Password(true).Key("password").Disabled(busy)
		})
		a.formInput(m.AuthPasswordAgain(), "", func() ui.Element {
			return ui.TextInput(pass2Sig).Password(true).OnSubmit(act(a.submitSetup)).Key("password-again").Disabled(busy)
		})
		a.formSubmit(m.AuthSetupSubmit(), m.AuthSetupBusy(), a.submitSetup)
		formLink("change-server", m.AuthChangeServer(), nil, a.changeServer)
	})
}
