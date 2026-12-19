package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

// fakeTrackerLogins wraps a real connection with fake tracker sign-in. Tests do not contact real AniList or Bangumi.
type fakeTrackerLogins struct {
	backend.Conn
	mu       sync.Mutex
	trackers []backend.Tracker
	got      []string      // The received callback URL or token.
	hold     chan struct{} // When non-nil, the sign-in request waits for the channel to close before returning.
}

func (f *fakeTrackerLogins) Trackers(context.Context) ([]backend.Tracker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.trackers), nil
}

func (f *fakeTrackerLogins) set(id int, in bool) {
	for i := range f.trackers {
		if f.trackers[i].ID == id {
			f.trackers[i].LoggedIn, f.trackers[i].TokenExpired = in, false
		}
	}
}

func (f *fakeTrackerLogins) LoginTracker(_ context.Context, id int, callbackURL, token string) error {
	// The server processes the received request even after the client abandons it.
	if f.hold != nil {
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, callbackURL+token)
	// Some sites echo tokens or authorization codes in error responses.
	if token == "wrong-secret" {
		return fmt.Errorf("token %s rejected", token)
	}
	if token == "rate-limited-token" {
		return &backend.ServerError{Kind: backend.ErrRejected, Detail: "rate limited: " + token, Err: errors.New("synthetic HTTP 400")}
	}
	if strings.Contains(callbackURL, "code=leaky-code") {
		return errors.New("code leaky-code expired")
	}
	f.set(id, true)
	return nil
}

func (f *fakeTrackerLogins) LogoutTracker(_ context.Context, id int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set(id, false)
	return nil
}

func (f *fakeTrackerLogins) received() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
}

// Sign in and out of trackers in Settings, covering pasted tokens, local callbacks, and token-only sites.
func TestTrackerLogin(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	callback := "http://127.0.0.1:" + freePort(t) + "/tracker/bangumi"
	f := &fakeTrackerLogins{Conn: h.a.conn, trackers: []backend.Tracker{
		{ID: 1, Name: "AniList", AuthURL: "https://anilist.example/oauth/authorize?client_id=1&response_type=token"},
		{ID: 2, Name: "Bangumi", AuthURL: "https://bangumi.example/oauth/authorize?client_id=2&redirect_uri=" + url.QueryEscape(callback)},
		{ID: 3, Name: "MangaUpdates"},
		{ID: 4, Name: "Kitsu", LoggedIn: true},
	}}
	h.a.conn, h.a.tracking = f, nil
	h.openSettings(zh.SettingsTabTracking())
	h.until("site list", func() bool { return h.tt.HasText(zh.SettingsTrackingStatus("Kitsu", zh.SettingsTrackingLoggedIn())) })
	if h.tt.HasText(zh.SettingsTrackingHint()) {
		t.Fatal("The UI should not direct the user to the web client when desktop sign-in is available")
	}

	// AniList: open the sign-in page and paste the token provided by the site.
	h.click(zh.TrackingLoginTo("AniList"))
	h.until("Sign-in page handed to the browser", func() bool { return slices.Contains(h.tt.OpenedURLs(), f.trackers[0].AuthURL) })
	h.until("paste token", func() bool { return h.tt.HasText(zh.TrackingLoginPasteHint("AniList")) })
	h.typeInto(zh.TrackingLoginToken("AniList"), "wrong-secret")
	h.tt.Key(0, ui.KeyEnter)
	h.until("sign-in not successful", func() bool {
		return h.a.trackerLogin != nil && h.a.trackerLogin.problem != nil && !h.a.trackerLogin.busy
	})
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, "wrong-secret") {
			t.Fatalf("Error exposed a token: %q", s)
		}
	}
	if h.a.trackerLogin.token != "" {
		t.Fatal("The token should be cleared after submission")
	}
	h.typeInto(zh.TrackingLoginToken("AniList"), "anilist-token")
	h.tt.Key(0, ui.KeyEnter)
	h.until("AniList signed in", func() bool {
		return h.a.trackerLogin == nil && h.tt.HasText(zh.SettingsTrackingStatus("AniList", zh.SettingsTrackingLoggedIn()))
	})

	// Bangumi: listen locally for the site's callback. The login URL sent to the browser has random state; accept only a callback carrying that state.
	login := func() string {
		t.Helper()
		h.click(zh.TrackingLoginTo("Bangumi"))
		h.until("callback received", func() bool { return h.tt.HasText(zh.TrackingLoginWaiting("Bangumi")) })
		urls := h.tt.OpenedURLs()
		u, err := url.Parse(urls[len(urls)-1])
		if err != nil || u.Host != "bangumi.example" || u.Query().Get("client_id") != "2" || u.Query().Get("state") == "" {
			t.Fatalf("Unexpected sign-in page handed to the browser: %q", urls[len(urls)-1])
		}
		return u.Query().Get("state")
	}
	hit := func(query string) int {
		t.Helper()
		resp, err := http.Get(callback + query)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	state := login()
	// A code sent early by another page without this attempt's state is ignored; keep waiting.
	if code := hit("?code=evil-code"); code != http.StatusBadRequest {
		t.Fatalf("Callback without state should be rejected: %d", code)
	}
	h.settle()
	if h.a.trackerLogin == nil || !h.a.trackerLogin.listening || len(f.received()) != 2 {
		t.Fatal("Callback without state should not be sent to the server")
	}
	hit("?code=leaky-code&state=" + state)
	h.until("authorization code expired", func() bool { return h.a.trackerLogin != nil && h.a.trackerLogin.problem != nil })
	for _, s := range h.tt.Texts() {
		if strings.Contains(s, "leaky-code") {
			t.Fatalf("Error exposed the authorization code: %q", s)
		}
	}
	h.click(zh.CommonCancel())

	// Cancel and retry while waiting. Release the port immediately so the next attempt does not report it in use.
	login()
	h.click(zh.CommonCancel())
	state = login()
	if h.a.trackerLogin.problem != nil {
		t.Fatalf("Signing in again after canceling should not fail: %s", h.a.trackerLogin.problem(zh))
	}
	hit("?code=bangumi-code&state=" + state)
	h.until("Bangumi signed in", func() bool {
		return h.a.trackerLogin == nil && h.tt.HasText(zh.SettingsTrackingStatus("Bangumi", zh.SettingsTrackingLoggedIn()))
	})
	if got := f.received(); !slices.Contains(got, callback+"?code=bangumi-code&state="+state) {
		t.Fatalf("The callback address was not sent to the server: %q", got)
	}
	if _, err := http.Get(callback + "?code=again&state=" + state); err == nil {
		t.Fatal("The local listener should close after receiving the callback")
	}

	// The site denied authorization.
	h.click(zh.TrackingLogoutOf("Bangumi"))
	h.until("Bangumi signed out", func() bool {
		return h.tt.HasText(zh.SettingsTrackingStatus("Bangumi", zh.TrackingLoggedOut()))
	})
	state = login()
	hit("?error=access_denied&state=" + state)
	h.until("Tracker authorization notice", func() bool { return h.tt.HasText(zh.TrackingLoginDenied()) })
	h.click(zh.CommonCancel())
	h.until("collapse", func() bool { return h.a.trackerLogin == nil })

	// If the server has no registered app, only allow token paste and do not open the browser.
	opened := len(h.tt.OpenedURLs())
	h.click(zh.TrackingLoginTo("MangaUpdates"))
	h.until("only token input available", func() bool { return h.tt.HasText(zh.TrackingLoginNoApp("MangaUpdates")) })
	if len(h.tt.OpenedURLs()) != opened {
		t.Fatal("The browser should not open without a sign-in page")
	}
	h.click(zh.CommonCancel())

	h.click(zh.TrackingLogoutOf("Kitsu"))
	h.until("Kitsu signed out", func() bool {
		return h.tt.HasText(zh.SettingsTrackingStatus("Kitsu", zh.TrackingLoggedOut()))
	})
}

// If the local port is in use, explain it and still allow token paste.
func TestTrackerLoginFailureFollowsLanguageWithoutSecrets(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	f := &fakeTrackerLogins{Conn: h.a.conn, trackers: []backend.Tracker{{ID: 3, Name: "MangaUpdates"}}}
	h.a.conn, h.a.tracking = f, nil
	h.openSettings(zh.SettingsTabTracking())
	h.until("services loaded", func() bool { return h.tt.HasText(zh.TrackingLoginTo("MangaUpdates")) })
	h.click(zh.TrackingLoginTo("MangaUpdates"))
	h.until("paste token", func() bool { return h.tt.HasText(zh.TrackingLoginNoApp("MangaUpdates")) })
	h.typeInto(zh.TrackingLoginToken("MangaUpdates"), "rate-limited-token")
	h.tt.Key(0, ui.KeyEnter)
	zhFailure := "登录未成功：服务端不接受这个请求：rate limited: ***"
	enFailure := "Couldn't sign in: The server refused the request: rate limited: ***"
	h.until("localized redacted result", func() bool { return h.tt.HasText(zhFailure) })
	h.tt.SetLocale("en")
	h.until("same error redisplayed in English", func() bool { return h.tt.HasText(enFailure) })
	if h.tt.HasText(zhFailure) {
		t.Fatal("sign-in error still uses the old locale")
	}
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, "rate-limited-token") {
			t.Fatalf("sign-in error exposed the submitted token: %q", text)
		}
	}
}

func TestTrackerLoginPortBusy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	f := &fakeTrackerLogins{Conn: h.a.conn, trackers: []backend.Tracker{{ID: 2, Name: "Bangumi",
		AuthURL: "https://bangumi.example/oauth/authorize?redirect_uri=" + url.QueryEscape("http://127.0.0.1:"+port+"/cb")}}}
	h.a.conn, h.a.tracking = f, nil
	h.openSettings(zh.SettingsTabTracking())
	h.until("Tracking services loaded", func() bool { return h.tt.HasText(zh.TrackingLoginTo("Bangumi")) })
	h.click(zh.TrackingLoginTo("Bangumi"))
	h.until("port in use", func() bool { return h.tt.HasText(zh.TrackingLoginPortBusy(port)) })
	h.typeInto(zh.TrackingLoginToken("Bangumi"), "bgm-token")
	h.tt.Key(0, ui.KeyEnter)
	h.until("sign in with a token", func() bool { return slices.Contains(f.received(), "bgm-token") && h.a.trackerLogin == nil })
	if h.tt.HasText(zh.TrackingLoginPortBusy(port)) {
		t.Fatal("The sheet should close after signing in")
	}
}

// If the panel closes before pasted-token sign-in returns, the server may have succeeded. Refresh the list on return instead of showing signed out.
func TestTrackerLoginCancelledWhileSubmitting(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	f := &fakeTrackerLogins{Conn: h.a.conn, hold: make(chan struct{}),
		trackers: []backend.Tracker{{ID: 3, Name: "MangaUpdates"}}}
	h.a.conn, h.a.tracking = f, nil
	h.openSettings(zh.SettingsTabTracking())
	h.until("Tracking services loaded", func() bool { return h.tt.HasText(zh.TrackingLoginTo("MangaUpdates")) })
	h.click(zh.TrackingLoginTo("MangaUpdates"))
	h.typeInto(zh.TrackingLoginToken("MangaUpdates"), "slow-token")
	h.tt.Key(0, ui.KeyEnter)
	h.until("request sent", func() bool { return h.a.trackerLogin != nil && h.a.trackerLogin.busy })
	l := h.a.trackerLogin
	h.a.closeTrackerLogin()
	if l.ctx.Err() == nil {
		t.Fatal("Closing the sheet should cancel this sign-in request")
	}
	close(f.hold)
	h.until("Sign-in shown after reload", func() bool {
		return h.tt.HasText(zh.SettingsTrackingStatus("MangaUpdates", zh.SettingsTrackingLoggedIn()))
	})
}

// Switching from callback sign-in to a pasted token immediately closes the listener and does not forward late callbacks. The two routes are mutually exclusive.
func TestTrackerLoginTokenWhileWaiting(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	callback := "http://127.0.0.1:" + freePort(t) + "/cb"
	f := &fakeTrackerLogins{Conn: h.a.conn, trackers: []backend.Tracker{{ID: 2, Name: "Bangumi",
		AuthURL: "https://bangumi.example/oauth/authorize?redirect_uri=" + url.QueryEscape(callback)}}}
	h.a.conn, h.a.tracking = f, nil
	h.openSettings(zh.SettingsTabTracking())
	h.until("Tracking services loaded", func() bool { return h.tt.HasText(zh.TrackingLoginTo("Bangumi")) })
	h.click(zh.TrackingLoginTo("Bangumi"))
	h.until("callback received", func() bool { return h.tt.HasText(zh.TrackingLoginWaiting("Bangumi")) })
	urls := h.tt.OpenedURLs()
	u, _ := url.Parse(urls[len(urls)-1])
	state := u.Query().Get("state")
	h.typeInto(zh.TrackingLoginToken("Bangumi"), "bgm-token")
	h.tt.Key(0, ui.KeyEnter)
	if _, err := http.Get(callback + "?code=late&state=" + state); err == nil {
		t.Fatal("Switching to direct token entry should close the local listener")
	}
	h.until("sign in with a token", func() bool { return h.a.trackerLogin == nil })
	if got := f.received(); !slices.Equal(got, []string{"bgm-token"}) {
		t.Fatalf("Unexpected value sent to the server: %q", got)
	}
}

// Callback HTML <html lang> must match the catalog language of the page text, even when the OS locale is unsupported (e.g. ja-JP).
func TestTrackerLoginCallbackLangMatchesCatalog(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.shell.locale = func() string { return "ja-JP" }
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	callback := "http://127.0.0.1:" + freePort(t) + "/cb"
	f := &fakeTrackerLogins{Conn: h.a.conn, trackers: []backend.Tracker{{ID: 2, Name: "Bangumi",
		AuthURL: "https://bangumi.example/oauth/authorize?redirect_uri=" + url.QueryEscape(callback)}}}
	h.a.conn, h.a.tracking = f, nil
	h.openSettings(zh.SettingsTabTracking())
	h.until("Tracking services loaded", func() bool { return h.tt.HasText(zh.TrackingLoginTo("Bangumi")) })
	h.click(zh.TrackingLoginTo("Bangumi"))
	h.until("callback waiting", func() bool { return h.tt.HasText(zh.TrackingLoginWaiting("Bangumi")) })
	urls := h.tt.OpenedURLs()
	u, err := url.Parse(urls[len(urls)-1])
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(callback + "?code=ok&state=" + u.Query().Get("state"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	html := string(body)
	if !strings.Contains(html, `<html lang="zh-Hans">`) {
		t.Fatalf("expected callback HTML lang to match fallback catalog zh-Hans, got: %s", html)
	}
	if !strings.Contains(html, zh.TrackingLoginReturnPage()) {
		t.Fatalf("expected callback HTML body to contain zh-Hans return page text, got: %s", html)
	}
	h.until("signed in", func() bool { return h.a.trackerLogin == nil })
}
