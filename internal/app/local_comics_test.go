package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

type fakeLocalScanJob struct {
	id string
}

func (j *fakeLocalScanJob) ID() string { return j.id }

// baseFakeConn satisfies backend.Conn without implementing backend.LocalComics.
type baseFakeConn struct {
	backend.Conn
	libraryFn func(ctx context.Context) (backend.Library, error)
}

func (c *baseFakeConn) Kind() backend.Kind { return backend.Shiki }
func (c *baseFakeConn) Library(ctx context.Context) (backend.Library, error) {
	if c.libraryFn != nil {
		return c.libraryFn(ctx)
	}
	return backend.Library{}, nil
}
func (c *baseFakeConn) Categories(context.Context) ([]backend.CategoryDetail, error) {
	return nil, nil
}
func (c *baseFakeConn) Sources(context.Context) ([]backend.Source, error) {
	return nil, nil
}
func (c *baseFakeConn) Extensions(context.Context) ([]backend.Extension, error) {
	return nil, nil
}
func (c *baseFakeConn) CurrentUser(context.Context) (int, error) {
	return 1, nil
}
func (c *baseFakeConn) GlobalMeta(context.Context, string) (map[string]string, error) {
	return nil, nil
}
func (c *baseFakeConn) GlobalMetaKeys(context.Context, []string) (map[string]string, error) {
	return nil, nil
}

type fakeLocalComicsConn struct {
	baseFakeConn

	mu sync.Mutex

	embedded         bool
	supportedFn      func(ctx context.Context) (bool, error)
	rootsFn          func(ctx context.Context) ([]backend.LocalRoot, error)
	addRootFn        func(ctx context.Context, path string) (backend.LocalRoot, error)
	removeRootFn     func(ctx context.Context, id string) error
	scanRootFn       func(ctx context.Context, id string) (backend.LocalScanJob, error)
	scanStatusFn     func(ctx context.Context, job backend.LocalScanJob) (backend.LocalScanStatus, error)
	supportedCalls   atomic.Int32
	rootsCalls       atomic.Int32
	addCalls         atomic.Int32
	removeCalls      atomic.Int32
	scanCalls        atomic.Int32
	statusCalls      atomic.Int32
	libraryCalls     atomic.Int32
	lastAddedPath    string
	lastRemovedID    string
	roots            []backend.LocalRoot
	nextRootID       int
	nextJobID        int
	statusQueue      map[string][]scanStatusReply
	activeScanRootID string
}

type scanStatusReply struct {
	status backend.LocalScanStatus
	err    error
}

func newFakeLocalComicsConn(embedded bool) *fakeLocalComicsConn {
	c := &fakeLocalComicsConn{
		embedded:    embedded,
		statusQueue: map[string][]scanStatusReply{},
	}
	c.libraryFn = func(context.Context) (backend.Library, error) {
		c.libraryCalls.Add(1)
		return backend.Library{}, nil
	}
	return c
}

func (c *fakeLocalComicsConn) LocalComicsSupported(ctx context.Context) (bool, error) {
	c.supportedCalls.Add(1)
	c.mu.Lock()
	fn := c.supportedFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return true, nil
}

func (c *fakeLocalComicsConn) LocalComicsEmbedded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.embedded
}

func (c *fakeLocalComicsConn) LocalRoots(ctx context.Context) ([]backend.LocalRoot, error) {
	c.rootsCalls.Add(1)
	c.mu.Lock()
	fn := c.rootsFn
	roots := slices.Clone(c.roots)
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return roots, nil
}

func (c *fakeLocalComicsConn) AddLocalRoot(ctx context.Context, path string) (backend.LocalRoot, error) {
	c.addCalls.Add(1)
	c.mu.Lock()
	c.lastAddedPath = path
	fn := c.addRootFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, path)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextRootID++
	root := backend.LocalRoot{
		ID:   fmt.Sprintf("root-%d", c.nextRootID),
		Path: path,
	}
	c.roots = append(c.roots, root)
	return root, nil
}

func (c *fakeLocalComicsConn) RemoveLocalRoot(ctx context.Context, id string) error {
	c.removeCalls.Add(1)
	c.mu.Lock()
	c.lastRemovedID = id
	fn := c.removeRootFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, id)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	before := len(c.roots)
	c.roots = slices.DeleteFunc(c.roots, func(r backend.LocalRoot) bool { return r.ID == id })
	if len(c.roots) == before {
		return backend.ErrNotFound
	}
	return nil
}

func (c *fakeLocalComicsConn) ScanLocalRoot(ctx context.Context, id string) (backend.LocalScanJob, error) {
	c.scanCalls.Add(1)
	c.mu.Lock()
	c.activeScanRootID = id
	fn := c.scanRootFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, id)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextJobID++
	return &fakeLocalScanJob{id: fmt.Sprintf("job-%d", c.nextJobID)}, nil
}

func (c *fakeLocalComicsConn) LocalScanStatus(ctx context.Context, job backend.LocalScanJob) (backend.LocalScanStatus, error) {
	c.statusCalls.Add(1)
	c.mu.Lock()
	fn := c.scanStatusFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, job)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	q := c.statusQueue[job.ID()]
	if len(q) == 0 {
		return backend.LocalScanStatus{State: backend.LocalScanRunning}, nil
	}
	reply := q[0]
	c.statusQueue[job.ID()] = q[1:]
	return reply.status, reply.err
}

func (c *fakeLocalComicsConn) queueScanStatuses(jobID string, replies ...scanStatusReply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.statusQueue[jobID] = append(c.statusQueue[jobID], replies...)
}

func (c *fakeLocalComicsConn) setRoots(roots ...backend.LocalRoot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roots = slices.Clone(roots)
}

// localComicsDriver runs an app with a deterministic UI-thread callback queue.
type localComicsDriver struct {
	t       *testing.T
	a       *app
	mu      sync.Mutex
	pending []func()
	wake    chan struct{}
}

func newLocalComicsDriver(t *testing.T, conn backend.Conn) *localComicsDriver {
	t.Helper()
	d := &localComicsDriver{
		t:    t,
		wake: make(chan struct{}, 1),
	}
	cfg := loadConfig(t.TempDir())
	d.a = newApp(cfg, &backend.MemoryTokens{}, d.post)
	d.a.conn = conn
	d.a.screen = screenMain
	t.Cleanup(func() {
		d.a.resetSession()
	})
	return d
}

func (d *localComicsDriver) post(fn func()) {
	d.mu.Lock()
	d.pending = append(d.pending, fn)
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *localComicsDriver) drain() int {
	n := 0
	for {
		d.mu.Lock()
		if len(d.pending) == 0 {
			d.mu.Unlock()
			return n
		}
		q := d.pending
		d.pending = nil
		d.mu.Unlock()
		for _, fn := range q {
			fn()
			n++
		}
	}
}

func (d *localComicsDriver) waitUntil(desc string, cond func() bool) {
	d.t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		d.drain()
		if cond() {
			return
		}
		select {
		case <-d.wake:
		case <-deadline.C:
			d.t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func (d *localComicsDriver) waitIdle() {
	d.t.Helper()
	d.waitUntil("inflight tasks idle", func() bool {
		return d.a.inflight.Load() == 0
	})
}

func (d *localComicsDriver) waitChan(desc string, ch <-chan struct{}) {
	d.t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		d.drain()
		select {
		case <-ch:
			d.drain()
			return
		case <-d.wake:
		case <-deadline.C:
			d.t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

// installPollGate replaces pollWait with a deterministic channel gate.
func installPollGate(st *localComicsState) chan struct{} {
	tick := make(chan struct{})
	st.pollInterval = time.Millisecond
	st.pollWait = func(ctx context.Context, _ time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-tick:
			return true
		}
	}
	return tick
}

func TestLocalComicsAccessStatesAndEmbeddedSemantics(t *testing.T) {
	t.Run("conn without LocalComics interface", func(t *testing.T) {
		d := newLocalComicsDriver(t, &baseFakeConn{})
		d.a.loadLocalRoots()
		st := d.a.localComicsState()
		if st.state != localComicsUnsupported || st.embedded || st.retryable() {
			t.Fatalf("got state=%v embedded=%v retryable=%v, want unsupported/false/false", st.state, st.embedded, st.retryable())
		}
		if err := d.a.addLocalRoot("/fiction/books"); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("addLocalRoot error = %v, want ErrNotSupported", err)
		}
		if err := d.a.removeLocalRoot("root-1"); !errors.Is(err, backend.ErrNotSupported) {
			t.Fatalf("removeLocalRoot error = %v, want ErrNotSupported", err)
		}
		if d.a.scanLocalRoot("root-1") {
			t.Fatal("scanLocalRoot should return false when unsupported")
		}
	})

	t.Run("API level below 17 returns false", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		fc.supportedFn = func(context.Context) (bool, error) { return false, nil }
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		if st.state != localComicsUnsupported || st.retryable() {
			t.Fatalf("got state=%v retryable=%v, want unsupported/false", st.state, st.retryable())
		}
		if fc.rootsCalls.Load() != 0 {
			t.Fatalf("LocalRoots should not be called when unsupported, got %d calls", fc.rootsCalls.Load())
		}
	})

	t.Run("supported returns ErrNotSupported", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		fc.supportedFn = func(context.Context) (bool, error) { return false, backend.ErrNotSupported }
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		if got := d.a.localComicsState().state; got != localComicsUnsupported {
			t.Fatalf("got state=%v, want unsupported", got)
		}
	})

	t.Run("remote server disabled ErrNotFound", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) { return nil, backend.ErrNotFound }
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		if st.state != localComicsDisabled || st.embedded || st.retryable() || !errors.Is(st.err, backend.ErrNotFound) {
			t.Fatalf("got state=%v embedded=%v retryable=%v err=%v", st.state, st.embedded, st.retryable(), st.err)
		}
		if err := d.a.addLocalRoot("/srv/manga"); !errors.Is(err, backend.ErrNotFound) {
			t.Fatalf("addLocalRoot error = %v, want ErrNotFound", err)
		}
	})

	t.Run("non-admin forbidden ErrForbidden", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) { return nil, backend.ErrForbidden }
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		if st.state != localComicsForbidden || st.retryable() || !errors.Is(st.err, backend.ErrForbidden) {
			t.Fatalf("got state=%v retryable=%v err=%v", st.state, st.retryable(), st.err)
		}
		if d.a.scanLocalRoot("root-1") {
			t.Fatal("scanLocalRoot should return false when forbidden")
		}
	})

	t.Run("transient failure is retryable and recovers", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		boom := errors.New("temporary outage")
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) { return nil, boom }
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		if st.state != localComicsFailed || !st.retryable() || !errors.Is(st.err, boom) {
			t.Fatalf("got state=%v retryable=%v err=%v", st.state, st.retryable(), st.err)
		}
		fc.mu.Lock()
		fc.rootsFn = nil
		fc.mu.Unlock()
		d.a.loadLocalRoots()
		d.waitIdle()
		if st.state != localComicsEmpty || st.err != nil {
			t.Fatalf("after retry: got state=%v err=%v, want empty/nil", st.state, st.err)
		}
	})

	t.Run("remote path not validated against local client filesystem", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		if d.a.localComicsState().embedded {
			t.Fatal("expected embedded=false for remote session")
		}
		// Path does not exist locally and uses POSIX/server-only syntax.
		remotePath := "/nonexistent/server/library/../manga/"
		if err := d.a.addLocalRoot("  " + remotePath + "  "); err != nil {
			t.Fatalf("remote addLocalRoot failed validation: %v", err)
		}
		d.waitIdle()
		fc.mu.Lock()
		got := fc.lastAddedPath
		fc.mu.Unlock()
		if got != remotePath {
			t.Fatalf("remote path sent = %q, want %q (trimmed verbatim, not locally normalized)", got, remotePath)
		}
		if st := d.a.localComicsState(); st.state != localComicsReady || len(st.roots) != 1 {
			t.Fatalf("got state=%v len(roots)=%d, want ready/1", st.state, len(st.roots))
		}
		// Duplicate local path rejection applies only to embedded sessions; remote delegates to server.
		if err := d.a.addLocalRoot(remotePath); err != nil {
			t.Fatalf("remote duplicate path should be sent to server, got %v", err)
		}
		d.waitIdle()
	})
}

func TestLocalComicsRootLifecyclePreservesDiskFiles(t *testing.T) {
	dir := t.TempDir()
	bookDir := filepath.Join(dir, "Fiction Saga")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dummyFile := filepath.Join(bookDir, "ch01.cbz")
	dummyData := []byte("fictional-comic-archive-payload")
	if err := os.WriteFile(dummyFile, dummyData, 0o600); err != nil {
		t.Fatal(err)
	}
	// Create a symlink alias to verify embedded duplicate normalization.
	// Windows needs Developer Mode or a privilege for this, so only the alias
	// check depends on it.
	aliasDir := filepath.Join(t.TempDir(), "saga-alias")
	symlinkErr := os.Symlink(dir, aliasDir)

	fc := newFakeLocalComicsConn(true)
	d := newLocalComicsDriver(t, fc)
	d.a.loadLocalRoots()
	d.waitIdle()
	st := d.a.localComicsState()
	if st.state != localComicsEmpty || !st.embedded {
		t.Fatalf("initial state=%v embedded=%v, want empty/true", st.state, st.embedded)
	}

	// Reject empty, whitespace, and NUL-byte paths.
	for _, bad := range []string{"", "   \t ", "/fiction/bad\x00path"} {
		if err := d.a.addLocalRoot(bad); !errors.Is(err, backend.ErrRejected) {
			t.Fatalf("addLocalRoot(%q) = %v, want ErrRejected", bad, err)
		}
	}

	// Add valid embedded root.
	if err := d.a.addLocalRoot("  " + dir + "  "); err != nil {
		t.Fatalf("addLocalRoot: %v", err)
	}
	// Concurrent add rejected.
	if err := d.a.addLocalRoot(filepath.Join(dir, "other")); !errors.Is(err, errLocalRootBusy) {
		t.Fatalf("concurrent addLocalRoot = %v, want errLocalRootBusy", err)
	}
	d.waitIdle()
	if st.state != localComicsReady || len(st.roots) != 1 {
		t.Fatalf("after add: state=%v roots=%+v", st.state, st.roots)
	}
	rootID := st.roots[0].ID

	// Duplicate normalized embedded paths rejected (trailing slash and symlink alias).
	if err := d.a.addLocalRoot(dir + string(filepath.Separator)); !errors.Is(err, errLocalRootDuplicate) {
		t.Fatalf("duplicate addLocalRoot(trailing slash) = %v, want errLocalRootDuplicate", err)
	}
	t.Run("symlink alias", func(t *testing.T) {
		if symlinkErr != nil {
			t.Skip(symlinkErr)
		}
		if err := d.a.addLocalRoot(aliasDir); !errors.Is(err, errLocalRootDuplicate) {
			t.Fatalf("duplicate addLocalRoot(%q) = %v, want errLocalRootDuplicate", aliasDir, err)
		}
	})

	// Unknown root remove rejected.
	if err := d.a.removeLocalRoot("does-not-exist"); !errors.Is(err, backend.ErrNotFound) {
		t.Fatalf("remove unknown root = %v, want ErrNotFound", err)
	}

	// Start a scan and verify removeLocalRoot cancels its poller cleanly.
	gate := installPollGate(st)
	if !d.a.scanLocalRoot(rootID) {
		t.Fatal("scanLocalRoot returned false")
	}
	d.waitUntil("scan running", func() bool {
		return st.scan(rootID) != nil && st.scan(rootID).phase == localScanRunning
	})
	pollDone := st.scan(rootID).pollDone

	// Remove root index entry ONLY.
	if err := d.a.removeLocalRoot(rootID); err != nil {
		t.Fatalf("removeLocalRoot: %v", err)
	}
	// Double remove rejected.
	if err := d.a.removeLocalRoot(rootID); !errors.Is(err, errLocalRootBusy) {
		t.Fatalf("double removeLocalRoot = %v, want errLocalRootBusy", err)
	}
	d.waitChan("scan poller stopped after root removal", pollDone)
	d.waitIdle()
	close(gate)

	if st.state != localComicsEmpty || len(st.roots) != 0 || st.scan(rootID) != nil {
		t.Fatalf("after remove: state=%v roots=%d scan=%+v", st.state, len(st.roots), st.scan(rootID))
	}

	// Critical invariant: original comic files on disk are completely untouched!
	gotData, err := os.ReadFile(dummyFile)
	if err != nil {
		t.Fatalf("dummy comic file missing after removeLocalRoot: %v", err)
	}
	if string(gotData) != string(dummyData) {
		t.Fatalf("dummy comic file modified: got %q, want %q", gotData, dummyData)
	}
}

func TestLocalComicsOfflineRemountTransitionAndIdempotentLoad(t *testing.T) {
	fc := newFakeLocalComicsConn(true)
	started := make(chan struct{})
	release := make(chan struct{})
	var callNum atomic.Int32
	fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) {
		if callNum.Add(1) == 1 {
			close(started)
			<-release
			return []backend.LocalRoot{{ID: "r1", Path: "/mnt/fiction-usb", Offline: true, Books: 0}}, nil
		}
		return []backend.LocalRoot{{ID: "r1", Path: "/mnt/fiction-usb", Offline: false, Books: 3}}, nil
	}

	d := newLocalComicsDriver(t, fc)
	d.a.loadLocalRoots()
	d.waitChan("first load started", started)
	// Idempotent load while already loading must not spawn a second request.
	d.a.loadLocalRoots()
	if got := fc.rootsCalls.Load(); got != 1 {
		t.Fatalf("expected idempotent load (1 call), got %d", got)
	}
	close(release)
	d.waitIdle()

	r, ok := d.a.localComicsState().root("r1")
	if !ok || !r.Offline || r.Books != 0 {
		t.Fatalf("offline root = (%+v, %v), want Offline=true Books=0", r, ok)
	}

	// Remounted transition updates Offline=false and Books=3.
	d.a.loadLocalRoots()
	d.waitIdle()
	r, ok = d.a.localComicsState().root("r1")
	if !ok || r.Offline || r.Books != 3 {
		t.Fatalf("remounted root = (%+v, %v), want Offline=false Books=3", r, ok)
	}
}

func TestLocalComicsLoadingMutationFailureDoesNotStickLoading(t *testing.T) {
	fc := newFakeLocalComicsConn(true)
	started := make(chan struct{})
	release := make(chan struct{})
	var listCall atomic.Int32
	fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) {
		if listCall.Add(1) == 1 {
			close(started)
			<-release
			return []backend.LocalRoot{{ID: "stale", Path: "/stale"}}, nil
		}
		return []backend.LocalRoot{{ID: "fresh", Path: "/fresh"}}, nil
	}
	addErr := errors.New("permission denied")
	fc.addRootFn = func(context.Context, string) (backend.LocalRoot, error) {
		return backend.LocalRoot{}, addErr
	}

	d := newLocalComicsDriver(t, fc)
	d.a.loadLocalRoots()
	d.waitChan("initial load started", started)
	if err := d.a.addLocalRoot("/restricted"); err != nil {
		t.Fatalf("addLocalRoot: %v", err)
	}
	close(release)
	d.waitIdle()

	st := d.a.localComicsState()
	if st.state != localComicsReady || !errors.Is(st.opErr, addErr) {
		t.Fatalf("got state=%v opErr=%v, want ready and addErr", st.state, st.opErr)
	}
	if _, ok := st.root("fresh"); !ok {
		t.Fatalf("expected fresh roots after reload, got %+v", st.roots)
	}
}

func TestLocalScanPollingPartialFailureAndRefresh(t *testing.T) {
	fc := newFakeLocalComicsConn(true)
	fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a", Books: 1})
	d := newLocalComicsDriver(t, fc)
	d.a.loadLocalRoots()
	d.waitIdle()

	st := d.a.localComicsState()
	tick := installPollGate(st)
	d.a.homePage = &homePage{}

	// First scan succeeds with partial failure (Books=4, Failed=2, Done=6).
	fc.queueScanStatuses("job-1",
		scanStatusReply{status: backend.LocalScanStatus{State: backend.LocalScanRunning, Done: 3}},
		scanStatusReply{status: backend.LocalScanStatus{State: backend.LocalScanSucceeded, Books: 4, Failed: 2}},
	)
	if !d.a.scanLocalRoot("r1") {
		t.Fatal("first scanLocalRoot returned false")
	}
	// Duplicate concurrent scan suppressed while starting.
	if d.a.scanLocalRoot("r1") {
		t.Fatal("duplicate scan while starting must be suppressed")
	}
	d.waitUntil("scan running", func() bool {
		return st.scan("r1") != nil && st.scan("r1").phase == localScanRunning
	})
	// Duplicate concurrent scan suppressed while running.
	if d.a.scanLocalRoot("r1") {
		t.Fatal("duplicate scan while running must be suppressed")
	}

	// Poll 1: running progress (indeterminate total).
	tick <- struct{}{}
	d.waitUntil("poll 1 progress", func() bool { return st.scan("r1").done == 3 })
	if st.scan("r1").phase != localScanRunning || st.scan("r1").partialFailure {
		t.Fatalf("unexpected running state: %+v", st.scan("r1"))
	}

	// Simulate server updating root book count when scan completes.
	fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a", Books: 5})
	libBefore := fc.libraryCalls.Load()
	rootsBefore := fc.rootsCalls.Load()
	pollDone := st.scan("r1").pollDone

	// Poll 2: partial failure completion.
	tick <- struct{}{}
	d.waitChan("scan poller exit", pollDone)
	d.waitIdle()

	scan := st.scan("r1")
	if scan.phase != localScanSucceeded || scan.books != 4 || scan.failed != 2 || scan.done != 6 || !scan.partialFailure || !scan.retryable {
		t.Fatalf("partial failure scan state = %+v", scan)
	}
	if fc.rootsCalls.Load() <= rootsBefore {
		t.Fatal("expected loadLocalRoots refresh after successful scan")
	}
	if fc.libraryCalls.Load() <= libBefore {
		t.Fatal("expected loadLibrary refresh after successful scan")
	}
	if !d.a.homePage.stale {
		t.Fatal("expected homeStale() after successful scan")
	}
	if r, _ := st.root("r1"); r.Books != 5 {
		t.Fatalf("expected updated root Books=5, got %d", r.Books)
	}

	// Incremental re-scan allowed after completion.
	fc.queueScanStatuses("job-2",
		scanStatusReply{status: backend.LocalScanStatus{State: backend.LocalScanSucceeded, Books: 5, Failed: 0}},
	)
	if !d.a.scanLocalRoot("r1") {
		t.Fatal("incremental re-scan after completion should be allowed")
	}
	d.waitUntil("job-2 running", func() bool { return st.scan("r1").jobID == "job-2" && st.scan("r1").phase == localScanRunning })
	pollDone2 := st.scan("r1").pollDone
	tick <- struct{}{}
	d.waitChan("job-2 poller exit", pollDone2)
	d.waitIdle()
	if scan = st.scan("r1"); scan.phase != localScanSucceeded || scan.partialFailure || scan.done != 5 {
		t.Fatalf("second scan state = %+v", scan)
	}
}

func TestLocalScanFailureRetryCancelAndSessionChanged(t *testing.T) {
	t.Run("total failure then retry succeeds", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a"})
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		tick := installPollGate(st)

		fc.queueScanStatuses("job-1",
			scanStatusReply{status: backend.LocalScanStatus{State: backend.LocalScanFailed, Done: 2, Error: "unreadable root"}},
		)
		if !d.a.scanLocalRoot("r1") {
			t.Fatal("scanLocalRoot returned false")
		}
		d.waitUntil("running", func() bool { return st.scan("r1").phase == localScanRunning })
		pollDone := st.scan("r1").pollDone
		tick <- struct{}{}
		d.waitChan("poll exit on total failure", pollDone)

		scan := st.scan("r1")
		if scan.phase != localScanFailed || scan.serverErr == nil || scan.serverErr.Error() != "unreadable root" || scan.partialFailure || !scan.retryable || scan.done != 2 {
			t.Fatalf("total failure state = %+v", scan)
		}

		// Retry succeeds.
		fc.queueScanStatuses("job-2",
			scanStatusReply{status: backend.LocalScanStatus{State: backend.LocalScanSucceeded, Books: 3}},
		)
		if !d.a.scanLocalRoot("r1") {
			t.Fatal("retry scanLocalRoot returned false")
		}
		d.waitUntil("job-2 running", func() bool { return st.scan("r1").jobID == "job-2" && st.scan("r1").phase == localScanRunning })
		pollDone2 := st.scan("r1").pollDone
		tick <- struct{}{}
		d.waitChan("job-2 exit", pollDone2)
		d.waitIdle()
		if st.scan("r1").phase != localScanSucceeded || st.scan("r1").books != 3 {
			t.Fatalf("retry state = %+v", st.scan("r1"))
		}
	})

	t.Run("unknown scan state fails retryably", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a"})
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		tick := installPollGate(st)

		fc.queueScanStatuses("job-1",
			scanStatusReply{status: backend.LocalScanStatus{State: backend.LocalScanState("mystery")}},
		)
		d.a.scanLocalRoot("r1")
		d.waitUntil("running", func() bool { return st.scan("r1").phase == localScanRunning })
		pollDone := st.scan("r1").pollDone
		tick <- struct{}{}
		d.waitChan("poll exit on unknown state", pollDone)

		scan := st.scan("r1")
		if scan.phase != localScanFailed || !errors.Is(scan.pollErr, backend.ErrLocalScanState) || !scan.retryable {
			t.Fatalf("unknown state = %+v", scan)
		}
	})

	t.Run("cancel polling stops loop cleanly without pretending server aborted", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a"})
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		installPollGate(st)

		if !d.a.scanLocalRoot("r1") {
			t.Fatal("scanLocalRoot returned false")
		}
		d.waitUntil("running", func() bool { return st.scan("r1").phase == localScanRunning })
		pollDone := st.scan("r1").pollDone
		if !d.a.cancelLocalScan("r1") {
			t.Fatal("cancelLocalScan returned false")
		}
		d.waitChan("canceled poller exit", pollDone)
		scan := st.scan("r1")
		if scan.phase != localScanCanceled || scan.job != nil || !scan.retryable {
			t.Fatalf("canceled scan state = %+v", scan)
		}
		// Canceling an already canceled scan returns false.
		if d.a.cancelLocalScan("r1") {
			t.Fatal("cancelLocalScan should return false when not active")
		}
	})

	t.Run("cancel while starting discards late job handle", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a"})
		scanStarted := make(chan struct{})
		scanRelease := make(chan struct{})
		fc.scanRootFn = func(context.Context, string) (backend.LocalScanJob, error) {
			close(scanStarted)
			<-scanRelease
			return &fakeLocalScanJob{id: "late-job"}, nil
		}
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()

		d.a.scanLocalRoot("r1")
		d.waitChan("ScanLocalRoot RPC started", scanStarted)
		if !d.a.cancelLocalScan("r1") {
			t.Fatal("cancelLocalScan while starting returned false")
		}
		close(scanRelease)
		d.waitIdle()
		scan := d.a.localComicsState().scan("r1")
		if scan.phase != localScanCanceled || scan.job != nil || scan.pollDone != nil {
			t.Fatalf("late job handle should be discarded: %+v", scan)
		}
	})

	t.Run("ErrLocalScanSessionChanged aborts polling and clears stale handle", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a"})
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		tick := installPollGate(st)

		fc.queueScanStatuses("job-1",
			scanStatusReply{err: backend.ErrLocalScanSessionChanged},
		)
		d.a.scanLocalRoot("r1")
		d.waitUntil("running", func() bool { return st.scan("r1").phase == localScanRunning })
		pollDone := st.scan("r1").pollDone
		tick <- struct{}{}
		d.waitChan("poll exit on session change", pollDone)

		scan := st.scan("r1")
		if scan.phase != localScanSessionChanged || scan.job != nil || !errors.Is(scan.pollErr, backend.ErrLocalScanSessionChanged) || !scan.retryable {
			t.Fatalf("session changed state = %+v", scan)
		}
	})
}

func TestLocalComicsResetSessionCancelsPollersAndChangeSourcesInvalidates(t *testing.T) {
	t.Run("resetSession cancels active pollers and discards stale results", func(t *testing.T) {
		fcA := newFakeLocalComicsConn(true)
		fcA.setRoots(backend.LocalRoot{ID: "acct-a-root", Path: "/acct-a"})
		statusEntered := make(chan struct{})
		statusRelease := make(chan struct{})
		fcA.scanStatusFn = func(ctx context.Context, _ backend.LocalScanJob) (backend.LocalScanStatus, error) {
			close(statusEntered)
			<-statusRelease
			return backend.LocalScanStatus{State: backend.LocalScanSucceeded, Books: 99}, nil
		}

		d := newLocalComicsDriver(t, fcA)
		d.a.loadLocalRoots()
		d.waitIdle()
		stA := d.a.localComicsState()
		tick := installPollGate(stA)
		d.a.scanLocalRoot("acct-a-root")
		d.waitUntil("running", func() bool { return stA.scan("acct-a-root").phase == localScanRunning })
		pollDone := stA.scan("acct-a-root").pollDone

		// Trigger an in-flight LocalScanStatus call, then switch account via resetSession.
		tick <- struct{}{}
		d.waitChan("LocalScanStatus in flight", statusEntered)

		fcB := newFakeLocalComicsConn(false)
		fcB.setRoots(backend.LocalRoot{ID: "acct-b-root", Path: "/acct-b"})
		d.a.resetSession()
		d.a.conn = fcB

		close(statusRelease)
		d.waitChan("account A poller stopped", pollDone)
		d.drain()

		if d.a.localComics != nil {
			t.Fatalf("expected clean localComics state after resetSession, got %+v", d.a.localComics)
		}
		d.a.loadLocalRoots()
		d.waitIdle()
		stB := d.a.localComicsState()
		if stB.embedded || len(stB.roots) != 1 || stB.roots[0].ID != "acct-b-root" {
			t.Fatalf("account B state polluted: %+v", stB)
		}
	})

	t.Run("Change.Sources invalidates loaded local roots and discards stale in-flight load", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		firstStarted := make(chan struct{})
		firstRelease := make(chan struct{})
		var listCall atomic.Int32
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) {
			switch listCall.Add(1) {
			case 1:
				return []backend.LocalRoot{{ID: "r1", Path: "/fiction/1", Books: 1}}, nil
			case 2:
				close(firstStarted)
				<-firstRelease
				return []backend.LocalRoot{{ID: "r1", Path: "/fiction/1", Books: 2}}, nil
			default:
				return []backend.LocalRoot{{ID: "r1", Path: "/fiction/1", Books: 5}}, nil
			}
		}

		d := newLocalComicsDriver(t, fc)
		// Unloaded coordinator must not eagerly fetch on Change.Sources.
		d.a.changes.Change = backend.Change{Sources: true}
		d.a.applyChanges()
		if fc.rootsCalls.Load() != 0 {
			t.Fatalf("expected 0 LocalRoots calls while unloaded, got %d", fc.rootsCalls.Load())
		}

		// Load once (call 1).
		d.a.loadLocalRoots()
		d.waitIdle()
		if r, _ := d.a.localComicsState().root("r1"); r.Books != 1 {
			t.Fatalf("initial Books = %d, want 1", r.Books)
		}

		// Start slow reload (call 2), then invalidate with Change.Sources (call 3).
		d.a.loadLocalRoots()
		d.waitChan("slow reload started", firstStarted)
		d.a.changes.Change = backend.Change{Sources: true}
		d.a.applyChanges()
		close(firstRelease)
		d.waitIdle()

		if r, _ := d.a.localComicsState().root("r1"); r.Books != 5 {
			t.Fatalf("stale load overwrote fresh Change.Sources reload: Books=%d, want 5", r.Books)
		}
	})
}

func TestLocalSourceSharedFeaturesIntegration(t *testing.T) {
	// Fictional local comic source works seamlessly with existing shared helpers:
	// workch.Unify, shelfWorks, bookmarks, reading stats, and upscale.Route.
	localSrc := backend.Source{ID: "local-1", Name: "Local Disk", Local: true}
	if !localSrc.Local {
		t.Fatal("expected local source flag")
	}

	// Unaligned volume-based local chapters vs serialized online chapters must stay separate sequences.
	unified := workch.Unify(10, []workch.Source{
		{
			Manga: 10,
			Title: "Harbor Mist",
			Chapters: []workch.Chapter{
				{ID: 101, Name: "Vol. 1"},
				{ID: 102, Name: "Vol. 2"},
			},
		},
		{
			Manga: 20,
			Title: "Harbor Mist",
			Chapters: []workch.Chapter{
				{ID: 201, Name: "Ch. 1"},
				{ID: 202, Name: "Ch. 2"},
				{ID: 203, Name: "Ch. 3"},
			},
		},
	}, nil)
	if len(unified.Sequences) != 2 {
		t.Fatalf("expected unaligned local volume vs serialized chapters to stay separate sequences, got %d", len(unified.Sequences))
	}

	// shelfWorks projection holds local member alongside remote member.
	d := newLocalComicsDriver(t, newFakeLocalComicsConn(true))
	card := &manga{
		id:         10,
		title:      "Harbor Mist",
		source:     localSrc.ID,
		sourceName: localSrc.Name,
		work:       &shelfWork{Work: backend.Work{ID: 7, PrimaryMangaID: 10, MangaIDs: []int{10, 20}}},
	}
	d.a.acceptShelfWorks(backend.WorkLibrary{
		Entries: []backend.WorkLibraryEntry{{
			Work:  card.work.Work,
			Manga: backend.Manga{ID: 10, Title: "Harbor Mist", SourceID: localSrc.ID, SourceName: localSrc.Name},
		}},
	})
	if d.a.shelfWorks[10] == nil || d.a.shelfWorks[20] == nil || d.a.shelfWorks[10] != d.a.shelfWorks[20] {
		t.Fatalf("expected shared shelfWorks projection for local and remote members: %+v", d.a.shelfWorks)
	}

	// Bookmark state snapshot/restore works identically for local chapters.
	since := d.a.bookmarkSnapshot()
	d.a.bookmarks.revision++
	d.a.bookmarks.chapters[101] = chapterBookmarkState{bookmarked: true, revision: d.a.bookmarks.revision}
	d.a.bookmarks.pages[101] = pageBookmarkState{pages: []int{4, 9}, revision: d.a.bookmarks.revision}
	det := &detail{m: card, chapters: []chapter{{id: 101, name: "Vol. 1"}}}
	d.a.restoreBookmarks(det, since)
	if !det.chapters[0].bookmarked || !slices.Equal(det.chapters[0].pageMarks, []int{4, 9}) {
		t.Fatalf("bookmarks not restored on local chapter: %+v", det.chapters[0])
	}

	// Reading stats summarize local source reads through the shared home.SummarizeSources pipeline.
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	stats := home.SummarizeSources(
		[]home.StatRead{{Manga: 10, At: now.Add(-time.Hour).Unix(), Read: true}},
		[]int{10},
		now,
	)
	if stats.YearDone != 1 || stats.MonthDone != 1 || stats.WeekDone != 1 || !stats.Any {
		t.Fatalf("unexpected local stats summary: %+v", stats)
	}

	// Upscale eligibility uses the shared upscale.Route helper (no local-only fork).
	installed := map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	if !upscale.ModelAvailable(upscale.ModelWaifu2xV3Art, installed) {
		t.Fatal("expected Waifu2x V3 Art available with CoreML engine")
	}
	decision := upscale.Route(upscale.RouteRequest{
		Mode:      upscale.ModeAI,
		Model:     upscale.ModelWaifu2xV3Art,
		Installed: installed,
		Profile:   upscale.ImageProfile{Width: 1000, Height: 1400},
	})
	if decision.Kind != upscale.DecisionAI || decision.Model != upscale.ModelWaifu2xV3Art {
		t.Fatalf("unexpected upscale decision for local comic page: %+v", decision)
	}
}

func TestLocalComicsAddCompletesBeforeRemoveWithStaleFlag(t *testing.T) {
	fc := newFakeLocalComicsConn(false)
	fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/srv/old"})

	addStarted := make(chan struct{})
	addRelease := make(chan struct{})
	rmStarted := make(chan struct{})
	rmRelease := make(chan struct{})

	fc.addRootFn = func(context.Context, string) (backend.LocalRoot, error) {
		close(addStarted)
		<-addRelease
		return backend.LocalRoot{ID: "r2", Path: "/srv/new"}, nil
	}
	fc.removeRootFn = func(context.Context, string) error {
		close(rmStarted)
		<-rmRelease
		// Server removes r1 only once the remove completes.
		fc.setRoots(backend.LocalRoot{ID: "r2", Path: "/srv/new"})
		return nil
	}

	d := newLocalComicsDriver(t, fc)
	d.a.loadLocalRoots()
	d.waitIdle()
	rootsBefore := fc.rootsCalls.Load()

	if err := d.a.addLocalRoot("/srv/new"); err != nil {
		t.Fatalf("addLocalRoot: %v", err)
	}
	d.waitChan("add started", addStarted)
	if err := d.a.removeLocalRoot("r1"); err != nil {
		t.Fatalf("removeLocalRoot: %v", err)
	}
	d.waitChan("remove started", rmStarted)

	// Mark stale while both add and remove are in flight.
	d.a.changes.Change = backend.Change{Sources: true}
	d.a.applyChanges()
	if got := fc.rootsCalls.Load(); got != rootsBefore {
		t.Fatalf("expected no reload while mutations in flight, got %d vs %d", got, rootsBefore)
	}

	// Finish add FIRST: remove is still in flight, so reload must be deferred
	// to avoid resurrecting r1 from a pre-remove list response.
	close(addRelease)
	d.waitUntil("add completed", func() bool { return !d.a.localComicsState().adding })
	if got := fc.rootsCalls.Load(); got != rootsBefore {
		t.Fatalf("add completion triggered reload while remove still in flight (%d vs %d)", got, rootsBefore)
	}
	if !d.a.localComicsState().stale {
		t.Fatal("expected stale flag to stay set until remove completes")
	}

	// Finish remove: now the deferred reload runs and converges to {r2}.
	close(rmRelease)
	d.waitIdle()
	if got := fc.rootsCalls.Load(); got != rootsBefore+1 {
		t.Fatalf("expected single reload after remove finished, got %d vs %d", got, rootsBefore+1)
	}
	st := d.a.localComicsState()
	if _, ok := st.root("r1"); ok {
		t.Fatalf("removed root r1 was resurrected: %+v", st.roots)
	}
	if _, ok := st.root("r2"); !ok {
		t.Fatalf("expected added root r2 in final list: %+v", st.roots)
	}
}

func TestLocalComicsMutationsFromUnloadedOrFailedRequireReload(t *testing.T) {
	t.Run("add from unloaded does not claim ready before LocalRoots succeeds", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		listStarted := make(chan struct{})
		listRelease := make(chan struct{})
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) {
			close(listStarted)
			<-listRelease
			return []backend.LocalRoot{
				{ID: "r-existing", Path: "/srv/existing"},
				{ID: "r-added", Path: "/srv/added"},
			}, nil
		}
		fc.addRootFn = func(context.Context, string) (backend.LocalRoot, error) {
			return backend.LocalRoot{ID: "r-added", Path: "/srv/added"}, nil
		}

		d := newLocalComicsDriver(t, fc)
		if err := d.a.addLocalRoot("/srv/added"); err != nil {
			t.Fatalf("addLocalRoot: %v", err)
		}
		d.waitChan("post-add reload started", listStarted)
		st := d.a.localComicsState()
		if st.state != localComicsLoading {
			t.Fatalf("expected loading until LocalRoots succeeds, got state=%v roots=%+v", st.state, st.roots)
		}
		if len(st.roots) != 0 {
			t.Fatalf("should not expose partial root list before reload succeeds: %+v", st.roots)
		}
		close(listRelease)
		d.waitIdle()
		if st.state != localComicsReady || len(st.roots) != 2 {
			t.Fatalf("after reload: state=%v roots=%+v, want ready with 2 roots", st.state, st.roots)
		}
	})

	t.Run("add from failed stays failed if reload fails", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		boom := errors.New("list unavailable")
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) { return nil, boom }
		fc.addRootFn = func(context.Context, string) (backend.LocalRoot, error) {
			return backend.LocalRoot{ID: "r-added", Path: "/srv/added"}, nil
		}

		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		if st.state != localComicsFailed {
			t.Fatalf("initial state=%v, want failed", st.state)
		}
		if err := d.a.addLocalRoot("/srv/added"); err != nil {
			t.Fatalf("addLocalRoot: %v", err)
		}
		d.waitIdle()
		if st.state != localComicsFailed || !st.retryable() || len(st.roots) != 0 {
			t.Fatalf("expected failed state with no partial list, got state=%v retryable=%v roots=%+v", st.state, st.retryable(), st.roots)
		}
	})

	t.Run("remove from unloaded does not claim empty before LocalRoots succeeds", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		listStarted := make(chan struct{})
		listRelease := make(chan struct{})
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) {
			close(listStarted)
			<-listRelease
			return []backend.LocalRoot{{ID: "r-other", Path: "/srv/other"}}, nil
		}
		fc.removeRootFn = func(context.Context, string) error { return nil }

		d := newLocalComicsDriver(t, fc)
		if err := d.a.removeLocalRoot("r-old"); err != nil {
			t.Fatalf("removeLocalRoot: %v", err)
		}
		d.waitChan("post-remove reload started", listStarted)
		st := d.a.localComicsState()
		if st.state != localComicsLoading {
			t.Fatalf("expected loading until LocalRoots succeeds, got state=%v", st.state)
		}
		close(listRelease)
		d.waitIdle()
		if st.state != localComicsReady || len(st.roots) != 1 || st.roots[0].ID != "r-other" {
			t.Fatalf("after reload: state=%v roots=%+v, want ready with r-other", st.state, st.roots)
		}
	})

	t.Run("remove from failed stays failed if reload fails", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		boom := errors.New("list unavailable")
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) { return nil, boom }
		fc.removeRootFn = func(context.Context, string) error { return nil }

		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		if st.state != localComicsFailed {
			t.Fatalf("initial state=%v, want failed", st.state)
		}
		if err := d.a.removeLocalRoot("r-old"); err != nil {
			t.Fatalf("removeLocalRoot: %v", err)
		}
		d.waitIdle()
		if st.state != localComicsFailed || !st.retryable() {
			t.Fatalf("expected failed state after failed post-remove reload, got state=%v retryable=%v", st.state, st.retryable())
		}
	})
}

func TestLocalComicsLoadPrunesOrphanScans(t *testing.T) {
	fc := newFakeLocalComicsConn(true)
	fc.setRoots(
		backend.LocalRoot{ID: "keep", Path: "/fiction/keep"},
		backend.LocalRoot{ID: "gone", Path: "/fiction/gone"},
		backend.LocalRoot{ID: "removing", Path: "/fiction/removing"},
	)
	d := newLocalComicsDriver(t, fc)
	d.a.loadLocalRoots()
	d.waitIdle()
	st := d.a.localComicsState()
	installPollGate(st)

	if !d.a.scanLocalRoot("keep") || !d.a.scanLocalRoot("gone") {
		t.Fatal("failed to start scans")
	}
	d.waitUntil("both scans running", func() bool {
		return st.scan("keep") != nil && st.scan("keep").phase == localScanRunning &&
			st.scan("gone") != nil && st.scan("gone").phase == localScanRunning
	})
	gonePollDone := st.scan("gone").pollDone
	// Simulate an in-flight removal entry that reload must not prematurely delete.
	st.removing["removing"] = true
	st.scans["removing"] = &localScanState{rootID: "removing", phase: localScanCanceled}

	// Server list no longer contains "gone" or "removing".
	fc.setRoots(backend.LocalRoot{ID: "keep", Path: "/fiction/keep"})
	d.a.loadLocalRoots()
	d.waitChan("orphan scan poller stopped", gonePollDone)
	d.waitIdle()

	if st.scan("gone") != nil {
		t.Fatalf("expected orphan scan for gone to be pruned, got %+v", st.scan("gone"))
	}
	if st.scan("keep") == nil || st.scan("keep").phase != localScanRunning {
		t.Fatalf("expected keep scan to stay running, got %+v", st.scan("keep"))
	}
	if st.scan("removing") == nil {
		t.Fatal("expected in-flight removing scan entry to be preserved until remove completes")
	}
}

func TestLocalScanStatusNotFoundReconcilesRoots(t *testing.T) {
	t.Run("root deleted externally is reconciled via reload", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a"})
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		tick := installPollGate(st)

		fc.queueScanStatuses("job-1", scanStatusReply{err: backend.ErrNotFound})
		if !d.a.scanLocalRoot("r1") {
			t.Fatal("scanLocalRoot returned false")
		}
		d.waitUntil("scan running", func() bool { return st.scan("r1").phase == localScanRunning })
		pollDone := st.scan("r1").pollDone
		rootsBefore := fc.rootsCalls.Load()

		// Root disappears server-side before poll returns ErrNotFound.
		fc.setRoots()
		tick <- struct{}{}
		d.waitChan("poller stopped on ErrNotFound", pollDone)
		d.waitIdle()

		if fc.rootsCalls.Load() <= rootsBefore {
			t.Fatal("expected reloadLocalRoots after ErrNotFound in LocalScanStatus")
		}
		if st.state != localComicsEmpty || len(st.roots) != 0 || st.scan("r1") != nil {
			t.Fatalf("expected empty roots and pruned scan after reconcile, got state=%v roots=%+v scan=%+v", st.state, st.roots, st.scan("r1"))
		}
	})

	t.Run("feature disabled transitions to localComicsDisabled", func(t *testing.T) {
		fc := newFakeLocalComicsConn(false)
		fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/srv/a"})
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		tick := installPollGate(st)

		fc.queueScanStatuses("job-1", scanStatusReply{err: backend.ErrNotFound})
		if !d.a.scanLocalRoot("r1") {
			t.Fatal("scanLocalRoot returned false")
		}
		d.waitUntil("scan running", func() bool { return st.scan("r1").phase == localScanRunning })
		pollDone := st.scan("r1").pollDone

		fc.mu.Lock()
		fc.rootsFn = func(context.Context) ([]backend.LocalRoot, error) { return nil, backend.ErrNotFound }
		fc.mu.Unlock()
		tick <- struct{}{}
		d.waitChan("poller stopped on disabled ErrNotFound", pollDone)
		d.waitIdle()

		if st.state != localComicsDisabled || len(st.roots) != 0 {
			t.Fatalf("expected localComicsDisabled after reconcile, got state=%v roots=%+v", st.state, st.roots)
		}
	})
}

func TestLocalScanFreshStatePerAttemptAndNilSessionCtx(t *testing.T) {
	t.Run("rapid cancel and restart preserves previous poller handles", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		fc.setRoots(backend.LocalRoot{ID: "r1", Path: "/fiction/a"})
		d := newLocalComicsDriver(t, fc)
		d.a.loadLocalRoots()
		d.waitIdle()
		st := d.a.localComicsState()
		installPollGate(st)

		if !d.a.scanLocalRoot("r1") {
			t.Fatal("first scanLocalRoot returned false")
		}
		d.waitUntil("first scan running", func() bool {
			return st.scan("r1") != nil && st.scan("r1").phase == localScanRunning
		})
		first := st.scan("r1")
		firstDone := first.pollDone

		if !d.a.cancelLocalScan("r1") {
			t.Fatal("cancelLocalScan returned false")
		}
		if !d.a.scanLocalRoot("r1") {
			t.Fatal("second scanLocalRoot returned false")
		}
		d.waitUntil("second scan running", func() bool {
			return st.scan("r1") != nil && st.scan("r1") != first && st.scan("r1").phase == localScanRunning
		})
		second := st.scan("r1")
		secondDone := second.pollDone

		if first == second {
			t.Fatal("expected fresh *localScanState pointer per scan attempt")
		}
		if first.pollDone != firstDone || firstDone == secondDone {
			t.Fatal("expected previous poller pollDone handle to remain distinct and intact")
		}
		d.waitChan("first poller exited cleanly", firstDone)
		if !d.a.cancelLocalScan("r1") {
			t.Fatal("cancelLocalScan on second attempt returned false")
		}
		d.waitChan("second poller exited cleanly", secondDone)
	})

	t.Run("pollLocalScan guards nil sessionCtx", func(t *testing.T) {
		fc := newFakeLocalComicsConn(true)
		d := newLocalComicsDriver(t, fc)
		st := d.a.localComicsState()
		scan := &localScanState{rootID: "r1", phase: localScanRunning, seq: 1, job: &fakeLocalScanJob{id: "j1"}}
		st.scans["r1"] = scan

		d.a.sessionCtx = nil
		d.a.pollLocalScan(st, scan, fc, scan.job, scan.seq)

		if scan.phase != localScanSessionChanged || scan.job != nil || !errors.Is(scan.pollErr, backend.ErrLocalScanSessionChanged) || !scan.retryable {
			t.Fatalf("expected session_changed state on nil sessionCtx, got %+v", scan)
		}
	})
}
