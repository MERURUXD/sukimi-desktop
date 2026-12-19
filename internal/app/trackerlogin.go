package app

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

// trackerLoginWait caps the wait for the browser redirect; the loopback listener closes when it expires.
const trackerLoginWait = 10 * time.Minute

// trackerLogin holds one sign-in attempt. It offers pasted-token sign-in and listens locally when callbacks are possible.
// Clear the token on submission or dismissal. Send the callback URL (which contains a code) in the background.
type trackerLogin struct {
	tracker      int
	name         string
	listening    bool // Waiting for the tracker to redirect the browser to this device.
	noApp        bool // The server has no app registered with this tracker; use a pasted token.
	token        string
	busy         bool
	problem      catalogError
	tokenProblem bool
	// ctx covers this attempt's callback wait and sign-in requests and is canceled on dismissal.
	ctx      context.Context
	cancel   context.CancelFunc
	waiter   *oauthcb.Waiter    // Close immediately on dismissal so a new attempt can listen again.
	stopWait context.CancelFunc // Cancel just the callback wait, not the entire sign-in attempt.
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

// startTrackerLogin opens the tracker's sign-in page and listens on loopback if the redirect points back to this device.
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
					return // The attempt was dismissed or switched to token entry; ignore the callback.
				}
				l.listening = false
				if err != nil {
					a.trackerLoginDone(l, err, trackerLoginFailure(err), false)
					return
				}
				a.exchangeTrackerLogin(l, cb, "")
			}
		})
	}
	if err := openMangaURL(open, openURL); err != nil {
		l.problem = catalogError(locales.Messages.TrackingLoginBadURL)
		l.stopListening() // Pasted-token sign-in is still available.
	}
}

func (l *trackerLogin) stopListening() {
	if l.waiter != nil {
		l.stopWait()
		l.waiter.Close()
	}
	l.listening = false
}

// submitTrackerToken closes the listener before sending the token so it cannot also send a callback in this attempt.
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

// exchangeTrackerLogin sends the callback URL or token in the background. Call on the UI thread; busy prevents overlap within this attempt.
// Otherwise, of two exchanges for different accounts, the one the server finishes last would determine the tracker login.
func (a *app) exchangeTrackerLogin(l *trackerLogin, callbackURL, token string) {
	logins, ok := a.conn.(backend.TrackerLogins)
	if !ok || l.busy {
		return
	}
	l.busy, l.problem, l.tokenProblem = true, nil, false
	fromToken := token != ""
	ctx := l.ctx
	a.later(func() func() {
		err := logins.LoginTracker(ctx, l.tracker, callbackURL, token)
		failed := trackerLoginFailure(err, callbackURL, callbackCode(callbackURL), token)
		callbackURL, token = "", ""
		return func() {
			l.busy = false
			if a.trackerLogin == l {
				a.trackerLoginDone(l, err, failed, fromToken)
			} else {
				a.abandonedLogin(err)
			}
		}
	})
}

// Keep only redacted details so the sign-in error can follow locale changes
// without storing credentials or the original server response.
func trackerLoginFailure(err error, secrets ...string) catalogError {
	if err == nil {
		return nil
	}
	details := make(map[string]string)
	for _, lang := range locales.Catalog.Languages() {
		details[lang] = maskSecrets(errorDetail(locales.In(lang), err), secrets)
	}
	return func(m locales.Messages) string { return m.TrackingLoginFailed(details[m.CatalogLanguage()]) }
}

// callbackCode extracts the code, which an error might echo without the rest of the callback URL.
func callbackCode(cb string) string {
	u, err := url.Parse(cb)
	if err != nil {
		return ""
	}
	return u.Query().Get("code")
}

// abandonedLogin handles completion after dismissal. Cancellation can arrive after the server has accepted the sign-in.
// On success or cancellation, reload the tracker list instead of assuming the sign-in did not happen.
func (a *app) abandonedLogin(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		a.loadTrackers()
	}
}

func (a *app) trackerLoginDone(l *trackerLogin, err error, failed catalogError, fromToken bool) {
	switch {
	case err == nil:
		a.closeTrackerLogin()
		a.loadTrackers()
		a.say(a.messages().TrackingLoginDone(l.name))
	case errors.Is(err, context.Canceled):
	case errors.Is(err, context.DeadlineExceeded):
		l.problem, l.tokenProblem = locales.Messages.TrackingLoginTimedOut, false
	case errors.Is(err, oauthcb.ErrDenied):
		l.problem, l.tokenProblem = locales.Messages.TrackingLoginDenied, false
	default:
		l.problem, l.tokenProblem = failed, fromToken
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

// trackerLoginPanel appears below the row for the tracker being signed in to.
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
		var (
			errEl ui.Element
			in    *ui.TextInputElement
		)
		ui.DynamicOn(live(func() string {
			if l.problem == nil {
				return ""
			}
			return l.problem(m)
		}), func(msg string) {
			if msg != "" {
				errEl = problemLine(msg, nil)
				if in != nil {
					in.ErrorMessage(errEl)
				}
			}
		})
		ui.Row().Style(s.Gap(8), s.Align(s.End)).Children(func() {
			field, input := kitFormField(m.TrackingLoginToken(l.name), &l.token, kitFieldOpts{
				Input: kitInputOpts{
					Size: sizeSM, Placeholder: m.TrackingLoginTokenPlaceholder(), Password: true,
					DisabledFn: live(func() bool { return l.busy }),
					InvalidFn:  live(func() bool { return l.problem != nil && l.tokenProblem }),
					ErrorEl:    errEl,
				},
			})
			field.Style(s.Grow(1))
			in = input
			in.OnChange(act(func() { l.tokenProblem = false }))
			in.OnSubmit(act(a.submitTrackerToken)).OnShortcut(0, ui.KeyEscape, act(a.closeTrackerLogin))
			softButton(m.CommonCancel()).OnClick(act(a.closeTrackerLogin))
			settingsSolidButtonLive("tracker-login-submit", func() string { return m.TrackingLoginSubmit() },
				live(func() bool { return l.busy || l.token == "" }), a.submitTrackerToken)
		})
	})
}
