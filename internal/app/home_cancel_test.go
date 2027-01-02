package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
)

type homePaginationGate struct {
	blockRecent    bool
	blockUpdates   bool
	blockHistory   bool
	blockSummaries bool

	release chan struct{}

	recentHit    chan struct{}
	updatesHit   chan struct{}
	historyHit   chan struct{}
	summariesHit chan struct{}

	recentOnce    sync.Once
	updatesOnce   sync.Once
	historyOnce   sync.Once
	summariesOnce sync.Once
}

func newHomePaginationGate(blockRecent, blockUpdates, blockHistory, blockSummaries bool) *homePaginationGate {
	return &homePaginationGate{
		blockRecent:    blockRecent,
		blockUpdates:   blockUpdates,
		blockHistory:   blockHistory,
		blockSummaries: blockSummaries,
		release:        make(chan struct{}),
		recentHit:      make(chan struct{}),
		updatesHit:     make(chan struct{}),
		historyHit:     make(chan struct{}),
		summariesHit:   make(chan struct{}),
	}
}

func (g *homePaginationGate) open() {
	select {
	case <-g.release:
	default:
		close(g.release)
	}
}

// homePaginationStub is an in-memory, goroutine-safe backend stub using purely
// fictional data to test multi-page Home cancellation without network access.
type homePaginationStub struct {
	backend.Conn

	now            time.Time
	totalPages     int
	itemsPerPage   int
	recentItems    int
	strayHistoryID int

	mu   sync.Mutex
	gate *homePaginationGate

	recentCalls       atomic.Int64
	recentCanceled    atomic.Int64
	updatesPages      atomic.Int64
	updatesCanceled   atomic.Int64
	historyPages      atomic.Int64
	historyCanceled   atomic.Int64
	summariesCalls    atomic.Int64
	summariesCanceled atomic.Int64

	inFlight     atomic.Int64
	peakInFlight atomic.Int64
}

func newHomePaginationStub(now time.Time) *homePaginationStub {
	return &homePaginationStub{
		now:          now,
		totalPages:   10,
		itemsPerPage: 20,
		recentItems:  20,
	}
}

func (s *homePaginationStub) Kind() backend.Kind { return backend.Suwayomi }

func (s *homePaginationStub) setGate(g *homePaginationGate) {
	s.mu.Lock()
	s.gate = g
	s.mu.Unlock()
}

func (s *homePaginationStub) currentGate() *homePaginationGate {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gate
}

func (s *homePaginationStub) resetCounters() {
	s.recentCalls.Store(0)
	s.recentCanceled.Store(0)
	s.updatesPages.Store(0)
	s.updatesCanceled.Store(0)
	s.historyPages.Store(0)
	s.historyCanceled.Store(0)
	s.summariesCalls.Store(0)
	s.summariesCanceled.Store(0)
	s.peakInFlight.Store(s.inFlight.Load())
}

func (s *homePaginationStub) enterFlight() func() {
	cur := s.inFlight.Add(1)
	for {
		prev := s.peakInFlight.Load()
		if cur <= prev || s.peakInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	return func() {
		s.inFlight.Add(-1)
	}
}

func (s *homePaginationStub) RecentReads(ctx context.Context) ([]backend.Read, error) {
	defer s.enterFlight()()
	s.recentCalls.Add(1)
	if g := s.currentGate(); g != nil && g.blockRecent {
		g.recentOnce.Do(func() { close(g.recentHit) })
		select {
		case <-ctx.Done():
			s.recentCanceled.Add(1)
			return nil, ctx.Err()
		case <-g.release:
		}
	}
	if err := ctx.Err(); err != nil {
		s.recentCanceled.Add(1)
		return nil, err
	}
	out := make([]backend.Read, s.recentItems)
	base := s.now.Add(-2 * time.Hour).Unix()
	for i := range out {
		id := i + 1
		out[i] = backend.Read{
			Manga: backend.Manga{
				ID:         id,
				Title:      "虚构作品 " + strconv.Itoa(id),
				SourceID:   "src-fake",
				SourceName: "虚构书源",
			},
			Chapter: backend.Chapter{
				ID:         id*100 + 1,
				Name:       "第 1 话",
				Number:     1,
				Pages:      20,
				LastPage:   5,
				LastReadAt: base - int64(i)*60,
			},
		}
	}
	return out, nil
}

func (s *homePaginationStub) Updates(ctx context.Context, q backend.UpdatesQuery) (backend.Page[backend.Update], error) {
	defer s.enterFlight()()
	pageIdx := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil {
			return backend.Page[backend.Update]{}, err
		}
		pageIdx = n
	}
	s.updatesPages.Add(1)
	if pageIdx == 1 {
		if g := s.currentGate(); g != nil && g.blockUpdates {
			g.updatesOnce.Do(func() { close(g.updatesHit) })
			select {
			case <-ctx.Done():
				s.updatesCanceled.Add(1)
				return backend.Page[backend.Update]{}, ctx.Err()
			case <-g.release:
			}
		}
	}
	if err := ctx.Err(); err != nil {
		s.updatesCanceled.Add(1)
		return backend.Page[backend.Update]{}, err
	}
	items := make([]backend.Update, s.itemsPerPage)
	base := s.now.Add(-time.Hour).Unix()
	added := s.now.Add(-72 * time.Hour).Unix()
	for i := range items {
		seq := pageIdx*s.itemsPerPage + i + 1
		mangaID := (seq % 20) + 1
		items[i] = backend.Update{
			Manga: backend.Manga{
				ID:      mangaID,
				Title:   "虚构作品 " + strconv.Itoa(mangaID),
				AddedAt: added,
			},
			Chapter: backend.Chapter{
				ID:        10000 + seq,
				Name:      "第 " + strconv.Itoa(seq) + " 话",
				FetchedAt: base - int64(seq)*10,
			},
		}
	}
	next := ""
	if pageIdx+1 < s.totalPages {
		next = strconv.Itoa(pageIdx + 1)
	}
	return backend.Page[backend.Update]{Items: items, Next: next}, nil
}

func (s *homePaginationStub) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	defer s.enterFlight()()
	pageIdx := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil {
			return backend.Page[backend.Read]{}, err
		}
		pageIdx = n
	}
	s.historyPages.Add(1)
	if pageIdx == 1 {
		if g := s.currentGate(); g != nil && g.blockHistory {
			g.historyOnce.Do(func() { close(g.historyHit) })
			select {
			case <-ctx.Done():
				s.historyCanceled.Add(1)
				return backend.Page[backend.Read]{}, ctx.Err()
			case <-g.release:
			}
		}
	}
	if err := ctx.Err(); err != nil {
		s.historyCanceled.Add(1)
		return backend.Page[backend.Read]{}, err
	}
	items := make([]backend.Read, s.itemsPerPage)
	base := s.now.Add(-30 * time.Minute).Unix()
	for i := range items {
		seq := pageIdx*s.itemsPerPage + i + 1
		mangaID := (seq % 20) + 1
		if s.strayHistoryID != 0 && pageIdx == 0 && i == 0 {
			mangaID = s.strayHistoryID
		}
		items[i] = backend.Read{
			Manga: backend.Manga{
				ID:    mangaID,
				Title: "虚构作品 " + strconv.Itoa(mangaID),
			},
			Chapter: backend.Chapter{
				ID:         20000 + seq,
				Name:       "第 " + strconv.Itoa(seq) + " 话",
				Read:       true,
				LastReadAt: base - int64(seq)*30,
			},
		}
	}
	next := ""
	if pageIdx+1 < s.totalPages {
		next = strconv.Itoa(pageIdx + 1)
	}
	return backend.Page[backend.Read]{Items: items, Next: next}, nil
}

func (s *homePaginationStub) MangaSummaries(ctx context.Context, ids []int) ([]backend.Manga, error) {
	defer s.enterFlight()()
	s.summariesCalls.Add(1)
	if g := s.currentGate(); g != nil && g.blockSummaries {
		g.summariesOnce.Do(func() { close(g.summariesHit) })
		select {
		case <-ctx.Done():
			s.summariesCanceled.Add(1)
			return nil, ctx.Err()
		case <-g.release:
		}
	}
	if err := ctx.Err(); err != nil {
		s.summariesCanceled.Add(1)
		return nil, err
	}
	out := make([]backend.Manga, 0, len(ids))
	for _, id := range ids {
		out = append(out, backend.Manga{
			ID:    id,
			Title: "虚构外链作品 " + strconv.Itoa(id),
		})
	}
	return out, nil
}

type homeCancelEnv struct {
	t            *testing.T
	a            *app
	stub         *homePaginationStub
	posts        chan func()
	sentinelPath string
	sentinelHash string
}

func newHomeCancelEnv(t *testing.T) *homeCancelEnv {
	t.Helper()
	now := homeMidweek()
	dir := t.TempDir()
	cfg := loadConfig(dir)
	cfg.OfflineDir = filepath.Join(dir, "offline")
	if err := os.MkdirAll(cfg.OfflineDir, 0o755); err != nil {
		t.Fatalf("mkdir offline dir: %v", err)
	}
	sentinelPath := filepath.Join(cfg.OfflineDir, "sentinel-chapter.cbz")
	sentinelData := []byte("fictional-offline-chapter-sentinel-v1")
	if err := os.WriteFile(sentinelPath, sentinelData, 0o600); err != nil {
		t.Fatalf("write offline sentinel: %v", err)
	}
	sum := sha256.Sum256(sentinelData)
	sentinelHash := hex.EncodeToString(sum[:])

	posts := make(chan func(), 256)
	a := newApp(cfg, nil, func(fn func()) {
		if fn != nil {
			posts <- fn
		}
	})
	a.now = now
	// Keep downloads card hidden so openHome only exercises Home's own fetches.
	a.cfg.Home.Hidden = []string{"downloads"}
	stub := newHomePaginationStub(now)
	a.conn = stub
	// Populate library manga 1..20 so warmup doesn't spawn unrelated MangaSummaries calls unless requested.
	for id := 1; id <= 20; id++ {
		m := &manga{id: id, title: "虚构作品 " + strconv.Itoa(id)}
		a.mangas = append(a.mangas, m)
	}

	env := &homeCancelEnv{
		t:            t,
		a:            a,
		stub:         stub,
		posts:        posts,
		sentinelPath: sentinelPath,
		sentinelHash: sentinelHash,
	}
	t.Cleanup(func() {
		a.stopSession()
		env.drainPosts(200 * time.Millisecond)
		env.assertSentinelIntact()
	})
	return env
}

func (e *homeCancelEnv) drainPosts(idle time.Duration) {
	timer := time.NewTimer(idle)
	defer timer.Stop()
	for {
		select {
		case fn := <-e.posts:
			fn()
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(idle)
		case <-timer.C:
			return
		}
	}
}

func (e *homeCancelEnv) waitUntil(desc string, timeout time.Duration, cond func() bool) {
	e.t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for !cond() {
		select {
		case fn := <-e.posts:
			fn()
		case <-deadline.C:
			e.t.Fatalf("timed out waiting for %s", desc)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func (e *homeCancelEnv) waitHit(desc string, ch <-chan struct{}, timeout time.Duration) {
	e.t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case <-ch:
			return
		case fn := <-e.posts:
			fn()
		case <-deadline.C:
			e.t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func (e *homeCancelEnv) assertSentinelIntact() {
	e.t.Helper()
	raw, err := os.ReadFile(e.sentinelPath)
	if err != nil {
		e.t.Fatalf("offline sentinel missing or unreadable: %v", err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != e.sentinelHash {
		e.t.Fatalf("offline sentinel SHA-256 changed: got %s, want %s", got, e.sentinelHash)
	}
}

func TestHomeStaleCancelsInFlightPagination(t *testing.T) {
	env := newHomeCancelEnv(t)
	a, stub := env.a, env.stub

	// Phase 1: Warmup — single openHome completes 1 RecentReads, 10 Updates pages, 10 History pages.
	p := a.openHome()
	env.waitUntil("warmup home load", 5*time.Second, func() bool {
		return p.loaded && !p.loading && p.week.loaded && !p.week.loading && p.stats.loaded && !p.stats.loading && a.inflight.Load() == 0
	})
	if got := stub.recentCalls.Load(); got != 1 {
		t.Fatalf("warmup RecentReads calls = %d, want 1", got)
	}
	if got := stub.updatesPages.Load(); got != 10 {
		t.Fatalf("warmup Updates pages = %d, want 10", got)
	}
	if got := stub.historyPages.Load(); got != 10 {
		t.Fatalf("warmup History pages = %d, want 10", got)
	}

	runtime.GC()
	warmupG := runtime.NumGoroutine()

	// Phase 2: 6 consecutive rounds of homeStale() + openHome().
	// Rounds 0..4 block at page 2 and are superseded by the next homeStale().
	stub.resetCounters()
	var beforeMem, afterMem runtime.MemStats
	runtime.ReadMemStats(&beforeMem)
	peakG := warmupG
	var gates []*homePaginationGate

	for round := range 5 {
		g := newHomePaginationGate(true, true, true, false)
		gates = append(gates, g)
		stub.setGate(g)

		a.homeStale()
		a.openHome()

		env.waitHit("round "+strconv.Itoa(round)+" RecentReads barrier", g.recentHit, 3*time.Second)
		env.waitHit("round "+strconv.Itoa(round)+" Updates page 2 barrier", g.updatesHit, 3*time.Second)
		env.waitHit("round "+strconv.Itoa(round)+" History page 2 barrier", g.historyHit, 3*time.Second)
		if curG := runtime.NumGoroutine(); curG > peakG {
			peakG = curG
		}
	}

	// Round 5 (final round): unblocked gate so the latest round runs to completion.
	stub.setGate(nil)
	a.homeStale()
	a.openHome()

	// Give canceled rounds a brief window to exit via ctx.Done(); on unfixed code
	// release their gates so the test finishes deterministically and reports baseline waste.
	cancelDeadline := time.NewTimer(60 * time.Millisecond)
	for stub.recentCanceled.Load() < 5 || stub.updatesCanceled.Load() < 5 || stub.historyCanceled.Load() < 5 {
		select {
		case fn := <-env.posts:
			fn()
		case <-cancelDeadline.C:
			goto releaseOld
		case <-time.After(2 * time.Millisecond):
		}
	}
releaseOld:
	cancelDeadline.Stop()
	for _, g := range gates {
		g.open()
	}

	env.waitUntil("final round and all inflight tasks settle", 5*time.Second, func() bool {
		if curG := runtime.NumGoroutine(); curG > peakG {
			peakG = curG
		}
		return !p.loading && !p.week.loading && !p.stats.loading && a.inflight.Load() == 0 && stub.inFlight.Load() == 0
	})
	runtime.ReadMemStats(&afterMem)

	// Phase 3: Idle settle.
	runtime.GC()
	idleG := runtime.NumGoroutine()
	allocDelta := afterMem.TotalAlloc - beforeMem.TotalAlloc

	t.Logf("metrics: recentCalls=%d recentCanceled=%d updatesPages=%d updatesCanceled=%d historyPages=%d historyCanceled=%d peakInFlight=%d warmupG=%d peakG=%d idleG=%d totalAllocDelta=%dB",
		stub.recentCalls.Load(), stub.recentCanceled.Load(),
		stub.updatesPages.Load(), stub.updatesCanceled.Load(),
		stub.historyPages.Load(), stub.historyCanceled.Load(),
		stub.peakInFlight.Load(), warmupG, peakG, idleG, allocDelta,
	)

	if got := stub.recentCanceled.Load(); got < 5 {
		t.Errorf("RecentReads canceled = %d, want >= 5", got)
	}
	if got := stub.updatesCanceled.Load(); got < 5 {
		t.Errorf("Updates canceled = %d, want >= 5", got)
	}
	if got := stub.historyCanceled.Load(); got < 5 {
		t.Errorf("History canceled = %d, want >= 5", got)
	}
	// 5 superseded rounds stop at page 2 (5*2 = 10) + 1 final round (10) = 20 pages.
	if got := stub.updatesPages.Load(); got > 20 {
		t.Errorf("Updates pages fetched = %d, want <= 20 (60 means superseded loops ran to completion)", got)
	}
	if got := stub.historyPages.Load(); got > 20 {
		t.Errorf("History pages fetched = %d, want <= 20 (60 means superseded loops ran to completion)", got)
	}
	if got := a.inflight.Load(); got != 0 {
		t.Errorf("inflight after idle = %d, want 0", got)
	}
	if got := stub.inFlight.Load(); got != 0 {
		t.Errorf("stub inFlight after idle = %d, want 0", got)
	}
	env.assertSentinelIntact()
}

func TestHomeStaleCancelsStatsOnlyInFlight(t *testing.T) {
	env := newHomeCancelEnv(t)
	a, stub := env.a, env.stub

	// Block only History at page 2 while RecentReads and Updates complete normally.
	g := newHomePaginationGate(false, false, true, false)
	stub.setGate(g)

	p := a.openHome()
	env.waitUntil("recent and week finished while stats is still in flight", 3*time.Second, func() bool {
		return !p.loading && !p.week.loading && p.stats.loading
	})
	env.waitHit("History page 2 barrier", g.historyHit, 3*time.Second)

	genBefore, seqBefore := p.gen, p.stats.seq
	a.homeStale()

	if p.stats.loading {
		t.Errorf("p.stats.loading remained true after homeStale()")
	}
	if p.gen <= genBefore {
		t.Errorf("p.gen did not advance when only stats.loading was true: before=%d after=%d", genBefore, p.gen)
	}
	if p.stats.seq <= seqBefore {
		t.Errorf("p.stats.seq did not advance when only stats.loading was true: before=%d after=%d", seqBefore, p.stats.seq)
	}

	// Wait briefly for ctx.Done(); release gate on unfixed code so test doesn't hang.
	waitDone := time.NewTimer(60 * time.Millisecond)
	for stub.historyCanceled.Load() == 0 {
		select {
		case fn := <-env.posts:
			fn()
		case <-waitDone.C:
			g.open()
			goto settleStats
		case <-time.After(2 * time.Millisecond):
		}
	}
settleStats:
	waitDone.Stop()
	env.waitUntil("stats-only inflight settled", 3*time.Second, func() bool {
		return a.inflight.Load() == 0 && stub.inFlight.Load() == 0
	})

	if got := stub.historyCanceled.Load(); got != 1 {
		t.Errorf("History canceled = %d, want 1", got)
	}
	if got := stub.historyPages.Load(); got > 2 {
		t.Errorf("History pages = %d, want <= 2", got)
	}

	// Also verify MangaSummaries (loadStatWorks) is canceled by homeStale().
	stub.resetCounters()
	stub.strayHistoryID = 999
	gSum := newHomePaginationGate(false, false, false, true)
	stub.setGate(gSum)
	a.openHome()
	env.waitHit("MangaSummaries barrier", gSum.summariesHit, 3*time.Second)

	a.homeStale()
	waitSum := time.NewTimer(60 * time.Millisecond)
	for stub.summariesCanceled.Load() == 0 {
		select {
		case fn := <-env.posts:
			fn()
		case <-waitSum.C:
			gSum.open()
			goto settleSum
		case <-time.After(2 * time.Millisecond):
		}
	}
settleSum:
	waitSum.Stop()
	env.waitUntil("MangaSummaries settled", 3*time.Second, func() bool {
		return a.inflight.Load() == 0 && stub.inFlight.Load() == 0
	})
	if got := stub.summariesCanceled.Load(); got != 1 {
		t.Errorf("MangaSummaries canceled = %d, want 1", got)
	}
	env.assertSentinelIntact()
}

func TestHomeResetSessionAndQuitSettleOnCancel(t *testing.T) {
	t.Run("resetSession cancels in-flight pagination", func(t *testing.T) {
		env := newHomeCancelEnv(t)
		a, stub := env.a, env.stub
		// Use an independent non-sessionCtx-canceled check: even if stopSession cancels sessionCtx,
		// homePage.cancelInFlight() must also cancel home's own derived handles directly before nil-ing.
		g := newHomePaginationGate(true, true, true, false)
		stub.setGate(g)

		a.openHome()
		env.waitHit("RecentReads barrier", g.recentHit, 3*time.Second)
		env.waitHit("Updates barrier", g.updatesHit, 3*time.Second)
		env.waitHit("History barrier", g.historyHit, 3*time.Second)

		// Verify homePage itself cancels its in-flight requests on resetSession.
		a.resetSession()
		if a.homePage != nil {
			t.Fatalf("a.homePage was not cleared by resetSession()")
		}
		waitDone := time.NewTimer(200 * time.Millisecond)
		for stub.recentCanceled.Load() == 0 || stub.updatesCanceled.Load() == 0 || stub.historyCanceled.Load() == 0 {
			select {
			case fn := <-env.posts:
				fn()
			case <-waitDone.C:
				g.open()
				goto settleReset
			case <-time.After(2 * time.Millisecond):
			}
		}
	settleReset:
		waitDone.Stop()
		env.waitUntil("resetSession inflight settled", 3*time.Second, func() bool {
			return a.inflight.Load() == 0 && stub.inFlight.Load() == 0
		})
		if stub.recentCanceled.Load() != 1 || stub.updatesCanceled.Load() != 1 || stub.historyCanceled.Load() != 1 {
			t.Errorf("resetSession cancellations: recent=%d updates=%d history=%d, want 1/1/1",
				stub.recentCanceled.Load(), stub.updatesCanceled.Load(), stub.historyCanceled.Load())
		}
		if stub.updatesPages.Load() > 2 || stub.historyPages.Load() > 2 {
			t.Errorf("resetSession did not stop pagination: updatesPages=%d historyPages=%d",
				stub.updatesPages.Load(), stub.historyPages.Load())
		}
		env.assertSentinelIntact()
	})

	t.Run("settleQuit completes when stale loadHome callback returns early", func(t *testing.T) {
		savedWait := quitWait
		quitWait = time.Hour
		t.Cleanup(func() { quitWait = savedWait })

		env := newHomeCancelEnv(t)
		a, stub := env.a, env.stub
		a.widgets = widgetsnap.Open(t.TempDir())
		quits := 0
		a.shell.quit = func() { quits++ }
		a.shell.hide = func() {}
		a.shell.hideMenuBar = func() {}

		// Hold only RecentReads so p.loading is the sole work keeping quitPending() true.
		g := newHomePaginationGate(true, false, false, false)
		stub.setGate(g)

		p := a.openHome()
		env.waitUntil("week and stats done while RecentReads held", 3*time.Second, func() bool {
			return p.loading && !p.week.loading && !p.stats.loading && a.widgetWrites == 0
		})
		env.waitHit("RecentReads barrier", g.recentHit, 3*time.Second)

		if a.readyToQuit() {
			t.Fatal("readyToQuit returned true while RecentReads widget load was pending")
		}
		// Drain the initial posted settleQuit (which sees quitPending() == true and starts the 1h deadline).
		env.drainPosts(20 * time.Millisecond)
		if a.quitting != quitFlushing || quits != 0 {
			t.Fatalf("expected quitFlushing with 0 quits, got state=%v quits=%d", a.quitting, quits)
		}

		// Invalidate Home: bumps p.gen and clears p.loading. The canceled loadHome callback
		// will return early on gen != p.gen and must still invoke settleQuit().
		a.homeStale()
		g.open() // Unblock on unfixed code where homeStale() didn't cancel ctx.

		waitQuit := time.NewTimer(300 * time.Millisecond)
		defer waitQuit.Stop()
		for quits == 0 {
			select {
			case fn := <-env.posts:
				fn()
			case <-waitQuit.C:
				t.Fatalf("quit did not settle after stale loadHome callback returned early (quitting=%v, pending=%v)",
					a.quitting, a.quitPending())
			case <-time.After(2 * time.Millisecond):
			}
		}
		if a.quitting != quitDone {
			t.Errorf("a.quitting = %v, want quitDone", a.quitting)
		}
		if err := a.sessionCtx.Err(); !errors.Is(err, context.Canceled) {
			t.Errorf("sessionCtx not canceled after finishQuit: %v", err)
		}
		env.assertSentinelIntact()
	})
}
