package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type rejectedKoSyncBackend struct{ *fakeSyncSettingsBackend }

func (rejectedKoSyncBackend) ConnectKoSync(context.Context, backend.DownloadSettingsAccess, backend.KoSyncCredentials) (backend.KoSyncConnectResult, error) {
	return backend.KoSyncConnectResult{}, nil
}

func TestKOReaderRejectionAndSyncStatusUseCurrentLanguage(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	_, fake := syncControllerFixture()
	fake.lastSync = &backend.SyncStatus{
		State: backend.SyncStateError, StartDate: time.Now(),
	}
	h.a.syncBackend = rejectedKoSyncBackend{fake}
	h.tt = newTester(h.a.syncSettingsView)
	h.tt.SetLocale("en")
	h.until("同步失败状态", func() bool {
		return h.tt.HasText("Last sync failed: Sync failed. Try again later.")
	})
	s := h.a.syncView
	s.koAddr, s.koUser, s.koPass = "https://ko.example.test", "fictional", "test-credential"
	h.a.connectKoSync()
	h.until("KOReader 拒绝", func() bool {
		return h.tt.HasText("Could not connect: The server did not connect.")
	})
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	m := locales.In("zh-Hans")
	if !h.tt.HasText(m.SettingsKOConnectFailed(m.SettingsKOServerNotConnected())) || !h.tt.HasText("上次同步失败：同步失败，请稍后重试") {
		t.Fatalf("切换语言后，已显示的同步提示没有更新：%q", h.tt.Texts())
	}
}

func TestTrackingListFailureUsesCurrentLanguage(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "Trackers" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"trackers":{"nodes":null}}}`)
		return true
	})
	h.tt = newTester(h.a.trackingSettings)
	h.tt.SetLocale("en")
	h.until("追踪网站加载失败", func() bool { return h.a.trackingData().problem != nil })
	h.tt.Frame()
	want := "Could not load tracking services: The server returned no tracker list"
	if !h.tt.HasText(want) || h.tt.HasText("Could not load trackers:") {
		t.Fatalf("设置页重复包装了错误：%q", h.tt.Texts())
	}
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	if !h.tt.HasText("无法读取追踪服务：服务端未返回追踪网站列表") || h.tt.HasText(want) {
		t.Fatalf("切换语言后，已显示的追踪错误没有更新：%q", h.tt.Texts())
	}
}

func TestAuthFormErrorFollowsLanguage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	a := h.a
	tt := newTester(a.loginView)
	tt.SetLocale("en")
	act(a.submitLogin)()
	tt.Frame()
	en := locales.In("en").AuthCredentialsRequired()
	if !tt.HasText(en) {
		t.Fatalf("登录表单没有英文提示：%q", tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(locales.In("zh-Hans").AuthCredentialsRequired()) || tt.HasText(en) {
		t.Fatalf("登录表单的现有提示没有随语言更新：%q", tt.Texts())
	}
}

func TestAuthHTTPErrorOmitsResponseBody(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	const private = "synthetic-private-response"
	extensionProxy(h, func(op string, _ map[string]any, w http.ResponseWriter) bool {
		if op != "Login" {
			return false
		}
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, private)
		return true
	})
	h.a.screen = screenLogin
	h.a.username, h.a.password = "fictional", "test-credential"
	h.tt.SetLocale("en")
	h.a.submitLogin()
	h.until("登录服务端失败", func() bool {
		return h.tt.HasText("Could not sign in: Server authentication failed (HTTP 502).")
	})
	if h.tt.HasText(private) {
		t.Fatal("登录错误显示了原始响应")
	}
}

func TestBangumiCompactRatingUsesPlural(t *testing.T) {
	en := locales.In("en")
	for _, test := range []struct {
		count int
		want  string
	}{
		{1, "1 rating"},
		{2, "2 ratings"},
		{1520, "1.5k ratings"},
	} {
		if got := ratingMeta(en, bangumi.Rating{Total: test.count}, false); got != test.want {
			t.Errorf("评分人数 %d 显示为 %q，应为 %q", test.count, got, test.want)
		}
	}
}

func TestEnglishDomainErrorDetails(t *testing.T) {
	m := locales.In("en")
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("wrapper: %w", backend.ErrSyncSettingsUnconfirmed), "The server did not confirm that the sync settings were saved."},
		{backend.ErrNoToken, "No saved sign-in token. Sign in again."},
		{&backend.FileStatusError{Path: "/api/page/1", Status: "503 Service Unavailable"}, "Could not fetch /api/page/1: 503 Service Unavailable"},
		{&bangumi.HTTPError{StatusCode: http.StatusTooManyRequests}, "Bangumi HTTP status 429"},
		{&backend.ServerError{Kind: backend.ErrForbidden, Detail: "admins only", Err: errors.New("shiki: 403")}, "This needs an administrator account on the server."},
		{&backend.ServerError{Kind: backend.ErrUpstream, Detail: "site answered 502", Err: errors.New("shiki: 502")}, "The source or plugin repository failed: site answered 502"},
		{fmt.Errorf("browse: %w", &backend.ServerError{Kind: backend.ErrRejected, Detail: "bad page", Err: errors.New("shiki: 400")}), "The server refused the request: bad page"},
		{errors.Join(bangumi.ErrMissing, errors.New("synthetic backend detail")), "This Bangumi entry is currently unavailable to the public.\nsynthetic backend detail"},
	}
	for _, c := range cases {
		if got := errorDetail(m, c.err); got != c.want {
			t.Errorf("错误文案 = %q，应为 %q", got, c.want)
		}
	}
	if !ctxTimedOut(fmt.Errorf("request: %w", context.DeadlineExceeded)) ||
		ctxTimedOut(errors.New(context.DeadlineExceeded.Error())) {
		t.Fatal("搜索超时应按错误链判断")
	}
}

// 没有续期令牌时不发请求，直接提示重新登录。
func TestNoRefreshTokenAsksSignIn(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	s := suwayomi.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	err := s.Restore(t.Context())
	if !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("没有续期令牌时应返回 ErrNoToken，实际 %v", err)
	}
	if got, want := errorDetail(zh, err), zh.ErrorNoToken(); got != want {
		t.Fatalf("文案 = %q，应为 %q", got, want)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("没有续期令牌时不该发出请求，实际 %d 次", n)
	}
}

// 续期遇到 502：保留续期令牌，文案说状态码而不是要重新登录。
func TestRefreshServerErrorKeepsTokenAndStatus(t *testing.T) {
	store := &backend.MemoryTokens{}
	if err := store.Save("fictional-refresh"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	s := suwayomi.NewSession(srv.URL, backend.AuthLogin, store, nil)
	err := s.Restore(t.Context())
	if err == nil {
		t.Fatal("续期 502 时 Restore 应报错")
	}
	if got, want := errorDetail(zh, err), zh.ErrorAuthHTTPStatus("502"); got != want {
		t.Fatalf("续期 502 的文案 = %q，应为 %q", got, want)
	}
	if saved, loadErr := store.Load(); loadErr != nil || saved != "fictional-refresh" {
		t.Fatalf("服务端暂时故障时不该删掉续期令牌：%q，%v", saved, loadErr)
	}
}

// 续期令牌失效后备份请求的错误仍要提示重新登录，不能降成通用的「请求失败」。
func TestBackupErrorKeepsSignInHint(t *testing.T) {
	var hit atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit.Add(1)
		io.WriteString(w, `{"errors":[{"message":"Invalid refresh token"}],"data":null}`)
	}))
	t.Cleanup(srv.Close)
	store := &backend.MemoryTokens{}
	if err := store.Save("fictional-refresh"); err != nil {
		t.Fatal(err)
	}
	s := suwayomi.NewSession(srv.URL, backend.AuthLogin, store, nil)
	_, err := suwayomi.NewBackupClient(s).CreateBackup(t.Context(), nil)
	if err == nil {
		t.Fatal("没有续期令牌时备份请求仍成功")
	}
	if !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("没有续期令牌时应保留 ErrNoToken，实际 %v", err)
	}
	if got := backupErrorDetail(zh, err); got != zh.ErrorNoToken() {
		t.Fatalf("备份把「没有登录令牌」降级成 %q，用户看不出要重新登录：%v", got, err)
	}
	if hit.Load() == 0 {
		t.Fatal("假服务端没被请求到，测试没有覆盖真实路径")
	}
}

func TestDomainErrorDetailHidesRawTransportAndSystemErrors(t *testing.T) {
	zhMsg := locales.In("zh-Hans")
	enMsg := locales.In("en")
	syntaxErr := json.Unmarshal([]byte("<html>"), &struct{}{})

	cases := []struct {
		name   string
		err    error
		wantZH string
		wantEN string
	}{
		{"timeout", context.DeadlineExceeded, zhMsg.ErrorNetworkTimeout(), enMsg.ErrorNetworkTimeout()},
		{"canceled", context.Canceled, zhMsg.ErrorRequestCanceled(), enMsg.ErrorRequestCanceled()},
		{"url error", &url.Error{Op: "Get", URL: "http://127.0.0.1:4567/api", Err: io.EOF}, zhMsg.ErrorNetworkUnavailable(), enMsg.ErrorNetworkUnavailable()},
		{"eof", io.ErrUnexpectedEOF, zhMsg.ErrorNetworkUnavailable(), enMsg.ErrorNetworkUnavailable()},
		{"json syntax", syntaxErr, zhMsg.ErrorInvalidResponse(), enMsg.ErrorInvalidResponse()},
		{"permission", fs.ErrPermission, zhMsg.ErrorPermissionDenied(), enMsg.ErrorPermissionDenied()},
		{"not exist", fs.ErrNotExist, zhMsg.ErrorPathNotFound(), enMsg.ErrorPathNotFound()},
		{"custom", errors.New("custom domain note"), "custom domain note", "custom domain note"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := errorDetail(zhMsg, tc.err); got != tc.wantZH {
				t.Errorf("zh: got %q, want %q", got, tc.wantZH)
			}
			if got := errorDetail(enMsg, tc.err); got != tc.wantEN {
				t.Errorf("en: got %q, want %q", got, tc.wantEN)
			}
		})
	}
}

// Suwayomi 出错的回复过大：书库提示只说回复过大这一句，不把 genqlient 的英文诊断当另一条原因带出来。
func TestOversizeErrorResponseShowsOnlySizeMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		chunk := make([]byte, 1<<20)
		for range backend.MaxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	s := suwayomi.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	_, err := s.Library(t.Context())
	if !errors.Is(err, backend.ErrResponseTooLarge) {
		t.Fatalf("过大的出错回复应报 ErrResponseTooLarge，得到 %v", err)
	}
	for _, m := range []locales.Messages{zh, locales.In("en")} {
		if got, want := errorDetail(m, err), m.ErrorResponseTooLarge(); got != want {
			t.Fatalf("文案 = %q，应为 %q", got, want)
		}
	}
}

// 登录时出错的回复过大：登录提示说回复过大，而不是笼统的鉴权失败加状态码。
func TestLoginOversizeErrorResponseShowsSizeMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		chunk := make([]byte, 1<<20)
		for range backend.MaxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	s := suwayomi.NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	err := s.Login(t.Context(), "synthetic-user", "synthetic-password")
	for _, m := range []locales.Messages{zh, locales.In("en")} {
		if got, want := errorDetail(m, err), m.ErrorResponseTooLarge(); got != want {
			t.Fatalf("文案 = %q，应为 %q", got, want)
		}
	}
}
