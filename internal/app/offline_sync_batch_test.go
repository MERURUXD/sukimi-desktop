package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
)

// stubSyncConn is an in-memory backend.Conn stub for deterministic offline sync equivalence,
// failure-isolation, concurrency, and benchmark tests.
type stubSyncConn struct {
	backend.Conn
	kind            backend.Kind
	details         map[int]backend.MangaDetail
	detailErr       map[int]error
	saveErr         map[int]error
	pagesErr        map[int]error
	detailDelay     time.Duration
	saveDelay       time.Duration
	onDetailStart   func(manga int)
	onDetailCtx     func(ctx context.Context, manga int)
	onSave          func(p backend.Progress)
	onSaveCtx       func(ctx context.Context, p backend.Progress)
	inFlightDetails atomic.Int32
	maxDetails      atomic.Int32

	mu           sync.Mutex
	saved        []backend.Progress
	trackedCalls [][]int
}

func (c *stubSyncConn) Kind() backend.Kind {
	if c.kind == "" {
		return backend.Shiki
	}
	return c.kind
}

func (c *stubSyncConn) MangaDetail(ctx context.Context, id int, _ bool) (backend.MangaDetail, error) {
	cur := c.inFlightDetails.Add(1)
	for {
		prev := c.maxDetails.Load()
		if cur <= prev || c.maxDetails.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer c.inFlightDetails.Add(-1)

	if c.onDetailStart != nil {
		c.onDetailStart(id)
	}
	if c.onDetailCtx != nil {
		c.onDetailCtx(ctx, id)
	}
	if c.detailDelay > 0 {
		select {
		case <-time.After(c.detailDelay):
		case <-ctx.Done():
			return backend.MangaDetail{}, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return backend.MangaDetail{}, err
	}
	if err := c.detailErr[id]; err != nil {
		return backend.MangaDetail{}, err
	}
	d, ok := c.details[id]
	if !ok {
		return backend.MangaDetail{}, errors.New("manga not found")
	}
	return d, nil
}

func (c *stubSyncConn) ChapterPages(ctx context.Context, chapter int) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.pagesErr[chapter]; err != nil {
		return nil, err
	}
	return []string{"/p0", "/p1"}, nil
}

func (c *stubSyncConn) SaveProgress(ctx context.Context, p backend.Progress) (backend.Unread, error) {
	if c.saveDelay > 0 {
		select {
		case <-time.After(c.saveDelay):
		case <-ctx.Done():
			return backend.Unread{}, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return backend.Unread{}, err
	}
	if c.onSave != nil {
		c.onSave(p)
	}
	if c.onSaveCtx != nil {
		c.onSaveCtx(ctx, p)
	}
	if err := ctx.Err(); err != nil {
		return backend.Unread{}, err
	}
	if err := c.saveErr[p.Chapter]; err != nil {
		return backend.Unread{}, err
	}
	c.mu.Lock()
	c.saved = append(c.saved, p)
	c.mu.Unlock()
	return backend.Unread{Manga: p.Chapter / 1000}, nil
}

func (c *stubSyncConn) savedProgress() []backend.Progress {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.saved)
}

func (c *stubSyncConn) TrackedMangas(ctx context.Context, ids []int) ([]int, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	c.trackedCalls = append(c.trackedCalls, slices.Clone(ids))
	c.mu.Unlock()
	return nil, nil
}

func (c *stubSyncConn) trackedMangasCalls() [][]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([][]int, len(c.trackedCalls))
	for i, call := range c.trackedCalls {
		out[i] = slices.Clone(call)
	}
	return out
}

// referenceRunOfflineSync replicates the pre-optimization serial syncOffline algorithm
// for byte-for-byte equivalence verification and benchmark comparison.
func referenceRunOfflineSync(
	ctx context.Context,
	st *offline.Store,
	s backend.Conn,
	send func(offline.Progress, progress.Write) (int, bool),
) []int {
	var finished []int
	byManga := map[int][]offline.Progress{}
	for _, p := range st.Pending() {
		id := st.MangaOf(p.Chapter)
		byManga[id] = append(byManga[id], p)
	}
	mangaIDs := make([]int, 0, len(byManga))
	for manga := range byManga {
		mangaIDs = append(mangaIDs, manga)
	}
	slices.Sort(mangaIDs)
	for _, manga := range mangaIDs {
		ps := byManga[manga]
		if manga == 0 {
			for _, p := range ps {
				_ = st.Settle(p)
			}
			continue
		}
		r, err := s.MangaDetail(ctx, manga, false)
		if err != nil {
			continue
		}
		for _, p := range ps {
			k := slices.IndexFunc(r.Chapters, func(n backend.Chapter) bool { return n.ID == p.Chapter })
			if k < 0 {
				_ = st.Settle(p)
				continue
			}
			n := r.Chapters[k]
			w, ok := replay(p, n.Read, n.LastPage)
			if !ok {
				_ = st.Settle(p)
				continue
			}
			if n.Pages == 0 && s.Kind() == backend.Suwayomi {
				if _, err := chapterPages(ctx, s, p.Chapter); err != nil {
					continue
				}
			}
			if id, read := send(p, w); read && !slices.Contains(finished, id) {
				finished = append(finished, id)
			}
		}
	}
	return finished
}

func testSyncOwner() backend.Account {
	return backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "sync-bench-instance"}, 1)
}

func writeTestChapter(tb testing.TB, st *offline.Store, manga, chapter int) {
	tb.Helper()
	w, err := st.Begin(manga, chapter)
	if err != nil {
		tb.Fatal(err)
	}
	if err := w.Add([]byte("page-bytes")); err != nil {
		tb.Fatal(err)
	}
	if err := w.Commit(1); err != nil {
		tb.Fatal(err)
	}
}

func TestOfflineSyncRetainsProgressUntilManifestRecovery(t *testing.T) {
	root, owner := t.TempDir(), testSyncOwner()
	reopen := func() *offline.Store {
		t.Helper()
		st, err := offline.Open(root, owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := reopen()
	p := offline.Progress{Chapter: 1001, Page: 3, Read: true, At: 20}
	for _, entry := range []offline.Progress{p, {Chapter: 2001, Page: 1, At: 30}} {
		id := entry.Chapter / 1000
		if err := st.PutManga(offline.Manga{ID: id, Chapters: []offline.Chapter{{ID: entry.Chapter}}}, 1); err != nil {
			t.Fatal(err)
		}
		writeTestChapter(t, st, id, entry.Chapter)
		if err := st.Record(entry, true); err != nil {
			t.Fatal(err)
		}
	}
	manifest := filepath.Join(offline.Dir(root, owner), "m1", "manga.json")
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(`{"id":1,`), 0o600); err != nil {
		t.Fatal(err)
	}
	conn := &stubSyncConn{details: map[int]backend.MangaDetail{
		1: {Chapters: []backend.Chapter{{ID: 1001, Pages: 4}}},
		2: {Chapters: []backend.Chapter{{ID: 2001, Pages: 4, Read: true}}},
	}}
	syncOnce := func(st *offline.Store) {
		runOfflineSync(context.Background(), st, conn, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
			u, err := conn.SaveProgress(context.Background(), backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Settle(p); err != nil {
				t.Fatal(err)
			}
			return u.Manga, w.Read
		})
	}
	syncOnce(reopen())
	if got := reopen().Pending(); !slices.Equal(got, []offline.Progress{p}) || len(conn.savedProgress()) != 0 {
		t.Fatalf("while damaged: pending=%+v sent=%+v", got, conn.savedProgress())
	}
	if err := os.WriteFile(manifest, original, 0o600); err != nil {
		t.Fatal(err)
	}
	syncOnce(reopen())
	want := []backend.Progress{{Chapter: 1001, Page: 3, Read: true, At: 20}}
	if got := reopen().Pending(); len(got) != 0 || !slices.Equal(conn.savedProgress(), want) {
		t.Fatalf("after repair: pending=%+v sent=%+v", got, conn.savedProgress())
	}
}

func TestOfflineSyncEquivalence(t *testing.T) {
	owner := testSyncOwner()

	t.Run("Empty_P0", func(t *testing.T) {
		rootBase, rootOpt := t.TempDir(), t.TempDir()
		stBase, err := offline.Open(rootBase, owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		stOpt, err := offline.Open(rootOpt, owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		connBase := &stubSyncConn{}
		connOpt := &stubSyncConn{}

		finBase := referenceRunOfflineSync(context.Background(), stBase, connBase, func(p offline.Progress, w progress.Write) (int, bool) {
			t.Fatal("unexpected send on empty queue")
			return 0, false
		})
		finOpt := runOfflineSync(context.Background(), stOpt, connOpt, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
			t.Fatal("unexpected send on empty queue")
			return 0, false
		})
		if len(finBase) != 0 || len(finOpt) != 0 {
			t.Fatalf("finished mismatch: base=%v opt=%v", finBase, finOpt)
		}
		if len(stBase.Pending()) != 0 || len(stOpt.Pending()) != 0 {
			t.Fatalf("pending mismatch: base=%+v opt=%+v", stBase.Pending(), stOpt.Pending())
		}
	})

	t.Run("Single_P1", func(t *testing.T) {
		setup := func(t *testing.T) (*offline.Store, *stubSyncConn, string) {
			root := t.TempDir()
			st, err := offline.Open(root, owner, "http://example.invalid")
			if err != nil {
				t.Fatal(err)
			}
			if err := st.PutManga(offline.Manga{
				ID:       1,
				Title:    "单章作品",
				Chapters: []offline.Chapter{{ID: 1001, Order: 1, Name: "第 1 话"}},
			}, 1); err != nil {
				t.Fatal(err)
			}
			writeTestChapter(t, st, 1, 1001)
			if err := st.Record(offline.Progress{Chapter: 1001, Page: 5, Read: true, At: 100}, true); err != nil {
				t.Fatal(err)
			}
			conn := &stubSyncConn{
				details: map[int]backend.MangaDetail{
					1: {Chapters: []backend.Chapter{{ID: 1001, Pages: 6, LastPage: 0, Read: false}}},
				},
			}
			return st, conn, filepath.Join(offline.Dir(root, owner), "pending.json")
		}

		stBase, connBase, pBase := setup(t)
		stOpt, connOpt, pOpt := setup(t)

		finBase := referenceRunOfflineSync(context.Background(), stBase, connBase, func(p offline.Progress, w progress.Write) (int, bool) {
			u, err := connBase.SaveProgress(context.Background(), backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
			if err != nil {
				return 0, false
			}
			_ = stBase.Settle(p)
			return u.Manga, w.Read
		})
		finOpt := runOfflineSync(context.Background(), stOpt, connOpt, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
			u, err := connOpt.SaveProgress(context.Background(), backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
			if err != nil {
				return 0, false
			}
			_ = stOpt.Settle(p)
			return u.Manga, w.Read
		})

		if !slices.Equal(finBase, finOpt) {
			t.Fatalf("finished mismatch: base=%v opt=%v", finBase, finOpt)
		}
		if !slices.Equal(connBase.savedProgress(), connOpt.savedProgress()) {
			t.Fatalf("saved mismatch: base=%+v opt=%+v", connBase.savedProgress(), connOpt.savedProgress())
		}
		rawBase, err := os.ReadFile(pBase)
		if err != nil {
			t.Fatal(err)
		}
		rawOpt, err := os.ReadFile(pOpt)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(rawBase, rawOpt) || !bytes.Equal(rawOpt, []byte("[]")) {
			t.Fatalf("pending.json bytes mismatch: base=%q opt=%q", rawBase, rawOpt)
		}
	})

	t.Run("ComplexEdgeCasesAndManifestPruning", func(t *testing.T) {
		setup := func(t *testing.T) (*offline.Store, *stubSyncConn, string) {
			root := t.TempDir()
			st, err := offline.Open(root, owner, "http://example.invalid")
			if err != nil {
				t.Fatal(err)
			}
			// Manga 1: has saved chapter 1001; chapters cover server-missing (1002), server-read (1003),
			// upload-succeeds (1004), upload-fails (1005), and mid-sync overwritten (1006).
			if err := st.PutManga(offline.Manga{
				ID:    1,
				Title: "复杂作品甲",
				Chapters: []offline.Chapter{
					{ID: 1001, Order: 1, Name: "第 1 话"},
					{ID: 1002, Order: 2, Name: "第 2 话"},
					{ID: 1003, Order: 3, Name: "第 3 话"},
					{ID: 1004, Order: 4, Name: "第 4 话"},
					{ID: 1005, Order: 5, Name: "第 5 话"},
					{ID: 1006, Order: 6, Name: "第 6 话"},
				},
			}, 1); err != nil {
				t.Fatal(err)
			}
			writeTestChapter(t, st, 1, 1001)

			// Manga 2: no saved chapters; once its pending chapter 2001 is settled, its manifest & dir must be pruned.
			if err := st.PutManga(offline.Manga{
				ID:       2,
				Title:    "待裁剪作品乙",
				Chapters: []offline.Chapter{{ID: 2001, Order: 1, Name: "第 1 话"}},
			}, 1); err != nil {
				t.Fatal(err)
			}

			// Manga 3: MangaDetail fails; pending chapter 3001 must remain queued.
			if err := st.PutManga(offline.Manga{
				ID:       3,
				Title:    "详情失败作品丙",
				Chapters: []offline.Chapter{{ID: 3001, Order: 1, Name: "第 1 话"}},
			}, 1); err != nil {
				t.Fatal(err)
			}

			// Manga 4: the refresh omits a pending chapter. Only a server lookup can retire it.
			if err := st.PutManga(offline.Manga{
				ID:    4,
				Title: "孤立章节作品丁",
				Chapters: []offline.Chapter{
					{ID: 4001, Order: 1, Name: "第 1 话"},
					{ID: 4002, Order: 2, Name: "第 2 话"},
				},
			}, 1); err != nil {
				t.Fatal(err)
			}
			writeTestChapter(t, st, 4, 4002)

			// Manga 5: Suwayomi-style zero-page chapters (5001 pages fail -> kept, 5002 pages succeed -> uploaded).
			if err := st.PutManga(offline.Manga{
				ID:    5,
				Title: "零页作品戊",
				Chapters: []offline.Chapter{
					{ID: 5001, Order: 1, Name: "第 1 话"},
					{ID: 5002, Order: 2, Name: "第 2 话"},
				},
			}, 1); err != nil {
				t.Fatal(err)
			}
			writeTestChapter(t, st, 5, 5001)

			for _, p := range []offline.Progress{
				{Chapter: 1002, Page: 2, At: 10},             // server missing -> settle
				{Chapter: 1003, Page: 2, At: 11},             // server already read -> settle
				{Chapter: 1004, Page: 4, Read: true, At: 12}, // upload succeeds -> settle
				{Chapter: 1005, Page: 3, At: 13},             // SaveProgress fails -> keep
				{Chapter: 1006, Page: 2, At: 14},             // overwritten during sync -> keep newer
				{Chapter: 2001, Page: 1, Read: true, At: 15}, // upload succeeds -> settle & prune manga 2
				{Chapter: 3001, Page: 2, At: 16},             // MangaDetail fails -> keep
				{Chapter: 4001, Page: 1, At: 17},             // server confirms missing -> settle
				{Chapter: 5001, Page: 2, At: 18},             // Suwayomi Pages==0, ChapterPages fails -> keep
				{Chapter: 5002, Page: 3, Read: true, At: 19}, // Suwayomi Pages==0, ChapterPages succeeds -> upload & settle
			} {
				if err := st.Record(p, true); err != nil {
					t.Fatal(err)
				}
			}

			// Omit unsaved 4001 while its progress still needs replay.
			if err := st.PutManga(offline.Manga{
				ID:       4,
				Title:    "孤立章节作品丁",
				Chapters: []offline.Chapter{{ID: 4002, Order: 2, Name: "第 2 话"}},
			}, 2); err != nil {
				t.Fatal(err)
			}

			conn := &stubSyncConn{
				kind: backend.Suwayomi,
				details: map[int]backend.MangaDetail{
					1: {Chapters: []backend.Chapter{
						{ID: 1001, Pages: 5},
						// 1002 intentionally missing on server
						{ID: 1003, Pages: 5, Read: true, LastPage: 5},
						{ID: 1004, Pages: 5, Read: false, LastPage: 1},
						{ID: 1005, Pages: 5, Read: false, LastPage: 0},
						{ID: 1006, Pages: 5, Read: false, LastPage: 0},
					}},
					2: {Chapters: []backend.Chapter{{ID: 2001, Pages: 5, Read: false, LastPage: 0}}},
					4: {Chapters: []backend.Chapter{{ID: 4002, Pages: 5}}},
					5: {Chapters: []backend.Chapter{
						{ID: 5001, Pages: 0, Read: false, LastPage: 0},
						{ID: 5002, Pages: 0, Read: false, LastPage: 0},
					}},
				},
				detailErr: map[int]error{3: errors.New("network timeout")},
				saveErr:   map[int]error{1005: errors.New("server 502")},
				pagesErr:  map[int]error{5001: errors.New("pages unavailable")},
			}
			// Simulate user advancing chapter 1006 in the reader while 1004 is being saved.
			conn.onSave = func(p backend.Progress) {
				if p.Chapter == 1004 {
					_ = st.Record(offline.Progress{Chapter: 1006, Page: 9, At: 999}, true)
				}
			}
			return st, conn, filepath.Join(offline.Dir(root, owner), "pending.json")
		}

		stBase, connBase, pBase := setup(t)
		stOpt, connOpt, pOpt := setup(t)

		finBase := referenceRunOfflineSync(context.Background(), stBase, connBase, func(p offline.Progress, w progress.Write) (int, bool) {
			if !stBase.Queued(p) {
				return 0, false
			}
			u, err := connBase.SaveProgress(context.Background(), backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
			if err != nil {
				return 0, false
			}
			_ = stBase.Settle(p)
			return u.Manga, w.Read
		})
		finOpt := runOfflineSync(context.Background(), stOpt, connOpt, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
			if !stOpt.Queued(p) {
				return 0, false
			}
			u, err := connOpt.SaveProgress(context.Background(), backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
			if err != nil {
				return 0, false
			}
			_ = stOpt.Settle(p)
			return u.Manga, w.Read
		})

		// Streaming MangaDetail consumption may complete independent mangas in any order;
		// syncTrackProgressMany sorts finished IDs and pending.json preserves exact order.
		slices.Sort(finBase)
		slices.Sort(finOpt)
		if !slices.Equal(finBase, finOpt) {
			t.Fatalf("finished mismatch: base=%v opt=%v", finBase, finOpt)
		}
		savedBase := connBase.savedProgress()
		savedOpt := connOpt.savedProgress()
		cmpProg := func(a, b backend.Progress) int { return cmp.Compare(a.Chapter, b.Chapter) }
		slices.SortFunc(savedBase, cmpProg)
		slices.SortFunc(savedOpt, cmpProg)
		if !slices.Equal(savedBase, savedOpt) {
			t.Fatalf("saved writes mismatch: base=%+v opt=%+v", savedBase, savedOpt)
		}
		if !slices.Equal(stBase.Pending(), stOpt.Pending()) {
			t.Fatalf("pending mismatch: base=%+v opt=%+v", stBase.Pending(), stOpt.Pending())
		}
		rawBase, err := os.ReadFile(pBase)
		if err != nil {
			t.Fatal(err)
		}
		rawOpt, err := os.ReadFile(pOpt)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(rawBase, rawOpt) {
			t.Fatalf("pending.json bytes mismatch:\nbase=%s\nopt =%s", rawBase, rawOpt)
		}
		// Verify manga 2 was pruned and manga 3 remained tracked.
		if stOpt.Tracks(2) || stOpt.MangaOf(2001) != 0 {
			t.Fatalf("manga 2 should be pruned: tracks=%v mangaOf=%d", stOpt.Tracks(2), stOpt.MangaOf(2001))
		}
		if !stOpt.Tracks(3) || stOpt.MangaOf(3001) != 3 {
			t.Fatalf("manga 3 should remain tracked after detail error: tracks=%v mangaOf=%d", stOpt.Tracks(3), stOpt.MangaOf(3001))
		}
		// Verify newer 1006, failed 1005, detail-failed 3001, and Suwayomi pages-failed 5001 are all retained.
		wantPending := []offline.Progress{
			{Chapter: 1005, Page: 3, At: 13},
			{Chapter: 1006, Page: 9, At: 999},
			{Chapter: 3001, Page: 2, At: 16},
			{Chapter: 5001, Page: 2, At: 18},
		}
		if got := stOpt.Pending(); !slices.Equal(got, wantPending) {
			t.Fatalf("retained pending = %+v, want %+v", got, wantPending)
		}
	})
}

func TestOfflineSyncBoundedConcurrencyAndCancel(t *testing.T) {
	owner := testSyncOwner()

	t.Run("BoundedConcurrencyLimit4", func(t *testing.T) {
		root := t.TempDir()
		st, err := offline.Open(root, owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		const numMangas = 10
		details := make(map[int]backend.MangaDetail, numMangas)
		for mID := 1; mID <= numMangas; mID++ {
			cID := mID*1000 + 1
			if err := st.PutManga(offline.Manga{
				ID:       mID,
				Title:    fmt.Sprintf("并发作品 %d", mID),
				Chapters: []offline.Chapter{{ID: cID, Order: 1, Name: "第 1 话"}},
			}, 1); err != nil {
				t.Fatal(err)
			}
			if err := st.Record(offline.Progress{Chapter: cID, Page: 2, Read: true, At: 100}, true); err != nil {
				t.Fatal(err)
			}
			details[mID] = backend.MangaDetail{
				Chapters: []backend.Chapter{{ID: cID, Pages: 4, Read: true, LastPage: 4}},
			}
		}

		// Synchronize the first 4 concurrent MangaDetail calls via a channel barrier (no sleeps).
		entered := make(chan struct{}, numMangas)
		release := make(chan struct{})
		var releasedOnce sync.Once
		conn := &stubSyncConn{
			details: details,
			onDetailStart: func(int) {
				entered <- struct{}{}
				<-release
			},
		}
		go func() {
			for range offlineSyncDetailConcurrency {
				<-entered
			}
			releasedOnce.Do(func() { close(release) })
		}()

		runOfflineSync(context.Background(), st, conn, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
			return 0, false
		})
		releasedOnce.Do(func() { close(release) })

		if got := conn.maxDetails.Load(); got != offlineSyncDetailConcurrency {
			t.Fatalf("max concurrent MangaDetail = %d, want %d", got, offlineSyncDetailConcurrency)
		}
		if got := st.Pending(); len(got) != 0 {
			t.Fatalf("Pending after sync = %+v, want empty", got)
		}
	})

	t.Run("ContextCancelPreservesUnfetched", func(t *testing.T) {
		root := t.TempDir()
		st, err := offline.Open(root, owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		const numMangas = 6
		details := make(map[int]backend.MangaDetail, numMangas)
		for mID := 1; mID <= numMangas; mID++ {
			cID := mID*1000 + 1
			if err := st.PutManga(offline.Manga{
				ID:       mID,
				Title:    fmt.Sprintf("取消作品 %d", mID),
				Chapters: []offline.Chapter{{ID: cID, Order: 1, Name: "第 1 话"}},
			}, 1); err != nil {
				t.Fatal(err)
			}
			if err := st.Record(offline.Progress{Chapter: cID, Page: 2, Read: true, At: 100}, true); err != nil {
				t.Fatal(err)
			}
			details[mID] = backend.MangaDetail{
				Chapters: []backend.Chapter{{ID: cID, Pages: 4, Read: false, LastPage: 0}},
			}
		}

		ctx, cancel := context.WithCancel(context.Background())
		conn := &stubSyncConn{
			details: details,
			onDetailStart: func(int) {
				cancel()
			},
		}

		runOfflineSync(ctx, st, conn, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
			t.Error("send must not run after context cancellation")
			return 0, false
		})

		if got := len(st.Pending()); got != numMangas {
			t.Fatalf("Pending after canceled sync = %d, want all %d preserved", got, numMangas)
		}
	})
}

// syncAppHarness runs app UI callbacks sequentially on a single goroutine for deterministic -race tests of syncOffline.
type syncAppHarness struct {
	t    *testing.T
	a    *app
	uiCh chan func()
	done chan struct{}
}

func newSyncAppHarness(t *testing.T, owner backend.Account, st *offline.Store, conn backend.Conn) *syncAppHarness {
	t.Helper()
	h := &syncAppHarness{
		t:    t,
		uiCh: make(chan func(), 128),
		done: make(chan struct{}),
	}
	go func() {
		defer close(h.done)
		for fn := range h.uiCh {
			fn()
		}
	}()
	a := newApp(&config{}, nil, func(fn func()) {
		h.uiCh <- fn
	})
	h.a = a
	h.do(func() {
		a.account = owner
		a.conn = conn
		a.off = &offlineState{store: st}
	})
	t.Cleanup(func() {
		h.do(func() {
			if a.stop != nil {
				a.stop()
			}
		})
		h.waitIdle()
		close(h.uiCh)
		<-h.done
	})
	return h
}

func (h *syncAppHarness) do(fn func()) {
	done := make(chan struct{})
	h.uiCh <- func() {
		fn()
		close(done)
	}
	<-done
}

func (h *syncAppHarness) waitIdle() {
	h.t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		var idle bool
		h.do(func() {
			idle = h.a.inflight.Load() == 0 && !h.a.offlineSyncing && !h.a.offlineSyncAgain
		})
		if idle {
			return
		}
		select {
		case <-deadline.C:
			h.t.Fatalf("timed out waiting for offline sync to become idle (inflight=%d)", h.a.inflight.Load())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestOfflineSyncConcurrentReconnectDedupAndCoalesce(t *testing.T) {
	owner := testSyncOwner()

	setupStore := func(t *testing.T) (*offline.Store, map[int]backend.MangaDetail) {
		t.Helper()
		st, err := offline.Open(t.TempDir(), owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		if err := st.PutManga(offline.Manga{
			ID:    1,
			Title: "并发去重作品",
			Chapters: []offline.Chapter{
				{ID: 1001, Order: 1, Name: "第 1 话"},
				{ID: 1002, Order: 2, Name: "第 2 话"},
				{ID: 1003, Order: 3, Name: "第 3 话"},
			},
		}, 1); err != nil {
			t.Fatal(err)
		}
		writeTestChapter(t, st, 1, 1001)
		if err := st.Record(offline.Progress{Chapter: 1001, Page: 5, Read: true, At: 100}, true); err != nil {
			t.Fatal(err)
		}
		if err := st.Record(offline.Progress{Chapter: 1002, Page: 2, Read: false, At: 101}, true); err != nil {
			t.Fatal(err)
		}
		details := map[int]backend.MangaDetail{
			1: {Chapters: []backend.Chapter{
				{ID: 1001, Pages: 6, Read: false, LastPage: 0},
				{ID: 1002, Pages: 6, Read: false, LastPage: 0},
				{ID: 1003, Pages: 6, Read: false, LastPage: 0},
			}},
		}
		return st, details
	}

	t.Run("OverlapAfterFirstSaveBeforeSettle", func(t *testing.T) {
		for _, failNew := range []bool{false, true} {
			name := "NewProgressSyncedByCoalescedRerun"
			if failNew {
				name = "NewProgressPreservedOnFailure"
			}
			t.Run(name, func(t *testing.T) {
				st, details := setupStore(t)
				enteredSecond := make(chan struct{}, 1)
				releaseSecond := make(chan struct{})
				var releaseOnce sync.Once
				release := func() { releaseOnce.Do(func() { close(releaseSecond) }) }
				t.Cleanup(release)

				saveErr := map[int]error{}
				if failNew {
					saveErr[1003] = errors.New("transient save error")
				}
				conn := &stubSyncConn{
					details: details,
					saveErr: saveErr,
					onSaveCtx: func(ctx context.Context, p backend.Progress) {
						if p.Chapter == 1002 {
							select {
							case enteredSecond <- struct{}{}:
							default:
							}
							select {
							case <-releaseSecond:
							case <-ctx.Done():
							}
						}
					},
				}

				h := newSyncAppHarness(t, owner, st, conn)
				h.do(h.a.syncOffline)

				// Wait until SaveProgress(1001) has returned and SaveProgress(1002) is blocked
				// inside round 1 (before SettleMany has run).
				select {
				case <-enteredSecond:
				case <-time.After(5 * time.Second):
					t.Fatal("timed out waiting for second SaveProgress barrier")
				}
				// Confirm sent p1001 was already settled before SaveProgress(1002) started.
				p1 := offline.Progress{Chapter: 1001, Page: 5, Read: true, At: 100}
				if st.Queued(p1) {
					t.Fatal("expected sent p1001 to be settled before next chapter save")
				}

				// Record a new progress item while round 1 is in flight and trigger a second syncOffline.
				pNew := offline.Progress{Chapter: 1003, Page: 4, Read: false, At: 200}
				if err := st.Record(pNew, true); err != nil {
					t.Fatal(err)
				}
				var coalesced bool
				h.do(func() {
					h.a.syncOffline()
					coalesced = h.a.offlineSyncAgain
				})
				if !coalesced {
					t.Fatal("expected overlapping syncOffline to coalesce via offlineSyncAgain")
				}

				release()
				h.waitIdle()

				h.a.offlineSyncMu.Lock()
				_, hasGuard := h.a.offlineSyncGuards[owner]
				guardCount := len(h.a.offlineSyncGuards)
				h.a.offlineSyncMu.Unlock()
				if hasGuard || guardCount != 0 {
					t.Fatalf("offlineSyncGuards not drained after coalesced sync: hasOwner=%v len=%d", hasGuard, guardCount)
				}

				// Verify old p1001 was sent strictly once.
				var count1001, count1002, count1003 int
				for _, p := range conn.savedProgress() {
					switch p.Chapter {
					case 1001:
						count1001++
					case 1002:
						count1002++
					case 1003:
						count1003++
					}
				}
				if count1001 != 1 {
					t.Fatalf("chapter 1001 SaveProgress count = %d, want 1", count1001)
				}
				if count1002 != 1 {
					t.Fatalf("chapter 1002 SaveProgress count = %d, want 1", count1002)
				}

				// Verify tracking was triggered strictly once for manga 1 (only chapter 1001 is Read: true).
				tracked := conn.trackedMangasCalls()
				if len(tracked) != 1 || !slices.Equal(tracked[0], []int{1}) {
					t.Fatalf("TrackedMangas calls = %v, want [[1]]", tracked)
				}

				if failNew {
					if count1003 != 0 {
						t.Fatalf("failed chapter 1003 SaveProgress count = %d, want 0", count1003)
					}
					if got := st.Pending(); !slices.Equal(got, []offline.Progress{pNew}) {
						t.Fatalf("Pending after failed new progress = %+v, want [%+v]", got, pNew)
					}
				} else {
					if count1003 != 1 {
						t.Fatalf("chapter 1003 SaveProgress count = %d, want 1", count1003)
					}
					if got := st.Pending(); len(got) != 0 {
						t.Fatalf("Pending after coalesced rerun = %+v, want empty", got)
					}
				}
			})
		}
	})

	t.Run("ResetSessionCancelAndReconnectNoDuplicateOrLeak", func(t *testing.T) {
		st, details := setupStore(t)
		enteredSecond := make(chan struct{}, 1)
		var blockSecond atomic.Bool
		blockSecond.Store(true)
		conn := &stubSyncConn{
			details: details,
			onSaveCtx: func(ctx context.Context, p backend.Progress) {
				if p.Chapter == 1002 && blockSecond.Load() {
					select {
					case enteredSecond <- struct{}{}:
					default:
					}
					<-ctx.Done()
				}
			},
		}

		h := newSyncAppHarness(t, owner, st, conn)
		h.do(h.a.syncOffline)

		select {
		case <-enteredSecond:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for round 1 SaveProgress(1002) barrier")
		}

		// Record a new progress entry, then resetSession (canceling round 1) and immediately
		// reconnect to the same account/store and trigger syncOffline again.
		pNew := offline.Progress{Chapter: 1003, Page: 3, Read: false, At: 250}
		if err := st.Record(pNew, true); err != nil {
			t.Fatal(err)
		}
		blockSecond.Store(false)
		h.do(func() {
			h.a.resetSession()
			h.a.account = owner
			h.a.conn = conn
			h.a.off = &offlineState{store: st}
			h.a.syncOffline()
		})
		h.waitIdle()

		var count1001, count1002, count1003 int
		for _, p := range conn.savedProgress() {
			switch p.Chapter {
			case 1001:
				count1001++
			case 1002:
				count1002++
			case 1003:
				count1003++
			}
		}
		if count1001 != 1 {
			t.Fatalf("chapter 1001 SaveProgress count across resetSession = %d, want 1", count1001)
		}
		if count1002 != 1 {
			t.Fatalf("chapter 1002 SaveProgress count across resetSession = %d, want 1", count1002)
		}
		if count1003 != 1 {
			t.Fatalf("chapter 1003 SaveProgress count across resetSession = %d, want 1", count1003)
		}
		if got := st.Pending(); len(got) != 0 {
			t.Fatalf("Pending after reconnect sync = %+v, want empty", got)
		}
		h.a.offlineSyncMu.Lock()
		_, hasOldOwner := h.a.offlineSyncGuards[owner]
		guardCount := len(h.a.offlineSyncGuards)
		h.a.offlineSyncMu.Unlock()
		if hasOldOwner || guardCount != 0 {
			t.Fatalf("offlineSyncGuards not drained after resetSession reconnect: hasOwner=%v len=%d", hasOldOwner, guardCount)
		}

		// Switch to a second account and verify old account remains cleaned up while new account
		// syncs and drains cleanly without leaving map entries behind.
		owner2 := backend.AccountOf(backend.Instance{Kind: backend.Shiki, ID: "sync-bench-instance"}, 2)
		st2, err := offline.Open(t.TempDir(), owner2, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		if err := st2.PutManga(offline.Manga{
			ID:       2,
			Title:    "切换账号作品",
			Chapters: []offline.Chapter{{ID: 2001, Order: 1, Name: "第 1 话"}},
		}, 1); err != nil {
			t.Fatal(err)
		}
		if err := st2.Record(offline.Progress{Chapter: 2001, Page: 2, Read: true, At: 300}, true); err != nil {
			t.Fatal(err)
		}
		enteredOwner2 := make(chan struct{}, 1)
		releaseOwner2 := make(chan struct{})
		var releaseOwner2Once sync.Once
		release2 := func() { releaseOwner2Once.Do(func() { close(releaseOwner2) }) }
		t.Cleanup(release2)
		conn2 := &stubSyncConn{
			details: map[int]backend.MangaDetail{
				2: {Chapters: []backend.Chapter{{ID: 2001, Pages: 4, Read: false, LastPage: 0}}},
			},
			onSaveCtx: func(ctx context.Context, p backend.Progress) {
				if p.Chapter == 2001 {
					select {
					case enteredOwner2 <- struct{}{}:
					default:
					}
					select {
					case <-releaseOwner2:
					case <-ctx.Done():
					}
				}
			},
		}
		h.do(func() {
			h.a.resetSession()
			h.a.account = owner2
			h.a.conn = conn2
			h.a.off = &offlineState{store: st2}
			h.a.syncOffline()
		})
		select {
		case <-enteredOwner2:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for owner2 SaveProgress barrier")
		}
		h.a.offlineSyncMu.Lock()
		_, hasOldDuringSwitch := h.a.offlineSyncGuards[owner]
		_, hasNewDuringSwitch := h.a.offlineSyncGuards[owner2]
		h.a.offlineSyncMu.Unlock()
		if hasOldDuringSwitch || !hasNewDuringSwitch {
			t.Fatalf("offlineSyncGuards during account switch: hasOld=%v hasNew=%v, want false/true", hasOldDuringSwitch, hasNewDuringSwitch)
		}
		release2()
		h.waitIdle()
		if got := st2.Pending(); len(got) != 0 {
			t.Fatalf("owner2 Pending after sync = %+v, want empty", got)
		}
		h.a.offlineSyncMu.Lock()
		guardCountAfterSwitch := len(h.a.offlineSyncGuards)
		h.a.offlineSyncMu.Unlock()
		if guardCountAfterSwitch != 0 {
			t.Fatalf("offlineSyncGuards not empty after account switch drain: len=%d", guardCountAfterSwitch)
		}
	})

	t.Run("NilSessionCtxFallsBackToBackground", func(t *testing.T) {
		st, details := setupStore(t)
		conn := &stubSyncConn{details: details}

		h := newSyncAppHarness(t, owner, st, conn)
		h.do(func() {
			h.a.sessionCtx = nil
			h.a.syncOffline()
		})
		h.waitIdle()

		var syncing, syncAgain bool
		h.do(func() {
			syncing = h.a.offlineSyncing
			syncAgain = h.a.offlineSyncAgain
		})
		if syncing || syncAgain {
			t.Fatalf("syncOffline with nil sessionCtx left flags dirty: syncing=%v syncAgain=%v", syncing, syncAgain)
		}
		h.a.offlineSyncMu.Lock()
		guardCount := len(h.a.offlineSyncGuards)
		h.a.offlineSyncMu.Unlock()
		if guardCount != 0 {
			t.Fatalf("offlineSyncGuards not drained for nil sessionCtx: len=%d", guardCount)
		}
		if got := conn.savedProgress(); len(got) != 2 {
			t.Fatalf("savedProgress with nil sessionCtx = %+v, want 2 entries", got)
		}
		if got := st.Pending(); len(got) != 0 {
			t.Fatalf("Pending after nil sessionCtx sync = %+v, want empty", got)
		}
	})
}

func TestOfflineSyncOnlineSaveSameChapterBeforeRoundEnds(t *testing.T) {
	owner := testSyncOwner()
	st, err := offline.Open(t.TempDir(), owner, "http://example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{
		ID:       1,
		Title:    "在线保存回归作品甲",
		Chapters: []offline.Chapter{{ID: 1001, Order: 1, Name: "第 1 话"}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{
		ID:       2,
		Title:    "在线保存回归作品乙",
		Chapters: []offline.Chapter{{ID: 2001, Order: 1, Name: "第 1 话"}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	writeTestChapter(t, st, 1, 1001)

	p1 := offline.Progress{Chapter: 1001, Page: 5, Read: true, At: 100}
	p2 := offline.Progress{Chapter: 2001, Page: 1, Read: false, At: 101}
	if err := st.Record(p1, true); err != nil {
		t.Fatal(err)
	}
	if err := st.Record(p2, true); err != nil {
		t.Fatal(err)
	}

	startedSave1001 := make(chan struct{}, 1)
	releaseDetail2 := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseDetail2) }) }
	t.Cleanup(release)

	conn := &stubSyncConn{
		details: map[int]backend.MangaDetail{
			1: {Chapters: []backend.Chapter{{ID: 1001, Pages: 6, Read: false, LastPage: 0}}},
			2: {Chapters: []backend.Chapter{{ID: 2001, Pages: 6, Read: true, LastPage: 6}}},
		},
		onDetailCtx: func(ctx context.Context, manga int) {
			if manga == 2 {
				select {
				case <-releaseDetail2:
				case <-ctx.Done():
				}
			}
		},
		onSaveCtx: func(_ context.Context, p backend.Progress) {
			if p.Chapter == 1001 {
				select {
				case startedSave1001 <- struct{}{}:
				default:
				}
			}
		},
	}

	h := newSyncAppHarness(t, owner, st, conn)
	var turn progressTurn
	h.do(func() {
		turn = h.a.progressLock()
		h.a.syncOffline()
	})

	// Wait until send(1001) enters SaveProgress while holding the write turn.
	select {
	case <-startedSave1001:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SaveProgress(1001) to start")
	}

	// Acquire the write turn right after send(1001) releases it, while MangaDetail(2)
	// is still blocked so the overall sync round has not finished.
	takeCtx, cancelTake := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelTake()
	if err := turn.take(takeCtx); err != nil {
		t.Fatalf("timed out waiting for send(1001) to release write turn: %v", err)
	}
	// p1 must already be settled before send released the write turn.
	if st.Queued(p1) {
		turn.release()
		t.Fatal("expected sent p1001 to be settled before send released write turn")
	}
	// Simulate the reader saving the same chapter online with Read: false.
	if err := st.Record(offline.Progress{Chapter: 1001, Page: 2, Read: false, At: 200}, false); err != nil {
		turn.release()
		t.Fatal(err)
	}
	turn.release()

	// Only manga 2's unsent entry should remain queued while MangaDetail(2) is blocked.
	if got := st.Pending(); !slices.Equal(got, []offline.Progress{p2}) {
		t.Fatalf("Pending before round ends = %+v, want [%+v]", got, p2)
	}

	release()
	h.waitIdle()

	// After the round completes (settling manga 2 via SettleMany), queue must be empty.
	if got := st.Pending(); len(got) != 0 {
		t.Fatalf("Pending after sync round = %+v, want empty", got)
	}

	// Simulate another device marking chapter 1001 unread on the server (detail still reports Read: false)
	// and triggering another syncOffline: no stale Read: true must be replayed.
	h.do(h.a.syncOffline)
	h.waitIdle()

	var count1001 int
	for _, p := range conn.savedProgress() {
		if p.Chapter == 1001 {
			count1001++
		}
	}
	if count1001 != 1 {
		t.Fatalf("chapter 1001 SaveProgress count after second sync = %d, want 1", count1001)
	}
}

func TestOfflineSyncSettleManyErrorLogged(t *testing.T) {
	owner := testSyncOwner()
	root := t.TempDir()
	st, err := offline.Open(root, owner, "http://example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutManga(offline.Manga{
		ID:       1,
		Title:    "结算失败作品",
		Chapters: []offline.Chapter{{ID: 1001, Order: 1, Name: "第 1 话"}},
	}, 1); err != nil {
		t.Fatal(err)
	}
	p := offline.Progress{Chapter: 1001, Page: 4, Read: true, At: 100}
	if err := st.Record(p, true); err != nil {
		t.Fatal(err)
	}

	// Block pending.json atomic replacement with a non-empty directory so SettleMany fails.
	pPath := filepath.Join(offline.Dir(root, owner), "pending.json")
	if err := os.Remove(pPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(pPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pPath, "block"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	prevOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prevOut) })

	conn := &stubSyncConn{
		details: map[int]backend.MangaDetail{
			1: {Chapters: []backend.Chapter{{ID: 1001, Pages: 5, Read: true, LastPage: 5}}},
		},
	}
	runOfflineSync(context.Background(), st, conn, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
		return 0, false
	})

	if !strings.Contains(logBuf.String(), "Could not settle offline progress") {
		t.Fatalf("expected SettleMany error log, got %q", logBuf.String())
	}
	if got := st.Pending(); !slices.Equal(got, []offline.Progress{p}) {
		t.Fatalf("Pending after failed SettleMany = %+v, want [%+v]", got, p)
	}
}

func TestOfflineSyncStreamingNotBlockedBySlowDetail(t *testing.T) {
	owner := testSyncOwner()

	setup := func(t *testing.T) (*offline.Store, map[int]backend.MangaDetail) {
		t.Helper()
		st, err := offline.Open(t.TempDir(), owner, "http://example.invalid")
		if err != nil {
			t.Fatal(err)
		}
		const numMangas = 5
		details := make(map[int]backend.MangaDetail, numMangas)
		for mID := 1; mID <= numMangas; mID++ {
			cID := mID*1000 + 1
			if err := st.PutManga(offline.Manga{
				ID:       mID,
				Title:    fmt.Sprintf("流式作品 %d", mID),
				Chapters: []offline.Chapter{{ID: cID, Order: 1, Name: "第 1 话"}},
			}, 1); err != nil {
				t.Fatal(err)
			}
			if err := st.Record(offline.Progress{Chapter: cID, Page: 2, Read: true, At: 100}, true); err != nil {
				t.Fatal(err)
			}
			details[mID] = backend.MangaDetail{
				Chapters: []backend.Chapter{{ID: cID, Pages: 4, Read: false, LastPage: 0}},
			}
		}
		return st, details
	}

	t.Run("FastMangasReplayWhileSlowDetailBlocked", func(t *testing.T) {
		st, details := setup(t)
		releaseSlow := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseSlow) }) }
		t.Cleanup(release)

		fastSaved := make(chan int, 5)
		conn := &stubSyncConn{
			details: details,
			onDetailCtx: func(ctx context.Context, manga int) {
				if manga == 1 {
					select {
					case <-releaseSlow:
					case <-ctx.Done():
					}
				}
			},
		}

		done := make(chan []int, 1)
		go func() {
			done <- runOfflineSync(context.Background(), st, conn, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
				u, err := conn.SaveProgress(context.Background(), backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
				if err != nil {
					return 0, false
				}
				_ = st.Settle(p)
				fastSaved <- u.Manga
				return u.Manga, w.Read
			})
		}()

		// All 4 fast mangas (2..5) must complete SaveProgress while manga 1 is still blocked.
		gotFast := make([]int, 0, 4)
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for len(gotFast) < 4 {
			select {
			case id := <-fastSaved:
				if id == 1 {
					t.Fatal("manga 1 completed before releaseSlow was closed")
				}
				gotFast = append(gotFast, id)
			case <-timeout.C:
				t.Fatalf("timed out waiting for fast mangas to replay while slow manga 1 is blocked (got %v)", gotFast)
			}
		}

		release()
		select {
		case finished := <-done:
			slices.Sort(finished)
			if !slices.Equal(finished, []int{1, 2, 3, 4, 5}) {
				t.Fatalf("finished = %v, want [1 2 3 4 5]", finished)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for runOfflineSync to finish after releasing slow detail")
		}
		if got := st.Pending(); len(got) != 0 {
			t.Fatalf("Pending after streaming sync = %+v, want empty", got)
		}
	})

	t.Run("CancelWhileSlowDetailBlockedSettlesFastAndPreservesSlow", func(t *testing.T) {
		st, details := setup(t)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		fastSaved := make(chan int, 5)
		conn := &stubSyncConn{
			details: details,
			onDetailCtx: func(ctx context.Context, manga int) {
				if manga == 1 {
					<-ctx.Done()
				}
			},
		}

		done := make(chan []int, 1)
		go func() {
			done <- runOfflineSync(ctx, st, conn, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
				u, err := conn.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
				if err != nil {
					return 0, false
				}
				_ = st.Settle(p)
				fastSaved <- u.Manga
				return u.Manga, w.Read
			})
		}()

		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for range 4 {
			select {
			case <-fastSaved:
			case <-timeout.C:
				t.Fatal("timed out waiting for fast mangas before cancel")
			}
		}

		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for runOfflineSync to exit after ctx cancel")
		}

		// Manga 1 was canceled before completing and must remain pending; mangas 2..5 were settled.
		want := []offline.Progress{{Chapter: 1001, Page: 2, Read: true, At: 100}}
		if got := st.Pending(); !slices.Equal(got, want) {
			t.Fatalf("Pending after cancel = %+v, want %+v", got, want)
		}
	})
}

func setupSyncBenchStore(
	b *testing.B,
	mangas, chapters, pendingCount, targetMangas int,
	replayRatio float64,
) (*offline.Store, map[int]backend.MangaDetail, []offline.Progress) {
	b.Helper()
	root := b.TempDir()
	owner := testSyncOwner()
	st, err := offline.Open(root, owner, "http://example.invalid")
	if err != nil {
		b.Fatal(err)
	}
	details := make(map[int]backend.MangaDetail, mangas)
	for mID := 1; mID <= mangas; mID++ {
		offChs := make([]offline.Chapter, chapters)
		srvChs := make([]backend.Chapter, chapters)
		for ci := range chapters {
			cID := mID*1000 + ci + 1
			offChs[ci] = offline.Chapter{ID: cID, Order: ci + 1, Name: fmt.Sprintf("第 %d 话", ci+1)}
			srvChs[ci] = backend.Chapter{ID: cID, Pages: 10, Read: true, LastPage: 10}
		}
		if err := st.PutManga(offline.Manga{
			ID:       mID,
			Title:    fmt.Sprintf("基准作品 %d", mID),
			Chapters: offChs,
		}, 1); err != nil {
			b.Fatal(err)
		}
		writeTestChapter(b, st, mID, mID*1000+1)
		details[mID] = backend.MangaDetail{Chapters: srvChs}
	}

	var queue []offline.Progress
	for pi := range pendingCount {
		mID := pi%targetMangas + 1
		ci := pi / targetMangas
		cID := mID*1000 + ci + 1
		needReplay := replayRatio > 0 && float64(pi%100) < replayRatio*100
		if needReplay {
			d := details[mID]
			d.Chapters[ci].Read = false
			d.Chapters[ci].LastPage = 0
			details[mID] = d
		}
		queue = append(queue, offline.Progress{Chapter: cID, Page: 5, Read: true, At: int64(1000 + pi)})
	}
	return st, details, queue
}

func BenchmarkOfflineSync(b *testing.B) {
	cases := []struct {
		name         string
		mangas       int
		chapters     int
		pending      int
		targetMangas int
		detailDelay  time.Duration
		saveDelay    time.Duration
		replayRatio  float64
	}{
		{name: "Empty_P0", mangas: 30, chapters: 50, pending: 0, targetMangas: 1},
		{name: "Single_P1", mangas: 30, chapters: 50, pending: 1, targetMangas: 1},
		{name: "TypicalLocal_M30_C50_P25_K5", mangas: 30, chapters: 50, pending: 25, targetMangas: 5},
		{name: "StressLocal_M100_C100_P200_K20", mangas: 100, chapters: 100, pending: 200, targetMangas: 20},
		{name: "RPC_5ms_Detail_K5_P25", mangas: 30, chapters: 50, pending: 25, targetMangas: 5, detailDelay: 5 * time.Millisecond},
		{name: "RPC_10ms_Detail_K5_P25", mangas: 30, chapters: 50, pending: 25, targetMangas: 5, detailDelay: 10 * time.Millisecond},
		{name: "RPC_5ms_Mixed50_K5_P25", mangas: 30, chapters: 50, pending: 25, targetMangas: 5, detailDelay: 5 * time.Millisecond, saveDelay: 5 * time.Millisecond, replayRatio: 0.5},
	}

	for _, tc := range cases {
		b.Run(tc.name+"/Baseline", func(b *testing.B) {
			st, details, queue := setupSyncBenchStore(b, tc.mangas, tc.chapters, tc.pending, tc.targetMangas, tc.replayRatio)
			conn := &stubSyncConn{details: details, detailDelay: tc.detailDelay, saveDelay: tc.saveDelay}
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if len(queue) > 0 {
					b.StopTimer()
					for _, p := range queue {
						if err := st.Record(p, true); err != nil {
							b.Fatal(err)
						}
					}
					b.StartTimer()
				}
				referenceRunOfflineSync(ctx, st, conn, func(p offline.Progress, w progress.Write) (int, bool) {
					u, err := conn.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
					if err != nil {
						return 0, false
					}
					_ = st.Settle(p)
					return u.Manga, w.Read
				})
			}
		})

		b.Run(tc.name+"/Optimized", func(b *testing.B) {
			st, details, queue := setupSyncBenchStore(b, tc.mangas, tc.chapters, tc.pending, tc.targetMangas, tc.replayRatio)
			conn := &stubSyncConn{details: details, detailDelay: tc.detailDelay, saveDelay: tc.saveDelay}
			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if len(queue) > 0 {
					b.StopTimer()
					for _, p := range queue {
						if err := st.Record(p, true); err != nil {
							b.Fatal(err)
						}
					}
					b.StartTimer()
				}
				runOfflineSync(ctx, st, conn, downloadCollection{}, func(p offline.Progress, w progress.Write) (int, bool) {
					u, err := conn.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
					if err != nil {
						return 0, false
					}
					_ = st.Settle(p)
					return u.Manga, w.Read
				})
			}
		})
	}
}
