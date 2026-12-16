package suwayomi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func loggedIn(t *testing.T, f *apitest.Server) (*Session, *backend.MemoryTokens, string) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	store := &backend.MemoryTokens{}
	s := NewSession(srv.URL, backend.AuthLogin, store, nil)
	if err := s.Login(context.Background(), apitest.Username, apitest.Password); err != nil {
		t.Fatal(err)
	}
	return s, store, srv.URL
}

func TestProbe(t *testing.T) {
	for mode, want := range map[string]backend.AuthKind{"NONE": backend.AuthNone, "UI_LOGIN": backend.AuthLogin} {
		srv := httptest.NewServer(apitest.New(mode))
		info, err := Probe(context.Background(), srv.URL+"/")
		srv.Close()
		if err != nil || info.Auth != want || info.Version != "v2.4.2366" {
			t.Errorf("%s：Probe = %+v, %v", mode, info, err)
		}
	}
}

// 异常或恶意的服务端回一个超大的 JSON：genqlient 会把它整个解码进内存，响应体得在上限处截住。
func TestProbeStopsAtResponseLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"aboutServer":{"name":"`)
		chunk := bytes.Repeat([]byte("a"), 1<<20)
		for range backend.MaxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, `","version":"v2.4.2366"}}}`)
	}))
	t.Cleanup(srv.Close)
	if _, err := Probe(t.Context(), srv.URL); !errors.Is(err, backend.ErrResponseTooLarge) {
		t.Fatalf("超大响应应报 ErrResponseTooLarge，得到 %v", err)
	}
}

func TestRestoreServerErrorKeepsCauseWithoutExposingResponse(t *testing.T) {
	const private = "synthetic-private-response"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, private)
	}))
	t.Cleanup(srv.Close)
	store := &backend.MemoryTokens{}
	if err := store.Save("synthetic-refresh"); err != nil {
		t.Fatal(err)
	}
	err := NewSession(srv.URL, backend.AuthLogin, store, nil).Restore(t.Context())
	var response *backend.AuthResponseError
	var cause *graphql.HTTPError
	if !errors.As(err, &response) || response.StatusCode != http.StatusBadGateway || !errors.As(err, &cause) {
		t.Fatal("续期失败没有保留安全状态及原始原因")
	}
	if strings.Contains(err.Error(), private) {
		t.Fatal("续期错误显示了原始响应")
	}
}

func TestLoginKeepsOnlyRefreshToken(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, store, _ := loggedIn(t, f)
	saved, _ := store.Load()
	if saved != f.RefreshToken() || strings.Contains(saved, apitest.Password) {
		t.Errorf("本机保存了 %q，应只存续期令牌", saved)
	}
	r, err := Library(context.Background(), s)
	if err != nil || len(r.Mangas.Nodes) != 3 {
		t.Fatalf("登录后查书库：%v", err)
	}
	if !strings.HasPrefix(f.LastAuth(), "Bearer ") {
		t.Errorf("请求头 Authorization = %q", f.LastAuth())
	}
}

func TestBadLogin(t *testing.T) {
	srv := httptest.NewServer(apitest.New("UI_LOGIN"))
	defer srv.Close()
	store := &backend.MemoryTokens{}
	err := NewSession(srv.URL, backend.AuthLogin, store, nil).Login(context.Background(), apitest.Username, "wrong")
	if !errors.Is(err, backend.ErrBadLogin) {
		t.Errorf("密码错时返回 %v", err)
	}
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Error("登录失败也保存了令牌")
	}
}

func TestSimpleLoginUnsupported(t *testing.T) {
	srv := httptest.NewServer(apitest.New("SIMPLE_LOGIN"))
	defer srv.Close()
	store := &backend.MemoryTokens{}
	err := NewSession(srv.URL, backend.AuthLogin, store, nil).Login(context.Background(), apitest.Username, apitest.Password)
	if !errors.Is(err, backend.ErrUnsupportedAuth) {
		t.Errorf("SIMPLE_LOGIN 服务端登录返回 %v", err)
	}
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Error("不支持的登录方式留下了令牌")
	}
}

func TestExpiredTokenRetriesOnce(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	r, err := Library(context.Background(), s)
	if err != nil {
		t.Fatalf("令牌过期后请求失败：%v", err)
	}
	if len(r.Mangas.Nodes) != 3 || len(r.Categories.Nodes) != 3 {
		t.Fatal("续期重试后没有填回查询结果")
	}
	if n := f.Refreshes(); n != 1 {
		t.Errorf("续期了 %d 次", n)
	}
}

func TestRenewsBeforeExpiry(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	first, _ := s.AccessToken(context.Background())
	s.now = func() time.Time { return time.Now().Add(f.TTL - 30*time.Second) }
	second, err := s.AccessToken(context.Background())
	if err != nil || second == first || f.Refreshes() != 1 {
		t.Errorf("快过期时没有提前续期：%v，续期 %d 次", err, f.Refreshes())
	}
}

func TestConcurrentCallersShareOneRefresh(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	s.Reject(must(s.AccessToken(context.Background())))
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.AccessToken(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := f.Refreshes(); n != 1 {
		t.Errorf("10 个并发请求续期了 %d 次", n)
	}
}

func TestRevokedRefreshSignsOut(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	srv := httptest.NewServer(f)
	defer srv.Close()
	store := &backend.MemoryTokens{}
	// onSignedOut 在后台 goroutine 调用（session.go 注明），这里只能原子读写
	var signedOut atomic.Bool
	s := NewSession(srv.URL, backend.AuthLogin, store, func() { signedOut.Store(true) })
	s.Login(context.Background(), apitest.Username, apitest.Password)
	f.RevokeRefresh()
	f.ExpireAll()
	_, err := Library(context.Background(), s)
	if !errors.Is(err, backend.ErrNoToken) || !signedOut.Load() {
		t.Errorf("续期令牌失效：%v，提示重新登录 %v", err, signedOut.Load())
	}
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Error("失效的续期令牌没有删掉")
	}
}

func TestServerDownKeepsLogin(t *testing.T) {
	srv := httptest.NewServer(apitest.New("UI_LOGIN"))
	store := &backend.MemoryTokens{}
	s := NewSession(srv.URL, backend.AuthLogin, store, nil)
	s.Login(context.Background(), apitest.Username, apitest.Password)
	srv.Close()
	s.Reject(must(s.AccessToken(context.Background())))
	if _, err := s.AccessToken(context.Background()); err == nil || errors.Is(err, backend.ErrNoToken) {
		t.Errorf("服务端停机时返回 %v，应是网络错误", err)
	}
	if _, err := store.Load(); err != nil {
		t.Error("服务端停机就删掉了登录令牌")
	}
}

func TestRestore(t *testing.T) {
	_, store, url := loggedIn(t, apitest.New("UI_LOGIN"))
	s := NewSession(url, backend.AuthLogin, store, nil) // 模拟重启：内存里没有 access token
	if err := s.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSession(url, backend.AuthLogin, &backend.MemoryTokens{}, nil).AccessToken(context.Background()); !errors.Is(err, backend.ErrNoToken) {
		t.Errorf("没有保存令牌时返回 %v", err)
	}
}

func TestFetchCover(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	b, err := s.Fetch(context.Background(), "/api/v1/manga/1/thumbnail")
	if err != nil || !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Errorf("令牌过期后取封面：%v", err)
	}

	none := httptest.NewServer(apitest.New("NONE"))
	defer none.Close()
	if _, err := NewSession(none.URL, backend.AuthNone, &backend.MemoryTokens{}, nil).Fetch(context.Background(), "/api/v1/manga/1/thumbnail"); err != nil {
		t.Errorf("无登录服务端取封面：%v", err)
	}
}

func TestSessionDoesNotSendCredentialsAcrossRedirect(t *testing.T) {
	var received atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		received.Add(1)
		io.WriteString(w, `{"data":{"connectKoSyncAccount":{"status":{"isLoggedIn":true,"serverAddress":"https://sync.example.test","username":"demo"}}}}`)
	}))
	defer other.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	s := NewSession(origin.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	_, err := ConnectKoSync(t.Context(), s, backend.DownloadSettingsAccess{UserID: 7}, backend.KoSyncCredentials{
		ServerAddress: "https://sync.example.test", Username: "demo", Password: "fictional-ko-credential",
	})
	if n := received.Load(); n != 0 || err == nil {
		t.Fatalf("跨来源的假服务收到 %d 个请求，应为 0；请求是否失败：%v", n, err != nil)
	}
}

func TestSessionDoesNotSendOldWriteAfterReloginDuringRefresh(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var writes atomic.Int32
	s := sessionWithFakeGate(t, "RefreshToken", started, release, &writes)
	defer unblock()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := s.Login(ctx, apitest.Username, apitest.Password); err != nil {
		t.Fatal("假服务登录失败")
	}
	s.Reject(must(s.AccessToken(ctx)))
	result := make(chan error, 1)
	go func() {
		_, err := StartSync(ctx, s, backend.DownloadSettingsAccess{UserID: 7})
		result <- err
	}()
	awaitFakeRequest(t, ctx, started)
	if err := s.Login(ctx, apitest.Username, apitest.Password); err != nil {
		t.Fatal("假服务重新登录失败")
	}
	unblock()
	select {
	case err := <-result:
		if n := writes.Load(); n != 0 || !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("重新登录后旧写操作发出 %d 次，应为 0；是否返回会话失效：%v", n, errors.Is(err, backend.ErrNoToken))
		}
	case <-ctx.Done():
		t.Fatal("旧写操作没有结束")
	}
}

func TestSessionDoesNotRestoreLoginAfterSignOut(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	s := sessionWithFakeGate(t, "Login", started, release, nil)
	defer unblock()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- s.Login(ctx, apitest.Username, apitest.Password) }()
	awaitFakeRequest(t, ctx, started)
	s.SignOut()
	unblock()
	select {
	case err := <-result:
		if !errors.Is(err, backend.ErrNoToken) {
			t.Error("退出后迟到的登录结果应被丢弃")
		}
	case <-ctx.Done():
		t.Fatal("登录请求没有结束")
	}
	if _, err := s.AccessToken(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Error("退出后迟到的响应重新建立了登录会话")
	}
}

func TestSessionDoesNotReplayPartiallyAppliedMutation(t *testing.T) {
	for _, tc := range []struct {
		operation, partial string
		write              func(context.Context, *Session) error
	}{
		{"StartSync", `{"startSync":{"result":"SUCCESS"}}`, func(ctx context.Context, s *Session) error {
			_, err := StartSync(ctx, s, backend.DownloadSettingsAccess{UserID: 7})
			return err
		}},
		{"CreateBackup", `{"createBackup":{"url":"/backup/demo.tachibk"}}`, func(ctx context.Context, s *Session) error {
			_, err := NewBackupClient(s).CreateBackup(ctx, nil)
			return err
		}},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			var writes atomic.Int32
			fake := apitest.New("UI_LOGIN")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ OperationName string }
				data, err := io.ReadAll(r.Body)
				if err != nil || json.Unmarshal(data, &request) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if request.OperationName == tc.operation {
					if writes.Add(1) == 1 {
						io.WriteString(w, `{"data":`+tc.partial+`,"errors":[{"message":"Unauthorized"}]}`)
					} else {
						io.WriteString(w, `{"data":{}}`)
					}
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(data))
				fake.ServeHTTP(w, r)
			}))
			defer server.Close()
			s := NewSession(server.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
			if err := s.Login(t.Context(), apitest.Username, apitest.Password); err != nil {
				t.Fatal("假服务登录失败")
			}
			err := tc.write(t.Context(), s)
			if n := writes.Load(); n != 1 || err == nil {
				t.Fatalf("部分成功后写操作发出 %d 次，应为 1；请求是否失败：%v", n, err != nil)
			}
		})
	}
}

func sessionWithFakeGate(t *testing.T, operation string, started chan<- struct{}, release <-chan struct{}, writes *atomic.Int32) *Session {
	t.Helper()
	fake := apitest.New("UI_LOGIN")
	signal := sync.OnceFunc(func() { close(started) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		var req struct{ OperationName string }
		if err != nil || json.Unmarshal(data, &req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.OperationName == operation {
			signal()
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		if writes != nil && req.OperationName == "StartSync" {
			writes.Add(1)
			io.WriteString(w, `{"data":{"startSync":{"result":"SUCCESS"}}}`)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return NewSession(server.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
}

func awaitFakeRequest(t *testing.T, ctx context.Context, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("假服务未收到预期请求")
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

type clearFails struct{ backend.MemoryTokens }

func (*clearFails) Clear() error { return errors.New("拒绝访问") }

// 本机令牌删不掉要报出来：会话照样作废，但下次启动还会用这枚令牌登录。
func TestSignOutReportsTokenClearFailure(t *testing.T) {
	s := NewSession("https://example.invalid", backend.AuthLogin, &clearFails{}, nil)
	if err := s.SignOut(); err == nil {
		t.Fatal("令牌删不掉时 SignOut 应报错")
	}
}

// 出错的回复过大：错误要同时认作 ErrResponseTooLarge（界面按消息目录显示）并留着状态码（鉴权失效靠它认）。
func TestOversizeErrorResponseKeepsStatusAndCause(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		chunk := bytes.Repeat([]byte("a"), 1<<20)
		for range backend.MaxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	c := gqlClient(srv.URL, bearer{c: srv.Client()})
	err := c.MakeRequest(t.Context(), &graphql.Request{Query: "{ aboutServer { name } }"}, &graphql.Response{})
	if !errors.Is(err, backend.ErrResponseTooLarge) || !isUnauthorized(err) {
		t.Fatalf("过大的 401 回复应既是 ErrResponseTooLarge 又认作鉴权失效，得到 %v", err)
	}
	if strings.Contains(err.Error(), "aaaa") {
		t.Fatal("错误里带出了回复正文")
	}
}

// 取文件拿到 401 的响应头就去续期，不等出错回复的正文：正文卡住或超大时，续期也不该被拖住或被“过大”截掉。
func TestFetchRefreshesOnUnauthorizedHeadersWithStalledBody(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	stall := make(chan struct{})
	t.Cleanup(sync.OnceFunc(func() { close(stall) }))
	var stalled atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/manga/1/thumbnail" && stalled.Add(1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			w.(http.Flusher).Flush()
			select {
			case <-stall:
			case <-r.Context().Done():
			}
			return
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	s := NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := s.Login(t.Context(), apitest.Username, apitest.Password); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	b, err := s.Fetch(ctx, "/api/v1/manga/1/thumbnail")
	if err != nil || !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Fatalf("401 的正文卡住时应凭响应头续期后取到封面：%v", err)
	}
}

// 出错回复读完就在 Do 里报成 *graphql.HTTPError，不把读好的正文交回 genqlient 再整个读一份。
// 报出来的错误要和 genqlient 自己报的一样：GraphQL 回复解出错误，别的正文整段当消息。
func TestGraphQLErrorResponseNotReplayed(t *testing.T) {
	for _, tc := range []struct{ body, msg string }{
		{`{"errors":[{"message":"synthetic failure"}]}`, "synthetic failure"},
		{"plain synthetic failure", "plain synthetic failure"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, tc.body)
		}))
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := graphQLDoer{bearer{c: srv.Client()}}.Do(req)
		if res != nil {
			_ = res.Body.Close()
			t.Fatalf("%q：出错回复又交回给 genqlient 读", tc.body)
		}
		var h *graphql.HTTPError
		if !errors.As(err, &h) || h.StatusCode != http.StatusInternalServerError ||
			len(h.Response.Errors) != 1 || h.Response.Errors[0].Message != tc.msg {
			t.Fatalf("%q：应报状态码 500、消息 %q 的 HTTPError，得到 %#v", tc.body, tc.msg, err)
		}
		c := gqlClient(srv.URL, bearer{c: srv.Client()})
		err = c.MakeRequest(t.Context(), &graphql.Request{Query: "{ aboutServer { name } }"}, &graphql.Response{})
		if !errors.As(err, &h) || h.StatusCode != http.StatusInternalServerError || h.Response.Errors[0].Message != tc.msg {
			t.Fatalf("%q：经 genqlient 应原样报 HTTPError，得到 %v", tc.body, err)
		}
		srv.Close()
	}
}

// 登录时出错的回复过大：不包成鉴权回复错误（界面会只显示状态码），留着“过大”与状态码。
func TestLoginOversizeErrorResponseNotWrappedAsAuthError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		chunk := bytes.Repeat([]byte("a"), 1<<20)
		for range backend.MaxResponseBytes>>20 + 1 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	s := NewSession(srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	err := s.Login(t.Context(), apitest.Username, apitest.Password)
	var auth *backend.AuthResponseError
	if errors.As(err, &auth) {
		t.Fatalf("过大的出错回复被包成了鉴权回复错误：%v", err)
	}
	if !errors.Is(err, backend.ErrResponseTooLarge) || !isHTTPStatus(err, http.StatusBadGateway) {
		t.Fatalf("应既是 ErrResponseTooLarge 又留着状态码 502，得到 %v", err)
	}
}
