package app

import (
	"context"
	"errors"

	"log"
	"strconv"
	"strings"
	"time"
	"weak"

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
	a.parkOffline()
	// Both the main view and the offline shelf can start work during a
	// probe. Flush turns to their original store and retire old callbacks
	// before replacing the session. Failed probes keep the shelf alive.
	finishProbe := func(leaveShelf bool) {
		if a.conn != nil || shelf != nil && leaveShelf {
			a.resetSession()
		}
	}
	a.resetSession()
	a.setOfflineState(shelf)
	a.server, a.busy = addr, true
	a.connectAddr = addr != connect.LocalAddr
	ctx, keys := a.sessionCtx, a.keys
	switched := a.cfg.Server != addr
	// Offline fallback is only for the last account at this server address,
	// and is disabled after sign-out.
	location, away, last := a.offlineLocation(), !switched && !a.cfg.OfflineLocked, a.cfg.lastAccount()
	cur := a.offStore()
	dial := a.dial
	// A failed reconnect from the main screen or the reader leaves a session with nothing loaded. Without a shelf, return to the connection screen, which explains the problem.
	settleScreen := func() {
		if a.screen == screenOffline || shelf != nil && a.screen == screenReader {
			return
		}
		if a.screen != screenConnect {
			a.conn, a.screen = nil, screenConnect
		}
		a.dropLocalAddr()
	}
	a.later(func() func() {
		if addr != connect.LocalAddr {
			// Stop embedded Shiki when switching away; otherwise its scheduled updates keep running unattended.
			stopLocal(dial)
		}
		info, err := dial.Probe(ctx, addr)
		// An uninitialized Shiki still needs a session so setup can create its first administrator.
		setup := errors.Is(err, backend.ErrSetupRequired)
		if setup {
			err = nil
		}
		if info.TooOld {
			return func() {
				finishProbe(false)
				a.busy, a.authProblem = false, tooOldProblem(info)
				a.resumeOfflineCovers(shelf)
				settleScreen()
			}
		}
		if err != nil {
			var local *offline.Store
			var openErr error
			if away && shelf == nil {
				local, openErr = openShelf(location, last, addr)
			}
			return func() {
				finishProbe(false)
				a.busy, a.authProblem = false, connectProblem(err)
				a.noteOfflineOpen(openErr)
				switch {
				case errors.Is(err, backend.ErrUnsupportedAuth):
				case shelf != nil:
					shelf.note, a.authProblem = a.authProblem, nil
				case away && local != nil && local.Count() > 0:
					a.showOffline(local, a.authProblem)
				}
				a.resumeOfflineCovers(shelf)
				settleScreen()
			}
		}
		// Scope saved tokens by address and server instance. A different backend
		// kind or instance ID (for example, a new Shiki ID) uses a different slot,
		// even at the same address. Leave the old slot intact for a later return.
		other := switched || info.Instance != last.Instance
		s := a.openSession(dial, keys, addr, info)
		err = backend.ErrNoToken
		if !setup {
			err = s.Restore(ctx)
		}
		var acct backend.Account
		var local *offline.Store
		var openErr error
		if err == nil {
			acct, local, openErr = openAccount(ctx, s, info.Instance, addr, location, cur)
		} else if !setup && !errors.Is(err, backend.ErrNoToken) && away && !other && shelf == nil {
			// The server answered the probe but cannot serve the session: as unusable as an unreachable one.
			local, openErr = openShelf(location, last, addr)
		}
		return func() {
			finishProbe(err == nil || setup || errors.Is(err, backend.ErrNoToken))
			// Do not attach account data on the sign-in screen. useAccount runs
			// after session restore or successful sign-in.
			a.busy, a.info, a.conn, a.account = false, info, s, backend.Account{}
			a.setOfflineState(nil)
			if other || last.Resolved() && acct.Resolved() && acct != last {
				// Clearing snapshots also resets widget state on the UI thread.
				// Do it before the new session writes its snapshots and widgets.
				a.dropSnaps()
			}
			if other {
				if addr == connect.LocalAddr && a.cfg.Server != connect.LocalAddr {
					a.cfg.LastRemote = a.cfg.Server
				}
				a.cfg.Server = addr
				a.rememberAccount(backend.Account{Instance: info.Instance})
			}
			switch {
			case err == nil:
				a.useAccount(acct, local, location.Root, openErr)
				a.enterMain(true)
			case setup:
				a.screen = screenSetup
			case errors.Is(err, backend.ErrNoToken):
				a.screen = screenLogin
			default:
				a.authProblem = connectProblem(err)
				a.noteOfflineOpen(openErr)
				switch {
				case shelf != nil:
					// The probe succeeded but restore did not. Retain the shelf and clear the session so it remains offline.
					a.conn = nil
					a.setOfflineState(shelf)
					a.resumeOfflineCovers(shelf)
				case local != nil && local.Count() > 0:
					a.showOffline(local, a.authProblem)
				}
				settleScreen()
			}
		}
	})
}

func (a *app) openSession(dial *connect.Dialer, keys backend.Keyring, addr string, info backend.ServerInfo) backend.Conn {
	var s backend.Conn
	s = dial.Open(addr, info, keys.For(addr, info.Instance), func() { a.post(func() { a.expired(s) }) })
	return s
}

// openAccount resolves the signed-in account in the background and reuses
// cur only if that account owns it. An unresolved account cannot open
// account-scoped local data. A store error does not prevent switching accounts.
func openAccount(ctx context.Context, s backend.Conn, server backend.Instance, addr string, location offline.Location, cur *offline.Store) (backend.Account, *offline.Store, error) {
	user, err := s.CurrentUser(ctx)
	if err != nil {
		log.Printf("Could not identify the current account; skipping its offline store: %v", err)
		return backend.Account{}, nil, nil
	}
	acct := backend.AccountOf(server, user)
	switch {
	case !acct.Resolved():
		return backend.Account{}, nil, nil
	case cur != nil && cur.Owner() == acct:
		if err := cur.CheckLocation(); err != nil {
			return acct, nil, err
		}
		return acct, cur, nil
	case location.Root == "":
		return acct, nil, nil
	case offline.WouldClaim(cur, acct):
		// Claiming the legacy directory would rename it under the open shelf.
		// Defer the claim until a later connection.
		log.Printf("The offline shelf is using the local store; deferring ownership transfer")
		return acct, nil, nil
	}
	st, err := openOffline(location, acct, addr)
	return acct, st, err
}

// openShelf opens offline copies for the last account used at this server address.
func openShelf(location offline.Location, last backend.Account, addr string) (*offline.Store, error) {
	if location.Root == "" || !last.Resolved() {
		return nil, nil
	}
	return openOffline(location, last, addr)
}

// noteOfflineOpen reports an opening failure once and keeps the cause under Settings › Offline Reading.
func (a *app) noteOfflineOpen(err error) {
	a.offlineOpenErr = err
	if err != nil {
		log.Printf("Could not open the offline store: %v", err)
		m := a.messages()
		a.fail(m.OfflineStoreOpenFailed(offlineErrorText(m, err)))
	}
}

// noteOfflineDamage reports once per opened store the files it had to skip.
// Settings › Storage names them.
func (a *app) noteOfflineDamage(st *offline.Store) {
	if st == nil || a.offlineDamageNoted.Value() == st {
		return
	}
	a.offlineDamageNoted = weak.Make(st)
	m := a.messages()
	if n := len(st.Broken()); n > 0 {
		a.fail(m.OfflineDamagedWorks(n))
	}
	if len(st.SetAside()) > 0 {
		a.fail(m.OfflineDamagedQueue())
	}
}

// useAccount installs the session account and its offline store, and records
// the account for offline fallback. If the storage location changed during auth,
// drop the old store handle without deleting files. Reopen once migration permits it.
func (a *app) useAccount(acct backend.Account, st *offline.Store, root string, openErr error) {
	a.account = acct
	switch {
	case root != a.activeOfflineRoot():
		a.setOfflineState(nil)
		if !a.offlineMoving {
			a.reopenOffline(backend.Account{}, false)
		}
	case st == nil:
		a.setOfflineState(nil)
		a.noteOfflineOpen(openErr)
	case a.off == nil || a.off.store != st:
		a.setOfflineState(&offlineState{store: st})
		a.noteOfflineDamage(st)
	}
	if st != nil {
		a.offlineOpenErr = nil
	}
	if acct.Resolved() && a.cfg.lastAccount() != acct {
		a.rememberAccount(acct)
	}
	a.unparkOffline()
}

// tooOldProblem asks for an upgrade without comparing Shiki version strings, since development builds report dev.
func tooOldProblem(info backend.ServerInfo) catalogError {
	if info.Instance.Kind == backend.Shiki {
		return locales.Messages.AuthShikiTooOld
	}
	return func(m locales.Messages) string { return m.AuthServerTooOld(info.Version, info.MinVersion) }
}

// localProblem explains why embedded Shiki could not start and what to do; unrecognized causes retain the original error.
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
	// Clear the password from UI state immediately; only this request uses the captured value.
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

// signIn runs sign-in or setup, installs the account and enters the main screen on success, or formats the failure via problem.
func (a *app) signIn(do func(context.Context, backend.Conn) error, problem func(error) catalogError) {
	a.busy, a.authProblem, a.authNotice = true, nil, nil
	s, ctx, info, addr := a.conn, a.sessionCtx, a.info, a.cfg.Server
	dial, keys, location, cur := a.dial, a.keys, a.offlineLocation(), a.offStore()
	checkInstance := a.screen == screenLogin && info.Instance.Kind == backend.Shiki && addr != connect.LocalAddr
	if checkInstance {
		// Expiry keeps the old store for reuse. Leave it detached until both
		// the instance and the signed-in user have been confirmed.
		a.account = backend.Account{}
		a.setOfflineState(nil)
	}
	a.later(func() func() {
		if checkInstance {
			// Login returns a user ID scoped to the instance. A replacement at
			// the same address also needs its own token slot before Login runs.
			fresh, err := dial.Probe(ctx, addr)
			switch {
			case fresh.TooOld:
				return func() { a.busy, a.authProblem = false, tooOldProblem(fresh) }
			case errors.Is(err, backend.ErrSetupRequired):
				return a.connect
			case err != nil:
				return func() { a.busy, a.authProblem = false, connectProblem(err) }
			case fresh.Instance.Kind != backend.Shiki || fresh.Auth != backend.AuthLogin:
				return a.connect
			case fresh.Instance != info.Instance:
				s = a.openSession(dial, keys, addr, fresh)
			}
			info = fresh
		}
		err := do(ctx, s)
		var warn signedIn
		if errors.As(err, &warn) {
			err = nil
		}
		var acct backend.Account
		var local *offline.Store
		var openErr error
		if err == nil {
			acct, local, openErr = openAccount(ctx, s, info.Instance, addr, location, cur)
		}
		return func() {
			changed := info.Instance != a.info.Instance
			a.busy, a.info, a.conn = false, info, s
			if changed || err == nil {
				a.dropSnaps()
				if !acct.Resolved() && (changed || a.cfg.lastAccount().Resolved()) {
					// Forget the old offline fallback even if the replacement
					// rejected the login or the new user could not be identified.
					a.rememberAccount(backend.Account{Instance: info.Instance})
				}
			}
			if err != nil {
				a.authProblem = problem(err)
				return
			}
			a.useAccount(acct, local, location.Root, openErr)
			a.enterMain(false)
			if warn.err != nil {
				m := a.messages()
				a.fail(m.AuthTokenNotSaved(errorDetail(m, warn.err)))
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
	a.forgetAccount()
	if err != nil {
		// The saved token may still be used on the next launch. Warn the user
		// rather than implying that the local token was removed.
		log.Printf("Could not remove the local token at sign-out: %v", err)
		a.authProblem = func(m locales.Messages) string { return m.AuthSignOutTokenKept(errorDetail(m, err)) }
	}
}

// Notification and away timestamps belong to one account, even when
// the next user signs in at the same server address.
func (a *app) rememberAccount(acct backend.Account) {
	// Legacy Suwayomi configurations have a server and timestamps but no
	// recorded user. Resolving that identity is not an account switch.
	if !acct.Resolved() || a.cfg.lastAccount().Resolved() {
		a.cfg.NoticeSince, a.cfg.LeftAt, a.cfg.LeftUser = 0, 0, 0
	}
	a.cfg.Account = &acct
	a.saveConfig()
}

func (a *app) forgetAccount() {
	a.dropSnaps()
	a.account, a.offlineParked = backend.Account{}, parkedOffline{}
	a.setOfflineState(nil)
	a.offlineDamageNoted = weak.Pointer[offline.Store]{}
	retireBookmarkMedia(a.bookmarkGallery)
	a.pruneBookmarkMediaStores()
	a.screen = screenLogin
	a.cfg.OfflineLocked = true
	a.rememberAccount(backend.Account{Instance: a.info.Instance})
}

func (a *app) changeServer() {
	a.resetSession()
	a.offlineParked = parkedOffline{}
	a.clearWidgets()
	// Discard unsubmitted credentials so the next server does not inherit them.
	a.conn, a.account, a.username, a.password = nil, backend.Account{}, "", ""
	a.setOfflineState(nil)
	a.offlineDamageNoted = weak.Pointer[offline.Store]{}
	a.pruneBookmarkMediaStores()
	a.setupToken, a.password2 = "", ""
	a.screen, a.connectAddr = screenConnect, true
	a.dropLocalAddr()
}

// dropLocalAddr removes the embedded Shiki sentinel from the editable address field; it is not a URL.
// Restore the last remote server so the user can switch back without retyping.
func (a *app) dropLocalAddr() {
	if a.server == connect.LocalAddr {
		a.server = a.cfg.LastRemote
		if a.cfg.Server != connect.LocalAddr {
			// If embedded Shiki never started, Server still holds the last remote address.
			a.server = a.cfg.Server
		}
	}
}

// Center the book and form together, with the book on the left.
const (
	formW      = 356
	formGap    = 16 // Gap between the book and form columns.
	formRight  = 28 // Right-side form padding. With the gap, book and form widths, this fills the 860 DIP minimum window width.
	formFooter = 44 // Reserve a strip at the bottom for the language picker.
)

func (a *app) formFrame(title string, subtitle, body func()) {
	a.formStage(func() { formContent(300*time.Millisecond, title, subtitle, body) })
}

// formStage lays out the book beside a form. Content that changes inside it leaves the book in place.
func (a *app) formStage(content func()) {
	c := ui.Current()
	// Edits in the previous form do not count as a response to an error in this one.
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
				style.Cursor(live(func() style.CursorShape {
					_ = c.Preferences()
					if p := kitPrefs(); p.ReduceTransparency || p.HighContrast {
						return style.CursorDefault
					}
					return style.CursorGrab
				})),
			)
			// Scroll only the form on short windows, especially with the four-field setup form. Keep the book still and the submit button reachable.
			// Reserve the language picker's strip outside the scroll area and offset the vertical padding to keep the form centered in the full window.
			ui.Column().Style(style.Width(formGap+formW+formRight), style.Height(style.Fill), style.Padding(0, 0, formFooter, 0), style.NoShrink(true)).Children(func() {
				ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
					form = ui.Column().Style(
						style.MinHeight(func() style.Length { return style.Px(winSize.Get().Height - formFooter) }),
						style.Padding(56, formRight, 56-formFooter, formGap),
					).Children(func() {
						ui.Box().Style(style.Grow(1))
						ui.Column().Style(style.Width(formW), style.NoShrink(true)).Children(content)
						ui.Box().Style(style.Grow(1), style.MinHeight(16))
					})
				})
			})
		})
		if a.hasLanguagePicker() {
			ui.Row().Key("form-language").Style(style.Position(style.Absolute), style.Right(16), style.Bottom(8)).Children(func() { a.formLanguagePicker(style.AnchorBottomEnd) })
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

// formContent stacks the app name, title, optional subtitle and body, rising in one after another from delay.
func formContent(delay time.Duration, title string, subtitle, body func()) {
	formRise(delay, func() {
		ui.Text("Sukimi").Style(style.FontSize(fontTitle), style.FontWeight(style.Bold))
	})
	formRise(delay+60*time.Millisecond, func() {
		ui.Text(title).Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.LineHeight(1.25), style.Margin(20, 0, 6, 0))
	})
	if subtitle != nil {
		formRise(delay+120*time.Millisecond, subtitle)
	}
	formRise(delay+200*time.Millisecond, body)
}

// authFailing reports an unanswered form error, which closes the book and marks the inputs in red.
func (a *app) authFailing() bool {
	return a.authProblem != nil && !a.busy && !a.authEdited
}

// formRise fades a form section in from below; delay staggers the sections.
func formRise(delay time.Duration, body func()) {
	frames := []ui.Keyframe{{At: 0, Value: 0}}
	if delay > 0 {
		frames = append(frames, ui.Keyframe{At: delay, Value: 0})
	}
	k := ui.Keyframes(append(frames, ui.Keyframe{At: delay + 800*time.Millisecond, Value: 1, Ease: bookRise}))
	ui.Column().Style(
		ui.LivePose(func() style.Transform { return style.Transform{Y: 14 * (1 - k.Get())} }),
		ui.LiveOpacity(k),
	).Children(body)
}

// formLanguagePicker is muted text that gains a background on hover, for the language beside a page's real actions.
// at is where its menu opens.
func (a *app) formLanguagePicker(at style.Anchor) {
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
		turn := float32(0)
		if at == style.AnchorBottomEnd {
			turn = 180 // The menu opens upward.
		}
		ui.Icon(iconChevronDown).Style(style.Width(10), style.Height(10), style.NoShrink(true), style.Rotate(turn), style.TextColor(ink))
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
	a.choiceMenu("display-language", b, at, label, popSource{hovered: &hovBool, glyph: glyph}, items)
}

func (a *app) formInput(label, hint string, input func() ui.Element) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	f := ui.Field(label, func() {
		// Reserve a 1.5 DIP border to avoid a layout shift on focus. Use red on failure until the user edits the input,
		// and tk.Border in high-contrast mode when idle.
		input().Label(label).OnChange(act(func() { a.authEdited = true })).Style(
			style.Height(48), style.Padding(0, 20), style.Radius(24), style.FontSize(fontBody),
			style.Background(fillColor(t)), style.BorderWidth(1.5),
			style.BorderColor(live(func() style.Color {
				if a.authFailing() {
					return errText(t)
				}
				if tk.HighContrast {
					return tk.Border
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
	// Reserve one line for status text so the button does not shift when an error appears.
	// Switch between RoleAlert and RoleStatus because MyGo's Element.Role is static.
	ui.Column().Style(style.MinHeight(20), style.Margin(10, 0, 0, 0)).Children(func() {
		ui.DynamicOn(live(func() bool {
			_, problem := a.authMessage(m)
			return problem
		}), func(problem bool) {
			role := ui.RoleStatus
			ink := t.TextMuted
			if problem {
				role = ui.RoleAlert
				ink = errText(t)
			}
			ui.Text(live(func() string {
				msg, p := a.authMessage(m)
				if p != problem {
					return ""
				}
				return msg
			})).Role(role).Style(
				style.FontSize(fontBody), style.LineHeight(1.5), style.MinHeight(20), style.TextColor(ink),
			)
		})
	})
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
			// The button already exposes busyLabel; mark the inline spinner decorative to avoid duplicate announcements.
			spinner().Role(ui.RoleNone).Style(style.Width(16), style.Height(16))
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

// connectWelcome reports whether the connection screen shows the welcome step. Without a local data directory
// (for example, in demo mode or when the user directory cannot be found) embedded Shiki cannot run, so only the address form remains.
func (a *app) connectWelcome() bool {
	return !a.connectAddr && a.dial.LocalDir() != ""
}

// showConnectStep switches between the welcome step and the address form. A message about one does not apply to the other.
func (a *app) showConnectStep(addr bool) {
	if !a.busy {
		a.connectAddr, a.connectSwitched, a.authProblem, a.authNotice = addr, true, nil, nil
	}
}

// connectView offers this computer first and keeps the server address on a second step.
func (a *app) connectView() {
	a.formStage(func() {
		ui.DynamicOn(live(a.connectWelcome), func(welcome bool) {
			// Only a switch the user made moves focus and skips the opening delay: the opening screen leaves focus alone.
			delay, switched := 300*time.Millisecond, a.connectSwitched
			if switched {
				delay = 0
			}
			a.connectSwitched, a.authEdited = false, false
			if welcome {
				a.welcomeStep(delay, switched)
			} else {
				a.addressStep(delay, switched)
			}
		})
	})
}

func (a *app) welcomeStep(delay time.Duration, focus bool) {
	m := locales.In(ui.Current().Locale())
	busy := live(func() bool { return a.busy })
	formContent(delay, m.AuthWelcomeTitle(), nil, func() {
		a.formSubmit(m.AuthRunLocal(), m.AuthLocalStarting(), func() {
			a.server = connect.LocalAddr
			a.submitConnect()
		})
		b := formSecondary("use-server", m.AuthUseServer(), busy, func() { a.showConnectStep(true) })
		if focus {
			b.AutoFocus(ui.FocusOptions{PreventScroll: true})
		}
	})
}

func (a *app) addressStep(delay time.Duration, focus bool) {
	m := locales.In(ui.Current().Locale())
	serverSig := bridge(&a.server)
	busy := live(func() bool { return a.busy })
	formContent(delay, m.AuthConnectTitle(), func() { formHint(m.AuthConnectHint()) }, func() {
		a.formInput(m.AuthServerAddress(), m.AuthServerAddressHint(), func() ui.Element {
			in := ui.TextInput(serverSig).Placeholder("https://suwayomi.example.com").OnSubmit(act(a.submitConnect)).Key("server").Disabled(busy)
			if focus {
				in.AutoFocus(ui.FocusOptions{PreventScroll: true})
			}
			return in
		})
		a.formSubmit(m.AuthConnect(), m.AuthConnecting(), a.submitConnect)
		ui.Show(live(func() bool { return a.dial.LocalDir() != "" }), func() {
			formLink("connect-back", m.SettingsActionBack(), busy, func() { a.showConnectStep(false) })
		})
	})
}

// formHint is the muted sentence under a form title.
func formHint(text string) {
	ui.Text(text).Style(style.FontSize(fontBody), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted))
}

// formSecondary matches formSubmit in size and carries only a light fill, for an alternative that must stay easy to find.
func formSecondary(key, label string, off func() bool, do func()) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	tk := kitTokens()
	border := style.Transparent
	if tk.HighContrast {
		border = tk.Border
	}
	b := ui.ButtonBase().Key(key).Label(label).Disabled(off).Style(
		style.Height(48), style.Margin(12, 0, 0, 0), style.Radius(24),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(fillColor(t)), style.BorderWidth(1.5), style.BorderColor(border),
		style.Hover(style.Background(style.Palette.Text.Alpha(0.14))),
		style.Disabled(style.Opacity(0.5)),
	)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true))
	})
	return b.OnClick(act(do))
}

// formLink renders a secondary action beneath the form.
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

// stopLocal stops embedded Shiki and allows up to ten seconds for in-flight requests to finish.
func stopLocal(d *connect.Dialer) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.StopLocal(ctx); err != nil {
		log.Printf("Embedded Shiki did not shut down cleanly: %v", err)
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
			// Disabling the field drops focus. After a failed Enter submission, return focus so the user can retype without clicking.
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

// setupView creates the first administrator on a Shiki server with no accounts.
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
