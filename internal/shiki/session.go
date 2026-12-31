// Package shiki implements backend.Conn for Shiki servers using the Shiki repository's client package.
package shiki

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Name is the server name that Probe accepts from /info.
const Name = "Shiki"

// ErrNotShiki indicates that /info did not identify a Shiki instance; the caller can try another backend, typically Suwayomi.
var ErrNotShiki = errors.New("not a Shiki server")

const probeTimeout = 15 * time.Second

// requestTimeout bounds ordinary requests through response body reads, so a half-open connection after sleep or NAT expiry cannot leave the UI waiting indefinitely.
// Event streams and backup requests skip this deadline. Backup uploads have a separate 256 MiB limit; exports are streamed.
var requestTimeout = 60 * time.Second

// newHTTP leaves the client-wide timeout unset so it does not cut off event streams. deadlines sets the timeout per request.
// Response headers have their own timeout. Only same-origin redirects are followed, so tokens are not sent to a different origin.
func newHTTP() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: deadlines{t}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !sameOrigin(req.URL, via[0].URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// deadlines applies requestTimeout and the backend.MaxResponseBytes body limit to ordinary requests. The body wrapper cancels the timeout context on Close.
type deadlines struct{ next http.RoundTripper }

func (d deadlines) RoundTrip(req *http.Request) (*http.Response, error) {
	// Classify a redirect by the original path. A caller expecting JSON still does so if the request redirects to a backup or event endpoint, so keep its limits.
	first := req
	for first.Response != nil && first.Response.Request != nil {
		first = first.Response.Request
	}
	path := first.URL.Path
	if untimed(path) {
		resp, err := d.next.RoundTrip(req)
		if err == nil && !streamed(path) {
			resp.Body = backend.LimitBody(resp.Body)
		}
		return resp, err
	}
	ctx, cancel := context.WithTimeout(req.Context(), requestTimeout)
	resp, err := d.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	// The client decodes JSON into memory. Limit ordinary response bodies to backend.MaxResponseBytes.
	resp.Body = &cancelBody{backend.LimitBody(resp.Body), cancel}
	return resp, nil
}

// untimed identifies requests exempt from requestTimeout: persistent event streams and potentially long backup operations.
func untimed(path string) bool {
	return strings.HasSuffix(path, "/events") || strings.Contains(path, "/backup/")
}

// streamed identifies responses exempt from the body-size limit: event streams and exported backup files.
// Backup validation, import, and preview still return JSON and retain the limit.
func streamed(path string) bool {
	return strings.HasSuffix(path, "/events") || strings.HasSuffix(path, "/backup/export")
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host) && a.User == nil && b.User == nil
}

// minAPILevel is the oldest Shiki API this client supports. Level 1 adds the first unread chapter to summaries; level 2 lets imports specify a Suwayomi account.
// Use the API level instead of version strings (development builds report dev). Older servers are marked unsupported, with no compatibility fallback.
const minAPILevel = 2

// Probe recognizes Shiki by its /info name and a nonempty instance ID. An unrecognized response returns ErrNotShiki.
// Transport, context, and oversized-response failures are returned as-is. HTTP 429 and 5xx errors do not fall back.
func Probe(ctx context.Context, base string) (backend.ServerInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return probe(ctx, remote(base)())
}

// ProbeLocal identifies an embedded Shiki instance through its in-process HTTP handler.
func ProbeLocal(ctx context.Context, h http.Handler) (backend.ServerInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return probe(ctx, inProcess(h)())
}

func probe(ctx context.Context, c *client.Client) (backend.ServerInfo, error) {
	info, err := c.Info(ctx)
	var ue *url.Error
	var ne net.Error
	var ce *client.Error
	switch {
	case errors.As(err, &ue) || errors.As(err, &ne) || ctx.Err() != nil || errors.Is(err, backend.ErrResponseTooLarge):
		// Report oversized responses as-is rather than trying Suwayomi as a fallback.
		return backend.ServerInfo{}, err
	case errors.As(err, &ce) && (ce.Status >= 500 || ce.Status == http.StatusTooManyRequests):
		// A server or reverse proxy may be temporarily unable to answer. Retrying as Suwayomi could mask this as an authentication error.
		// Still allow fallback on 401 or 403: Suwayomi with BASIC_AUTH can require credentials even for /info.
		return backend.ServerInfo{}, serverError(err)
	case err != nil || info.Name != Name || info.InstanceID == "":
		return backend.ServerInfo{}, ErrNotShiki
	}
	out := backend.ServerInfo{
		Name: info.Name, Version: info.Version, Auth: backend.AuthLogin,
		Instance: backend.Instance{Kind: backend.Shiki, ID: info.InstanceID},
	}
	if info.APILevel < minAPILevel {
		out.TooOld = true
		return out, nil
	}
	if !info.AuthRequired {
		out.Auth = backend.AuthNone
	}
	if info.SetupRequired {
		return out, backend.ErrSetupRequired
	}
	return out, nil
}

// dial creates a fresh client for each sign-in epoch, using either the network or an in-process handler.
type dial func() *client.Client

func remote(base string) dial {
	base = strings.TrimRight(base, "/")
	return func() *client.Client { return client.New(base, newHTTP()) }
}

func inProcess(h http.Handler) dial {
	return func() *client.Client { return client.NewInProcess(h) }
}

// Session connects to Shiki and attempts to persist each rotated refresh token.
// Signing in and signing out replace the client, so nothing the old one still has in flight can act for the next account.
type Session struct {
	dial     dial
	auth     backend.AuthKind
	embedded bool
	store    backend.TokenStore
	signal   func()

	mu    sync.Mutex
	epoch int
	c     *client.Client
	user  int64
	lost  bool // The current sign-in epoch has already been marked invalid.
	// saveErr is the pending token-store write failure consumed by Login or Restore.
	saveErr error
	admin   bool // The current account's administrator status, tracked with its user ID.
	// names keeps the last fetched source names as a fallback when the directory is unavailable. Replace the whole map, never mutate it in place.
	names map[int64]string

	capability *apiCapability
	// downloadCovers caches mangaID -> cover URL for DownloadQueue within the current sign-in epoch,
	// bounded by downloadCoverCacheCap and invalidated on SignOut, SSE reconnect, and manga change events.
	downloadCovers      map[int]string
	downloadCoversEpoch int
	downloadCoversGen   uint64
	// readingCtx bounds in-flight ReadingTimeline calls (probe and request)
	// to the current sign-in epoch. SignOut and ChangePassword cancel and replace it.
	readingCtx    context.Context
	cancelReading context.CancelFunc
}

const downloadCoverCacheCap = 2048

// NewSession connects to remote Shiki. A non-nil onSignedOut runs in a background goroutine when an authenticated session first becomes invalid, not on explicit SignOut.
func NewSession(base string, auth backend.AuthKind, store backend.TokenStore, onSignedOut func()) *Session {
	return newSession(remote(base), auth, store, onSignedOut)
}

// NewLocal connects to embedded Shiki. There is no login; all requests run as the local user.
func NewLocal(h http.Handler) *Session {
	s := newSession(inProcess(h), backend.AuthNone, &backend.MemoryTokens{}, nil)
	s.embedded = true
	return s
}

func newSession(d dial, auth backend.AuthKind, store backend.TokenStore, onSignedOut func()) *Session {
	s := &Session{dial: d, auth: auth, store: store, signal: onSignedOut}
	s.readingCtx, s.cancelReading = context.WithCancel(context.Background())
	s.c = s.newClient(0)
	return s
}

func (s *Session) newClient(epoch int) *client.Client {
	c := s.dial()
	c.OnSession = func(se api.Session) { s.saved(epoch, se) }
	return c
}

// signIn runs start on a client of its own, which becomes the session's, with a new epoch, once the server accepts it.
// After an expiry the previous client may still have requests under way. It would send them again with the new account's
// token, and their refusal would count against the new account.
func (s *Session) signIn(start func(*client.Client) error) error {
	_, from := s.conn()
	c, epoch := s.dial(), 0 // The first OnSession sets the epoch, before start returns. It stays 0 if the session changed meanwhile.
	c.OnSession = func(se api.Session) {
		s.mu.Lock()
		cancelReading := func() {}
		if epoch == 0 && s.epoch == from {
			cancelReading = s.resetReadingCtxLocked()
			s.epoch++
			epoch = s.epoch
			s.c, s.saveErr, s.names, s.lost = c, nil, nil, false
		}
		s.savedLocked(epoch, se)
		s.mu.Unlock()
		cancelReading()
	}
	if err := start(c); err != nil {
		return err
	}
	return s.takeSaveErr(epoch)
}

func (s *Session) Kind() backend.Kind { return backend.Shiki }

// saved records the account and refresh token for the current epoch. A failed write is recorded for Login or Restore to report.
// Rotation has already replaced the old token, so a later restart may require signing in again.
func (s *Session) saved(epoch int, se api.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.savedLocked(epoch, se)
}

func (s *Session) savedLocked(epoch int, se api.Session) {
	if s.epoch != epoch || s.lost {
		return
	}
	s.user, s.admin = se.User.ID, se.User.Role == roleAdmin
	if err := s.store.Save(se.RefreshToken); err != nil {
		s.saveErr = &backend.TokenSaveError{Err: err}
	}
}

// conn returns the current client and its epoch together.
func (s *Session) conn() (*client.Client, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c, s.epoch
}

// fail maps unauthorized results to ErrNoToken. Only the first such result for the current AuthLogin epoch clears the stored token and can notify the UI.
func (s *Session) fail(epoch int, err error) error {
	if !client.IsCode(err, api.CodeUnauthorized) {
		return serverError(err)
	}
	s.mu.Lock()
	notify := s.epoch == epoch && !s.lost && s.auth == backend.AuthLogin
	if notify {
		s.lost = true
		s.user, s.admin = 0, false
		s.names = nil
		s.store.Clear()
	}
	s.mu.Unlock()
	if notify && s.signal != nil {
		go s.signal()
	}
	return backend.ErrNoToken
}

var serverErrors = map[string]error{
	api.CodeForbidden:       backend.ErrForbidden,
	api.CodeNotFound:        backend.ErrNotFound,
	api.CodeInvalid:         backend.ErrRejected,
	api.CodeConflict:        backend.ErrRejected,
	api.CodeTooLarge:        backend.ErrRejected,
	api.CodeUnavailable:     backend.ErrUnavailable,
	api.CodeUpstream:        backend.ErrUpstream,
	api.CodeTooManyRequests: backend.ErrServerBusy,
	api.CodeInternal:        backend.ErrServer,
	api.CodeNoPublicKey:     backend.ErrNoStoreKey,
}

// serverError classifies a server response error while preserving the original error in the chain.
func serverError(err error) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return err
	}
	if k := ce.KeyChange; ce.Code == api.CodeKeyChanged && k != nil {
		return &backend.StoreKeyChangedError{Change: backend.StoreKeyChange{Store: strconv.FormatInt(k.RepoID, 10),
			PublicKey: k.PublicKey, Fingerprint: k.Fingerprint, NewPublicKey: k.NewPublicKey, NewFingerprint: k.NewFingerprint}, Err: err}
	}
	kind, ok := serverErrors[ce.Code]
	if !ok {
		kind = backend.ErrServer
	}
	return &backend.ServerError{Kind: kind, Detail: ce.Message, Err: err}
}

// call runs fn with the current client and maps failures through fail. A successful result from a superseded epoch is discarded with ErrNoToken.
func call[T any](ctx context.Context, s *Session, fn func(*client.Client) (T, error)) (T, error) {
	c, epoch := s.conn()
	return callOn(s, c, epoch, fn)
}

func callOn[T any](s *Session, c *client.Client, epoch int, fn func(*client.Client) (T, error)) (T, error) {
	if s.current() != epoch {
		var zero T
		return zero, backend.ErrNoToken
	}
	v, err := fn(c)
	if err != nil {
		var zero T
		mapped := s.fail(epoch, err)
		if s.current() != epoch {
			return zero, backend.ErrNoToken
		}
		return zero, mapped
	}
	if s.current() != epoch {
		var zero T
		return zero, backend.ErrNoToken
	}
	return v, nil
}

// do is call for operations that return only an error.
func do(ctx context.Context, s *Session, fn func(*client.Client) error) error {
	_, err := call(ctx, s, func(c *client.Client) (struct{}, error) { return struct{}{}, fn(c) })
	return err
}

func doOn(s *Session, c *client.Client, epoch int, fn func(*client.Client) error) error {
	_, err := callOn(s, c, epoch, func(c *client.Client) (struct{}, error) { return struct{}{}, fn(c) })
	return err
}

// runConcurrentOn executes tasks concurrently under a shared session epoch with first-error sibling cancellation.
// Each task receives a derived cancellable context and should bind its calls to the same (c, epoch).
// After all tasks return, a superseded session epoch always reports backend.ErrNoToken.
func (s *Session) runConcurrentOn(ctx context.Context, epoch int, tasks ...func(context.Context) error) error {
	if len(tasks) == 0 {
		return nil
	}
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		errMu    sync.Mutex
		firstErr error
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		cancel()
	}

	var wg sync.WaitGroup
	wg.Add(len(tasks) - 1)
	for _, task := range tasks[1:] {
		go func() {
			defer wg.Done()
			if err := task(reqCtx); err != nil {
				recordErr(err)
			}
		}()
	}
	if err := tasks[0](reqCtx); err != nil {
		recordErr(err)
	}
	wg.Wait()
	if s.current() != epoch {
		return backend.ErrNoToken
	}
	return firstErr
}

func (s *Session) current() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

// Login does not retain the password.
func (s *Session) Login(ctx context.Context, username, password string) error {
	return s.signIn(func(c *client.Client) error {
		_, err := c.Login(ctx, username, password)
		switch {
		case client.IsCode(err, api.CodeUnauthorized):
			return backend.ErrBadLogin
		case client.IsCode(err, api.CodeTooManyRequests):
			return backend.ErrTooManyLogins
		case err != nil:
			return serverError(err)
		}
		return nil
	})
}

func (s *Session) takeSaveErr(epoch int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch || s.lost {
		return backend.ErrNoToken
	}
	err := s.saveErr
	s.saveErr = nil
	return err
}

// Restore reads the current user without a token in no-auth mode. Otherwise it uses the stored refresh token and returns ErrNoToken if the token cannot be loaded or is rejected.
func (s *Session) Restore(ctx context.Context) error {
	if s.auth == backend.AuthNone {
		_, err := s.Me(ctx)
		return err
	}
	// Loading may block while another login replaces the client.
	c, epoch := s.conn()
	tok, err := s.store.Load()
	if err != nil || s.current() != epoch {
		return backend.ErrNoToken
	}
	c.SetSession(api.Session{RefreshToken: tok})
	if _, err := s.meOn(ctx, c, epoch); err != nil {
		return err
	}
	return s.takeSaveErr(epoch)
}

// Me fetches the current account and caches its user ID and administrator status.
func (s *Session) Me(ctx context.Context) (api.User, error) {
	c, epoch := s.conn()
	return s.meOn(ctx, c, epoch)
}

func (s *Session) meOn(ctx context.Context, c *client.Client, epoch int) (api.User, error) {
	u, err := callOn(s, c, epoch, func(c *client.Client) (api.User, error) { return c.Me(ctx) })
	if err != nil {
		return api.User{}, err
	}
	s.mu.Lock()
	if s.epoch != epoch || s.lost {
		s.mu.Unlock()
		return api.User{}, backend.ErrNoToken
	}
	s.user, s.admin = u.ID, u.Role == roleAdmin
	s.mu.Unlock()
	return u, nil
}

const roleAdmin = "admin"

// Admin returns the administrator status last recorded for this session.
func (s *Session) Admin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.admin
}

func (s *Session) resetReadingCtxLocked() context.CancelFunc {
	cancel := s.cancelReading
	s.readingCtx, s.cancelReading = context.WithCancel(context.Background())
	return cancel
}

// SignOut clears the local token and returns any clearing error. Revoking the old server session runs in the background on a best-effort basis.
func (s *Session) SignOut() error {
	s.mu.Lock()
	old := s.c
	cancelReading := s.resetReadingCtxLocked()
	s.epoch++
	s.c, s.user, s.admin, s.lost = s.newClient(s.epoch), 0, false, false
	s.names = nil
	s.downloadCovers = nil
	s.downloadCoversEpoch = s.epoch
	s.downloadCoversGen++
	err := s.store.Clear()
	s.mu.Unlock()
	cancelReading()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		old.Logout(ctx)
	}()
	return err
}

func (s *Session) CurrentUser(ctx context.Context) (int, error) {
	s.mu.Lock()
	c, epoch, id, lost := s.c, s.epoch, s.user, s.lost
	s.mu.Unlock()
	if lost {
		return 0, backend.ErrNoToken
	}
	if id > 0 {
		return int(id), nil
	}
	u, err := s.meOn(ctx, c, epoch)
	if err != nil {
		return 0, err
	}
	if u.ID <= 0 {
		return 0, backend.ErrAccountUnknown
	}
	return int(u.ID), nil
}

func (s *Session) invalidateDownloadCovers(ch backend.Change) {
	if !ch.AllManga && len(ch.Manga) == 0 {
		return
	}
	s.mu.Lock()
	s.downloadCoversGen++
	if ch.AllManga {
		s.downloadCovers = nil
	} else {
		for _, id := range ch.Manga {
			delete(s.downloadCovers, id)
		}
	}
	s.mu.Unlock()
}
