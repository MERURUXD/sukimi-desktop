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
	"github.com/MERURUXD/sukimi-desktop/internal/bookmarkmedia"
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
	h.until("sync failure status", func() bool {
		return h.tt.HasText("Last sync failed: Sync failed. Try again later.")
	})
	s := h.a.syncView
	s.koAddr, s.koUser, s.koPass = "https://ko.example.test", "fictional", "test-credential"
	h.a.connectKoSync()
	h.until("KOReader rejection", func() bool {
		return h.tt.HasText("Could not connect: The server did not connect.")
	})
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	m := locales.In("zh-Hans")
	if !h.tt.HasText(m.SettingsKOConnectFailed(m.SettingsKOServerNotConnected())) || !h.tt.HasText("上次同步失败：同步失败，请稍后重试") {
		t.Fatalf("visible sync notice did not update after the locale change: %q", h.tt.Texts())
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
	h.until("tracker list load failure", func() bool { return h.a.trackingData().problem != nil })
	h.tt.Frame()
	want := "Could not load tracking services: The server returned no tracker list"
	if !h.tt.HasText(want) || h.tt.HasText("Could not load trackers:") {
		t.Fatalf("Settings wrapped the error twice: %q", h.tt.Texts())
	}
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	if !h.tt.HasText("无法读取追踪服务：服务端未返回追踪网站列表") || h.tt.HasText(want) {
		t.Fatalf("visible tracker error did not update after the locale change: %q", h.tt.Texts())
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
		t.Fatalf("sign-in form is missing its English notice: %q", tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(locales.In("zh-Hans").AuthCredentialsRequired()) || tt.HasText(en) {
		t.Fatalf("visible sign-in form notice did not update after the locale change: %q", tt.Texts())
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
	h.until("server sign-in failure", func() bool {
		return h.tt.HasText("Could not sign in: Server authentication failed (HTTP 502).")
	})
	if h.tt.HasText(private) {
		t.Fatal("sign-in error displayed the raw response")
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
			t.Errorf("rating count %d displays as %q; want %q", test.count, got, test.want)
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
		{backend.ErrIncomplete, "The server returned an incomplete response."},
		{fmt.Errorf("metadata change: %w", backend.ErrMetaUnconfirmed), "The server did not confirm the change."},
		{&backend.ServerError{Kind: backend.ErrRejected, Detail: "虚构来源的原始说明", Err: backend.ErrMetaUnconfirmed}, "The server refused the request: 虚构来源的原始说明"},
		{fmt.Errorf("metadata change: %w", errors.Join(backend.ErrMetaUnconfirmed, fs.ErrPermission)), "Permission denied for this location."},
		{fmt.Errorf("chapter pages: %w", backend.ErrIncomplete), "The server returned an incomplete response."},
		{catalogErrorWithCause{locales.Messages.LibraryNoCategoryResponse, backend.ErrIncomplete}, "The server did not confirm the category change."},
		{&backend.ServerError{Kind: backend.ErrUpstream, Detail: "虚构来源的原始说明", Err: backend.ErrIncomplete}, "The source or plugin repository failed: 虚构来源的原始说明"},
		{fmt.Errorf("request: %w", errors.Join(backend.ErrIncomplete, context.DeadlineExceeded)), "Request timed out. Try again later."},
		{backend.ErrNoToken, "No saved sign-in token. Sign in again."},
		{backend.ErrAccountUnknown, "Could not confirm the current account."},
		{backend.ErrBookmarkUnconfirmed, "The server did not confirm that the bookmark was saved."},
		{&backend.TokenSaveError{Err: backend.ErrTokenSlotTaken}, "Could not save the sign-in token: A newer session has updated the saved sign-in for this server."},
		{backend.ErrRejected, "The server refused the request."},
		{&backend.ServerError{Kind: backend.ErrUpstream, Detail: "  ", Err: errors.New("synthetic reply")}, "The source or plugin repository failed."},
		{&backend.AuthResponseError{StatusCode: http.StatusBadGateway, Err: errors.New("synthetic response with a credential")}, "Server authentication failed (HTTP 502)."},
		{errors.New("第三方服务原始错误"), "第三方服务原始错误"},
		{&backend.FileStatusError{Path: "/api/page/1", Status: "503 Service Unavailable"}, "Could not fetch /api/page/1: 503 Service Unavailable"},
		{&bangumi.HTTPError{StatusCode: http.StatusTooManyRequests}, "Bangumi HTTP status 429"},
		{&backend.ServerError{Kind: backend.ErrForbidden, Detail: "admins only", Err: errors.New("shiki: 403")}, "This needs an administrator account on the server."},
		{&backend.ServerError{Kind: backend.ErrUpstream, Detail: "site answered 502", Err: errors.New("shiki: 502")}, "The source or plugin repository failed: site answered 502"},
		{fmt.Errorf("browse: %w", &backend.ServerError{Kind: backend.ErrRejected, Detail: "bad page", Err: errors.New("shiki: 400")}), "The server refused the request: bad page"},
		{errors.Join(bangumi.ErrMissing, errors.New("synthetic backend detail")), "This Bangumi entry is currently unavailable to the public.\nsynthetic backend detail"},
	}
	for _, c := range cases {
		if got := errorDetail(m, c.err); got != c.want {
			t.Errorf("error text = %q; want %q", got, c.want)
		}
	}
	if !ctxTimedOut(fmt.Errorf("request: %w", context.DeadlineExceeded)) ||
		ctxTimedOut(errors.New(context.DeadlineExceeded.Error())) {
		t.Fatal("search timeout should be recognized through the error chain")
	}
}

func TestWrappedLocalDiagnosticsUseCatalog(t *testing.T) {
	cases := []struct {
		err    error
		en, zh string
	}{
		{newSettingError(settingsErrClientHTTP, "503"), "The release feed is unavailable (HTTP 503).", "发布渠道暂不可用（HTTP 503）"},
		{newBrowseError(browseErrSourceFiltersNotLoaded), "Finish loading the source filters first.", "请先完成来源筛选载入"},
		{backend.ErrDefaultCategory, "The default category cannot be renamed, deleted, or moved, and its rules cannot be changed.", "默认分类不能重命名、删除、移动或更改规则。"},
		{backend.ErrInvalidSourceFilter, "The source filter path or option is invalid.", "来源筛选路径或选项无效"},
	}
	for _, c := range cases {
		for locale, want := range map[string]string{"en": c.en, "zh-Hans": c.zh} {
			if got := errorDetail(locales.In(locale), fmt.Errorf("synthetic wrapper: %w", c.err)); got != want {
				t.Errorf("%T in %s = %q; want %q", c.err, locale, got, want)
			}
		}
		if _, local := c.err.(localizedError); local && c.err.Error() != c.en {
			t.Errorf("%T logs %q; want %q", c.err, c.err.Error(), c.en)
		}
	}
}

// If there is no refresh token, prompt for sign-in without making a request.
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
		t.Fatalf("missing refresh token should return ErrNoToken; got %v", err)
	}
	if got, want := errorDetail(zh, err), zh.ErrorNoToken(); got != want {
		t.Fatalf("message = %q; want %q", got, want)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("missing refresh token should not trigger a request; got %d requests", n)
	}
}

// If token refresh returns 502, retain the refresh token and report the status code instead of asking the user to sign in again.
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
		t.Fatal("Restore should fail when token refresh returns 502")
	}
	if got, want := errorDetail(zh, err), zh.ErrorAuthHTTPStatus("502"); got != want {
		t.Fatalf("token refresh 502 message = %q; want %q", got, want)
	}
	if saved, loadErr := store.Load(); loadErr != nil || saved != "fictional-refresh" {
		t.Fatalf("temporary server failure should not remove the refresh token: %q, %v", saved, loadErr)
	}
}

// After a refresh token expires, a backup request must still prompt for sign-in rather than showing a generic request failure.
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
		t.Fatal("backup request succeeded without a refresh token")
	}
	if !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("missing refresh token should preserve ErrNoToken; got %v", err)
	}
	if got := backupErrorDetail(zh, err); got != zh.ErrorNoToken() {
		t.Fatalf("backup replaced the missing-token error with %q, hiding the sign-in requirement: %v", got, err)
	}
	if hit.Load() == 0 {
		t.Fatal("fake server received no request; the test did not exercise the real path")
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

// For an oversized Suwayomi error response, Library should say only that the response was too large, without exposing genqlient's English diagnostic as a second cause.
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
		t.Fatalf("oversized error response should return ErrResponseTooLarge; got %v", err)
	}
	for _, m := range []locales.Messages{zh, locales.In("en")} {
		if got, want := errorDetail(m, err), m.ErrorResponseTooLarge(); got != want {
			t.Fatalf("message = %q; want %q", got, want)
		}
	}
}

// For an oversized error response at sign-in, report that the response was too large instead of generic authentication failure plus a status code.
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
			t.Fatalf("message = %q; want %q", got, want)
		}
	}
}

func TestBookmarkMediaManifestErrorDetail(t *testing.T) {
	zhMsg := locales.In("zh-Hans")
	enMsg := locales.In("en")

	quarantined := &bookmarkmedia.ManifestError{
		Path:        "manifest.json.corrupt-1",
		Quarantined: true,
		Cause:       errors.New("synthetic corrupt json"),
	}
	unsupported := &bookmarkmedia.ManifestError{
		Path:           "manifest.json",
		UnsupportedVer: true,
		Version:        99,
	}
	unquarantined := &bookmarkmedia.ManifestError{
		Path:        "manifest.json",
		Quarantined: false,
		Cause:       fs.ErrPermission,
	}

	cases := []struct {
		name   string
		err    error
		wantZH string
		wantEN string
	}{
		{
			name:   "direct quarantined",
			err:    quarantined,
			wantZH: zhMsg.BookmarkMediaCorrupt(),
			wantEN: enMsg.BookmarkMediaCorrupt(),
		},
		{
			name:   "direct unsupported version",
			err:    unsupported,
			wantZH: zhMsg.BookmarkMediaUnsupportedVersion(),
			wantEN: enMsg.BookmarkMediaUnsupportedVersion(),
		},
		{
			name:   "direct quarantine failed",
			err:    unquarantined,
			wantZH: zhMsg.BookmarkMediaQuarantineFailed(),
			wantEN: enMsg.BookmarkMediaQuarantineFailed(),
		},
		{
			name:   "wrapped quarantined",
			err:    fmt.Errorf("open bookmark media: %w", quarantined),
			wantZH: zhMsg.BookmarkMediaCorrupt(),
			wantEN: enMsg.BookmarkMediaCorrupt(),
		},
		{
			name:   "wrapped unsupported version",
			err:    fmt.Errorf("open bookmark media: %w", unsupported),
			wantZH: zhMsg.BookmarkMediaUnsupportedVersion(),
			wantEN: enMsg.BookmarkMediaUnsupportedVersion(),
		},
		{
			name:   "wrapped quarantine failed",
			err:    fmt.Errorf("open bookmark media: %w", unquarantined),
			wantZH: zhMsg.BookmarkMediaQuarantineFailed(),
			wantEN: enMsg.BookmarkMediaQuarantineFailed(),
		},
		{
			name:   "joined with other error",
			err:    errors.Join(errors.New("synthetic outer"), quarantined),
			wantZH: "synthetic outer\n" + zhMsg.BookmarkMediaCorrupt(),
			wantEN: "synthetic outer\n" + enMsg.BookmarkMediaCorrupt(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := errorDetail(zhMsg, tc.err); got != tc.wantZH {
				t.Errorf("zh-Hans: errorDetail = %q; want %q", got, tc.wantZH)
			}
			if got := errorDetail(enMsg, tc.err); got != tc.wantEN {
				t.Errorf("en: errorDetail = %q; want %q", got, tc.wantEN)
			}
		})
	}
}
