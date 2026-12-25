package app

import (
	"context"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func sampleHeapAlloc() uint64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

func countInvalidDoors(doors map[string]readerDoor) int {
	invalid := 0
	for _, d := range doors {
		if !d.el.Valid() {
			invalid++
		}
	}
	return invalid
}

func newStandaloneApp(t *testing.T) (*app, func()) {
	t.Helper()
	var mu sync.Mutex
	var queue []func()
	wake := make(chan struct{}, 32)
	a := newApp(&config{}, nil, func(fn func()) {
		mu.Lock()
		queue = append(queue, fn)
		mu.Unlock()
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	drain := func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			for {
				mu.Lock()
				if len(queue) == 0 {
					mu.Unlock()
					break
				}
				batch := queue
				queue = nil
				mu.Unlock()
				for _, fn := range batch {
					fn()
				}
			}
			if a.inflight.Load() == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %d inflight app tasks", a.inflight.Load())
			}
			select {
			case <-wake:
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	t.Cleanup(func() {
		a.resetSession()
		drain()
	})
	return a, drain
}

func TestSessionMapsDoorsCleanupAndRemount(t *testing.T) {
	t.Run("detail_cycles_release_unmounted_doors", func(t *testing.T) {
		h := newHarness(t, "NONE", nil, "")
		h.fake.Chapters = 8
		h.connect()
		h.until("library loaded", func() bool { return h.tt.HasText("虚构作品 1") })

		cycleDetail := func() {
			h.click("虚构作品 1")
			h.until("detail loaded", func() bool { return h.a.detail != nil && !h.a.detail.loading })
			h.settle()
			h.a.closeDetail()
			touch()
			h.until("detail closed", func() bool { return h.a.shownDetail() == nil })
			h.settle()
		}

		// Stage 1: Warmup.
		for range 5 {
			cycleDetail()
		}
		warmDoors := len(h.a.doors)
		warmInvalid := countInvalidDoors(h.a.doors)
		warmHeap := sampleHeapAlloc()

		// Stage 2: Repeated detail open/close cycles.
		const cycles = 30
		for range cycles {
			cycleDetail()
		}

		// Stage 3: Idle settle and GC.
		h.settle()
		afterDoors := len(h.a.doors)
		afterInvalid := countInvalidDoors(h.a.doors)
		afterHeap := sampleHeapAlloc()
		heapDelta := int64(afterHeap) - int64(warmHeap)

		t.Logf("doors probe (cycles=%d): warmup(len=%d invalid=%d heap=%d) -> idle(len=%d invalid=%d heap=%d delta=%+d bytes)",
			cycles, warmDoors, warmInvalid, warmHeap, afterDoors, afterInvalid, afterHeap, heapDelta)

		if afterInvalid != 0 {
			t.Fatalf("a.doors retained %d invalid (unmounted) elements out of %d total after idle settle", afterInvalid, afterDoors)
		}
	})

	t.Run("same_key_remount_does_not_delete_new_element", func(t *testing.T) {
		a, _ := newStandaloneApp(t)
		showA := ui.NewSignal(true)
		showB := ui.NewSignal(false)
		var elA, elB ui.Element

		tt := ui.NewTester(func() {
			ui.Box().Children(func() {
				ui.Show(showA.Get, func() {
					elA = ui.Box().Key("door-a")
					a.entryAt("ch:42", elA, 8)
				})
				ui.Show(showB.Get, func() {
					elB = ui.Box().Key("door-b")
					a.entryAt("ch:42", elB, 12)
				})
			})
		}, 400, 300)
		t.Cleanup(tt.Close)
		tt.Frame()

		if got := a.doors["ch:42"]; got.el != elA || !elA.Valid() {
			t.Fatalf("expected initial door elA to be registered and valid")
		}

		// Mount B under the same key while A is still mounted.
		showB.Set(true)
		tt.Frame()
		if got := a.doors["ch:42"]; got.el != elB || !elB.Valid() {
			t.Fatalf("expected remounted door elB to overwrite ch:42")
		}

		// Unmount A; its stale cleanup must not delete B.
		showA.Set(false)
		tt.Frame()
		if cur, ok := a.doors["ch:42"]; !ok || cur.el != elB {
			t.Fatalf("stale cleanup from unmounted elA deleted or corrupted remounted elB (ok=%v)", ok)
		}

		// Unmount B; now the key must be cleaned up.
		showB.Set(false)
		tt.Frame()
		if _, ok := a.doors["ch:42"]; ok {
			t.Fatalf("expected ch:42 to be deleted from a.doors after elB unmounted")
		}
	})
}

func TestSessionMapsDownloadsOpenPruned(t *testing.T) {
	a, _ := newStandaloneApp(t)
	q := &downloads{}
	a.downloads = q

	initial := backend.DownloadQueue{
		Running: true,
		Items: []backend.Download{
			{Chapter: 101, Manga: 10, Title: "Work A", Name: "Ch 1", State: backend.DownloadDownloading},
			{Chapter: 102, Manga: 11, Title: "Work B", Name: "Ch 1", State: backend.DownloadQueued},
			{Chapter: 103, Manga: 12, Title: "Work C", Name: "Ch 1", State: backend.DownloadFailed},
		},
	}
	a.applyDownloads(q, initial)

	keepKey := dlCell{section: backend.DownloadQueued, manga: 10}
	staleQueued := dlCell{section: backend.DownloadQueued, manga: 11}
	staleFailed := dlCell{section: backend.DownloadFailed, manga: 12, chapter: 103}

	q.openOf(keepKey).Set(true)
	q.openOf(staleQueued).Set(true)
	q.openOf(staleFailed).Set(true)
	beforeLen := len(q.open)

	// Refresh keeping only Work A (queued/downloading).
	a.applyDownloads(q, backend.DownloadQueue{
		Running: true,
		Items: []backend.Download{
			{Chapter: 101, Manga: 10, Title: "Work A", Name: "Ch 1", State: backend.DownloadQueued},
		},
	})
	partialLen := len(q.open)

	// Clear the queue completely.
	a.applyDownloads(q, backend.DownloadQueue{})
	emptyLen := len(q.open)
	t.Logf("downloads.open counts: initial=%d -> partial=%d -> cleared=%d", beforeLen, partialLen, emptyLen)

	// Re-verify partial refresh invariants cleanly.
	a.applyDownloads(q, initial)
	q.openOf(keepKey).Set(true)
	q.openOf(staleQueued).Set(true)
	q.openOf(staleFailed).Set(true)
	a.applyDownloads(q, backend.DownloadQueue{
		Running: true,
		Items: []backend.Download{
			{Chapter: 101, Manga: 10, Title: "Work A", Name: "Ch 1", State: backend.DownloadQueued},
		},
	})
	if len(q.open) != 1 {
		t.Fatalf("downloads.open after partial refresh: got %d keys (before=%d), want 1", len(q.open), beforeLen)
	}
	if !q.openOf(keepKey).Get() {
		t.Fatalf("downloads.open lost expanded state for active cell %+v", keepKey)
	}
	if _, ok := q.open[staleQueued]; ok {
		t.Fatalf("downloads.open retained stale queued cell %+v", staleQueued)
	}
	if _, ok := q.open[staleFailed]; ok {
		t.Fatalf("downloads.open retained stale failed cell %+v", staleFailed)
	}

	a.applyDownloads(q, backend.DownloadQueue{})
	if len(q.open) != 0 {
		t.Fatalf("downloads.open after empty queue refresh: got %d keys, want 0", len(q.open))
	}
}

type stubUpdatesConn struct {
	backend.Conn
	page backend.Page[backend.Update]
}

func (c *stubUpdatesConn) Kind() backend.Kind { return backend.Shiki }

func (c *stubUpdatesConn) Updates(context.Context, backend.UpdatesQuery) (backend.Page[backend.Update], error) {
	return c.page, nil
}

func TestSessionMapsUpdatesOpenPruned(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	fetched := now.Unix()
	dayKey := localDay(time.Unix(fetched, 0).In(now.Location())).Format(time.DateOnly)

	stub := &stubUpdatesConn{}
	a, drain := newStandaloneApp(t)
	a.conn = stub
	a.now = now
	u := &updates{}
	a.updates = u

	// Map member manga 202 to grouped work primary manga 200.
	primary := &manga{
		id:    200,
		title: "Grouped Work",
		work: &shelfWork{
			Work: backend.Work{MangaIDs: []int{200, 202}},
		},
	}
	a.shelfWorks = map[int]*manga{
		200: primary,
		202: primary,
	}

	groupedSlot := "upd" + dayKey + "#" + strconv.Itoa(200)
	singleSlot := "upd" + dayKey + "#" + strconv.Itoa(301)
	staleSlot := "upd2026-06-09#999"

	u.openOf(groupedSlot).Set(true)
	u.openOf(singleSlot).Set(true)
	u.openOf(staleSlot).Set(true)
	beforeLen := len(u.open)

	// Full refresh keeping only member 202 (which maps to grouped primary slot 200).
	stub.page = backend.Page[backend.Update]{
		Items: []backend.Update{
			{
				Chapter: backend.Chapter{ID: 1, Name: "Ch 1", FetchedAt: fetched},
				Manga:   backend.Manga{ID: 202, Title: "Grouped Work Alt", AddedAt: fetched - 100},
			},
		},
		Total: 1,
	}
	a.loadUpdates(u, false, updatesPage)
	drain()
	partialLen := len(u.open)

	// Full refresh with empty items clears u.open.
	stub.page = backend.Page[backend.Update]{}
	a.loadUpdates(u, false, updatesPage)
	drain()
	emptyLen := len(u.open)

	// Snapshot restore also prunes stale keys.
	uSnap := &updates{}
	a.updates = uSnap
	uSnap.openOf(groupedSlot).Set(true)
	uSnap.openOf(staleSlot).Set(true)
	a.snaps = openSnaps(t.TempDir())
	a.account = backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "test"}, 1)
	a.saveSnap(updatesSnapName, feedSnapVersion(a.kind()), updatesSnap{
		Rows: []updateSnap{
			{ID: 1, Manga: 202, Name: "Ch 1", Title: "Grouped Work Alt", Fetched: fetched},
		},
		Raw:   1,
		Total: 1,
	})
	drain()
	a.showUpdatesSnap(uSnap)
	drain()
	snapLen := len(uSnap.open)

	t.Logf("updates.open counts: initial=%d -> partial=%d -> cleared=%d -> afterSnap=%d", beforeLen, partialLen, emptyLen, snapLen)

	if partialLen != 1 {
		t.Fatalf("updates.open after partial full refresh: got %d keys (before=%d), want 1", partialLen, beforeLen)
	}
	if emptyLen != 0 {
		t.Fatalf("updates.open after empty full refresh: got %d keys, want 0", emptyLen)
	}
	if snapLen != 1 {
		t.Fatalf("updates.open after snapshot restore: got %d keys, want 1", snapLen)
	}
	if !uSnap.openOf(groupedSlot).Get() {
		t.Fatalf("updates.open lost active grouped slot %q after snapshot restore", groupedSlot)
	}
	if _, ok := uSnap.open[staleSlot]; ok {
		t.Fatalf("updates.open retained stale slot %q after snapshot restore", staleSlot)
	}
}

func TestSessionMapsTrackingAndBangumiBoundedLRU(t *testing.T) {
	t.Run("tracking_mangas_bounded_lru_and_protection", func(t *testing.T) {
		a, _ := newStandaloneApp(t)
		a.detail = &detail{m: &manga{id: 1}}

		// Seed protected entries: detail (1), loading (2), running (3), queued (4).
		a.mangaTracking(1).loaded = true
		a.mangaTracking(2).loading = true
		a.mangaTracking(3).running = true
		a.mangaTracking(4).queue = []trackCommand{{kind: trackFetch}}
		a.mangaTracking(5).loaded = true
		a.mangaTracking(6).loaded = true

		// Insert 80 total entries; re-touch 5 mid-way so it stays newer than 6.
		for id := 7; id <= 80; id++ {
			if id == 50 {
				_ = a.mangaTracking(5)
			}
			a.mangaTracking(id).loaded = true
		}

		gotLen := len(a.tracking.mangas)
		t.Logf("tracking.mangas count after 80 inserts: %d", gotLen)
		if gotLen > 64 {
			t.Fatalf("tracking.mangas exceeded cap: got %d, want <= 64", gotLen)
		}
		for _, protectedID := range []int{1, 2, 3, 4, 5, 80} {
			if a.tracking.mangas[protectedID] == nil {
				t.Fatalf("tracking.mangas evicted protected or recently used manga %d", protectedID)
			}
		}
		if a.tracking.mangas[6] != nil {
			t.Fatalf("tracking.mangas failed to evict oldest idle manga 6")
		}

		// All-protected edge case must exit safely without infinite loop.
		for _, m := range a.tracking.mangas {
			m.loading = true
		}
		for id := 200; id <= 205; id++ {
			a.mangaTracking(id).loading = true
		}
		if len(a.tracking.mangas) < 64+6 {
			t.Fatalf("all-protected entries were unexpectedly evicted: got %d", len(a.tracking.mangas))
		}

		// Once entries become idle, next access trims back to cap.
		for id, m := range a.tracking.mangas {
			if id > 4 {
				m.loading = false
			}
		}
		_ = a.mangaTracking(206)
		if got := len(a.tracking.mangas); got > 64 {
			t.Fatalf("tracking.mangas did not trim back to cap after entries became idle: got %d", got)
		}
	})

	t.Run("bangumi_mangas_bounded_lru_and_protection", func(t *testing.T) {
		h := trackingHarness(t)
		h.a.cfg.path = ""
		fakePublicBangumi(t, h, nil)
		h.a.detail = &detail{m: &manga{id: 1}}

		// Seed protected entries via public load and direct busy flags.
		h.a.loadBangumi(1, "Work 1", false)
		waitBangumi(h, 1)

		b := h.a.bangumiData()
		b.mangas[2] = &mangaBangumi{trackingLoad: trackingLoad{loading: true}}
		b.mangas[3] = &mangaBangumi{running: true}
		b.mangas[4] = &mangaBangumi{queue: []bangumiRequest{{title: "Queued"}}}

		// Insert > 64 entries through loadBangumi.
		for id := 5; id <= 75; id++ {
			h.a.loadBangumi(id, "Work "+strconv.Itoa(id), false)
			waitBangumi(h, id)
		}

		gotLen := len(h.a.bangumi.mangas)
		t.Logf("bangumi.mangas count after 75 loads: %d", gotLen)
		if gotLen > 64 {
			t.Fatalf("bangumi.mangas exceeded cap: got %d, want <= 64", gotLen)
		}
		for _, protectedID := range []int{1, 2, 3, 4, 75} {
			if h.a.bangumi.mangas[protectedID] == nil {
				t.Fatalf("bangumi.mangas evicted protected or recently used manga %d", protectedID)
			}
		}
		if h.a.bangumi.mangas[5] != nil {
			t.Fatalf("bangumi.mangas failed to evict oldest idle manga 5")
		}

		// All-protected edge case must exit safely without infinite loop.
		for _, m := range h.a.bangumi.mangas {
			m.loading = true
		}
		h.a.loadBangumi(200, "Work 200", false)
		waitBangumi(h, 200)
		if len(h.a.bangumi.mangas) < 65 {
			t.Fatalf("all-protected bangumi entries were unexpectedly evicted: got %d", len(h.a.bangumi.mangas))
		}
	})
}
