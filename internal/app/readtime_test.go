package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/readspeed"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

type fakeReadTimeConn struct {
	backend.Conn
	logFn     func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error)
	samplesFn func(context.Context, []int) ([]backend.ReadingSample, error)

	logCalls     atomic.Int32
	samplesCalls atomic.Int32

	mu         sync.Mutex
	lastLogQ   backend.ReadingLogQuery
	lastReqIDs []int
}

func (f *fakeReadTimeConn) ReadingLog(ctx context.Context, q backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
	f.logCalls.Add(1)
	f.mu.Lock()
	f.lastLogQ = q
	f.mu.Unlock()
	if f.logFn != nil {
		return f.logFn(ctx, q)
	}
	return backend.Page[backend.ReadingEntry]{}, nil
}

func (f *fakeReadTimeConn) ReadingSamples(ctx context.Context, manga []int) ([]backend.ReadingSample, error) {
	f.samplesCalls.Add(1)
	f.mu.Lock()
	f.lastReqIDs = slices.Clone(manga)
	f.mu.Unlock()
	if f.samplesFn != nil {
		return f.samplesFn(ctx, manga)
	}
	return nil, nil
}

type unsupportedReadTimeConn struct {
	backend.Conn
}

func newReadTimeTestApp() (*app, chan func()) {
	ctx, cancel := context.WithCancel(context.Background())
	posted := make(chan func(), 64)
	a := &app{
		cfg:        &config{Reading: "ltr"},
		sessionCtx: ctx,
		stop:       cancel,
		post: func(fn func()) {
			posted <- fn
		},
	}
	return a, posted
}

func waitPosted(t *testing.T, posted chan func()) func() {
	t.Helper()
	select {
	case fn := <-posted:
		return fn
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for posted UI callback")
		return nil
	}
}

func sampleBatch(manga int, mode string, perPage time.Duration, pageCount int) []backend.ReadingSample {
	var out []backend.ReadingSample
	for range 3 {
		out = append(out, backend.ReadingSample{
			Manga:     manga,
			Session:   readspeed.SessionID(mode),
			Active:    perPage * 10,
			Pages:     10,
			PageCount: pageCount,
		})
	}
	return out
}

func TestReadTimeBatchedLoadNoNPlusOne(t *testing.T) {
	a, posted := newReadTimeTestApp()
	defer a.stop()

	// Populate 50 library manga to prove request count stays O(1).
	for i := 1; i <= 50; i++ {
		a.mangas = append(a.mangas, &manga{
			id:     i,
			title:  "Work",
			unread: 2,
			total:  5,
		})
	}
	a.mangas[0].unread, a.mangas[0].total = 0, 5 // manga 1 all read

	conn := &fakeReadTimeConn{
		logFn: func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
			return backend.Page[backend.ReadingEntry]{
				Items: []backend.ReadingEntry{{Manga: 999}},
			}, nil
		},
		samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
			return sampleBatch(2, readspeed.Paged, 30*time.Second, 20), nil
		},
	}
	a.conn = conn

	// Before loading, workEstimatedDuration must return ok=false (never 0).
	if _, ok := a.workEstimatedDuration(1); ok {
		t.Fatal("unloaded store must return ok=false even for all-read work")
	}

	a.ensureReadTime(51)
	if a.readTime.state != readTimeLoading {
		t.Fatalf("state = %v, want readTimeLoading", a.readTime.state)
	}
	if _, ok := a.workEstimatedDuration(2); ok {
		t.Fatal("loading store must return ok=false")
	}

	// Duplicate ensureReadTime while loading covered IDs does not launch a second request.
	a.ensureReadTime(2, 10, 51)

	waitPosted(t, posted)()

	if a.readTime.state != readTimeReady {
		t.Fatalf("state = %v, want readTimeReady", a.readTime.state)
	}
	if got := conn.logCalls.Load(); got != 1 {
		t.Fatalf("ReadingLog calls = %d, want 1", got)
	}
	if got := conn.samplesCalls.Load(); got != 1 {
		t.Fatalf("ReadingSamples calls = %d, want 1", got)
	}
	conn.mu.Lock()
	logLimit := conn.lastLogQ.Limit
	reqIDs := slices.Clone(conn.lastReqIDs)
	conn.mu.Unlock()
	if logLimit != 100 {
		t.Fatalf("ReadingLog Limit = %d, want 100", logLimit)
	}
	for _, wantID := range []int{1, 50, 51, 999} {
		if !slices.Contains(reqIDs, wantID) {
			t.Fatalf("ReadingSamples missing ID %d in %v", wantID, reqIDs)
		}
	}

	// Batch lookup across all 50 works makes zero extra requests.
	if d, ok := a.workEstimatedDuration(1); !ok || d != 0 {
		t.Fatalf("all-read work 1 = (%v, %v), want (0, true)", d, ok)
	}
	for id := 2; id <= 50; id++ {
		want := time.Duration(2*20) * 30 * time.Second
		if d, ok := a.workEstimatedDuration(id); !ok || d != want {
			t.Fatalf("work %d = (%v, %v), want (%v, true)", id, d, ok, want)
		}
	}
	if _, ok := a.workEstimatedDuration(777); ok {
		t.Fatal("unknown manga ID must return ok=false")
	}
	if conn.samplesCalls.Load() != 1 || conn.logCalls.Load() != 1 {
		t.Fatalf("lookups must not trigger extra requests: log=%d samples=%d", conn.logCalls.Load(), conn.samplesCalls.Load())
	}

	// Fresh ensureReadTime for already covered IDs reuses cache.
	a.ensureReadTime(1, 2, 51)
	if conn.samplesCalls.Load() != 1 {
		t.Fatalf("fresh ensureReadTime should reuse cache, got %d samples calls", conn.samplesCalls.Load())
	}

	// Unknown total==0, unread==0 manga must return ok=false (not 0).
	a.mangas = append(a.mangas, &manga{id: 60, unread: 0, total: 0})
	if _, ok := a.workEstimatedDuration(60); ok {
		t.Fatal("manga with total==0 and unread==0 must return ok=false")
	}
}

func TestReadTimeEmptyUnsupportedFailRetryCancel(t *testing.T) {
	// 1. Empty account.
	t.Run("empty", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 2, total: 5}}
		conn := &fakeReadTimeConn{}
		a.conn = conn

		a.ensureReadTime(1)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeEmpty {
			t.Fatalf("state = %v, want readTimeEmpty", a.readTime.state)
		}
		if _, ok := a.workEstimatedDuration(1); ok {
			t.Fatal("empty store must return ok=false")
		}
		a.ensureReadTime(1)
		if conn.samplesCalls.Load() != 1 {
			t.Fatalf("empty fresh store should not refetch, got %d", conn.samplesCalls.Load())
		}
	})

	// 2. Backend missing ReadingSamples capability.
	t.Run("unsupported capability", func(t *testing.T) {
		a, _ := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 2, total: 5}}
		a.conn = &unsupportedReadTimeConn{}

		a.ensureReadTime(1)
		if a.readTime.state != readTimeUnsupported {
			t.Fatalf("state = %v, want readTimeUnsupported", a.readTime.state)
		}
		if _, ok := a.workEstimatedDuration(1); ok {
			t.Fatal("unsupported store must return ok=false")
		}
	})

	// 3. Server returns ErrNotSupported.
	t.Run("unsupported error", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 2, total: 5}}
		conn := &fakeReadTimeConn{
			samplesFn: func(context.Context, []int) ([]backend.ReadingSample, error) {
				return nil, backend.ErrNotSupported
			},
		}
		a.conn = conn

		a.ensureReadTime(1)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeUnsupported {
			t.Fatalf("state = %v, want readTimeUnsupported", a.readTime.state)
		}
		a.retryReadTime(1)
		if conn.samplesCalls.Load() != 1 {
			t.Fatalf("retryReadTime must not re-probe unsupported server, got %d", conn.samplesCalls.Load())
		}
		if _, ok := a.workEstimatedDuration(1); ok {
			t.Fatal("unsupported store must return ok=false")
		}
	})

	// 4. Failure does not auto-retry on ensureReadTime; explicit retry succeeds.
	t.Run("fail and retry", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}
		var fail atomic.Bool
		fail.Store(true)
		conn := &fakeReadTimeConn{
			samplesFn: func(context.Context, []int) ([]backend.ReadingSample, error) {
				if fail.Load() {
					return nil, errors.New("temporary error")
				}
				return sampleBatch(1, readspeed.Paged, 20*time.Second, 15), nil
			},
		}
		a.conn = conn

		a.ensureReadTime(1)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeFailed {
			t.Fatalf("state = %v, want readTimeFailed", a.readTime.state)
		}
		if _, ok := a.workEstimatedDuration(1); ok {
			t.Fatal("failed store must return ok=false")
		}
		// ensureReadTime must not spin into an auto-retry loop.
		a.ensureReadTime(1)
		if conn.samplesCalls.Load() != 1 {
			t.Fatalf("ensureReadTime should not auto-retry after failure, got %d", conn.samplesCalls.Load())
		}

		// Explicit retry succeeds.
		fail.Store(false)
		a.retryReadTime(1)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeReady {
			t.Fatalf("state after retry = %v, want readTimeReady", a.readTime.state)
		}
		if d, ok := a.workEstimatedDuration(1); !ok || d != 5*time.Minute {
			t.Fatalf("after retry workEstimatedDuration = (%v, %v), want (5m, true)", d, ok)
		}
	})

	// 5. Cancellation resets to unloaded/stale, never stuck in loading.
	t.Run("cancel", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}
		a.conn = &fakeReadTimeConn{
			samplesFn: func(context.Context, []int) ([]backend.ReadingSample, error) {
				return nil, context.Canceled
			},
		}

		a.ensureReadTime(1)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeUnloaded || !a.readTime.stale {
			t.Fatalf("after cancel: state=%v stale=%v, want unloaded/true", a.readTime.state, a.readTime.stale)
		}
		if _, ok := a.workEstimatedDuration(1); ok {
			t.Fatal("cancelled store must return ok=false")
		}
	})
}

func TestReadTimeOutOfOrderAndAccountSwitch(t *testing.T) {
	t.Run("out of order responses", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

		firstEntered := make(chan struct{})
		releaseFirst := make(chan struct{})
		var n atomic.Int32
		conn := &fakeReadTimeConn{
			samplesFn: func(_ context.Context, _ []int) ([]backend.ReadingSample, error) {
				if n.Add(1) == 1 {
					close(firstEntered)
					<-releaseFirst
					return sampleBatch(1, readspeed.Paged, 60*time.Second, 10), nil // stale 10m
				}
				return sampleBatch(1, readspeed.Paged, 12*time.Second, 10), nil // newer 2m
			},
		}
		a.conn = conn

		// Launch request 1 (slow).
		a.loadReadTime(1)
		<-firstEntered

		// Launch request 2 (fast) which supersedes request 1.
		a.loadReadTime(1, 2)
		cb2 := waitPosted(t, posted)
		cb2()

		// Now unblock slow request 1 and run its callback.
		close(releaseFirst)
		cb1 := waitPosted(t, posted)
		cb1()

		if a.readTime.state != readTimeReady {
			t.Fatalf("state = %v, want readTimeReady", a.readTime.state)
		}
		if d, ok := a.workEstimatedDuration(1); !ok || d != 2*time.Minute {
			t.Fatalf("out-of-order response overwrote newer state: got (%v, %v), want (2m, true)", d, ok)
		}
	})

	t.Run("account switch resets and discards stale callback", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

		entered := make(chan struct{})
		release := make(chan struct{})
		a.conn = &fakeReadTimeConn{
			samplesFn: func(_ context.Context, _ []int) ([]backend.ReadingSample, error) {
				close(entered)
				<-release
				return sampleBatch(1, readspeed.Paged, 30*time.Second, 10), nil
			},
		}

		a.loadReadTime(1)
		<-entered

		// Switch account / reset session before old response arrives.
		a.resetSession()
		if a.readTime.state != readTimeUnloaded || a.readTime.index != nil || a.readTime.samples != nil {
			t.Fatalf("resetSession did not clear readTime: %+v", a.readTime)
		}

		// Populate account B's library and deliver account A's late callback.
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}
		close(release)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeUnloaded || a.readTime.index != nil || len(a.readTime.samples) != 0 {
			t.Fatalf("stale account A callback leaked into account B: %+v", a.readTime)
		}
		if _, ok := a.workEstimatedDuration(1); ok {
			t.Fatal("account B must not see account A's estimate")
		}
	})
}

func TestReadTimeInvalidationHooks(t *testing.T) {
	a, posted := newReadTimeTestApp()
	defer a.stop()
	a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	conn := &fakeReadTimeConn{
		samplesFn: func(_ context.Context, _ []int) ([]backend.ReadingSample, error) {
			if calls.Add(1) == 1 {
				return sampleBatch(1, readspeed.Paged, 30*time.Second, 10), nil
			}
			close(entered)
			<-release
			return sampleBatch(1, readspeed.Paged, 20*time.Second, 10), nil
		},
	}
	a.conn = conn

	a.ensureReadTime(1)
	waitPosted(t, posted)()
	if a.readTime.stale {
		t.Fatal("freshly loaded readTime should not be stale")
	}

	// Failed readingSent does not mark stale.
	a.readingSent(readingEntry{s: backend.ReadingSession{ID: "p-1"}}, errors.New("network"))
	if a.readTime.stale {
		t.Fatal("failed readingSent must not mark readTime stale")
	}

	// Successful readingSent marks stale and bumps revision.
	revBefore := a.readTime.rev
	a.readingSent(readingEntry{s: backend.ReadingSession{ID: "p-1"}}, nil)
	if !a.readTime.stale || a.readTime.rev != revBefore+1 {
		t.Fatalf("successful readingSent did not invalidate readTime: stale=%v rev=%d", a.readTime.stale, a.readTime.rev)
	}

	// Mid-flight invalidation keeps stale=true after the in-flight response lands.
	a.ensureReadTime(1)
	<-entered
	a.readingSent(readingEntry{s: backend.ReadingSession{ID: "p-2"}}, nil)
	close(release)
	waitPosted(t, posted)()
	if !a.readTime.stale {
		t.Fatal("mid-flight readingSent should keep readTime stale after response arrives")
	}

	// applyChanges marks stale for Library / AllManga / Manga, not Settings alone.
	// Hold libraryWriting so loadLibrary does not hit the stubbed backend.Conn.
	a.libraryWriting = true
	a.readTime.stale = false
	a.changes.Change = backend.Change{Settings: true}
	a.applyChanges()
	if a.readTime.stale {
		t.Fatal("Settings-only change should not mark readTime stale")
	}
	for name, ch := range map[string]backend.Change{
		"Library":  {Library: true},
		"AllManga": {AllManga: true},
		"Manga":    {Manga: []int{1}},
	} {
		a.readTime.stale = false
		a.changes.Change = ch
		a.applyChanges()
		if !a.readTime.stale {
			t.Fatalf("%s change did not mark readTime stale", name)
		}
	}
}

func TestReadTimeDetailUnifiedAndContinue(t *testing.T) {
	a, posted := newReadTimeTestApp()
	defer a.stop()

	a.conn = &fakeReadTimeConn{
		samplesFn: func(_ context.Context, _ []int) ([]backend.ReadingSample, error) {
			return sampleBatch(10, readspeed.Paged, 30*time.Second, 20), nil
		},
	}
	a.ensureReadTime(10, 20)
	waitPosted(t, posted)()

	m1 := &detail{
		m: &manga{id: 10},
		chapters: []chapter{
			{id: 101, name: "第 1 话", pages: 10, read: true},
			{id: 102, name: "第 2 话", pages: 0, lastPage: 2},
		},
	}
	m2 := &detail{
		m: &manga{id: 20},
		chapters: []chapter{
			{id: 201, name: "第 1 话", pages: 12, read: false},
			{id: 202, name: "第 2 话", pages: 12, lastPage: 4},
		},
	}
	u := workch.Unify(10, []workch.Source{
		{Manga: 10, Chapters: []workch.Chapter{{ID: 101, Name: "第 1 话"}, {ID: 102, Name: "第 2 话"}}},
		{Manga: 20, Chapters: []workch.Chapter{{ID: 201, Name: "第 1 话"}, {ID: 202, Name: "第 2 话"}}},
	}, nil)
	m1.work = &workDetail{
		work:   backend.Work{ID: 1, MangaIDs: []int{10, 20}},
		others: map[int]*detail{20: m2},
		base:   chapterBase{unified: u},
	}
	a.detail = m1

	// Ch 1 is read via source 10; Ch 2 resolves to 12 pages - max unread LastPage(4) = 8 pages = 4m.
	est, ok := a.detailReadingEstimate(m1, readspeed.Paged)
	if !ok || est.Pages != 8 || est.Duration != 4*time.Minute {
		t.Fatalf("detailReadingEstimate = (%+v, %v), want 8p / 4m", est, ok)
	}
	if d, ok := a.workEstimatedDuration(10); !ok || d != 4*time.Minute {
		t.Fatalf("workEstimatedDuration(live unified) = (%v, %v), want (4m, true)", d, ok)
	}

	// Continue reading on chapter 202 (LastPage=4 of 12 -> 8 pages = 4m).
	hr := homeRead{
		Reading: home.Reading{
			Read:   home.Read{Manga: 10},
			Target: home.Target{Chapter: home.Chapter{ID: 202, Pages: 12, LastPage: 4}},
		},
	}
	cont, ok := a.continueReadingEstimate(hr)
	if !ok || cont.Chapter.Duration != 4*time.Minute || !cont.CatchUp.OK() || cont.CatchUp.Duration != 4*time.Minute {
		t.Fatalf("continueReadingEstimate = (%+v, %v), want chapter=4m catchUp=4m", cont, ok)
	}

	// Partial multi-source unified detail returns ok=false rather than undercounting.
	m1.work.base.unified.Partial = true
	if _, ok := a.workEstimatedDuration(10); ok {
		t.Fatal("partial multi-source detail must return ok=false")
	}
}

func TestReadTimeGroupedCardPreferredOverRawPrimary(t *testing.T) {
	a, posted := newReadTimeTestApp()
	defer a.stop()

	// The primary source is fully read in the library; the alternate source holds
	// the unread chapters and the only reading samples.
	a.mangas = []*manga{
		{id: 10, unread: 0, total: 5},
		{id: 20, unread: 3, total: 8},
	}
	card := &manga{id: 10, unread: 3, total: 8}
	card.work = &shelfWork{Work: backend.Work{ID: 1, MangaIDs: []int{10, 20}}}
	a.shelfWorks = map[int]*manga{10: card, 20: card}
	a.conn = &fakeReadTimeConn{
		samplesFn: func(_ context.Context, _ []int) ([]backend.ReadingSample, error) {
			return sampleBatch(20, readspeed.Paged, 30*time.Second, 20), nil
		},
	}
	a.ensureReadTime(10, 20)
	waitPosted(t, posted)()

	want := time.Duration(3*20) * 30 * time.Second
	if d, ok := a.workEstimatedDuration(10); !ok || d != want {
		t.Fatalf("workEstimatedDuration(grouped primary) = (%v, %v), want (%v, true)", d, ok, want)
	}

	// Continue Reading on the primary source picks pace from the alternate member.
	hr := homeRead{
		Reading: home.Reading{
			Read:   home.Read{Manga: 10},
			Target: home.Target{Chapter: home.Chapter{ID: 105, Pages: 20, LastPage: 10}},
		},
	}
	cont, ok := a.continueReadingEstimate(hr)
	if !ok || cont.Chapter.Duration != 5*time.Minute {
		t.Fatalf("continueReadingEstimate = (%+v, %v), want chapter=5m", cont, ok)
	}

	// Without a work projection the raw library entry is still used.
	a.shelfWorks = nil
	if d, ok := a.workEstimatedDuration(20); !ok || d != want {
		t.Fatalf("workEstimatedDuration(raw entry) = (%v, %v), want (%v, true)", d, ok, want)
	}
}

func TestReadTimeDetailUnavailableAndNonPrimaryPartial(t *testing.T) {
	a, posted := newReadTimeTestApp()
	defer a.stop()

	a.mangas = []*manga{
		{id: 10, unread: 0, total: 5}, // library says all-read, must NOT mask loading/failed detail
		{id: 20, unread: 0, total: 5},
	}
	a.conn = &fakeReadTimeConn{
		samplesFn: func(_ context.Context, _ []int) ([]backend.ReadingSample, error) {
			return sampleBatch(10, readspeed.Paged, 30*time.Second, 20), nil
		},
	}
	a.ensureReadTime(10, 20)
	waitPosted(t, posted)()

	// M5: Single-source detail still loading, errored, or empty despite positive total -> ok=false.
	cases := []struct {
		name string
		d    *detail
	}{
		{"loading", &detail{m: &manga{id: 10, total: 5}, loading: true}},
		{"error", &detail{m: &manga{id: 10, total: 5}, err: catalogError(locales.Messages.WorkChanged)}},
		{"empty with positive total", &detail{m: &manga{id: 10, total: 5}, chapters: nil}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a.detail = tc.d
			if _, ok := detailWorkInput(tc.d, readspeed.Paged); ok {
				t.Fatal("detailWorkInput must return ok=false for unavailable detail")
			}
			if _, ok := a.detailReadingEstimate(tc.d, readspeed.Paged); ok {
				t.Fatal("detailReadingEstimate must return ok=false for unavailable detail")
			}
			if d, ok := a.workEstimatedDuration(10); ok {
				t.Fatalf("workEstimatedDuration returned (%v, true), want ok=false", d)
			}
		})
	}

	// S2: Non-primary member opened with a Partial unified view blocks primaryMangaID lookup.
	u := workch.Unify(10, []workch.Source{
		{Manga: 20, Chapters: []workch.Chapter{{ID: 201, Name: "第 1 话"}}},
	}, []int{10})
	secondary := &detail{
		m:        &manga{id: 20, total: 1},
		chapters: []chapter{{id: 201, name: "第 1 话", pages: 10}},
		work: &workDetail{
			work: backend.Work{ID: 1, MangaIDs: []int{10, 20}},
			base: chapterBase{unified: u},
		},
	}
	a.detail = secondary
	if _, ok := a.workEstimatedDuration(10); ok {
		t.Fatal("workEstimatedDuration(primary) must return ok=false when non-primary member detail is partial")
	}
}

func TestReadTimeReadingLogErrors(t *testing.T) {
	// M6a: ReadingLog error with no candidate IDs -> readTimeFailed.
	t.Run("log error with no ids fails", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.conn = &fakeReadTimeConn{
			logFn: func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
				return backend.Page[backend.ReadingEntry]{}, errors.New("log failed")
			},
		}
		a.loadReadTime()
		waitPosted(t, posted)()
		if a.readTime.state != readTimeFailed || !a.readTime.stale {
			t.Fatalf("got state=%v stale=%v, want failed/true", a.readTime.state, a.readTime.stale)
		}
	})

	// M6b: ReadingLog cancel with no candidate IDs -> readTimeUnloaded, stale=true.
	t.Run("log cancel with no ids unloads", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.conn = &fakeReadTimeConn{
			logFn: func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
				return backend.Page[backend.ReadingEntry]{}, context.Canceled
			},
		}
		a.loadReadTime()
		waitPosted(t, posted)()
		if a.readTime.state != readTimeUnloaded || !a.readTime.stale {
			t.Fatalf("got state=%v stale=%v, want unloaded/true", a.readTime.state, a.readTime.stale)
		}
	})

	// M6c: ReadingLog error with candidate IDs still fetches samples but keeps stale=true.
	t.Run("log error with ids keeps stale", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}
		a.conn = &fakeReadTimeConn{
			logFn: func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
				return backend.Page[backend.ReadingEntry]{}, errors.New("log timeout")
			},
			samplesFn: func(context.Context, []int) ([]backend.ReadingSample, error) {
				return sampleBatch(1, readspeed.Paged, 30*time.Second, 10), nil
			},
		}
		a.loadReadTime(1)
		waitPosted(t, posted)()
		if a.readTime.state != readTimeReady || !a.readTime.stale {
			t.Fatalf("got state=%v stale=%v, want ready/true", a.readTime.state, a.readTime.stale)
		}
	})

	// M6d: ReadingLog ErrNotSupported is ignored and stays fresh.
	t.Run("log unsupported ignored", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}
		a.conn = &fakeReadTimeConn{
			logFn: func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
				return backend.Page[backend.ReadingEntry]{}, backend.ErrNotSupported
			},
			samplesFn: func(context.Context, []int) ([]backend.ReadingSample, error) {
				return sampleBatch(1, readspeed.Paged, 30*time.Second, 10), nil
			},
		}
		a.loadReadTime(1)
		waitPosted(t, posted)()
		if a.readTime.state != readTimeReady || a.readTime.stale {
			t.Fatalf("got state=%v stale=%v, want ready/false", a.readTime.state, a.readTime.stale)
		}
	})
}

func TestReadTimeCarryDeltaAndChunking(t *testing.T) {
	// M10a: Superseding full load carries extraA when loadReadTime(extraB) runs mid-flight.
	t.Run("superseding full load carries pending ids", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()

		firstEntered := make(chan struct{})
		releaseFirst := make(chan struct{})
		var mu sync.Mutex
		var reqs [][]int
		var n atomic.Int32
		a.conn = &fakeReadTimeConn{
			samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
				mu.Lock()
				reqs = append(reqs, slices.Clone(ids))
				mu.Unlock()
				if n.Add(1) == 1 {
					close(firstEntered)
					<-releaseFirst
					return sampleBatch(101, readspeed.Paged, 60*time.Second, 10), nil
				}
				return sampleBatch(101, readspeed.Paged, 20*time.Second, 10), nil
			},
		}

		a.ensureReadTime(101)
		<-firstEntered
		a.loadReadTime(202)
		cb2 := waitPosted(t, posted)
		cb2()
		close(releaseFirst)
		waitPosted(t, posted)()

		mu.Lock()
		second := slices.Clone(reqs[1])
		mu.Unlock()
		if !slices.Contains(second, 101) || !slices.Contains(second, 202) {
			t.Fatalf("superseding load dropped carried IDs: got %v, want 101 and 202", second)
		}
	})

	// M10b: Delta fetch only requests newly missing IDs instead of re-sending the whole library.
	t.Run("delta fetch omits already sampled library", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		for i := 1; i <= 10; i++ {
			a.mangas = append(a.mangas, &manga{id: i, unread: 1, total: 5})
		}
		var mu sync.Mutex
		var reqs [][]int
		conn := &fakeReadTimeConn{
			samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
				mu.Lock()
				reqs = append(reqs, slices.Clone(ids))
				mu.Unlock()
				if slices.Contains(ids, 5001) {
					return sampleBatch(5001, readspeed.Paged, 15*time.Second, 12), nil
				}
				return sampleBatch(1, readspeed.Paged, 30*time.Second, 10), nil
			},
		}
		a.conn = conn

		a.ensureReadTime()
		waitPosted(t, posted)()
		if conn.logCalls.Load() != 1 || conn.samplesCalls.Load() != 1 {
			t.Fatalf("initial load calls: log=%d samples=%d", conn.logCalls.Load(), conn.samplesCalls.Load())
		}

		// Request a non-library title while baseline cache is fresh.
		a.ensureReadTime(5001)
		waitPosted(t, posted)()

		if conn.logCalls.Load() != 1 {
			t.Fatalf("delta fetch should not re-call ReadingLog, got %d", conn.logCalls.Load())
		}
		mu.Lock()
		deltaReq := slices.Clone(reqs[1])
		mu.Unlock()
		if !slices.Equal(deltaReq, []int{5001}) {
			t.Fatalf("delta fetch sent %v, want [5001]", deltaReq)
		}
		if _, ok := a.workEstimatedDuration(1); !ok {
			t.Fatal("existing library work 1 should remain ready after delta merge")
		}
		if snap, ok := a.readTimeSnapshot([]int{5001}, readspeed.Paged); !ok || snap.Pace.PerPage != 15*time.Second {
			t.Fatalf("merged delta snapshot = (%+v, %v), want 15s/page", snap, ok)
		}
	})

	// M10c: Large libraries chunk ReadingSamples calls to at most readTimeBatchSize.
	t.Run("large library chunks ReadingSamples", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		for i := 1; i <= 450; i++ {
			a.mangas = append(a.mangas, &manga{id: i, unread: 1, total: 5})
		}
		var mu sync.Mutex
		var batchSizes []int
		conn := &fakeReadTimeConn{
			samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
				mu.Lock()
				batchSizes = append(batchSizes, len(ids))
				mu.Unlock()
				return nil, nil
			},
		}
		a.conn = conn

		a.ensureReadTime()
		waitPosted(t, posted)()

		mu.Lock()
		sizes := slices.Clone(batchSizes)
		mu.Unlock()
		slices.Sort(sizes)
		if !slices.Equal(sizes, []int{50, 200, 200}) {
			t.Fatalf("batch sizes = %v, want [50 200 200]", sizes)
		}
		if conn.logCalls.Load() != 1 {
			t.Fatalf("ReadingLog calls = %d, want 1", conn.logCalls.Load())
		}
	})
}

func TestReadTimeFullLoadQueuesExtraAndCapsConcurrency(t *testing.T) {
	a, posted := newReadTimeTestApp()
	defer a.stop()

	const libraryCount = 450
	for i := 1; i <= libraryCount; i++ {
		a.mangas = append(a.mangas, &manga{id: i, unread: 1, total: 5})
	}

	var (
		inFlight        atomic.Int32
		peakConcurrent  atomic.Int32
		totalReqIDs     atomic.Int64
		canceledCalls   atomic.Int32
		firstBatchReady = make(chan struct{})
		firstOnce       sync.Once
		mu              sync.Mutex
		reqs            [][]int
	)

	conn := &fakeReadTimeConn{
		logFn: func(ctx context.Context, _ backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
			select {
			case <-time.After(10 * time.Millisecond):
				return backend.Page[backend.ReadingEntry]{}, nil
			case <-ctx.Done():
				canceledCalls.Add(1)
				return backend.Page[backend.ReadingEntry]{}, ctx.Err()
			}
		},
		samplesFn: func(ctx context.Context, ids []int) ([]backend.ReadingSample, error) {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				prev := peakConcurrent.Load()
				if cur <= prev || peakConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			totalReqIDs.Add(int64(len(ids)))
			mu.Lock()
			reqs = append(reqs, slices.Clone(ids))
			mu.Unlock()
			firstOnce.Do(func() { close(firstBatchReady) })

			select {
			case <-time.After(30 * time.Millisecond):
			case <-ctx.Done():
				canceledCalls.Add(1)
				return nil, ctx.Err()
			}

			out := make([]backend.ReadingSample, 0, len(ids))
			for _, id := range ids {
				if id == 1 || id >= 10000 {
					out = append(out, sampleBatch(id, readspeed.Paged, 20*time.Second, 20)...)
				}
			}
			return out, nil
		},
	}
	a.conn = conn

	// Start initial full load (450 library works -> 3 batches).
	a.ensureReadTime()
	select {
	case <-firstBatchReady:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial ReadingSamples batch")
	}

	// Simulate rapid detail opens of 8 unsampled non-library titles while full load is in flight.
	extraIDs := []int{10001, 10002, 10003, 10004, 10005, 10006, 10007, 10008}
	for _, id := range extraIDs {
		a.ensureReadTime(id)
	}

	// Drain all posted UI callbacks until the store settles.
	callbacks := 0
	discarded := 0
	deadline := time.After(5 * time.Second)
	for {
		var idle <-chan time.Time
		if a.readTime.state == readTimeReady && inFlight.Load() == 0 {
			idle = time.After(50 * time.Millisecond)
		}
		select {
		case fn := <-posted:
			callbacks++
			seqBefore := a.readTime.seq
			stateBefore := a.readTime.state
			fn()
			if a.readTime.seq == seqBefore && a.readTime.state == stateBefore && stateBefore == readTimeLoading {
				discarded++
			}
		case <-idle:
			goto done
		case <-deadline:
			t.Fatalf("timed out draining callbacks (callbacks=%d state=%v)", callbacks, a.readTime.state)
		}
	}
done:
	t.Logf("metrics: logCalls=%d samplesCalls=%d peakConcurrent=%d totalReqIDs=%d canceled=%d callbacks=%d discarded=%d",
		conn.logCalls.Load(), conn.samplesCalls.Load(), peakConcurrent.Load(), totalReqIDs.Load(), canceledCalls.Load(), callbacks, discarded)

	if got := conn.logCalls.Load(); got != 1 {
		t.Errorf("ReadingLog calls = %d, want 1", got)
	}
	if got := peakConcurrent.Load(); got > readTimeFetchWorkers {
		t.Errorf("peak concurrent ReadingSamples RPCs = %d, exceeds readTimeFetchWorkers (%d)", got, readTimeFetchWorkers)
	}
	// 3 batches for 450 library works + 1 merged delta batch for the 8 queued non-library works = 4 calls.
	if got := conn.samplesCalls.Load(); got != 4 {
		t.Errorf("ReadingSamples calls = %d, want 4 (3 full batches + 1 merged delta)", got)
	}
	for _, id := range extraIDs {
		if _, ok := a.readTime.sampled[id]; !ok {
			t.Errorf("queued extra ID %d missing from sampled set", id)
		}
		if snap, ok := a.readTimeSnapshot([]int{id}, readspeed.Paged); !ok || !snap.HasPace {
			t.Errorf("extra ID %d snapshot not ready: (%+v, %v)", id, snap, ok)
		}
	}
}

func TestReadTimeCancelSupersedingDeltaAndReset(t *testing.T) {
	t.Run("superseding delta cancels previous delta ctx and merges ids", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

		firstDeltaStarted := make(chan struct{})
		firstDeltaCanceled := make(chan struct{})
		var deltaCall atomic.Int32
		var mu sync.Mutex
		var deltaReqs [][]int

		a.conn = &fakeReadTimeConn{
			samplesFn: func(ctx context.Context, ids []int) ([]backend.ReadingSample, error) {
				if slices.Contains(ids, 1) {
					return sampleBatch(1, readspeed.Paged, 30*time.Second, 20), nil
				}
				mu.Lock()
				deltaReqs = append(deltaReqs, slices.Clone(ids))
				mu.Unlock()
				if deltaCall.Add(1) == 1 {
					close(firstDeltaStarted)
					select {
					case <-ctx.Done():
						close(firstDeltaCanceled)
						return nil, ctx.Err()
					case <-time.After(3 * time.Second):
						return sampleBatch(ids[0], readspeed.Paged, 20*time.Second, 20), nil
					}
				}
				var out []backend.ReadingSample
				for _, id := range ids {
					out = append(out, sampleBatch(id, readspeed.Paged, 15*time.Second, 20)...)
				}
				return out, nil
			},
		}

		// Initial full load.
		a.ensureReadTime()
		waitPosted(t, posted)()

		// Start delta 1 for non-library ID 5001.
		a.ensureReadTime(5001)
		select {
		case <-firstDeltaStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for first delta to start")
		}

		// Supersede with non-library ID 5002 -> must cancel delta 1's ctx and merge [5001, 5002].
		a.ensureReadTime(5002)
		select {
		case <-firstDeltaCanceled:
		case <-time.After(3 * time.Second):
			t.Fatal("superseded delta request ctx was not canceled")
		}

		// Drain both callbacks (canceled delta 1 + completed delta 2).
		waitPosted(t, posted)()
		waitPosted(t, posted)()

		mu.Lock()
		gotReqs := slices.Clone(deltaReqs)
		mu.Unlock()
		if len(gotReqs) != 2 {
			t.Fatalf("delta requests = %v, want 2 calls", gotReqs)
		}
		if !slices.Contains(gotReqs[1], 5001) || !slices.Contains(gotReqs[1], 5002) {
			t.Fatalf("merged delta request = %v, want both 5001 and 5002", gotReqs[1])
		}
		if a.readTime.state != readTimeReady {
			t.Fatalf("state = %v, want readTimeReady", a.readTime.state)
		}
	})

	t.Run("resetReadTime cancels in-flight full load and clears pendingExtra", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

		started := make(chan struct{})
		canceled := make(chan struct{})
		var startOnce, cancelOnce sync.Once
		a.conn = &fakeReadTimeConn{
			samplesFn: func(ctx context.Context, _ []int) ([]backend.ReadingSample, error) {
				startOnce.Do(func() { close(started) })
				select {
				case <-ctx.Done():
					cancelOnce.Do(func() { close(canceled) })
					return nil, ctx.Err()
				case <-time.After(3 * time.Second):
					return sampleBatch(1, readspeed.Paged, 30*time.Second, 20), nil
				}
			},
		}

		a.ensureReadTime()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for full load to start")
		}
		a.ensureReadTime(9001)
		a.resetReadTime()

		select {
		case <-canceled:
		case <-time.After(3 * time.Second):
			t.Fatal("resetReadTime did not cancel in-flight ctx")
		}
		waitPosted(t, posted)()
		if a.readTime.state != readTimeUnloaded {
			t.Fatalf("state = %v, want readTimeUnloaded", a.readTime.state)
		}
	})

	t.Run("failed full load clears pendingExtra without auto-retry", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

		started := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32
		conn := &fakeReadTimeConn{
			samplesFn: func(_ context.Context, _ []int) ([]backend.ReadingSample, error) {
				if calls.Add(1) == 1 {
					close(started)
					<-release
					return nil, errors.New("boom")
				}
				return sampleBatch(1, readspeed.Paged, 20*time.Second, 20), nil
			},
		}
		a.conn = conn

		a.ensureReadTime()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for full load to start")
		}
		a.ensureReadTime(9002)
		close(release)
		waitPosted(t, posted)()

		if a.readTime.state != readTimeFailed {
			t.Fatalf("state = %v, want readTimeFailed", a.readTime.state)
		}
		if got := conn.samplesCalls.Load(); got != 1 {
			t.Fatalf("failed full load should not auto-trigger pending delta, got %d calls", got)
		}
		if len(a.readTime.pendingExtra) != 0 {
			t.Fatalf("pendingExtra = %v, want empty after failure", a.readTime.pendingExtra)
		}
	})

	t.Run("retryReadTime mid-flight cancels old ctx and clears pendingExtra", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

		started := make(chan struct{})
		canceled := make(chan struct{})
		var calls atomic.Int32
		var mu sync.Mutex
		var reqs [][]int
		a.conn = &fakeReadTimeConn{
			samplesFn: func(ctx context.Context, ids []int) ([]backend.ReadingSample, error) {
				mu.Lock()
				reqs = append(reqs, slices.Clone(ids))
				mu.Unlock()
				if calls.Add(1) == 1 {
					close(started)
					select {
					case <-ctx.Done():
						close(canceled)
						return nil, ctx.Err()
					case <-time.After(3 * time.Second):
						return sampleBatch(1, readspeed.Paged, 30*time.Second, 20), nil
					}
				}
				return sampleBatch(1, readspeed.Paged, 15*time.Second, 20), nil
			},
		}

		a.ensureReadTime()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for full load to start")
		}
		a.ensureReadTime(9003)
		a.retryReadTime()

		select {
		case <-canceled:
		case <-time.After(3 * time.Second):
			t.Fatal("retryReadTime did not cancel in-flight ctx")
		}
		waitPosted(t, posted)()
		waitPosted(t, posted)()

		if a.readTime.state != readTimeReady {
			t.Fatalf("state = %v, want readTimeReady", a.readTime.state)
		}
		if len(a.readTime.pendingExtra) != 0 {
			t.Fatalf("pendingExtra = %v, want empty after retryReadTime", a.readTime.pendingExtra)
		}
		mu.Lock()
		second := slices.Clone(reqs[1])
		mu.Unlock()
		if slices.Contains(second, 9003) {
			t.Fatalf("retryReadTime should not carry cleared pendingExtra 9003: got %v", second)
		}
	})
}

func TestReadTimeExtraCacheCapAndStaleConvergence(t *testing.T) {
	a, posted := newReadTimeTestApp()
	defer a.stop()

	const baseCount = 20
	for i := 1; i <= baseCount; i++ {
		a.mangas = append(a.mangas, &manga{id: i, unread: 1, total: 5})
	}

	conn := &fakeReadTimeConn{
		samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
			out := make([]backend.ReadingSample, 0, len(ids)*2)
			for _, id := range ids {
				out = append(out,
					backend.ReadingSample{Manga: id, Session: readspeed.SessionID(readspeed.Paged), Active: 200 * time.Second, Pages: 10, PageCount: 20},
					backend.ReadingSample{Manga: id, Session: readspeed.SessionID(readspeed.Paged), Active: 200 * time.Second, Pages: 10, PageCount: 20},
				)
			}
			return out, nil
		},
	}
	a.conn = conn

	// Baseline full load.
	a.ensureReadTime()
	waitPosted(t, posted)()
	if len(a.readTime.sampled) != baseCount {
		t.Fatalf("baseline sampled = %d, want %d", len(a.readTime.sampled), baseCount)
	}

	// Open an active multi-source non-library detail (members 20001 and 20002) first,
	// so it is the oldest extra entry and must NOT be evicted while open.
	a.detail = &detail{
		m: &manga{id: 20001},
		work: &workDetail{
			work: backend.Work{ID: 77, MangaIDs: []int{20001, 20002}},
		},
	}
	a.ensureReadTime(20001, 20002)
	waitPosted(t, posted)()

	// Load 100 more sequential non-library titles.
	for i := 1; i <= 100; i++ {
		a.ensureReadTime(30000 + i)
		waitPosted(t, posted)()
	}

	t.Logf("after 102 non-library delta loads: sampled=%d samples=%d extraOrder=%d",
		len(a.readTime.sampled), len(a.readTime.samples), len(a.readTime.extraOrder))

	if len(a.readTime.extraOrder) > readTimeMaxExtraIDs {
		t.Errorf("extraOrder grew to %d, want <= %d", len(a.readTime.extraOrder), readTimeMaxExtraIDs)
	}
	if len(a.readTime.sampled) > baseCount+readTimeMaxExtraIDs {
		t.Errorf("sampled grew to %d, want <= %d (base %d + cap %d)", len(a.readTime.sampled), baseCount+readTimeMaxExtraIDs, baseCount, readTimeMaxExtraIDs)
	}
	if len(a.readTime.samples) > (baseCount+readTimeMaxExtraIDs)*2 {
		t.Errorf("samples slice grew to %d, want <= %d", len(a.readTime.samples), (baseCount+readTimeMaxExtraIDs)*2)
	}
	// Active multi-source detail members must still be present despite being the oldest extra entries.
	for _, activeID := range []int{20001, 20002} {
		if _, ok := a.readTime.sampled[activeID]; !ok {
			t.Errorf("active detail member %d was evicted", activeID)
		}
	}

	// Close the detail, mark stale, and refresh -> cache must converge back to baseline only.
	a.detail = nil
	a.markReadTimeStale()
	a.ensureReadTime()
	waitPosted(t, posted)()
	if len(a.readTime.extraOrder) != 0 {
		t.Errorf("after stale full refresh, extraOrder = %d, want 0", len(a.readTime.extraOrder))
	}
	if len(a.readTime.sampled) != baseCount {
		t.Errorf("after stale full refresh, sampled = %d, want baseline %d", len(a.readTime.sampled), baseCount)
	}
	if len(a.readTime.samples) != baseCount*2 {
		t.Errorf("after stale full refresh, samples = %d, want baseline %d", len(a.readTime.samples), baseCount*2)
	}
}

func TestReadTimePendingExtraPreservedWhenStaleOrLogErr(t *testing.T) {
	t.Run("markReadTimeStale mid-flight still loads pendingExtra without looping", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

		started := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32
		conn := &fakeReadTimeConn{
			samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
				if calls.Add(1) == 1 {
					close(started)
					<-release
				}
				var out []backend.ReadingSample
				for _, id := range ids {
					out = append(out, sampleBatch(id, readspeed.Paged, 20*time.Second, 20)...)
				}
				return out, nil
			},
		}
		a.conn = conn

		a.ensureReadTime()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for initial full load to start")
		}

		// Queue non-library ID while full load is in flight, then mark stale before completion.
		a.ensureReadTime(5001)
		a.markReadTimeStale()
		close(release)

		// First callback finishes stale full load and must schedule follow-up load for 5001.
		waitPosted(t, posted)()
		if a.readTime.state != readTimeLoading {
			t.Fatalf("after stale full load with pendingExtra, state = %v, want readTimeLoading", a.readTime.state)
		}

		// Second callback finishes follow-up load covering 5001 and fresh baseline.
		waitPosted(t, posted)()
		if a.readTime.state != readTimeReady {
			t.Fatalf("final state = %v, want readTimeReady", a.readTime.state)
		}
		if a.readTime.stale {
			t.Fatal("expected stale=false after follow-up full load")
		}
		if _, ok := a.readTime.sampled[5001]; !ok {
			t.Fatalf("queued ID 5001 missing from sampled: %v", a.readTime.sampled)
		}
		if got := conn.samplesCalls.Load(); got != 2 {
			t.Fatalf("samplesCalls = %d, want 2 (no repeated reloads)", got)
		}
		select {
		case <-posted:
			t.Fatal("unexpected extra reload queued after pendingExtra settled")
		default:
		}
	})

	t.Run("ReadingLog error still loads pendingExtra without looping", func(t *testing.T) {
		a, posted := newReadTimeTestApp()
		defer a.stop()
		a.mangas = []*manga{{id: 1, unread: 1, total: 5}}

		started := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32
		conn := &fakeReadTimeConn{
			logFn: func(context.Context, backend.ReadingLogQuery) (backend.Page[backend.ReadingEntry], error) {
				return backend.Page[backend.ReadingEntry]{}, errors.New("reading log unavailable")
			},
			samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
				if calls.Add(1) == 1 {
					close(started)
					<-release
				}
				var out []backend.ReadingSample
				for _, id := range ids {
					out = append(out, sampleBatch(id, readspeed.Paged, 20*time.Second, 20)...)
				}
				return out, nil
			},
		}
		a.conn = conn

		a.ensureReadTime()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for initial full load to start")
		}

		a.ensureReadTime(5002)
		close(release)

		// First callback completes with logErr != nil (stale=true) and must still load 5002.
		waitPosted(t, posted)()
		if a.readTime.state != readTimeLoading {
			t.Fatalf("after logErr full load with pendingExtra, state = %v, want readTimeLoading", a.readTime.state)
		}

		// Second callback completes with 5002 sampled and stops even though ReadingLog still fails.
		waitPosted(t, posted)()
		if a.readTime.state != readTimeReady {
			t.Fatalf("final state = %v, want readTimeReady", a.readTime.state)
		}
		if !a.readTime.stale {
			t.Fatal("expected stale=true while ReadingLog continues to fail")
		}
		if _, ok := a.readTime.sampled[5002]; !ok {
			t.Fatalf("queued ID 5002 missing from sampled: %v", a.readTime.sampled)
		}
		if got := conn.samplesCalls.Load(); got != 2 {
			t.Fatalf("samplesCalls = %d, want 2 (must not loop on persistent ReadingLog error)", got)
		}
		if got := conn.logCalls.Load(); got != 2 {
			t.Fatalf("logCalls = %d, want 2", got)
		}
		select {
		case <-posted:
			t.Fatal("unexpected extra reload queued after persistent ReadingLog error")
		default:
		}
	})
}

func TestReadTimeEvictionProtectsHomeContinueReading(t *testing.T) {
	a, posted := newReadTimeTestApp()
	defer a.stop()

	const baseCount = 20
	for i := 1; i <= baseCount; i++ {
		a.mangas = append(a.mangas, &manga{id: i, unread: 1, total: 5})
	}

	const homeNonLibID = 25001
	a.conn = &fakeReadTimeConn{
		samplesFn: func(_ context.Context, ids []int) ([]backend.ReadingSample, error) {
			var out []backend.ReadingSample
			for _, id := range ids {
				if id == homeNonLibID {
					// Distinct slow work-specific pace (60s/page) vs baseline (10s/page).
					out = append(out, sampleBatch(id, readspeed.Paged, 60*time.Second, 20)...)
				} else {
					out = append(out, sampleBatch(id, readspeed.Paged, 10*time.Second, 20)...)
				}
			}
			return out, nil
		},
	}

	// Baseline full load covers library IDs 1..20.
	a.ensureReadTime()
	waitPosted(t, posted)()

	// Home "Continue Reading" shows a non-library title, delta-loaded as the oldest extra entry.
	hr := homeRead{
		Reading: home.Reading{
			Manga: homeNonLibID,
			Target: home.Target{
				Chapter: home.Chapter{ID: 1, Pages: 20, LastPage: 10},
			},
		},
	}
	a.homePage = &homePage{reads: []homeRead{hr}}
	a.ensureReadTime(homeNonLibID)
	waitPosted(t, posted)()

	beforeEst, ok := a.continueReadingEstimate(hr)
	if !ok {
		t.Fatal("expected continueReadingEstimate to succeed before eviction")
	}

	// Browse 100 more non-library titles to trigger extra-cache eviction past readTimeMaxExtraIDs.
	for i := 1; i <= 100; i++ {
		a.ensureReadTime(30000 + i)
		waitPosted(t, posted)()
	}

	if _, ok := a.readTime.sampled[homeNonLibID]; !ok {
		t.Fatalf("home Continue Reading ID %d was evicted from sampled", homeNonLibID)
	}
	afterEst, ok := a.continueReadingEstimate(hr)
	if !ok {
		t.Fatal("expected continueReadingEstimate to succeed after eviction")
	}
	if afterEst.Chapter.Duration != beforeEst.Chapter.Duration {
		t.Fatalf("continueReadingEstimate changed after eviction: got %v, want %v (work-specific pace lost)", afterEst.Chapter.Duration, beforeEst.Chapter.Duration)
	}
	if len(a.readTime.extraOrder) > readTimeMaxExtraIDs {
		t.Fatalf("extraOrder = %d, want <= %d", len(a.readTime.extraOrder), readTimeMaxExtraIDs)
	}

	// Once removed from homePage.reads, the oldest entry can be evicted normally.
	a.homePage.reads = nil
	a.ensureReadTime(30101)
	waitPosted(t, posted)()
	if _, ok := a.readTime.sampled[homeNonLibID]; ok {
		t.Fatalf("expected ID %d to be evicted once removed from homePage.reads", homeNonLibID)
	}
}
