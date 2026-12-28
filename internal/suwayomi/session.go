package suwayomi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// Authentication responses may contain tokens or echoed credentials. Preserve the error chain, but expose only the HTTP status when available.
// Leave oversized responses unwrapped: they contain no response text, the UI can show the response-size message, and errors.As still exposes the status.
func authResponseError(err error) error {
	var status *graphql.HTTPError
	var list gqlerror.List
	switch {
	case errors.Is(err, backend.ErrResponseTooLarge):
		return err
	case errors.As(err, &status):
		return &backend.AuthResponseError{StatusCode: status.StatusCode, Err: err}
	case errors.As(err, &list):
		return &backend.AuthResponseError{Err: err}
	}
	return err
}

const (
	// Refresh this far ahead of expiry, matching the web client.
	refreshLeeway = time.Minute
	// If the token does not provide a usable expiry, use the server's default of five minutes.
	defaultAccessTTL = 5 * time.Minute
)

var _ backend.Conn = (*Session)(nil)

// Session keeps the Suwayomi access token in memory and renews it with the refresh token from TokenStore.
// Session implements graphql.Client and supports concurrent use. In login mode, retry an unauthorized request at most once after refresh, and only without a usable GraphQL result.
type Session struct {
	base   string
	auth   backend.AuthKind
	store  backend.TokenStore
	http   *http.Client
	anon   graphql.Client
	now    func() time.Time
	signal func() // Notifies the caller when the refresh token is rejected and sign-in is required; may be nil.

	refreshMu sync.Mutex // Serializes refresh requests within this session.

	mu      sync.Mutex
	access  string
	expires time.Time
	epoch   int // Advances on successful login or when the session is cleared, including after a rejected refresh. Do not replay requests from earlier epochs.

	// Reuse the cached account (see CurrentUser) only when userKnown is true and userEpoch matches epoch.
	user      int
	userEpoch int
	userKnown bool
}

// NewSession connects to Suwayomi. After a rejected refresh clears the current session, a non-nil onSignedOut runs on the refresh caller with refreshMu held and mu released.
func NewSession(base string, auth backend.AuthKind, store backend.TokenStore, onSignedOut func()) *Session {
	base = strings.TrimRight(base, "/")
	hc := serverHTTPClient(30 * time.Second)
	return &Session{
		base:   base,
		auth:   auth,
		store:  store,
		http:   hc,
		anon:   gqlClient(base+"/api/graphql", bearer{hc, ""}),
		now:    time.Now,
		signal: onSignedOut,
	}
}

func serverHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !sameOriginURL(req.URL, via[0].URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

func sameOriginURL(a, b *url.URL) bool {
	return a != nil && b != nil &&
		strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Host, b.Host) &&
		a.User == nil && b.User == nil
}

func Probe(ctx context.Context, base string) (backend.ServerInfo, error) {
	return probe(ctx, base, serverHTTPClient(15*time.Second))
}

func probe(ctx context.Context, base string, hc *http.Client) (backend.ServerInfo, error) {
	base = strings.TrimRight(base, "/")
	c := gqlClient(base+"/api/graphql", bearer{hc, ""})
	about, err := AboutServer(ctx, c)
	if err != nil {
		if isHTTPStatus(err, http.StatusUnauthorized) {
			// An HTTP 401 on the anonymous version query is treated as unsupported BASIC_AUTH.
			return backend.ServerInfo{}, backend.ErrUnsupportedAuth
		}
		return backend.ServerInfo{}, authResponseError(err)
	}
	info := backend.ServerInfo{
		Name: about.AboutServer.Name, Version: about.AboutServer.Version, MinVersion: MinServerVersion,
		Instance: backend.SuwayomiAt(base),
	}
	old, known := ServerTooOld(info.Version)
	info.TooOld, info.VersionUnknown = old, !known
	mode, err := ServerAuthMode(ctx, c)
	switch {
	case err == nil && mode.Settings.AuthMode == AuthModeNone:
		info.Auth = backend.AuthNone
	case err == nil:
		return info, backend.ErrUnsupportedAuth
	case isUnauthorized(err):
		// An unauthorized response to the anonymous auth-mode query implies login is required. Login verifies the mode after sign-in.
		info.Auth = backend.AuthLogin
	default:
		return info, authResponseError(err)
	}
	return info, nil
}

// Login does not retain the password.
func (s *Session) Login(ctx context.Context, username, password string) error {
	epoch := s.currentEpoch()
	r, err := Login(ctx, s.anon, username, password)
	if err != nil {
		var gqlErrs gqlerror.List
		if errors.As(err, &gqlErrs) {
			return backend.ErrBadLogin
		}
		return authResponseError(err)
	}
	// The anonymous probe cannot distinguish UI_LOGIN from SIMPLE_LOGIN. SIMPLE_LOGIN tokens are not accepted as bearer tokens.
	if s.currentEpoch() != epoch {
		return backend.ErrNoToken
	}
	mode, err := ServerAuthMode(ctx, s.graphQLClient(r.Login.AccessToken))
	if err != nil {
		if isUnauthorized(err) {
			return backend.ErrUnsupportedAuth
		}
		return authResponseError(err)
	}
	if mode.Settings.AuthMode != AuthModeUiLogin {
		return backend.ErrUnsupportedAuth
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		return backend.ErrNoToken
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.store.Save(r.Login.RefreshToken); err != nil {
		return &backend.TokenSaveError{Err: err}
	}
	s.epoch++
	s.setAccess(r.Login.AccessToken)
	return nil
}

// Restore does nothing without login. Otherwise it obtains a usable token, refreshing from TokenStore if needed. A rejected refresh returns ErrNoToken; store read errors are propagated.
func (s *Session) Restore(ctx context.Context) error {
	if s.auth == backend.AuthNone {
		return nil
	}
	_, err := s.refreshAt(ctx, "", s.currentEpoch())
	return err
}

func (s *Session) SignOut() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signOutLocked()
}

func (s *Session) signOutLocked() error {
	s.epoch++
	s.access, s.expires = "", time.Time{}
	return s.store.Clear()
}

// AccessToken returns an empty string for a server without login.
func (s *Session) AccessToken(ctx context.Context) (string, error) {
	tok, _, err := s.tokenAndEpoch(ctx)
	return tok, err
}

func (s *Session) Reject(token string) {
	s.rejectAt(token, s.currentEpoch())
}

func (s *Session) rejectAt(token string, epoch int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch == epoch && token != "" && s.access == token {
		s.access, s.expires = "", time.Time{}
	}
}

// refreshAt reuses a still-fresh access token that differs from stale, avoiding a second refresh after waiting for the lock.
func (s *Session) refreshAt(ctx context.Context, stale string, epoch int) (string, error) {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	s.mu.Lock()
	if s.epoch != epoch {
		s.mu.Unlock()
		return "", backend.ErrNoToken
	}
	if s.access != "" && s.access != stale && s.now().Add(refreshLeeway).Before(s.expires) {
		tok := s.access
		s.mu.Unlock()
		return tok, nil
	}
	rt, err := s.store.Load()
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	r, err := RefreshToken(ctx, s.anon, rt)
	if err != nil {
		var gqlErrs gqlerror.List
		if !errors.As(err, &gqlErrs) && !isHTTPStatus(err, http.StatusUnauthorized) {
			// Only GraphQL error lists and HTTP 401 clear the login state. Keep it on other failures so a later request can retry.
			return "", authResponseError(err)
		}
		s.mu.Lock()
		if s.epoch != epoch {
			s.mu.Unlock()
			return "", backend.ErrNoToken
		}
		s.signOutLocked()
		s.mu.Unlock()
		if s.signal != nil {
			s.signal()
		}
		return "", backend.ErrNoToken
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		return "", backend.ErrNoToken
	}
	s.setAccess(r.RefreshToken.AccessToken)
	return s.access, nil
}

// setAccess must be called with mu held.
func (s *Session) setAccess(tok string) {
	s.access = tok
	s.expires = s.now().Add(defaultAccessTTL)
	if exp, ok := jwtExpiry(tok); ok {
		s.expires = exp
	}
}

func (s *Session) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	return s.makeRequestAt(ctx, s.currentEpoch(), req, resp)
}

func (s *Session) makeRequestAt(ctx context.Context, epoch int, req *graphql.Request, resp *graphql.Response) error {
	tok, err := s.tokenAt(ctx, epoch)
	if err != nil {
		return err
	}
	do := func(token string) (graphql.Response, json.RawMessage, error) {
		var data json.RawMessage
		wire := graphql.Response{Data: &data}
		err := s.graphQLClient(token).MakeRequest(ctx, req, &wire)
		return wire, data, err
	}
	wire, data, err := do(tok)
	if s.currentEpoch() != epoch {
		return backend.ErrNoToken
	}
	// A partial result may already reflect a write. Do not replay the request just because another field returned an error.
	if s.auth == backend.AuthLogin && isUnauthorized(err) && !hasGraphQLResult(data) {
		s.rejectAt(tok, epoch)
		tok, err = s.refreshAt(ctx, tok, epoch)
		if err != nil {
			return err
		}
		if s.currentEpoch() != epoch {
			return backend.ErrNoToken
		}
		wire, data, err = do(tok)
	}
	if s.currentEpoch() != epoch {
		return backend.ErrNoToken
	}
	if err != nil || len(data) == 0 {
		resp.Errors, resp.Extensions = wire.Errors, wire.Extensions
		return err
	}
	if err := json.Unmarshal(data, &resp.Data); err != nil {
		resp.Errors, resp.Extensions = wire.Errors, wire.Extensions
		return err
	}
	if s.currentEpoch() != epoch {
		return backend.ErrNoToken
	}
	resp.Errors, resp.Extensions = wire.Errors, wire.Extensions
	return nil
}

type epochClient struct {
	s     *Session
	epoch int
}

func (c epochClient) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	return c.s.makeRequestAt(ctx, c.epoch, req, resp)
}

func (s *Session) clientAt(epoch int) graphql.Client {
	return epochClient{s: s, epoch: epoch}
}

func (s *Session) graphQLClient(token string) graphql.Client {
	return gqlClient(s.base+"/api/graphql", bearer{s.http, token})
}

func hasGraphQLResult(data json.RawMessage) bool {
	if len(data) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return true
	}
	for _, value := range fields {
		if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return true
		}
	}
	return false
}

func (s *Session) Fetch(ctx context.Context, path string) ([]byte, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, backend.ErrInvalidFilePath
	}
	get := func(tok string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, nil)
		if err != nil {
			return nil, err
		}
		return bearer{s.http, tok}.Do(req)
	}
	tok, epoch, err := s.tokenAndEpoch(ctx)
	if err != nil {
		return nil, err
	}
	res, err := get(tok)
	if err == nil && res.StatusCode == http.StatusUnauthorized && s.auth == backend.AuthLogin {
		res.Body.Close()
		s.rejectAt(tok, epoch)
		if tok, err = s.refreshAt(ctx, tok, epoch); err != nil {
			return nil, err
		}
		if s.currentEpoch() != epoch {
			return nil, backend.ErrNoToken
		}
		res, err = get(tok)
	}
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if s.currentEpoch() != epoch {
		return nil, backend.ErrNoToken
	}
	if res.StatusCode != http.StatusOK {
		return nil, &backend.FileStatusError{Path: path, Status: res.Status}
	}
	data, err := backend.ReadFile(res.Body)
	if s.currentEpoch() != epoch {
		return nil, backend.ErrNoToken
	}
	return data, err
}

func (s *Session) tokenAt(ctx context.Context, epoch int) (string, error) {
	s.mu.Lock()
	if s.epoch != epoch {
		s.mu.Unlock()
		return "", backend.ErrNoToken
	}
	if s.auth == backend.AuthNone {
		s.mu.Unlock()
		return "", nil
	}
	tok, ok := s.access, s.access != "" && s.now().Add(refreshLeeway).Before(s.expires)
	s.mu.Unlock()
	if ok {
		return tok, nil
	}
	return s.refreshAt(ctx, tok, epoch)
}

func (s *Session) tokenAndEpoch(ctx context.Context) (string, int, error) {
	s.mu.Lock()
	epoch := s.epoch
	if s.auth == backend.AuthNone {
		s.mu.Unlock()
		return "", epoch, nil
	}
	tok, ok := s.access, s.access != "" && s.now().Add(refreshLeeway).Before(s.expires)
	s.mu.Unlock()
	if ok {
		return tok, epoch, nil
	}
	tok, err := s.refreshAt(ctx, tok, epoch)
	return tok, epoch, err
}

func (s *Session) currentEpoch() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

func (s *Session) Live() *Live { return &Live{URL: s.base, Tokens: s} }

type bearer struct {
	c     *http.Client
	token string
}

// Do sends the request with a bearer token when one is available and limits the response body to backend.MaxResponseBytes.
// genqlient decodes the entire JSON response into memory, so bound the body before decoding.
// Return after receiving the headers so Fetch can refresh or report an HTTP error without waiting for the error body.
func (b bearer) Do(r *http.Request) (*http.Response, error) {
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	res, err := b.c.Do(r)
	if err != nil {
		return nil, err
	}
	res.Body = backend.LimitBody(res.Body)
	return res, nil
}

// graphQLDoer adapts bearer for genqlient: it reads non-200 bodies and returns the same *graphql.HTTPError shape.
// Do not hand the body back to genqlient for a second full read; a response near the cap would then occupy memory twice.
type graphQLDoer struct{ bearer }

func gqlClient(url string, b bearer) graphql.Client { return graphql.NewClient(url, graphQLDoer{b}) }

func (d graphQLDoer) Do(r *http.Request) (*http.Response, error) {
	res, err := d.bearer.Do(r)
	if err != nil || res.StatusCode == http.StatusOK {
		return res, err
	}
	// genqlient turns a failed error-body read into text in HTTPError, which loses the response-size error identity.
	// Return a typed oversized-response error so the UI can localize it instead of displaying the raw diagnostic.
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if errors.Is(err, backend.ErrResponseTooLarge) {
		return nil, oversizeStatus{&graphql.HTTPError{StatusCode: res.StatusCode}}
	}
	if err != nil {
		body = []byte(fmt.Sprintf("<unreadable: %v>", err))
	}
	return nil, httpError(res.StatusCode, body)
}

// httpError mirrors the non-200 handling in genqlient v0.8.1's MakeRequest (graphql/client.go).
// Decode a GraphQL response when possible; otherwise use the whole body as a single error message. genqlient propagates errors returned by Do as-is.
func httpError(status int, body []byte) *graphql.HTTPError {
	var resp graphql.Response
	if err := json.Unmarshal(body, &resp); err != nil {
		return &graphql.HTTPError{StatusCode: status, Response: graphql.Response{Errors: gqlerror.List{&gqlerror.Error{Message: string(body)}}}}
	}
	return &graphql.HTTPError{StatusCode: status, Response: resp}
}

// oversizeStatus unwraps only to backend.ErrResponseTooLarge, so the UI can show a single localized message.
// It separately exposes *graphql.HTTPError through errors.As for status checks, including auth expiry, without adding a second displayed cause.
type oversizeStatus struct{ status *graphql.HTTPError }

func (e oversizeStatus) Error() string { return backend.ErrResponseTooLarge.Error() }
func (e oversizeStatus) Unwrap() error { return backend.ErrResponseTooLarge }
func (e oversizeStatus) As(target any) bool {
	if p, ok := target.(**graphql.HTTPError); ok {
		*p = e.status
		return true
	}
	return false
}

// Suwayomi can report an expired login as a GraphQL Unauthorized error in an HTTP 200 response.
func isUnauthorized(err error) bool {
	if err == nil {
		return false
	}
	if isHTTPStatus(err, http.StatusUnauthorized) {
		return true
	}
	var list gqlerror.List
	if errors.As(err, &list) {
		for _, e := range list {
			if strings.Contains(e.Message, "Unauthorized") {
				return true
			}
		}
	}
	return false
}

func isHTTPStatus(err error, code int) bool {
	var h *graphql.HTTPError
	return errors.As(err, &h) && h.StatusCode == code
}

// jwtExpiry reads exp only to schedule refresh; it does not validate the JWT signature.
func jwtExpiry(tok string) (time.Time, bool) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var c struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(b, &c) != nil || c.Exp == 0 {
		return time.Time{}, false
	}
	return time.Unix(c.Exp, 0), true
}
