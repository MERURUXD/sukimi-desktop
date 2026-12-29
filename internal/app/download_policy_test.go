package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// fakeDownloadPolicyConn embeds backend.Conn (unused methods stay nil) and
// implements backend.DownloadPolicy + backend.Downloads for deterministic tests.
type fakeDownloadPolicyConn struct {
	backend.Conn

	mu sync.Mutex

	supportedFn    func(ctx context.Context) (bool, error)
	scopeFn        func(ctx context.Context) (backend.DownloadScope, error)
	setScopeFn     func(ctx context.Context, patch backend.DownloadScopePatch) (backend.DownloadScope, error)
	setCatFn       func(ctx context.Context, categoryID int, include backend.Inclusion) error
	keepFn         func(ctx context.Context, chapters []int) (int, error)
	aheadFn        func(ctx context.Context, anchor int, chapters []int) (backend.DownloadWindow, error)
	downloadQueueF func(ctx context.Context) (backend.DownloadQueue, error)

	supportedCalls int
	scopeCalls     int
	setScopeCalls  int
	setCatCalls    int
	keepCalls      int
	aheadCalls     []aheadCall
	queueCalls     int
}

type aheadCall struct {
	anchor   int
	chapters []int
}

func (f *fakeDownloadPolicyConn) DownloadPolicySupported(ctx context.Context) (bool, error) {
	f.mu.Lock()
	f.supportedCalls++
	fn := f.supportedFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return true, nil
}

func (f *fakeDownloadPolicyConn) DownloadScope(ctx context.Context) (backend.DownloadScope, error) {
	f.mu.Lock()
	f.scopeCalls++
	fn := f.scopeFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return backend.DownloadScope{DefaultCategory: backend.InclusionUnset, Categories: map[int]backend.Inclusion{}}, nil
}

func (f *fakeDownloadPolicyConn) SetDownloadScope(ctx context.Context, patch backend.DownloadScopePatch) (backend.DownloadScope, error) {
	f.mu.Lock()
	f.setScopeCalls++
	fn := f.setScopeFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, patch)
	}
	out := backend.DownloadScope{DefaultCategory: backend.InclusionUnset, Categories: map[int]backend.Inclusion{}}
	if patch.Favorites != nil {
		out.Favorites = *patch.Favorites
	}
	if patch.ShelfID != nil {
		out.ShelfID = *patch.ShelfID
	}
	if patch.DefaultCategory != nil {
		out.DefaultCategory = *patch.DefaultCategory
	}
	return out, nil
}

func (f *fakeDownloadPolicyConn) SetCategoryDownload(ctx context.Context, categoryID int, include backend.Inclusion) error {
	f.mu.Lock()
	f.setCatCalls++
	fn := f.setCatFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, categoryID, include)
	}
	return nil
}

func (f *fakeDownloadPolicyConn) KeepDownloads(ctx context.Context, chapters []int) (int, error) {
	f.mu.Lock()
	f.keepCalls++
	fn := f.keepFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, chapters)
	}
	return len(chapters), nil
}

func (f *fakeDownloadPolicyConn) SetDownloadAhead(ctx context.Context, anchor int, chapters []int) (backend.DownloadWindow, error) {
	f.mu.Lock()
	f.aheadCalls = append(f.aheadCalls, aheadCall{anchor: anchor, chapters: slices.Clone(chapters)})
	fn := f.aheadFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, anchor, chapters)
	}
	return backend.DownloadWindow{Queued: len(chapters), Chapters: slices.Clone(chapters)}, nil
}

func (f *fakeDownloadPolicyConn) DownloadQueue(ctx context.Context) (backend.DownloadQueue, error) {
	f.mu.Lock()
	f.queueCalls++
	fn := f.downloadQueueF
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return backend.DownloadQueue{}, nil
}

func (f *fakeDownloadPolicyConn) Kind() backend.Kind {
	return backend.Shiki
}

func (f *fakeDownloadPolicyConn) Library(context.Context) (backend.Library, error) {
	return backend.Library{}, nil
}

func (f *fakeDownloadPolicyConn) Categories(context.Context) ([]backend.CategoryDetail, error) {
	return nil, nil
}

func (f *fakeDownloadPolicyConn) GlobalMeta(context.Context, string) (map[string]string, error) {
	return nil, nil
}

func (f *fakeDownloadPolicyConn) SaveProgress(context.Context, backend.Progress) (backend.Unread, error) {
	return backend.Unread{Manga: 1}, nil
}

func (f *fakeDownloadPolicyConn) getAheadCalls() []aheadCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]aheadCall, len(f.aheadCalls))
	for i, c := range f.aheadCalls {
		out[i] = aheadCall{anchor: c.anchor, chapters: slices.Clone(c.chapters)}
	}
	return out
}

func (f *fakeDownloadPolicyConn) getQueueCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queueCalls
}

func (f *fakeDownloadPolicyConn) getScopeCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.scopeCalls
}

func (f *fakeDownloadPolicyConn) getSetScopeCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.setScopeCalls
}

// unsupportedPolicyConn implements backend.Conn without backend.DownloadPolicy.
type unsupportedPolicyConn struct{ backend.Conn }

// policyTestEnv wraps a lightweight *app with deterministic UI posting and
// manual read-ahead timer control.
type policyTestEnv struct {
	t      *testing.T
	a      *app
	mu     sync.Mutex
	queue  []func()
	wake   chan struct{}
	timers []*fakeTimer
}

type fakeTimer struct {
	fn        func()
	cancelled bool
	fired     bool
}

func newPolicyTestEnv(t *testing.T, conn backend.Conn) *policyTestEnv {
	t.Helper()
	e := &policyTestEnv{
		t:    t,
		wake: make(chan struct{}, 16),
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &app{
		cfg:        loadConfig(t.TempDir()),
		conn:       conn,
		gen:        1,
		sessionCtx: ctx,
		stop:       cancel,
		now:        time.Unix(1_700_000_000, 0),
		post: func(fn func()) {
			e.mu.Lock()
			e.queue = append(e.queue, fn)
			e.mu.Unlock()
			select {
			case e.wake <- struct{}{}:
			default:
			}
		},
	}
	e.a = a
	t.Cleanup(func() {
		a.resetDownloadPolicy()
		if a.stop != nil {
			a.stop()
		}
	})

	origSched := readAheadSchedule
	readAheadSchedule = func(_ time.Duration, fn func()) func() {
		ft := &fakeTimer{fn: fn}
		e.mu.Lock()
		e.timers = append(e.timers, ft)
		e.mu.Unlock()
		return func() {
			e.mu.Lock()
			ft.cancelled = true
			e.mu.Unlock()
		}
	}
	t.Cleanup(func() { readAheadSchedule = origSched })
	return e
}

func (e *policyTestEnv) drain() {
	e.t.Helper()
	for {
		e.mu.Lock()
		if len(e.queue) == 0 {
			e.mu.Unlock()
			return
		}
		fn := e.queue[0]
		e.queue = e.queue[1:]
		e.mu.Unlock()
		fn()
	}
}

func (e *policyTestEnv) waitUntil(msg string, cond func() bool) {
	e.t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		e.drain()
		if cond() {
			return
		}
		select {
		case <-e.wake:
		case <-deadline.C:
			e.t.Fatalf("timed out waiting for: %s", msg)
		}
	}
}

func (e *policyTestEnv) fireLatestTimer() *fakeTimer {
	e.t.Helper()
	e.mu.Lock()
	if len(e.timers) == 0 {
		e.mu.Unlock()
		e.t.Fatal("no scheduled read-ahead timer")
	}
	ft := e.timers[len(e.timers)-1]
	ft.fired = true
	fn := ft.fn
	e.mu.Unlock()
	fn()
	return ft
}

func (e *policyTestEnv) newSingleReader(mangaID int, chIDs []int, curIdx int) *reader {
	chs := make([]chapter, len(chIDs))
	for i, id := range chIDs {
		chs[i] = chapter{id: id, name: "Ch"}
	}
	d := &detail{m: &manga{id: mangaID}, chapters: chs}
	cur := step{d: d, id: chIDs[curIdx]}
	r := &reader{
		d:     d,
		path:  []step{cur},
		pages: []page{{step: 0, num: 0, total: 2}, {step: 0, num: 1, total: 2}},
		cur:   cur,
		index: 0,
	}
	r.useCfg(e.a.cfg)
	e.a.reader = r
	e.a.screen = screenReader
	return r
}

func TestDownloadPrecedenceTable(t *testing.T) {
	tests := []struct {
		name     string
		scope    backend.DownloadScope
		fav      bool
		shelf    bool
		cats     []int
		wantElig bool
		wantExcl bool
		wantWhy  string
	}{
		{
			name:     "unrestricted_allows_all",
			scope:    backend.DownloadScope{DefaultCategory: backend.InclusionUnset},
			cats:     []int{1},
			wantElig: true, wantWhy: "unrestricted",
		},
		{
			name:     "category_exclude_beats_favorite_and_shelf_and_include",
			scope:    backend.DownloadScope{Favorites: true, ShelfID: 7, Categories: map[int]backend.Inclusion{1: backend.InclusionInclude, 2: backend.InclusionExclude}},
			fav:      true,
			shelf:    true,
			cats:     []int{1, 2},
			wantElig: false, wantExcl: true, wantWhy: "category_exclude",
		},
		{
			name:     "default_exclude_beats_favorite_and_shelf",
			scope:    backend.DownloadScope{Favorites: true, ShelfID: 7, DefaultCategory: backend.InclusionExclude},
			fav:      true,
			shelf:    true,
			cats:     nil,
			wantElig: false, wantExcl: true, wantWhy: "default_exclude",
		},
		{
			name:     "favorite_matches_when_not_excluded",
			scope:    backend.DownloadScope{Favorites: true},
			fav:      true,
			cats:     []int{1},
			wantElig: true, wantWhy: "favorite",
		},
		{
			name:     "shelf_matches_when_not_excluded",
			scope:    backend.DownloadScope{ShelfID: 9},
			shelf:    true,
			cats:     []int{1},
			wantElig: true, wantWhy: "shelf",
		},
		{
			name:     "restricted_unmatched_rejected",
			scope:    backend.DownloadScope{Favorites: true, Categories: map[int]backend.Inclusion{5: backend.InclusionInclude}},
			cats:     []int{1},
			wantElig: false, wantExcl: false, wantWhy: "not_matched",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := evalDownloadPrecedence(tc.scope, tc.fav, tc.shelf, tc.cats)
			if got.Eligible != tc.wantElig || got.Excluded != tc.wantExcl || got.Reason != tc.wantWhy {
				t.Fatalf("evalDownloadPrecedence = %+v; want eligible=%v excluded=%v reason=%q",
					got, tc.wantElig, tc.wantExcl, tc.wantWhy)
			}
			if readAheadExcluded(tc.scope, tc.cats) != tc.wantExcl {
				t.Fatalf("readAheadExcluded mismatch")
			}
		})
	}
}

func TestDownloadPolicyLoadSaveAndValidation(t *testing.T) {
	conn := &fakeDownloadPolicyConn{
		scopeFn: func(context.Context) (backend.DownloadScope, error) {
			return backend.DownloadScope{
				Favorites:       true,
				ShelfID:         3,
				DefaultCategory: backend.InclusionUnset,
				Categories:      map[int]backend.Inclusion{10: backend.InclusionInclude},
			}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	st := e.a.downloadPolicy()
	if st.status != dlPolicyUnloaded {
		t.Fatalf("initial status = %v; want dlPolicyUnloaded", st.status)
	}

	e.a.loadDownloadPolicy()
	if st.status != dlPolicyLoading {
		t.Fatalf("loading status = %v; want dlPolicyLoading", st.status)
	}
	e.waitUntil("policy ready", func() bool { return st.status == dlPolicyReady })
	if !st.scope.Favorites || st.scope.ShelfID != 3 || st.scope.Categories[10] != backend.InclusionInclude {
		t.Fatalf("unexpected scope: %+v", st.scope)
	}

	// Reject smart shelf with nonempty BackgroundBlock locally (no server call).
	blockedID := int64(42)
	blockedShelf := &backend.SmartShelf{ID: blockedID, BackgroundBlock: "clientOnly"}
	e.a.setDownloadScope(backend.DownloadScopePatch{ShelfID: &blockedID}, blockedShelf)
	if !errors.Is(st.err, ErrShelfBackgroundBlocked) || conn.getSetScopeCalls() != 0 {
		t.Fatalf("expected ErrShelfBackgroundBlocked with 0 calls, got err=%v calls=%d", st.err, conn.getSetScopeCalls())
	}

	// Reject negative shelf ID locally.
	neg := int64(-1)
	e.a.setDownloadScope(backend.DownloadScopePatch{ShelfID: &neg})
	if !errors.Is(st.err, backend.ErrRejected) || conn.getSetScopeCalls() != 0 {
		t.Fatalf("expected ErrRejected for negative shelf ID")
	}

	// Update default category (0) and non-default category (20).
	e.a.setCategoryDownload(0, backend.InclusionExclude)
	e.waitUntil("default cat saved", func() bool { return st.status == dlPolicyReady })
	if st.scope.DefaultCategory != backend.InclusionExclude {
		t.Fatalf("DefaultCategory = %q; want exclude", st.scope.DefaultCategory)
	}
	e.a.setCategoryDownload(20, backend.InclusionInclude)
	e.waitUntil("cat 20 saved", func() bool { return st.status == dlPolicyReady })
	if st.scope.Categories[20] != backend.InclusionInclude {
		t.Fatalf("Categories[20] = %q; want include", st.scope.Categories[20])
	}
}

func TestDownloadPolicyUnsupported(t *testing.T) {
	t.Run("InterfaceAbsent", func(t *testing.T) {
		e := newPolicyTestEnv(t, unsupportedPolicyConn{})
		e.a.loadDownloadPolicy()
		if e.a.dlPolicy.status != dlPolicyUnsupported {
			t.Fatalf("status = %v; want dlPolicyUnsupported", e.a.dlPolicy.status)
		}
		e.a.setReadAheadCount(3)
		e.newSingleReader(1, []int{10, 11, 12}, 0)
		e.a.scheduleReadAhead()
		if e.a.dlPolicy.readAhead.status != raSuppressed || e.a.dlPolicy.readAhead.reason != "unsupported" {
			t.Fatalf("readAhead = %+v; want suppressed/unsupported", e.a.dlPolicy.readAhead)
		}
	})

	t.Run("ServerReturnsFalse", func(t *testing.T) {
		conn := &fakeDownloadPolicyConn{
			supportedFn: func(context.Context) (bool, error) { return false, nil },
		}
		e := newPolicyTestEnv(t, conn)
		e.a.loadDownloadPolicy()
		e.waitUntil("unsupported", func() bool { return e.a.dlPolicy.status == dlPolicyUnsupported })
		if conn.getScopeCalls() != 0 {
			t.Fatalf("DownloadScope should not be called when unsupported")
		}
	})
}

func TestDownloadPolicyChangeInvalidationAndDeferredReload(t *testing.T) {
	saveStarted := make(chan struct{})
	releaseSave := make(chan struct{})
	var scopeVersion int
	var mu sync.Mutex

	conn := &fakeDownloadPolicyConn{
		scopeFn: func(context.Context) (backend.DownloadScope, error) {
			mu.Lock()
			v := scopeVersion
			mu.Unlock()
			return backend.DownloadScope{ShelfID: int64(v)}, nil
		},
		setScopeFn: func(context.Context, backend.DownloadScopePatch) (backend.DownloadScope, error) {
			close(saveStarted)
			<-releaseSave
			mu.Lock()
			scopeVersion = 2
			mu.Unlock()
			return backend.DownloadScope{ShelfID: 1}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	user0 := 0
	e.a.marks.user = &user0
	e.a.loadDownloadPolicy()
	e.waitUntil("initial load", func() bool { return e.a.dlPolicy.status == dlPolicyReady })

	// Change.Settings triggers reload via applyChanges.
	mu.Lock()
	scopeVersion = 1
	mu.Unlock()
	e.a.changes.Change = backend.Change{Settings: true}
	e.a.applyChanges()
	e.waitUntil("reloaded after Settings", func() bool { return e.a.dlPolicy.status == dlPolicyReady && e.a.dlPolicy.scope.ShelfID == 1 })

	// Change.Library refreshes active policy.
	callsBefore := conn.getScopeCalls()
	e.a.changes.Change = backend.Change{Library: true}
	e.a.applyChanges()
	e.waitUntil("reloaded after Library", func() bool { return e.a.dlPolicy.status == dlPolicyReady && conn.getScopeCalls() > callsBefore })

	// Change.Settings during save defers reload until save completes.
	fav := true
	e.a.setDownloadScope(backend.DownloadScopePatch{Favorites: &fav})
	<-saveStarted
	e.a.invalidateDownloadPolicy(backend.Change{Settings: true})
	if !e.a.dlPolicy.reloadAgain {
		t.Fatal("expected reloadAgain=true while saving")
	}
	close(releaseSave)
	e.waitUntil("deferred reload finished", func() bool {
		return e.a.dlPolicy.status == dlPolicyReady && e.a.dlPolicy.scope.ShelfID == 2
	})
}

func TestKeepDownloadsPartialFailureAndQueueRefresh(t *testing.T) {
	wantErr := errors.New("batch 2 failed")
	conn := &fakeDownloadPolicyConn{
		keepFn: func(_ context.Context, chs []int) (int, error) {
			return 2, wantErr
		},
	}
	e := newPolicyTestEnv(t, conn)
	// Attach downloads state so queue refresh fires.
	e.a.downloads = &downloads{}

	// Empty input is a no-op.
	e.a.keepDownloads(nil)
	if e.a.dlPolicy.keep.active || e.a.dlPolicy.keep.err != nil {
		t.Fatalf("empty keepDownloads should be a no-op: %+v", e.a.dlPolicy.keep)
	}

	e.a.keepDownloads([]int{1, 2, 3, 4})
	e.waitUntil("keep finished", func() bool { return !e.a.dlPolicy.keep.active })
	k := e.a.dlPolicy.keep
	if k.queued != 2 || !k.partial || !errors.Is(k.err, wantErr) {
		t.Fatalf("keep = %+v; want queued=2 partial=true err=%v", k, wantErr)
	}
	e.waitUntil("downloads queue refreshed", func() bool { return conn.getQueueCalls() > 0 })
}

func TestReadAheadSuppressionGates(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(3)

	// 1. Rewind mode suppresses read-ahead.
	r := e.newSingleReader(1, []int{10, 11, 12, 13}, 0)
	r.rewind = &rewind.Entry{Origin: rewind.Spot{Chapter: 15}}
	e.a.scheduleReadAhead()
	if e.a.dlPolicy.readAhead.status != raSuppressed || e.a.dlPolicy.readAhead.reason != "rewind" {
		t.Fatalf("rewind gate: got %+v", e.a.dlPolicy.readAhead)
	}
	r.rewind = nil

	// 2. Duplicate chapter suppresses read-ahead.
	r.rt = &route{home: &detail{m: r.d.m}, dupes: map[int]bool{10: true}}
	e.a.scheduleReadAhead()
	if e.a.dlPolicy.readAhead.status != raSuppressed || e.a.dlPolicy.readAhead.reason != "duplicate" {
		t.Fatalf("duplicate gate: got %+v", e.a.dlPolicy.readAhead)
	}
	r.rt = nil

	// 3. Completion screen (r.end != nil) suppresses read-ahead.
	r.end = &readerEnd{}
	e.a.scheduleReadAhead()
	if e.a.dlPolicy.readAhead.status != raSuppressed || e.a.dlPolicy.readAhead.reason != "end" {
		t.Fatalf("end gate: got %+v", e.a.dlPolicy.readAhead)
	}
	r.end = nil

	// 4. Offline (a.conn == nil) suppresses read-ahead.
	e.a.conn = nil
	e.a.scheduleReadAhead()
	if e.a.dlPolicy.readAhead.status != raSuppressed || e.a.dlPolicy.readAhead.reason != "offline" {
		t.Fatalf("offline gate: got %+v", e.a.dlPolicy.readAhead)
	}
	e.a.conn = conn

	// 5. Pending multi-source lookup suppresses and sets waitingSources=true;
	// settles cleanly via recheckReadAheadSources.
	r.home = &detail{m: r.d.m, work: &workDetail{loading: true}}
	e.a.scheduleReadAhead()
	ra := &e.a.dlPolicy.readAhead
	if ra.status != raSuppressed || ra.reason != "sources_pending" || !ra.waitingSources {
		t.Fatalf("sourcesPending gate: got %+v", ra)
	}
	// Still pending -> no trigger.
	e.a.recheckReadAheadSources()
	if ra.status != raSuppressed || !ra.waitingSources {
		t.Fatalf("should remain suppressed while still pending")
	}
	// Sources settle -> re-evaluated and scheduled.
	r.home.work.loading = false
	r.home.work.checked = true
	e.a.recheckReadAheadSources()
	if ra.status != raScheduled || ra.waitingSources {
		t.Fatalf("expected scheduled once sources settled, got %+v", ra)
	}

	// 6. Client-side excluded manga suppresses when policy ready & library loaded.
	e.a.dlPolicy.status = dlPolicyReady
	e.a.dlPolicy.scope = backend.DownloadScope{Categories: map[int]backend.Inclusion{9: backend.InclusionExclude}}
	e.a.libraryLoaded = true
	e.a.mangas = []*manga{{id: 1, categories: []int{9}}}
	e.a.scheduleReadAhead()
	if ra.status != raSuppressed || ra.reason != "excluded" {
		t.Fatalf("excluded gate: got %+v", ra)
	}

	if len(conn.getAheadCalls()) != 0 {
		t.Fatalf("expected 0 SetDownloadAhead calls across suppressed gates, got %v", conn.getAheadCalls())
	}
}

func TestReadAheadNoTriggerOnPreloadOrSameChapterSync(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(3)
	r := e.newSingleReader(1, []int{10, 11, 12, 13, 14}, 0)

	// Simulate silent preload appending chapter 11 while staying on chapter 10.
	r.path = append(r.path, step{d: r.d, id: 11})
	r.pages = append(r.pages, page{step: 1, num: 0, total: 2})
	e.a.trackProgress(false)
	if e.a.dlPolicy.readAhead.armed {
		t.Fatal("silent preload / same-chapter trackProgress must not schedule read-ahead")
	}

	// Simulate stripView sync firing repeatedly with same current chapter.
	r.index = 1 // still step 0 (chapter 10)
	e.a.trackProgress(false)
	if e.a.dlPolicy.readAhead.armed {
		t.Fatal("same-chapter strip sync must not schedule read-ahead")
	}

	// Actual chapter entry change to ch 11 triggers read-ahead.
	r.index = 2 // step 1 (chapter 11)
	e.a.trackProgress(false)
	if !e.a.dlPolicy.readAhead.armed || e.a.dlPolicy.readAhead.status != raScheduled {
		t.Fatalf("expected read-ahead scheduled on actual chapter change, got %+v", e.a.dlPolicy.readAhead)
	}
}

func TestReadAheadRapidSkipCoalescesToLatest(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)
	r := e.newSingleReader(1, []int{1, 2, 3, 4, 5, 6}, 0)

	// Rapidly skip ch 1 -> 2 -> 3 -> 4 before timer fires.
	var firstTimer *fakeTimer
	for i := range 4 {
		r.cur = step{d: r.d, id: i + 1}
		e.a.scheduleReadAhead()
		if i == 0 {
			firstTimer = e.timers[0]
		}
	}

	// Even if an old timer callback executes late, its stale seq is ignored.
	firstTimer.fn()
	e.drain()
	if calls := conn.getAheadCalls(); len(calls) != 0 {
		t.Fatalf("stale timer should have been ignored, got calls=%v", calls)
	}

	// Only the latest timer (ch 4) dispatches.
	e.fireLatestTimer()
	e.waitUntil("ch 4 dispatched", func() bool { return len(conn.getAheadCalls()) == 1 })
	calls := conn.getAheadCalls()
	if calls[0].anchor != 4 || !slices.Equal(calls[0].chapters, []int{5, 6}) {
		t.Fatalf("calls[0] = %+v; want anchor=4 chapters=[5 6]", calls[0])
	}
}

func TestReadAheadRechecksInFlightWindowAfterScopeReload(t *testing.T) {
	for _, excluded := range []bool{true, false} {
		release := make(chan struct{})
		conn := &fakeDownloadPolicyConn{}
		e := newPolicyTestEnv(t, conn)
		started := false
		conn.aheadFn = func(ctx context.Context, _ int, chapters []int) (backend.DownloadWindow, error) {
			if len(conn.getAheadCalls()) == 1 {
				e.a.post(func() { started = true })
				select {
				case <-ctx.Done():
					return backend.DownloadWindow{}, ctx.Err()
				case <-release:
				}
				if excluded {
					return backend.DownloadWindow{}, nil
				}
			}
			return backend.DownloadWindow{Chapters: chapters}, nil
		}
		e.a.setReadAheadCount(2)
		e.newSingleReader(1, []int{10, 11, 12}, 0)
		e.a.scheduleReadAhead()
		e.fireLatestTimer()
		e.waitUntil("original window requested", func() bool { return started })
		e.a.invalidateDownloadPolicy(backend.Change{Settings: true})
		e.waitUntil("new scope loaded", func() bool { return e.a.dlPolicy.status == dlPolicyReady })
		close(release)
		e.waitUntil("window settled", func() bool { return e.a.inflight.Load() == 0 })
		want := 1
		if excluded {
			want = 2
		}
		ra := &e.a.dlPolicy.readAhead
		if calls := conn.getAheadCalls(); len(calls) != want || !slices.Equal(ra.lastWindow.Chapters, []int{11, 12}) {
			t.Fatalf("excluded=%v: calls=%v, final window=%+v", excluded, calls, ra.lastWindow)
		}
	}
}

func (f *fakeDownloadPolicyConn) SetDownloading(context.Context, bool) error { return nil }

func TestReadAheadSupersedesOldQueueSnapshot(t *testing.T) {
	for _, command := range []bool{false, true} {
		release := make(chan struct{})
		conn := &fakeDownloadPolicyConn{}
		e := newPolicyTestEnv(t, conn)
		started := false
		conn.downloadQueueF = func(ctx context.Context) (backend.DownloadQueue, error) {
			if conn.getQueueCalls() == 1 {
				e.a.post(func() { started = true })
				select {
				case <-ctx.Done():
					return backend.DownloadQueue{}, ctx.Err()
				case <-release:
					return backend.DownloadQueue{}, nil
				}
			}
			return backend.DownloadQueue{Items: []backend.Download{{Chapter: 11, State: backend.DownloadQueued}}}, nil
		}
		q := &downloads{loaded: true}
		e.a.downloads, e.a.section = q, sectionHome
		if command {
			e.a.runDownload(downloadCommand{kind: downloadStart})
		} else {
			e.a.loadDownloads()
		}
		e.waitUntil("old queue snapshot requested", func() bool { return started })
		e.a.setReadAheadCount(1)
		e.newSingleReader(1, []int{10, 11}, 0)
		e.a.scheduleReadAhead()
		e.fireLatestTimer()
		e.waitUntil("read-ahead queued", func() bool { return e.a.dlPolicy.readAhead.status == raActive })
		close(release)
		e.waitUntil("queue settled", func() bool { return e.a.inflight.Load() == 0 })
		if n := conn.getQueueCalls(); n != 2 || q.byChapter(11) == nil || q.slow {
			t.Fatalf("command=%v: queue calls=%d, slow=%v, items=%+v", command, n, q.slow, q.queue)
		}
	}
}

func TestReadAheadPartialFailureAndQuickenDownloads(t *testing.T) {
	conn := &fakeDownloadPolicyConn{
		aheadFn: func(_ context.Context, _ int, chs []int) (backend.DownloadWindow, error) {
			// Chapter 12 unavailable (0).
			return backend.DownloadWindow{Queued: 2, Chapters: []int{11, 0, 13}}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	e.a.downloads = &downloads{loaded: true, polling: true, slow: true}
	e.a.section = sectionHome
	e.a.setReadAheadCount(3)
	e.newSingleReader(1, []int{10, 11, 12, 13}, 0)

	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("ahead completed", func() bool { return e.a.dlPolicy.readAhead.status == raActive })

	ra := &e.a.dlPolicy.readAhead
	if !slices.Equal(ra.unavailable, []int{12}) || ra.reason != "partial_unavailable" || ra.excluded {
		t.Fatalf("unexpected partial result: %+v", ra)
	}
	e.waitUntil("idle queue refreshed", func() bool { return e.a.inflight.Load() == 0 })
	if n := conn.getQueueCalls(); n != 1 {
		t.Fatalf("queue calls after read-ahead = %d, want 1", n)
	}

	// Server returning empty Chapters for non-empty request marks excluded.
	conn.mu.Lock()
	conn.aheadFn = func(context.Context, int, []int) (backend.DownloadWindow, error) {
		return backend.DownloadWindow{Queued: 0, Chapters: nil}, nil
	}
	conn.mu.Unlock()
	e.a.reader.cur = step{d: e.a.reader.d, id: 11}
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("excluded response", func() bool { return ra.status == raActive && ra.excluded })
	if ra.reason != "excluded" {
		t.Fatalf("reason = %q; want excluded", ra.reason)
	}
}

func TestReadAheadFailureReconnectRetryAndIdempotency(t *testing.T) {
	failOnce := true
	conn := &fakeDownloadPolicyConn{
		aheadFn: func(_ context.Context, anchor int, chs []int) (backend.DownloadWindow, error) {
			if failOnce {
				failOnce = false
				return backend.DownloadWindow{}, errors.New("network down")
			}
			return backend.DownloadWindow{Queued: len(chs), Chapters: slices.Clone(chs)}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)
	e.newSingleReader(1, []int{10, 11, 12, 13}, 0)

	// Initial attempt fails and marks window dirty.
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("ahead failed", func() bool { return e.a.dlPolicy.readAhead.status == raFailed })
	if !e.a.dlPolicy.readAhead.dirty || e.a.dlPolicy.readAhead.err == nil {
		t.Fatalf("expected dirty=true and err!=nil, got %+v", e.a.dlPolicy.readAhead)
	}

	// Reconnect retry succeeds and clears dirty.
	e.a.retryReadAhead()
	e.waitUntil("retry succeeded", func() bool { return e.a.dlPolicy.readAhead.status == raActive })
	if e.a.dlPolicy.readAhead.dirty {
		t.Fatal("dirty should be false after retry succeeded")
	}
	if len(conn.getAheadCalls()) != 2 {
		t.Fatalf("expected 2 ahead calls (1 fail + 1 retry), got %d", len(conn.getAheadCalls()))
	}

	// Subsequent reconnect with !dirty is a no-op (zero redundant calls).
	e.a.retryReadAhead()
	e.drain()
	if len(conn.getAheadCalls()) != 2 {
		t.Fatalf("expected no redundant call on reconnect, got %d", len(conn.getAheadCalls()))
	}

	// Re-opening same chapter produces Unchanged (zero redundant calls).
	e.a.clearReadAhead()
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.drain()
	if len(conn.getAheadCalls()) != 2 {
		t.Fatalf("expected no redundant call on re-opening same chapter, got %d", len(conn.getAheadCalls()))
	}
}

func TestReadAheadSameSourceSwitchIdempotent(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)

	d1 := &detail{m: &manga{id: 1}, chapters: []chapter{{id: 110, name: "第10话"}, {id: 111, name: "第11话"}, {id: 112, name: "第12话"}}}
	d2 := &detail{m: &manga{id: 2}, chapters: []chapter{{id: 210, name: "第10话"}, {id: 211, name: "第11话"}, {id: 212, name: "第12话"}}}
	home := &detail{
		m:        d1.m,
		chapters: d1.chapters,
		work: &workDetail{
			checked: true,
			work:    backend.Work{ID: 1, PrimaryMangaID: 1, MangaIDs: []int{1, 2}},
			others:  map[int]*detail{2: d2},
		},
	}
	home.unify()
	u := home.work.base.unified
	ref1 := workch.Ref{Manga: 1, Chapter: 110}
	rt := &route{home: home, path: workch.Start(u, ref1), dupes: map[int]bool{}}

	r := &reader{
		d:     d1,
		home:  home,
		rt:    rt,
		path:  []step{{d: d1, id: 110}},
		pages: []page{{step: 0, num: 0, total: 1}},
		cur:   step{d: d1, id: 110},
	}
	e.a.reader = r

	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("source 1 window active", func() bool { return e.a.dlPolicy.readAhead.status == raActive })
	if len(conn.getAheadCalls()) != 1 {
		t.Fatalf("expected 1 call, got %d", len(conn.getAheadCalls()))
	}

	// Switch to source 2's same logical chapter 10.
	ref2 := workch.Ref{Manga: 2, Chapter: 210}
	rt.path = workch.Start(u, ref2)
	r.cur = step{d: d2, id: 210}
	r.path = []step{r.cur}
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.drain()
	if len(conn.getAheadCalls()) != 1 {
		t.Fatalf("Same logical chapter switch should not re-queue, got %d calls", len(conn.getAheadCalls()))
	}
}

func TestDownloadPolicyAccountSwitchAndLeaveReaderIsolation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	conn := &fakeDownloadPolicyConn{
		scopeFn: func(context.Context) (backend.DownloadScope, error) {
			close(started)
			<-release
			return backend.DownloadScope{Favorites: true}, nil
		},
		aheadFn: func(context.Context, int, []int) (backend.DownloadWindow, error) {
			return backend.DownloadWindow{Queued: 1, Chapters: []int{11}}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	oldPolicy := e.a.downloadPolicy()
	e.a.setReadAheadCount(2)
	e.newSingleReader(1, []int{10, 11, 12}, 0)

	// Start in-flight scope load and pending read-ahead timer, then resetSession.
	e.a.loadDownloadPolicy()
	<-started
	e.a.scheduleReadAhead()
	ft := e.timers[len(e.timers)-1]

	e.a.resetSession()
	if e.a.dlPolicy != nil {
		t.Fatal("resetSession must clear dlPolicy")
	}
	if !ft.cancelled {
		t.Fatal("resetSession must cancel pending read-ahead timer")
	}
	close(release)
	e.drain()
	if oldPolicy.status == dlPolicyReady {
		t.Fatal("stale session load callback must be discarded after resetSession")
	}
	if len(conn.getAheadCalls()) != 0 {
		t.Fatal("cancelled timer must not call SetDownloadAhead")
	}

	// Test leaveReader clears transient state while preserving active window.
	e.a.setReadAheadCount(1)
	e.newSingleReader(2, []int{10, 11, 12}, 0)
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("active before leave", func() bool { return e.a.dlPolicy.readAhead.hasActive })

	e.a.dlPolicy.readAhead.dirty = true
	e.a.dlPolicy.readAhead.waitingSources = true
	e.a.leaveReader()

	ra := &e.a.dlPolicy.readAhead
	if ra.dirty || ra.waitingSources || ra.armed || ra.status != raIdle {
		t.Fatalf("leaveReader did not clear transient state: %+v", ra)
	}
	if !ra.hasActive {
		t.Fatal("leaveReader should retain confirmed active window within same session")
	}
}

func TestPass2M3LiveChangedRetryAndClearWindowBypass(t *testing.T) {
	failClear := true
	conn := &fakeDownloadPolicyConn{
		aheadFn: func(_ context.Context, anchor int, chs []int) (backend.DownloadWindow, error) {
			if len(chs) == 0 && failClear {
				failClear = false
				return backend.DownloadWindow{}, errors.New("offline")
			}
			return backend.DownloadWindow{Queued: len(chs), Chapters: slices.Clone(chs)}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)
	r := e.newSingleReader(1, []int{10, 11, 12, 13}, 0)

	// Activate window [11, 12].
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("active window", func() bool { return e.a.dlPolicy.readAhead.hasActive })

	// Enter rewind mode, then disable read-ahead: must bypass rewind gate and send clear (0, nil).
	r.rewind = &rewind.Entry{Origin: rewind.Spot{Chapter: 15}}
	e.a.setReadAheadCount(0)
	e.waitUntil("failed clear", func() bool { return e.a.dlPolicy.readAhead.status == raFailed })

	ra := &e.a.dlPolicy.readAhead
	if !ra.dirty {
		t.Fatal("failed clear must mark dirty=true")
	}
	calls := conn.getAheadCalls()
	if len(calls) != 2 || calls[1].anchor != 0 || len(calls[1].chapters) != 0 {
		t.Fatalf("expected clear call (0, nil) bypassing rewind gate, got %+v", calls)
	}

	// leaveReader must NOT wipe dirty when count == 0 and clear failed.
	e.a.leaveReader()
	if !ra.dirty {
		t.Fatal("leaveReader must preserve dirty=true for failed clear-window request")
	}

	// liveChanged(true) triggers retryReadAhead() and clears the window.
	e.a.liveChanged(true)
	e.waitUntil("clear retried on reconnect", func() bool { return !ra.dirty && len(ra.active.Chapters) == 0 })
	if len(conn.getAheadCalls()) != 3 {
		t.Fatalf("expected 3 ahead calls, got %d", len(conn.getAheadCalls()))
	}

	// Another liveChanged(true) with !dirty sends no redundant calls.
	e.a.liveChanged(true)
	e.drain()
	if len(conn.getAheadCalls()) != 3 {
		t.Fatalf("expected no redundant call after clean reconnect, got %d", len(conn.getAheadCalls()))
	}
}

func TestPass2M4NoUnchangedShortCircuitWhenExcludedOrUnavailable(t *testing.T) {
	mode := "excluded"
	var mu sync.Mutex
	conn := &fakeDownloadPolicyConn{
		aheadFn: func(_ context.Context, _ int, chs []int) (backend.DownloadWindow, error) {
			mu.Lock()
			m := mode
			mu.Unlock()
			switch m {
			case "excluded":
				return backend.DownloadWindow{Queued: 0, Chapters: nil}, nil
			case "partial":
				// N6: short response missing trailing element 12.
				return backend.DownloadWindow{Queued: 1, Chapters: []int{11}}, nil
			default:
				return backend.DownloadWindow{Queued: len(chs), Chapters: slices.Clone(chs)}, nil
			}
		},
	}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)
	e.newSingleReader(1, []int{10, 11, 12}, 0)

	// Server excludes title.
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("excluded", func() bool { return e.a.dlPolicy.readAhead.excluded })

	// Same chapter re-scheduled must NOT short-circuit as unchanged.
	mu.Lock()
	mode = "partial"
	mu.Unlock()
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("partial unavailable", func() bool {
		return e.a.dlPolicy.readAhead.status == raActive && !e.a.dlPolicy.readAhead.excluded
	})
	if !slices.Equal(e.a.dlPolicy.readAhead.unavailable, []int{12}) {
		t.Fatalf("N6: expected trailing chapter 12 flagged unavailable, got %v", e.a.dlPolicy.readAhead.unavailable)
	}

	// Re-dispatch after unavailable must NOT short-circuit either.
	mu.Lock()
	mode = "ok"
	mu.Unlock()
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.waitUntil("all available", func() bool {
		return e.a.dlPolicy.readAhead.status == raActive && len(e.a.dlPolicy.readAhead.unavailable) == 0
	})
	if len(conn.getAheadCalls()) != 3 {
		t.Fatalf("expected 3 calls (excluded, partial, ok), got %d", len(conn.getAheadCalls()))
	}
}

func TestPass2M4SettingsChangeReliftsExcludedReadAhead(t *testing.T) {
	conn := &fakeDownloadPolicyConn{
		scopeFn: func(context.Context) (backend.DownloadScope, error) {
			return backend.DownloadScope{DefaultCategory: backend.InclusionUnset, Categories: map[int]backend.Inclusion{}}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)
	e.newSingleReader(1, []int{10, 11, 12}, 0)
	e.a.dlPolicy.readAhead.excluded = true
	e.a.dlPolicy.readAhead.reason = "excluded"

	e.a.invalidateDownloadPolicy(backend.Change{Settings: true})
	e.waitUntil("scope reloaded and readAhead scheduled", func() bool {
		return e.a.dlPolicy.status == dlPolicyReady && e.a.dlPolicy.readAhead.status == raScheduled
	})
}

func TestPass2S8S9S10PolicyErrorsBusyAndKeep(t *testing.T) {
	t.Run("S8_SetCategoryBeforeScopeLoadedReloads", func(t *testing.T) {
		conn := &fakeDownloadPolicyConn{
			scopeFn: func(context.Context) (backend.DownloadScope, error) {
				return backend.DownloadScope{Favorites: true, Categories: map[int]backend.Inclusion{5: backend.InclusionInclude}}, nil
			},
		}
		e := newPolicyTestEnv(t, conn)
		if err := e.a.setCategoryDownload(5, backend.InclusionInclude); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		e.waitUntil("reloaded full scope", func() bool {
			return e.a.dlPolicy.status == dlPolicyReady && e.a.dlPolicy.scopeLoaded && e.a.dlPolicy.scope.Favorites
		})
		if conn.getScopeCalls() != 1 {
			t.Fatalf("expected 1 DownloadScope reload after unloaded category write, got %d", conn.getScopeCalls())
		}
	})

	t.Run("S9_BusyErrorAndErrIncompleteReload", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		conn := &fakeDownloadPolicyConn{
			setScopeFn: func(context.Context, backend.DownloadScopePatch) (backend.DownloadScope, error) {
				close(started)
				<-release
				return backend.DownloadScope{}, backend.ErrIncomplete
			},
		}
		e := newPolicyTestEnv(t, conn)
		fav := true
		if err := e.a.setDownloadScope(backend.DownloadScopePatch{Favorites: &fav}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		<-started
		if err := e.a.setDownloadScope(backend.DownloadScopePatch{Favorites: &fav}); !errors.Is(err, errDownloadPolicyBusy) {
			t.Fatalf("expected errDownloadPolicyBusy, got %v", err)
		}
		if err := e.a.setCategoryDownload(1, backend.InclusionInclude); !errors.Is(err, errDownloadPolicyBusy) {
			t.Fatalf("expected errDownloadPolicyBusy for category write, got %v", err)
		}
		close(release)
		e.waitUntil("reloaded after ErrIncomplete", func() bool {
			return e.a.dlPolicy.status == dlPolicyReady && conn.getScopeCalls() == 1
		})
	})

	t.Run("S10_KeepBusyAndNotSupported", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		conn := &fakeDownloadPolicyConn{
			keepFn: func(context.Context, []int) (int, error) {
				close(started)
				<-release
				return 1, backend.ErrNotSupported
			},
		}
		e := newPolicyTestEnv(t, conn)
		if err := e.a.keepDownloads([]int{1, 2}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		<-started
		if err := e.a.keepDownloads([]int{3}); !errors.Is(err, errDownloadPolicyBusy) {
			t.Fatalf("expected errDownloadPolicyBusy for overlapping keepDownloads, got %v", err)
		}
		close(release)
		e.waitUntil("keep finished", func() bool { return !e.a.dlPolicy.keep.active })
		if e.a.dlPolicy.status != dlPolicyUnsupported || !e.a.dlPolicy.keep.partial || e.a.dlPolicy.keep.queued != 1 {
			t.Fatalf("unexpected state after ErrNotSupported keep: status=%v keep=%+v", e.a.dlPolicy.status, e.a.dlPolicy.keep)
		}
	})
}

func TestPass2S12SourcesUnknownAndMissingChapters(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(3)

	d := &detail{
		m: &manga{id: 1},
		chapters: []chapter{
			{id: 10, name: "10", missing: true},
			{id: 11, name: "11", missing: true},
			{id: 12, name: "12"},
			{id: 13, name: "13"},
		},
	}
	r := &reader{
		d:     d,
		home:  &detail{m: d.m, work: &workDetail{loadErr: errors.New("boom")}},
		path:  []step{{d: d, id: 10}},
		pages: []page{{step: 0, num: 0, total: 1}},
		cur:   step{d: d, id: 10},
	}
	e.a.reader = r

	e.a.scheduleReadAhead()
	if e.a.dlPolicy.readAhead.status != raSuppressed || e.a.dlPolicy.readAhead.reason != "sources_unknown" {
		t.Fatalf("expected suppressed/sources_unknown, got %+v", e.a.dlPolicy.readAhead)
	}

	// Single-source plan filters out missing successor chapter 11 while keeping anchor 10.
	r.home = nil
	plan := e.a.planReadAhead(r, r.cur, 3)
	if !slices.Equal(plan.Window.Chapters, []int{12, 13}) {
		t.Fatalf("expected missing successor 11 filtered out -> [12 13], got %v", plan.Window.Chapters)
	}
}

func TestPass2S13MetaDoesNotReloadAndLibraryOnlyWhenReady(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.downloadPolicy()

	// Bare Meta event must not fire any RPC.
	e.a.invalidateDownloadPolicy(backend.Change{Meta: true})
	e.drain()
	if conn.getScopeCalls() != 0 {
		t.Fatalf("Meta change should not call DownloadScope, got %d", conn.getScopeCalls())
	}

	// Library change while unloaded must not fire RPC (only marks stale).
	e.a.invalidateDownloadPolicy(backend.Change{Library: true})
	e.drain()
	if conn.getScopeCalls() != 0 || !e.a.dlPolicy.stale {
		t.Fatalf("Library change while unloaded should only mark stale: calls=%d stale=%v", conn.getScopeCalls(), e.a.dlPolicy.stale)
	}

	// Library change when ready refreshes scope.
	e.a.dlPolicy.status = dlPolicyReady
	e.a.invalidateDownloadPolicy(backend.Change{Library: true})
	e.waitUntil("reloaded after Library when ready", func() bool { return conn.getScopeCalls() == 1 })
}

// serverWindowConn records the window the server holds after each
// SetDownloadAhead, since the server replaces the whole window per request.
type serverWindowConn struct {
	*fakeDownloadPolicyConn
	mu     sync.Mutex
	window aheadCall
}

func (c *serverWindowConn) held() aheadCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return aheadCall{anchor: c.window.anchor, chapters: slices.Clone(c.window.chapters)}
}

func (c *serverWindowConn) hold(anchor int, chapters []int) {
	c.mu.Lock()
	c.window = aheadCall{anchor: anchor, chapters: slices.Clone(chapters)}
	c.mu.Unlock()
}

// A window requested while an earlier one is still running must not overtake
// it: the server keeps whichever replacement it processes last.
func TestReadAheadSerializesWindowReplacements(t *testing.T) {
	firstStarted := make(chan struct{})
	secondArrived := make(chan struct{})
	releaseFirst := make(chan struct{})
	conn := &serverWindowConn{fakeDownloadPolicyConn: &fakeDownloadPolicyConn{}}
	var calls int
	conn.aheadFn = func(_ context.Context, anchor int, chs []int) (backend.DownloadWindow, error) {
		conn.mu.Lock()
		calls++
		n := calls
		conn.mu.Unlock()
		switch n {
		case 1:
			// Finish after an overlapping second request, if one is sent.
			close(firstStarted)
			select {
			case <-secondArrived:
			case <-releaseFirst:
			}
		case 2:
			conn.hold(anchor, chs)
			close(secondArrived)
			return backend.DownloadWindow{Queued: len(chs), Chapters: slices.Clone(chs)}, nil
		}
		conn.hold(anchor, chs)
		return backend.DownloadWindow{Queued: len(chs), Chapters: slices.Clone(chs)}, nil
	}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)
	r := e.newSingleReader(1, []int{10, 11, 12, 13, 14}, 0)

	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.drain()
	<-firstStarted
	r.cur = step{d: r.d, id: 11}
	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.drain()
	// Give an overlapping request the chance to reach the server first.
	select {
	case <-secondArrived:
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseFirst)

	ra := &e.a.dlPolicy.readAhead
	want := aheadCall{anchor: 11, chapters: []int{12, 13}}
	e.waitUntil("server holds the latest window", func() bool {
		got := conn.held()
		return got.anchor == want.anchor && slices.Equal(got.chapters, want.chapters) && ra.status == raActive
	})
	if ra.active.Anchor != 11 || !slices.Equal(ra.active.Chapters, []int{12, 13}) {
		t.Fatalf("active = %+v; want the server's window %+v", ra.active, want)
	}
	if calls := conn.getAheadCalls(); len(calls) != 2 {
		t.Fatalf("expected 2 ahead calls, got %+v", calls)
	}
}

// Disabling read-ahead while its first window is still being sent clears what
// that request installs, although no window had been confirmed yet.
func TestReadAheadDisableClearsUnconfirmedWindow(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	conn := &serverWindowConn{fakeDownloadPolicyConn: &fakeDownloadPolicyConn{}}
	conn.aheadFn = func(_ context.Context, anchor int, chs []int) (backend.DownloadWindow, error) {
		if len(chs) > 0 {
			close(started)
			<-release
		}
		conn.hold(anchor, chs)
		return backend.DownloadWindow{Queued: len(chs), Chapters: slices.Clone(chs)}, nil
	}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)
	e.newSingleReader(1, []int{10, 11, 12, 13}, 0)

	e.a.scheduleReadAhead()
	e.fireLatestTimer()
	e.drain()
	<-started
	e.a.setReadAheadCount(0)
	close(release)

	ra := &e.a.dlPolicy.readAhead
	e.waitUntil("installed window cleared", func() bool {
		return len(conn.getAheadCalls()) == 2 && ra.status == raIdle
	})
	if got := conn.held(); len(got.chapters) != 0 {
		t.Fatalf("server still holds %+v after disabling", got)
	}
	if ra.holdsWindow() || ra.dirty {
		t.Fatalf("read-ahead state after clearing: %+v", ra)
	}
}

// A failed clear is retried on reconnect even while the reader stays in a
// state that suppresses read-ahead.
func TestReadAheadRetriesFailedClearWhileReaderSuppressed(t *testing.T) {
	for _, tc := range []struct {
		name     string
		suppress func(r *reader)
	}{
		{"rewind", func(r *reader) { r.rewind = &rewind.Entry{Origin: rewind.Spot{Chapter: 15}} }},
		{"end", func(r *reader) { r.end = &readerEnd{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failClear := true
			conn := &fakeDownloadPolicyConn{}
			conn.aheadFn = func(_ context.Context, _ int, chs []int) (backend.DownloadWindow, error) {
				conn.mu.Lock()
				fail := len(chs) == 0 && failClear
				if fail {
					failClear = false
				}
				conn.mu.Unlock()
				if fail {
					return backend.DownloadWindow{}, errors.New("offline")
				}
				return backend.DownloadWindow{Queued: len(chs), Chapters: slices.Clone(chs)}, nil
			}
			e := newPolicyTestEnv(t, conn)
			e.a.setReadAheadCount(2)
			r := e.newSingleReader(1, []int{10, 11, 12, 13}, 0)
			e.a.scheduleReadAhead()
			e.fireLatestTimer()
			e.waitUntil("active window", func() bool { return e.a.dlPolicy.readAhead.status == raActive })

			tc.suppress(r)
			e.a.setReadAheadCount(0)
			ra := &e.a.dlPolicy.readAhead
			e.waitUntil("failed clear", func() bool { return ra.status == raFailed && ra.dirty })

			e.a.liveChanged(true)
			e.waitUntil("clear retried on reconnect", func() bool { return len(conn.getAheadCalls()) == 3 && !ra.dirty })
			if calls := conn.getAheadCalls(); calls[2].anchor != 0 || len(calls[2].chapters) != 0 {
				t.Fatalf("retry = %+v; want an empty window", calls[2])
			}
			if ra.holdsWindow() {
				t.Fatalf("window still held after retry: %+v", ra.active)
			}
		})
	}
}

// Another client lifting an exclusion during reading reaches the read-ahead
// gate without waiting for the reader to close.
func TestReadAheadSettingsChangeWhileReading(t *testing.T) {
	orig := changeDelay
	changeDelay = time.Millisecond
	t.Cleanup(func() { changeDelay = orig })

	var mu sync.Mutex
	excluded := true
	conn := &fakeDownloadPolicyConn{
		scopeFn: func(context.Context) (backend.DownloadScope, error) {
			mu.Lock()
			defer mu.Unlock()
			cats := map[int]backend.Inclusion{}
			if excluded {
				cats[9] = backend.InclusionExclude
			}
			return backend.DownloadScope{Categories: cats}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	e.a.libraryLoaded = true
	e.a.mangas = []*manga{{id: 1, categories: []int{9}}}
	e.a.loadDownloadPolicy()
	e.waitUntil("policy ready", func() bool { return e.a.dlPolicy.status == dlPolicyReady })
	e.a.setReadAheadCount(2)
	e.newSingleReader(1, []int{10, 11, 12}, 0)
	e.a.scheduleReadAhead()
	ra := &e.a.dlPolicy.readAhead
	if ra.status != raSuppressed || ra.reason != "excluded" {
		t.Fatalf("excluded gate: got %+v", ra)
	}

	mu.Lock()
	excluded = false
	mu.Unlock()
	loads := conn.getScopeCalls()
	e.a.changed(backend.Change{Settings: true})
	e.waitUntil("scope reloaded and read-ahead scheduled", func() bool {
		return conn.getScopeCalls() > loads && ra.status == raScheduled
	})
	e.fireLatestTimer()
	e.waitUntil("window sent", func() bool { return len(conn.getAheadCalls()) == 1 })

	// Progress echoes while reading do not reload the scope again.
	loads = conn.getScopeCalls()
	e.a.changed(backend.Change{Manga: []int{1}})
	e.waitUntil("change applied", func() bool { return !e.a.changes.armed })
	e.drain()
	if got := conn.getScopeCalls(); got != loads {
		t.Fatalf("scope reloaded %d more times on a progress change", got-loads)
	}
}

// Another client moving the open manga out of an excluded category lifts the
// local exclusion although the library reload waits until the reader closes.
func TestReadAheadLibraryChangeWhileReading(t *testing.T) {
	orig := changeDelay
	changeDelay = time.Millisecond
	t.Cleanup(func() { changeDelay = orig })

	conn := &fakeDownloadPolicyConn{
		scopeFn: func(context.Context) (backend.DownloadScope, error) {
			return backend.DownloadScope{Categories: map[int]backend.Inclusion{9: backend.InclusionExclude}}, nil
		},
	}
	e := newPolicyTestEnv(t, conn)
	e.a.libraryLoaded = true
	e.a.mangas = []*manga{{id: 1, categories: []int{9}}}
	e.a.loadDownloadPolicy()
	e.waitUntil("policy ready", func() bool { return e.a.dlPolicy.status == dlPolicyReady })
	e.a.setReadAheadCount(2)
	e.newSingleReader(1, []int{10, 11, 12}, 0)
	e.a.scheduleReadAhead()
	ra := &e.a.dlPolicy.readAhead
	if ra.status != raSuppressed || ra.reason != "excluded" {
		t.Fatalf("excluded gate: got %+v", ra)
	}

	loads := conn.getScopeCalls()
	e.a.changed(backend.Change{Library: true})
	e.waitUntil("scope reloaded and read-ahead scheduled", func() bool {
		return conn.getScopeCalls() > loads && ra.status == raScheduled
	})
	if got := e.a.mangaByID(1).categories; !slices.Equal(got, []int{9}) {
		t.Fatalf("library reloaded while reading: categories = %v", got)
	}
	e.fireLatestTimer()
	e.waitUntil("window sent", func() bool { return len(conn.getAheadCalls()) == 1 })
	if c := conn.getAheadCalls()[0]; c.anchor != 10 || !slices.Equal(c.chapters, []int{11, 12}) {
		t.Fatalf("call = %+v; want anchor=10 chapters=[11 12]", c)
	}
	e.waitUntil("window active", func() bool { return ra.status == raActive && !ra.excluded })
}

// Returning from a look-back to its original chapter resumes read-ahead there.
func TestReadAheadResumesAfterReturningFromLookBack(t *testing.T) {
	conn := &fakeDownloadPolicyConn{}
	e := newPolicyTestEnv(t, conn)
	e.a.setReadAheadCount(2)
	r := e.newSingleReader(1, []int{10, 11, 12, 13}, 0)
	// Looking back at chapter 10 from chapter 11, on the way back.
	origin := rewind.Spot{Manga: 1, Chapter: 11}
	r.rewind = &rewind.Entry{Origin: origin}
	r.returning = &origin
	r.path = append(r.path, step{d: r.d, id: 11})
	r.pages = append(r.pages, page{step: 1, num: 0, total: 2})
	r.index = 2

	e.a.trackProgress(false)
	if r.rewind != nil {
		t.Fatal("returning to the original chapter should end the look-back")
	}
	ra := &e.a.dlPolicy.readAhead
	if !ra.armed || ra.status != raScheduled {
		t.Fatalf("expected read-ahead scheduled after returning, got %+v", ra)
	}
	e.fireLatestTimer()
	e.waitUntil("window sent", func() bool { return len(conn.getAheadCalls()) == 1 })
	if c := conn.getAheadCalls()[0]; c.anchor != 11 || !slices.Equal(c.chapters, []int{12, 13}) {
		t.Fatalf("call = %+v; want anchor=11 chapters=[12 13]", c)
	}
}
