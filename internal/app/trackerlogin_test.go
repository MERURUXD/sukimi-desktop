package app

import (
	"context"
	"errors"
	"fmt"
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

// fakeTrackerLogins 在真连接外面套一层假的追踪网站登录：测试不碰真的 AniList、Bangumi。
type fakeTrackerLogins struct {
	backend.Conn
	mu       sync.Mutex
	trackers []backend.Tracker
	got      []string      // 收到的回调地址或令牌
	hold     chan struct{} // 非空时登录请求等它关上才回（模拟慢）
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
	// 服务端收到就办，不管客户端是否已放弃
	if f.hold != nil {
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, callbackURL+token)
	// 有的网站会把收到的令牌、授权码写进报错
	if token == "wrong-secret" {
		return fmt.Errorf("token %s rejected", token)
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

// 在设置里登录、退出追踪网站：贴令牌、本机收回调、只能贴令牌的，退出登录。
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

	// AniList：打开登录页，贴网页给出的令牌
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

	// Bangumi：在本机等网站送回来。交给浏览器的登录页带随机 state，只认带回它的回调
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
	// 别的网页抢先送来的授权码不带这次的 state：不算数，接着等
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

	// 等着时取消再登录：端口当场让出来，不说被占用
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

	// 网站拒绝授权
	h.click(zh.TrackingLogoutOf("Bangumi"))
	h.until("Bangumi signed out", func() bool {
		return h.tt.HasText(zh.SettingsTrackingStatus("Bangumi", zh.TrackingLoggedOut()))
	})
	state = login()
	hit("?error=access_denied&state=" + state)
	h.until("Tracker authorization notice", func() bool { return h.tt.HasText(zh.TrackingLoginDenied()) })
	h.click(zh.CommonCancel())
	h.until("collapse", func() bool { return h.a.trackerLogin == nil })

	// 服务端没注册应用的，只能贴令牌，不开浏览器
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

// 本机端口被占用：说清楚，仍能贴令牌。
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

// 贴了令牌、请求还没回就收起：服务端可能已登上，回来后重读列表，不显示成未登录。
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

// 等回调时改贴令牌：本机监听当场关，送回来的不再交给服务端，两种登录不同时进行。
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
