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

// genqlient can buffer an oversized JSON body during decode, so apply the response-size limit before decoding.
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
	// Untimed: scanning a response this large can outlast Probe's limit under -race on a busy machine.
	if _, err := probe(t.Context(), srv.URL, serverHTTPClient(0)); !errors.Is(err, backend.ErrResponseTooLarge) {
		t.Fatalf("An oversized response should return ErrResponseTooLarge, got %v", err)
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
		t.Fatal("The refresh failure did not preserve the security state and original cause")
	}
	if strings.Contains(err.Error(), private) {
		t.Fatal("The refresh error exposed the raw response")
	}
}

func TestLoginKeepsOnlyRefreshToken(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, store, _ := loggedIn(t, f)
	saved, _ := store.Load()
	if saved != f.RefreshToken() || strings.Contains(saved, apitest.Password) {
		t.Errorf("Stored %q locally; only the refresh token should be saved", saved)
	}
	r, err := Library(context.Background(), s)
	if err != nil || len(r.Mangas.Nodes) != 3 {
		t.Fatalf("Query library after sign-in: %v", err)
	}
	if !strings.HasPrefix(f.LastAuth(), "Bearer ") {
		t.Errorf("Authorization header = %q", f.LastAuth())
	}
}

func TestBadLogin(t *testing.T) {
	srv := httptest.NewServer(apitest.New("UI_LOGIN"))
	defer srv.Close()
	store := &backend.MemoryTokens{}
	err := NewSession(srv.URL, backend.AuthLogin, store, nil).Login(context.Background(), apitest.Username, "wrong")
	if !errors.Is(err, backend.ErrBadLogin) {
		t.Errorf("Unexpected result with the wrong password: %v", err)
	}
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Error("A token was persisted despite failed sign-in")
	}
}

func TestSimpleLoginUnsupported(t *testing.T) {
	srv := httptest.NewServer(apitest.New("SIMPLE_LOGIN"))
	defer srv.Close()
	store := &backend.MemoryTokens{}
	err := NewSession(srv.URL, backend.AuthLogin, store, nil).Login(context.Background(), apitest.Username, apitest.Password)
	if !errors.Is(err, backend.ErrUnsupportedAuth) {
		t.Errorf("Unexpected sign-in result for a SIMPLE_LOGIN server: %v", err)
	}
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Error("An unsupported sign-in method left a token behind")
	}
}

func TestExpiredTokenRetriesOnce(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	r, err := Library(context.Background(), s)
	if err != nil {
		t.Fatalf("Request failed after token expiry: %v", err)
	}
	if len(r.Mangas.Nodes) != 3 || len(r.Categories.Nodes) != 3 {
		t.Fatal("The retry after refresh did not populate the query result")
	}
	if n := f.Refreshes(); n != 1 {
		t.Errorf("Unexpected number of refreshes: %d", n)
	}
}

func TestRenewsBeforeExpiry(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	first, _ := s.AccessToken(context.Background())
	s.now = func() time.Time { return time.Now().Add(f.TTL - 30*time.Second) }
	second, err := s.AccessToken(context.Background())
	if err != nil || second == first || f.Refreshes() != 1 {
		t.Errorf("The token was not refreshed ahead of expiry: %v, %d refreshes", err, f.Refreshes())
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
		t.Errorf("Ten concurrent requests performed %d refreshes", n)
	}
}

func TestRevokedRefreshSignsOut(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	srv := httptest.NewServer(f)
	defer srv.Close()
	store := &backend.MemoryTokens{}
	// onSignedOut runs in the background (see session.go); access shared test state atomically.
	var signedOut atomic.Bool
	s := NewSession(srv.URL, backend.AuthLogin, store, func() { signedOut.Store(true) })
	s.Login(context.Background(), apitest.Username, apitest.Password)
	f.RevokeRefresh()
	f.ExpireAll()
	_, err := Library(context.Background(), s)
	if !errors.Is(err, backend.ErrNoToken) || !signedOut.Load() {
		t.Errorf("Unexpected revoked refresh token result: %v, sign-in prompt %v", err, signedOut.Load())
	}
	if _, err := store.Load(); !errors.Is(err, backend.ErrNoToken) {
		t.Error("The revoked refresh token was not removed")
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
		t.Errorf("A stopped server returned %v, want a network error", err)
	}
	if _, err := store.Load(); err != nil {
		t.Error("Server downtime caused the sign-in token to be removed")
	}
}

func TestRestore(t *testing.T) {
	_, store, url := loggedIn(t, apitest.New("UI_LOGIN"))
	s := NewSession(url, backend.AuthLogin, store, nil) // Simulate a restart with no access token in memory.
	if err := s.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSession(url, backend.AuthLogin, &backend.MemoryTokens{}, nil).AccessToken(context.Background()); !errors.Is(err, backend.ErrNoToken) {
		t.Errorf("Unexpected result without a saved token: %v", err)
	}
}

func TestFetchCover(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	b, err := s.Fetch(context.Background(), "/api/v1/manga/1/thumbnail")
	if err != nil || !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Errorf("Fetch cover after token expiry: %v", err)
	}

	none := httptest.NewServer(apitest.New("NONE"))
	defer none.Close()
	if _, err := NewSession(none.URL, backend.AuthNone, &backend.MemoryTokens{}, nil).Fetch(context.Background(), "/api/v1/manga/1/thumbnail"); err != nil {
		t.Errorf("Fetch cover from a server without sign-in: %v", err)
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
		t.Fatalf("Cross-origin fake server received %d requests, want 0; request failed=%v", n, err != nil)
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
		t.Fatal("Sign-in to the fake server failed")
	}
	s.Reject(must(s.AccessToken(ctx)))
	result := make(chan error, 1)
	go func() {
		_, err := StartSync(ctx, s, backend.DownloadSettingsAccess{UserID: 7})
		result <- err
	}()
	awaitFakeRequest(t, ctx, started)
	if err := s.Login(ctx, apitest.Username, apitest.Password); err != nil {
		t.Fatal("Signing in again to the fake server failed")
	}
	unblock()
	select {
	case err := <-result:
		if n := writes.Load(); n != 0 || !errors.Is(err, backend.ErrNoToken) {
			t.Fatalf("After signing in again, the old write was sent %d times, want 0; returned session-expired error=%v", n, errors.Is(err, backend.ErrNoToken))
		}
	case <-ctx.Done():
		t.Fatal("The old write did not finish")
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
			t.Error("A sign-in result that arrives after sign-out should be discarded")
		}
	case <-ctx.Done():
		t.Fatal("The sign-in request did not finish")
	}
	if _, err := s.AccessToken(ctx); !errors.Is(err, backend.ErrNoToken) {
		t.Error("A late response restored the session after sign-out")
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
				t.Fatal("Sign-in to the fake server failed")
			}
			err := tc.write(t.Context(), s)
			if n := writes.Load(); n != 1 || err == nil {
				t.Fatalf("A partly applied mutation was sent %d times, want 1; request failed=%v", n, err != nil)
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
		t.Fatal("The fake server did not receive the expected request")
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

// Report local token-deletion failure without retaining the active session; the next launch will still try the persisted token.
func TestSignOutReportsTokenClearFailure(t *testing.T) {
	s := NewSession("https://example.invalid", backend.AuthLogin, &clearFails{}, nil)
	if err := s.SignOut(); err == nil {
		t.Fatal("SignOut should report an error when the token cannot be removed")
	}
}

// An oversized error response must classify as ErrResponseTooLarge while retaining the status for authentication handling.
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
		t.Fatalf("An oversized 401 response should both match ErrResponseTooLarge and indicate authentication expired, got %v", err)
	}
	if strings.Contains(err.Error(), "aaaa") {
		t.Fatal("The error exposed the response body")
	}
}

// When file headers show 401, refresh promptly without waiting on an error body that could stall or exceed the size cap.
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
		t.Fatalf("When a 401 body stalls, the client should refresh from the response headers and fetch the cover: %v", err)
	}
}

// Do returns a *graphql.HTTPError after reading the error body instead of handing that body to genqlient to read again.
// Match genqlient's error shape: decode GraphQL errors and otherwise use the body as the message.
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
			t.Fatalf("%q: handed the error response back to genqlient to read", tc.body)
		}
		var h *graphql.HTTPError
		if !errors.As(err, &h) || h.StatusCode != http.StatusInternalServerError ||
			len(h.Response.Errors) != 1 || h.Response.Errors[0].Message != tc.msg {
			t.Fatalf("%q: expected HTTPError with status 500 and message %q, got %#v", tc.body, tc.msg, err)
		}
		c := gqlClient(srv.URL, bearer{c: srv.Client()})
		err = c.MakeRequest(t.Context(), &graphql.Request{Query: "{ aboutServer { name } }"}, &graphql.Response{})
		if !errors.As(err, &h) || h.StatusCode != http.StatusInternalServerError || h.Response.Errors[0].Message != tc.msg {
			t.Fatalf("%q: genqlient should return HTTPError unchanged, got %v", tc.body, err)
		}
		srv.Close()
	}
}

// Preserve both an oversized login reply and its status, rather than wrapping it in an authentication error that hides the size failure.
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
		t.Fatalf("An oversized error response was wrapped as an authentication response error: %v", err)
	}
	if !errors.Is(err, backend.ErrResponseTooLarge) || !isHTTPStatus(err, http.StatusBadGateway) {
		t.Fatalf("Expected ErrResponseTooLarge with HTTP status 502 still available, got %v", err)
	}
}
