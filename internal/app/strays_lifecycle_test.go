package app

import (
	"context"
	"image"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/ui"
)

func syntheticCoverBitmap(w, h int) (*ui.Bitmap, int) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	return ui.NewBitmap(img), 4 * w * h
}

func doubleGC() runtime.MemStats {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms
}

// TestStraysAndCoversPrunedAfterBrowseCycle verifies that switching through many
// sources and closing the browse source view releases temporary strays, cover
// accounting, and decoded bitmap heap memory.
func TestStraysAndCoversPrunedAfterBrowseCycle(t *testing.T) {
	const (
		warmupSources = 10
		cycleSources  = 200
		itemsPerSrc   = 20
		coverW        = 64
		coverH        = 96
	)
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)
	a.now = time.Unix(1_700_000_000, 0)

	seedSource := func(srcIdx, baseID int) {
		src := source{id: "src-" + strconv.Itoa(srcIdx), name: "虚构图源 " + strconv.Itoa(srcIdx)}
		a.openSource(src, backend.Popular)
		p := a.browse.open
		for k := range itemsPerSrc {
			id := baseID + k
			m := a.strayFrom(a.mangaRef(id, "虚构作品 "+strconv.Itoa(id), "/cover/"+strconv.Itoa(id)), src.id)
			bmp, sz := syntheticCoverBitmap(coverW, coverH)
			m.requested = true
			a.replaceCover(m, bmp, sz)
			p.items = append(p.items, m)
		}
	}

	// Warmup: 10 sources x 20 items = 200 items, then leave browse and measure baseline.
	for i := range warmupSources {
		seedSource(i, 10_000+i*itemsPerSrc)
	}
	a.closeSource()
	a.now = a.now.Add(30 * time.Second)
	warmMS := doubleGC()
	warmStrays := len(a.strays)
	warmCovers := len(a.covers)
	warmCoverBytes := a.coverBytes

	// Stress cycle: 200 sources x 20 items = 4,000 items.
	for i := range cycleSources {
		seedSource(warmupSources+i, 20_000+i*itemsPerSrc)
	}
	a.closeSource()
	a.now = a.now.Add(30 * time.Second)
	idleMS := doubleGC()

	heapDelta := int64(idleMS.HeapAlloc) - int64(warmMS.HeapAlloc)
	t.Logf("warmup-idle: strays=%d covers=%d coverBytes=%d HeapAlloc=%d",
		warmStrays, warmCovers, warmCoverBytes, warmMS.HeapAlloc)
	t.Logf("post-cycle-idle: strays=%d covers=%d coverBytes=%d HeapAlloc=%d heapDelta=%+d B (%.2f MiB)",
		len(a.strays), len(a.covers), a.coverBytes, idleMS.HeapAlloc, heapDelta, float64(heapDelta)/(1<<20))

	if len(a.strays) != 0 {
		t.Errorf("len(a.strays) after closeSource = %d, want 0", len(a.strays))
	}
	if len(a.covers) != 0 {
		t.Errorf("len(a.covers) after closeSource = %d, want 0", len(a.covers))
	}
	if a.coverBytes != 0 {
		t.Errorf("a.coverBytes after closeSource = %d, want 0", a.coverBytes)
	}
	const maxAllowedDelta = 8 << 20 // 8 MiB generous margin vs ~98 MiB retained before fix
	if heapDelta > maxAllowedDelta {
		t.Errorf("HeapAlloc grew by %+d B (%.2f MiB) after idle GC, want <= %d B", heapDelta, float64(heapDelta)/(1<<20), maxAllowedDelta)
	}
}

// TestStraysLibraryPromotionDeduplicatesAndKeepsCover verifies that promoting a
// stray into the library via either acceptLibrarySnapshot or acceptLibraryManga
// removes its key from a.strays while preserving its decoded cover bitmap.
func TestStraysLibraryPromotionDeduplicatesAndKeepsCover(t *testing.T) {
	t.Run("acceptLibrarySnapshot", func(t *testing.T) {
		a := newApp(&config{}, nil, func(fn func()) { fn() })
		t.Cleanup(a.stop)
		a.now = time.Unix(1_700_000_000, 0)

		const id = 7001
		stray := a.strayFrom(a.mangaRef(id, "虚构漫游作品", "/cover/7001"), "src-1")
		bmp, sz := syntheticCoverBitmap(64, 96)
		stray.requested = true
		a.replaceCover(stray, bmp, sz)

		fresh := &manga{id: id, title: "虚构漫游作品（已入库）", path: "/cover/7001", source: "src-1"}
		a.acceptLibrarySnapshot([]*manga{fresh}, nil, nil, 0, 0)

		if a.strays[id] != nil {
			t.Fatalf("a.strays[%d] still present after acceptLibrarySnapshot: %+v", id, a.strays[id])
		}
		got := a.mangaByID(id)
		if got == nil {
			t.Fatalf("a.mangaByID(%d) = nil after acceptLibrarySnapshot", id)
		}
		if got != stray {
			t.Errorf("expected library entry to reuse stray pointer for identity consistency")
		}
		if got.image != bmp || !got.requested {
			t.Errorf("promoted manga lost cover bitmap or requested state: image=%v requested=%v", got.image != nil, got.requested)
		}
		if a.coverBytes != sz || len(a.covers) != 1 {
			t.Errorf("cover accounting mismatch: coverBytes=%d (want %d), covers=%d (want 1)", a.coverBytes, sz, len(a.covers))
		}
	})

	t.Run("acceptLibraryManga", func(t *testing.T) {
		a := newApp(&config{}, nil, func(fn func()) { fn() })
		t.Cleanup(a.stop)
		a.now = time.Unix(1_700_000_000, 0)

		const id = 7002
		stray := a.strayFrom(a.mangaRef(id, "虚构单本入库", "/cover/7002"), "src-1")
		bmp, sz := syntheticCoverBitmap(64, 96)
		stray.requested = true
		a.replaceCover(stray, bmp, sz)

		fresh := &manga{id: id, title: "虚构单本入库（已入库）", path: "/cover/7002", source: "src-1"}
		a.acceptLibraryManga(fresh, stray, 0)

		if a.strays[id] != nil {
			t.Fatalf("a.strays[%d] still present after acceptLibraryManga: %+v", id, a.strays[id])
		}
		got := a.mangaByID(id)
		if got == nil {
			t.Fatalf("a.mangaByID(%d) = nil after acceptLibraryManga", id)
		}
		if got.image != bmp || !got.requested {
			t.Errorf("promoted manga lost cover bitmap or requested state: image=%v requested=%v", got.image != nil, got.requested)
		}
		if a.coverBytes != sz || len(a.covers) != 1 {
			t.Errorf("cover accounting mismatch: coverBytes=%d (want %d), covers=%d (want 1)", a.coverBytes, sz, len(a.covers))
		}
	})
}

// TestStraysPruneProtectsActiveViewReferences verifies that non-library entries
// referenced by detail, reader, read-later, pinned browse rows, global search,
// shelfWorks, history, home, downloads, stats, or migration sheets survive
// closeSource and source switches with their covers intact.
func TestStraysPruneProtectsActiveViewReferences(t *testing.T) {
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)
	a.now = time.Unix(1_700_000_000, 0)

	makeStray := func(id int) (*manga, *ui.Bitmap) {
		m := a.strayFrom(a.mangaRef(id, "虚构作品 "+strconv.Itoa(id), "/cover/"+strconv.Itoa(id)), "src-1")
		bmp, sz := syntheticCoverBitmap(32, 48)
		m.requested = true
		a.replaceCover(m, bmp, sz)
		return m, bmp
	}

	// Open a browse source with an unprotected item and several protected items.
	a.openSource(source{id: "src-1", name: "图源 1"}, backend.Popular)
	unprotected, _ := makeStray(8000)
	a.browse.open.items = []*manga{unprotected}

	detailM, detailBmp := makeStray(8001)
	a.detail = &detail{m: detailM}

	readerM, readerBmp := makeStray(8002)
	a.reader = &reader{d: &detail{m: readerM}}

	laterM, laterBmp := makeStray(8003)
	a.laterList.items = []*manga{laterM}

	pinM, pinBmp := makeStray(8004)
	a.cfg.PinnedSources = []string{"src-pin"}
	a.browse.pins = map[string]*pinRow{"src-pin": {items: []*manga{pinM}}}

	searchM, searchBmp := makeStray(8005)
	a.search = &search{hits: []*searchHit{{items: []*manga{searchM}}}}

	shelfWorkM, shelfWorkBmp := makeStray(8006)
	a.shelfWorks = map[int]*manga{8006: shelfWorkM}

	historyM, historyBmp := makeStray(8007)
	a.history = &history{rows: []read{{manga: historyM.id}}}

	homeM, homeBmp := makeStray(8008)
	a.homePage = &homePage{reads: []homeRead{{title: homeM.title}}}
	a.homePage.reads[0].Manga = homeM.id

	dlM, dlBmp := makeStray(8009)
	a.downloads = &downloads{queue: []download{{manga: dlM.id}}}

	statsM, statsBmp := makeStray(8010)
	a.stats = &readStatsPage{reads: []statsRead{{manga: statsM.id}}}

	migM, migBmp := makeStray(8011)
	a.migSheet = &migrationSheet{open: true, to: migM}

	// Leave browse source page -> only unprotected 8000 should be pruned.
	a.closeSource()

	if a.strays[8000] != nil {
		t.Errorf("unprotected browse stray 8000 was not pruned on closeSource")
	}

	protected := []struct {
		name string
		m    *manga
		bmp  *ui.Bitmap
	}{
		{"detail", detailM, detailBmp},
		{"reader", readerM, readerBmp},
		{"laterList", laterM, laterBmp},
		{"browse.pins", pinM, pinBmp},
		{"search", searchM, searchBmp},
		{"shelfWorks", shelfWorkM, shelfWorkBmp},
		{"history", historyM, historyBmp},
		{"homePage", homeM, homeBmp},
		{"downloads", dlM, dlBmp},
		{"stats", statsM, statsBmp},
		{"migSheet", migM, migBmp},
	}
	for _, tc := range protected {
		if a.strays[tc.m.id] != tc.m {
			t.Errorf("%s stray %d was mistakenly pruned", tc.name, tc.m.id)
		}
		if tc.m.image != tc.bmp {
			t.Errorf("%s stray %d lost its cover bitmap", tc.name, tc.m.id)
		}
		if a.covers[tc.bmp] == nil {
			t.Errorf("%s stray %d cover missing from a.covers accounting", tc.name, tc.m.id)
		}
	}
}

// TestStraysSearchLifecyclePrunesAndCancels verifies that starting a new global
// search or clearing search cancels in-flight requests and releases previous
// search strays and cover bitmaps.
func TestStraysSearchLifecyclePrunesAndCancels(t *testing.T) {
	a := newApp(&config{}, nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)
	a.now = time.Unix(1_700_000_000, 0)

	// Seed a loaded browse source list so startSearch does not try to load sources over network.
	a.browse = &browse{srcState: loadState{loaded: true}}

	a.searchInput = "第一轮"
	a.startSearch()
	firstCtx := a.search.ctx
	hit1 := &searchHit{src: source{id: "src-a", name: "图源 A"}, status: map[int]backend.MangaStatus{}, inLib: map[int]bool{}}
	a.search.hits = []*searchHit{hit1}
	a.searchDone(a.search, hit1, backend.Page[backend.Manga]{
		Items: []backend.Manga{{ID: 9101, Title: "结果一", Cover: "/c/9101"}},
	}, nil)
	bmp1, sz1 := syntheticCoverBitmap(48, 64)
	a.replaceCover(hit1.items[0], bmp1, sz1)

	if len(a.strays) != 1 || a.coverBytes != sz1 {
		t.Fatalf("round 1 setup mismatch: strays=%d coverBytes=%d", len(a.strays), a.coverBytes)
	}

	// Starting round 2 should cancel round 1 and prune round 1 strays/covers.
	a.searchInput = "第二轮"
	a.startSearch()
	if firstCtx.Err() == nil {
		t.Errorf("round 1 search context was not canceled on startSearch")
	}
	if len(a.strays) != 0 || len(a.covers) != 0 || a.coverBytes != 0 {
		t.Errorf("round 1 strays/covers not pruned on new startSearch: strays=%d covers=%d bytes=%d",
			len(a.strays), len(a.covers), a.coverBytes)
	}

	// Populate round 2 results, then clearSearch().
	hit2 := &searchHit{src: source{id: "src-b", name: "图源 B"}, status: map[int]backend.MangaStatus{}, inLib: map[int]bool{}}
	a.search.hits = []*searchHit{hit2}
	a.searchDone(a.search, hit2, backend.Page[backend.Manga]{
		Items: []backend.Manga{{ID: 9102, Title: "结果二", Cover: "/c/9102"}},
	}, nil)
	bmp2, sz2 := syntheticCoverBitmap(48, 64)
	a.replaceCover(hit2.items[0], bmp2, sz2)

	a.clearSearch()
	if len(a.strays) != 0 || len(a.covers) != 0 || a.coverBytes != 0 {
		t.Errorf("round 2 strays/covers not pruned on clearSearch: strays=%d covers=%d bytes=%d",
			len(a.strays), len(a.covers), a.coverBytes)
	}
	if a.search.ctx == nil || a.search.slots == nil {
		t.Errorf("clearSearch cleared ctx/slots: ctx=%v slots=%v", a.search.ctx != nil, a.search.slots != nil)
	}

	// Late retrySearch after clearSearch (or with nil ctx/slots) must not panic.
	if a.search.cancel != nil {
		a.search.cancel()
	}
	a.retrySearch(a.search, hit2)
	a.searchOne(&search{}, hit2)
}

type gatedCoverConn struct {
	backend.Conn
	started chan struct{}
	release chan struct{}
	data    []byte
}

func (c *gatedCoverConn) Browse(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
	return backend.Page[backend.Manga]{}, nil
}

func (c *gatedCoverConn) Fetch(ctx context.Context, path string) ([]byte, error) {
	select {
	case c.started <- struct{}{}:
	default:
	}
	select {
	case <-c.release:
		return c.data, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TestStraysLateCoverCallbackDroppedAfterCloseSource verifies that an in-flight
// cover decode returning to the UI thread after closeSource() pruned the stray
// is discarded and does not pollute a.covers or a.coverBytes.
func TestStraysLateCoverCallbackDroppedAfterCloseSource(t *testing.T) {
	var (
		mu      sync.Mutex
		pending []func()
		posted  = make(chan struct{}, 4)
	)
	a := newApp(&config{}, nil, func(fn func()) {
		mu.Lock()
		pending = append(pending, fn)
		mu.Unlock()
		select {
		case posted <- struct{}{}:
		default:
		}
	})
	t.Cleanup(a.stop)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	a.now = time.Unix(1_700_000_000, 0)

	a.openSource(source{id: "src-late", name: "延迟图源"}, backend.Popular)
	conn := &gatedCoverConn{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		data:    pngOf(t, 48, 64),
	}
	a.conn = conn
	a.startCoverWorkers()

	stray := a.strayFrom(a.mangaRef(9501, "迟到封面作品", "/cover/late-9501"), "src-late")
	a.browse.open.items = []*manga{stray}
	a.wantCover(stray)

	select {
	case <-conn.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cover worker to start Fetch")
	}

	// User leaves the browse page before Fetch finishes.
	a.closeSource()
	if a.strays[9501] != nil {
		t.Fatalf("stray 9501 should be pruned after closeSource")
	}

	// Unblock Fetch and wait for UI callback to be queued.
	close(conn.release)
	select {
	case <-posted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for late cover UI callback")
	}

	// Drain posted UI callbacks.
	mu.Lock()
	cbs := pending
	pending = nil
	mu.Unlock()
	for _, fn := range cbs {
		fn()
	}

	if len(a.covers) != 0 || a.coverBytes != 0 {
		t.Fatalf("late cover callback polluted cache after closeSource: covers=%d coverBytes=%d", len(a.covers), a.coverBytes)
	}
	if stray.image != nil {
		t.Errorf("late cover callback wrote bitmap onto pruned stray")
	}
	if stray.requested {
		t.Errorf("late cover callback did not reset requested=false when dropping cover")
	}
}

// TestStraysCoverLoadsForLibraryAddMatches verifies that fresh libraryManga copies
// held in a.libraryAdd.matches (not present in a.mangas or a.strays by pointer)
// are recognized by hasCoverManga and receive their decoded covers.
func TestStraysCoverLoadsForLibraryAddMatches(t *testing.T) {
	var (
		mu      sync.Mutex
		pending []func()
		posted  = make(chan struct{}, 4)
	)
	a := newApp(&config{}, nil, func(fn func()) {
		mu.Lock()
		pending = append(pending, fn)
		mu.Unlock()
		select {
		case posted <- struct{}{}:
		default:
		}
	})
	t.Cleanup(a.stop)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	a.now = time.Unix(1_700_000_000, 0)

	conn := &gatedCoverConn{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		data:    pngOf(t, 48, 64),
	}
	a.conn = conn
	a.startCoverWorkers()

	// Library already has id=9601 under one pointer, while prepareLibraryAdd creates
	// a fresh libraryManga copy in op.matches with the same id but a distinct pointer.
	libEntry := &manga{id: 9601, title: "同名作品", path: "/cover/match-9601"}
	a.mangas = []*manga{libEntry}
	target := &manga{id: 9602, title: "同名作品", path: "/cover/target-9602"}
	matchCopy := libraryManga(backend.Manga{ID: 9601, Title: "同名作品", Cover: "/cover/match-9601"})
	a.libraryAdd = &libraryAddition{
		target:  target,
		matches: []*manga{matchCopy},
		phase:   libraryAddConfirm,
		sheet:   true,
	}

	if !a.hasCoverManga(matchCopy) {
		t.Fatalf("hasCoverManga(matchCopy) = false, want true while libraryAdd dialog is open")
	}
	a.wantCover(matchCopy)

	select {
	case <-conn.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cover worker to start Fetch for libraryAdd match")
	}
	close(conn.release)
	select {
	case <-posted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for libraryAdd match cover UI callback")
	}

	mu.Lock()
	cbs := pending
	pending = nil
	mu.Unlock()
	for _, fn := range cbs {
		fn()
	}

	if matchCopy.image == nil {
		t.Fatalf("libraryAdd match cover was dropped instead of decoded onto matchCopy")
	}
	if !matchCopy.requested {
		t.Errorf("matchCopy.requested = false after cover landed, want true")
	}
	if a.coverBytes == 0 {
		t.Errorf("a.coverBytes = 0 after libraryAdd match cover landed, want > 0")
	}

	a.cancelLibraryAdd()
	if a.hasCoverManga(matchCopy) {
		t.Errorf("hasCoverManga(matchCopy) = true after cancelLibraryAdd, want false")
	}
}

func BenchmarkStraysBrowseCycle(b *testing.B) {
	tiers := []struct {
		name    string
		sources int
		items   int
	}{
		{"idle", 1, 20},
		{"typical", 20, 20},
		{"stress", 100, 20},
	}
	for _, tier := range tiers {
		b.Run(tier.name, func(b *testing.B) {
			a := newApp(&config{}, nil, func(fn func()) { fn() })
			b.Cleanup(a.stop)
			a.now = time.Unix(1_700_000_000, 0)
			b.ReportAllocs()
			b.ResetTimer()
			for n := range b.N {
				for s := range tier.sources {
					src := source{id: "bench-" + strconv.Itoa(s), name: "基准图源"}
					a.openSource(src, backend.Popular)
					p := a.browse.open
					base := n*tier.sources*tier.items + s*tier.items + 100_000
					for k := range tier.items {
						id := base + k
						m := a.strayFrom(a.mangaRef(id, "基准作品", "/bench/"+strconv.Itoa(id)), src.id)
						bmp, sz := syntheticCoverBitmap(16, 24)
						m.requested = true
						a.replaceCover(m, bmp, sz)
						p.items = append(p.items, m)
					}
				}
				a.closeSource()
			}
			b.StopTimer()
			b.ReportMetric(float64(len(a.strays)), "strays")
			b.ReportMetric(float64(a.coverBytes), "cover_B")
		})
	}
}
