package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

func TestFetchReadingSamplesEquivalence(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		conn := &fakeReadTimeConn{}
		got, err := fetchReadingSamples(context.Background(), conn, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != nil {
			t.Fatalf("got %v, want nil", got)
		}
		if conn.samplesCalls.Load() != 0 {
			t.Fatalf("calls = %d, want 0", conn.samplesCalls.Load())
		}
	})

	t.Run("single batch", func(t *testing.T) {
		ids := make([]int, 50)
		for i := range ids {
			ids[i] = i + 1
		}
		conn := &fakeReadTimeConn{
			samplesFn: func(_ context.Context, batch []int) ([]backend.ReadingSample, error) {
				out := make([]backend.ReadingSample, len(batch))
				for i, id := range batch {
					out[i] = backend.ReadingSample{Manga: id, Session: fmt.Sprintf("p-%d", id), Active: time.Minute, Pages: 10, PageCount: 20}
				}
				return out, nil
			},
		}
		got, err := fetchReadingSamples(context.Background(), conn, ids)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if conn.samplesCalls.Load() != 1 {
			t.Fatalf("calls = %d, want 1", conn.samplesCalls.Load())
		}
		if len(got) != len(ids) {
			t.Fatalf("len(got) = %d, want %d", len(got), len(ids))
		}
		for i, id := range ids {
			if got[i].Manga != id {
				t.Fatalf("got[%d].Manga = %d, want %d", i, got[i].Manga, id)
			}
		}
	})

	t.Run("multi batch preserves order and runs concurrently", func(t *testing.T) {
		ids := make([]int, 650)
		for i := range ids {
			ids[i] = i + 1
		}
		var inFlight atomic.Int32
		var maxInFlight atomic.Int32
		conn := &fakeReadTimeConn{
			samplesFn: func(_ context.Context, batch []int) ([]backend.ReadingSample, error) {
				cur := inFlight.Add(1)
				for {
					prev := maxInFlight.Load()
					if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				// Make earlier batches slower so out-of-order completion exercises order preservation.
				delay := 15 * time.Millisecond
				if len(batch) < readTimeBatchSize {
					delay = 2 * time.Millisecond
				}
				time.Sleep(delay)
				inFlight.Add(-1)

				out := make([]backend.ReadingSample, len(batch))
				for i, id := range batch {
					out[i] = backend.ReadingSample{Manga: id, Session: fmt.Sprintf("p-%d", id), Active: time.Minute, Pages: 10, PageCount: 20}
				}
				return out, nil
			},
		}
		got, err := fetchReadingSamples(context.Background(), conn, ids)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != len(ids) {
			t.Fatalf("len(got) = %d, want %d", len(got), len(ids))
		}
		for i, id := range ids {
			if got[i].Manga != id {
				t.Fatalf("got[%d].Manga = %d, want %d", i, got[i].Manga, id)
			}
		}
		if maxInFlight.Load() < 2 {
			t.Fatalf("max concurrent batches = %d, want >= 2", maxInFlight.Load())
		}
	})

	t.Run("multi batch error cancels siblings and returns first error", func(t *testing.T) {
		ids := make([]int, 800)
		for i := range ids {
			ids[i] = i + 1
		}
		boom := errors.New("batch boom")
		var canceled atomic.Bool
		conn := &fakeReadTimeConn{
			samplesFn: func(ctx context.Context, batch []int) ([]backend.ReadingSample, error) {
				if batch[0] == 1 {
					time.Sleep(5 * time.Millisecond)
					return nil, boom
				}
				select {
				case <-ctx.Done():
					canceled.Store(true)
					return nil, ctx.Err()
				case <-time.After(2 * time.Second):
					return nil, nil
				}
			},
		}
		got, err := fetchReadingSamples(context.Background(), conn, ids)
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
		if got != nil {
			t.Fatalf("got = %v, want nil", got)
		}
		if !canceled.Load() {
			t.Fatal("expected sibling batches to observe context cancellation after error")
		}
	})

	t.Run("parent context canceled before multi batch", func(t *testing.T) {
		ids := make([]int, 450)
		for i := range ids {
			ids[i] = i + 1
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		conn := &fakeReadTimeConn{
			samplesFn: func(ctx context.Context, _ []int) ([]backend.ReadingSample, error) {
				return nil, ctx.Err()
			},
		}
		got, err := fetchReadingSamples(ctx, conn, ids)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if got != nil {
			t.Fatalf("got = %v, want nil", got)
		}
	})
}

func TestLoadReadTimeFullAndDeltaEquivalence(t *testing.T) {
	t.Run("full and delta produce identical estimates to direct index", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()

		for i := 1; i <= 20; i++ {
			a.mangas = append(a.mangas, &manga{id: i, unread: 2, total: 10})
		}

		baseSamples := append(
			sampleBatch(1, readspeed.Paged, 30*time.Second, 20),
			sampleBatch(2, readspeed.Paged, 20*time.Second, 16)...,
		)
		deltaSamples := sampleBatch(999, readspeed.Paged, 12*time.Second, 24)

		a.conn = &fakeReadTimeConn{
			samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
				if slices.Contains(ids, 999) {
					return deltaSamples, nil
				}
				return baseSamples, nil
			},
		}

		a.ensureReadTime()
		waitPosted(t, posted)()

		if a.readTime.state != readTimeReady {
			t.Fatalf("state = %v, want readTimeReady", a.readTime.state)
		}
		if d, ok := a.workEstimatedDuration(1); !ok || d != 2*20*30*time.Second {
			t.Fatalf("work 1 = (%v, %v), want (20m, true)", d, ok)
		}

		// Delta load for non-library manga 999.
		a.ensureReadTime(999)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeReady {
			t.Fatalf("state after delta = %v, want readTimeReady", a.readTime.state)
		}
		wantMerged := readspeed.NewIndex(convertSamples(append(slices.Clone(baseSamples), deltaSamples...)))
		wantSnap := wantMerged.NewWorkSnapshot([]int{999}, readspeed.Paged)
		gotSnap, ok := a.readTimeSnapshot([]int{999}, readspeed.Paged)
		if !ok || gotSnap.Pace.PerPage != wantSnap.Pace.PerPage || gotSnap.Typical != wantSnap.Typical {
			t.Fatalf("delta snapshot = (%+v, %v), want (%+v, true)", gotSnap, ok, wantSnap)
		}
		if _, ok := a.readTime.sampled[999]; !ok {
			t.Fatal("expected manga 999 to be recorded in sampled set")
		}
	})

	t.Run("overlapping delta loads supersede safely without race", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()

		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}
		firstDeltaEntered := make(chan struct{})
		releaseFirstDelta := make(chan struct{})
		var deltaCall atomic.Int32

		a.conn = &fakeReadTimeConn{
			samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
				if slices.Contains(ids, 1) {
					return sampleBatch(1, readspeed.Paged, 30*time.Second, 20), nil
				}
				n := deltaCall.Add(1)
				if n == 1 {
					close(firstDeltaEntered)
					<-releaseFirstDelta
					return sampleBatch(1001, readspeed.Paged, 50*time.Second, 10), nil
				}
				return append(
					sampleBatch(1001, readspeed.Paged, 15*time.Second, 10),
					sampleBatch(1002, readspeed.Paged, 18*time.Second, 12)...,
				), nil
			},
		}

		a.ensureReadTime()
		waitPosted(t, posted)()

		// Trigger first delta for 1001, then supersede with 1002 before first completes.
		a.ensureReadTime(1001)
		<-firstDeltaEntered
		a.ensureReadTime(1002)

		cb2 := waitPosted(t, posted)
		cb2()
		close(releaseFirstDelta)
		cb1 := waitPosted(t, posted)
		cb1()

		if a.readTime.state != readTimeReady {
			t.Fatalf("state = %v, want readTimeReady", a.readTime.state)
		}
		if snap, ok := a.readTimeSnapshot([]int{1001}, readspeed.Paged); !ok || snap.Pace.PerPage != 15*time.Second {
			t.Fatalf("superseded delta overwrote newer result: got (%+v, %v), want 15s/page", snap, ok)
		}
		if snap, ok := a.readTimeSnapshot([]int{1002}, readspeed.Paged); !ok || snap.Pace.PerPage != 18*time.Second {
			t.Fatalf("second delta missing manga 1002: got (%+v, %v), want 18s/page", snap, ok)
		}
	})

	t.Run("delta cancel preserves baseline and marks stale", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()

		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}
		a.conn = &fakeReadTimeConn{
			samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
				if slices.Contains(ids, 2001) {
					return nil, context.Canceled
				}
				return sampleBatch(1, readspeed.Paged, 30*time.Second, 20), nil
			},
		}

		a.ensureReadTime()
		waitPosted(t, posted)()

		a.ensureReadTime(2001)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeReady || !a.readTime.stale {
			t.Fatalf("after delta cancel: state=%v stale=%v, want ready/true", a.readTime.state, a.readTime.stale)
		}
		if d, ok := a.workEstimatedDuration(1); !ok || d != 20*30*time.Second {
			t.Fatalf("baseline work 1 after delta cancel = (%v, %v), want (10m, true)", d, ok)
		}
	})
}

func buildSyntheticMultiSourceDetail(chaptersPerSource int, duplicateID bool) *detail {
	ch1 := make([]chapter, chaptersPerSource)
	ch2 := make([]chapter, chaptersPerSource)
	wch1 := make([]workch.Chapter, chaptersPerSource)
	wch2 := make([]workch.Chapter, chaptersPerSource)
	for i := range chaptersPerSource {
		id1 := 10000 + i
		id2 := 20000 + i
		name := fmt.Sprintf("第 %d 话", i+1)
		ch1[i] = chapter{id: id1, name: name, pages: 20, lastPage: i % 5, read: i < chaptersPerSource/2}
		ch2[i] = chapter{id: id2, name: name, pages: 22, lastPage: i % 4, read: i < chaptersPerSource/3}
		wch1[i] = workch.Chapter{ID: id1, Name: name}
		wch2[i] = workch.Chapter{ID: id2, Name: name}
	}
	if duplicateID && chaptersPerSource >= 2 {
		// Append a duplicate chapter ID with different pages at the end of source 1;
		// first-occurrence lookup must still pick index 0 (pages=20).
		ch1 = append(ch1, chapter{id: ch1[0].id, name: ch1[0].name, pages: 999, lastPage: 99, read: true})
	}
	m1 := &detail{m: &manga{id: 10, total: len(ch1)}, chapters: ch1}
	m2 := &detail{m: &manga{id: 20, total: len(ch2)}, chapters: ch2}
	u := workch.Unify(10, []workch.Source{
		{Manga: 10, Chapters: wch1},
		{Manga: 20, Chapters: wch2},
	}, nil)
	m1.work = &workDetail{
		work:   backend.Work{ID: 1, MangaIDs: []int{10, 20}},
		others: map[int]*detail{20: m2},
		base:   chapterBase{unified: u},
	}
	return m1
}

func TestDetailWorkInputEquivalence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		chapters int
		dup      bool
	}{
		{name: "small linear <= 32", chapters: 20, dup: true},
		{name: "boundary 32", chapters: 32, dup: false},
		{name: "large indexed > 32", chapters: 100, dup: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := buildSyntheticMultiSourceDetail(tc.chapters, tc.dup)
			in, ok := detailWorkInput(d, readspeed.Paged)
			if !ok {
				t.Fatal("detailWorkInput returned ok=false, want true")
			}
			if in.Mode != readspeed.Paged {
				t.Fatalf("mode = %q, want %q", in.Mode, readspeed.Paged)
			}
			if !slices.Equal(in.MangaIDs, []int{10, 20}) {
				t.Fatalf("MangaIDs = %v, want [10 20]", in.MangaIDs)
			}
			if in.Unified == nil || len(in.ByRef) != tc.chapters*2 {
				t.Fatalf("len(ByRef) = %d, want %d", len(in.ByRef), tc.chapters*2)
			}
			firstRef := workch.Ref{Manga: 10, Chapter: 10000}
			gotFirst, exists := in.ByRef[firstRef]
			if !exists || gotFirst.Pages != 20 {
				t.Fatalf("first chapter ref = (%+v, %v), want pages=20 (first occurrence)", gotFirst, exists)
			}
		})
	}

	t.Run("missing chapter returns false", func(t *testing.T) {
		d := buildSyntheticMultiSourceDetail(50, false)
		d.work.others[20].chapters = d.work.others[20].chapters[:40]
		if _, ok := detailWorkInput(d, readspeed.Paged); ok {
			t.Fatal("expected ok=false when a referenced chapter is missing")
		}
	})

	t.Run("unavailable member returns false", func(t *testing.T) {
		d := buildSyntheticMultiSourceDetail(50, false)
		d.work.others[20].loading = true
		if _, ok := detailWorkInput(d, readspeed.Paged); ok {
			t.Fatal("expected ok=false when a member detail is loading")
		}
	})
}

func makeSyntheticSamples(n int) []backend.ReadingSample {
	out := make([]backend.ReadingSample, n)
	for i := range n {
		mode := readspeed.Paged
		if i%5 == 0 {
			mode = readspeed.Strip
		}
		out[i] = backend.ReadingSample{
			Manga:     (i % 200) + 1,
			Session:   fmt.Sprintf("%s-%d", mode, i),
			Active:    time.Duration(15+(i%20)) * time.Second * 10,
			Pages:     10,
			PageCount: 16 + (i % 12),
		}
	}
	return out
}

func BenchmarkFetchReadingSamples(b *testing.B) {
	for _, n := range []int{0, 50, 800, 2400} {
		b.Run(fmt.Sprintf("ids_%d", n), func(b *testing.B) {
			ids := make([]int, n)
			for i := range ids {
				ids[i] = i + 1
			}
			// Pre-build synthetic batch payloads keyed by batch start ID to isolate fetch/merge cost.
			var payloadMu sync.Mutex
			payloadCache := map[int][]backend.ReadingSample{}
			conn := &fakeReadTimeConn{
				samplesFn: func(ctx context.Context, batch []int) ([]backend.ReadingSample, error) {
					// Simulate modest network RTT per RPC.
					timer := time.NewTimer(2 * time.Millisecond)
					select {
					case <-ctx.Done():
						timer.Stop()
						return nil, ctx.Err()
					case <-timer.C:
					}
					key := batch[0]
					payloadMu.Lock()
					p, ok := payloadCache[key]
					if !ok {
						p = make([]backend.ReadingSample, len(batch)*4)
						for i := range p {
							p[i] = backend.ReadingSample{
								Manga:     batch[i%len(batch)],
								Session:   fmt.Sprintf("p-%d-%d", key, i),
								Active:    200 * time.Second,
								Pages:     10,
								PageCount: 20,
							}
						}
						payloadCache[key] = p
					}
					payloadMu.Unlock()
					return p, nil
				},
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				got, err := fetchReadingSamples(context.Background(), conn, ids)
				if err != nil {
					b.Fatal(err)
				}
				if len(got) != n*4 {
					b.Fatalf("len(got) = %d, want %d", len(got), n*4)
				}
			}
		})
	}
}

func BenchmarkLoadReadTimeUIBlock(b *testing.B) {
	for _, n := range []int{4000, 20000} {
		samples := makeSyntheticSamples(n)
		b.Run(fmt.Sprintf("full_%d", n), func(b *testing.B) {
			a, posted := newReadTimeTestApp()
			defer a.stop()
			a.mangas = make([]*manga, 200)
			for i := range a.mangas {
				a.mangas[i] = &manga{id: i + 1, unread: 2, total: 10}
			}
			a.conn = &fakeReadTimeConn{
				samplesFn: func(context.Context, []int) ([]backend.ReadingSample, error) {
					return samples, nil
				},
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				a.resetReadTime()
				a.loadReadTime()
				cb := <-posted
				b.StartTimer()
				cb()
			}
		})

		b.Run(fmt.Sprintf("delta_%d", n), func(b *testing.B) {
			a, posted := newReadTimeTestApp()
			defer a.stop()
			a.mangas = make([]*manga, 200)
			for i := range a.mangas {
				a.mangas[i] = &manga{id: i + 1, unread: 2, total: 10}
			}
			delta := sampleBatch(9999, readspeed.Paged, 18*time.Second, 20)
			a.conn = &fakeReadTimeConn{
				samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
					if slices.Contains(ids, 9999) {
						return delta, nil
					}
					return samples, nil
				},
			}
			a.loadReadTime()
			(<-posted)()
			baseSamples := slices.Clone(a.readTime.samples)
			baseIndex := a.readTime.index
			baseSampled := idSet(func() []int {
				ids := make([]int, 200)
				for i := range ids {
					ids[i] = i + 1
				}
				return ids
			}())

			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				a.readTime.state = readTimeReady
				a.readTime.stale = false
				a.readTime.samples = baseSamples
				a.readTime.index = baseIndex
				a.readTime.sampled = make(map[int]struct{}, len(baseSampled))
				for k := range baseSampled {
					a.readTime.sampled[k] = struct{}{}
				}
				a.loadReadTime(9999)
				cb := <-posted
				b.StartTimer()
				cb()
			}
		})
	}
}

func BenchmarkDetailWorkInput(b *testing.B) {
	for _, n := range []int{20, 300, 1500} {
		b.Run(fmt.Sprintf("chapters_%d", n), func(b *testing.B) {
			d := buildSyntheticMultiSourceDetail(n, false)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				in, ok := detailWorkInput(d, readspeed.Paged)
				if !ok || len(in.ByRef) != n*2 {
					b.Fatalf("unexpected result: ok=%v len=%d", ok, len(in.ByRef))
				}
			}
		})
	}
}
