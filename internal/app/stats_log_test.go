package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
)

type statsLogStubConn struct {
	backend.Conn
	sessions []backend.ReadingEntry
	history  []backend.Read
	pageRTT  time.Duration

	onReadingLog func(ctx context.Context, q backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error)
	onHistory    func(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error)
}

func (c *statsLogStubConn) ReadingLog(ctx context.Context, q backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
	if c.onReadingLog != nil {
		return c.onReadingLog(ctx, q)
	}
	if err := sleepCtx(ctx, c.pageRTT); err != nil {
		return backend.Page[backend.ReadingEntry]{}, err
	}
	return slicePage(c.sessions, q.Cursor, q.Limit), nil
}

func (c *statsLogStubConn) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	if c.onHistory != nil {
		return c.onHistory(ctx, q)
	}
	if err := sleepCtx(ctx, c.pageRTT); err != nil {
		return backend.Page[backend.Read]{}, err
	}
	return slicePage(c.history, q.Cursor, q.Limit), nil
}

type statsUntimedStubConn struct {
	backend.Conn
	history []backend.Read
}

func (c *statsUntimedStubConn) History(ctx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
	if err := ctx.Err(); err != nil {
		return backend.Page[backend.Read]{}, err
	}
	return slicePage(c.history, q.Cursor, q.Limit), nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func slicePage[T any](all []T, cursor string, limit int) backend.Page[T] {
	start := 0
	if cursor != "" {
		if n, err := strconv.Atoi(cursor); err == nil && n >= 0 {
			start = n
		}
	}
	if start >= len(all) {
		return backend.Page[T]{Total: len(all)}
	}
	if limit <= 0 {
		limit = len(all)
	}
	end := min(start+limit, len(all))
	next := ""
	if end < len(all) {
		next = strconv.Itoa(end)
	}
	return backend.Page[T]{Items: all[start:end], Next: next, Total: len(all)}
}

func syntheticStatsData(sessionsN, readsN int, base time.Time) ([]backend.ReadingEntry, []backend.Read, []statsRead) {
	entries := make([]backend.ReadingEntry, sessionsN)
	for i := range sessionsN {
		mangaID := (i % 40) + 1
		chID := mangaID*1000 + (i % 120) + 1
		start := base.Add(-time.Duration(i+1) * 17 * time.Minute)
		var completed time.Time
		if i%3 != 0 {
			completed = start.Add(6 * time.Minute)
		}
		entries[i] = backend.ReadingEntry{
			Manga:     mangaID,
			Chapter:   chID,
			Started:   start,
			Active:    time.Duration((i%15)+1) * time.Minute,
			Completed: completed,
		}
	}
	reads := make([]backend.Read, readsN)
	expected := make([]statsRead, 0, readsN)
	for i := range readsN {
		mangaID := (i % 60) + 1
		at := base.Add(-time.Duration(i+1) * 23 * time.Minute).Unix()
		hidden := int64(0)
		if i%19 == 0 {
			hidden = at + 10
		}
		readDone := i%4 != 0
		chName := "Ch " + strconv.Itoa((i%120)+1)
		title := "Work " + strconv.Itoa(mangaID)
		cover := "/cover/" + strconv.Itoa(mangaID)
		src := strconv.Itoa((mangaID % 5) + 1)
		reads[i] = backend.Read{
			Manga: backend.Manga{
				ID:       mangaID,
				Title:    title,
				Cover:    cover,
				SourceID: src,
			},
			Chapter: backend.Chapter{
				ID:         mangaID*1000 + (i % 120) + 1,
				Name:       chName,
				LastReadAt: at,
				HiddenAt:   hidden,
				Read:       readDone,
			},
		}
		if hidden == 0 {
			expected = append(expected, statsRead{
				manga:   mangaID,
				title:   title,
				cover:   cover,
				source:  src,
				chapter: chName,
				at:      at,
				read:    readDone,
			})
		}
	}
	return entries, reads, expected
}

func runPosted(t testing.TB, ch <-chan func()) {
	t.Helper()
	select {
	case fn := <-ch:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for posted UI callback")
	}
}

func TestStatsLogConcurrentPagination(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	bothEntered := make(chan struct{})
	var arrived atomic.Int32
	waitBarrier := func(callCtx context.Context) error {
		if arrived.Add(1) == 2 {
			close(bothEntered)
			return nil
		}
		select {
		case <-bothEntered:
			return nil
		case <-callCtx.Done():
			return callCtx.Err()
		case <-time.After(200 * time.Millisecond):
			return errors.New("ReadingLog and History did not run concurrently")
		}
	}

	stub := &statsLogStubConn{
		onReadingLog: func(callCtx context.Context, _ backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
			if err := waitBarrier(callCtx); err != nil {
				return backend.Page[backend.ReadingEntry]{}, err
			}
			return backend.Page[backend.ReadingEntry]{}, nil
		},
		onHistory: func(callCtx context.Context, _ backend.ReadsQuery) (backend.Page[backend.Read], error) {
			if err := waitBarrier(callCtx); err != nil {
				return backend.Page[backend.Read]{}, err
			}
			return backend.Page[backend.Read]{}, nil
		},
	}

	posted := make(chan func(), 1)
	a := &app{
		conn:       stub,
		sessionCtx: ctx,
		now:        time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
		post:       func(fn func()) { posted <- fn },
	}
	p := &readStatsPage{timed: true}
	sig := statsBookSig{days: 1, chapters: 2}
	a.loadStatsLog(p, sig)
	runPosted(t, posted)

	if p.log == nil || p.log.err != nil {
		t.Fatalf("expected concurrent fetch to succeed, got log=%+v", p.log)
	}
	if p.sig != sig {
		t.Fatalf("sig mismatch: got %+v, want %+v", p.sig, sig)
	}
}

func TestStatsLogCancelPropagation(t *testing.T) {
	errSessions := errors.New("synthetic sessions failure")
	errHistory := errors.New("synthetic history failure")

	t.Run("sessions_error_cancels_history", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		histCanceled := make(chan struct{})
		stub := &statsLogStubConn{
			onReadingLog: func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
				return backend.Page[backend.ReadingEntry]{}, errSessions
			},
			onHistory: func(callCtx context.Context, _ backend.ReadsQuery) (backend.Page[backend.Read], error) {
				select {
				case <-callCtx.Done():
					close(histCanceled)
					return backend.Page[backend.Read]{}, callCtx.Err()
				case <-time.After(300 * time.Millisecond):
					return backend.Page[backend.Read]{}, nil
				}
			},
		}

		posted := make(chan func(), 1)
		a := &app{
			conn:       stub,
			sessionCtx: ctx,
			now:        time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
			post:       func(fn func()) { posted <- fn },
		}
		p := &readStatsPage{timed: true}
		a.loadStatsLog(p, statsBookSig{days: 1})
		runPosted(t, posted)

		select {
		case <-histCanceled:
		default:
			t.Fatal("expected History context to be canceled when ReadingLog fails")
		}
		if !errors.Is(p.log.err, errSessions) {
			t.Fatalf("expected root error %v, got %v", errSessions, p.log.err)
		}
		if p.log.loading {
			t.Fatal("expected loading=false after error")
		}
	})

	t.Run("history_error_cancels_sessions", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		sessCanceled := make(chan struct{})
		stub := &statsLogStubConn{
			onReadingLog: func(callCtx context.Context, _ backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
				select {
				case <-callCtx.Done():
					close(sessCanceled)
					return backend.Page[backend.ReadingEntry]{}, callCtx.Err()
				case <-time.After(300 * time.Millisecond):
					return backend.Page[backend.ReadingEntry]{}, nil
				}
			},
			onHistory: func(context.Context, backend.ReadsQuery) (backend.Page[backend.Read], error) {
				return backend.Page[backend.Read]{}, errHistory
			},
		}

		posted := make(chan func(), 1)
		a := &app{
			conn:       stub,
			sessionCtx: ctx,
			now:        time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
			post:       func(fn func()) { posted <- fn },
		}
		p := &readStatsPage{timed: true}
		a.loadStatsLog(p, statsBookSig{days: 1})
		runPosted(t, posted)

		select {
		case <-sessCanceled:
		default:
			t.Fatal("expected ReadingLog context to be canceled when History fails")
		}
		if !errors.Is(p.log.err, errHistory) {
			t.Fatalf("expected root error %v, got %v", errHistory, p.log.err)
		}
	})
}

func TestStatsLogReadingLogNotSupportedFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	_, reads, expected := syntheticStatsData(0, 15, base)

	rlDone := make(chan struct{})
	stub := &statsLogStubConn{
		onReadingLog: func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
			close(rlDone)
			return backend.Page[backend.ReadingEntry]{}, backend.ErrNotSupported
		},
		onHistory: func(callCtx context.Context, q backend.ReadsQuery) (backend.Page[backend.Read], error) {
			// Wait until ReadingLog has returned ErrNotSupported to verify it did not cancel History.
			select {
			case <-rlDone:
			case <-time.After(200 * time.Millisecond):
			}
			if err := callCtx.Err(); err != nil {
				return backend.Page[backend.Read]{}, err
			}
			return slicePage(reads, q.Cursor, q.Limit), nil
		},
	}

	posted := make(chan func(), 1)
	a := &app{
		conn:       stub,
		sessionCtx: ctx,
		now:        base,
		post:       func(fn func()) { posted <- fn },
	}
	p := &readStatsPage{timed: true}
	sig := statsBookSig{days: 2, chapters: 10}
	a.loadStatsLog(p, sig)
	runPosted(t, posted)

	if p.log == nil || p.log.err != nil || p.log.log == nil {
		t.Fatalf("expected history fallback to succeed, got %+v", p.log)
	}
	want := a.statsLogOf(nil, expected)
	if !maps.Equal(p.log.info, want.info) || !slices.Equal(p.log.reads, want.reads) {
		t.Fatalf("history fallback mismatch: got reads=%d info=%d, want reads=%d info=%d",
			len(p.log.reads), len(p.log.info), len(want.reads), len(want.info))
	}
}

func TestStatsLogBuiltOffUIThread(t *testing.T) {
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	entries, reads, _ := syntheticStatsData(600, 1200, base)

	t.Run("loadStatsLog_apply_zero_heavy_allocs", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		stub := &statsLogStubConn{sessions: entries, history: reads}
		posted := make(chan func(), 1)
		a := &app{
			conn:       stub,
			sessionCtx: ctx,
			now:        base,
			post:       func(fn func()) { posted <- fn },
		}
		p := &readStatsPage{timed: true}
		a.loadStatsLog(p, statsBookSig{days: 3})
		// Mutate a.now on the UI thread while background fetch/build runs to verify no race under -race.
		a.now = base.Add(time.Hour)

		var apply func()
		select {
		case apply = <-posted:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for loadStatsLog callback")
		}

		allocs := testing.AllocsPerRun(1, func() {
			apply()
		})
		if p.log == nil || p.log.log == nil {
			t.Fatal("expected populated statsLog after apply")
		}
		if allocs > 5 {
			t.Fatalf("expected UI apply callback to do no log construction (<=5 allocs), got %.0f allocs", allocs)
		}
	})

	t.Run("loadStatsBook_untimed_apply_avoids_log_build", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		stub := &statsUntimedStubConn{history: reads}
		posted := make(chan func(), 1)
		a := &app{
			conn:       stub,
			sessionCtx: ctx,
			now:        base,
			post:       func(fn func()) { posted <- fn },
		}
		p := &readStatsPage{rng: readstats.Week}
		a.loadStatsBook(p)
		a.now = base.Add(time.Hour)

		var apply func()
		select {
		case apply = <-posted:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for loadStatsBook callback")
		}
		p2 := &readStatsPage{rng: readstats.Week}
		a.loadStatsBook(p2)
		var apply2 func()
		select {
		case apply2 = <-posted:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for second loadStatsBook callback")
		}
		apply()
		if p.log == nil || p.log.log == nil || p.timed {
			t.Fatalf("expected untimed statsLog populated, timed=%v log=%+v", p.timed, p.log)
		}
		// Measuring allocations with AllocsPerRun avoids 1s testing.Benchmark delays in quick tests.
		// Building 1200 history reads synchronously inside apply allocates ~40+ objects for statsLogOf+NewLog,
		// whereas pre-building off the UI thread keeps apply2 well below the synchronous statsLogOf+book cost.
		syncAllocs := testing.AllocsPerRun(1, func() {
			_ = a.statsLogOf(nil, p.reads)
		})
		bookAllocs := testing.AllocsPerRun(1, func() {
			_ = readstats.NewBook(statsReadDays(p.reads, base.Location()), base.Location())
		})
		applyAllocs := testing.AllocsPerRun(1, func() {
			apply2()
		})
		if applyAllocs >= bookAllocs+syncAllocs-10 {
			t.Fatalf("expected loadStatsBook UI apply (%.0f allocs) to avoid statsLogOf (%.0f allocs) on top of book build (%.0f allocs)",
				applyAllocs, syncAllocs, bookAllocs)
		}
	})
}

func TestStatsLogEquivalenceAcrossScales(t *testing.T) {
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	from := base.AddDate(-1, 0, 0)
	to := base.AddDate(0, 0, 1)
	keyOf := func(manga int) int64 { return -int64(manga) }

	scales := []struct {
		name     string
		sessions int
		reads    int
	}{
		{"empty_0_0", 0, 0},
		{"small_10_20", 10, 20},
		{"typical_1500_3000", 1500, 3000},
		{"stress_10000_20000", 10000, 20000},
	}

	for _, sc := range scales {
		t.Run(sc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			entries, reads, expectedReads := syntheticStatsData(sc.sessions, sc.reads, base)
			stub := &statsLogStubConn{sessions: entries, history: reads}
			posted := make(chan func(), 1)
			a := &app{
				conn:       stub,
				sessionCtx: ctx,
				now:        base,
				post:       func(fn func()) { posted <- fn },
			}
			p := &readStatsPage{timed: true}
			a.loadStatsLog(p, statsBookSig{days: 5})
			runPosted(t, posted)

			want := a.statsLogOf(entries, expectedReads)
			if p.log == nil || p.log.err != nil {
				t.Fatalf("unexpected loadStatsLog error: %+v", p.log)
			}
			if !maps.Equal(p.log.info, want.info) {
				t.Fatalf("info map mismatch: got %d entries, want %d", len(p.log.info), len(want.info))
			}
			if !slices.Equal(p.log.reads, want.reads) {
				t.Fatalf("reads slice mismatch: got %d entries, want %d", len(p.log.reads), len(want.reads))
			}
			gotWorks := p.log.log.Works(from, to, keyOf)
			wantWorks := want.log.Works(from, to, keyOf)
			if len(gotWorks) != len(wantWorks) {
				t.Fatalf("works count mismatch: got %d, want %d", len(gotWorks), len(wantWorks))
			}
			for i := range gotWorks {
				if gotWorks[i].Key != wantWorks[i].Key ||
					gotWorks[i].Duration != wantWorks[i].Duration ||
					gotWorks[i].Chapters != wantWorks[i].Chapters ||
					gotWorks[i].Rereads != wantWorks[i].Rereads ||
					!gotWorks[i].Last.Equal(wantWorks[i].Last) ||
					!gotWorks[i].First.Equal(wantWorks[i].First) ||
					gotWorks[i].Timed != wantWorks[i].Timed ||
					!slices.Equal(gotWorks[i].Mangas, wantWorks[i].Mangas) {
					t.Fatalf("work[%d] mismatch:\ngot:  %+v\nwant: %+v", i, gotWorks[i], wantWorks[i])
				}
			}
		})
	}
}

func TestStatsLogStaleGenDiscarded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var calls atomic.Int32
	stub := &statsLogStubConn{
		onReadingLog: func(callCtx context.Context, _ backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
			if calls.Add(1) == 1 {
				close(firstEntered)
				select {
				case <-releaseFirst:
				case <-callCtx.Done():
					return backend.Page[backend.ReadingEntry]{}, callCtx.Err()
				}
			}
			return backend.Page[backend.ReadingEntry]{}, nil
		},
		onHistory: func(context.Context, backend.ReadsQuery) (backend.Page[backend.Read], error) {
			return backend.Page[backend.Read]{}, nil
		},
	}

	var mu sync.Mutex
	var queue []func()
	ready := make(chan struct{}, 4)
	a := &app{
		conn:       stub,
		sessionCtx: ctx,
		now:        time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
		post: func(fn func()) {
			mu.Lock()
			queue = append(queue, fn)
			mu.Unlock()
			ready <- struct{}{}
		},
	}

	p := &readStatsPage{timed: true}
	sig1 := statsBookSig{days: 1}
	sig2 := statsBookSig{days: 2}
	a.loadStatsLog(p, sig1)
	select {
	case <-firstEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first loadStatsLog to start")
	}
	a.loadStatsLog(p, sig2)

	// Drain second (newer) callback first.
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for second loadStatsLog")
	}
	mu.Lock()
	fn2 := queue[0]
	queue = queue[1:]
	mu.Unlock()
	fn2()
	if p.sig != sig2 {
		t.Fatalf("expected sig2=%+v, got %+v", sig2, p.sig)
	}

	// Now release first (stale) callback and ensure it is discarded.
	close(releaseFirst)
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for stale loadStatsLog")
	}
	mu.Lock()
	fn1 := queue[0]
	queue = queue[1:]
	mu.Unlock()
	fn1()
	if p.sig != sig2 {
		t.Fatalf("stale callback overwrote sig: got %+v, want %+v", p.sig, sig2)
	}
}

func BenchmarkStatsLogFetchRTT(b *testing.B) {
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	cases := []struct {
		name     string
		sessions int
		reads    int
		rtt      time.Duration
	}{
		{"typical_1500_3000_5ms", 1500, 3000, 5 * time.Millisecond},
		{"stress_10000_20000_5ms", 10000, 20000, 5 * time.Millisecond},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			entries, reads, _ := syntheticStatsData(tc.sessions, tc.reads, base)
			stub := &statsLogStubConn{sessions: entries, history: reads, pageRTT: tc.rtt}
			posted := make(chan func(), 1)
			a := &app{
				conn:       stub,
				sessionCtx: context.Background(),
				now:        base,
				post:       func(fn func()) { posted <- fn },
			}
			p := &readStatsPage{timed: true}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				a.loadStatsLog(p, statsBookSig{days: 1})
				fn := <-posted
				fn()
			}
		})
	}
}

func BenchmarkStatsLogZeroRTT(b *testing.B) {
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	entries, reads, _ := syntheticStatsData(10, 20, base)
	stub := &statsLogStubConn{sessions: entries, history: reads}
	posted := make(chan func(), 1)
	a := &app{
		conn:       stub,
		sessionCtx: context.Background(),
		now:        base,
		post:       func(fn func()) { posted <- fn },
	}
	p := &readStatsPage{timed: true}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		a.loadStatsLog(p, statsBookSig{days: 1})
		fn := <-posted
		fn()
	}
}

func BenchmarkStatsLogUIApply(b *testing.B) {
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	cases := []struct {
		name     string
		sessions int
		reads    int
	}{
		{"typical_1500_3000", 1500, 3000},
		{"stress_10000_20000", 10000, 20000},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			entries, reads, _ := syntheticStatsData(tc.sessions, tc.reads, base)
			stub := &statsLogStubConn{sessions: entries, history: reads}
			posted := make(chan func(), 1)
			a := &app{
				conn:       stub,
				sessionCtx: context.Background(),
				now:        base,
				post:       func(fn func()) { posted <- fn },
			}
			p := &readStatsPage{timed: true}
			a.loadStatsLog(p, statsBookSig{days: 1})
			fn := <-posted
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				fn()
			}
		})
	}
}

func BenchmarkStatsBookUntimedUIApply(b *testing.B) {
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	_, reads, _ := syntheticStatsData(0, 20000, base)
	stub := &statsUntimedStubConn{history: reads}
	posted := make(chan func(), 1)
	a := &app{
		conn:       stub,
		sessionCtx: context.Background(),
		now:        base,
		post:       func(fn func()) { posted <- fn },
	}
	p := &readStatsPage{rng: readstats.Week}
	a.loadStatsBook(p)
	fn := <-posted
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		fn()
	}
}
