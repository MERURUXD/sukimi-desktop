package shiki_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

// 「星海」 has read chapters 1 and 2, with chapter 2 read later. Chapter 3 is unread.
func readTwice() shikitest.Backup {
	b := library()
	star := &b.Manga[0]
	for i := range star.Chapters {
		star.Chapters[i].Read = star.Chapters[i].ChapterNumber <= 2
	}
	star.History = []shikitest.History{{URL: "/m/star/1", LastRead: 1_760_000_000_000}, {URL: "/m/star/2", LastRead: 1_760_000_500_000}}
	return b
}

func seededWith(t *testing.T, b shikitest.Backup) *sk.Session {
	t.Helper()
	s := shikitest.Start(t)
	s.Import(s.Admin(), b)
	return login(t, s, &backend.MemoryTokens{}, nil)
}

func names(reads []backend.Read) (out []string) {
	for _, r := range reads {
		out = append(out, r.Manga.Title+" "+r.Chapter.Name)
	}
	return out
}

func TestHistoryPagesNewestFirstAndStopsAtSince(t *testing.T) {
	se := seededWith(t, readTwice())
	p, err := se.History(ctx, backend.ReadsQuery{Limit: 1})
	if err != nil || !slices.Equal(names(p.Items), []string{"星海 第 2 话"}) || p.Next == "" || p.Total != -1 {
		t.Fatalf("Unexpected first page: %v next=%q total=%d, %v", names(p.Items), p.Next, p.Total, err)
	}
	if r := p.Items[0]; r.Chapter.LastReadAt != 1_760_000_500 || !r.Chapter.Read || r.Manga.Title != "星海" {
		t.Fatalf("Tracking record: %+v", r)
	}
	if p, err = se.History(ctx, backend.ReadsQuery{Cursor: p.Next, Limit: 1}); err != nil || !slices.Equal(names(p.Items), []string{"星海 第 1 话"}) {
		t.Fatalf("Unexpected second page: %v, %v", names(p.Items), err)
	}
	p, err = se.History(ctx, backend.ReadsQuery{Limit: 10, Since: 1_760_000_100})
	if err != nil || !slices.Equal(names(p.Items), []string{"星海 第 2 话"}) || p.Next != "" {
		t.Fatalf("Unexpected history after since: %v next=%q, %v", names(p.Items), p.Next, err)
	}
}

// Shiki removes the history entry without changing the read flag.
func TestHideHistoryKeepsReadState(t *testing.T) {
	se := seededWith(t, readTwice())
	p, _ := se.History(ctx, backend.ReadsQuery{Limit: 10})
	second := p.Items[0].Chapter.ID
	if err := se.HideHistory(ctx, []int{second}, p.Items[0].Chapter.LastReadAt); err != nil {
		t.Fatal(err)
	}
	if p, _ = se.History(ctx, backend.ReadsQuery{Limit: 10}); !slices.Equal(names(p.Items), []string{"星海 第 1 话"}) {
		t.Fatalf("Unexpected history after hiding: %v", names(p.Items))
	}
	d, _ := se.MangaDetail(ctx, p.Items[0].Manga.ID, false)
	if !d.Chapters[1].Read {
		t.Fatal("Hiding history cleared read status as well")
	}
	if err := se.HideHistory(ctx, nil, 0); err != nil {
		t.Fatalf("Hiding nothing failed: %v", err)
	}
}

func TestRecentReadsCarryFirstUnread(t *testing.T) {
	se := seededWith(t, readTwice())
	reads, err := se.RecentReads(ctx)
	if err != nil || len(reads) != 2 {
		t.Fatalf("Unexpected recent reads: %v, %v", names(reads), err)
	}
	r := reads[0]
	if r.Chapter.Name != "第 2 话" || r.Manga.Title != "星海" || r.Manga.Unread != 1 || !r.Manga.InLibrary || r.Manga.SourceName != "虚构图源" {
		t.Fatalf("Unexpected most recent entry: %+v", r)
	}
	if r.FirstUnread == nil || r.FirstUnread.Name != "第 3 话" || r.FirstUnread.Number != 3 {
		t.Fatalf("Unexpected first unread chapter: %+v", r.FirstUnread)
	}
}

func TestUpdatesAndSummaries(t *testing.T) {
	se := seededWith(t, library())
	// Imported chapters belong to the entry's initial fetch and are not updates.
	if p, err := se.Updates(ctx, backend.UpdatesQuery{Limit: 1000}); err != nil || len(p.Items) != 0 || p.Total != -1 {
		t.Fatalf("Unexpected updates: %+v, %v", p, err)
	}
	lib, _ := se.Library(ctx)
	fog := byTitle(t, lib, "雾港")
	got, err := se.MangaSummaries(ctx, []int{fog.ID, 999999})
	if err != nil || len(got) != 1 || got[0].Title != "雾港" || got[0].SourceName != "虚构图源" || !got[0].InLibrary {
		t.Fatalf("Unexpected summary: %+v, %v", got, err)
	}
	if got, err := se.MangaSummaries(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("Unexpected empty summary: %+v, %v", got, err)
	}
}

// After subscribing, observe the update check start and finish on the event stream; completion adds the last-check time.
func TestWatchFollowsLibraryUpdate(t *testing.T) {
	se := seededWith(t, library())
	var mu sync.Mutex
	var lives []bool
	var jobs []backend.UpdateJob
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{Live: func(up bool) { mu.Lock(); lives = append(lives, up); mu.Unlock() },
			Job: func(j backend.UpdateJob) { mu.Lock(); jobs = append(jobs, j); mu.Unlock() }})
	}()
	t.Cleanup(func() { stop(); <-done })
	waitFor(t, "live updates connected", func() bool { mu.Lock(); defer mu.Unlock(); return len(jobs) > 0 && len(lives) > 0 && lives[0] })
	if _, err := se.UpdateLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "check starts and finishes", func() bool {
		mu.Lock()
		defer mu.Unlock()
		started := slices.IndexFunc(jobs, func(j backend.UpdateJob) bool { return j.Running })
		return started >= 0 && !jobs[len(jobs)-1].Running
	})
	if at, err := se.LastUpdate(ctx); err != nil || at == 0 {
		t.Fatalf("Unexpected last check time: %d, %v", at, err)
	}
	if j, err := se.UpdateStatus(ctx); err != nil || j.Running {
		t.Fatalf("Unexpected status: %+v, %v", j, err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Report a broken stream, reconnect automatically, and flag that changes during the gap may have been missed.
func TestWatchReconnects(t *testing.T) {
	t.Cleanup(sk.SetRetryBackoff(15*time.Millisecond, 100*time.Millisecond))
	s := shikitest.Start(t)
	front := httptest.NewServer(s.Shiki.Handler())
	t.Cleanup(front.Close)
	se := sk.NewSession(front.URL, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	if err := se.Login(ctx, shikitest.AdminName, shikitest.AdminPassword); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var lives []bool
	var all int
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{Live: func(up bool) { mu.Lock(); lives = append(lives, up); mu.Unlock() }, Job: func(backend.UpdateJob) {},
			Changed: func(c backend.Change) {
				if c.AllManga {
					mu.Lock()
					all++
					mu.Unlock()
				}
			}})
	}()
	t.Cleanup(func() { stop(); <-done })
	waitFor(t, "live updates connected", func() bool { mu.Lock(); defer mu.Unlock(); return len(lives) == 1 })
	front.CloseClientConnections()
	waitFor(t, "disconnect and reconnect", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Equal(lives, []bool{true, false, true}) && all == 1
	})
}

// Library, read, and mark changes on another device arrive here with their change categories and title IDs.
func TestWatchReportsChangesFromOtherDevice(t *testing.T) {
	s, se := seeded(t)
	other := login(t, s, &backend.MemoryTokens{}, nil)
	var mu sync.Mutex
	var got []backend.Change
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	live := make(chan bool, 4)
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{Live: func(up bool) { live <- up }, Job: func(backend.UpdateJob) {},
			Changed: func(c backend.Change) { mu.Lock(); got = append(got, c); mu.Unlock() }})
	}()
	t.Cleanup(func() { stop(); <-done })
	if !<-live {
		t.Fatal("The event stream did not connect")
	}
	seen := func(what string, ok func(backend.Change) bool) {
		t.Helper()
		waitFor(t, what, func() bool { mu.Lock(); defer mu.Unlock(); return slices.ContainsFunc(got, ok) })
	}
	lib, _ := other.Library(ctx)
	star := byTitle(t, lib, "星海")
	d, err := other.MangaDetail(ctx, star.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.MarkChapters(ctx, []int{d.Chapters[0].ID}, true); err != nil {
		t.Fatal(err)
	}
	seen("已读变更", func(c backend.Change) bool { return slices.Contains(c.Manga, star.ID) })
	if err := other.SetGlobalMeta(ctx, []backend.MetaEntry{{Key: "sukimi.test.x", Value: "1"}}); err != nil {
		t.Fatal(err)
	}
	seen("标记变更", func(c backend.Change) bool { return c.Meta })
	if err := other.RemoveFromLibrary(ctx, []int{star.ID}); err != nil {
		t.Fatal(err)
	}
	seen("书库变更", func(c backend.Change) bool { return c.Library })
	mu.Lock()
	all := slices.ContainsFunc(got, func(c backend.Change) bool { return c.AllManga })
	mu.Unlock()
	if all {
		t.Error("The first connection should not report all data as changed")
	}
}

// Changes made after the data was read but before the first connection were never pushed, so that connection reports them like a reconnect.
func TestWatchFirstConnectionAfterLoadingReportsAllChanged(t *testing.T) {
	for _, loaded := range []bool{true, false} {
		_, se := seeded(t)
		watch, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		job, changed := make(chan struct{}, 8), make(chan backend.Change, 8)
		go func() {
			defer close(done)
			se.Watch(watch, backend.Watcher{Live: func(bool) {}, Job: func(backend.UpdateJob) { job <- struct{}{} },
				Changed: func(c backend.Change) { changed <- c }, Loaded: func() bool { return loaded }})
		}()
		t.Cleanup(func() { stop(); <-done })
		<-job // Sent right before the catch-up.
		select {
		case c := <-changed:
			if !loaded || !c.AllManga || !c.Library {
				t.Errorf("loaded=%v: reported %+v", loaded, c)
			}
		case <-time.After(150 * time.Millisecond):
			if loaded {
				t.Error("changes made before the first connection went unreported")
			}
		}
	}
}

// Administrative changes to plugins or source settings emit a sources event for all users and should invalidate source data.
// Include changes missed during reconnection in the full invalidation.
func TestSourcesEventIsAChange(t *testing.T) {
	ch, ok := sk.ChangeOf(api.Event{Type: api.EventSources, Changed: &api.Changed{}})
	if !ok || !ch.Sources || ch.IsZero() {
		t.Fatalf("Unexpected change reported for the sources event: %+v, %v", ch, ok)
	}
	if !backend.ChangedAll.Sources {
		t.Fatal("The all-changed event after reconnect did not include sources")
	}
}

// When status fetching fails after subscribing to /api/v1/events, Watch must cancel and release the old SSE stream
// before reconnecting so neither server-side connections nor client scanner goroutines accumulate.
func TestWatchClosesOldSSEStreamOnStatusFailure(t *testing.T) {
	t.Cleanup(sk.SetRetryBackoff(15*time.Millisecond, 100*time.Millisecond))
	var sseActive, sseTotal, statusCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(": connected\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			sseTotal.Add(1)
			sseActive.Add(1)
			defer sseActive.Add(-1)
			<-r.Context().Done()
		case "/api/v1/library/update":
			w.Header().Set("Content-Type", "application/json")
			if statusCalls.Add(1) <= 3 {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"code":"internal","message":"temporary failure"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"running":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	baseGoroutines := runtime.NumGoroutine()

	var jobCount atomic.Int32
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{
			Live: func(bool) {},
			Job:  func(backend.UpdateJob) { jobCount.Add(1) },
		})
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})

	// Backoff for 3 consecutive failures is 15ms + 30ms + 60ms before the 4th attempt succeeds.
	deadline := time.Now().Add(5 * time.Second)
	for jobCount.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for Watch to recover after status failures (statusCalls=%d, sseTotal=%d, sseActive=%d)",
				statusCalls.Load(), sseTotal.Load(), sseActive.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}

	time.Sleep(50 * time.Millisecond)
	if got := sseActive.Load(); got != 1 {
		t.Fatalf("active SSE connections after recovery = %d, want 1 (total=%d, statusCalls=%d, goroutines=%d vs base=%d)",
			got, sseTotal.Load(), statusCalls.Load(), runtime.NumGoroutine(), baseGoroutines)
	}
	if got := runtime.NumGoroutine(); got > baseGoroutines+10 {
		t.Fatalf("goroutines after recovery = %d, base = %d (delta=%d, want <= 10)", got, baseGoroutines, got-baseGoroutines)
	}

	stop()
	<-done

	waitFor(t, "all SSE connections closed after context cancel", func() bool {
		return sseActive.Load() == 0
	})
	srv.Close()
	waitFor(t, "goroutines return to baseline after shutdown", func() bool {
		return runtime.NumGoroutine() <= baseGoroutines+2
	})
}

// A wake signal must tear down an idle/half-open SSE stream immediately without waiting for backoff,
// establish a fresh stream, and emit ChangedAll so events missed during sleep are reconciled.
func TestWatchReconnectsImmediatelyOnWakeSignal(t *testing.T) {
	var sseActive, sseTotal atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(": connected\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			sseTotal.Add(1)
			sseActive.Add(1)
			defer sseActive.Add(-1)
			<-r.Context().Done()
		case "/api/v1/library/update":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"running":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	baseGoroutines := runtime.NumGoroutine()

	var mu sync.Mutex
	var lives []bool
	var allChanges int
	wake := make(chan struct{}, 1)
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{
			Live: func(up bool) {
				mu.Lock()
				lives = append(lives, up)
				mu.Unlock()
			},
			Job: func(backend.UpdateJob) {},
			Changed: func(c backend.Change) {
				if c.AllManga && c.Library {
					mu.Lock()
					allChanges++
					mu.Unlock()
				}
			},
			Reconnect: wake,
		})
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})

	waitFor(t, "initial SSE connection", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(lives) == 1 && lives[0] && sseTotal.Load() == 1 && sseActive.Load() == 1
	})

	start := time.Now()
	wake <- struct{}{}

	// Reconnect must happen immediately (well under retryFirst = 1s), closing the old stream and emitting ChangedAll.
	deadline := time.Now().Add(700 * time.Millisecond)
	for {
		mu.Lock()
		reconnected := slices.Equal(lives, []bool{true, false, true}) && allChanges == 1
		mu.Unlock()
		if reconnected && sseTotal.Load() == 2 && sseActive.Load() == 1 {
			break
		}
		if time.Now().After(deadline) {
			mu.Lock()
			gotLives, gotAll := slices.Clone(lives), allChanges
			mu.Unlock()
			t.Fatalf("wake did not reconnect SSE promptly (%v): lives=%v allChanges=%d sseTotal=%d sseActive=%d",
				time.Since(start), gotLives, gotAll, sseTotal.Load(), sseActive.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}

	stop()
	<-done
	waitFor(t, "all SSE connections closed after context cancel", func() bool {
		return sseActive.Load() == 0
	})
	srv.Close()
	waitFor(t, "goroutines return to baseline after shutdown", func() bool {
		return runtime.NumGoroutine() <= baseGoroutines+2
	})
}

// A wake signal arriving while Watch is backing off after a failed attempt must skip the remaining
// backoff delay and reconnect immediately.
func TestWatchWakeSignalSkipsBackoff(t *testing.T) {
	var attempts, sseActive atomic.Int32
	firstFailed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/events":
			if attempts.Add(1) == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				select {
				case firstFailed <- struct{}{}:
				default:
				}
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(": connected\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			sseActive.Add(1)
			defer sseActive.Add(-1)
			<-r.Context().Done()
		case "/api/v1/library/update":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"running":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	se := sk.NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil)
	baseGoroutines := runtime.NumGoroutine()

	var live atomic.Bool
	wake := make(chan struct{}, 1)
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		se.Watch(watch, backend.Watcher{
			Live:      func(up bool) { live.Store(up) },
			Job:       func(backend.UpdateJob) {},
			Reconnect: wake,
		})
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})

	select {
	case <-firstFailed:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial failed SSE attempt")
	}
	// Let Watch enter its backoff timer select, then wake it.
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	wake <- struct{}{}

	deadline := time.Now().Add(600 * time.Millisecond)
	for !live.Load() {
		if time.Now().After(deadline) {
			t.Fatalf("wake during backoff did not reconnect promptly (%v): attempts=%d", time.Since(start), attempts.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}

	stop()
	<-done
	waitFor(t, "all SSE connections closed after context cancel", func() bool {
		return sseActive.Load() == 0
	})
	srv.Close()
	waitFor(t, "goroutines return to baseline after shutdown", func() bool {
		return runtime.NumGoroutine() <= baseGoroutines+2
	})
}
