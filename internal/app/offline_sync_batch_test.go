package app

import (
	"bytes"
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
	onSave          func(p backend.Progress)
	inFlightDetails atomic.Int32
	maxDetails      atomic.Int32

	mu    sync.Mutex
	saved []backend.Progress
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
		finOpt := runOfflineSync(context.Background(), stOpt, connOpt, func(p offline.Progress, w progress.Write) (int, bool, bool) {
			t.Fatal("unexpected send on empty queue")
			return 0, false, false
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
		finOpt := runOfflineSync(context.Background(), stOpt, connOpt, func(p offline.Progress, w progress.Write) (int, bool, bool) {
			u, err := connOpt.SaveProgress(context.Background(), backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
			if err != nil {
				return 0, false, false
			}
			return u.Manga, w.Read, true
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

			// Manga 4: orphan chapter 4001 (remove unsaved chapter 4001 via PutManga after queuing).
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
				{Chapter: 4001, Page: 1, At: 17},             // orphan (manga==0) -> settle
				{Chapter: 5001, Page: 2, At: 18},             // Suwayomi Pages==0, ChapterPages fails -> keep
				{Chapter: 5002, Page: 3, Read: true, At: 19}, // Suwayomi Pages==0, ChapterPages succeeds -> upload & settle
			} {
				if err := st.Record(p, true); err != nil {
					t.Fatal(err)
				}
			}

			// Drop unsaved 4001 from manga 4's manifest so MangaOf(4001) == 0.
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
		finOpt := runOfflineSync(context.Background(), stOpt, connOpt, func(p offline.Progress, w progress.Write) (int, bool, bool) {
			if !stOpt.Queued(p) {
				return 0, false, false
			}
			u, err := connOpt.SaveProgress(context.Background(), backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
			if err != nil {
				return 0, false, false
			}
			return u.Manga, w.Read, true
		})

		if !slices.Equal(finBase, finOpt) {
			t.Fatalf("finished mismatch: base=%v opt=%v", finBase, finOpt)
		}
		if !slices.Equal(connBase.savedProgress(), connOpt.savedProgress()) {
			t.Fatalf("saved writes mismatch: base=%+v opt=%+v", connBase.savedProgress(), connOpt.savedProgress())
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

		runOfflineSync(context.Background(), st, conn, func(p offline.Progress, w progress.Write) (int, bool, bool) {
			return 0, false, false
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

		runOfflineSync(ctx, st, conn, func(p offline.Progress, w progress.Write) (int, bool, bool) {
			t.Error("send must not run after context cancellation")
			return 0, false, false
		})

		if got := len(st.Pending()); got != numMangas {
			t.Fatalf("Pending after canceled sync = %d, want all %d preserved", got, numMangas)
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
				runOfflineSync(ctx, st, conn, func(p offline.Progress, w progress.Write) (int, bool, bool) {
					u, err := conn.SaveProgress(ctx, backend.Progress{Chapter: w.Chapter, Page: w.Page, Read: w.Read, At: p.At})
					if err != nil {
						return 0, false, false
					}
					return u.Manga, w.Read, true
				})
			}
		})
	}
}
