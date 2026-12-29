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

	// Leave the push stream out of the wake: dropping it makes the app probe its server, and a probe that runs after cleanup stops embedded
	// Shiki would start it again in the directory being removed.
	h.a.watchWake = nil

	// Simulate overnight sleep: wall clock jumps 7 hours past midnight without advancing monotonic timers.
	now = now.Add(7 * time.Hour)
	act(func() { h.a.onSystemResume() })()

	if !h.a.now.Equal(now) {
		t.Fatalf("a.now after resume = %v, want %v", h.a.now, now)
	}
	// Overdue auto-sync must run immediately.
	h.round("overdue auto-sync on wake")
	h.finish(nil)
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

// Screen lock -> unlock without a system suspend/resume must still trigger an SSE reconnect,
// and a backward wall-clock jump must not trap reconnectWatchDebounced inside the debounce window.
func TestPowerUnlockOnlyAndClockRollbackReconnectSSE(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	a := newApp(&config{}, &backend.MemoryKeyring{}, func(fn func()) { fn() })
	a.clock = func() time.Time { return now }
	a.now = now
	a.watchWake = make(chan struct{}, 4)

	// Unlock alone (no OnResume) must trigger SSE reconnect.
	a.onScreenLock()
	now = now.Add(10 * time.Minute)
	a.onScreenUnlock()
	if got := len(a.watchWake); got != 1 {
		t.Fatalf("wake signals after unlock-only = %d, want 1", got)
	}
	<-a.watchWake

	// Backward wall-clock jump (d < 0) must not suppress reconnect.
	now = now.Add(-3 * time.Hour)
	a.onScreenLock()
	a.onScreenUnlock()
	if got := len(a.watchWake); got != 1 {
		t.Fatalf("wake signals after wall-clock rollback = %d, want 1", got)
	}
	<-a.watchWake

	// Subsequent unlock within wakeDebounce after rollback is debounced using the new wall clock.
	now = now.Add(time.Second)
	a.onScreenUnlock()
	if got := len(a.watchWake); got != 0 {
		t.Fatalf("wake signals within debounce after rollback = %d, want 0", got)
	}
}

// Backward wall-clock jumps must not stretch pending auto-sync timers beyond their scheduled waits.
func TestPowerClockRollbackClampsAutoSyncWait(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)
	a := newApp(&config{}, &backend.MemoryKeyring{}, func(fn func()) { fn() })
	a.clock = func() time.Time { return now }
	a.now = now

	oldWrite, oldMin := syncAfterWrite, syncMinute
	syncAfterWrite = 10 * time.Second
	syncMinute = time.Minute
	t.Cleanup(func() {
		syncAfterWrite = oldWrite
		syncMinute = oldMin
	})

	r := &autoSync{
		conn: syncConnection{URL: "http://127.0.0.1:1/sync", Token: "tok", Auto: true, Minutes: 15},
	}
	a.syncAuto = r
	t.Cleanup(r.clearTimers)

	// Schedule both a post-write delay (10s) and a retry backoff tick (30s < 15m interval).
	a.syncSoon(r)
	a.syncTick(r, 30*time.Second)

	// Roll wall clock backward by 3 hours and trigger unlock.
	now = now.Add(-3 * time.Hour)
	a.onScreenUnlock()

	if got := r.write.due.Sub(now); got != 10*time.Second {
		t.Fatalf("writeDue remaining after rollback = %v, want 10s", got)
	}
	if r.write.wait != 10*time.Second {
		t.Fatalf("writeWait after rollback = %v, want 10s", r.write.wait)
	}
	if got := r.tick.due.Sub(now); got != 30*time.Second {
		t.Fatalf("tickDue remaining after rollback = %v, want 30s", got)
	}
	if r.tick.wait != 30*time.Second {
		t.Fatalf("tickWait after rollback = %v, want 30s", r.tick.wait)
	}

	// Normal forward progress shrinks remaining wait, and a later rollback stays clamped to that reduced bound.
	now = now.Add(4 * time.Second)
	a.onSystemResume()
	if got := r.write.due.Sub(now); got != 6*time.Second {
		t.Fatalf("writeDue remaining after 4s forward = %v, want 6s", got)
	}
	if got := r.tick.due.Sub(now); got != 26*time.Second {
		t.Fatalf("tickDue remaining after 4s forward = %v, want 26s", got)
	}

	now = now.Add(-2 * time.Hour)
	a.onSystemResume()
	if got := r.write.due.Sub(now); got != 6*time.Second {
		t.Fatalf("writeDue remaining after second rollback = %v, want 6s", got)
	}
	if got := r.tick.due.Sub(now); got != 26*time.Second {
		t.Fatalf("tickDue remaining after second rollback = %v, want 26s", got)
	}
}

// Backward wall-clock jumps must not postpone scheduled self-update checks beyond their scheduled wait.
func TestPowerClockRollbackClampsUpdateCheckWait(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)
	a := newApp(&config{}, &backend.MemoryKeyring{}, func(fn func()) { fn() })
	a.clock = func() time.Time { return now }
	a.now = now

	prevChan := buildChannel
	buildChannel = updateChannelDev
	t.Cleanup(func() { buildChannel = prevChan })

	feed := &fakeFeed{enabled: true}
	a.shell.updates = feed
	t.Cleanup(a.stopUpdates)

	a.scheduleUpdateCheck(updateFirstCheck)

	// Roll wall clock backward by 3 hours and trigger unlock.
	now = now.Add(-3 * time.Hour)
	a.onScreenUnlock()

	u := a.selfUpdate
	if got := u.next.due.Sub(now); got != updateFirstCheck {
		t.Fatalf("nextAt remaining after rollback = %v, want %v", got, updateFirstCheck)
	}
	if u.next.wait != updateFirstCheck {
		t.Fatalf("nextWait after rollback = %v, want %v", u.next.wait, updateFirstCheck)
	}

	// Schedule full interval (6h), advance 1h, then roll back 4h: remaining wait must stay clamped to 5h.
	a.scheduleUpdateCheck(updateEvery)
	now = now.Add(time.Hour)
	a.onSystemResume()
	want := updateEvery - time.Hour
	if got := u.next.due.Sub(now); got != want {
		t.Fatalf("nextAt remaining after 1h forward = %v, want %v", got, want)
	}
	now = now.Add(-4 * time.Hour)
	a.onScreenUnlock()
	if got := u.next.due.Sub(now); got != want {
		t.Fatalf("nextAt remaining after 4h rollback = %v, want %v", got, want)
	}
	if u.next.wait != want {
		t.Fatalf("nextWait after 4h rollback = %v, want %v", u.next.wait, want)
	}
	if feed.checkCount() != 0 {
		t.Fatalf("unexpected update check count during rollback clamping: %d", feed.checkCount())
	}
}

// If the OS misses OnResume after OnSuspend, systemSuspended must still clear on screen unlock
// or window reactivation (readingFront(true) / backToWindow) so reading reports are not stuck
// until restart. During quitFlushing, reactivation must still be ignored.
func TestPowerMissedResumeRecoversOnUnlockOrWindowActivation(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	awake := 0
	h.a.shell.keepAwake = func() func() { awake++; return func() { awake-- } }
	h.connect()

	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.Local)
	h.a.clock = func() time.Time { return now }
	h.a.now = now

	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("reader", func() bool { return h.a.screen == screenReader })

	rc := &countingReadingConn{Conn: h.a.conn}
	h.a.conn = rc
	h.a.front = true
	act(func() { h.a.readingSeen(true) })()
	if h.a.reading.visit == nil {
		t.Fatal("readingSeen did not start a visit")
	}

	// 1. Missed OnResume recovers on onScreenUnlock.
	now = now.Add(30 * time.Second)
	act(func() {
		h.a.onSystemSuspend()
		h.a.onScreenLock()
	})()
	if rc.calls.Load() != 0 || !h.a.systemSuspended {
		t.Fatalf("after suspend: calls=%d suspended=%v, want 0/true", rc.calls.Load(), h.a.systemSuspended)
	}
	act(func() { h.a.onScreenUnlock() })()
	if h.a.systemSuspended || h.a.systemLocked || awake != 1 {
		t.Fatalf("onScreenUnlock did not clear suspend/lock: suspended=%v locked=%v awake=%d",
			h.a.systemSuspended, h.a.systemLocked, awake)
	}
	h.until("reading flushed after unlock", func() bool { return rc.calls.Load() == 1 })

	// 2. Missed OnResume recovers on window reactivation (readingFront(true)).
	now = now.Add(30 * time.Second)
	act(func() {
		h.a.onSystemSuspend()
		h.a.readingFront(false)
	})()
	if rc.calls.Load() != 1 || !h.a.systemSuspended {
		t.Fatalf("after second suspend: calls=%d suspended=%v, want 1/true", rc.calls.Load(), h.a.systemSuspended)
	}
	act(func() { h.a.readingFront(true) })()
	if h.a.systemSuspended || awake != 1 {
		t.Fatalf("readingFront(true) did not clear systemSuspended: suspended=%v awake=%d",
			h.a.systemSuspended, awake)
	}
	h.until("reading flushed after readingFront(true)", func() bool { return rc.calls.Load() == 2 })

	// 3. Missed OnResume recovers on window restore/show (backToWindow).
	now = now.Add(30 * time.Second)
	act(func() {
		h.a.leaveWindow()
		h.a.onSystemSuspend()
	})()
	if rc.calls.Load() != 2 || !h.a.systemSuspended {
		t.Fatalf("after third suspend: calls=%d suspended=%v, want 2/true", rc.calls.Load(), h.a.systemSuspended)
	}
	act(func() { h.a.backToWindow() })()
	if h.a.systemSuspended || awake != 1 {
		t.Fatalf("backToWindow did not clear systemSuspended: suspended=%v awake=%d",
			h.a.systemSuspended, awake)
	}
	h.until("reading flushed after backToWindow", func() bool { return rc.calls.Load() == 3 })

	// 4. During quitFlushing, window reactivation must not clear systemSuspended.
	act(func() {
		h.a.systemSuspended = true
		h.a.quitting = quitFlushing
		h.a.readingFront(true)
		h.a.backToWindow()
	})()
	if !h.a.systemSuspended {
		t.Fatal("window reactivation cleared systemSuspended during quitFlushing")
	}
}
