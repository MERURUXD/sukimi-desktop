package shiki_test

import (
	"context"
	"encoding/json"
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
	"github.com/MERURUXD/shiki/api"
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

func writeAPIError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: msg})
}

func writeAPIJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Once fail marks the current epoch as lost, cached user ID and admin status must be cleared,
// CurrentUser must return ErrNoToken, and an in-flight Me response must not repopulate them.
func TestLostSessionClearsUserAndRejectsStaleMe(t *testing.T) {
	st := newStubAuthServer(t)
	se := sk.NewSession(st.srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, st.admin.Name, "admin-pass"); err != nil {
		t.Fatal(err)
	}
	if !se.Admin() {
		t.Fatal("Admin() = false after admin login, want true")
	}
	if id, err := se.CurrentUser(ctx); err != nil || id != int(st.admin.ID) {
		t.Fatalf("CurrentUser() = (%d, %v), want (%d, nil)", id, err, st.admin.ID)
	}

	// Start an in-flight Me request and pause it before the session is marked lost.
	st.holdMe.Store(true)
	meErr := make(chan error, 1)
	go func() {
		_, err := se.Me(ctx)
		meErr <- err
	}()
	<-st.meHeld

	// Mark the current epoch as lost via an unauthorized response on another request.
	st.failAuth.Store(true)
	if _, err := se.Library(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("Library() after 401 = %v, want ErrNoToken", err)
	}
	if se.Admin() {
		t.Fatal("Admin() = true after session loss, want false")
	}
	if id, err := se.CurrentUser(ctx); !errors.Is(err, backend.ErrNoToken) || id != 0 {
		t.Fatalf("CurrentUser() after session loss = (%d, %v), want (0, ErrNoToken)", id, err)
	}

	// Release the stale in-flight Me response (returning 200 admin); it must be discarded without repopulating cache.
	st.freeMe()
	if err := <-meErr; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("stale Me() after session loss = %v, want ErrNoToken", err)
	}
	if se.Admin() {
		t.Fatal("Admin() = true after stale Me returned on lost session, want false")
	}
	if id, err := se.CurrentUser(ctx); !errors.Is(err, backend.ErrNoToken) || id != 0 {
		t.Fatalf("CurrentUser() after stale Me on lost session = (%d, %v), want (0, ErrNoToken)", id, err)
	}
}

// A Me response from an epoch superseded by SignOut must never write back user ID or admin status.
func TestMeConcurrentWithSignOutDoesNotPollute(t *testing.T) {
	var (
		allowMe  atomic.Bool
		signalMe atomic.Bool
	)
	meEntered := make(chan struct{}, 1)
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/me":
			if signalMe.CompareAndSwap(true, false) {
				meEntered <- struct{}{}
			}
			if allowMe.Load() {
				writeAPIJSON(w, api.User{ID: 42, Name: "fictional-admin", Role: "admin"})
				return
			}
			writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "signed out")
		case "/api/v1/auth/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	const rounds = 500
	for i := range rounds {
		allowMe.Store(true)
		if _, err := se.Me(ctx); err != nil {
			t.Fatalf("round %d: prime Me() = %v", i, err)
		}
		signalMe.Store(true)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = se.Me(ctx)
		}()
		<-meEntered
		allowMe.Store(false)
		if err := se.SignOut(); err != nil {
			t.Fatalf("round %d: SignOut() = %v", i, err)
		}
		<-done

		if se.Admin() {
			t.Fatalf("round %d: Admin() = true after SignOut, want false", i)
		}
		if id, err := se.CurrentUser(ctx); !errors.Is(err, backend.ErrNoToken) || id != 0 {
			t.Fatalf("round %d: CurrentUser() = (%d, %v) after SignOut, want (0, ErrNoToken)", i, id, err)
		}
	}
}

type stubAuthServer struct {
	srv      *httptest.Server
	holdMe   atomic.Bool
	failAuth atomic.Bool
	meHeld   chan struct{}
	meFree   chan struct{}
	freeMe   func()
	admin    api.User
	reader   api.User
}

func newStubAuthServer(t *testing.T) *stubAuthServer {
	t.Helper()
	st := &stubAuthServer{
		meHeld: make(chan struct{}, 1),
		meFree: make(chan struct{}),
		admin:  api.User{ID: 42, Name: "fictional-admin", Role: "admin"},
		reader: api.User{ID: 7, Name: "fictional-reader", Role: "user"},
	}
	st.freeMe = sync.OnceFunc(func() { close(st.meFree) })

	st.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login":
			var req api.Credentials
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.Name {
			case st.admin.Name:
				writeAPIJSON(w, api.Session{AccessToken: "access-admin", RefreshToken: "refresh-admin", User: st.admin})
			case st.reader.Name:
				writeAPIJSON(w, api.Session{AccessToken: "access-reader", RefreshToken: "refresh-reader", User: st.reader})
			default:
				writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "bad login")
			}
		case "/api/v1/auth/refresh":
			if st.failAuth.Load() {
				writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "session expired")
				return
			}
			var req struct {
				RefreshToken string `json:"refreshToken"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.RefreshToken {
			case "refresh-admin":
				writeAPIJSON(w, api.Session{AccessToken: "access-admin", RefreshToken: "refresh-admin-2", User: st.admin})
			case "refresh-reader":
				writeAPIJSON(w, api.Session{AccessToken: "access-reader", RefreshToken: "refresh-reader-2", User: st.reader})
			default:
				writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "invalid refresh")
			}
		case "/api/v1/me":
			if st.holdMe.CompareAndSwap(true, false) {
				st.meHeld <- struct{}{}
				<-st.meFree
				// Return the user corresponding to the Authorization header even if failAuth was later toggled.
				switch r.Header.Get("Authorization") {
				case "Bearer access-admin":
					writeAPIJSON(w, st.admin)
				case "Bearer access-reader":
					writeAPIJSON(w, st.reader)
				default:
					writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "unauthorized")
				}
				return
			}
			if st.failAuth.Load() {
				writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "unauthorized")
				return
			}
			switch r.Header.Get("Authorization") {
			case "Bearer access-admin":
				writeAPIJSON(w, st.admin)
			case "Bearer access-reader":
				writeAPIJSON(w, st.reader)
			default:
				writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "unauthorized")
			}
		case "/api/v1/library":
			if st.failAuth.Load() {
				writeAPIError(w, http.StatusUnauthorized, api.CodeUnauthorized, "session expired")
				return
			}
			writeAPIJSON(w, []api.MangaSummary{})
		case "/api/v1/auth/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(st.srv.Close)
	t.Cleanup(st.freeMe)
	return st
}

// A stale admin Me racing with Login into a non-admin account must return ErrNoToken
// and never overwrite the new account's user ID or admin privilege.
func TestMeConcurrentWithAccountSwitchDoesNotPollute(t *testing.T) {
	t.Run("held", func(t *testing.T) {
		st := newStubAuthServer(t)
		se := sk.NewSession(st.srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
		if err := se.Login(ctx, st.admin.Name, "admin-pass"); err != nil {
			t.Fatal(err)
		}

		st.holdMe.Store(true)
		meErr := make(chan error, 1)
		go func() {
			_, err := se.Me(ctx)
			meErr <- err
		}()
		<-st.meHeld

		if err := se.Login(ctx, st.reader.Name, "reader-pass"); err != nil {
			t.Fatal(err)
		}
		st.freeMe()
		if err := <-meErr; !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("stale admin Me() = %v, want ErrNoToken", err)
		}
		if se.Admin() {
			t.Fatal("Admin() = true after switching to non-admin, want false")
		}
		if id, err := se.CurrentUser(ctx); err != nil || id != int(st.reader.ID) {
			t.Fatalf("CurrentUser() = (%d, %v), want (%d, nil)", id, err, st.reader.ID)
		}
	})

	t.Run("concurrent", func(t *testing.T) {
		st := newStubAuthServer(t)
		se := sk.NewSession(st.srv.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
		const rounds = 200
		for i := range rounds {
			if err := se.Login(ctx, st.admin.Name, "admin-pass"); err != nil {
				t.Fatalf("round %d: admin login = %v", i, err)
			}
			start := make(chan struct{})
			done := make(chan struct{})
			go func() {
				defer close(done)
				<-start
				_, _ = se.Me(ctx)
			}()
			close(start)
			if err := se.Login(ctx, st.reader.Name, "reader-pass"); err != nil {
				t.Fatalf("round %d: reader login = %v", i, err)
			}
			<-done

			if se.Admin() {
				t.Fatalf("round %d: Admin() = true after switching to non-admin, want false", i)
			}
			if id, err := se.CurrentUser(ctx); err != nil || id != int(st.reader.ID) {
				t.Fatalf("round %d: CurrentUser() = (%d, %v), want (%d, nil)", i, id, err, st.reader.ID)
			}
		}
	})
}

// Restore must bind SetSession, Me, cache writes, and takeSaveErr to the same epoch so a
// concurrent SignOut or Login causes Restore to fail with ErrNoToken without polluting state.
func TestRestoreSupersededBySignOutOrLoginDoesNotPollute(t *testing.T) {
	t.Run("SignOut", func(t *testing.T) {
		st := newStubAuthServer(t)
		store := &backend.MemoryTokens{}
		_ = store.Save("refresh-admin")
		se := sk.NewSession(st.srv.URL, backend.AuthLogin, store, nil)

		st.holdMe.Store(true)
		restoreErr := make(chan error, 1)
		go func() {
			restoreErr <- se.Restore(ctx)
		}()
		<-st.meHeld

		if err := se.SignOut(); err != nil {
			t.Fatal(err)
		}
		st.freeMe()
		if err := <-restoreErr; !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("Restore() superseded by SignOut = %v, want ErrNoToken", err)
		}
		if se.Admin() {
			t.Fatal("Admin() = true after SignOut superseded Restore, want false")
		}
		if id, err := se.CurrentUser(ctx); !errors.Is(err, backend.ErrNoToken) || id != 0 {
			t.Fatalf("CurrentUser() after SignOut superseded Restore = (%d, %v), want (0, ErrNoToken)", id, err)
		}
	})

	t.Run("Login", func(t *testing.T) {
		st := newStubAuthServer(t)
		store := &backend.MemoryTokens{}
		_ = store.Save("refresh-admin")
		se := sk.NewSession(st.srv.URL, backend.AuthLogin, store, nil)

		st.holdMe.Store(true)
		restoreErr := make(chan error, 1)
		go func() {
			restoreErr <- se.Restore(ctx)
		}()
		<-st.meHeld

		if err := se.Login(ctx, st.reader.Name, "reader-pass"); err != nil {
			t.Fatal(err)
		}
		st.freeMe()
		if err := <-restoreErr; !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("Restore() superseded by Login = %v, want ErrNoToken", err)
		}
		if se.Admin() {
			t.Fatal("Admin() = true after non-admin Login superseded admin Restore, want false")
		}
		if id, err := se.CurrentUser(ctx); err != nil || id != int(st.reader.ID) {
			t.Fatalf("CurrentUser() after Login superseded Restore = (%d, %v), want (%d, nil)", id, err, st.reader.ID)
		}
	})
}

// No-auth (local) sessions continue caching user ID and admin status within the same epoch.
func TestNoAuthMeAndCurrentUserStillCache(t *testing.T) {
	var meCalls atomic.Int32
	se := sk.NewLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me" {
			meCalls.Add(1)
			writeAPIJSON(w, api.User{ID: 9, Name: "fictional-local", Role: "admin"})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	if err := se.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if !se.Admin() {
		t.Fatal("Admin() = false on local admin session, want true")
	}
	if id, err := se.CurrentUser(ctx); err != nil || id != 9 {
		t.Fatalf("CurrentUser() = (%d, %v), want (9, nil)", id, err)
	}
	if n := meCalls.Load(); n != 1 {
		t.Fatalf("/api/v1/me called %d times, want 1 (cached)", n)
	}
}

type heldTokenLoad struct {
	backend.MemoryTokens
	loading, resume chan struct{}
}

func (s *heldTokenLoad) Load() (string, error) {
	token, err := s.MemoryTokens.Load()
	close(s.loading)
	<-s.resume
	return token, err
}

func TestRestoreSupersededDuringTokenLoad(t *testing.T) {
	st := newStubAuthServer(t)
	store := &heldTokenLoad{loading: make(chan struct{}), resume: make(chan struct{})}
	_ = store.Save("refresh-admin")
	se := sk.NewSession(st.srv.URL, backend.AuthLogin, store, nil)
	done := make(chan error, 1)
	go func() { done <- se.Restore(ctx) }()
	<-store.loading
	err := se.Login(ctx, st.reader.Name, "reader-pass")
	close(store.resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, backend.ErrNoToken) {
		t.Fatalf("restore = %v", err)
	}
	if user, err := se.Me(ctx); err != nil || user.ID != st.reader.ID || se.Admin() {
		t.Fatalf("unexpected current user %v, %v", user.ID, err)
	}
}
