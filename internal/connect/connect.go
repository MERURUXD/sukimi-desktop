// Package connect identifies the backend at an address and opens a session.
// The UI uses backend implementations only through this package; elsewhere it
// depends on internal/backend.
package connect

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"sync/atomic"

	shikiserver "github.com/MERURUXD/shiki"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
	"github.com/MERURUXD/sukimi-desktop/internal/storage"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

// SuwayomiMinVersion is the oldest supported version, shown on the sign-in screen.
const SuwayomiMinVersion = suwayomi.MinServerVersion

// LocalAddr selects in-process Shiki; it is not a URL or a listening address.
const LocalAddr = "shiki://local"

// ErrNoLocal means no data directory is available for built-in Shiki.
var ErrNoLocal = errors.New("no data directory for the built-in Shiki")

// LocalError distinguishes a built-in Shiki startup failure from a connection failure.
type LocalError struct {
	Err  error
	Kind LocalKind
	// Aside and Dir are set only for LocalRestoreInterrupted: Aside is the
	// original data kept after the interruption; Dir is where it belongs.
	Aside, Dir string
}

type LocalKind int

const (
	LocalOther              LocalKind = iota
	LocalInUse                        // another Shiki instance holds the data directory
	LocalTooNew                       // a newer version wrote the data; leave it untouched
	LocalNotShiki                     // the database does not belong to Shiki; leave it untouched
	LocalRestoreInterrupted           // a previous restore was interrupted and the live data directory is missing
)

func localError(err error) *LocalError {
	var ie *shikiserver.InterruptedRestoreError
	switch {
	case errors.Is(err, shikiserver.ErrDataDirInUse):
		return &LocalError{Err: err, Kind: LocalInUse}
	case errors.Is(err, shikiserver.ErrDataTooNew):
		return &LocalError{Err: err, Kind: LocalTooNew}
	case errors.Is(err, shikiserver.ErrNotShikiData):
		return &LocalError{Err: err, Kind: LocalNotShiki}
	case errors.As(err, &ie):
		return &LocalError{Err: err, Kind: LocalRestoreInterrupted, Aside: ie.Aside, Dir: ie.DataDir}
	}
	return &LocalError{Err: err}
}

func (e *LocalError) Error() string { return "built-in Shiki: " + e.Err.Error() }
func (e *LocalError) Unwrap() error { return e.Err }

// Dialer identifies backends and opens sessions. The first probe of LocalAddr
// starts the embedded Shiki server; StopLocal stops it. Local sessions forward
// requests to the currently running instance and receive HTTP 503 if it stops.
type Dialer struct {
	dir      string
	location *string

	mu  sync.Mutex // serializes startup and shutdown to avoid opening the directory twice
	srv atomic.Pointer[shikiserver.Server]
	// wrote runs after a successful local write to data that SyncYomi exchanges.
	wrote atomic.Pointer[func()]
}

// NewDialer uses dir for built-in Shiki. An empty dir disables embedded mode.
func NewDialer(dir string) *Dialer { return &Dialer{dir: dir} }

// ExistingDialer opens only the migrated library matching id. It must not
// create an empty library at the mount point when the volume is disconnected.
func ExistingDialer(dir, id string) *Dialer { return &Dialer{dir: dir, location: &id} }

// LocalDir returns the embedded data directory, or an empty string if unavailable.
func (d *Dialer) LocalDir() string {
	if d == nil {
		return ""
	}
	return d.dir
}

// Probe identifies the backend, server name, version, and authentication method.
func (d *Dialer) Probe(ctx context.Context, addr string) (backend.ServerInfo, error) {
	if addr != LocalAddr {
		return probe(ctx, addr)
	}
	if err := d.startLocal(ctx); err != nil {
		return backend.ServerInfo{}, err
	}
	return shiki.ProbeLocal(ctx, http.HandlerFunc(d.serveLocal))
}

// Open uses the backend identified by Probe. onSignedOut runs when the token
// is no longer valid and the user must sign in again.
func (d *Dialer) Open(addr string, info backend.ServerInfo, store backend.TokenStore, onSignedOut func()) backend.Conn {
	if addr == LocalAddr {
		return shiki.NewLocal(http.HandlerFunc(d.serveLocal))
	}
	return open(addr, info, store, onSignedOut)
}

var stampShikiVersion sync.Once

// embeddedShikiVersion uses the packaging override when present. A dev build
// falls back to the module version so About and backups can identify Shiki.
func embeddedShikiVersion(v string) string {
	if v != "dev" {
		return v
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return v
	}
	for _, d := range bi.Deps {
		if d.Path != shikiModule {
			continue
		}
		if d.Replace != nil {
			d = d.Replace
		}
		if d.Version != "" && d.Version != "(devel)" {
			return d.Version
		}
	}
	return v
}

const shikiModule = "github.com/MERURUXD/shiki"

func (d *Dialer) startLocal(ctx context.Context) error {
	if d.dir == "" {
		return &LocalError{Err: ErrNoLocal}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.srv.Load() != nil {
		return nil
	}
	// Callers cancel the session before StopLocal. A probe left over from it, even one that waited here for the shutdown,
	// must not start the server again.
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.location != nil {
		if err := storage.CheckLibrary(d.dir, *d.location); err != nil {
			return localError(err)
		}
	}
	stampShikiVersion.Do(func() { shikiserver.Version = embeddedShikiVersion(shikiserver.Version) })
	// The embedded server outlives this connection attempt; keep its startup independent of cancellation.
	srv, err := shikiserver.New(context.WithoutCancel(ctx), shikiserver.Options{DataDir: d.dir, Embedded: true, Log: slog.Default()})
	if err != nil {
		return localError(err)
	}
	d.srv.Store(srv)
	return nil
}

func (d *Dialer) serveLocal(w http.ResponseWriter, r *http.Request) {
	srv := d.srv.Load()
	if srv == nil {
		http.Error(w, "built-in Shiki is not running", http.StatusServiceUnavailable)
		return
	}
	fn := d.wrote.Load()
	if fn == nil || !syncedWrite(r) {
		srv.Handler().ServeHTTP(w, r)
		return
	}
	hw := holdResponse(w)
	srv.Handler().ServeHTTP(hw, r)
	if hw.code < 300 {
		(*fn)()
	}
	hw.send()
}

// StopLocal stops accepting requests and waits for active requests, subject
// to ctx. Call it when switching servers or quitting so background updates
// do not keep running and the data directory can be released.
func (d *Dialer) StopLocal(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	srv := d.srv.Swap(nil)
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// probe tries Shiki first and falls back to Suwayomi only after an explicit
// non-Shiki response. A connectivity error is not a reason to try another backend.
func probe(ctx context.Context, addr string) (backend.ServerInfo, error) {
	info, err := shiki.Probe(ctx, addr)
	if !errors.Is(err, shiki.ErrNotShiki) {
		return info, err
	}
	return suwayomi.Probe(ctx, addr)
}

func open(addr string, info backend.ServerInfo, store backend.TokenStore, onSignedOut func()) backend.Conn {
	if info.Instance.Kind == backend.Shiki {
		return shiki.NewSession(addr, info.Auth, store, onSignedOut)
	}
	return suwayomi.NewSession(addr, info.Auth, store, onSignedOut)
}
