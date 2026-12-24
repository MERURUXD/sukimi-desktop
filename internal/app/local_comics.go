package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

const defaultLocalScanPollInterval = 750 * time.Millisecond

var (
	errLocalRootDuplicate = errors.New("local comic root already configured")
	errLocalRootBusy      = errors.New("local comic root operation already in progress")
)

// localComicsLoadState models explicit access and load states for local comic
// root management without collapsing capability, permission, and transport errors.
type localComicsLoadState uint8

const (
	localComicsUnloaded localComicsLoadState = iota
	localComicsLoading
	localComicsReady
	localComicsEmpty
	localComicsUnsupported // Connection lacks backend.LocalComics or Shiki API level < 17.
	localComicsDisabled    // Remote server returned ErrNotFound (local comics disabled).
	localComicsForbidden   // Non-administrator account (ErrForbidden).
	localComicsFailed      // Transient/transport/protocol failure; retryable.
)

func (s localComicsLoadState) String() string {
	switch s {
	case localComicsUnloaded:
		return "unloaded"
	case localComicsLoading:
		return "loading"
	case localComicsReady:
		return "ready"
	case localComicsEmpty:
		return "empty"
	case localComicsUnsupported:
		return "unsupported"
	case localComicsDisabled:
		return "disabled"
	case localComicsForbidden:
		return "forbidden"
	case localComicsFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// localScanPhase models the lifecycle of a per-root local comic scan job.
//
// Because Shiki leaves scan job totals indeterminate (Job.Total == 0), this
// state tracks processed counts (Done = Books + Failed) and never exposes a
// completion percentage.
type localScanPhase uint8

const (
	localScanIdle localScanPhase = iota
	localScanStarting
	localScanRunning
	localScanSucceeded
	localScanFailed
	// localScanCanceled means local polling was stopped. It does not claim
	// the server aborted the underlying file scan.
	localScanCanceled
	// localScanSessionChanged means the job handle was invalidated by a session
	// or sign-in epoch change and a new scan must be started.
	localScanSessionChanged
)

func (p localScanPhase) String() string {
	switch p {
	case localScanIdle:
		return "idle"
	case localScanStarting:
		return "starting"
	case localScanRunning:
		return "running"
	case localScanSucceeded:
		return "succeeded"
	case localScanFailed:
		return "failed"
	case localScanCanceled:
		return "canceled"
	case localScanSessionChanged:
		return "session_changed"
	default:
		return "unknown"
	}
}

type localScanState struct {
	rootID         string
	phase          localScanPhase
	job            backend.LocalScanJob
	jobID          string
	done           int          // Processed entries (books + failed); total is indeterminate.
	books          int          // Indexed books reported on completion.
	failed         int          // Failed entries reported on completion.
	partialFailure bool         // True when phase == localScanSucceeded && failed > 0. Never infer deletions.
	serverErr      catalogError // Server error message when LocalScanStatus reports LocalScanFailed; nil otherwise.
	pollErr        error        // Start/poll transport, protocol, or session error.
	retryable      bool
	seq            int
	pollCancel     context.CancelFunc
	pollDone       chan struct{}
}

func (s *localScanState) active() bool {
	return s != nil && (s.phase == localScanStarting || s.phase == localScanRunning)
}

func (s *localScanState) stopPoll() {
	if s == nil {
		return
	}
	if s.pollCancel != nil {
		s.pollCancel()
		s.pollCancel = nil
	}
}

type localComicsState struct {
	state      localComicsLoadState
	embedded   bool
	roots      []backend.LocalRoot
	err        error // Last load or access error.
	opErr      error // Last add/remove error.
	picking    bool
	adding     bool
	removing   map[string]bool
	removedErr bool
	stale      bool
	seq        int
	scans      map[string]*localScanState

	// Test hooks for deterministic polling without slow sleeps.
	pollInterval time.Duration
	pollWait     func(ctx context.Context, d time.Duration) bool
}

func (s *localComicsState) retryable() bool {
	return s != nil && s.state == localComicsFailed
}

func (s *localComicsState) root(id string) (backend.LocalRoot, bool) {
	if s == nil {
		return backend.LocalRoot{}, false
	}
	for _, r := range s.roots {
		if r.ID == id {
			return r, true
		}
	}
	return backend.LocalRoot{}, false
}

func (s *localComicsState) scan(rootID string) *localScanState {
	if s == nil {
		return nil
	}
	return s.scans[rootID]
}

func (s *localComicsState) removingRoot(id string) bool {
	return s != nil && s.removing[id]
}

func (s *localComicsState) effectivePollInterval() time.Duration {
	if s != nil && s.pollInterval > 0 {
		return s.pollInterval
	}
	return defaultLocalScanPollInterval
}

func (s *localComicsState) applyAccessRevoked(state localComicsLoadState, err error) {
	s.seq++
	s.state = state
	s.err = err
	s.roots = nil
	s.stale = false
	s.cancelAllScans()
}

func (s *localComicsState) cancelScan(rootID string) bool {
	if s == nil {
		return false
	}
	scan := s.scans[rootID]
	if !scan.active() {
		return false
	}
	scan.stopPoll()
	scan.seq++
	scan.job = nil
	scan.phase = localScanCanceled
	scan.pollErr = nil
	scan.retryable = true
	return true
}

func (s *localComicsState) cancelAllScans() {
	if s == nil {
		return
	}
	for _, scan := range s.scans {
		scan.stopPoll()
		scan.seq++
		scan.job = nil
		if scan.active() {
			scan.phase = localScanCanceled
			scan.retryable = true
		}
	}
}

func (s *localComicsState) upsertRoot(root backend.LocalRoot) {
	for i := range s.roots {
		if s.roots[i].ID == root.ID {
			s.roots[i] = root
			return
		}
	}
	s.roots = append(s.roots, root)
}

func (s *localComicsState) pruneOrphanScans() {
	for id, scan := range s.scans {
		if s.removing[id] {
			continue
		}
		if slices.ContainsFunc(s.roots, func(r backend.LocalRoot) bool { return r.ID == id }) {
			continue
		}
		scan.stopPoll()
		scan.seq++
		scan.job = nil
		delete(s.scans, id)
	}
}

func (a *app) localComicsState() *localComicsState {
	if a.localComics == nil {
		a.localComics = &localComicsState{
			removing: map[string]bool{},
			scans:    map[string]*localScanState{},
		}
	}
	if lc, ok := a.conn.(backend.LocalComics); ok {
		a.localComics.embedded = lc.LocalComicsEmbedded()
	}
	return a.localComics
}

func (a *app) resetLocalComics() {
	if a.localComics != nil {
		a.localComics.cancelAllScans()
		a.localComics = nil
	}
}

// invalidateLocalRoots marks loaded local roots stale on Change.Sources and
// reloads them unless a root mutation is currently in flight.
func (a *app) invalidateLocalRoots() {
	st := a.localComics
	if st == nil || st.state == localComicsUnloaded {
		return
	}
	switch st.state {
	case localComicsUnsupported, localComicsDisabled, localComicsForbidden:
		return
	}
	st.stale = true
	if !st.adding && len(st.removing) == 0 {
		a.loadLocalRoots()
	}
}

func (a *app) reloadLocalRoots() {
	st := a.localComicsState()
	st.stale = true
	if !st.adding && len(st.removing) == 0 {
		a.loadLocalRoots()
	}
}

func (a *app) loadLocalRoots() {
	st := a.localComicsState()
	lc, ok := a.conn.(backend.LocalComics)
	if !ok {
		st.embedded = false
		st.applyAccessRevoked(localComicsUnsupported, nil)
		return
	}
	st.embedded = lc.LocalComicsEmbedded()
	if st.state == localComicsLoading && !st.stale {
		return
	}
	st.stale = false
	st.seq++
	seq := st.seq
	st.state = localComicsLoading
	st.err = nil
	ctx := a.sessionCtx
	a.later(func() func() {
		supported, err := lc.LocalComicsSupported(ctx)
		if err != nil {
			return func() {
				if a.localComics != st || st.seq != seq {
					return
				}
				classified := classifyLocalComicsError(err)
				if classified == localComicsFailed {
					st.state = localComicsFailed
					st.err = err
					return
				}
				st.applyAccessRevoked(classified, err)
			}
		}
		if !supported {
			return func() {
				if a.localComics != st || st.seq != seq {
					return
				}
				st.applyAccessRevoked(localComicsUnsupported, nil)
			}
		}
		roots, err := lc.LocalRoots(ctx)
		return func() {
			if a.localComics != st || st.seq != seq {
				return
			}
			if err != nil {
				classified := classifyLocalComicsError(err)
				if classified == localComicsFailed {
					st.state = localComicsFailed
					st.err = err
					return
				}
				st.applyAccessRevoked(classified, err)
				return
			}
			st.roots = slices.Clone(roots)
			st.pruneOrphanScans()
			st.err = nil
			if len(st.roots) == 0 {
				st.state = localComicsEmpty
			} else {
				st.state = localComicsReady
			}
		}
	})
}

func (a *app) addLocalRoot(path string) error {
	return a.registerLocalRoot(strings.TrimSpace(path), nil)
}

// A picked path may end in whitespace. Never substitute a different directory.
func (a *app) registerLocalRoot(path string, registered func(backend.LocalRoot)) error {
	st := a.localComicsState()
	lc, ok := a.conn.(backend.LocalComics)
	if !ok {
		st.embedded = false
		st.applyAccessRevoked(localComicsUnsupported, nil)
		return backend.ErrNotSupported
	}
	st.embedded = lc.LocalComicsEmbedded()
	if err := st.accessError(); err != nil {
		return err
	}
	if st.adding {
		return errLocalRootBusy
	}
	if strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) {
		st.opErr = backend.ErrRejected
		return backend.ErrRejected
	}
	// Only normalize and check duplicates against the local filesystem when
	// connected to an embedded Shiki instance. Remote paths belong to the server.
	if st.embedded {
		for _, r := range st.roots {
			if sameEmbeddedLocalRoot(r.Path, path) {
				st.opErr = errLocalRootDuplicate
				return errLocalRootDuplicate
			}
		}
	}
	st.removedErr = false
	st.adding = true
	st.opErr = nil
	// Invalidate any in-flight list load so it cannot overwrite the new root.
	// Also force a full reload after completion when starting from unloaded or
	// failed state so we never claim ready with an incomplete root list.
	if st.state == localComicsLoading || st.state == localComicsUnloaded || st.state == localComicsFailed {
		st.stale = true
	}
	st.seq++
	ctx := a.sessionCtx
	a.later(func() func() {
		root, err := lc.AddLocalRoot(ctx, path)
		return func() {
			if a.localComics != st {
				return
			}
			st.adding = false
			if st.accessError() != nil {
				return
			}
			if err != nil {
				classified := classifyLocalComicsError(err)
				if classified == localComicsUnsupported || classified == localComicsDisabled || classified == localComicsForbidden {
					st.applyAccessRevoked(classified, err)
				}
				st.opErr = err
				if st.stale && len(st.removing) == 0 && st.state != localComicsUnsupported && st.state != localComicsDisabled && st.state != localComicsForbidden {
					a.loadLocalRoots()
				}
				return
			}
			if st.state != localComicsUnloaded && st.state != localComicsFailed {
				st.upsertRoot(root)
				st.err = nil
				st.state = localComicsReady
			}
			st.opErr = nil
			if registered != nil {
				registered(root)
			}
			if st.stale && len(st.removing) == 0 {
				a.loadLocalRoots()
			}
		}
	})
	return nil
}

// removeLocalRoot removes only the root index entry on the server; it never
// deletes original comic files on disk. Any active local scan poller for that
// root is canceled immediately.
func (a *app) removeLocalRoot(id string) error {
	st := a.localComicsState()
	lc, ok := a.conn.(backend.LocalComics)
	if !ok {
		st.embedded = false
		st.applyAccessRevoked(localComicsUnsupported, nil)
		return backend.ErrNotSupported
	}
	st.embedded = lc.LocalComicsEmbedded()
	if err := st.accessError(); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		st.opErr = backend.ErrRejected
		return backend.ErrRejected
	}
	if (st.state == localComicsReady || st.state == localComicsEmpty) && !slices.ContainsFunc(st.roots, func(r backend.LocalRoot) bool { return r.ID == trimmed }) {
		st.opErr = backend.ErrNotFound
		return backend.ErrNotFound
	}
	if st.removing[trimmed] {
		return errLocalRootBusy
	}
	// Stop local scan polling for this root before removing its index entry.
	st.cancelScan(trimmed)
	st.removing[trimmed] = true
	st.opErr = nil
	// Invalidate any in-flight list load so it cannot resurrect the removed root.
	// Also force a full reload after completion when starting from unloaded or
	// failed state so we never claim ready/empty with an incomplete root list.
	if st.state == localComicsLoading || st.state == localComicsUnloaded || st.state == localComicsFailed {
		st.stale = true
	}
	st.seq++
	ctx := a.sessionCtx
	a.later(func() func() {
		err := lc.RemoveLocalRoot(ctx, trimmed)
		return func() {
			if a.localComics != st {
				return
			}
			delete(st.removing, trimmed)
			if st.accessError() != nil {
				return
			}
			st.removedErr = err != nil
			if err != nil {
				// ErrNotFound from RemoveLocalRoot may mean the root was already
				// removed rather than the feature being disabled, so reconcile via
				// reload instead of transitioning to localComicsDisabled.
				if errors.Is(err, backend.ErrForbidden) {
					st.applyAccessRevoked(localComicsForbidden, err)
				} else if errors.Is(err, backend.ErrNotSupported) {
					st.applyAccessRevoked(localComicsUnsupported, err)
				} else if errors.Is(err, backend.ErrNotFound) {
					st.stale = true
				}
				st.opErr = err
				if st.stale && len(st.removing) == 0 && !st.adding {
					a.loadLocalRoots()
				}
				return
			}
			delete(st.scans, trimmed)
			a.refreshLocalShelf()
			if st.state != localComicsUnloaded && st.state != localComicsFailed {
				st.roots = slices.DeleteFunc(st.roots, func(r backend.LocalRoot) bool { return r.ID == trimmed })
				st.err = nil
				if len(st.roots) == 0 {
					st.state = localComicsEmpty
				} else {
					st.state = localComicsReady
				}
			}
			st.opErr = nil
			if st.stale && len(st.removing) == 0 && !st.adding {
				a.loadLocalRoots()
			}
		}
	})
	return nil
}

// scanLocalRoot starts an indexing job for rootID and polls until completion.
// Duplicate concurrent scans for the same root are suppressed (returning false).
// Calling after completion, failure, cancellation, or session change starts a
// fresh scan or incremental refresh.
func (a *app) scanLocalRoot(rootID string) bool {
	st := a.localComicsState()
	lc, ok := a.conn.(backend.LocalComics)
	if !ok {
		st.embedded = false
		st.applyAccessRevoked(localComicsUnsupported, nil)
		return false
	}
	st.embedded = lc.LocalComicsEmbedded()
	if st.accessError() != nil {
		return false
	}
	trimmed := strings.TrimSpace(rootID)
	if trimmed == "" || st.removing[trimmed] {
		return false
	}
	if (st.state == localComicsReady || st.state == localComicsEmpty) && !slices.ContainsFunc(st.roots, func(r backend.LocalRoot) bool { return r.ID == trimmed }) {
		return false
	}
	if old := st.scans[trimmed]; old != nil {
		if old.active() {
			return false
		}
		old.stopPoll()
		old.seq++
	}
	// Allocate a fresh state per attempt so rapid cancel+restart never overwrites
	// the previous goroutine's pollCancel or pollDone handles.
	scan := &localScanState{
		rootID: trimmed,
		phase:  localScanStarting,
		seq:    1,
	}
	st.scans[trimmed] = scan
	seq := scan.seq

	ctx := a.sessionCtx
	a.later(func() func() {
		job, err := lc.ScanLocalRoot(ctx, trimmed)
		return func() {
			if a.localComics != st || st.scans[trimmed] != scan || scan.seq != seq || scan.phase != localScanStarting {
				return
			}
			if err != nil {
				if errors.Is(err, backend.ErrForbidden) {
					st.applyAccessRevoked(localComicsForbidden, err)
					return
				}
				if errors.Is(err, backend.ErrNotSupported) {
					st.applyAccessRevoked(localComicsUnsupported, err)
					return
				}
				scan.phase = localScanFailed
				scan.pollErr = err
				scan.retryable = true
				return
			}
			if job == nil {
				scan.phase = localScanFailed
				scan.pollErr = backend.ErrIncomplete
				scan.retryable = true
				return
			}
			scan.phase = localScanRunning
			scan.job = job
			scan.jobID = job.ID()
			a.pollLocalScan(st, scan, lc, job, seq)
		}
	})
	return true
}

// cancelLocalScan stops local polling for rootID without pretending the server
// aborted the underlying file scan.
func (a *app) cancelLocalScan(rootID string) bool {
	if a.localComics == nil {
		return false
	}
	return a.localComics.cancelScan(strings.TrimSpace(rootID))
}

func (a *app) pollLocalScan(st *localComicsState, scan *localScanState, lc backend.LocalComics, job backend.LocalScanJob, seq int) {
	if a.sessionCtx == nil {
		scan.job = nil
		scan.phase = localScanSessionChanged
		scan.pollErr = backend.ErrLocalScanSessionChanged
		scan.partialFailure = false
		scan.retryable = true
		return
	}
	gen := a.gen
	rootID := scan.rootID
	interval := st.effectivePollInterval()
	wait := st.pollWait
	if wait == nil {
		wait = waitLocalScanInterval
	}
	pollCtx, pollCancel := context.WithCancel(a.sessionCtx)
	pollDone := make(chan struct{})
	scan.pollCancel = pollCancel
	scan.pollDone = pollDone

	go func() {
		defer close(pollDone)
		defer pollCancel()
		for {
			if !wait(pollCtx, interval) || pollCtx.Err() != nil {
				return
			}
			status, err := lc.LocalScanStatus(pollCtx, job)
			if pollCtx.Err() != nil {
				return
			}
			terminal := err != nil || status.State != backend.LocalScanRunning
			a.post(func() {
				if gen != a.gen || a.localComics != st || st.scans[rootID] != scan || scan.seq != seq || scan.phase != localScanRunning {
					return
				}
				a.applyLocalScanStatus(st, scan, status, err)
			})
			if terminal {
				return
			}
		}
	}()
}

func (a *app) applyLocalScanStatus(st *localComicsState, scan *localScanState, status backend.LocalScanStatus, err error) {
	if err != nil {
		scan.stopPoll()
		scan.job = nil
		if errors.Is(err, backend.ErrLocalScanSessionChanged) {
			scan.phase = localScanSessionChanged
			scan.pollErr = err
			scan.partialFailure = false
			scan.retryable = true
			return
		}
		if errors.Is(err, backend.ErrForbidden) {
			st.applyAccessRevoked(localComicsForbidden, err)
			return
		}
		if errors.Is(err, backend.ErrNotSupported) {
			st.applyAccessRevoked(localComicsUnsupported, err)
			return
		}
		if errors.Is(err, backend.ErrNotFound) {
			scan.phase = localScanFailed
			scan.pollErr = err
			scan.partialFailure = false
			scan.retryable = true
			a.reloadLocalRoots()
			return
		}
		scan.phase = localScanFailed
		scan.pollErr = err
		scan.partialFailure = false
		scan.retryable = true
		return
	}

	switch status.State {
	case backend.LocalScanRunning:
		scan.phase = localScanRunning
		scan.done = status.Done
		scan.partialFailure = false
	case backend.LocalScanSucceeded:
		scan.stopPoll()
		scan.job = nil
		scan.phase = localScanSucceeded
		scan.books = status.Books
		scan.failed = status.Failed
		// Indeterminate total invariant: Done is strictly processed entries
		// (books + failed), with no percentage. Partial failures never imply
		// deleted books or chapters.
		scan.done = status.Books + status.Failed
		scan.partialFailure = status.Failed > 0
		scan.serverErr = nil
		scan.pollErr = nil
		scan.retryable = true
		a.reloadLocalRoots()
		a.refreshLocalShelf()
		a.loadLibrary()
		a.homeStale()
	case backend.LocalScanFailed:
		scan.stopPoll()
		scan.job = nil
		scan.phase = localScanFailed
		scan.done = status.Done
		a.reloadLocalRoots()
		scan.serverErr = serverScanError(status.Error)
		scan.pollErr = nil
		scan.partialFailure = false
		scan.retryable = true
	default:
		scan.stopPoll()
		scan.job = nil
		scan.phase = localScanFailed
		scan.pollErr = backend.ErrLocalScanState
		scan.partialFailure = false
		scan.retryable = true
	}
}

func (s *localComicsState) accessError() error {
	switch s.state {
	case localComicsUnsupported:
		return backend.ErrNotSupported
	case localComicsDisabled:
		return backend.ErrNotFound
	case localComicsForbidden:
		return backend.ErrForbidden
	default:
		return nil
	}
}

func classifyLocalComicsError(err error) localComicsLoadState {
	switch {
	case errors.Is(err, backend.ErrNotSupported):
		return localComicsUnsupported
	case errors.Is(err, backend.ErrNotFound):
		return localComicsDisabled
	case errors.Is(err, backend.ErrForbidden):
		return localComicsForbidden
	default:
		return localComicsFailed
	}
}

func waitLocalScanInterval(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func canonicalLocalRootPath(p string) string {
	cleaned := filepath.Clean(p)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = filepath.Clean(abs)
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = filepath.Clean(resolved)
	}
	return cleaned
}

func sameEmbeddedLocalRoot(a, b string) bool {
	ca, cb := canonicalLocalRootPath(a), canonicalLocalRootPath(b)
	if ca == cb {
		return true
	}
	if runtime.GOOS == "windows" && strings.EqualFold(ca, cb) {
		return true
	}
	ia, errA := os.Stat(ca)
	ib, errB := os.Stat(cb)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// serverScanError keeps the server's failure text as reported. The server does
// not localize it, so the same text is shown in every UI language; storing it as
// a catalogError keeps it on the same display path as the app's own messages.
func serverScanError(msg string) catalogError {
	if msg == "" {
		return nil
	}
	return func(locales.Messages) string { return msg }
}
