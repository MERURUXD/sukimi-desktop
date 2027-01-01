package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

type syntheticWorkConn struct {
	backend.Downloads
	backend.Books
	backend.Works

	works   map[int]backend.Work
	details map[int]backend.MangaDetail

	delay time.Duration

	mu       sync.Mutex
	workErr  map[int]error
	bookErr  map[int]error
	onEnter  func(ctx context.Context, kind string, id int)
	canceled atomic.Int64

	inflight    atomic.Int64
	maxInflight atomic.Int64
	calls       atomic.Int64
}

func (c *syntheticWorkConn) enter(ctx context.Context, kind string, id int) error {
	c.calls.Add(1)
	cur := c.inflight.Add(1)
	for {
		prev := c.maxInflight.Load()
		if cur <= prev || c.maxInflight.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer c.inflight.Add(-1)

	if c.onEnter != nil {
		c.onEnter(ctx, kind, id)
	}
	if c.delay > 0 {
		t := time.NewTimer(c.delay)
		select {
		case <-ctx.Done():
			t.Stop()
			c.canceled.Add(1)
			return ctx.Err()
		case <-t.C:
		}
	} else if err := ctx.Err(); err != nil {
		c.canceled.Add(1)
		return err
	}
	return nil
}

func (c *syntheticWorkConn) WorkForManga(ctx context.Context, mangaID int) (backend.Work, error) {
	if err := c.enter(ctx, "work", mangaID); err != nil {
		return backend.Work{}, err
	}
	if c.workErr != nil {
		if err, ok := c.workErr[mangaID]; ok {
			return backend.Work{}, err
		}
	}
	w, ok := c.works[mangaID]
	if !ok {
		return backend.Work{}, backend.ErrNotFound
	}
	return w, nil
}

func (c *syntheticWorkConn) MangaDetail(ctx context.Context, mangaID int, _ bool) (backend.MangaDetail, error) {
	if err := c.enter(ctx, "detail", mangaID); err != nil {
		return backend.MangaDetail{}, err
	}
	if c.bookErr != nil {
		if err, ok := c.bookErr[mangaID]; ok {
			return backend.MangaDetail{}, err
		}
	}
	d, ok := c.details[mangaID]
	if !ok {
		return backend.MangaDetail{}, backend.ErrNotFound
	}
	return d, nil
}

func newSyntheticWorkDataset(numWorks, sourcesPerWork int, delay time.Duration) (*syntheticWorkConn, []int, map[int]bool) {
	conn := &syntheticWorkConn{
		works:   make(map[int]backend.Work, numWorks),
		details: make(map[int]backend.MangaDetail, numWorks*sourcesPerWork),
		delay:   delay,
	}
	workIDs := make([]int, 0, numWorks)
	skip := make(map[int]bool)

	for w := range numWorks {
		baseManga := (w+1)*100 + 1
		members := make([]int, sourcesPerWork)
		for m := range sourcesPerWork {
			mid := baseManga + m
			members[m] = mid
			chapters := make([]backend.Chapter, 0, 8)
			// Vary chapter counts and read/downloaded/missing flags across synthetic sources.
			count := 6 + (m % 3)
			for ch := 1; ch <= count; ch++ {
				cid := mid*100 + ch
				c := backend.Chapter{
					ID:   cid,
					Name: fmt.Sprintf("第%d话", ch),
				}
				if ch == 1 && m == 0 {
					c.Read = true
					c.LastReadAt = int64(1000 + w)
				}
				if ch == 2 && m == sourcesPerWork-1 {
					c.Downloaded = true
				}
				if ch == 3 && m == 0 && sourcesPerWork > 1 {
					c.Missing = true
				}
				if ch == 4 && m == 0 && w%3 == 0 {
					skip[cid] = true
				}
				chapters = append(chapters, c)
			}
			conn.details[mid] = backend.MangaDetail{
				ID:       mid,
				Title:    fmt.Sprintf("虚构作品%d", w+1),
				Local:    sourcesPerWork > 1 && m == 0 && w%5 == 1,
				Chapters: chapters,
			}
		}
		workIDs = append(workIDs, baseManga)
		// Make every 7th work standalone (ErrNotFound from WorkForManga) when single-source or multi-work.
		if numWorks > 1 && w%7 == 6 {
			continue
		}
		conn.works[baseManga] = backend.Work{
			ID:             int64(w + 1),
			PrimaryMangaID: baseManga,
			MangaIDs:       members,
		}
	}
	return conn, workIDs, skip
}

// serialWorkUnreadReference is the serial baseline used to verify output equivalence.
func serialWorkUnreadReference(ctx context.Context, conn *syntheticWorkConn, works []int, skip map[int]bool, owners map[int]int) ([]int, error) {
	var out []int
	for _, manga := range works {
		w, err := conn.WorkForManga(ctx, manga)
		switch {
		case errors.Is(err, backend.ErrNotFound):
			w = backend.Work{PrimaryMangaID: manga, MangaIDs: []int{manga}}
		case err != nil:
			return nil, err
		}
		managed := make(map[int]bool)
		var sources []workch.Source
		chs := map[workch.Ref]backend.Chapter{}
		for _, id := range w.MangaIDs {
			d, err := conn.MangaDetail(ctx, id, false)
			if err != nil {
				return nil, err
			}
			if d.Local {
				managed[id] = true
			}
			src := workch.Source{Manga: id, Title: d.Title, Chapters: make([]workch.Chapter, len(d.Chapters))}
			for i, c := range d.Chapters {
				src.Chapters[i] = workch.Chapter{ID: c.ID, Name: c.Name, Scanlator: c.Scanlator, Missing: c.Missing}
				chs[workch.Ref{Manga: id, Chapter: c.ID}] = c
			}
			sources = append(sources, src)
		}
		u := workch.Unify(w.PrimaryMangaID, sources, nil)
		for ref, ch := range chs {
			if owners != nil {
				owners[ch.ID] = ref.Manga
			}
			if skip[ch.ID] {
				ch.Downloaded = true
			}
			if managed[ref.Manga] {
				ch.Missing = true
			}
			chs[ref] = ch
		}
		out = append(out, unreadVersions(u, chs, recentMember(chs, w.PrimaryMangaID))...)
	}
	return out, nil
}

func TestWorkUnreadEquivalence(t *testing.T) {
	cases := []struct {
		name           string
		numWorks       int
		sourcesPerWork int
	}{
		{"empty_0", 0, 0},
		{"single_1x1", 1, 1},
		{"multi_source_1x4", 1, 4},
		{"typical_20x3", 20, 3},
		{"stress_100x4", 100, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, works, skip := newSyntheticWorkDataset(tc.numWorks, tc.sourcesPerWork, 0)
			wantOwners := make(map[int]int)
			want, err := serialWorkUnreadReference(t.Context(), conn, works, skip, wantOwners)
			if err != nil {
				t.Fatalf("serial reference failed: %v", err)
			}
			gotOwners := make(map[int]int)
			got, err := workUnreadChapters(t.Context(), conn, works, skip, gotOwners)
			if err != nil {
				t.Fatalf("workUnreadChapters failed: %v", err)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("chapters mismatch: got %v, want %v", got, want)
			}
			if !maps.Equal(gotOwners, wantOwners) {
				t.Fatalf("owners mismatch: got %d entries, want %d entries", len(gotOwners), len(wantOwners))
			}
		})
	}
}

func TestWorkUnreadBoundedReadAhead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, works, skip := newSyntheticWorkDataset(40, 1, 0)
		wantOwners := make(map[int]int)
		want, err := serialWorkUnreadReference(t.Context(), conn, works, skip, wantOwners)
		if err != nil {
			t.Fatal(err)
		}
		held := make(chan struct{})
		var started atomic.Int32
		conn.onEnter = func(ctx context.Context, kind string, id int) {
			if kind == "detail" {
				started.Add(1)
				if id == works[0] {
					<-held
				}
			}
		}
		owners := make(map[int]int)
		var got []int
		go func() {
			got, err = workUnreadChapters(t.Context(), conn, works, skip, owners)
		}()
		synctest.Wait()
		if n := started.Load(); n < 2 || n > 16 {
			t.Errorf("started %d details while the first was blocked, want 2..16", n)
		}
		close(held)
		synctest.Wait()
		if err != nil || !slices.Equal(got, want) || !maps.Equal(owners, wantOwners) {
			t.Fatalf("late first result changed chapter order or owners: %v", err)
		}
	})
}

func TestWorkUnreadCanceledBeforeLookup(t *testing.T) {
	conn, works, _ := newSyntheticWorkDataset(1, 1, 0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := workUnreadChapters(ctx, conn, works, nil, nil); !errors.Is(err, context.Canceled) || conn.calls.Load() != 0 {
		t.Fatalf("already canceled lookup: got %v and %d calls, want canceled without a request", err, conn.calls.Load())
	}
}

func TestWorkUnreadCancellationDuringLastRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := runWorkBounded(ctx, 1, workFetchConcurrency, func(context.Context, int) error {
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("last request returned success after cancellation: %v", err)
	}
}

func TestWorkUnreadConcurrencyBound(t *testing.T) {
	t.Run("single_1x1_stays_serial", func(t *testing.T) {
		conn, works, skip := newSyntheticWorkDataset(1, 1, 2*time.Millisecond)
		if _, err := workUnreadChapters(t.Context(), conn, works, skip, nil); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := conn.maxInflight.Load(); got != 1 {
			t.Fatalf("1x1 max_inflight = %d; want 1", got)
		}
	})

	t.Run("batch_20x3_parallel_and_bounded", func(t *testing.T) {
		conn, works, skip := newSyntheticWorkDataset(20, 3, 2*time.Millisecond)
		if _, err := workUnreadChapters(t.Context(), conn, works, skip, nil); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got := conn.maxInflight.Load()
		if got < 2 {
			t.Fatalf("batch 20x3 max_inflight = %d; want concurrent execution (>= 2)", got)
		}
		if got > 6 {
			t.Fatalf("batch 20x3 max_inflight = %d; want <= 6", got)
		}
	})
}

func TestUnifyMembersConcurrencyBound(t *testing.T) {
	conn, works, _ := newSyntheticWorkDataset(1, 8, 2*time.Millisecond)
	w := conn.works[works[0]]
	if _, _, err := unifyMembers(t.Context(), conn, w.PrimaryMangaID, w.MangaIDs); err != nil {
		t.Fatalf("unifyMembers failed: %v", err)
	}
	got := conn.maxInflight.Load()
	if got < 2 {
		t.Fatalf("unifyMembers 8 sources max_inflight = %d; want >= 2", got)
	}
	if got > 6 {
		t.Fatalf("unifyMembers 8 sources max_inflight = %d; want <= 6", got)
	}
}

func TestWorkUnreadErrNotFoundFallback(t *testing.T) {
	conn, works, skip := newSyntheticWorkDataset(10, 3, 1*time.Millisecond)
	// Remove several works so WorkForManga returns backend.ErrNotFound.
	delete(conn.works, works[1])
	delete(conn.works, works[4])
	delete(conn.works, works[8])

	want, err := serialWorkUnreadReference(t.Context(), conn, works, skip, nil)
	if err != nil {
		t.Fatalf("serial reference failed: %v", err)
	}
	conn.canceled.Store(0)
	got, err := workUnreadChapters(t.Context(), conn, works, skip, nil)
	if err != nil {
		t.Fatalf("workUnreadChapters failed on ErrNotFound fallback: %v", err)
	}
	if conn.canceled.Load() != 0 {
		t.Fatalf("ErrNotFound triggered %d cancellations; want 0", conn.canceled.Load())
	}
	if !slices.Equal(got, want) {
		t.Fatalf("chapters mismatch with ErrNotFound fallback: got %v, want %v", got, want)
	}
}

func TestWorkUnreadCancelsOnError(t *testing.T) {
	boom := errors.New("synthetic backend failure")

	t.Run("work_lookup_error", func(t *testing.T) {
		conn, works, _ := newSyntheticWorkDataset(12, 3, 0)
		conn.workErr = map[int]error{works[1]: boom}
		// Keep sibling work lookups alive until context cancels (or short safety timeout) to verify cancellation.
		started := make(chan struct{}, 12)
		conn.onEnter = func(ctx context.Context, kind string, id int) {
			if kind != "work" {
				return
			}
			started <- struct{}{}
			if id == works[1] {
				// Wait briefly so at least one sibling is in-flight before failing.
				select {
				case <-time.After(5 * time.Millisecond):
				case <-ctx.Done():
				}
				return
			}
			select {
			case <-ctx.Done():
				conn.canceled.Add(1)
			case <-time.After(200 * time.Millisecond):
			}
		}

		_, err := workUnreadChapters(t.Context(), conn, works, nil, nil)
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v; want %v (must not be masked by context.Canceled)", err, boom)
		}
		if conn.canceled.Load() == 0 {
			t.Fatalf("expected in-flight sibling WorkForManga calls to observe cancellation")
		}
	})

	t.Run("manga_detail_error", func(t *testing.T) {
		conn, works, _ := newSyntheticWorkDataset(6, 4, 0)
		failManga := conn.works[works[1]].MangaIDs[1]
		conn.bookErr = map[int]error{failManga: boom}
		conn.onEnter = func(ctx context.Context, kind string, id int) {
			if kind != "detail" {
				return
			}
			if id == failManga {
				select {
				case <-time.After(5 * time.Millisecond):
				case <-ctx.Done():
				}
				return
			}
			select {
			case <-ctx.Done():
				conn.canceled.Add(1)
			case <-time.After(200 * time.Millisecond):
			}
		}

		_, err := workUnreadChapters(t.Context(), conn, works, nil, nil)
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v; want %v (must not be masked by context.Canceled)", err, boom)
		}
		if conn.canceled.Load() == 0 {
			t.Fatalf("expected in-flight sibling MangaDetail calls to observe cancellation")
		}
	})
}

func TestUnifyMembersCancelsOnError(t *testing.T) {
	boom := errors.New("synthetic detail failure")
	conn, works, _ := newSyntheticWorkDataset(1, 6, 0)
	w := conn.works[works[0]]
	failManga := w.MangaIDs[1]
	conn.bookErr = map[int]error{failManga: boom}
	conn.onEnter = func(ctx context.Context, kind string, id int) {
		if id == failManga {
			select {
			case <-time.After(5 * time.Millisecond):
			case <-ctx.Done():
			}
			return
		}
		select {
		case <-ctx.Done():
			conn.canceled.Add(1)
		case <-time.After(200 * time.Millisecond):
		}
	}

	_, _, err := unifyMembers(t.Context(), conn, w.PrimaryMangaID, w.MangaIDs)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v; want %v (must not be masked by context.Canceled)", err, boom)
	}
	if conn.canceled.Load() == 0 {
		t.Fatalf("expected in-flight sibling MangaDetail calls to observe cancellation")
	}
}

func BenchmarkWorkUnreadChapters(b *testing.B) {
	cases := []struct {
		name           string
		numWorks       int
		sourcesPerWork int
		delay          time.Duration
	}{
		{"empty_0_0ms", 0, 0, 0},
		{"single_1x1_0ms", 1, 1, 0},
		{"single_1x4_0ms", 1, 4, 0},
		{"single_1x4_5ms", 1, 4, 5 * time.Millisecond},
		{"typical_20x3_5ms", 20, 3, 5 * time.Millisecond},
		{"stress_100x4_5ms", 100, 4, 5 * time.Millisecond},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			conn, works, skip := newSyntheticWorkDataset(tc.numWorks, tc.sourcesPerWork, tc.delay)
			ctx := b.Context()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, err := workUnreadChapters(ctx, conn, works, skip, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkUnifyMembers(b *testing.B) {
	cases := []struct {
		name    string
		sources int
		delay   time.Duration
	}{
		{"single_1_0ms", 1, 0},
		{"multi_4_0ms", 4, 0},
		{"multi_4_5ms", 4, 5 * time.Millisecond},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			conn, works, _ := newSyntheticWorkDataset(1, tc.sources, tc.delay)
			w := conn.works[works[0]]
			ctx := b.Context()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, _, err := unifyMembers(ctx, conn, w.PrimaryMangaID, w.MangaIDs); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
