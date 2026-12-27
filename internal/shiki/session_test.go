package shiki_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync"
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

// An uninitialized server must be set up before it accepts a session.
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

// Report an unavailable server as unavailable, not as a non-Shiki server that would trigger another probe and timeout.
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
	// Refresh tokens rotate. Restoring a session must persist its replacement token so the next startup can sign in.
	if second, _ := store.Load(); second == first || second == "" {
		t.Fatal("The rotated refresh token was not saved after restoring the session")
	}
	if err := sk.NewSession(s.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil).Restore(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("Unexpected restore result without a saved token: %v", err)
	}
}

// Account deletion or a rejected refresh invalidates the session, clears local tokens, notifies once, and makes later calls return ErrNoToken.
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

// A request of the account that expired can be refused only after the next one signed in on the same session.
// It must neither sign the new account out, take its saved token, nor be sent again as the new account.
func TestLateRefusalLeavesTheNextAccountSignedIn(t *testing.T) {
	t.Run("replayed", func(t *testing.T) { testLateRefusal(t, "/api/v1/library", false) })
	t.Run("refresh refused", func(t *testing.T) { testLateRefusal(t, "/api/v1/auth/refresh", true) })
}

// testLateRefusal holds a request of the first account at path until the second has signed in. The request starts before
// the first account expires, or after it.
func testLateRefusal(t *testing.T, path string, after bool) {
	t.Helper()
	s := shikitest.Start(t)
	alice := s.AddUser("alice", "alice-pass")
	s.AddUser("bob", "bob-pass")
	target, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var hold atomic.Value // The path to hold, once.
	hold.Store("")
	held, release := make(chan struct{}), make(chan struct{})
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.URL.Path; hold.CompareAndSwap(p, "") {
			close(held)
			<-release
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)

	store := &backend.MemoryTokens{}
	signaled := make(chan struct{}, 8)
	se := sk.NewSession(front.URL, backend.AuthLogin, store, func() { signaled <- struct{}{} })
	if err := se.Login(ctx, "alice", "alice-pass"); err != nil {
		t.Fatal(err)
	}
	late := make(chan error, 1)
	start := func() {
		hold.Store(path)
		go func() { _, err := se.Library(ctx); late <- err }()
		<-held
	}
	if !after {
		start()
	}
	if err := s.Admin().DeleteUser(ctx, alice); err != nil {
		t.Fatal(err)
	}
	if _, err := se.Me(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("err = %v", err)
	}
	<-signaled
	if after {
		start()
	}

	if err := se.Login(ctx, "bob", "bob-pass"); err != nil {
		t.Fatal(err)
	}
	saved, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	free()
	if err := <-late; !errors.Is(err, backend.ErrNoToken) {
		t.Errorf("the expired account's request ended with %v", err)
	}
	if got, err := store.Load(); err != nil || got != saved {
		t.Errorf("the new account's token was lost: %v", err)
	}
	if u, err := se.Me(ctx); err != nil || u.Name != "bob" {
		t.Errorf("signed in as %q, %v", u.Name, err)
	}
	select {
	case <-signaled:
		t.Error("the new account was reported as expired")
	case <-time.After(50 * time.Millisecond): // The signal has a goroutine of its own.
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

// A Shiki server below the required API level is still recognized with TooOld set; do not proceed to the setup probe.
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
