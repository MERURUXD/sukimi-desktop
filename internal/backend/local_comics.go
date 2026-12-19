package backend

import (
	"context"
	"errors"
)

// LocalComics is an optional Conn interface for administrator-managed local
// comic roots and indexing jobs (Shiki API level 17 and later). Callers check
// for it with a type assertion.
//
// Shiki's /api/v1/info endpoint has no localComics capability flag, so
// LocalComicsSupported checks only the API level. Remote servers may still
// return ErrNotFound when local comics are disabled or ErrForbidden for
// non-administrator accounts.
//
// Shiki's event stream (EventJob) drops non-library.update jobs, so callers
// poll LocalScanStatus until the job reaches a terminal state.
type LocalComics interface {
	// LocalComicsSupported reports whether the connected server's API level
	// includes local comic root endpoints (API level 17+). A true result does
	// not guarantee the feature is enabled on a remote server or permitted for
	// the current account.
	LocalComicsSupported(ctx context.Context) (bool, error)
	// LocalComicsEmbedded reports whether this session connects to an embedded
	// local Shiki instance rather than a remote server. Remote no-auth Shiki
	// instances still return false. UI callers use this to distinguish local
	// directory picking from server-side path entry.
	LocalComicsEmbedded() bool
	// LocalRoots lists configured local comic roots.
	LocalRoots(ctx context.Context) ([]LocalRoot, error)
	// AddLocalRoot registers a directory path on the server (or local machine
	// when embedded) without scanning it yet.
	AddLocalRoot(ctx context.Context, path string) (LocalRoot, error)
	// RemoveLocalRoot removes a root from the index only; it never deletes
	// original comic files on disk.
	RemoveLocalRoot(ctx context.Context, id string) error
	// ScanLocalRoot starts an indexing job for the given root. The returned
	// handle is opaque and bound to the issuing session and sign-in epoch.
	ScanLocalRoot(ctx context.Context, id string) (LocalScanJob, error)
	// LocalScanStatus polls the state and progress of a scan job started by
	// this session. Jobs from another session or a superseded sign-in epoch
	// return ErrLocalScanSessionChanged.
	LocalScanStatus(ctx context.Context, job LocalScanJob) (LocalScanStatus, error)
}

// LocalRoot describes one registered local comic directory.
type LocalRoot struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Offline bool   `json:"offline"`
	Books   int    `json:"books"`
}

// LocalScanJob is an opaque handle for a local comic scan job, scoped to the
// issuing session and sign-in epoch. Do not fabricate handles or reuse them
// across sessions or after sign-out.
type LocalScanJob interface {
	ID() string
}

// LocalScanState describes the lifecycle state of a local comic scan job.
type LocalScanState string

const (
	LocalScanRunning   LocalScanState = "running"
	LocalScanSucceeded LocalScanState = "succeeded"
	LocalScanFailed    LocalScanState = "failed"
)

// LocalScanStatus reports progress and final outcome of a local comic scan job.
//
// Shiki leaves the job total indeterminate (Job.Total == 0), so Done tracks
// processed entries (books + failed) rather than a fraction of a known total.
//
// Partial failures finish with State == LocalScanSucceeded and Failed > 0;
// callers must not infer deleted books or chapters when Failed > 0. Total
// failures finish with State == LocalScanFailed and Error set.
type LocalScanStatus struct {
	State  LocalScanState
	Done   int
	Books  int
	Failed int
	Error  string
}

var (
	// ErrLocalScanSessionChanged means a scan job handle does not belong to
	// the current session or its sign-in epoch has been superseded.
	ErrLocalScanSessionChanged = errors.New("connection session changed; start a new local scan")
	// ErrLocalScanResult means a completed scan job returned a missing or
	// invalid result payload.
	ErrLocalScanResult = errors.New("incomplete local scan job result")
	// ErrLocalScanState means the server returned an unknown scan job state.
	ErrLocalScanState = errors.New("server returned an unknown local scan state")
)
