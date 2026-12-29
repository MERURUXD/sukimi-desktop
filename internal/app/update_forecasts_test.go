package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/forecasts"
)

type stubForecastConn struct {
	backend.Conn
	supportedFn func(context.Context) (bool, error)
	forecastsFn func(context.Context, backend.UpdateForecastQuery) ([]backend.UpdateForecast, error)
	smartGetFn  func(context.Context) (bool, error)
	smartSetFn  func(context.Context, bool) (bool, error)
	updateLibFn func(context.Context) (backend.UpdateJob, error)

	probeCalls     atomic.Int32
	forecastCalls  atomic.Int32
	smartGetCalls  atomic.Int32
	smartSetCalls  atomic.Int32
	updateLibCalls atomic.Int32

	mu          sync.Mutex
	seenQueries []backend.UpdateForecastQuery
}

func (c *stubForecastConn) UpdateForecastsSupported(ctx context.Context) (bool, error) {
	c.probeCalls.Add(1)
	if c.supportedFn != nil {
		return c.supportedFn(ctx)
	}
	return true, nil
}

func (c *stubForecastConn) UpdateForecasts(ctx context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
	c.forecastCalls.Add(1)
	c.mu.Lock()
	c.seenQueries = append(c.seenQueries, q)
	c.mu.Unlock()
	if c.forecastsFn != nil {
		return c.forecastsFn(ctx, q)
	}
	return nil, nil
}

func (c *stubForecastConn) SmartUpdates(ctx context.Context) (bool, error) {
	c.smartGetCalls.Add(1)
	if c.smartGetFn != nil {
		return c.smartGetFn(ctx)
	}
	return false, nil
}

func (c *stubForecastConn) SetSmartUpdates(ctx context.Context, enabled bool) (bool, error) {
	c.smartSetCalls.Add(1)
	if c.smartSetFn != nil {
		return c.smartSetFn(ctx, enabled)
	}
	return enabled, nil
}

func (c *stubForecastConn) Kind() backend.Kind {
	return backend.Shiki
}

func (c *stubForecastConn) Library(context.Context) (backend.Library, error) {
	return backend.Library{}, nil
}

func (c *stubForecastConn) Categories(context.Context) ([]backend.CategoryDetail, error) {
	return nil, nil
}

func (c *stubForecastConn) CurrentUser(context.Context) (int, error) {
	return 0, backend.ErrAccountUnknown
}

func (c *stubForecastConn) UpdateStatus(context.Context) (backend.UpdateJob, error) {
	return backend.UpdateJob{}, nil
}

func (c *stubForecastConn) LastUpdate(context.Context) (int64, error) {
	return 0, nil
}

func (c *stubForecastConn) UpdateLibrary(ctx context.Context) (backend.UpdateJob, error) {
	c.updateLibCalls.Add(1)
	if c.updateLibFn != nil {
		return c.updateLibFn(ctx)
	}
	return backend.UpdateJob{Running: false, Total: 1}, nil
}

type plainNoForecastConn struct {
	backend.Conn
}

type forecastHarness struct {
	t    *testing.T
	a    *app
	conn *stubForecastConn

	mu    sync.Mutex
	queue []func()
	wake  chan struct{}
}

func newForecastHarness(t *testing.T, conn *stubForecastConn) *forecastHarness {
	t.Helper()
	h := &forecastHarness{
		t:    t,
		conn: conn,
		wake: make(chan struct{}, 64),
	}
	a := newApp(&config{}, nil, func(fn func()) {
		h.mu.Lock()
		h.queue = append(h.queue, fn)
		h.mu.Unlock()
		select {
		case h.wake <- struct{}{}:
		default:
		}
	})
	a.conn = conn
	a.now = time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	h.a = a
	t.Cleanup(func() {
		a.resetSession()
		h.drainReady()
	})
	return h
}

func (h *forecastHarness) drainReady() {
	for {
		h.mu.Lock()
		if len(h.queue) == 0 {
			h.mu.Unlock()
			return
		}
		batch := h.queue
		h.queue = nil
		h.mu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
}

func (h *forecastHarness) waitIdle(desc string) {
	h.t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		h.drainReady()
		if h.a.inflight.Load() == 0 {
			h.drainReady()
			if h.a.inflight.Load() == 0 {
				return
			}
		}
		select {
		case <-h.wake:
		case <-deadline.C:
			h.t.Fatalf("timed out waiting for %s (inflight=%d)", desc, h.a.inflight.Load())
		}
	}
}

func (h *forecastHarness) waitCallbacks(n int, desc string) {
	h.t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	seen := 0
	for seen < n {
		h.mu.Lock()
		if len(h.queue) > 0 {
			fn := h.queue[0]
			h.queue = h.queue[1:]
			h.mu.Unlock()
			fn()
			seen++
			continue
		}
		h.mu.Unlock()
		select {
		case <-h.wake:
		case <-deadline.C:
			h.t.Fatalf("timed out waiting for %d callbacks (%s), got %d", n, desc, seen)
		}
	}
}

func TestUpdateForecastsCapabilityAndUnsupported(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(7 * 24 * time.Hour)

	t.Run("backend lacks UpdateForecasts interface", func(t *testing.T) {
		h := newForecastHarness(t, nil)
		h.a.conn = plainNoForecastConn{}
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		h.a.loadWorkForecast(forecasts.WorkKeyOf(1, 0))
		h.a.loadSmartUpdates()
		if h.a.updateForecasts.calendar.status != forecastsUnsupported {
			t.Fatalf("calendar status = %v, want unsupported", h.a.updateForecasts.calendar.status)
		}
		if h.a.workForecast(forecasts.WorkKeyOf(1, 0)).status != forecastsUnsupported {
			t.Fatalf("detail status = %v, want unsupported", h.a.workForecast(forecasts.WorkKeyOf(1, 0)).status)
		}
		if h.a.updateForecasts.smart.status != forecastsUnsupported {
			t.Fatalf("smart status = %v, want unsupported", h.a.updateForecasts.smart.status)
		}
		if h.a.inflight.Load() != 0 {
			t.Fatalf("expected zero inflight tasks for unsupported backend")
		}
	})

	t.Run("server reports API level unsupported", func(t *testing.T) {
		conn := &stubForecastConn{
			supportedFn: func(context.Context) (bool, error) { return false, nil },
		}
		h := newForecastHarness(t, conn)
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		h.waitIdle("probe unsupported")
		if h.a.updateForecasts.calendar.status != forecastsUnsupported {
			t.Fatalf("calendar status = %v, want unsupported", h.a.updateForecasts.calendar.status)
		}
		if conn.forecastCalls.Load() != 0 {
			t.Fatalf("sent %d forecast calls on unsupported server", conn.forecastCalls.Load())
		}
		// Subsequent calls short-circuit without re-probing.
		h.a.loadSmartUpdates()
		if h.a.updateForecasts.smart.status != forecastsUnsupported || conn.probeCalls.Load() != 1 {
			t.Fatalf("smart status=%v probes=%d, want unsupported/1", h.a.updateForecasts.smart.status, conn.probeCalls.Load())
		}
	})

	t.Run("mid-call ErrNotSupported marks coordinator unsupported", func(t *testing.T) {
		conn := &stubForecastConn{
			forecastsFn: func(context.Context, backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
				return nil, backend.ErrNotSupported
			},
		}
		h := newForecastHarness(t, conn)
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		h.waitIdle("mid-call unsupported")
		if h.a.updateForecasts.calendar.status != forecastsUnsupported || h.a.updateForecasts.smart.status != forecastsUnsupported {
			t.Fatalf("expected unsupported across sub-states, got cal=%v smart=%v",
				h.a.updateForecasts.calendar.status, h.a.updateForecasts.smart.status)
		}
	})

	t.Run("probe failure is retryable and recovers", func(t *testing.T) {
		var attempts atomic.Int32
		conn := &stubForecastConn{
			supportedFn: func(context.Context) (bool, error) {
				if attempts.Add(1) == 1 {
					return false, backend.ErrServer
				}
				return true, nil
			},
			forecastsFn: func(context.Context, backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
				return []backend.UpdateForecast{{
					WorkID:         1,
					PrimaryMangaID: 10,
					Predictions: []backend.UpdatePrediction{{
						MangaID:  10,
						SourceID: "s1",
						Start:    since.Add(24 * time.Hour),
						End:      since.Add(36 * time.Hour),
						Samples:  4,
					}},
				}}, nil
			},
		}
		h := newForecastHarness(t, conn)
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		h.waitIdle("probe error")
		cal := &h.a.updateForecasts.calendar
		if cal.status != forecastsFailed || !cal.retryable || !errors.Is(cal.err, backend.ErrServer) {
			t.Fatalf("cal after probe error = status:%v retryable:%v err:%v", cal.status, cal.retryable, cal.err)
		}
		h.a.retryUpdateForecastCalendar()
		h.waitIdle("probe retry")
		if cal.status != forecastsReady || cal.calendar.IsEmpty() {
			t.Fatalf("cal after retry = status:%v empty:%v", cal.status, cal.calendar.IsEmpty())
		}
	})
}

func TestUpdateForecastCalendarRangeValidationAndEmptyState(t *testing.T) {
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	conn := &stubForecastConn{}
	h := newForecastHarness(t, conn)

	invalid := []struct {
		name  string
		since time.Time
		until time.Time
	}{
		{name: "zero bounds"},
		{name: "zero since", until: base.Add(24 * time.Hour)},
		{name: "zero until", since: base},
		{name: "equal bounds", since: base, until: base},
		{name: "inverted bounds", since: base.Add(time.Hour), until: base},
		{name: "over 366 days", since: base, until: base.Add(366*24*time.Hour + time.Nanosecond)},
	}
	for _, tc := range invalid {
		h.a.loadUpdateForecastCalendar(tc.since, tc.until, time.UTC)
		cal := &h.a.updateForecasts.calendar
		if cal.status != forecastsFailed || cal.retryable || !errors.Is(cal.err, backend.ErrRejected) {
			t.Fatalf("%s: status=%v retryable=%v err=%v, want failed/non-retryable/ErrRejected",
				tc.name, cal.status, cal.retryable, cal.err)
		}
	}
	if conn.probeCalls.Load() != 0 || conn.forecastCalls.Load() != 0 {
		t.Fatalf("invalid ranges contacted server: probes=%d calls=%d", conn.probeCalls.Load(), conn.forecastCalls.Load())
	}

	// Exact 366-day boundary is valid; NextCheck-only response yields forecastsEmpty while preserving ScheduledChecks.
	checkAt := base.Add(48 * time.Hour)
	conn.forecastsFn = func(context.Context, backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
		return []backend.UpdateForecast{{
			WorkID:         9,
			PrimaryMangaID: 90,
			Predictions: []backend.UpdatePrediction{{
				MangaID:   90,
				SourceID:  "s1",
				Reason:    string(forecasts.ReasonInsufficientSamples),
				Samples:   1,
				NextCheck: checkAt,
			}},
		}}, nil
	}
	h.a.loadUpdateForecastCalendar(base, base.Add(366*24*time.Hour), time.UTC)
	h.waitIdle("exact 366d empty calendar")
	cal := &h.a.updateForecasts.calendar
	if cal.status != forecastsEmpty {
		t.Fatalf("status = %v, want forecastsEmpty", cal.status)
	}
	if len(cal.calendar.Days) != 0 || len(cal.calendar.ScheduledChecks) != 1 {
		t.Fatalf("calendar days=%d checks=%d, want 0/1", len(cal.calendar.Days), len(cal.calendar.ScheduledChecks))
	}
}

func TestUpdateForecastDetailWorkAndMangaIDCollisionSafety(t *testing.T) {
	conn := &stubForecastConn{
		forecastsFn: func(_ context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			if q.WorkID == 7 && q.MangaID == 0 {
				return []backend.UpdateForecast{{
					WorkID:         7,
					PrimaryMangaID: 100,
					Predictions: []backend.UpdatePrediction{{
						MangaID:  100,
						SourceID: "work-src",
						Start:    time.Date(2026, 6, 12, 0, 0, 0, 0, time.UTC),
						End:      time.Date(2026, 6, 13, 0, 0, 0, 0, time.UTC),
						Samples:  8,
					}},
				}}, nil
			}
			if q.WorkID == 0 && q.MangaID == 7 {
				return []backend.UpdateForecast{{
					WorkID:         0,
					PrimaryMangaID: 7,
					Predictions: []backend.UpdatePrediction{{
						MangaID:  7,
						SourceID: "solo-src",
						Reason:   string(forecasts.ReasonHiatus),
					}},
				}}, nil
			}
			return nil, backend.ErrNotFound
		},
	}
	h := newForecastHarness(t, conn)
	// Map manga 101 to grouped work 7 via shelfWorks.
	h.a.shelfWorks = map[int]*manga{
		101: {id: 101, work: &shelfWork{Work: backend.Work{ID: 7, PrimaryMangaID: 100, MangaIDs: []int{100, 101}}}},
	}

	kWork := h.a.loadMangaForecast(101)
	kSolo := h.a.loadMangaForecast(7)
	if kWork != (forecasts.WorkKey{WorkID: 7}) || kSolo != (forecasts.WorkKey{MangaID: 7}) {
		t.Fatalf("resolved keys = (%+v, %+v), want WorkID=7 and MangaID=7", kWork, kSolo)
	}
	h.waitIdle("both detail loads")

	dw := h.a.workForecast(kWork)
	ds := h.a.workForecast(kSolo)
	if dw.status != forecastsReady || dw.summary.WorkID != 7 || !dw.summary.HasWindow {
		t.Fatalf("work detail = %+v", dw)
	}
	if ds.status != forecastsReady || ds.summary.WorkID != 0 || ds.summary.PrimaryMangaID != 7 || !ds.summary.HasReason(forecasts.ReasonHiatus) {
		t.Fatalf("solo detail = %+v", ds)
	}

	// Invalid detail keys are rejected without contacting server.
	callsBefore := conn.forecastCalls.Load()
	for _, bad := range []forecasts.WorkKey{{}, {WorkID: 7, MangaID: 7}, {WorkID: -1}, {MangaID: -2}} {
		h.a.loadWorkForecast(bad)
		d := h.a.workForecast(bad)
		if d.status != forecastsFailed || d.retryable || !errors.Is(d.err, backend.ErrRejected) {
			t.Fatalf("bad key %+v => status=%v retryable=%v err=%v", bad, d.status, d.retryable, d.err)
		}
	}
	if conn.forecastCalls.Load() != callsBefore {
		t.Fatalf("invalid detail keys contacted server")
	}
}

func TestSmartUpdatesLifecycleSettingsInvalidationAndManualRefresh(t *testing.T) {
	var serverEnabled atomic.Bool
	writeEntered := make(chan struct{}, 1) // Buffered: the write may start before the test waits for it.
	writeRelease := make(chan struct{})
	var failNextWrite atomic.Bool

	conn := &stubForecastConn{
		smartGetFn: func(context.Context) (bool, error) {
			return serverEnabled.Load(), nil
		},
		smartSetFn: func(_ context.Context, enabled bool) (bool, error) {
			select {
			case writeEntered <- struct{}{}:
			default:
			}
			<-writeRelease
			if failNextWrite.CompareAndSwap(true, false) {
				return false, backend.ErrServerBusy
			}
			serverEnabled.Store(enabled)
			return enabled, nil
		},
	}
	h := newForecastHarness(t, conn)

	// Unloaded SmartUpdates ignores Change.Settings without issuing an unsolicited request.
	h.a.ensureUpdateForecasts()
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	if conn.smartGetCalls.Load() != 0 {
		t.Fatalf("unloaded SmartUpdates made %d requests on Change.Settings", conn.smartGetCalls.Load())
	}

	// Load initial value (disabled).
	h.a.loadSmartUpdates()
	h.waitIdle("initial smart load")
	sm := &h.a.updateForecasts.smart
	if sm.status != forecastsReady || sm.value != smartUpdatesDisabled {
		t.Fatalf("initial smart state = status:%v value:%v", sm.status, sm.value)
	}

	// Manual library refresh remains unaffected when SmartUpdates is disabled.
	h.a.checkUpdates()
	h.waitIdle("manual refresh with SmartUpdates disabled")
	if conn.updateLibCalls.Load() != 1 {
		t.Fatalf("UpdateLibrary calls = %d, want 1", conn.updateLibCalls.Load())
	}

	// Change.Settings while saving defers reread until save completes (again=true).
	h.a.setSmartUpdates(true)
	if !sm.saving || sm.pending != smartUpdatesEnabled {
		t.Fatalf("expected saving=true pending=enabled, got saving=%v pending=%v", sm.saving, sm.pending)
	}
	<-writeEntered
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	if !sm.again || !sm.stale {
		t.Fatalf("expected again=true stale=true on Change.Settings during save")
	}
	close(writeRelease)
	h.waitIdle("save + deferred reread")
	if sm.saving || sm.stale || sm.status != forecastsReady || sm.value != smartUpdatesEnabled {
		t.Fatalf("after save+reread: saving=%v stale=%v status=%v value=%v", sm.saving, sm.stale, sm.status, sm.value)
	}
	if conn.smartGetCalls.Load() != 2 {
		t.Fatalf("expected deferred reread after save, smartGetCalls=%d", conn.smartGetCalls.Load())
	}

	// Save failure preserves prior value, marks saveRetryable, and retry succeeds.
	writeRelease = make(chan struct{})
	close(writeRelease)
	failNextWrite.Store(true)
	h.a.setSmartUpdates(false)
	h.waitIdle("failed save")
	if sm.status != forecastsReady || sm.value != smartUpdatesEnabled || !sm.saveRetryable || !errors.Is(sm.saveErr, backend.ErrServerBusy) {
		t.Fatalf("after failed save: %+v", sm)
	}
	h.a.retrySmartUpdatesSave()
	h.waitIdle("retried save")
	if sm.saveErr != nil || sm.value != smartUpdatesDisabled {
		t.Fatalf("after retried save: %+v", sm)
	}

	// Change.Settings when idle reloads SmartUpdates.
	serverEnabled.Store(true)
	h.a.changes.Change = backend.Change{Settings: true}
	h.a.applyChanges()
	h.waitIdle("settings invalidation reload")
	if sm.value != smartUpdatesEnabled || sm.stale {
		t.Fatalf("after Change.Settings reload: value=%v stale=%v", sm.value, sm.stale)
	}
}

func TestUpdateForecastInvalidationOnMangaAndLibraryChanges(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(14 * 24 * time.Hour)
	kAffected := forecasts.WorkKey{WorkID: 1}
	kUnaffected := forecasts.WorkKey{MangaID: 99}

	conn := &stubForecastConn{
		forecastsFn: func(_ context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			if q.WorkID == 1 {
				return []backend.UpdateForecast{{
					WorkID:         1,
					PrimaryMangaID: 10,
					History:        []backend.ChapterRelease{{MangaID: 11, SourceID: "s1", ChapterID: 1, At: since.Add(time.Hour)}},
				}}, nil
			}
			return []backend.UpdateForecast{{
				WorkID:         0,
				PrimaryMangaID: 99,
				History:        []backend.ChapterRelease{{MangaID: 99, SourceID: "s2", ChapterID: 2, At: since.Add(2 * time.Hour)}},
			}}, nil
		},
	}
	h := newForecastHarness(t, conn)
	h.a.loadUpdateForecastCalendar(since, until, time.UTC)
	h.a.loadWorkForecast(kAffected)
	h.a.loadWorkForecast(kUnaffected)
	h.waitIdle("initial load")

	// Change.Manga for member manga 11 invalidates calendar + kAffected, NOT kUnaffected.
	h.a.changes.Change = backend.Change{Manga: []int{11}}
	h.a.applyChanges()
	if !h.a.updateForecasts.calendar.stale {
		t.Fatal("expected calendar marked stale on Change.Manga")
	}
	if !h.a.workForecast(kAffected).stale {
		t.Fatal("expected affected work detail marked stale on Change.Manga")
	}
	if h.a.workForecast(kUnaffected).stale {
		t.Fatal("expected unaffected work detail to remain fresh")
	}

	// Change.Library invalidates everything including kUnaffected.
	h.a.updateForecasts.calendar.stale = false
	h.a.workForecast(kAffected).stale = false
	h.a.changes.Change = backend.Change{Library: true}
	h.a.applyChanges()
	if !h.a.updateForecasts.calendar.stale || !h.a.workForecast(kAffected).stale || !h.a.workForecast(kUnaffected).stale {
		t.Fatal("expected Change.Library to invalidate calendar and all detail entries")
	}

	// Change.Manga arriving while a detail request is in flight cancels and discards it.
	entered := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	conn.forecastsFn = func(ctx context.Context, _ backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return []backend.UpdateForecast{{
			WorkID:         0,
			PrimaryMangaID: 99,
			Predictions: []backend.UpdatePrediction{{
				MangaID:  99,
				SourceID: "stale",
				Start:    since.Add(24 * time.Hour),
				End:      since.Add(48 * time.Hour),
				Samples:  3,
			}},
		}}, nil
	}
	h.a.loadWorkForecast(kUnaffected)
	<-entered
	h.a.changes.Change = backend.Change{Manga: []int{99}}
	h.a.applyChanges()
	<-canceled
	close(release)
	h.waitIdle("discard invalidated inflight detail")
	d := h.a.workForecast(kUnaffected)
	if !d.stale || d.status == forecastsLoading || d.summary.HasWindow {
		t.Fatalf("stale in-flight result leaked after invalidation: status=%v stale=%v hasWindow=%v",
			d.status, d.stale, d.summary.HasWindow)
	}
}

func TestUpdateForecastOutOfOrderCancelAndResetSession(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(7 * 24 * time.Hour)

	t.Run("out-of-order calendar responses discard older request", func(t *testing.T) {
		var call atomic.Int32
		firstEntered := make(chan struct{})
		firstRelease := make(chan struct{})
		conn := &stubForecastConn{
			forecastsFn: func(_ context.Context, _ backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
				if call.Add(1) == 1 {
					close(firstEntered)
					<-firstRelease
					return []backend.UpdateForecast{{
						WorkID:         1,
						PrimaryMangaID: 10,
						History:        []backend.ChapterRelease{{MangaID: 10, SourceID: "old", ChapterID: 1, At: since.Add(time.Hour)}},
					}}, nil
				}
				return []backend.UpdateForecast{{
					WorkID:         2,
					PrimaryMangaID: 20,
					History:        []backend.ChapterRelease{{MangaID: 20, SourceID: "new", ChapterID: 2, At: since.Add(2 * time.Hour)}},
				}}, nil
			},
		}
		h := newForecastHarness(t, conn)
		// Prime support so both calls enter UpdateForecasts directly.
		h.a.ensureUpdateForecasts().support = forecastSupportYes

		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		<-firstEntered
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		h.waitCallbacks(1, "newer calendar result")
		cal := &h.a.updateForecasts.calendar
		if cal.status != forecastsReady || cal.calendar.Days[0].Actual[0].SourceID != "new" {
			t.Fatalf("newer calendar result = %+v", cal)
		}
		close(firstRelease)
		h.waitIdle("older calendar result discarded")
		if cal.calendar.Days[0].Actual[0].SourceID != "new" {
			t.Fatalf("older out-of-order calendar response overwrote newer result: %+v", cal.calendar)
		}
	})

	t.Run("cancel restores unloaded or stale prior state", func(t *testing.T) {
		entered := make(chan struct{})
		conn := &stubForecastConn{
			forecastsFn: func(ctx context.Context, _ backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
				close(entered)
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		h := newForecastHarness(t, conn)
		h.a.ensureUpdateForecasts().support = forecastSupportYes
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		<-entered
		h.a.cancelUpdateForecastCalendar()
		h.waitIdle("canceled calendar")
		if h.a.updateForecasts.calendar.status != forecastsUnloaded {
			t.Fatalf("status after cancel = %v, want unloaded", h.a.updateForecasts.calendar.status)
		}

		// When prior data exists, cancel restores ready+stale.
		entered = make(chan struct{})
		conn.forecastsFn = func(context.Context, backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			return []backend.UpdateForecast{{
				WorkID:         1,
				PrimaryMangaID: 10,
				History:        []backend.ChapterRelease{{MangaID: 10, SourceID: "ok", ChapterID: 1, At: since.Add(time.Hour)}},
			}}, nil
		}
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		h.waitIdle("loaded prior calendar")

		conn.forecastsFn = func(ctx context.Context, _ backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		<-entered
		h.a.cancelUpdateForecastCalendar()
		h.waitIdle("canceled reload")
		cal := &h.a.updateForecasts.calendar
		if cal.status != forecastsReady || !cal.stale {
			t.Fatalf("after reload cancel: status=%v stale=%v, want ready/stale", cal.status, cal.stale)
		}
	})

	t.Run("resetSession drops in-flight callbacks across account switch", func(t *testing.T) {
		calEntered := make(chan struct{})
		detEntered := make(chan struct{})
		smartEntered := make(chan struct{})
		release := make(chan struct{})

		connA := &stubForecastConn{
			forecastsFn: func(_ context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
				if q.WorkID == 0 && q.MangaID == 0 {
					close(calEntered)
				} else {
					close(detEntered)
				}
				<-release
				return []backend.UpdateForecast{{
					WorkID:         5,
					PrimaryMangaID: 50,
					History:        []backend.ChapterRelease{{MangaID: 50, SourceID: "acct-A", ChapterID: 1, At: since.Add(time.Hour)}},
				}}, nil
			},
			smartGetFn: func(context.Context) (bool, error) {
				close(smartEntered)
				<-release
				return true, nil
			},
		}
		connB := &stubForecastConn{
			forecastsFn: func(context.Context, backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
				return []backend.UpdateForecast{{
					WorkID:         6,
					PrimaryMangaID: 60,
					History:        []backend.ChapterRelease{{MangaID: 60, SourceID: "acct-B", ChapterID: 9, At: since.Add(2 * time.Hour)}},
				}}, nil
			},
			smartGetFn: func(context.Context) (bool, error) { return false, nil },
		}

		h := newForecastHarness(t, connA)
		h.a.ensureUpdateForecasts().support = forecastSupportYes
		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		h.a.loadWorkForecast(forecasts.WorkKey{WorkID: 5})
		h.a.loadSmartUpdates()
		<-calEntered
		<-detEntered
		<-smartEntered

		h.a.resetSession()
		if h.a.updateForecasts != nil {
			t.Fatal("expected resetSession to clear updateForecasts")
		}
		h.a.conn = connB
		close(release)
		h.waitIdle("account A callbacks discarded")
		if h.a.updateForecasts != nil {
			t.Fatal("stale account A callbacks recreated updateForecasts")
		}

		h.a.loadUpdateForecastCalendar(since, until, time.UTC)
		h.a.loadSmartUpdates()
		h.waitIdle("account B fresh load")
		if h.a.updateForecasts.calendar.calendar.Days[0].Actual[0].SourceID != "acct-B" {
			t.Fatalf("expected acct-B calendar data, got %+v", h.a.updateForecasts.calendar.calendar)
		}
		if h.a.updateForecasts.smart.value != smartUpdatesDisabled {
			t.Fatalf("expected acct-B smart value disabled, got %v", h.a.updateForecasts.smart.value)
		}
	})
}

func TestUpdateForecastDetailMatchesRequestedWorkKey(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	conn := &stubForecastConn{
		forecastsFn: func(_ context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			switch {
			case q.WorkID == 7:
				// Return unrelated entry first and matching grouped work second.
				return []backend.UpdateForecast{
					{
						WorkID:         0,
						PrimaryMangaID: 7,
						Predictions:    []backend.UpdatePrediction{{MangaID: 7, SourceID: "wrong-solo", Reason: string(forecasts.ReasonHiatus)}},
					},
					{
						WorkID:         7,
						PrimaryMangaID: 100,
						Predictions: []backend.UpdatePrediction{{
							MangaID:  100,
							SourceID: "right-work",
							Start:    since.Add(24 * time.Hour),
							End:      since.Add(36 * time.Hour),
							Samples:  6,
						}},
					},
				}, nil
			case q.MangaID == 7:
				// Return colliding WorkID==7 first and standalone MangaID==7 second.
				return []backend.UpdateForecast{
					{
						WorkID:         7,
						PrimaryMangaID: 100,
						Predictions:    []backend.UpdatePrediction{{MangaID: 100, SourceID: "wrong-work", Reason: string(forecasts.ReasonCompleted)}},
					},
					{
						WorkID:         0,
						PrimaryMangaID: 7,
						Predictions:    []backend.UpdatePrediction{{MangaID: 7, SourceID: "right-solo", Reason: string(forecasts.ReasonHiatus)}},
					},
				}, nil
			case q.MangaID == 55:
				// Standalone manga resolved by server to a grouped work containing member 55.
				return []backend.UpdateForecast{
					{
						WorkID:         99,
						PrimaryMangaID: 990,
						History:        []backend.ChapterRelease{{MangaID: 990, SourceID: "other", ChapterID: 1, At: since}},
					},
					{
						WorkID:         50,
						PrimaryMangaID: 500,
						History:        []backend.ChapterRelease{{MangaID: 55, SourceID: "member-match", ChapterID: 5, At: since}},
					},
				}, nil
			default:
				// Unrelated response for requested key must produce forecastsEmpty.
				return []backend.UpdateForecast{{
					WorkID:         999,
					PrimaryMangaID: 9990,
					History:        []backend.ChapterRelease{{MangaID: 9990, SourceID: "unrelated", ChapterID: 1, At: since}},
				}}, nil
			}
		},
	}

	h := newForecastHarness(t, conn)
	h.a.ensureUpdateForecasts().support = forecastSupportYes

	kWork := forecasts.WorkKey{WorkID: 7}
	kSolo := forecasts.WorkKey{MangaID: 7}
	kMember := forecasts.WorkKey{MangaID: 55}
	kMissing := forecasts.WorkKey{WorkID: 404}
	h.a.loadWorkForecast(kWork)
	h.a.loadWorkForecast(kSolo)
	h.a.loadWorkForecast(kMember)
	h.a.loadWorkForecast(kMissing)
	h.waitIdle("reverse-ordered detail matches")

	if d := h.a.workForecast(kWork); d.status != forecastsReady || d.summary.WorkID != 7 || d.summary.Editions[0].SourceID != "right-work" {
		t.Fatalf("work 7 matched wrong entry: %+v", d.summary)
	}
	if d := h.a.workForecast(kSolo); d.status != forecastsReady || d.summary.WorkID != 0 || d.summary.Editions[0].SourceID != "right-solo" {
		t.Fatalf("solo manga 7 matched wrong entry: %+v", d.summary)
	}
	if d := h.a.workForecast(kMember); d.status != forecastsReady || d.summary.WorkID != 50 || d.summary.History[0].SourceID != "member-match" {
		t.Fatalf("member manga 55 matched wrong entry: %+v", d.summary)
	}
	if d := h.a.workForecast(kMissing); d.status != forecastsEmpty || len(d.summary.History) != 0 || len(d.summary.Editions) != 0 {
		t.Fatalf("missing key should be empty, got status=%v summary=%+v", d.status, d.summary)
	}
}

func TestUpdateForecastInvalidationDuringInitialLoadRefetches(t *testing.T) {
	since := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(7 * 24 * time.Hour)

	var calCalls, detCalls atomic.Int32
	calFirstEntered := make(chan struct{})
	calFirstCanceled := make(chan struct{})
	calFirstRelease := make(chan struct{})
	detFirstEntered := make(chan struct{})
	detFirstCanceled := make(chan struct{})
	detFirstRelease := make(chan struct{})

	conn := &stubForecastConn{
		forecastsFn: func(ctx context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			if q.WorkID == 0 && q.MangaID == 0 {
				if calCalls.Add(1) == 1 {
					close(calFirstEntered)
					<-ctx.Done()
					close(calFirstCanceled)
					<-calFirstRelease
					return []backend.UpdateForecast{{
						WorkID:         1,
						PrimaryMangaID: 10,
						History:        []backend.ChapterRelease{{MangaID: 10, SourceID: "stale-cal", ChapterID: 1, At: since.Add(time.Hour)}},
					}}, nil
				}
				return []backend.UpdateForecast{{
					WorkID:         1,
					PrimaryMangaID: 10,
					History:        []backend.ChapterRelease{{MangaID: 10, SourceID: "fresh-cal", ChapterID: 2, At: since.Add(2 * time.Hour)}},
				}}, nil
			}
			if detCalls.Add(1) == 1 {
				close(detFirstEntered)
				<-ctx.Done()
				close(detFirstCanceled)
				<-detFirstRelease
				return []backend.UpdateForecast{{
					WorkID:         0,
					PrimaryMangaID: 10,
					History:        []backend.ChapterRelease{{MangaID: 10, SourceID: "stale-det", ChapterID: 1, At: since.Add(time.Hour)}},
				}}, nil
			}
			return []backend.UpdateForecast{{
				WorkID:         0,
				PrimaryMangaID: 10,
				History:        []backend.ChapterRelease{{MangaID: 10, SourceID: "fresh-det", ChapterID: 2, At: since.Add(2 * time.Hour)}},
			}}, nil
		},
	}

	h := newForecastHarness(t, conn)
	h.a.ensureUpdateForecasts().support = forecastSupportYes
	key := forecasts.WorkKey{MangaID: 10}

	h.a.loadUpdateForecastCalendar(since, until, time.UTC)
	h.a.loadWorkForecast(key)
	<-calFirstEntered
	<-detFirstEntered

	h.a.changes.Change = backend.Change{Manga: []int{10}}
	h.a.applyChanges()
	<-calFirstCanceled
	<-detFirstCanceled

	if h.a.updateForecasts.calendar.status != forecastsLoading {
		t.Fatalf("calendar status after initial-load invalidation = %v, want forecastsLoading", h.a.updateForecasts.calendar.status)
	}
	if h.a.workForecast(key).status != forecastsLoading {
		t.Fatalf("detail status after initial-load invalidation = %v, want forecastsLoading", h.a.workForecast(key).status)
	}

	close(calFirstRelease)
	close(detFirstRelease)
	h.waitIdle("refetch after initial-load invalidation")

	cal := &h.a.updateForecasts.calendar
	if cal.status != forecastsReady || cal.stale || cal.calendar.Days[0].Actual[0].SourceID != "fresh-cal" {
		t.Fatalf("calendar after refetch = status:%v stale:%v cal:%+v", cal.status, cal.stale, cal.calendar)
	}
	d := h.a.workForecast(key)
	if d.status != forecastsReady || d.stale || d.summary.History[0].SourceID != "fresh-det" {
		t.Fatalf("detail after refetch = status:%v stale:%v sum:%+v", d.status, d.stale, d.summary)
	}
	if calCalls.Load() != 2 || detCalls.Load() != 2 {
		t.Fatalf("expected 2 calls each, got cal=%d det=%d", calCalls.Load(), detCalls.Load())
	}
}

func TestUpdateForecastDetailCacheLRUEviction(t *testing.T) {
	conn := &stubForecastConn{
		forecastsFn: func(_ context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			return []backend.UpdateForecast{{
				WorkID:         q.WorkID,
				PrimaryMangaID: q.MangaID,
				Predictions:    []backend.UpdatePrediction{{MangaID: q.MangaID, SourceID: "ok", Reason: string(forecasts.ReasonCompleted)}},
			}}, nil
		},
	}
	h := newForecastHarness(t, conn)
	s := h.a.ensureUpdateForecasts()
	s.support = forecastSupportYes

	firstKey := forecasts.WorkKey{MangaID: 1}
	secondKey := forecasts.WorkKey{MangaID: 2}
	for i := 1; i <= maxForecastDetailCache; i++ {
		h.a.loadWorkForecast(forecasts.WorkKey{MangaID: i})
	}
	h.waitIdle("fill detail cache to cap")
	if len(s.details) != maxForecastDetailCache {
		t.Fatalf("len(s.details) = %d, want %d", len(s.details), maxForecastDetailCache)
	}

	// Touch firstKey via workForecast so secondKey becomes the least recently used.
	if h.a.workForecast(firstKey) == nil {
		t.Fatal("expected firstKey in cache")
	}
	for i := maxForecastDetailCache + 1; i <= maxForecastDetailCache+5; i++ {
		h.a.loadWorkForecast(forecasts.WorkKey{MangaID: i})
	}
	h.waitIdle("evict LRU entries")

	if len(s.details) != maxForecastDetailCache {
		t.Fatalf("len(s.details) after overflow = %d, want %d", len(s.details), maxForecastDetailCache)
	}
	if s.details[firstKey] == nil {
		t.Fatal("recently touched firstKey should remain cached")
	}
	if s.details[secondKey] != nil {
		t.Fatal("untouched LRU secondKey should have been evicted")
	}

	// Evicting a loading entry cancels its context and drops its late callback.
	canceled := make(chan struct{})
	entered := make(chan struct{})
	release := make(chan struct{})
	victim := forecasts.WorkKey{MangaID: 9001}
	s2 := &updateForecastsState{
		support: forecastSupportYes,
		details: make(map[forecasts.WorkKey]*forecastDetailState),
	}
	h.a.updateForecasts = s2
	conn.forecastsFn = func(ctx context.Context, q backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
		if q.MangaID == 9001 {
			close(entered)
			<-ctx.Done()
			close(canceled)
			<-release
		}
		return nil, nil
	}
	h.a.loadWorkForecast(victim)
	<-entered
	for i := 1; i <= maxForecastDetailCache; i++ {
		h.a.loadWorkForecast(forecasts.WorkKey{MangaID: 10000 + i})
	}
	<-canceled
	if s2.details[victim] != nil {
		t.Fatal("expected evicted victim removed from cache")
	}
	close(release)
	h.waitIdle("drain evicted victim callback")
	if len(s2.details) > maxForecastDetailCache || s2.details[victim] != nil {
		t.Fatalf("cache violated cap or resurrected victim: len=%d", len(s2.details))
	}
}

func TestSmartUpdatesCanceledWriteWithPendingRereadReloads(t *testing.T) {
	t.Run("SetSmartUpdates canceled with again", func(t *testing.T) {
		var serverEnabled atomic.Bool
		serverEnabled.Store(true)
		writeEntered := make(chan struct{})
		conn := &stubForecastConn{
			smartGetFn: func(context.Context) (bool, error) { return serverEnabled.Load(), nil },
			smartSetFn: func(context.Context, bool) (bool, error) {
				close(writeEntered)
				return false, context.Canceled
			},
		}
		h := newForecastHarness(t, conn)
		h.a.ensureUpdateForecasts().support = forecastSupportYes
		h.a.setSmartUpdates(true)
		<-writeEntered
		h.a.changes.Change = backend.Change{Settings: true}
		h.a.applyChanges()
		h.waitIdle("canceled write triggers reread")
		sm := &h.a.updateForecasts.smart
		if sm.status != forecastsReady || sm.value != smartUpdatesEnabled || conn.smartGetCalls.Load() != 1 {
			t.Fatalf("after canceled write + again: status=%v value=%v getCalls=%d",
				sm.status, sm.value, conn.smartGetCalls.Load())
		}
	})

	t.Run("probe canceled during write with again", func(t *testing.T) {
		probeEntered := make(chan struct{})
		var probed atomic.Bool
		conn := &stubForecastConn{
			supportedFn: func(context.Context) (bool, error) {
				if probed.CompareAndSwap(false, true) {
					close(probeEntered)
					return false, context.Canceled
				}
				return true, nil
			},
			smartGetFn: func(context.Context) (bool, error) { return true, nil },
		}
		h := newForecastHarness(t, conn)
		h.a.setSmartUpdates(false)
		<-probeEntered
		h.a.changes.Change = backend.Change{Settings: true}
		h.a.applyChanges()
		h.waitIdle("canceled probe write triggers reread")
		sm := &h.a.updateForecasts.smart
		if sm.status != forecastsReady || sm.value != smartUpdatesEnabled || conn.smartGetCalls.Load() != 1 {
			t.Fatalf("after canceled probe write + again: status=%v value=%v getCalls=%d",
				sm.status, sm.value, conn.smartGetCalls.Load())
		}
	})
}

func TestSmartUpdatesWriteSupersedingReadSettlesOnFailure(t *testing.T) {
	t.Run("refresh superseded by failed write", func(t *testing.T) {
		var reads atomic.Int32
		readEntered := make(chan struct{}, 1)
		conn := &stubForecastConn{
			smartGetFn: func(ctx context.Context) (bool, error) {
				if reads.Add(1) == 1 {
					return true, nil
				}
				readEntered <- struct{}{}
				<-ctx.Done()
				return false, ctx.Err()
			},
			smartSetFn: func(context.Context, bool) (bool, error) {
				return false, backend.ErrServerBusy
			},
		}
		h := newForecastHarness(t, conn)
		h.a.loadSmartUpdates()
		h.waitIdle("initial smart load")
		sm := &h.a.updateForecasts.smart

		// Change.Settings refreshes the loaded value; the write cancels that read.
		h.a.changes.Change = backend.Change{Settings: true}
		h.a.applyChanges()
		<-readEntered
		if sm.status != forecastsLoading {
			t.Fatalf("refresh status = %v, want loading", sm.status)
		}
		h.a.setSmartUpdates(false)
		h.waitIdle("failed write after superseded refresh")
		if sm.status != forecastsReady || sm.value != smartUpdatesEnabled || !sm.stale || sm.readCancel != nil {
			t.Fatalf("after failed write: status=%v value=%v stale=%v reading=%v",
				sm.status, sm.value, sm.stale, sm.readCancel != nil)
		}
		if !errors.Is(sm.saveErr, backend.ErrServerBusy) || !sm.saveRetryable {
			t.Fatalf("saveErr = %v retryable=%v, want ErrServerBusy", sm.saveErr, sm.saveRetryable)
		}
	})

	t.Run("initial read superseded by failed write probe", func(t *testing.T) {
		var probes atomic.Int32
		probeEntered := make(chan struct{}, 1)
		conn := &stubForecastConn{
			supportedFn: func(ctx context.Context) (bool, error) {
				switch probes.Add(1) {
				case 1:
					// Initial read: blocks until the write cancels it.
					probeEntered <- struct{}{}
					<-ctx.Done()
					return false, ctx.Err()
				case 2:
					// The write's own probe fails.
					return false, backend.ErrServerBusy
				}
				return true, nil
			},
			smartGetFn: func(context.Context) (bool, error) { return true, nil },
		}
		h := newForecastHarness(t, conn)
		h.a.loadSmartUpdates()
		<-probeEntered
		h.a.setSmartUpdates(false)
		h.waitIdle("failed write probe after superseded initial read")
		sm := &h.a.updateForecasts.smart
		if sm.status != forecastsReady || sm.value != smartUpdatesEnabled || conn.smartGetCalls.Load() != 1 {
			t.Fatalf("after failed write probe: status=%v value=%v getCalls=%d",
				sm.status, sm.value, conn.smartGetCalls.Load())
		}
		if !errors.Is(sm.saveErr, backend.ErrServerBusy) {
			t.Fatalf("saveErr = %v, want ErrServerBusy", sm.saveErr)
		}
	})
}

func TestUpdateForecastInvalidationChecksLiveDetails(t *testing.T) {
	conn := &stubForecastConn{
		forecastsFn: func(context.Context, backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			return []backend.UpdateForecast{{
				WorkID:         42,
				PrimaryMangaID: 420,
				// Summary does not list member 421 yet; only liveDetails() knows it belongs to work 42.
				History: []backend.ChapterRelease{{MangaID: 420, SourceID: "s1", ChapterID: 1, At: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}},
			}}, nil
		},
	}
	h := newForecastHarness(t, conn)
	h.a.ensureUpdateForecasts().support = forecastSupportYes
	key := forecasts.WorkKey{WorkID: 42}
	h.a.loadWorkForecast(key)
	h.waitIdle("load work 42 forecast")

	// Register work 42 with member 421 via a live non-a.detail home (resuming).
	h.a.detail = nil
	h.a.resuming = &resume{
		home: &detail{
			m:    &manga{id: 420},
			work: &workDetail{work: backend.Work{ID: 42, PrimaryMangaID: 420, MangaIDs: []int{420, 421}}},
		},
	}
	h.a.changes.Change = backend.Change{Manga: []int{421}}
	h.a.applyChanges()
	if !h.a.workForecast(key).stale {
		t.Fatal("expected liveDetails() member match to invalidate work 42 forecast")
	}
}

func TestUpdateForecastInitialWorkLoadChecksLiveDetails(t *testing.T) {
	var calls atomic.Int32
	firstEntered := make(chan struct{})
	firstRelease := make(chan struct{})
	conn := &stubForecastConn{
		forecastsFn: func(context.Context, backend.UpdateForecastQuery) ([]backend.UpdateForecast, error) {
			chapter := 2
			if calls.Add(1) == 1 {
				// Pre-change response, held until after the invalidation.
				close(firstEntered)
				<-firstRelease
				chapter = 1
			}
			return []backend.UpdateForecast{{
				WorkID:         42,
				PrimaryMangaID: 420,
				History:        []backend.ChapterRelease{{MangaID: 420, SourceID: "s1", ChapterID: chapter, At: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}},
			}}, nil
		},
	}
	h := newForecastHarness(t, conn)
	h.a.ensureUpdateForecasts().support = forecastSupportYes
	key := forecasts.WorkKey{WorkID: 42}

	// Work 42 is known only through a live detail, not the library projection.
	h.a.detail = nil
	h.a.resuming = &resume{
		home: &detail{
			m:    &manga{id: 420},
			work: &workDetail{work: backend.Work{ID: 42, PrimaryMangaID: 420, MangaIDs: []int{420, 421}}},
		},
	}
	h.a.loadWorkForecast(key)
	<-firstEntered

	h.a.changes.Change = backend.Change{Manga: []int{421}}
	h.a.applyChanges()
	close(firstRelease)
	h.waitIdle("initial work load refetch")

	if got := conn.forecastCalls.Load(); got != 2 {
		t.Fatalf("UpdateForecasts calls = %d, want 2 (initial load refetched)", got)
	}
	d := h.a.workForecast(key)
	if d.status != forecastsReady || d.stale || len(d.summary.History) != 1 || d.summary.History[0].ChapterID != 2 {
		t.Fatalf("detail = status:%v stale:%v history:%+v, want refetched chapter 2", d.status, d.stale, d.summary.History)
	}
}

func TestCatchUpPreservesNewerUpdateProgress(t *testing.T) {
	a, drain := newQueuedPinTestApp(t, &stubForecastConn{})
	a.libraryWriting = true
	a.job = &updateJob{running: true}
	a.catchUp()
	a.jobChanged(updateJob{running: true, done: 3})
	drain(1)
	if !a.job.running || a.job.done != 3 || a.libraryPending {
		t.Fatalf("late reconnect ended active check: %+v", a.job)
	}
}

func TestCheckUpdatesCoalescesAndRespectsCompletion(t *testing.T) {
	c := &stubForecastConn{updateLibFn: func(context.Context) (backend.UpdateJob, error) {
		return backend.UpdateJob{Running: true}, nil
	}}
	a, drain := newQueuedPinTestApp(t, c)
	a.libraryWriting = true
	a.checkUpdates()
	a.checkUpdates()
	a.jobChanged(updateJob{running: true})
	a.jobChanged(updateJob{})
	drain(int(a.inflight.Load()))
	if c.updateLibCalls.Load() != 1 || a.job.running {
		t.Fatalf("starts=%d, job after completion=%+v", c.updateLibCalls.Load(), a.job)
	}
}
