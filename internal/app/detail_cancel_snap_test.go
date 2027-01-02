package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

const offlineSentinelPayload = "SUKIMI-OFFLINE-CHAPTER-SENTINEL-40BYTES!" // 40 bytes

func setupOfflineSentinel(t *testing.T) (string, []byte) {
	t.Helper()
	want := []byte(offlineSentinelPayload)
	if len(want) != 40 {
		t.Fatalf("offline sentinel length = %d, want 40", len(want))
	}
	dir := filepath.Join(t.TempDir(), "offline", "manga-1", "ch-1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir offline sentinel dir: %v", err)
	}
	p := filepath.Join(dir, "0001.bin")
	if err := os.WriteFile(p, want, 0o644); err != nil {
		t.Fatalf("write offline sentinel: %v", err)
	}
	return p, want
}

func assertOfflineSentinelIntact(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read offline sentinel: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("offline sentinel mutated: got %d bytes, want %d bytes", len(got), len(want))
	}
}

func measureRuntime() (goroutines int, heapAllocKB uint64) {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return runtime.NumGoroutine(), ms.HeapAlloc / 1024
}

type detailProbeStats struct {
	total        atomic.Int64
	inFlight     atomic.Int64
	peakInFlight atomic.Int64
	canceled     atomic.Int64
	completed    atomic.Int64
}

func (s *detailProbeStats) enter() {
	s.total.Add(1)
	cur := s.inFlight.Add(1)
	for {
		peak := s.peakInFlight.Load()
		if cur <= peak || s.peakInFlight.CompareAndSwap(peak, cur) {
			break
		}
	}
}

func (s *detailProbeStats) leave(err error) {
	s.inFlight.Add(-1)
	if errors.Is(err, context.Canceled) {
		s.canceled.Add(1)
	} else if err == nil {
		s.completed.Add(1)
	}
}

type detailProbeConn struct {
	backend.Conn
	stats   detailProbeStats
	started chan struct{}

	mu      sync.Mutex
	stepCh  chan struct{}
	release chan struct{}
	closed  bool
}

func newDetailProbeConn(base backend.Conn) *detailProbeConn {
	return &detailProbeConn{
		Conn:    base,
		started: make(chan struct{}, 64),
		stepCh:  make(chan struct{}, 64),
		release: make(chan struct{}),
	}
}

func (p *detailProbeConn) releaseOne() {
	p.stepCh <- struct{}{}
}

func (p *detailProbeConn) releaseAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		close(p.release)
	}
}

func (p *detailProbeConn) MangaDetail(ctx context.Context, id int, fromSource bool) (backend.MangaDetail, error) {
	p.stats.enter()
	select {
	case p.started <- struct{}{}:
	default:
	}

	p.mu.Lock()
	rel := p.release
	p.mu.Unlock()

	select {
	case <-ctx.Done():
		err := ctx.Err()
		p.stats.leave(err)
		return backend.MangaDetail{}, err
	case <-p.stepCh:
	case <-rel:
	}

	if err := ctx.Err(); err != nil {
		p.stats.leave(err)
		return backend.MangaDetail{}, err
	}
	res, err := p.Conn.MangaDetail(ctx, id, fromSource)
	p.stats.leave(err)
	return res, err
}

func TestReaderLeaveCancelsDetachedDetailAndPreservesShown(t *testing.T) {
	sentinelPath, sentinelWant := setupOfflineSentinel(t)
	h, m := detailSnapHarness(t)
	baseConn := h.a.conn
	chID := apitest.ChapterID(1, 2)

	// Warmup baseline: 1 open-from-snapshot + leave + settle + GC.
	done := false
	act(func() { h.a.readChapterByID(m, chID, entryKey(entryUpdate, chID), func() { done = true }) })()
	h.until("warmup reader open", func() bool { return done && h.a.reader != nil })
	act(h.a.leaveReader)()
	h.until("warmup idle", func() bool { return h.a.inflight.Load() == 0 })
	baseG, baseHeapKB := measureRuntime()

	// Scenario A1: 6 rounds of direct snapshot reader open + fast leaveReader while MangaDetail is blocked.
	probe := newDetailProbeConn(baseConn)
	h.a.conn = probe
	defer probe.releaseAll()

	const rounds = 6
	var detachedDetails []*detail
	for i := range rounds {
		opened := false
		act(func() { h.a.readChapterByID(m, chID, entryKey(entryUpdate, chID), func() { opened = true }) })()
		h.until("round reader opened from snapshot", func() bool { return opened && h.a.reader != nil })
		// Wait for the detached loadDetail request to hit MangaDetail.
		waitChan(t, probe.started, "detached loadDetail start")

		d := h.a.readerDetail()
		if d == nil {
			t.Fatalf("round %d: readerDetail is nil", i+1)
		}
		detachedDetails = append(detachedDetails, d)

		act(h.a.leaveReader)()
		// Wait for the background refreshDetailSnap request to hit MangaDetail (on round 0 or after prior was canceled on reopen).
		waitChan(t, probe.started, "refreshDetailSnap start")
	}

	// Wait briefly for cancellations to settle while gate is still held.
	_ = h.drainWithin("detached loads canceled", func() bool {
		return probe.stats.canceled.Load() >= rounds+(rounds-1) && probe.stats.inFlight.Load() == 1
	}, 2*time.Second)

	peakInFlight := probe.stats.peakInFlight.Load()
	inFlightBeforeRelease := probe.stats.inFlight.Load()
	canceledBeforeRelease := probe.stats.canceled.Load()
	totalBeforeRelease := probe.stats.total.Load()
	midG, midHeapKB := measureRuntime()

	t.Logf("PERF_A1 rounds=%d total=%d inFlight=%d peakInFlight=%d canceled=%d g=%d(base=%d,delta=%+d) heapKB=%d(base=%d,delta=%+d)",
		rounds, totalBeforeRelease, inFlightBeforeRelease, peakInFlight, canceledBeforeRelease,
		midG, baseG, midG-baseG, midHeapKB, baseHeapKB, int64(midHeapKB)-int64(baseHeapKB))

	for i, d := range detachedDetails {
		if d.loadCancel != nil {
			t.Errorf("round %d: detached detail loadCancel not cleared after leaveReader", i+1)
		}
	}
	// Expect 6 detached loadDetail canceled + 5 prior refreshDetailSnap canceled on reopen = 11 canceled, 1 in-flight (last refreshDetailSnap).
	if inFlightBeforeRelease != 1 {
		t.Errorf("inFlight before release = %d, want 1 (only final refreshDetailSnap)", inFlightBeforeRelease)
	}
	if canceledBeforeRelease != rounds+(rounds-1) {
		t.Errorf("canceled before release = %d, want %d (6 detached loadDetail + 5 superseded refreshDetailSnap)", canceledBeforeRelease, rounds+(rounds-1))
	}

	// Reopening the same manga's detail page must cancel the remaining in-flight refreshDetailSnap immediately.
	act(func() { h.a.showDetail(m) })()
	h.until("reopening detail canceled refreshDetailSnap", func() bool {
		return probe.stats.canceled.Load() == 2*rounds && probe.stats.inFlight.Load() == 0
	})
	act(h.a.closeDetail)()

	probe.releaseAll()
	h.until("A1 settled idle", func() bool { return h.a.inflight.Load() == 0 && probe.stats.inFlight.Load() == 0 })
	endG, endHeapKB := measureRuntime()
	t.Logf("PERF_A1_IDLE g=%d(base=%d,delta=%+d) heapKB=%d(base=%d,delta=%+d)",
		endG, baseG, endG-baseG, endHeapKB, baseHeapKB, int64(endHeapKB)-int64(baseHeapKB))
	assertOfflineSentinelIntact(t, sentinelPath, sentinelWant)

	// Part 2: leaveReader must NOT cancel loadDetail when a.shows(d) is true (including a multi-source work member).
	h.a.conn = baseConn
	dHost := h.a.openDetail(m)
	h.until("host detail loaded", func() bool { return !dHost.loading && !dHost.refreshing })

	memberManga := &manga{id: 2, title: "虚构多源成员"}
	memberDetail := &detail{m: memberManga, chapters: append([]chapter(nil), dHost.chapters...)}
	workCtx, workCancel := context.WithCancel(h.a.sessionCtx)
	dHost.work = &workDetail{
		ctx:    workCtx,
		cancel: workCancel,
		work:   backend.Work{ID: 100, MangaIDs: []int{m.id, memberManga.id}},
		others: map[int]*detail{memberManga.id: memberDetail},
	}

	probeShown := newDetailProbeConn(baseConn)
	h.a.conn = probeShown
	defer probeShown.releaseAll()

	act(func() { h.a.openChapter(memberDetail, 0, "") })()
	h.until("member reader opened", func() bool { return h.a.reader != nil && h.a.readerDetail() == memberDetail })

	act(func() { h.a.refreshDetail(memberDetail) })()
	waitChan(t, probeShown.started, "member loadDetail start")

	act(h.a.leaveReader)()
	// Give any unintended cancellation a brief window to fire.
	time.Sleep(30 * time.Millisecond)
	if probeShown.stats.canceled.Load() != 0 || probeShown.stats.inFlight.Load() != 1 {
		t.Fatalf("leaveReader canceled shown multi-source member loadDetail: canceled=%d inFlight=%d, want 0 and 1",
			probeShown.stats.canceled.Load(), probeShown.stats.inFlight.Load())
	}
	if memberDetail.loadCancel == nil {
		t.Fatal("leaveReader cleared loadCancel of shown multi-source member")
	}

	probeShown.releaseAll()
	h.until("member loadDetail completed", func() bool { return !memberDetail.refreshing && probeShown.stats.inFlight.Load() == 0 })
	act(h.a.closeDetail)()
	h.until("part 2 idle", func() bool { return h.a.inflight.Load() == 0 })
	assertOfflineSentinelIntact(t, sentinelPath, sentinelWant)
}

func TestRefreshDetailSnapSingleFlightAndProgressCoalesce(t *testing.T) {
	sentinelPath, sentinelWant := setupOfflineSentinel(t)
	h, m := detailSnapHarness(t)
	probe := newDetailProbeConn(h.a.conn)
	h.a.conn = probe
	defer probe.releaseAll()

	// Start 1st refreshDetailSnap and hold it in flight.
	act(func() { h.a.refreshDetailSnap(m) })()
	waitChan(t, probe.started, "initial refreshDetailSnap start")

	// Re-enter refreshDetailSnap 5 more times and advance progressChanges while blocked.
	for range 5 {
		act(func() { h.a.refreshDetailSnap(m) })()
	}
	chID := apitest.ChapterID(1, 4)
	act(func() { h.a.markChapterIDs([]int{chID}, true, nil) })()
	h.until("progress write completed", func() bool {
		return h.a.progressChanges.mangas[m.id].revision > 0
	})

	// Before release: strictly 1 in-flight request (single-flight).
	if got := probe.stats.inFlight.Load(); got != 1 {
		t.Fatalf("inFlight before release = %d, want 1", got)
	}
	if got := probe.stats.total.Load(); got != 1 {
		t.Fatalf("total calls before release = %d, want 1", got)
	}

	// Release 1st request -> must coalesce into exactly 1 retry.
	probe.releaseOne()
	h.until("coalesced retry start", func() bool {
		return probe.stats.total.Load() == 2 && probe.stats.inFlight.Load() == 1
	})
	if got := probe.stats.peakInFlight.Load(); got != 1 {
		t.Fatalf("peakInFlight = %d, want 1", got)
	}

	// Release 2nd (final) request -> completes and persists latest snapshot.
	probe.releaseOne()
	h.until("refreshDetailSnap coalesced settled", func() bool {
		return probe.stats.inFlight.Load() == 0 && h.a.inflight.Load() == 0
	})

	t.Logf("PERF_A2 total=%d peakInFlight=%d completed=%d canceled=%d",
		probe.stats.total.Load(), probe.stats.peakInFlight.Load(), probe.stats.completed.Load(), probe.stats.canceled.Load())

	if got := probe.stats.total.Load(); got != 2 {
		t.Fatalf("total MangaDetail calls = %d, want 2 (1 initial + 1 coalesced retry)", got)
	}
	if got := probe.stats.peakInFlight.Load(); got != 1 {
		t.Fatalf("peakInFlight = %d, want 1", got)
	}
	if got := len(h.a.detailSnapRefreshes); got != 0 {
		t.Fatalf("detailSnapRefreshes not empty after settle: len=%d", got)
	}
	h.until("snapshot persisted with latest chapters", func() bool {
		s, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, m.id)
		return ok && len(s.Chapters) == 5 && s.Chapters[2].Read && s.Chapters[3].Read
	})
	assertOfflineSentinelIntact(t, sentinelPath, sentinelWant)
}

func TestDropDetailCancelsTrackingQueriesAndPreservesWriteQueue(t *testing.T) {
	sentinelPath, sentinelWant := setupOfflineSentinel(t)
	h := trackingHarness(t)
	baseConn := h.a.conn

	// Warmup baseline.
	act(func() { h.a.showDetail(h.a.mangas[0]) })()
	h.until("warmup detail tracking loaded", func() bool { return !h.a.mangaTracking(1).loading })
	act(h.a.closeDetail)()
	h.until("warmup idle", func() bool { return h.a.inflight.Load() == 0 })
	baseG, baseHeapKB := measureRuntime()

	// Single verification: closeDetail cancels both in-flight Tracks and SearchTracker.
	probe := newTrackingProbeConn(t, baseConn)
	h.a.conn = probe
	h.a.tracking.mangas = map[int]*mangaTracking{}

	act(func() { h.a.showDetail(h.a.mangas[0]) })()
	waitChan(t, probe.loadStarted, "single Tracks start")
	act(func() { h.a.searchTracker(1, 1, "虚构搜索") })()
	waitChan(t, probe.searchStart, "single SearchTracker start")

	act(h.a.closeDetail)()
	_ = h.drainWithin("single closeDetail canceled Tracks and SearchTracker", func() bool {
		return probe.loadStats.inFlight.Load() == 0 && probe.searchStats.inFlight.Load() == 0
	}, 2*time.Second)

	if probe.loadStats.canceled.Load() != 1 || probe.searchStats.canceled.Load() != 1 {
		t.Errorf("closeDetail canceled Tracks=%d SearchTracker=%d, want 1 and 1",
			probe.loadStats.canceled.Load(), probe.searchStats.canceled.Load())
	}
	probe.closeRelease()
	h.until("single probe drained", func() bool { return h.a.inflight.Load() == 0 })

	// 6-round loop: alternate closeDetail() and goTo(sectionLib) while Tracks is blocked.
	probeLoop := newTrackingProbeConn(t, baseConn)
	h.a.conn = probeLoop
	h.a.tracking.mangas = map[int]*mangaTracking{}

	const rounds = 6
	for i := range rounds {
		h.a.tracking.mangas = map[int]*mangaTracking{}
		act(func() { h.a.showDetail(h.a.mangas[0]) })()
		waitChan(t, probeLoop.loadStarted, "loop Tracks start")
		if i%2 == 0 {
			act(h.a.closeDetail)()
		} else {
			act(func() { h.a.goTo(sectionLib) })()
		}
		wantCanceled := int64(i + 1)
		_ = h.drainWithin("round Tracks canceled", func() bool {
			return probeLoop.loadStats.canceled.Load() >= wantCanceled && probeLoop.loadStats.inFlight.Load() == 0
		}, 1*time.Second)
	}

	midG, midHeapKB := measureRuntime()
	t.Logf("PERF_B rounds=%d total=%d inFlight=%d peakInFlight=%d canceled=%d g=%d(base=%d,delta=%+d) heapKB=%d(base=%d,delta=%+d)",
		rounds, probeLoop.loadStats.total.Load(), probeLoop.loadStats.inFlight.Load(), probeLoop.loadStats.peakInFlight.Load(),
		probeLoop.loadStats.canceled.Load(), midG, baseG, midG-baseG, midHeapKB, baseHeapKB, int64(midHeapKB)-int64(baseHeapKB))

	if probeLoop.loadStats.peakInFlight.Load() != 1 {
		t.Errorf("Tracks peakInFlight = %d, want 1", probeLoop.loadStats.peakInFlight.Load())
	}
	if probeLoop.loadStats.canceled.Load() != rounds {
		t.Errorf("Tracks canceled = %d, want %d", probeLoop.loadStats.canceled.Load(), rounds)
	}
	probeLoop.closeRelease()
	h.until("loop probe drained", func() bool { return h.a.inflight.Load() == 0 && probeLoop.loadStats.inFlight.Load() == 0 })

	// Write queue safety: closeDetail must NOT interrupt an in-flight UpdateTrack write.
	h.a.conn = baseConn
	h.a.tracking.mangas = map[int]*mangaTracking{}
	h.fake.SetTracks([]apitest.Track{fakeTrack(11, 1, 1)})
	act(func() { h.a.showDetail(h.a.mangas[0]) })()
	h.until("tracks loaded before write", func() bool { return !h.a.mangaTracking(1).loading })

	ready, release := gateDownloadResponse(t, h, "UpdateTrack")
	act(func() { h.a.updateTrack(1, *h.a.trackView(1).record(1), trackPatch{lastChapterRead: new(9.0)}) })()
	waitGatedResponse(t, ready)

	act(h.a.closeDetail)()
	if !h.a.mangaTracking(1).running {
		t.Fatal("closeDetail interrupted active tracking write queue")
	}
	close(release)
	waitTracking(h)
	if got := readServerTrack(t, h, 1, 11).LastChapterRead; got != 9 {
		t.Fatalf("tracking write did not finish after closeDetail: lastChapterRead=%v, want 9", got)
	}
	assertOfflineSentinelIntact(t, sentinelPath, sentinelWant)
}

func TestResetSessionCancelsInFlightDetailSnapRefresh(t *testing.T) {
	sentinelPath, sentinelWant := setupOfflineSentinel(t)
	h, m := detailSnapHarness(t)
	probe := newDetailProbeConn(h.a.conn)
	h.a.conn = probe
	defer probe.releaseAll()

	act(func() { h.a.refreshDetailSnap(m) })()
	waitChan(t, probe.started, "refreshDetailSnap before resetSession")

	act(h.a.resetSession)()
	_ = h.drainWithin("resetSession canceled refreshDetailSnap", func() bool {
		return probe.stats.inFlight.Load() == 0 && probe.stats.canceled.Load() == 1
	}, 2*time.Second)

	if probe.stats.canceled.Load() != 1 || probe.stats.inFlight.Load() != 0 {
		t.Fatalf("resetSession did not cancel refreshDetailSnap: canceled=%d inFlight=%d, want 1 and 0",
			probe.stats.canceled.Load(), probe.stats.inFlight.Load())
	}
	if got := len(h.a.detailSnapRefreshes); got != 0 {
		t.Fatalf("detailSnapRefreshes not cleared by resetSession: len=%d", got)
	}
	probe.releaseAll()
	h.until("resetSession idle", func() bool { return h.a.inflight.Load() == 0 })

	// Old snapshot must not have been overwritten by the canceled/stale callback (still 3 chapters, not 5).
	s, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, m.id)
	if !ok || len(s.Chapters) != 3 {
		t.Fatalf("stale refreshDetailSnap mutated snapshot after resetSession: ok=%v chapters=%d", ok, len(s.Chapters))
	}
	assertOfflineSentinelIntact(t, sentinelPath, sentinelWant)
}
