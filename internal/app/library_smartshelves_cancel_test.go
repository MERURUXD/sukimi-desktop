package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
)

type refreshCancelStubConn struct {
	*smartShelfFakeConn
	backend.Works

	mu sync.Mutex

	version   int
	mangas    []backend.Manga
	works     backend.WorkLibrary
	shelfList []backend.SmartShelfResult

	gateLib      chan struct{}
	gateShelf    chan struct{}
	enteredLib   chan struct{}
	enteredShelf chan struct{}

	worksSupportedCalls   atomic.Int64
	libraryWorksCalls     atomic.Int64
	libraryCalls          atomic.Int64
	shelfSupportedCalls   atomic.Int64
	previewSupportedCalls atomic.Int64
	deviceLimitCalls      atomic.Int64
	smartShelvesCalls     atomic.Int64
	deviceShelvesCalls    atomic.Int64

	ctxCanceled   atomic.Int64
	activeRPC     atomic.Int64
	peakActiveRPC atomic.Int64

	worksSupportedFn func(ctx context.Context, call int64) (bool, error)
	chaptersOfFn     func(ctx context.Context, manga []int) ([]backend.ChapterOf, error)
	markChaptersFn   func(ctx context.Context, ids []int, read bool) ([]backend.Unread, error)
}

func newRefreshCancelStubConn() *refreshCancelStubConn {
	const totalManga = 300
	const totalWorks = 100
	mangas := make([]backend.Manga, totalManga)
	for i := range totalManga {
		id := i + 1
		mangas[i] = backend.Manga{
			ID:     id,
			Title:  fmt.Sprintf("虚构作品-%03d", id),
			Unread: id % 7,
		}
	}
	entries := make([]backend.WorkLibraryEntry, 0, totalManga-totalWorks)
	for i := range totalWorks {
		primary := i*2 + 1
		secondary := i*2 + 2
		entries = append(entries, backend.WorkLibraryEntry{
			Work: backend.Work{
				ID:             int64(i + 1),
				Revision:       1,
				PrimaryMangaID: primary,
				MangaIDs:       []int{primary, secondary},
			},
			Manga: mangas[primary-1],
		})
	}
	for i := totalWorks * 2; i < totalManga; i++ {
		entries = append(entries, backend.WorkLibraryEntry{
			Manga: mangas[i],
		})
	}
	shelfList := []backend.SmartShelfResult{
		{
			SmartShelf: backend.SmartShelf{
				ID: 101, Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name: "随身阅读", Match: shelves.MatchAll,
					Rules: []backend.SmartShelfRule{{Field: shelves.FieldDownloaded, Op: shelves.OpGte, Number: 1}},
				},
			},
			Matched: []int{1, 3, 5},
		},
		{
			SmartShelf: backend.SmartShelf{
				ID: 102, Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name: "连载追更", Match: shelves.MatchAll,
					Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
				},
			},
			Matched: []int{1, 3, 5, 7, 9},
		},
		{
			SmartShelf: backend.SmartShelf{
				ID: 103, Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name: "周末补番", Match: shelves.MatchAll,
					Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
				},
			},
			Matched: []int{11, 13, 15},
		},
		{
			SmartShelf: backend.SmartShelf{
				ID: 104, Revision: 1,
				SmartShelfDefinition: backend.SmartShelfDefinition{
					Name: "短篇精选", Match: shelves.MatchAll,
					Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
				},
			},
			Matched: []int{17, 19},
		},
	}
	return &refreshCancelStubConn{
		smartShelfFakeConn: &smartShelfFakeConn{supported: true},
		mangas:             mangas,
		works:              backend.WorkLibrary{Entries: entries},
		shelfList:          shelfList,
		enteredLib:         make(chan struct{}, 128),
		enteredShelf:       make(chan struct{}, 128),
	}
}

func (c *refreshCancelStubConn) resetCounters() {
	c.worksSupportedCalls.Store(0)
	c.libraryWorksCalls.Store(0)
	c.libraryCalls.Store(0)
	c.shelfSupportedCalls.Store(0)
	c.previewSupportedCalls.Store(0)
	c.deviceLimitCalls.Store(0)
	c.smartShelvesCalls.Store(0)
	c.deviceShelvesCalls.Store(0)
	c.ctxCanceled.Store(0)
	c.activeRPC.Store(0)
	c.peakActiveRPC.Store(0)
}

func (c *refreshCancelStubConn) totalRPCs() int64 {
	return c.worksSupportedCalls.Load() +
		c.libraryWorksCalls.Load() +
		c.libraryCalls.Load() +
		c.shelfSupportedCalls.Load() +
		c.previewSupportedCalls.Load() +
		c.deviceLimitCalls.Load() +
		c.smartShelvesCalls.Load() +
		c.deviceShelvesCalls.Load()
}

func (c *refreshCancelStubConn) enterActive() func() {
	cur := c.activeRPC.Add(1)
	for {
		peak := c.peakActiveRPC.Load()
		if cur <= peak || c.peakActiveRPC.CompareAndSwap(peak, cur) {
			break
		}
	}
	return func() { c.activeRPC.Add(-1) }
}

func (c *refreshCancelStubConn) waitGate(ctx context.Context, entered chan struct{}, gate chan struct{}) error {
	if gate == nil {
		return ctx.Err()
	}
	select {
	case entered <- struct{}{}:
	default:
	}
	select {
	case <-gate:
		if err := ctx.Err(); err != nil {
			c.ctxCanceled.Add(1)
			return err
		}
		return nil
	case <-ctx.Done():
		c.ctxCanceled.Add(1)
		return ctx.Err()
	}
}

func (c *refreshCancelStubConn) setVersion(v int) {
	c.mu.Lock()
	c.version = v
	c.mu.Unlock()
}

func (c *refreshCancelStubConn) getGate(lib bool) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if lib {
		return c.gateLib
	}
	return c.gateShelf
}

func (c *refreshCancelStubConn) WorksSupported(ctx context.Context) (bool, error) {
	defer c.enterActive()()
	call := c.worksSupportedCalls.Add(1)
	if c.worksSupportedFn != nil {
		return c.worksSupportedFn(ctx, call)
	}
	if err := c.waitGate(ctx, c.enteredLib, c.getGate(true)); err != nil {
		return false, err
	}
	return true, nil
}

func (c *refreshCancelStubConn) LibraryWorks(ctx context.Context) (backend.WorkLibrary, error) {
	defer c.enterActive()()
	c.libraryWorksCalls.Add(1)
	if err := ctx.Err(); err != nil {
		c.ctxCanceled.Add(1)
		return backend.WorkLibrary{}, err
	}
	c.mu.Lock()
	v := c.version
	entries := make([]backend.WorkLibraryEntry, len(c.works.Entries))
	copy(entries, c.works.Entries)
	c.mu.Unlock()
	for i := range entries {
		entries[i].Manga.Unread = v
	}
	return backend.WorkLibrary{Entries: entries}, nil
}

func (c *refreshCancelStubConn) Library(ctx context.Context) (backend.Library, error) {
	defer c.enterActive()()
	c.libraryCalls.Add(1)
	if err := ctx.Err(); err != nil {
		c.ctxCanceled.Add(1)
		return backend.Library{}, err
	}
	c.mu.Lock()
	v := c.version
	mangas := make([]backend.Manga, len(c.mangas))
	copy(mangas, c.mangas)
	c.mu.Unlock()
	for i := range mangas {
		mangas[i].Unread = v
	}
	return backend.Library{Manga: mangas}, nil
}

func (c *refreshCancelStubConn) SmartShelvesSupported(ctx context.Context) (bool, error) {
	defer c.enterActive()()
	c.shelfSupportedCalls.Add(1)
	if err := c.waitGate(ctx, c.enteredShelf, c.getGate(false)); err != nil {
		return false, err
	}
	return true, nil
}

func (c *refreshCancelStubConn) SmartShelfPreviewSupported(ctx context.Context) (bool, error) {
	defer c.enterActive()()
	c.previewSupportedCalls.Add(1)
	if err := ctx.Err(); err != nil {
		c.ctxCanceled.Add(1)
		return false, err
	}
	return true, nil
}

func (c *refreshCancelStubConn) SmartShelfDeviceLimit(ctx context.Context) (int, error) {
	defer c.enterActive()()
	c.deviceLimitCalls.Add(1)
	if err := ctx.Err(); err != nil {
		c.ctxCanceled.Add(1)
		return 0, err
	}
	return 10000, nil
}

func (c *refreshCancelStubConn) PreviewSmartShelf(context.Context, int64, string, []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
	return backend.SmartShelfPreview{}, backend.ErrNotSupported
}

func (c *refreshCancelStubConn) SmartShelves(ctx context.Context) ([]backend.SmartShelfResult, error) {
	defer c.enterActive()()
	c.smartShelvesCalls.Add(1)
	if err := c.waitGate(ctx, c.enteredShelf, c.getGate(false)); err != nil {
		return nil, err
	}
	c.mu.Lock()
	v := c.version
	out := make([]backend.SmartShelfResult, len(c.shelfList))
	for i, r := range c.shelfList {
		out[i] = shelves.CloneResult(r)
		out[i].Revision = int64(v + 1)
	}
	c.mu.Unlock()
	return out, nil
}

func (c *refreshCancelStubConn) SmartShelvesForDevice(ctx context.Context, _ []int) ([]backend.SmartShelfResult, error) {
	defer c.enterActive()()
	c.deviceShelvesCalls.Add(1)
	if err := ctx.Err(); err != nil {
		c.ctxCanceled.Add(1)
		return nil, err
	}
	c.mu.Lock()
	v := c.version
	out := make([]backend.SmartShelfResult, len(c.shelfList))
	for i, r := range c.shelfList {
		out[i] = shelves.CloneResult(r)
		out[i].Revision = int64(v + 1)
	}
	c.mu.Unlock()
	return out, nil
}

func (c *refreshCancelStubConn) PreviewSmartShelfForDevice(context.Context, int64, string, []backend.SmartShelfRule, []int) (backend.SmartShelfPreview, error) {
	return backend.SmartShelfPreview{}, backend.ErrNotSupported
}

func (c *refreshCancelStubConn) ChaptersOf(ctx context.Context, manga []int) ([]backend.ChapterOf, error) {
	if c.chaptersOfFn != nil {
		return c.chaptersOfFn(ctx, manga)
	}
	out := make([]backend.ChapterOf, 0, len(manga))
	for _, id := range manga {
		out = append(out, backend.ChapterOf{ID: id*100 + 1, Manga: id, Read: false, LastPage: 3})
	}
	return out, nil
}

func (c *refreshCancelStubConn) MarkChapters(ctx context.Context, ids []int, read bool) ([]backend.Unread, error) {
	if c.markChaptersFn != nil {
		return c.markChaptersFn(ctx, ids, read)
	}
	return []backend.Unread{{Manga: 1, Count: 0}}, nil
}

func (c *refreshCancelStubConn) Categories(ctx context.Context) ([]backend.CategoryDetail, error) {
	return nil, ctx.Err()
}

func (c *refreshCancelStubConn) TrackedMangas(context.Context, []int) ([]int, error) {
	return nil, nil
}

func waitEntered(t *testing.T, ch <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-ch:
		return
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s to enter gate", name)
	}
}

func TestLibrarySmartShelvesRefreshCancelsSupersededBurst(t *testing.T) {
	for _, tc := range []struct {
		name    string
		catchUp bool
		gateRPC string
	}{
		{name: "routine", catchUp: false, gateRPC: "SmartShelves"},
		{name: "catchUp", catchUp: true, gateRPC: "SmartShelvesSupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := newRefreshCancelStubConn()
			a, q := newSmartShelfTestApp(t, conn)
			a.offlineRoot, a.cfg.Server = t.TempDir(), "local"
			st := receiptStore(t, a.offlineRoot)
			saveOfflineChapter(t, st, 1, "虚构作品-001", 9021)
			a.account = st.Owner()
			a.setOfflineState(&offlineState{store: st})
			sentinelPath := filepath.Join(a.offlineRoot, "sentinel-9021.txt")
			const sentinelBody = "offline-sentinel-9021"
			if err := os.WriteFile(sentinelPath, []byte(sentinelBody), 0o600); err != nil {
				t.Fatal(err)
			}

			// Stage 1: Warmup.
			a.loadLibrary()
			q.drainAll(t, a)
			warmLibRPCs := conn.worksSupportedCalls.Load() + conn.libraryWorksCalls.Load() + conn.libraryCalls.Load()
			warmShelfRPCs := conn.shelfSupportedCalls.Load() + conn.previewSupportedCalls.Load() +
				conn.deviceLimitCalls.Load() + conn.smartShelvesCalls.Load() + conn.deviceShelvesCalls.Load()
			if warmLibRPCs != 3 || warmShelfRPCs != 5 {
				t.Fatalf("unexpected warmup RPCs: lib=%d shelf=%d (want 3 and 5)", warmLibRPCs, warmShelfRPCs)
			}
			runtime.GC()
			var memWarm runtime.MemStats
			runtime.ReadMemStats(&memWarm)
			warmGoroutines := runtime.NumGoroutine()

			// Stage 2: 6 consecutive in-flight bursts.
			conn.resetCounters()
			gateLib := make(chan struct{})
			gateShelf := make(chan struct{})
			conn.mu.Lock()
			conn.gateLib = gateLib
			conn.gateShelf = gateShelf
			conn.mu.Unlock()

			var memBefore runtime.MemStats
			runtime.ReadMemStats(&memBefore)
			peakGoroutines := runtime.NumGoroutine()

			const bursts = 6
			for i := 1; i <= bursts; i++ {
				conn.setVersion(i)
				if tc.catchUp {
					a.changes.Change = backend.Change{
						AllManga: true, Library: true, Downloads: true,
						Meta: true, Settings: true, Trackers: true, Sources: true,
					}
				} else {
					a.changes.Change = backend.Change{Library: true, Manga: []int{1}}
				}
				a.applyChanges()
				waitEntered(t, conn.enteredLib, "WorksSupported")
				waitEntered(t, conn.enteredShelf, tc.gateRPC)
				if g := runtime.NumGoroutine(); g > peakGoroutines {
					peakGoroutines = g
				}
			}

			close(gateLib)
			close(gateShelf)
			q.drainAll(t, a)

			var memAfter runtime.MemStats
			runtime.ReadMemStats(&memAfter)
			allocDelta := memAfter.TotalAlloc - memBefore.TotalAlloc

			// Stage 3: Idle drain and offline sentinel check.
			runtime.GC()
			var memIdle runtime.MemStats
			runtime.ReadMemStats(&memIdle)
			idleGoroutines := runtime.NumGoroutine()
			gotSentinel, err := os.ReadFile(sentinelPath)
			sentinelIntact := err == nil && string(gotSentinel) == sentinelBody && st.Count() == 1

			t.Logf("[%s] warmup(lib=%d shelf=%d g=%d heap=%dB) burst(totalRPC=%d worksSup=%d libWorks=%d lib=%d shelfSup=%d prevSup=%d devLim=%d shelves=%d devShelves=%d canceled=%d peakActive=%d peakG=%d allocDelta=%.2fMiB) idle(inflight=%d g=%d heap=%dB offlineSentinelIntact=%v)",
				tc.name,
				warmLibRPCs, warmShelfRPCs, warmGoroutines, memWarm.HeapAlloc,
				conn.totalRPCs(),
				conn.worksSupportedCalls.Load(), conn.libraryWorksCalls.Load(), conn.libraryCalls.Load(),
				conn.shelfSupportedCalls.Load(), conn.previewSupportedCalls.Load(), conn.deviceLimitCalls.Load(),
				conn.smartShelvesCalls.Load(), conn.deviceShelvesCalls.Load(),
				conn.ctxCanceled.Load(), conn.peakActiveRPC.Load(), peakGoroutines, float64(allocDelta)/(1024*1024),
				a.inflight.Load(), idleGoroutines, memIdle.HeapAlloc, sentinelIntact,
			)

			if !sentinelIntact {
				t.Fatal("offline sentinel or offline store was modified")
			}
			if a.inflight.Load() != 0 {
				t.Fatalf("inflight = %d, want 0", a.inflight.Load())
			}
			if conn.ctxCanceled.Load() < int64((bursts-1)*2) {
				t.Fatalf("ctxCanceled = %d, want >= %d (5 superseded library + 5 superseded smart shelves)", conn.ctxCanceled.Load(), (bursts-1)*2)
			}
			if conn.libraryWorksCalls.Load() != 1 || conn.libraryCalls.Load() != 1 {
				t.Fatalf("canceled library requests continued downstream: LibraryWorks=%d Library=%d (want 1 each)", conn.libraryWorksCalls.Load(), conn.libraryCalls.Load())
			}
			if conn.deviceShelvesCalls.Load() != 1 {
				t.Fatalf("canceled smart shelves requests continued downstream: SmartShelvesForDevice=%d (want 1)", conn.deviceShelvesCalls.Load())
			}
			if tc.catchUp && (conn.previewSupportedCalls.Load() != 1 || conn.deviceLimitCalls.Load() != 1) {
				t.Fatalf("canceled catchUp smart shelves continued probing: PreviewSupported=%d DeviceLimit=%d (want 1 each)", conn.previewSupportedCalls.Load(), conn.deviceLimitCalls.Load())
			}
			if m := a.mangaByID(1); m == nil || m.unread != bursts {
				t.Fatalf("final library state unread = %v, want %d", m, bursts)
			}
			if a.smartShelves == nil || len(a.smartShelves.raw) != 4 || a.smartShelves.raw[0].Revision != int64(bursts+1) {
				t.Fatalf("final smart shelves state does not reflect burst %d", bursts)
			}
		})
	}
}

func TestLibraryLoadSupersededDoesNotMarkLibraryReadEarly(t *testing.T) {
	for _, tc := range []struct {
		name      string
		secondErr error
	}{
		{name: "winning_success", secondErr: nil},
		{name: "winning_non_cancel_error", secondErr: backend.ErrServerBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := newRefreshCancelStubConn()
			firstEntered := make(chan struct{})
			firstDone := make(chan struct{})
			secondEntered := make(chan struct{})
			releaseSecond := make(chan struct{})

			conn.worksSupportedFn = func(ctx context.Context, call int64) (bool, error) {
				if call == 1 {
					close(firstEntered)
					<-ctx.Done()
					defer close(firstDone)
					return false, ctx.Err()
				}
				close(secondEntered)
				<-releaseSecond
				if tc.secondErr != nil {
					return false, tc.secondErr
				}
				return true, nil
			}
			if tc.secondErr != nil {
				// Also make Library return error when WorksSupported falls back on non-cancel error.
				conn.smartShelfFakeConn.loadFn = nil
			}

			a, q := newSmartShelfTestApp(t, conn)
			a.libraryRead = new(atomic.Bool)

			a.loadLibrary()
			<-firstEntered

			// Supersede request #1 with request #2.
			a.loadLibrary()
			select {
			case <-firstDone:
			case <-time.After(2 * time.Second):
				t.Fatal("first loadLibrary was not canceled when superseded by second loadLibrary")
			}
			<-secondEntered

			// Drain any posted callback from #1 while #2 is still blocked.
			deadline := time.Now().Add(200 * time.Millisecond)
			for a.inflight.Load() > 1 && time.Now().Before(deadline) {
				q.drainOne(t)
			}
			if a.libraryRead.Load() {
				t.Fatal("canceled first loadLibrary prematurely set libraryRead=true")
			}
			if conn.libraryCalls.Load() != 0 {
				t.Fatalf("canceled first loadLibrary fell back to conn.Library: calls=%d", conn.libraryCalls.Load())
			}

			close(releaseSecond)
			q.drainAll(t, a)
			if !a.libraryRead.Load() {
				t.Fatal("winning loadLibrary did not set libraryRead=true")
			}
		})
	}
}

func TestLoadLibraryWithWorksCanceledDoesNotFallbackToLibrary(t *testing.T) {
	conn := newRefreshCancelStubConn()
	ctx, cancel := context.WithCancel(context.Background())
	conn.worksSupportedFn = func(ctx context.Context, _ int64) (bool, error) {
		cancel()
		return false, ctx.Err()
	}
	_, _, err := loadLibraryWithWorks(ctx, conn)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if conn.libraryCalls.Load() != 0 {
		t.Fatalf("conn.Library was called %d times after WorksSupported returned context.Canceled", conn.libraryCalls.Load())
	}
}

func TestSmartShelvesMutateCancelsInFlightLoadAndPreservesCoalescing(t *testing.T) {
	conn := newRefreshCancelStubConn()
	a, q := newSmartShelfTestApp(t, conn)

	// Warmup so supportKnown is true.
	a.loadSmartShelves()
	q.drainAll(t, a)
	conn.resetCounters()

	// Start an in-flight loadSmartShelves gated in SmartShelves.
	gateShelf := make(chan struct{})
	conn.mu.Lock()
	conn.gateShelf = gateShelf
	conn.mu.Unlock()

	a.loadSmartShelves()
	waitEntered(t, conn.enteredShelf, "SmartShelves")

	// Start a mutation while the read is in flight.
	writeEntered := make(chan struct{})
	releaseWrite := make(chan struct{})
	conn.smartShelfFakeConn.createFn = func(ctx context.Context, def backend.SmartShelfDefinition) (backend.SmartShelf, error) {
		close(writeEntered)
		<-releaseWrite
		return backend.SmartShelf{ID: 200, Revision: 1, SmartShelfDefinition: def}, nil
	}

	def := backend.SmartShelfDefinition{
		Name: "新书架", Match: shelves.MatchAll,
		Rules: []backend.SmartShelfRule{{Field: shelves.FieldFavorite, Op: shelves.OpIs}},
	}
	if err := a.createSmartShelf(def, nil); err != nil {
		t.Fatalf("createSmartShelf: %v", err)
	}
	<-writeEntered

	// The superseded read should have been canceled without waiting for gateShelf.
	deadline := time.Now().Add(2 * time.Second)
	for conn.ctxCanceled.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if conn.ctxCanceled.Load() == 0 {
		t.Fatal("mutateSmartShelves did not cancel in-flight loadSmartShelves")
	}

	// While saving is true, loadSmartShelves must coalesce via stale/again and not start another read.
	beforeCalls := conn.smartShelvesCalls.Load()
	a.loadSmartShelves()
	if !a.smartShelves.saving || !a.smartShelves.stale || !a.smartShelves.again {
		t.Fatalf("saving coalescing flags lost: saving=%v stale=%v again=%v", a.smartShelves.saving, a.smartShelves.stale, a.smartShelves.again)
	}
	if conn.smartShelvesCalls.Load() != beforeCalls {
		t.Fatal("loadSmartShelves started a new RPC while saving=true")
	}

	// Release the write and gate, then drain.
	close(gateShelf)
	close(releaseWrite)
	q.drainAll(t, a)
	if a.smartShelves.saving {
		t.Fatal("smartShelves remained saving after drain")
	}
}

func TestResetSessionCancelsInFlightLibraryAndSmartShelves(t *testing.T) {
	conn := newRefreshCancelStubConn()
	a, q := newSmartShelfTestApp(t, conn)
	a.offlineRoot, a.cfg.Server = t.TempDir(), "local"
	st := receiptStore(t, a.offlineRoot)
	saveOfflineChapter(t, st, 1, "虚构作品-001", 9021)
	a.account = st.Owner()
	a.setOfflineState(&offlineState{store: st})

	gateLib := make(chan struct{})
	gateShelf := make(chan struct{})
	conn.mu.Lock()
	conn.gateLib = gateLib
	conn.gateShelf = gateShelf
	conn.mu.Unlock()

	a.loadLibrary()
	a.loadSmartShelves()
	waitEntered(t, conn.enteredLib, "WorksSupported")
	waitEntered(t, conn.enteredShelf, "SmartShelvesSupported")

	a.resetSession()

	// Both in-flight contexts must be canceled without closing the gates.
	deadline := time.Now().Add(2 * time.Second)
	for conn.ctxCanceled.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if conn.ctxCanceled.Load() < 2 {
		t.Fatalf("resetSession canceled %d requests, want 2", conn.ctxCanceled.Load())
	}

	close(gateLib)
	close(gateShelf)
	q.drainAll(t, a)

	if conn.libraryWorksCalls.Load() != 0 || conn.libraryCalls.Load() != 0 {
		t.Fatalf("library continued after resetSession: LibraryWorks=%d Library=%d", conn.libraryWorksCalls.Load(), conn.libraryCalls.Load())
	}
	if conn.previewSupportedCalls.Load() != 0 || conn.deviceLimitCalls.Load() != 0 || conn.smartShelvesCalls.Load() != 0 {
		t.Fatalf("smart shelves continued after resetSession: prev=%d limit=%d shelves=%d",
			conn.previewSupportedCalls.Load(), conn.deviceLimitCalls.Load(), conn.smartShelvesCalls.Load())
	}
	if a.inflight.Load() != 0 {
		t.Fatalf("inflight = %d, want 0", a.inflight.Load())
	}
}

func drainUntil(t *testing.T, q *smartShelfQueue, done <-chan struct{}, label string) {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		q.mu.Lock()
		if len(q.tasks) > 0 {
			batch := append([]func(){}, q.tasks...)
			q.tasks = nil
			q.mu.Unlock()
			for _, fn := range batch {
				fn()
			}
			continue
		}
		q.mu.Unlock()
		select {
		case <-done:
			return
		case <-q.ready:
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", label)
		}
	}
}

func TestInitialLibraryLoadCanceledByWriteReplaysOnceAndPopulatesLibrary(t *testing.T) {
	t.Run("single_write_replays_once_and_subsequent_idle_write_does_not_reload", func(t *testing.T) {
		conn := newRefreshCancelStubConn()
		conn.setVersion(2)

		firstEntered := make(chan struct{})
		firstCanceled := make(chan struct{})
		writeEntered := make(chan struct{})
		releaseWrite := make(chan struct{})
		var releaseOnce sync.Once
		unlockWrite := func() { releaseOnce.Do(func() { close(releaseWrite) }) }
		t.Cleanup(unlockWrite)
		var markCalls atomic.Int64

		conn.worksSupportedFn = func(ctx context.Context, call int64) (bool, error) {
			if call == 1 {
				close(firstEntered)
				<-ctx.Done()
				conn.ctxCanceled.Add(1)
				close(firstCanceled)
				return false, ctx.Err()
			}
			return true, nil
		}
		conn.markChaptersFn = func(ctx context.Context, ids []int, read bool) ([]backend.Unread, error) {
			if markCalls.Add(1) == 1 {
				close(writeEntered)
				<-releaseWrite
			}
			return []backend.Unread{{Manga: 1, Count: 0}}, nil
		}

		a, q := newSmartShelfTestApp(t, conn)
		a.libraryRead = new(atomic.Bool)

		// Initial load enters in-flight state.
		a.loadLibrary()
		<-firstEntered
		if a.libraryLoaded || a.libraryRead.Load() {
			t.Fatalf("initial load should still be in flight: loaded=%v read=%v", a.libraryLoaded, a.libraryRead.Load())
		}

		// Normal library write cancels the in-flight initial load.
		a.markLibrary([]int{1}, true)
		select {
		case <-firstCanceled:
		case <-time.After(2 * time.Second):
			t.Fatal("initial loadLibrary was not canceled by markLibrary")
		}
		<-writeEntered

		// Drain canceled load's callback while write is still in flight.
		deadline := time.Now().Add(200 * time.Millisecond)
		for a.inflight.Load() > 1 && time.Now().Before(deadline) {
			q.drainOne(t)
		}
		if a.libraryRead.Load() {
			t.Fatal("canceled initial load prematurely set libraryRead=true")
		}
		if a.libraryLoaded || len(a.mangas) != 0 {
			t.Fatalf("canceled initial load mutated library state: loaded=%v mangas=%d", a.libraryLoaded, len(a.mangas))
		}
		if !a.libraryWriting || !a.libraryPending {
			t.Fatalf("expected libraryWriting=true and libraryPending=true during write, got writing=%v pending=%v", a.libraryWriting, a.libraryPending)
		}
		if conn.libraryWorksCalls.Load() != 0 || conn.libraryCalls.Load() != 0 {
			t.Fatalf("canceled initial load continued downstream: LibraryWorks=%d Library=%d", conn.libraryWorksCalls.Load(), conn.libraryCalls.Load())
		}

		// Finish the write: endLibraryWrite must replay exactly one effective loadLibrary.
		unlockWrite()
		q.drainAll(t, a)

		if !a.libraryLoaded || !a.libraryRead.Load() {
			t.Fatalf("library stayed unloaded after write replay: loaded=%v read=%v", a.libraryLoaded, a.libraryRead.Load())
		}
		if len(a.mangas) != 300 || a.mangaByID(1) == nil || a.mangaByID(1).unread != 2 {
			t.Fatalf("replayed library did not populate expected entries: count=%d manga1=%v", len(a.mangas), a.mangaByID(1))
		}
		if conn.worksSupportedCalls.Load() != 2 || conn.libraryWorksCalls.Load() != 1 || conn.libraryCalls.Load() != 1 {
			t.Fatalf("unexpected RPC counts after single replay: WorksSupported=%d LibraryWorks=%d Library=%d (want 2, 1, 1)",
				conn.worksSupportedCalls.Load(), conn.libraryWorksCalls.Load(), conn.libraryCalls.Load())
		}
		if a.libraryPending || a.libraryWriting || a.libraryCancel != nil {
			t.Fatalf("unexpected residual state after replay: pending=%v writing=%v cancelNil=%v", a.libraryPending, a.libraryWriting, a.libraryCancel == nil)
		}

		// A subsequent normal write when no load is in flight must not trigger a redundant library reload.
		a.markLibrary([]int{1}, false)
		q.drainAll(t, a)
		if conn.worksSupportedCalls.Load() != 2 || conn.libraryWorksCalls.Load() != 1 || conn.libraryCalls.Load() != 1 {
			t.Fatalf("idle write triggered redundant library reload: WorksSupported=%d LibraryWorks=%d Library=%d (want 2, 1, 1)",
				conn.worksSupportedCalls.Load(), conn.libraryWorksCalls.Load(), conn.libraryCalls.Load())
		}
	})

	t.Run("coalesces_multiple_load_requests_during_write", func(t *testing.T) {
		conn := newRefreshCancelStubConn()
		conn.setVersion(3)

		firstEntered := make(chan struct{})
		writeEntered := make(chan struct{})
		releaseWrite := make(chan struct{})

		conn.worksSupportedFn = func(ctx context.Context, call int64) (bool, error) {
			if call == 1 {
				close(firstEntered)
				<-ctx.Done()
				conn.ctxCanceled.Add(1)
				return false, ctx.Err()
			}
			return true, nil
		}
		conn.markChaptersFn = func(ctx context.Context, ids []int, read bool) ([]backend.Unread, error) {
			close(writeEntered)
			<-releaseWrite
			return []backend.Unread{{Manga: 1, Count: 0}}, nil
		}

		a, q := newSmartShelfTestApp(t, conn)
		a.libraryRead = new(atomic.Bool)

		a.loadLibrary()
		<-firstEntered
		a.markLibrary([]int{1}, true)
		<-writeEntered

		// Multiple loadLibrary calls while writing must coalesce into the single pending replay.
		a.loadLibrary()
		a.loadLibrary()
		a.loadLibrary()
		if conn.worksSupportedCalls.Load() != 1 {
			t.Fatalf("loadLibrary dispatched RPC during write: WorksSupported=%d (want 1)", conn.worksSupportedCalls.Load())
		}

		close(releaseWrite)
		q.drainAll(t, a)

		if !a.libraryLoaded || !a.libraryRead.Load() || len(a.mangas) != 300 {
			t.Fatalf("coalesced replay did not load library: loaded=%v read=%v mangas=%d", a.libraryLoaded, a.libraryRead.Load(), len(a.mangas))
		}
		if conn.worksSupportedCalls.Load() != 2 || conn.libraryWorksCalls.Load() != 1 || conn.libraryCalls.Load() != 1 {
			t.Fatalf("coalescing failed: WorksSupported=%d LibraryWorks=%d Library=%d (want 2, 1, 1)",
				conn.worksSupportedCalls.Load(), conn.libraryWorksCalls.Load(), conn.libraryCalls.Load())
		}
	})

	t.Run("stale_completed_result_before_write_does_not_write_back", func(t *testing.T) {
		conn := newRefreshCancelStubConn()
		conn.setVersion(1)

		writeEntered := make(chan struct{})
		releaseWrite := make(chan struct{})
		conn.markChaptersFn = func(ctx context.Context, ids []int, read bool) ([]backend.Unread, error) {
			close(writeEntered)
			<-releaseWrite
			return []backend.Unread{{Manga: 1, Count: 0}}, nil
		}

		a, q := newSmartShelfTestApp(t, conn)
		a.libraryRead = new(atomic.Bool)

		// Start initial load #1 and wait until its RPC finishes and queues its UI apply callback,
		// WITHOUT running that UI callback yet.
		a.loadLibrary()
		deadline := time.Now().Add(2 * time.Second)
		for conn.libraryCalls.Load() < 1 && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		if conn.libraryCalls.Load() != 1 {
			t.Fatal("initial load #1 did not finish RPC")
		}
		// Wait until load #1 has posted its apply callback to q.
		select {
		case <-q.ready:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for load #1 to post apply callback")
		}

		// Write starts before load #1's UI callback executes, superseding query #1.
		conn.setVersion(5)
		a.markLibrary([]int{1}, true)
		<-writeEntered

		// Run the queued stale apply callback from load #1: it must be ignored.
		q.drainOne(t)
		if a.libraryLoaded || len(a.mangas) != 0 {
			t.Fatalf("stale load #1 wrote back after write superseded it: loaded=%v mangas=%d", a.libraryLoaded, len(a.mangas))
		}

		// Finish write: replay load #2 must populate fresh version 5.
		close(releaseWrite)
		q.drainAll(t, a)
		if !a.libraryLoaded || len(a.mangas) != 300 || a.mangaByID(1).unread != 5 {
			t.Fatalf("expected fresh version 5 after replay, got loaded=%v mangas=%d manga1=%v", a.libraryLoaded, len(a.mangas), a.mangaByID(1))
		}
	})

	t.Run("multiple_writes_interrupting_replay_and_session_switch_do_not_leak_retry", func(t *testing.T) {
		conn := newRefreshCancelStubConn()
		conn.setVersion(4)

		call1Entered := make(chan struct{})
		call2Entered := make(chan struct{})
		call2Canceled := make(chan struct{})
		call4Entered := make(chan struct{})
		write3Entered := make(chan struct{})
		releaseWrite3 := make(chan struct{})
		var markCalls atomic.Int64

		conn.worksSupportedFn = func(ctx context.Context, call int64) (bool, error) {
			switch call {
			case 1:
				close(call1Entered)
				<-ctx.Done()
				conn.ctxCanceled.Add(1)
				return false, ctx.Err()
			case 2:
				close(call2Entered)
				<-ctx.Done()
				conn.ctxCanceled.Add(1)
				close(call2Canceled)
				return false, ctx.Err()
			case 4:
				close(call4Entered)
				<-ctx.Done()
				conn.ctxCanceled.Add(1)
				return false, ctx.Err()
			default:
				return true, nil
			}
		}
		conn.markChaptersFn = func(ctx context.Context, ids []int, read bool) ([]backend.Unread, error) {
			if markCalls.Add(1) == 3 {
				close(write3Entered)
				<-releaseWrite3
			}
			return []backend.Unread{{Manga: 1, Count: 0}}, nil
		}

		a, q := newSmartShelfTestApp(t, conn)
		a.libraryRead = new(atomic.Bool)

		// Write #1 cancels initial load #1; when write #1 finishes, replay #2 starts and blocks.
		a.loadLibrary()
		<-call1Entered
		a.markLibrary([]int{1}, true)
		drainUntil(t, q, call2Entered, "replay #2 to enter WorksSupported")

		// Write #2 interrupts in-flight replay #2; when write #2 finishes, replay #3 completes once.
		a.markLibrary([]int{1}, false)
		select {
		case <-call2Canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("replay #2 was not canceled by write #2")
		}
		q.drainAll(t, a)
		if !a.libraryLoaded || !a.libraryRead.Load() || len(a.mangas) != 300 {
			t.Fatalf("replay #3 did not populate library: loaded=%v read=%v mangas=%d", a.libraryLoaded, a.libraryRead.Load(), len(a.mangas))
		}
		if conn.worksSupportedCalls.Load() != 3 || conn.libraryWorksCalls.Load() != 1 || conn.libraryCalls.Load() != 1 {
			t.Fatalf("unexpected RPC counts after interrupted replay: WorksSupported=%d LibraryWorks=%d Library=%d (want 3, 1, 1)",
				conn.worksSupportedCalls.Load(), conn.libraryWorksCalls.Load(), conn.libraryCalls.Load())
		}

		// Session switch during a write that canceled an in-flight load must NOT trigger a retry in the new session.
		a.loadLibrary() // call 4
		<-call4Entered
		a.markLibrary([]int{1}, true) // write #3: cancels call 4, sets libraryPending=true, blocks on releaseWrite3
		<-write3Entered
		if !a.libraryPending {
			t.Fatal("expected libraryPending=true before session switch")
		}

		a.resetSession()
		if a.libraryPending || a.libraryWriting || a.libraryCancel != nil {
			t.Fatalf("resetSession did not clear library write/pending state: pending=%v writing=%v cancelNil=%v",
				a.libraryPending, a.libraryWriting, a.libraryCancel == nil)
		}

		// Release old session's write #3 and drain: old callback must be dropped by gen check.
		close(releaseWrite3)
		q.drainAll(t, a)
		if conn.worksSupportedCalls.Load() != 4 {
			t.Fatalf("old session write triggered library reload after resetSession: WorksSupported=%d (want 4)", conn.worksSupportedCalls.Load())
		}

		// A fresh write in the new session (with no in-flight load) must not inherit any retry from the old session.
		a.markLibrary([]int{1}, true)
		q.drainAll(t, a)
		if conn.worksSupportedCalls.Load() != 4 {
			t.Fatalf("new session write inherited stale retry: WorksSupported=%d (want 4)", conn.worksSupportedCalls.Load())
		}
	})
}

func TestLoadCategoryManagerCancelsInFlightLibraryLoad(t *testing.T) {
	conn := newRefreshCancelStubConn()
	firstEntered := make(chan struct{})
	firstCanceled := make(chan struct{})
	conn.worksSupportedFn = func(ctx context.Context, call int64) (bool, error) {
		if call == 1 {
			close(firstEntered)
			<-ctx.Done()
			conn.ctxCanceled.Add(1)
			close(firstCanceled)
			return false, ctx.Err()
		}
		return true, nil
	}

	a, q := newSmartShelfTestApp(t, conn)
	a.shelfDefs.loaded = true
	a.libraryLoaded = true
	a.loadLibrary()
	<-firstEntered

	a.loadCategoryManager()
	select {
	case <-firstCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("loadCategoryManager did not cancel in-flight loadLibrary")
	}
	if a.libraryCancel != nil {
		t.Fatal("loadCategoryManager left libraryCancel non-nil")
	}
	q.drainAll(t, a)
	if conn.libraryWorksCalls.Load() != 0 {
		t.Fatalf("canceled loadLibrary continued to LibraryWorks: %d", conn.libraryWorksCalls.Load())
	}
}
