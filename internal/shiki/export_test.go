package shiki

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// SetRequestTimeout lowers the regular request timeout for tests and returns a function that restores it.
func SetRequestTimeout(d time.Duration) func() {
	old := requestTimeout
	requestTimeout = d
	return func() { requestTimeout = old }
}

type pathHeaderTimeout struct {
	path          string
	normal, short http.RoundTripper
}

func (p pathHeaderTimeout) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == p.path {
		return p.short.RoundTrip(r)
	}
	return p.normal.RoundTrip(r)
}

// NewSessionWithHeaderTimeout shortens the response header wait for one path only.
// The transport starts that timer after writing the request.
func NewSessionWithHeaderTimeout(t testing.TB, base, path string, timeout time.Duration) *Session {
	t.Helper()
	return newSession(func() *client.Client {
		hc := newHTTP()
		normal := hc.Transport.(deadlines).next.(*http.Transport)
		short := normal.Clone()
		short.ResponseHeaderTimeout = timeout
		t.Cleanup(normal.CloseIdleConnections)
		t.Cleanup(short.CloseIdleConnections)
		hc.Transport = deadlines{pathHeaderTimeout{path, normal, short}}
		return client.New(base, hc)
	}, backend.AuthLogin, &backend.MemoryTokens{}, nil)
}

// ProbeUntimed is Probe without its time limit. Scanning a response as large as
// the size limit can take longer than that under -race.
func ProbeUntimed(ctx context.Context, base string) (backend.ServerInfo, error) {
	return probe(ctx, remote(base)())
}

// SetRetryBackoff overrides Watch's reconnect backoff for tests and returns a function that restores it.
func SetRetryBackoff(first, max time.Duration) func() {
	oldFirst, oldMax := retryFirst, retryMax
	retryFirst, retryMax = first, max
	return func() { retryFirst, retryMax = oldFirst, oldMax }
}

// SelfTracked queries a batch for direct entry bindings without checking work membership.
func (s *Session) SelfTracked(ctx context.Context, manga []int) ([]int, error) {
	return s.boundOf(ctx, manga, map[int]bool{})
}

// ChangeOf converts a server event to the client change type.
func ChangeOf(ev api.Event) (backend.Change, bool) { return changeOf(ev) }

// HTTPClient exposes the HTTP client used for remote Shiki so tests can issue a request directly.
func HTTPClient() *http.Client { return newHTTP() }
