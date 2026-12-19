package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/readsession"
	"github.com/MERURUXD/sukimi-desktop/internal/rewind"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/timeline"
	"github.com/egoist/mygo/ui"
)

type fakeTimelineConn struct {
	backend.Conn
	supportedFn func(ctx context.Context) (bool, error)
	queryFn     func(ctx context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error)

	mu         sync.Mutex
	probeCalls int
	queries    []backend.ReadingTimelineQuery
}

func (f *fakeTimelineConn) Kind() backend.Kind { return backend.Shiki }

func (f *fakeTimelineConn) Library(context.Context) (backend.Library, error) {
	return backend.Library{}, nil
}

func (f *fakeTimelineConn) Categories(context.Context) ([]backend.CategoryDetail, error) {
	return nil, nil
}

func (f *fakeTimelineConn) CurrentUser(context.Context) (int, error) { return 0, nil }

func (f *fakeTimelineConn) GlobalMeta(context.Context, string) (map[string]string, error) {
	return nil, nil
}

func (f *fakeTimelineConn) ReadingTimelineSupported(ctx context.Context) (bool, error) {
	f.mu.Lock()
	f.probeCalls++
	fn := f.supportedFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return true, nil
}

func (f *fakeTimelineConn) ReadingTimeline(ctx context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	fn := f.queryFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, q)
	}
	return backend.Page[backend.ReadingVisit]{Total: -1}, nil
}

func (f *fakeTimelineConn) recorded() (probes int, queries []backend.ReadingTimelineQuery) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.probeCalls, slices.Clone(f.queries)
}

type timelineTestEnv struct {
	t     *testing.T
	a     *app
	queue chan func()
}

func newTimelineTestEnv(t *testing.T, conn backend.Conn, now time.Time) *timelineTestEnv {
	t.Helper()
	e := &timelineTestEnv{t: t, queue: make(chan func(), 64)}
	ctx, cancel := context.WithCancel(context.Background())
	a := &app{
		post: func(fn func()) {
			e.queue <- fn
		},
		cfg:        loadConfig(t.TempDir()),
		conn:       conn,
		sessionCtx: ctx,
		stop:       cancel,
		now:        now,
	}
	e.a = a
	t.Cleanup(func() {
		a.resetSession()
		if a.stop != nil {
			a.stop()
		}
		e.waitInflight()
	})
	return e
}

func (e *timelineTestEnv) waitInflight() {
	e.t.Helper()
	for e.a.inflight.Load() > 0 {
		fn := e.waitPost()
		fn()
	}
}

func (e *timelineTestEnv) waitPost() func() {
	e.t.Helper()
	select {
	case fn := <-e.queue:
		return fn
	case <-time.After(5 * time.Second):
		e.t.Fatal("timed out waiting for posted callback")
		return nil
	}
}

func (e *timelineTestEnv) runOne() {
	e.t.Helper()
	fn := e.waitPost()
	fn()
}

func TestReadingTimelineScopeKeyNoCollision(t *testing.T) {
	w := timelineScopeWork(7)
	m := timelineScopeManga(7)
	if w == m {
		t.Fatal("WorkID and MangaID with same numeric value must not collide")
	}
	if !w.valid() || !w.isWork() || !m.valid() || m.isWork() {
		t.Fatalf("unexpected scope flags: w=%+v m=%+v", w, m)
	}
	if (timelineScope{}).valid() || (timelineScope{WorkID: 1, MangaID: 1}).valid() {
		t.Fatal("invalid scopes must report valid()==false")
	}
}

type noTimelineConn struct{ backend.Conn }

func TestReadingTimelineUnsupportedAndAPI5Degradation(t *testing.T) {
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	// 1. Connected backend without ReadingTimeline capability.
	envNoCap := newTimelineTestEnv(t, noTimelineConn{}, now)
	envNoCap.a.loadTimeline(timelineScopeManga(1), timelineRange{}, 0)
	if st := envNoCap.a.timeline; st.status != timelineUnsupported || st.supported || !st.supportKnown || !st.workQueryKnown || st.workQuerySupported {
		t.Fatalf("no-cap state = %+v", st)
	}

	// 2. Backend with ReadingTimelineSupported == false (API < 5).
	connOld := &fakeTimelineConn{
		supportedFn: func(context.Context) (bool, error) { return false, nil },
	}
	envOld := newTimelineTestEnv(t, connOld, now)
	envOld.a.loadTimeline(timelineScopeManga(1), timelineRange{}, 0)
	envOld.runOne()
	if st := envOld.a.timeline; st.status != timelineUnsupported || st.supported || !st.supportKnown {
		t.Fatalf("API<5 state = %+v", st)
	}
	if _, qs := connOld.recorded(); len(qs) != 0 {
		t.Fatalf("API<5 must not issue timeline query, got %d", len(qs))
	}

	// 3. API 5-6: WorkID returns ErrNotSupported, degrades cleanly to fallbackMangaID
	// and continues cursor pagination on the fallback single-manga scope.
	visit1 := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{ID: "v1", Chapter: 11, Started: now.Add(-time.Hour), Active: time.Minute},
		MangaID:        42,
		SourceID:       "10",
	}
	visit2 := backend.ReadingVisit{
		ReadingSession: backend.ReadingSession{ID: "v2", Chapter: 12, Started: now.Add(-2 * time.Hour), Active: 2 * time.Minute},
		MangaID:        42,
		SourceID:       "10",
	}
	connAPI5 := &fakeTimelineConn{
		supportedFn: func(context.Context) (bool, error) { return true, nil },
		queryFn: func(_ context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
			if q.WorkID > 0 {
				return backend.Page[backend.ReadingVisit]{}, backend.ErrNotSupported
			}
			if q.Cursor == "" {
				return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{visit1}, Next: "c2", Total: -1}, nil
			}
			return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{visit1, visit2}, Next: "", Total: -1}, nil
		},
	}
	env5 := newTimelineTestEnv(t, connAPI5, now)
	env5.a.loadTimeline(timelineScopeWork(99), timelineRange{}, 42)
	if env5.a.timeline.status != timelineLoading {
		t.Fatalf("expected loading, got %s", env5.a.timeline.status)
	}
	env5.runOne()
	st := env5.a.timeline
	if st.status != timelineReady || !st.supported || !st.workQueryKnown || st.workQuerySupported || !st.degradedToManga {
		t.Fatalf("API 5-6 degraded state = %+v", st)
	}
	if st.activeScope != timelineScopeManga(42) || st.requestedScope != timelineScopeWork(99) {
		t.Fatalf("scopes = active:%+v requested:%+v", st.activeScope, st.requestedScope)
	}
	if st.timeline.FirstReadKnown {
		t.Fatal("partial page 1 must keep FirstReadKnown==false")
	}

	// Cursor pagination continues on fallback MangaID and deduplicates visit1.
	env5.a.loadMoreTimeline()
	env5.runOne()
	if st.status != timelineReady || st.next != "" || st.timeline.TotalVisits != 2 || !st.timeline.FirstReadKnown {
		t.Fatalf("after page 2: status=%s next=%q total=%d firstKnown=%v", st.status, st.next, st.timeline.TotalVisits, st.timeline.FirstReadKnown)
	}

	// Subsequent WorkID query with fallback skips redundant WorkID RPC.
	beforeProbes, beforeQs := connAPI5.recorded()
	env5.a.loadTimeline(timelineScopeWork(99), timelineRange{}, 42)
	env5.runOne()
	afterProbes, afterQs := connAPI5.recorded()
	if afterProbes != beforeProbes {
		t.Fatalf("redundant probe call: %d -> %d", beforeProbes, afterProbes)
	}
	if len(afterQs) != len(beforeQs)+1 || afterQs[len(afterQs)-1].WorkID != 0 || afterQs[len(afterQs)-1].MangaID != 42 {
		t.Fatalf("expected direct single-manga fallback, got %+v", afterQs[len(beforeQs):])
	}

	// 4. API 5-6 WorkID query with NO fallback reports timelineUnsupported while
	// keeping supported==true and workQuerySupported==false; later MangaID succeeds.
	connAPI5NoFB := &fakeTimelineConn{
		queryFn: func(_ context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
			if q.WorkID > 0 {
				return backend.Page[backend.ReadingVisit]{}, backend.ErrNotSupported
			}
			return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{visit1}, Total: -1}, nil
		},
	}
	envNoFB := newTimelineTestEnv(t, connAPI5NoFB, now)
	envNoFB.a.loadTimeline(timelineScopeWork(7), timelineRange{}, 0)
	envNoFB.runOne()
	if st := envNoFB.a.timeline; st.status != timelineUnsupported || !st.supported || !st.workQueryKnown || st.workQuerySupported {
		t.Fatalf("no-fallback state = %+v", st)
	}
	envNoFB.a.loadTimeline(timelineScopeManga(42), timelineRange{}, 0)
	envNoFB.runOne()
	if st := envNoFB.a.timeline; st.status != timelineReady || st.workQuerySupported {
		t.Fatalf("manga query after unsupported work = %+v", st)
	}

	// 5. API 7 WorkID query succeeds.
	connAPI7 := &fakeTimelineConn{
		queryFn: func(_ context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
			if q.WorkID != 99 {
				t.Fatalf("expected WorkID 99, got %+v", q)
			}
			return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{visit1}, Total: -1}, nil
		},
	}
	env7 := newTimelineTestEnv(t, connAPI7, now)
	env7.a.loadTimeline(timelineScopeWork(99), timelineRange{}, 42)
	env7.runOne()
	if st := env7.a.timeline; st.status != timelineReady || !st.workQueryKnown || !st.workQuerySupported || st.degradedToManga {
		t.Fatalf("API 7 state = %+v", st)
	}
}

func TestReadingTimelinePaginationEmptyRetryAndDateRange(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, loc)
	v1 := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "p1", Chapter: 1, Started: now.Add(-time.Hour), Active: time.Minute}, MangaID: 5}
	v2 := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "p2", Chapter: 2, Started: now.Add(-2 * time.Hour), Active: 2 * time.Minute}, MangaID: 5}

	var mu sync.Mutex
	failPage2 := true
	returnEmpty := false
	sameCursor := false
	conn := &fakeTimelineConn{
		queryFn: func(_ context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
			mu.Lock()
			fp2, re, sc := failPage2, returnEmpty, sameCursor
			if q.Cursor != "" && fp2 {
				failPage2 = false
			}
			mu.Unlock()
			if re {
				return backend.Page[backend.ReadingVisit]{Total: -1}, nil
			}
			if q.Cursor == "" {
				return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{v1}, Next: "cur-2", Total: -1}, nil
			}
			if fp2 {
				return backend.Page[backend.ReadingVisit]{}, errors.New("temporary failure")
			}
			next := ""
			if sc {
				next = q.Cursor
			}
			return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{v2}, Next: next, Total: -1}, nil
		},
	}

	env := newTimelineTestEnv(t, conn, now)
	env.a.loadTimeline(timelineScopeManga(5), timelineRange{}, 0)
	env.runOne()
	if st := env.a.timeline; st.status != timelineReady || st.next != "cur-2" {
		t.Fatalf("page 1 state = %+v", st)
	}

	// Page 2 failure keeps page 1 visits and next cursor; retry succeeds.
	env.a.loadMoreTimeline()
	if env.a.timeline.status != timelineLoadingMore {
		t.Fatalf("expected loadingMore, got %s", env.a.timeline.status)
	}
	env.runOne()
	if st := env.a.timeline; st.status != timelineFailed || st.next != "cur-2" || len(st.visits) != 1 || st.timeline.FirstReadKnown {
		t.Fatalf("failed page 2 state = %+v", st)
	}
	mu.Lock()
	sameCursor = true
	mu.Unlock()
	env.a.retryTimeline()
	env.runOne()
	// An identical cursor returned by the server stops paging to prevent an infinite
	// loop, but the history may continue, so it surfaces as a retryable failure.
	if st := env.a.timeline; st.status != timelineFailed || st.err == nil || st.next != "" || len(st.visits) != 2 || st.timeline.Complete {
		t.Fatalf("retried page 2 state = %+v", st)
	}

	// Bounded local-day range keeps FirstReadKnown == false even with Next == "".
	mu.Lock()
	returnEmpty = false
	sameCursor = false
	mu.Unlock()
	dayRange := timelineLocalDayRange(now, now, loc)
	env.a.setTimelineRange(dayRange)
	env.runOne()
	if st := env.a.timeline; st.status != timelineReady || st.timeline.FirstReadKnown {
		t.Fatalf("bounded range must keep FirstReadKnown==false: %+v", st.timeline)
	}
	_, qs := conn.recorded()
	last := qs[len(qs)-1]
	wantSince := time.Date(2026, 11, 10, 0, 0, 0, 0, loc)
	wantUntil := wantSince.AddDate(0, 0, 1)
	if !last.Since.Equal(wantSince) || !last.Until.Equal(wantUntil) {
		t.Fatalf("range query = [%v, %v), want [%v, %v)", last.Since, last.Until, wantSince, wantUntil)
	}

	// Empty result transitions explicitly to timelineEmpty.
	mu.Lock()
	returnEmpty = true
	mu.Unlock()
	env.a.loadTimeline(timelineScopeManga(5), timelineRange{}, 0)
	env.runOne()
	if st := env.a.timeline; st.status != timelineEmpty || st.timeline.FirstReadKnown {
		t.Fatalf("empty state = %+v", st)
	}
}

func TestReadingTimelineOutOfOrderCancelAndResetSession(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	req1Started := make(chan struct{})
	req1Release := make(chan struct{})
	req2Started := make(chan struct{})
	req2Release := make(chan struct{})

	vOld := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "old", Chapter: 1, Started: now}, MangaID: 1}
	vNew := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "new", Chapter: 2, Started: now}, MangaID: 2}

	var callCount sync.Mutex
	calls := 0
	conn := &fakeTimelineConn{
		queryFn: func(_ context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
			callCount.Lock()
			calls++
			n := calls
			callCount.Unlock()
			switch n {
			case 1:
				close(req1Started)
				<-req1Release
				return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{vOld}, Total: -1}, nil
			case 2:
				close(req2Started)
				<-req2Release
				return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{vNew}, Total: -1}, nil
			default:
				return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{vOld}, Total: -1}, nil
			}
		},
	}

	env := newTimelineTestEnv(t, conn, now)
	// First request starts and blocks.
	env.a.loadTimeline(timelineScopeManga(1), timelineRange{}, 0)
	<-req1Started
	// Second request supersedes the first.
	env.a.loadTimeline(timelineScopeManga(2), timelineRange{}, 0)
	<-req2Started
	// Finish second request first, then release first request so its callback arrives late.
	close(req2Release)
	env.runOne()
	close(req1Release)
	env.waitInflight()
	if st := env.a.timeline; st.status != timelineReady || len(st.visits) != 1 || st.visits[0].ID != "new" {
		t.Fatalf("out-of-order response overwrote newer state: %+v", st)
	}

	// Cancel reverts loading to unloaded cleanly.
	cancelStarted := make(chan struct{})
	cancelRelease := make(chan struct{})
	conn.mu.Lock()
	conn.queryFn = func(_ context.Context, _ backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
		close(cancelStarted)
		<-cancelRelease
		return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{vOld}, Total: -1}, nil
	}
	conn.mu.Unlock()
	env.a.loadTimeline(timelineScopeManga(3), timelineRange{}, 0)
	<-cancelStarted
	env.a.cancelTimeline()
	if st := env.a.timeline; st.status != timelineUnloaded {
		t.Fatalf("after cancelTimeline: status=%s, want unloaded", st.status)
	}
	close(cancelRelease)
	env.waitInflight()
	if st := env.a.timeline; st.status != timelineUnloaded || len(st.visits) != 0 {
		t.Fatalf("late cancelled response applied: %+v", st)
	}

	// resetSession clears state and discards late responses across accounts.
	resetStarted := make(chan struct{})
	resetRelease := make(chan struct{})
	conn.mu.Lock()
	conn.queryFn = func(_ context.Context, _ backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
		close(resetStarted)
		<-resetRelease
		return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{vNew}, Total: -1}, nil
	}
	conn.mu.Unlock()
	env.a.loadTimeline(timelineScopeManga(4), timelineRange{}, 0)
	<-resetStarted
	oldGen := env.a.gen
	env.a.resetSession()
	if env.a.timeline != nil || env.a.gen == oldGen {
		t.Fatalf("resetSession did not clear timeline or advance gen")
	}
	close(resetRelease)
	env.waitInflight()
	if env.a.timeline != nil {
		t.Fatalf("stale session response leaked after resetSession: %+v", env.a.timeline)
	}
}

func TestReadingTimelineChangeInvalidation(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	v := backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: "a", Chapter: 1, Started: now}, MangaID: 5}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	block := false
	var mu sync.Mutex
	conn := &fakeTimelineConn{
		queryFn: func(_ context.Context, _ backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
			mu.Lock()
			b := block
			mu.Unlock()
			if b {
				started <- struct{}{}
				<-release
			}
			return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{v}, Total: -1}, nil
		},
	}

	env := newTimelineTestEnv(t, conn, now)
	env.a.loadTimeline(timelineScopeManga(5), timelineRange{}, 0)
	env.runOne()
	if env.a.timeline.status != timelineReady || env.a.timeline.stale {
		t.Fatalf("initial state = %+v", env.a.timeline)
	}

	// Change.Manga marks timeline stale via applyChanges.
	env.a.changes.Change = backend.Change{Manga: []int{5}}
	env.a.applyChanges()
	if !env.a.timeline.stale {
		t.Fatal("Change.Manga did not mark timeline stale")
	}
	env.waitInflight()

	// refreshTimelineIfStale reloads and clears stale.
	env.a.refreshTimelineIfStale()
	env.runOne()
	if env.a.timeline.stale || env.a.timeline.status != timelineReady {
		t.Fatalf("after refreshTimelineIfStale: %+v", env.a.timeline)
	}

	// Change.AllManga while loading cancels the in-flight fetch and marks stale.
	mu.Lock()
	block = true
	mu.Unlock()
	env.a.loadTimeline(timelineScopeManga(5), timelineRange{}, 0)
	<-started
	env.a.changes.Change = backend.Change{AllManga: true}
	env.a.applyChanges()
	if !env.a.timeline.stale || env.a.timeline.status != timelineUnloaded {
		t.Fatalf("Change.AllManga during load = %+v", env.a.timeline)
	}
	close(release)
	env.waitInflight()
	if env.a.timeline.status != timelineUnloaded || !env.a.timeline.stale {
		t.Fatalf("stale in-flight response applied after Change.AllManga: %+v", env.a.timeline)
	}
}

func TestReaderStartLandingPageLeavesLastPageAndRewindUntouched(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 6
	ch1 := apitest.ChapterID(2, 1)
	h.fake.SetChapter(ch1, apitest.Chapter{Order: 1, Name: "第 1 话", LastPage: 1, Read: true})
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library loaded", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil })

	var d *detail
	act(func() {
		m := h.a.mangaByID(2)
		d = &detail{
			m: m,
			chapters: []chapter{
				{id: ch1, order: 1, name: "第 1 话", pages: 6, lastPage: 1, read: true},
			},
		}
		h.a.openReaderAt(d, 0, "", readerStart{alone: true, landingPage: 4, hasLandingPage: true})
	})()
	h.until("reader opens on landing page 5/6", func() bool {
		return h.a.screen == screenReader && h.a.reader != nil && h.a.reader.index == 4
	})
	if d.chapters[0].lastPage != 1 {
		t.Fatalf("landingPage mutated ch.lastPage: got %d, want 1", d.chapters[0].lastPage)
	}
	if h.a.reader.rewind != nil {
		t.Fatalf("landingPage abused r.rewind: %+v", h.a.reader.rewind)
	}

	// Out-of-bounds landingPage falls back cleanly to normal opening behavior.
	act(func() {
		h.a.closeReader()
		d2 := &detail{
			m: h.a.mangaByID(2),
			chapters: []chapter{
				{id: ch1, order: 1, name: "第 1 话", pages: 6, lastPage: 2, read: false},
			},
		}
		h.a.openReaderAt(d2, 0, "", readerStart{alone: true, landingPage: 99, hasLandingPage: true})
	})()
	h.until("out-of-bounds falls back to ch.lastPage", func() bool {
		return h.a.screen == screenReader && h.a.reader != nil && h.a.reader.index == 2
	})
}

func TestOpenTimelineVisitReusesRewindAndPreservesProgress(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 5, 5
	at := time.Now().Add(-time.Hour).Unix()
	for k := 1; k <= 3; k++ {
		h.fake.SetChapter(apitest.ChapterID(2, k), apitest.Chapter{Order: k, Name: "第 " + string(rune('0'+k)) + " 话", Read: false, LastPage: 0, LastReadAt: at - 100})
	}
	h.fake.SetChapter(apitest.ChapterID(2, 4), apitest.Chapter{Order: 4, Name: "第 4 话", Read: false, LastPage: 3, LastReadAt: at})
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library loaded", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil })

	writesBefore := progressWrites(h)
	target := timeline.Target{
		MangaID:   2,
		SourceID:  "1",
		ChapterID: apitest.ChapterID(2, 2),
		Page:      3,
		HasPage:   true,
	}
	done := false
	act(func() {
		h.a.openTimelineVisit(target, "", func() { done = true })
	})()
	h.until("opened earlier chapter 2 at page 4 with rewind", func() bool {
		return done && h.a.screen == screenReader && h.a.reader != nil && h.a.reader.here().id == target.ChapterID && h.a.reader.index == 3 && h.a.reader.rewind != nil
	})
	if o := h.a.reader.rewind.Origin; o.Chapter != apitest.ChapterID(2, 4) || o.Page != 3 {
		t.Fatalf("unexpected rewind origin: %+v", o)
	}
	if got := h.a.reader.here().chapter().lastPage; got != 0 {
		t.Fatalf("openTimelineVisit mutated ch.lastPage: got %d, want 0", got)
	}
	h.settle()
	if got := progressWrites(h); got != writesBefore {
		t.Fatalf("look-back timeline jump wrote progress %d times: %+v", got-writesBefore, h.fake.Writes())
	}

	// Jumping while already inside the reader to chapter 1 page 2 keeps the same rewind origin.
	target2 := timeline.Target{
		MangaID:   2,
		SourceID:  "1",
		ChapterID: apitest.ChapterID(2, 1),
		Page:      2,
		HasPage:   true,
	}
	done2 := false
	act(func() {
		h.a.openTimelineVisit(target2, "", func() { done2 = true })
	})()
	h.until("jumped in-reader to chapter 1 page 3", func() bool {
		return done2 && h.a.reader != nil && h.a.reader.here().id == target2.ChapterID && h.a.reader.index == 2
	})
	if o := h.a.reader.rewind.Origin; o.Chapter != apitest.ChapterID(2, 4) || o.Page != 3 {
		t.Fatalf("in-reader jump changed rewind origin: %+v", o)
	}

	// Existing saved rewind in rewindStore is NOT overwritten on a fresh open.
	existing := rewind.Entry{
		Origin: rewind.Spot{Manga: 2, Chapter: apitest.ChapterID(2, 5), Page: 1, Name: "第 5 话"},
		At:     rewind.Spot{Manga: 2, Chapter: apitest.ChapterID(2, 2), Page: 0, Name: "第 2 话"},
	}
	act(func() {
		h.a.closeReader()
		if err := h.a.rewindStore().Put(h.a.rewindKey(), 2, existing); err != nil {
			t.Fatalf("put existing rewind: %v", err)
		}
	})()
	done3 := false
	act(func() {
		h.a.openTimelineVisit(target, "", func() { done3 = true })
	})()
	h.until("reopened with existing rewind preserved", func() bool {
		return done3 && h.a.screen == screenReader && h.a.reader != nil && h.a.reader.here().id == target.ChapterID && h.a.reader.index == 3 && h.a.reader.rewind != nil
	})
	if o := h.a.reader.rewind.Origin; o.Chapter != existing.Origin.Chapter || o.Page != existing.Origin.Page {
		t.Fatalf("existing rewind was overwritten: got %+v, want %+v", o, existing.Origin)
	}
}

func TestReadingTimelineDisconnectedDoesNotCacheUnsupported(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	env := newTimelineTestEnv(t, nil, now)
	env.a.loadTimeline(timelineScopeManga(1), timelineRange{}, 0)
	st := env.a.timeline
	if st.status != timelineFailed || st.supportKnown || st.workQueryKnown {
		t.Fatalf("nil conn must fail without caching unsupported: %+v", st)
	}

	// Connecting afterwards still probes and succeeds.
	conn := &fakeTimelineConn{}
	env.a.conn = conn
	env.a.loadTimeline(timelineScopeManga(1), timelineRange{}, 0)
	env.runOne()
	if st := env.a.timeline; st.status != timelineEmpty || !st.supported || !st.supportKnown {
		t.Fatalf("after reconnect expected empty supported state, got %+v", st)
	}

	// Nil sessionCtx also reports timelineFailed without poisoning supportKnown.
	env2 := newTimelineTestEnv(t, conn, now)
	env2.a.sessionCtx = nil
	env2.a.loadTimeline(timelineScopeManga(1), timelineRange{}, 0)
	if st := env2.a.timeline; st.status != timelineFailed || st.supportKnown {
		t.Fatalf("nil sessionCtx must fail without caching unsupported: %+v", st)
	}
}

func TestReadingTimelineCursorCycleAndStaleReload(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	v := func(id string, ch int) backend.ReadingVisit {
		return backend.ReadingVisit{ReadingSession: backend.ReadingSession{ID: id, Chapter: ch, Started: now}, MangaID: 5}
	}
	var mu sync.Mutex
	failNext := false
	conn := &fakeTimelineConn{
		queryFn: func(_ context.Context, q backend.ReadingTimelineQuery) (backend.Page[backend.ReadingVisit], error) {
			mu.Lock()
			fn := failNext
			failNext = false
			mu.Unlock()
			if fn {
				return backend.Page[backend.ReadingVisit]{}, errors.New("boom")
			}
			switch q.Cursor {
			case "":
				return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{v("p1", 1)}, Next: "c1", Total: -1}, nil
			case "c1":
				return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{v("p2", 2)}, Next: "c2", Total: -1}, nil
			case "c2":
				return backend.Page[backend.ReadingVisit]{Items: []backend.ReadingVisit{v("p3", 3)}, Next: "c1", Total: -1}, nil
			default:
				t.Fatalf("unexpected cursor %q", q.Cursor)
				return backend.Page[backend.ReadingVisit]{}, nil
			}
		},
	}

	env := newTimelineTestEnv(t, conn, now)
	env.a.loadTimeline(timelineScopeManga(5), timelineRange{}, 0)
	env.runOne() // "" -> c1
	env.a.loadMoreTimeline()
	env.runOne() // c1 -> c2
	env.a.loadMoreTimeline()
	env.runOne() // c2 -> c1 (cycle detected!)
	if st := env.a.timeline; st.next != "" || len(st.visits) != 3 {
		t.Fatalf("cycle c1->c2->c1 was not stopped: status=%s next=%q visits=%d", st.status, st.next, len(st.visits))
	}
	// A cycle is not exhaustion: older records may be missing, so the unbounded
	// aggregate stays incomplete and the stop surfaces as a retryable failure.
	if st := env.a.timeline; st.status != timelineFailed || st.err == nil {
		t.Fatalf("cycle should surface a pagination failure: status=%s err=%v", st.status, st.err != nil)
	}
	if tl := env.a.timeline.timeline; tl.Complete || tl.FirstReadKnown {
		t.Fatalf("cycle marked the timeline complete: complete=%v firstReadKnown=%v", tl.Complete, tl.FirstReadKnown)
	}
	for _, d := range env.a.timeline.timeline.Days {
		for _, e := range d.Visits {
			if !e.Reread && !e.RereadUnknown {
				t.Fatalf("cycle cleared the unknown-reread flag on %+v", e)
			}
		}
	}
	_, beforeRetry := conn.recorded()
	env.a.retryTimeline()
	env.runOne()
	_, afterRetry := conn.recorded()
	if got := afterRetry[len(afterRetry)-1].Cursor; got != "" || len(afterRetry) != len(beforeRetry)+1 {
		t.Fatalf("retry after a cursor cycle should reload from the first page, got cursor %q", got)
	}

	// loadMoreTimeline when stale reloads from page 1 (Cursor == "").
	env.a.loadTimeline(timelineScopeManga(5), timelineRange{}, 0)
	env.runOne() // "" -> c1
	env.a.markTimelineStale()
	_, before := conn.recorded()
	env.a.loadMoreTimeline()
	env.runOne()
	_, after := conn.recorded()
	if got := after[len(after)-1].Cursor; got != "" || len(after) != len(before)+1 {
		t.Fatalf("stale loadMoreTimeline should restart at empty cursor, got %q", got)
	}

	// retryTimeline when stale reloads from page 1 instead of retrying stale cursor.
	mu.Lock()
	failNext = true
	mu.Unlock()
	env.a.loadMoreTimeline()
	env.runOne() // fails on c1
	if env.a.timeline.status != timelineFailed || env.a.timeline.next != "c1" {
		t.Fatalf("expected failed on c1, got %+v", env.a.timeline)
	}
	env.a.markTimelineStale()
	_, before = conn.recorded()
	env.a.retryTimeline()
	env.runOne()
	_, after = conn.recorded()
	if got := after[len(after)-1].Cursor; got != "" || len(after) != len(before)+1 {
		t.Fatalf("stale retryTimeline should restart at empty cursor, got %q", got)
	}

	// readingSent(err == nil) marks timeline stale.
	if env.a.timeline.stale {
		t.Fatal("timeline should be fresh after reload")
	}
	env.a.readingSent(readingEntry{s: backend.ReadingSession{ID: "s1"}}, nil)
	if !env.a.timeline.stale {
		t.Fatal("readingSent(err==nil) did not mark timeline stale")
	}

	// ch.Meta marks timeline stale via applyChanges.
	env.a.refreshTimelineIfStale()
	env.runOne()
	env.a.changes.Change = backend.Change{Meta: true}
	env.a.applyChanges()
	if !env.a.timeline.stale {
		t.Fatal("Change.Meta did not mark timeline stale")
	}
	env.waitInflight()
}

func TestOpenTimelineVisitLandingOnlyProtectsProgress(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 5, 12
	ch5 := apitest.ChapterID(2, 5)
	h.fake.SetChapter(ch5, apitest.Chapter{Order: 5, Name: "第 5 话", LastPage: 10, Read: false})
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library loaded", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil })

	// 1. Cold open unread ch5 (lastPage=10) at recorded timeline page 2 -> zero SaveProgress.
	writes := progressWrites(h)
	done := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: ch5, Page: 2, HasPage: true}, "", func() { done = true })
	})()
	h.until("opened ch5 at page 2", func() bool {
		return done && h.a.screen == screenReader && h.a.reader != nil && h.a.reader.index == 2
	})
	h.settle()
	if !h.a.reader.landingOnly {
		t.Fatal("expected landingOnly to stay true on timeline landing")
	}
	if got := h.a.reader.here().chapter().lastPage; got != 10 {
		t.Fatalf("lastPage mutated: got %d, want 10", got)
	}
	if got := progressWrites(h); got != writes {
		t.Fatalf("cold open timeline landing wrote progress %d times: %+v", got-writes, h.fake.Writes())
	}

	// 2. Same-chapter jump to page 4 -> zero SaveProgress; negative page ignored.
	done2 := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: ch5, Page: -1, HasPage: true}, "", func() { done2 = true })
	})()
	h.until("negative page ignored", func() bool { return done2 && h.a.reader.index == 2 })

	done3 := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: ch5, Page: 4, HasPage: true}, "", func() { done3 = true })
	})()
	h.until("same-chapter jump to page 4", func() bool { return done3 && h.a.reader.index == 4 })
	h.settle()
	if got := progressWrites(h); got != writes {
		t.Fatalf("same-chapter timeline jump wrote progress %d times: %+v", got-writes, h.fake.Writes())
	}

	// 3. Landing directly on the last page (page 11 of 12) does NOT mark read.
	act(func() { h.a.leaveReader() })()
	done4 := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: ch5, Page: 11, HasPage: true}, "", func() { done4 = true })
	})()
	h.until("landed on last page", func() bool {
		return done4 && h.a.screen == screenReader && h.a.reader != nil && h.a.reader.index == 11
	})
	h.settle()
	if st := h.fake.ChapterState(ch5); st.Read || st.LastPage != 10 {
		t.Fatalf("landing on last page changed server state: %+v", st)
	}
	if got := progressWrites(h); got != writes {
		t.Fatalf("landing on last page wrote progress %d times: %+v", got-writes, h.fake.Writes())
	}

	// 4. An explicit user page turn clears landingOnly and resumes progress reporting.
	h.tt.Key(0, ui.KeyPageUp)
	h.until("turned off landing page", func() bool { return h.a.reader.index == 10 && !h.a.reader.landingOnly })
}

// A jump from an open reader to a later, unread chapter gets no look-back, so the
// read-only landing must survive the chapter replacement: landing on the last
// page neither moves the saved page nor marks the chapter read.
func TestOpenTimelineVisitLaterChapterKeepsLandingProtection(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 5, 12
	ch3, ch5 := apitest.ChapterID(2, 3), apitest.ChapterID(2, 5)
	h.fake.SetChapter(ch3, apitest.Chapter{Order: 3, Name: "第 3 话", LastPage: 2})
	h.fake.SetChapter(ch5, apitest.Chapter{Order: 5, Name: "第 5 话", LastPage: 4})
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library loaded", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil })

	done := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: ch3, Page: 2, HasPage: true}, "", func() { done = true })
	})()
	h.until("opened chapter 3 at page 3", func() bool {
		return done && h.a.screen == screenReader && h.a.reader != nil && h.a.reader.here().id == ch3 && h.a.reader.index == 2
	})
	h.settle()

	ch5Writes := func() int {
		n := 0
		for _, w := range h.fake.Writes() {
			if w.Op == "SaveProgress" && slices.Contains(w.IDs, ch5) {
				n++
			}
		}
		return n
	}
	done2 := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: ch5, Page: 11, HasPage: true}, "", func() { done2 = true })
	})()
	h.until("jumped to the last page of chapter 5", func() bool {
		r := h.a.reader
		return done2 && r != nil && r.here().id == ch5 && r.index == 11 && len(r.fetching) == 0
	})
	h.settle()
	if r := h.a.reader; !r.landingOnly || r.rewind != nil {
		t.Fatalf("later-chapter jump lost its read-only landing: landingOnly=%v rewind=%+v", r.landingOnly, r.rewind)
	}
	if st := h.fake.ChapterState(ch5); st.Read || st.LastPage != 4 {
		t.Fatalf("later-chapter jump changed the saved place: %+v", st)
	}
	if n := ch5Writes(); n != 0 {
		t.Fatalf("later-chapter jump wrote progress %d times: %+v", n, h.fake.Writes())
	}

	// Turning a page is reading again, so progress follows from there.
	h.tt.Key(0, ui.KeyPageUp)
	h.until("turned off the landing page", func() bool { return h.a.reader.index == 10 && !h.a.reader.landingOnly })
	h.until("progress written after the turn", func() bool { return ch5Writes() > 0 })
}

func TestOpenTimelineVisitMultiSourceOriginAndCrossMangaLeave(t *testing.T) {
	// Multi-source sibling edition origin lookup.
	dMain := &detail{
		m: &manga{id: 10},
		chapters: []chapter{
			{id: 101, order: 1, number: 1, name: "Ch 1", lastReadAt: 100},
			{id: 102, order: 2, number: 2, name: "Ch 2", lastReadAt: 200},
		},
		work: &workDetail{
			others: map[int]*detail{
				20: {
					m: &manga{id: 20},
					chapters: []chapter{
						{id: 201, order: 1, number: 1, name: "S2 Ch 1", read: true, lastPage: 4, lastReadAt: 900},
						{id: 205, order: 5, number: 5, name: "S2 Ch 5", lastPage: 3, lastReadAt: 500},
					},
				},
			},
		},
	}
	got := timelineLookBackOrigin(dMain, dMain, 1, 1, true)
	if got == nil || got.Origin.Manga != 20 || got.Origin.Chapter != 205 || got.Origin.Page != 3 {
		t.Fatalf("expected sibling Ch 5 (manga 20) as origin, got %+v", got)
	}

	// Cross-manga jump calls leaveReader on Manga A before opening Manga B.
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 5
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library loaded", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil && h.a.mangaByID(3) != nil })

	doneA := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: apitest.ChapterID(2, 1), Page: 1, HasPage: true}, "", func() { doneA = true })
	})()
	h.until("opened manga 2", func() bool { return doneA && h.a.reader != nil && h.a.reader.d.m.id == 2 })
	var readerA *reader
	act(func() {
		readerA = h.a.reader
		h.a.reading.visit = readsession.Start("visit-a", apitest.ChapterID(2, 1), 5, time.Now(), true)
	})()

	doneB := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 3, SourceID: "1", ChapterID: apitest.ChapterID(3, 1), Page: 2, HasPage: true}, "", func() { doneB = true })
	})()
	if h.a.reader == readerA || h.a.reading.visit != nil {
		t.Fatal("jumping from Manga A to Manga B must call leaveReader() before opening Manga B")
	}
	h.until("opened manga 3", func() bool { return doneB && h.a.reader != nil && h.a.reader.d.m.id == 3 && h.a.reader.index == 2 })
}

// A cold timeline jump opens on a fresh detail that knows only its own edition.
// When the saved place is in a sibling edition, the look-back is chosen once that
// edition's chapters load, and the landing writes nothing in the meantime.
func TestOpenTimelineVisitColdFindsSiblingOrigin(t *testing.T) {
	book := unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	for k := range book.Manga {
		chs := book.Manga[k].Chapters
		for j := range chs {
			chs[j].ChapterNumber = float32(int64(len(chs)) - chs[j].SourceOrder)
		}
	}
	u := newUnifiedHarness(t, book)
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	chapterID := func(k int, name string) int {
		md := u.a.detail.member(u.ids[k])
		i := slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == name })
		if i < 0 {
			t.Fatalf("source %d has no %s", k, name)
		}
		return md.chapters[i].id
	}
	saved, target := chapterID(1, "第 12 话"), chapterID(0, "第5话")
	if _, err := u.a.conn.SaveProgress(t.Context(), backend.Progress{Chapter: saved, Page: 1, At: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}

	done := false
	act(func() {
		u.a.openTimelineVisit(timeline.Target{MangaID: u.ids[0], ChapterID: target, Page: 1, HasPage: true}, "", func() { done = true })
	})()
	u.until("opened the earlier edition's chapter 5 at page 2", func() bool { return done && u.reading(0, "第5话", 2) })
	u.until("look-back to the sibling edition's saved place", func() bool {
		r := u.a.reader
		return r != nil && r.rewind != nil && r.lookBackAt == nil
	})
	if o := u.a.reader.rewind.Origin; o.Manga != u.ids[1] || o.Chapter != saved || o.Page != 1 {
		t.Fatalf("look-back origin = %+v, want manga %d chapter %d page 1", o, u.ids[1], saved)
	}
	if e, ok := u.a.rewindStore().Get(u.a.rewindKey(), u.ids[0]); !ok || e.Origin.Chapter != saved {
		t.Fatalf("look-back was not saved: %+v %v", e, ok)
	}
	u.settle()
	if read, last, at := u.state(0, "第5话"); read || last != 0 || at {
		t.Fatalf("timeline landing wrote progress: read=%v page %d, has reading time=%v", read, last, at)
	}
}

func TestOpenTimelineVisitRevertsTentativeRewindOnFailure(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 4, 5
	at := time.Now().Add(-time.Hour).Unix()
	h.fake.SetChapter(apitest.ChapterID(2, 3), apitest.Chapter{Order: 3, Name: "第 3 话", LastPage: 2, LastReadAt: at})
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("library loaded", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil })

	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 3 话", zh.DetailPageProgressUnknownTotal(3)))
	h.until("opened chapter 3", func() bool {
		return h.a.screen == screenReader && h.a.reader != nil && h.a.reader.here().id == apitest.ChapterID(2, 3)
	})

	// Drop connections so loading chapter 1 fails.
	h.down.Store(true)
	done := false
	act(func() {
		h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: apitest.ChapterID(2, 1), Page: 2, HasPage: true}, "", func() { done = true })
	})()
	h.until("failed jump reverted tentative rewind", func() bool {
		return done && h.a.reader != nil && h.a.reader.rewindPending == nil && h.a.reader.rewind == nil
	})
	if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
		t.Fatal("failed chapter replacement must not persist rewind entry")
	}
}

// Turning a page in the original chapter while a timeline jump back loads is
// still reading there: it must neither move nor save the look-back that only
// starts once the earlier chapter replaces the pages.
func TestOpenTimelineVisitPageTurnWhileLoadingKeepsTentativeRewind(t *testing.T) {
	for _, fail := range []bool{true, false} {
		t.Run(map[bool]string{true: "failed", false: "loaded"}[fail], func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages = 4, 5
			ch1, ch3 := apitest.ChapterID(2, 1), apitest.ChapterID(2, 3)
			h.fake.SetChapter(ch3, apitest.Chapter{Order: 3, Name: "第 3 话", LastPage: 2, LastReadAt: time.Now().Add(-time.Hour).Unix()})
			h.a.cfg.Reading = "ltr"
			h.connect()
			h.until("library loaded", func() bool { return h.a.libraryLoaded && h.a.mangaByID(2) != nil })
			h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 3 话", zh.DetailPageProgressUnknownTotal(3)))
			h.until("opened chapter 3 at page 3", func() bool { return h.reading("第 3 话", 3) })
			h.settle()

			release := h.fake.Hold("ChapterPages")
			defer release()
			h.fake.SetFailOperation("ChapterPages", fail)
			done := false
			act(func() {
				h.a.openTimelineVisit(timeline.Target{MangaID: 2, SourceID: "1", ChapterID: ch1, Page: 2, HasPage: true}, "", func() { done = true })
			})()
			h.until("chapter 1 loading", func() bool { n, _ := h.fake.Held("ChapterPages"); return done && n > 0 })
			h.tt.Key(0, ui.KeyPageUp)
			h.until("turned back to page 2 while loading", func() bool { return h.reading("第 3 话", 2) })
			h.settle()
			if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
				t.Fatal("a page turn during the jump saved the tentative look-back")
			}
			release()

			if fail {
				h.until("jump failed", func() bool { return len(h.a.reader.fetching) == 0 && h.reading("第 3 话", 2) })
				h.settle()
				if r := h.a.reader; r.rewind != nil {
					t.Fatalf("failed jump left a look-back: %+v", r.rewind)
				}
				if _, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); ok {
					t.Fatal("failed jump left a saved look-back")
				}
				// Reading on in chapter 3 is followed again.
				h.pageDown(2)
				h.until("progress follows chapter 3", func() bool { return h.fake.ChapterState(ch3).LastPage == 3 })
				return
			}
			h.until("chapter 1 opened at page 3", func() bool { return h.reading("第 1 话", 3) && len(h.a.reader.fetching) == 0 })
			h.settle()
			e := h.a.reader.rewind
			if e == nil || e.At.Chapter != ch1 || e.Origin.Chapter != ch3 || e.Origin.Page != 1 {
				t.Fatalf("look-back = %+v, want chapter 1 back to chapter 3 page 2", e)
			}
			if got, ok := h.a.rewindStore().Get(h.a.rewindKey(), 2); !ok || got != *e {
				t.Fatalf("saved look-back = %+v %v, want %+v", got, ok, *e)
			}
		})
	}
}
