package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type countingReadingConn struct {
	backend.Conn
	calls atomic.Int32
}

func (c *countingReadingConn) RecordReading(context.Context, backend.ReadingSession) error {
	c.calls.Add(1)
	return nil
}

// Lock screen, system suspend, and WindowHidden must release KeepAwake immediately and pause reading
// without launching network sends during suspend. Resuming while still locked must keep both paused
// until the screen unlocks.
func TestPowerLockSuspendAndWindowHiddenReleaseKeepAwakeAndPauseReading(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	awake := 0
	h.a.shell.keepAwake = func() func() { awake++; return func() { awake-- } }
	h.connect()

	now := time.Date(2026, 12, 23, 21, 0, 0, 0, time.Local)
	h.a.clock = func() time.Time { return now }
	h.a.now = now

	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })
	if awake != 1 {
		t.Fatalf("opening reader did not acquire keepAwake: %d", awake)
	}

	// Attach a Shiki-capable ReadingSessions wrapper so reading reports are active.
	rc := &countingReadingConn{Conn: h.a.conn}
	h.a.conn = rc
	h.a.front = true
	act(func() { h.a.readingSeen(true) })()
	v := h.a.reading.visit
	if v == nil {
		t.Fatal("readingSeen did not start a visit")
	}

	// 1. WindowHidden (e.g. macOS Cmd+H / Spaces) releases KeepAwake and re-acquires when shown.
	act(func() { h.a.setWindowHidden(true) })()
	if awake != 0 {
		t.Fatalf("WindowHidden did not release keepAwake: %d", awake)
	}
	act(func() { h.a.setWindowHidden(false) })()
	if awake != 1 {
		t.Fatalf("clearing WindowHidden did not re-acquire keepAwake: %d", awake)
	}

	// 2. System suspend releases KeepAwake, pauses reading, and avoids network sends while suspending.
	now = now.Add(30 * time.Second)
	act(func() { h.a.onSystemSuspend() })()
	if awake != 0 {
		t.Fatalf("onSystemSuspend did not release keepAwake: %d", awake)
	}
	if rc.calls.Load() != 0 {
		t.Fatalf("onSystemSuspend started network RecordReading calls: %d", rc.calls.Load())
	}
	if len(h.a.reading.outbox) != 1 || h.a.reading.outbox[0].s.Active != 30*time.Second {
		t.Fatalf("onSystemSuspend did not pause & queue 30s active reading: outbox=%+v", h.a.reading.outbox)
	}

	// Advance time during sleep: paused visit must not accumulate active time.
	now = now.Add(2 * time.Minute)
	if got := v.Report(now, false).Active; got != 30*time.Second {
		t.Fatalf("reading visit accumulated active time during suspend: got %v, want 30s", got)
	}

	// 3. Lock screen before resume: resuming from sleep while still locked must NOT re-acquire keepAwake or resume reading.
	act(func() { h.a.onScreenLock() })()
	act(func() { h.a.onSystemResume() })()
	if awake != 0 {
		t.Fatalf("onSystemResume while screen is still locked re-acquired keepAwake: %d", awake)
	}
	now = now.Add(1 * time.Minute)
	if got := v.Report(now, false).Active; got != 30*time.Second {
		t.Fatalf("reading visit resumed while screen was still locked: got %v, want 30s", got)
	}
	// Queued report from suspend should be flushed once system resumed.
	h.until("flush reading after resume", func() bool { return rc.calls.Load() >= 1 })

	// 4. Screen unlock restores keepAwake and resumes reading.
	act(func() { h.a.onScreenUnlock() })()
	if awake != 1 {
		t.Fatalf("onScreenUnlock did not re-acquire keepAwake: %d", awake)
	}
	now = now.Add(20 * time.Second)
	if got := v.Report(now, false).Active; got != 50*time.Second {
		t.Fatalf("reading visit did not resume after screen unlock: got %v, want 50s", got)
	}
}

// Overnight sleep freezes monotonic timers. On resume, a.now and dayTurn must update immediately,
// and overdue auto-sync and self-update checks must run without waiting for their old monotonic timers.
func TestPowerResumeRefreshesDayTurnAndOverdueTimers(t *testing.T) {
	now := time.Date(2026, 12, 23, 23, 50, 0, 0, time.Local)

	// Part A: dayTurn + autoSync overdue check.
	h := newAutoSyncHarness(t)
	h.a.clock = func() time.Time { return now }
	h.a.now = now
	if h.a.resetDayTurn != nil {
		h.a.resetDayTurn()
	}

	// Enable auto-sync with a long interval (15 minutes) so the monotonic timer cannot fire during this test.
	oldMin := syncMinute
	syncMinute = time.Minute
	t.Cleanup(func() { syncMinute = oldMin })
	act(func() {
		h.a.syncSaved(h.a.syncAuto, syncConnection{URL: "http://127.0.0.1:1/sync", Token: "tok", Auto: true, Minutes: 15}, false)
	})()
	if len(h.f.calls) != 0 {
		t.Fatalf("unexpected immediate sync call: %d", len(h.f.calls))
	}

	// Part B: self-update overdue check on the same app.
	prevChan := buildChannel
	buildChannel = updateChannelDev
	t.Cleanup(func() { buildChannel = prevChan })
	feed := &fakeFeed{enabled: true}
	h.a.shell.updates = feed
	t.Cleanup(h.a.stopUpdates)
	act(func() { h.a.scheduleUpdateCheck(6 * time.Hour) })()
	if feed.checkCount() != 0 {
		t.Fatalf("unexpected immediate update check: %d", feed.checkCount())
	}

	// Simulate overnight sleep: wall clock jumps 7 hours past midnight without advancing monotonic timers.
	now = now.Add(7 * time.Hour)
	act(func() { h.a.onSystemResume() })()

	if !h.a.now.Equal(now) {
		t.Fatalf("a.now after resume = %v, want %v", h.a.now, now)
	}
	// Overdue auto-sync must run immediately.
	h.round("overdue auto-sync on wake")
	h.f.results <- nil
	// Overdue self-update check must run immediately.
	h.until("overdue self-update check on wake", func() bool { return feed.checkCount() == 1 })
	if h.f.overlap.Load() {
		t.Fatal("auto-sync rounds overlapped")
	}
}

// Rapid OnResume + OnUnlockScreen or duplicate OnResume within wakeDebounce must only trigger
// a single SSE wake signal, and resume/unlock during quitFlushing must be ignored.
func TestPowerResumeAndUnlockDebounceSSEReconnect(t *testing.T) {
	now := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	a := newApp(&config{}, &backend.MemoryKeyring{}, func(fn func()) { fn() })
	a.clock = func() time.Time { return now }
	a.now = now
	a.watchWake = make(chan struct{}, 4)

	a.onSystemSuspend()
	a.onScreenLock()

	// Resume triggers one SSE wake reconnect.
	a.onSystemResume()
	if got := len(a.watchWake); got != 1 {
		t.Fatalf("wake signals after first resume = %d, want 1", got)
	}

	// Unlock 1s later and a duplicate resume 2s later must be debounced.
	now = now.Add(time.Second)
	a.onScreenUnlock()
	now = now.Add(time.Second)
	a.onSystemResume()
	if got := len(a.watchWake); got != 1 {
		t.Fatalf("wake signals within debounce window = %d, want 1", got)
	}

	// Drain and advance past wakeDebounce: next resume triggers again.
	<-a.watchWake
	now = now.Add(wakeDebounce + time.Second)
	a.onSystemResume()
	if got := len(a.watchWake); got != 1 {
		t.Fatalf("wake signals after debounce window = %d, want 1", got)
	}
	<-a.watchWake

	// During quitFlushing, resume and unlock must be ignored.
	a.systemSuspended, a.systemLocked = true, true
	a.quitting = quitFlushing
	now = now.Add(wakeDebounce + time.Second)
	a.onSystemResume()
	a.onScreenUnlock()
	if !a.systemSuspended || !a.systemLocked || len(a.watchWake) != 0 {
		t.Fatalf("resume/unlock mutated state during quitFlushing: suspended=%v locked=%v wakes=%d",
			a.systemSuspended, a.systemLocked, len(a.watchWake))
	}
}
