package main

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/oauthcb"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// trackerLoginWait 是等网站把用户送回来的上限，过了就关掉本机监听。
const trackerLoginWait = 10 * time.Minute

// trackerLogin 是正在登录的一个追踪网站：能收回调时在本机监听，另外总能贴令牌。
// 令牌发出即清，收起时也清；回调地址带授权码，只在后台交给服务端。
type trackerLogin struct {
	tracker   int
	name      string
	listening bool // 本机在等网站送回来
	noApp     bool // 服务端没在这个网站注册应用，只能贴令牌
	token     string
	busy      bool
	problem   catalogError
	// ctx 管这次登录发出的请求（等回调、交令牌），收起即取消
	ctx      context.Context
	cancel   context.CancelFunc
	waiter   *oauthcb.Waiter    // 收起时当场关，马上能再登录
	stopWait context.CancelFunc // 停止等回调
}

func (l *trackerLogin) close() {
	l.cancel()
	if l.waiter != nil {
		l.waiter.Close()
	}
	l.token = ""
}

func (a *app) closeTrackerLogin() {
	if l := a.trackerLogin; l != nil {
		l.close()
		a.trackerLogin = nil
	}
}

// startTrackerLogin 打开网站的登录页；登录页把用户送回本机的，在回环地址上等它。
func (a *app) startTrackerLogin(openURL func(string), k backend.Tracker) {
	if _, ok := a.conn.(backend.TrackerLogins); !ok {
		return
	}
	a.closeTrackerLogin()
	l := &trackerLogin{tracker: k.ID, name: k.Name, noApp: k.AuthURL == ""}
	l.ctx, l.cancel = context.WithCancel(a.sessionCtx)
	a.trackerLogin = l
	if l.noApp {
		return
	}
	open := k.AuthURL
	if redirect := oauthcb.Redirect(k.AuthURL); redirect != nil {
		w, withState, err := oauthcb.Listen(k.AuthURL, a.messages().TrackingLoginReturnPage())
		if err != nil {
			port := redirect.Port()
			l.problem = func(m locales.Messages) string { return m.TrackingLoginPortBusy(port) }
			return
		}
		open = withState
		ctx, cancel := context.WithTimeout(l.ctx, trackerLoginWait)
		l.listening, l.waiter, l.stopWait = true, w, cancel
		a.later(func() func() {
			cb, err := w.Wait(ctx)
			return func() {
				cancel()
				if a.trackerLogin != l || !l.listening {
					return // 已收起或改贴令牌：送回来的不用
				}
				l.listening = false
				if err != nil {
					a.trackerLoginDone(l, err, "")
					return
				}
				a.exchangeTrackerLogin(l, cb, "")
			}
		})
	}
	if err := openMangaURL(open, openURL); err != nil {
		l.problem = catalogError(locales.Messages.TrackingLoginBadURL)
		l.stopListening() // 还能贴令牌
	}
}

// stopListening 关掉本机监听，不再收网站送回来的。
func (l *trackerLogin) stopListening() {
	if l.waiter != nil {
		l.stopWait()
		l.waiter.Close()
	}
	l.listening = false
}

// submitTrackerToken 用贴的令牌登录：先关掉本机监听，两种登录不同时进行。
func (a *app) submitTrackerToken() {
	l := a.trackerLogin
	if l == nil || l.busy || l.token == "" {
		return
	}
	token := l.token
	l.token = ""
	l.stopListening()
	a.exchangeTrackerLogin(l, "", token)
}

// exchangeTrackerLogin 把回调地址或令牌交给服务端。只在界面线程上调用，busy 让两种登录互斥：
// 同时交两份不同账号的凭据，后回来的那份决定服务端登的是谁。
func (a *app) exchangeTrackerLogin(l *trackerLogin, callbackURL, token string) {
	logins, ok := a.conn.(backend.TrackerLogins)
	if !ok || l.busy {
		return
	}
	l.busy, l.problem = true, nil
	ctx := l.ctx
	a.later(func() func() {
		err := logins.LoginTracker(ctx, l.tracker, callbackURL, token)
		text := loginErrorText(a.messages(), err, callbackURL, callbackCode(callbackURL), token)
		callbackURL, token = "", ""
		return func() {
			l.busy = false
			if a.trackerLogin == l {
				a.trackerLoginDone(l, err, text)
			} else {
				a.abandonedLogin(err)
			}
		}
	})
}

// loginErrorText 是登录失败的原因，抹掉其中的凭据（网站或服务端可能回显）。
func loginErrorText(m locales.Messages, err error, secrets ...string) string {
	if err == nil {
		return ""
	}
	return maskSecrets(errorDetail(m, err), secrets)
}

// callbackCode 是回调地址里的授权码，报错可能只带它不带整个地址。
func callbackCode(cb string) string {
	u, err := url.Parse(cb)
	if err != nil {
		return ""
	}
	return u.Query().Get("code")
}

// abandonedLogin 收尾已收起的那次登录：取消可能晚于服务端登录成功，
// 只要不是确定没登上，就重读网站列表，以服务端为准。
func (a *app) abandonedLogin(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		a.loadTrackers()
	}
}

func (a *app) trackerLoginDone(l *trackerLogin, err error, text string) {
	switch {
	case err == nil:
		a.closeTrackerLogin()
		a.loadTrackers()
		a.say(a.messages().TrackingLoginDone(l.name))
	case errors.Is(err, context.Canceled):
	case errors.Is(err, context.DeadlineExceeded):
		l.problem = locales.Messages.TrackingLoginTimedOut
	case errors.Is(err, oauthcb.ErrDenied):
		l.problem = locales.Messages.TrackingLoginDenied
	default:
		l.problem = func(m locales.Messages) string { return m.TrackingLoginFailed(text) }
	}
}

func (a *app) logoutTracker(k backend.Tracker) {
	logins, ok := a.conn.(backend.TrackerLogins)
	t := a.trackingData()
	if !ok || t.loggingOut != 0 {
		return
	}
	t.loggingOut = k.ID
	ctx, name := a.sessionCtx, k.Name
	a.later(func() func() {
		err := logins.LogoutTracker(ctx, k.ID)
		return func() {
			t.loggingOut = 0
			if err != nil {
				m := a.messages()
				a.fail(m.TrackingLogoutFailed(name, errorDetail(m, err)))
				return
			}
			a.loadTrackers()
		}
	})
}

// trackerLoginPanel 画在正在登录的网站那行下面。
func (a *app) trackerLoginPanel(l *trackerLogin) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Column().Style(s.Gap(10), s.Padding(8, 0, 2, 0)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Show(live(func() bool { return l.listening || l.busy }), func() {
				spinner().Style(s.Width(14), s.Height(14))
			})
			ui.Text(live(func() string {
				switch {
				case l.noApp:
					return m.TrackingLoginNoApp(l.name)
				case l.listening:
					return m.TrackingLoginWaiting(l.name)
				}
				return m.TrackingLoginPasteHint(l.name)
			})).Style(s.FontSize(fontSmall), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
		})
		ui.DynamicOn(live(func() string {
			if l.problem == nil {
				return ""
			}
			return l.problem(m)
		}), func(msg string) {
			if msg != "" {
				problemLine(msg, nil)
			}
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			row, in := kitTextInput(&l.token, kitInputOpts{
				Size: sizeSM, Label: m.TrackingLoginToken(l.name),
				Placeholder: m.TrackingLoginTokenPlaceholder(), Password: true,
				DisabledFn: live(func() bool { return l.busy }),
			})
			row.Style(s.Grow(1))
			in.OnSubmit(act(a.submitTrackerToken)).OnShortcut(0, ui.KeyEscape, act(a.closeTrackerLogin))
			softButton(m.CommonCancel()).OnClick(act(a.closeTrackerLogin))
			settingsSolidButtonLive("tracker-login-submit", func() string { return m.TrackingLoginSubmit() },
				live(func() bool { return l.busy || l.token == "" }), a.submitTrackerToken)
		})
	})
}
