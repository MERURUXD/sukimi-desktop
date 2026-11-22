package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type rejectedKoSyncBackend struct{ *fakeSyncSettingsBackend }

func (rejectedKoSyncBackend) ConnectKoSync(context.Context, api.DownloadSettingsAccess, api.KoSyncCredentials) (api.KoSyncConnectResult, error) {
	return api.KoSyncConnectResult{FailureMessage: "连接 KOReader 同步账号失败"}, nil
}

func TestKOReaderRejectionAndSyncStatusUseCurrentLanguage(t *testing.T) {
	h, _ := serverSettingsHarness(t)
	_, backend := syncControllerFixture()
	backend.lastSync = &api.SyncStatus{
		State: api.SyncStateError, StartDate: time.Now(),
		FailureMessage: "同步失败，请稍后重试",
	}
	h.a.syncBackend = rejectedKoSyncBackend{backend}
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
	a.submitLogin()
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
		{fmt.Errorf("wrapper: %w", api.ErrSyncSettingsUnconfirmed), "The server did not confirm that the sync settings were saved."},
		{api.ErrNoToken, "No saved sign-in token. Sign in again."},
		{&api.FileStatusError{Path: "/api/page/1", Status: "503 Service Unavailable"}, "Could not fetch /api/page/1: 503 Service Unavailable"},
		{&bangumi.HTTPError{StatusCode: http.StatusTooManyRequests}, "Bangumi HTTP status 429"},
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
