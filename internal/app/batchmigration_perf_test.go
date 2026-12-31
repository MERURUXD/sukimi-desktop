package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// benchMigrationConn is an in-memory, goroutine-safe backend stub for batch
// migration correctness and performance tests using purely fictional data.
type benchMigrationConn struct {
	backend.Conn
	backend.Works

	mu          sync.Mutex
	rtt         time.Duration
	books       map[int]backend.MigrationBook
	meta        map[string]string
	linkedWorks map[int]backend.Work

	// Optional fault injection hooks for equivalence and fallback tests.
	failMigrate map[int]error // keyed by source manga ID
	omitAdded   map[int]bool  // keyed by target manga ID: adds to library but returns Added == nil
	failReread  map[int]error // keyed by manga ID: fails MigrationBook reread after Migrate
	failLibrary error         // if non-nil, Library(ctx) fails with this error
	onLibrary   func(*backend.Library)
	migrated    map[int]bool
	onMigrate   func(from, to int)

	bookRPCs    atomic.Int64
	libRPCs     atomic.Int64
	migrateRPCs atomic.Int64
	totalRPCs   atomic.Int64
}

var (
	_ backend.Conn  = (*benchMigrationConn)(nil)
	_ backend.Works = (*benchMigrationConn)(nil)
)

func (c *benchMigrationConn) Kind() backend.Kind { return backend.Suwayomi }

func (c *benchMigrationConn) CurrentUser(ctx context.Context) (int, error) {
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return 0, err
	}
	return 1, nil
}

func (c *benchMigrationConn) TrackedMangas(ctx context.Context, _ []int) ([]int, error) {
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return nil, err
	}
	return nil, nil
}

func (c *benchMigrationConn) MangaSummaries(ctx context.Context, ids []int) ([]backend.Manga, error) {
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]backend.Manga, 0, len(ids))
	for _, id := range ids {
		if b, ok := c.books[id]; ok {
			out = append(out, backend.Manga{
				ID:         b.ID,
				Title:      b.Title,
				SourceID:   b.SourceID,
				SourceName: b.SourceName,
				InLibrary:  b.InLibrary,
				Unread:     b.Unread,
				Downloaded: b.Downloaded,
			})
		}
	}
	return out, nil
}

func (c *benchMigrationConn) sleepRTT(ctx context.Context) error {
	if c.rtt <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(c.rtt)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *benchMigrationConn) resetCounts() {
	c.bookRPCs.Store(0)
	c.libRPCs.Store(0)
	c.migrateRPCs.Store(0)
	c.totalRPCs.Store(0)
}

func (c *benchMigrationConn) MigrationBook(ctx context.Context, id int, fetch bool) (backend.MigrationBook, error) {
	c.bookRPCs.Add(1)
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return backend.MigrationBook{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !fetch && len(c.failReread) > 0 && c.migrated[id] {
		if err, ok := c.failReread[id]; ok {
			return backend.MigrationBook{}, err
		}
	}
	b, ok := c.books[id]
	if !ok {
		return backend.MigrationBook{}, backend.ErrNotFound
	}
	b.Chapters = slices.Clone(b.Chapters)
	b.Categories = slices.Clone(b.Categories)
	return b, nil
}

func (c *benchMigrationConn) Library(ctx context.Context) (backend.Library, error) {
	c.libRPCs.Add(1)
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return backend.Library{}, err
	}
	c.mu.Lock()
	failErr := c.failLibrary
	onLib := c.onLibrary
	if failErr != nil {
		c.mu.Unlock()
		return backend.Library{}, failErr
	}
	ids := make([]int, 0, len(c.books))
	for id, b := range c.books {
		if b.InLibrary {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	out := backend.Library{
		Manga: make([]backend.Manga, 0, len(ids)),
	}
	for _, id := range ids {
		b := c.books[id]
		out.Manga = append(out.Manga, backend.Manga{
			ID:         b.ID,
			Title:      b.Title,
			SourceID:   b.SourceID,
			SourceName: b.SourceName,
			InLibrary:  true,
			Unread:     b.Unread,
			Downloaded: b.Downloaded,
		})
	}
	c.mu.Unlock()
	if onLib != nil {
		onLib(&out)
	}
	return out, nil
}

func (c *benchMigrationConn) GlobalMeta(ctx context.Context, prefix string) (map[string]string, error) {
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]string)
	for k, v := range c.meta {
		if strings.HasPrefix(k, prefix) {
			out[k] = v
		}
	}
	return out, nil
}

func (c *benchMigrationConn) GlobalMetaKeys(ctx context.Context, keys []string) (map[string]string, error) {
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := c.meta[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (c *benchMigrationConn) SetGlobalMeta(ctx context.Context, entries []backend.MetaEntry) error {
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.meta == nil {
		c.meta = map[string]string{}
	}
	for _, e := range entries {
		c.meta[e.Key] = e.Value
	}
	return nil
}

func (c *benchMigrationConn) DeleteGlobalMeta(ctx context.Context, keys []string) error {
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		delete(c.meta, k)
	}
	return nil
}

func (c *benchMigrationConn) WorkForManga(ctx context.Context, mangaID int) (backend.Work, error) {
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return backend.Work{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if w, ok := c.linkedWorks[mangaID]; ok {
		return w, nil
	}
	return backend.Work{}, backend.ErrNotFound
}

func (c *benchMigrationConn) Migrate(ctx context.Context, from, to int, opts backend.MigrateOptions, step func(backend.MigrateStep)) (backend.MigrateResult, error) {
	c.migrateRPCs.Add(1)
	c.totalRPCs.Add(1)
	if err := c.sleepRTT(ctx); err != nil {
		return backend.MigrateResult{}, err
	}
	if c.onMigrate != nil {
		c.onMigrate(from, to)
	}
	step(backend.MigrateAddTarget)
	c.mu.Lock()
	defer c.mu.Unlock()
	out := backend.MigrateResult{Attempted: true, RemoveAttempted: !opts.KeepOld}
	if err, ok := c.failMigrate[from]; ok {
		return out, err
	}
	src := c.books[from]
	dst := c.books[to]
	dst.InLibrary = true
	// Copy matching read/bookmark flags by chapter number.
	readNums := map[float64]bool{}
	bmNums := map[float64]bool{}
	for _, ch := range src.Chapters {
		if ch.Read {
			readNums[ch.Number] = true
		}
		if ch.Bookmarked {
			bmNums[ch.Number] = true
		}
	}
	unread := 0
	for i := range dst.Chapters {
		ch := &dst.Chapters[i]
		if opts.Read && readNums[ch.Number] {
			ch.Read = true
			out.PlannedRead = append(out.PlannedRead, ch.ID)
			out.Read = append(out.Read, ch.ID)
		}
		if opts.Bookmarks && bmNums[ch.Number] {
			ch.Bookmarked = true
			out.PlannedBookmarks = append(out.PlannedBookmarks, ch.ID)
			out.Bookmarked = append(out.Bookmarked, ch.ID)
		}
		if !ch.Read {
			unread++
		}
	}
	dst.Unread = unread
	out.Unread = unread
	c.books[to] = dst
	c.migrated[from] = true
	c.migrated[to] = true

	if !c.omitAdded[to] {
		added := backend.Manga{
			ID:         dst.ID,
			Title:      dst.Title,
			SourceID:   dst.SourceID,
			SourceName: dst.SourceName,
			InLibrary:  true,
			Unread:     dst.Unread,
			Downloaded: dst.Downloaded,
		}
		out.Added = &added
	}
	if !opts.KeepOld {
		src.InLibrary = false
		c.books[from] = src
		out.Removed = true
	}
	return out, nil
}

// batchPerfEnv sets up a headless *app with a fictional library of totalBooks
// titles (the first migrateCount in source "2" with matching targets in source
// "3", the rest in source "9") and a deterministic single-threaded UI pump.
type batchPerfEnv struct {
	a      *app
	conn   *benchMigrationConn
	b      *batchMigration
	items  []*batchItem
	mu     sync.Mutex
	queue  []func()
	notify chan struct{}
}

func newBatchPerfEnv(migrateCount, totalBooks int, rtt time.Duration) *batchPerfEnv {
	conn := &benchMigrationConn{
		rtt:         rtt,
		books:       make(map[int]backend.MigrationBook, totalBooks+migrateCount),
		meta:        make(map[string]string),
		linkedWorks: make(map[int]backend.Work),
		failMigrate: make(map[int]error),
		omitAdded:   make(map[int]bool),
		failReread:  make(map[int]error),
		migrated:    make(map[int]bool),
	}
	mangas := make([]*manga, 0, totalBooks)
	items := make([]*batchItem, 0, migrateCount)
	for i := 1; i <= totalBooks; i++ {
		srcID, srcName := "9", "虚构背景源"
		if i <= migrateCount {
			srcID, srcName = "2", "虚构源甲"
		}
		title := fmt.Sprintf("虚构作品 %04d", i)
		chapters := []backend.MigrationChapter{
			{ID: i*100 + 1, Number: 1, Read: true},
			{ID: i*100 + 2, Number: 2, Read: false},
			{ID: i*100 + 3, Number: 3, Read: false},
		}
		conn.books[i] = backend.MigrationBook{
			ID:              i,
			Title:           title,
			SourceID:        srcID,
			SourceName:      srcName,
			SourceInstalled: true,
			InLibrary:       true,
			Unread:          2,
			Chapters:        chapters,
		}
		m := &manga{id: i, title: title, source: srcID, sourceName: srcName, unread: 2}
		mangas = append(mangas, m)

		if i <= migrateCount {
			toID := 100000 + i
			toChapters := []backend.MigrationChapter{
				{ID: toID*10 + 1, Number: 1, Read: false},
				{ID: toID*10 + 2, Number: 2, Read: false},
				{ID: toID*10 + 3, Number: 3, Read: false},
			}
			conn.books[toID] = backend.MigrationBook{
				ID:              toID,
				Title:           title,
				SourceID:        "3",
				SourceName:      "虚构源乙",
				SourceInstalled: true,
				InLibrary:       false,
				Unread:          3,
				Chapters:        toChapters,
			}
			toManga := &manga{id: toID, title: title, source: "3", sourceName: "虚构源乙"}
			items = append(items, &batchItem{
				from:  m,
				to:    toManga,
				state: batchReady,
			})
		}
	}

	env := &batchPerfEnv{
		conn:   conn,
		items:  items,
		notify: make(chan struct{}, 1),
	}
	a := newApp(&config{}, nil, func(fn func()) {
		env.mu.Lock()
		env.queue = append(env.queue, fn)
		env.mu.Unlock()
		select {
		case env.notify <- struct{}{}:
		default:
		}
	})
	a.conn = conn
	a.mangas = mangas
	ctx, cancel := context.WithCancel(a.sessionCtx)
	b := &batchMigration{
		open:      true,
		fromID:    "2",
		fromName:  "虚构源甲",
		target:    "3",
		removeOld: true,
		phase:     batchMatch,
		items:     items,
		ctx:       ctx,
		cancel:    cancel,
		slots:     make(chan struct{}, 1),
	}
	a.batchMig = b
	env.a = a
	env.b = b
	return env
}

func (e *batchPerfEnv) drain() {
	for {
		e.mu.Lock()
		if len(e.queue) == 0 {
			e.mu.Unlock()
			return
		}
		batch := e.queue
		e.queue = nil
		e.mu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
}

func (e *batchPerfEnv) runUntil(cond func() bool, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		e.drain()
		if cond() {
			return true
		}
		select {
		case <-e.notify:
		case <-deadline.C:
			e.drain()
			return cond()
		}
	}
}

func (e *batchPerfEnv) close() {
	e.runUntil(func() bool { return e.a.inflight.Load() == 0 }, 5*time.Second)
	e.b.cancel()
	e.a.stopSession()
}

func (e *batchPerfEnv) libraryIDs() []int {
	ids := make([]int, 0, len(e.a.mangas))
	for _, m := range e.a.mangas {
		ids = append(ids, m.id)
	}
	slices.Sort(ids)
	return ids
}

func TestBatchMigrationOptimizationEquivalence(t *testing.T) {
	t.Run("rpc_reduction_20in200", func(t *testing.T) {
		env := newBatchPerfEnv(20, 200, 0)
		defer env.close()
		env.conn.resetCounts()

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("batch migration did not finish in time")
		}

		for i, it := range env.items {
			if it.state != batchMigrated {
				t.Fatalf("item %d state = %d (err=%v); want batchMigrated", i, it.state, it.err)
			}
		}
		if got := env.conn.libRPCs.Load(); got != 1 {
			t.Errorf("lib-rpcs = %d; want 1 (single end-of-batch library refresh)", got)
		}
		if got := env.conn.bookRPCs.Load(); got != 80 {
			t.Errorf("book-rpcs = %d; want 80 (4 per title: 2 prefetch + 2 reread)", got)
		}
		if len(env.a.mangas) != 200 {
			t.Errorf("library size = %d; want 200", len(env.a.mangas))
		}
		for i := 1; i <= 20; i++ {
			if env.a.mangaByID(i) != nil {
				t.Errorf("old manga %d still in library", i)
			}
			m := env.a.mangaByID(100000 + i)
			if m == nil {
				t.Errorf("migrated manga %d missing from library", 100000+i)
			} else if m.unread != 2 {
				t.Errorf("migrated manga %d unread = %d; want 2", m.id, m.unread)
			}
		}
	})

	t.Run("mixed_outcomes_state_and_ordering", func(t *testing.T) {
		// 4 titles in a 10-title library:
		// 1 -> 100001: normal success (removed old, added target, unread 2)
		// 2 -> 100002: unmatched read chapter 99 -> batchKept (both old & target in library)
		// 3 -> 100003: write failure -> batchFailed (old remains in library)
		// 4 -> 100004: linked to Work -> batchFailed with ErrRejected (no writes)
		env := newBatchPerfEnv(4, 10, 0)
		defer env.close()

		// Title 2 has read chapter 99 absent from 100002.
		b2 := env.conn.books[2]
		b2.Chapters = append(b2.Chapters, backend.MigrationChapter{ID: 299, Number: 99, Read: true})
		env.conn.books[2] = b2

		// Title 3 fails during Migrate.
		env.conn.failMigrate[3] = &backend.MigrateStepError{
			Step: backend.MigrateAddTarget,
			Err:  errors.New("simulated add failure"),
		}

		// Title 4 is linked to a Work group.
		env.conn.linkedWorks[4] = backend.Work{ID: 77, PrimaryMangaID: 4, MangaIDs: []int{4}}

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("mixed batch migration did not finish")
		}

		if got := env.items[0].state; got != batchMigrated {
			t.Errorf("item 0 state = %d; want batchMigrated", got)
		}
		if got := env.items[1].state; got != batchKept || env.items[1].lost != 1 {
			t.Errorf("item 1 state = %d, lost = %d; want batchKept, lost=1", got, env.items[1].lost)
		}
		if got := env.items[2].state; got != batchFailed || env.items[2].err == nil {
			t.Errorf("item 2 state = %d, err = %v; want batchFailed", got, env.items[2].err)
		}
		if got := env.items[3].state; got != batchFailed || env.items[3].err == nil {
			t.Errorf("item 3 state = %d, err = %v; want batchFailed", got, env.items[3].err)
		} else if msg := env.items[3].err(locales.In("en")); !strings.Contains(msg, "work group") {
			t.Errorf("item 3 error = %q; want work group rejection message", msg)
		}

		// Verify exact final library membership:
		// 1 removed, 100001 added; 2 kept, 100002 added; 3 kept; 4 kept; 5..10 untouched.
		wantIDs := []int{2, 3, 4, 5, 6, 7, 8, 9, 10, 100001, 100002}
		if gotIDs := env.libraryIDs(); !slices.Equal(gotIDs, wantIDs) {
			t.Errorf("library IDs = %v; want %v", gotIDs, wantIDs)
		}
		if m := env.a.mangaByID(100001); m == nil || m.unread != 2 {
			t.Errorf("manga 100001 = %+v; want unread=2", m)
		}
		if m := env.a.mangaByID(100002); m == nil || m.unread != 2 {
			t.Errorf("manga 100002 = %+v; want unread=2", m)
		}
		if env.a.libraryWriting {
			t.Error("libraryWriting lock leaked after batch completion")
		}
	})

	t.Run("missing_added_fallback", func(t *testing.T) {
		// Server adds target 100001 to library but omits Added in MigrateResult.
		// Fallback must call Library(ctx) so the UI library still receives 100001.
		env := newBatchPerfEnv(1, 5, 0)
		defer env.close()
		env.conn.omitAdded[100001] = true
		env.conn.resetCounts()

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("missing_added_fallback did not finish")
		}

		if env.items[0].state != batchMigrated {
			t.Fatalf("item 0 state = %d (err=%v); want batchMigrated", env.items[0].state, env.items[0].err)
		}
		if env.conn.libRPCs.Load() < 1 {
			t.Errorf("lib-rpcs = %d; want >= 1 fallback refresh when Added == nil", env.conn.libRPCs.Load())
		}
		if m := env.a.mangaByID(100001); m == nil {
			t.Fatal("target 100001 missing from UI library after Added == nil fallback")
		}
		if env.a.mangaByID(1) != nil {
			t.Fatal("old manga 1 still present in UI library")
		}
	})

	t.Run("reread_failure_fallback", func(t *testing.T) {
		// When post-migration MigrationBook reread fails, fallback must call Library(ctx)
		// and mark the item batchUnconfirmed with refreshError so retry works safely.
		env := newBatchPerfEnv(1, 5, 0)
		defer env.close()
		env.conn.failReread[100001] = errors.New("simulated reread network error")
		env.conn.resetCounts()

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("reread_failure_fallback did not finish")
		}

		it := env.items[0]
		if it.state != batchUnconfirmed || it.mig == nil || it.mig.refreshError == nil {
			t.Fatalf("item state = %d, refreshError = %v; want batchUnconfirmed with refreshError", it.state, it.mig.refreshError)
		}
		if env.conn.libRPCs.Load() < 1 {
			t.Errorf("lib-rpcs = %d; want >= 1 fallback library refresh on reread error", env.conn.libRPCs.Load())
		}
		if env.a.mangaByID(100001) == nil {
			t.Error("fallback library refresh should have populated target 100001 in UI library")
		}
		if env.a.libraryWriting {
			t.Error("libraryWriting lock leaked after reread failure")
		}
	})

	t.Run("stop_between_titles", func(t *testing.T) {
		env := newBatchPerfEnv(4, 10, 0)
		defer env.close()
		env.conn.onMigrate = func(from, _ int) {
			if from == 1 {
				env.b.stop.Store(true)
			}
		}

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("stop_between_titles did not finish")
		}

		if env.items[0].state != batchMigrated {
			t.Errorf("first item state = %d; want batchMigrated", env.items[0].state)
		}
		for i := 1; i < len(env.items); i++ {
			if env.items[i].state != batchReady {
				t.Errorf("stopped item %d state = %d; want batchReady", i, env.items[i].state)
			}
		}
		if env.a.mangaByID(1) != nil || env.a.mangaByID(100001) == nil {
			t.Error("first migrated title was not reconciled in library after stop")
		}
		if env.a.mangaByID(2) == nil || env.a.mangaByID(100002) != nil {
			t.Error("stopped title 2 should not have been migrated")
		}
		if env.a.libraryWriting {
			t.Error("libraryWriting lock leaked after stop")
		}
	})

	t.Run("context_cancellation", func(t *testing.T) {
		env := newBatchPerfEnv(4, 10, 0)
		defer env.close()
		ctx, cancel := context.WithCancel(env.a.sessionCtx)
		defer cancel()
		env.a.sessionCtx = ctx
		env.conn.onMigrate = func(from, _ int) {
			if from == 1 {
				// Cancel session context after the first title's Migrate starts.
				cancel()
			}
		}

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("context_cancellation did not finish")
		}

		for i := 1; i < len(env.items); i++ {
			if env.items[i].state != batchReady {
				t.Errorf("canceled item %d state = %d; want batchReady", i, env.items[i].state)
			}
		}
		if env.a.libraryWriting {
			t.Error("libraryWriting lock leaked after context cancellation")
		}
		if env.conn.libRPCs.Load() != 0 {
			t.Errorf("lib-rpcs = %d; want 0 when context is canceled", env.conn.libRPCs.Load())
		}
	})

	t.Run("end_of_batch_library_refresh_failure_and_recovery", func(t *testing.T) {
		// 2 titles: 1 -> 100001 (normal move), 2 -> 100002 (unmatched read ch 99 -> batchKept).
		// When the single end-of-batch Library() fails, both deferred items must become
		// batchUnconfirmed (pinned & runnable), b.problem must surface a clear error,
		// and retrying after recovery must reload without replaying Migrate writes.
		env := newBatchPerfEnv(2, 6, 0)
		defer env.close()
		env.a.libraryRev = 1

		b2 := env.conn.books[2]
		b2.Chapters = append(b2.Chapters, backend.MigrationChapter{ID: 299, Number: 99, Read: true})
		env.conn.books[2] = b2
		env.conn.failLibrary = backend.ErrIncomplete
		env.conn.resetCounts()

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("end_of_batch_library_refresh_failure did not finish")
		}

		zh := locales.In("zh-Hans")
		wantMsg := zh.MigrationRefreshError(zh.MigrationErrorIncompleteLibrary())
		if env.b.problem == nil || env.b.problem(zh) != wantMsg {
			var got string
			if env.b.problem != nil {
				got = env.b.problem(zh)
			}
			t.Fatalf("b.problem = %q; want %q", got, wantMsg)
		}
		if env.b.chosen() != 2 {
			t.Errorf("b.chosen() = %d; want 2 runnable unconfirmed items", env.b.chosen())
		}
		for i, it := range env.items {
			if it.state != batchUnconfirmed || it.mig == nil || it.mig.refreshError == nil || !it.pinned() {
				t.Fatalf("item %d: state=%d pinned=%v refreshError=%v; want batchUnconfirmed pinned", i, it.state, it.pinned(), it.mig != nil && it.mig.refreshError != nil)
			}
			if status, problem := batchStatus(zh, env.b, it); !problem || status != wantMsg {
				t.Errorf("item %d batchStatus = (%q, %v); want (%q, true)", i, status, problem, wantMsg)
			}
		}
		if env.a.libraryWriting {
			t.Error("libraryWriting lock leaked after tail library failure")
		}
		if got := env.conn.libRPCs.Load(); got != 1 {
			t.Errorf("lib-rpcs = %d; want 1", got)
		}

		// Recover Library() and retry via startBatch(): must only reread without replaying Migrate writes.
		writesBefore := env.conn.migrateRPCs.Load()
		revBefore := env.a.libraryRev
		env.conn.mu.Lock()
		env.conn.failLibrary = nil
		env.conn.mu.Unlock()

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("recovery retry did not finish")
		}

		if env.conn.migrateRPCs.Load() != writesBefore {
			t.Errorf("migrateRPCs increased on recovery retry: %d -> %d; want no replayed writes", writesBefore, env.conn.migrateRPCs.Load())
		}
		if env.b.problem != nil {
			t.Errorf("b.problem = %q after recovery; want nil", env.b.problem(zh))
		}
		if env.b.chosen() != 0 {
			t.Errorf("b.chosen() = %d after recovery; want 0", env.b.chosen())
		}
		if env.items[0].state != batchMigrated || env.items[0].pinned() {
			t.Errorf("item 0 after recovery: state=%d pinned=%v; want batchMigrated unpinned", env.items[0].state, env.items[0].pinned())
		}
		if env.items[1].state != batchKept || env.items[1].lost != 1 || env.items[1].pinned() {
			t.Errorf("item 1 after recovery: state=%d lost=%d pinned=%v; want batchKept lost=1 unpinned", env.items[1].state, env.items[1].lost, env.items[1].pinned())
		}
		if env.a.libraryRev <= revBefore {
			t.Errorf("libraryRev = %d; want > %d after recovery snapshot", env.a.libraryRev, revBefore)
		}
	})

	t.Run("end_of_batch_snapshot_updates_library_rev", func(t *testing.T) {
		// Verify that accepting the end-of-batch authoritative Library() snapshot bumps
		// a.libraryRev even after per-item incremental updates have already been cached by views.
		env := newBatchPerfEnv(1, 5, 0)
		defer env.close()
		env.a.libraryRev = 1
		env.a.nsfwRevealed = true

		libStarted := make(chan struct{})
		releaseLib := make(chan struct{})
		env.conn.onLibrary = func(lib *backend.Library) {
			close(libStarted)
			<-releaseLib
			for i := range lib.Manga {
				if lib.Manga[i].ID == 100001 {
					lib.Manga[i].Title = "权威快照标题 0001"
					lib.Manga[i].Author = "权威作者"
				}
			}
		}

		env.a.startBatch()
		select {
		case <-libStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("end-of-batch Library() did not start in time")
		}

		// Wait until per-item incremental settlement has applied on the UI thread, then
		// populate homeWorkGroups cache at the pre-snapshot libraryRev.
		if !env.runUntil(func() bool {
			return env.items[0].state == batchMigrated && env.a.mangaByID(100001) != nil
		}, 5*time.Second) {
			t.Fatal("per-item incremental update did not settle before final Library()")
		}
		page := &homePage{}
		beforeGroups := env.a.homeWorkGroups(page)
		revBeforeFinal := env.a.libraryRev
		if page.groupBuilds != 1 {
			t.Fatalf("groupBuilds before final snapshot = %d; want 1", page.groupBuilds)
		}
		var beforeFound *manga
		for _, m := range beforeGroups.mangas {
			if m.id == 100001 {
				beforeFound = m
				break
			}
		}
		if beforeFound == nil || beforeFound.unread != 2 {
			t.Fatalf("pre-snapshot cached manga 100001 = %+v; want unread=2", beforeFound)
		}

		close(releaseLib)
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("end_of_batch_snapshot_updates_library_rev did not finish")
		}

		if env.a.libraryRev <= revBeforeFinal {
			t.Fatalf("libraryRev = %d; want > %d after accepting final library snapshot", env.a.libraryRev, revBeforeFinal)
		}
		afterGroups := env.a.homeWorkGroups(page)
		if page.groupBuilds != 2 {
			t.Errorf("homeWorkGroups reused stale cache (groupBuilds=%d; want 2)", page.groupBuilds)
		}
		if page.groupCacheKey.libraryRev != env.a.libraryRev {
			t.Errorf("groupCacheKey.libraryRev = %d; want %d", page.groupCacheKey.libraryRev, env.a.libraryRev)
		}
		var found *manga
		for _, m := range afterGroups.mangas {
			if m.id == 100001 {
				found = m
				break
			}
		}
		if found == nil || found.title != "权威快照标题 0001" || found.author != "权威作者" {
			t.Errorf("authoritative final snapshot not reflected in cached view: got %+v", found)
		}
	})

	t.Run("mixed_batch_tail_refresh_failure_equivalence", func(t *testing.T) {
		// Mixed batch with tail Library() failure:
		// 1 -> 100001: normal success (deferred -> batchUnconfirmed on tail error)
		// 2 -> 100002: unmatched read ch 99 (deferred -> batchUnconfirmed on tail error, lost=1 preserved)
		// 3 -> 100003: linked to Work (batchFailed, no writes; must remain batchFailed)
		env := newBatchPerfEnv(3, 10, 0)
		defer env.close()
		env.a.libraryRev = 1

		b2 := env.conn.books[2]
		b2.Chapters = append(b2.Chapters, backend.MigrationChapter{ID: 299, Number: 99, Read: true})
		env.conn.books[2] = b2
		env.conn.linkedWorks[3] = backend.Work{ID: 88, PrimaryMangaID: 3, MangaIDs: []int{3}}
		env.conn.failLibrary = errors.New("simulated tail library failure")
		env.conn.resetCounts()

		env.a.startBatch()
		if !env.runUntil(func() bool {
			return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
		}, 10*time.Second) {
			t.Fatal("mixed_batch_tail_refresh_failure_equivalence did not finish")
		}

		en := locales.In("en")
		if env.b.problem == nil || !strings.Contains(env.b.problem(en), "simulated tail library failure") {
			t.Fatalf("b.problem = %v; want tail library failure detail", env.b.problem)
		}
		if env.items[0].state != batchUnconfirmed || !env.items[0].pinned() {
			t.Errorf("item 0 state=%d pinned=%v; want batchUnconfirmed pinned", env.items[0].state, env.items[0].pinned())
		}
		if env.items[1].state != batchUnconfirmed || !env.items[1].pinned() || env.items[1].lost != 1 {
			t.Errorf("item 1 state=%d pinned=%v lost=%d; want batchUnconfirmed pinned lost=1", env.items[1].state, env.items[1].pinned(), env.items[1].lost)
		}
		if env.items[2].state != batchFailed || env.items[2].err == nil || !strings.Contains(env.items[2].err(en), "work group") {
			t.Errorf("item 2 state=%d err=%v; want batchFailed with work group error preserved", env.items[2].state, env.items[2].err)
		}

		// Recover Library() and reload the two unconfirmed items individually.
		writesBefore := env.conn.migrateRPCs.Load()
		env.conn.mu.Lock()
		env.conn.failLibrary = nil
		env.conn.mu.Unlock()

		for _, idx := range []int{0, 1} {
			env.a.retryBatchItem(env.items[idx])
			if !env.runUntil(func() bool {
				return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
			}, 10*time.Second) {
				t.Fatalf("retryBatchItem(%d) did not finish", idx)
			}
		}

		if env.conn.migrateRPCs.Load() != writesBefore {
			t.Errorf("migrateRPCs increased on per-item reload: %d -> %d", writesBefore, env.conn.migrateRPCs.Load())
		}
		if env.items[0].state != batchMigrated || env.items[0].pinned() {
			t.Errorf("item 0 after reload: state=%d pinned=%v; want batchMigrated", env.items[0].state, env.items[0].pinned())
		}
		if env.items[1].state != batchKept || env.items[1].lost != 1 || env.items[1].pinned() {
			t.Errorf("item 1 after reload: state=%d lost=%d pinned=%v; want batchKept lost=1", env.items[1].state, env.items[1].lost, env.items[1].pinned())
		}
		if env.items[2].state != batchFailed {
			t.Errorf("item 2 state=%d; want batchFailed", env.items[2].state)
		}
		wantIDs := []int{2, 3, 4, 5, 6, 7, 8, 9, 10, 100001, 100002}
		if gotIDs := env.libraryIDs(); !slices.Equal(gotIDs, wantIDs) {
			t.Errorf("library IDs = %v; want %v", gotIDs, wantIDs)
		}
	})
}

func BenchmarkBatchMigration(b *testing.B) {
	cases := []struct {
		name         string
		migrateCount int
		totalBooks   int
		rtt          time.Duration
	}{
		{"Empty_0ms", 0, 0, 0},
		{"Small_1in20_0ms", 1, 20, 0},
		{"Typical_20in200_0ms", 20, 200, 0},
		{"Stress_100in1000_0ms", 100, 1000, 0},
		{"Empty_5msRTT", 0, 0, 5 * time.Millisecond},
		{"Small_1in20_5msRTT", 1, 20, 5 * time.Millisecond},
		{"Typical_20in200_5msRTT", 20, 200, 5 * time.Millisecond},
		{"Stress_100in1000_5msRTT", 100, 1000, 5 * time.Millisecond},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			var totalBookRPCs, totalLibRPCs, totalRPCs int64
			b.ReportAllocs()
			if tc.migrateCount == 0 {
				env := newBatchPerfEnv(0, 0, tc.rtt)
				defer env.close()
				env.conn.resetCounts()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					env.a.startBatch()
				}
				b.StopTimer()
				b.ReportMetric(float64(env.conn.bookRPCs.Load())/float64(b.N), "book-rpcs/op")
				b.ReportMetric(float64(env.conn.libRPCs.Load())/float64(b.N), "lib-rpcs/op")
				b.ReportMetric(float64(env.conn.totalRPCs.Load())/float64(b.N), "rpcs/op")
				return
			}
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				env := newBatchPerfEnv(tc.migrateCount, tc.totalBooks, tc.rtt)
				// Seed one personal mark per migrated title to mirror real metadata read/write/cleanup.
				for id := 1; id <= tc.migrateCount; id++ {
					env.conn.meta[marks.Key(marks.Later, id)] = "1000"
				}
				env.conn.resetCounts()

				b.StartTimer()
				env.a.startBatch()
				ok := env.runUntil(func() bool {
					return env.b.phase == batchDone && !env.a.migrationActive() && env.a.inflight.Load() == 0
				}, 60*time.Second)
				b.StopTimer()

				if !ok {
					b.Fatalf("benchmark %s did not finish", tc.name)
				}
				totalBookRPCs += env.conn.bookRPCs.Load()
				totalLibRPCs += env.conn.libRPCs.Load()
				totalRPCs += env.conn.totalRPCs.Load()
				env.close()
			}
			b.ReportMetric(float64(totalBookRPCs)/float64(b.N), "book-rpcs/op")
			b.ReportMetric(float64(totalLibRPCs)/float64(b.N), "lib-rpcs/op")
			b.ReportMetric(float64(totalRPCs)/float64(b.N), "rpcs/op")
		})
	}
}
