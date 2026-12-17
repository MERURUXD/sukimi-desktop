package shiki_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

var ctx = context.Background()

func TestProbeKnowsShiki(t *testing.T) {
	s := shikitest.Start(t)
	info, err := sk.Probe(ctx, s.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	want := backend.Instance{Kind: backend.Shiki, ID: s.InstanceID}
	if info.Name != sk.Name || info.Instance != want || info.Auth != backend.AuthLogin {
		t.Fatalf("info = %+v", info)
	}
}

// 还没有账号的服务端要先在服务端上初始化，连不上去。
func TestProbeReportsSetupRequired(t *testing.T) {
	srv, err := shiki.New(ctx, shiki.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	url := serve(t, srv)
	if _, err := sk.Probe(ctx, url); !errors.Is(err, backend.ErrSetupRequired) {
		t.Fatalf("err = %v", err)
	}
}

// 连不上就报连不上，不说「不是 Shiki」（那样会再按 Suwayomi 试一遍、再等一次超时）。
func TestProbeUnreachableIsNotNotShiki(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := "http://" + l.Addr().String()
	l.Close()
	if _, err := sk.Probe(ctx, addr); err == nil || errors.Is(err, sk.ErrNotShiki) {
		t.Fatalf("err = %v", err)
	}
}

func login(t *testing.T, s *shikitest.Server, store backend.TokenStore, onSignedOut func()) *sk.Session {
	t.Helper()
	se := sk.NewSession(s.URL, backend.AuthLogin, store, onSignedOut)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	return se
}

func TestLoginStoresTheRefreshTokenAndRestoreRotatesIt(t *testing.T) {
	s := shikitest.Start(t)
	store := &backend.MemoryTokens{}
	if err := sk.NewSession(s.URL, backend.AuthLogin, store, nil).Login(ctx, shikitest.AdminName, "wrong"); !errors.Is(err, backend.ErrBadLogin) {
		t.Fatalf("wrong password: %v", err)
	}
	se := login(t, s, store, nil)
	first, err := store.Load()
	if err != nil {
		t.Fatal("The refresh token was not stored after sign-in")
	}
	if id, err := se.CurrentUser(ctx); err != nil || id <= 0 {
		t.Fatalf("current user = %d, %v", id, err)
	}

	again := sk.NewSession(s.URL, backend.AuthLogin, store, nil)
	if err := again.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	// 续期令牌一次一换：恢复时换了新的，存着的必须是新的，不然下次启动就登不上
	if second, _ := store.Load(); second == first || second == "" {
		t.Fatal("The rotated refresh token was not saved after restoring the session")
	}
	if err := sk.NewSession(s.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil).Restore(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("Unexpected restore result without a saved token: %v", err)
	}
}

// 账号被删、续期令牌被拒：这一轮登录作废，删掉本机令牌，只通知一次，之后的调用都报 ErrNoToken。
func TestRejectedSessionSignsOutOnce(t *testing.T) {
	s := shikitest.Start(t)
	id := s.AddUser("reader", "reader-pass")
	store := &backend.MemoryTokens{}
	var signals atomic.Int32
	signaled := make(chan struct{}, 8)
	se := sk.NewSession(s.URL, backend.AuthLogin, store, func() { signals.Add(1); signaled <- struct{}{} })
	if err := se.Login(ctx, "reader", "reader-pass"); err != nil {
		t.Fatal(err)
	}
	if err := s.Admin().DeleteUser(ctx, id); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := se.Me(ctx); !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("err = %v", err)
		}
	}
	select {
	case <-signaled:
	case <-time.After(5 * time.Second):
		t.Fatal("No notification when the session expired")
	}
	if n := signals.Load(); n != 1 {
		t.Fatalf("Session expiration triggered %d notifications", n)
	}
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Fatal("The local token remained after session expiration")
	}
}

func TestSignOutForgetsTheToken(t *testing.T) {
	s := shikitest.Start(t)
	store := &backend.MemoryTokens{}
	se := login(t, s, store, nil)
	se.SignOut()
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Fatal("The local token remained after sign-out")
	}
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err != nil {
		t.Fatal("Signing in again after sign-out did not save the token")
	}
}

func TestFetchOnlyTakesServerPaths(t *testing.T) {
	s := shikitest.Start(t)
	se := login(t, s, &backend.MemoryTokens{}, nil)
	for _, p := range []string{"https://example.invalid/x", "//example.invalid/x", "x"} {
		if _, err := se.Fetch(ctx, p); !errors.Is(err, backend.ErrInvalidFilePath) {
			t.Errorf("%q: %v", p, err)
		}
	}
	var status *backend.FileStatusError
	if _, err := se.Fetch(ctx, "/api/v1/manga/999/cover"); !errors.As(err, &status) {
		t.Fatalf("missing cover: %v", err)
	}
}

func serve(t *testing.T, srv *shiki.Server) string {
	t.Helper()
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts.URL
}

// 接口级别不够的 Shiki 当作过旧：带着 TooOld 认出来，不再往下问要不要初始化。
func TestProbeRefusesOldShiki(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"name":"Shiki","version":"dev","instanceId":"虚构实例","authRequired":true,"setupRequired":true,"apiLevel":1}`)
	}))
	t.Cleanup(srv.Close)
	info, err := sk.Probe(ctx, srv.URL)
	if err != nil || !info.TooOld || info.Instance.Kind != backend.Shiki {
		t.Fatalf("info = %+v, err = %v", info, err)
	}
}
