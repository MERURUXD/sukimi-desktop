package app

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/connect"
)

// Variables so tests can shorten them.
var (
	syncAfterWrite = 10 * time.Second
	syncRetryFirst = 30 * time.Second
	syncMinute     = time.Minute
	syncHost       = (*connect.Dialer).LocalSync
)

const (
	syncDefaultMinutes = 15
	syncMaxMinutes     = 24 * 60
)

// autoSync is the only runner for built-in SyncYomi rounds of the session,
// manual or automatic, so one account never has two in flight. It belongs to
// the session generation; resetSession discards it with its timers.
type autoSync struct {
	host    connect.LocalSync
	conn    syncConnection // The saved record; zero when none.
	loaded  bool           // conn reflects storage; a late startup read must not replace it.
	running bool
	manual  bool
	cancel  context.CancelFunc
	// dirty records a synced local write since the current or last round
	// began. Shiki computes the delta itself; this only schedules the round.
	dirty      bool
	writeAt    int // Token of the pending post-write round.
	tickAt     int // Token of the pending interval or retry round.
	writeTimer *time.Timer
	tickTimer  *time.Timer
	writeDue   time.Time     // Wall-clock target for the pending post-write round.
	tickDue    time.Time     // Wall-clock target for the pending interval or retry round.
	writeWait  time.Duration // Scheduled wait bound for writeDue when re-arming after clock rollback.
	tickWait   time.Duration // Scheduled wait bound for tickDue when re-arming after clock rollback.
	retries    int
	lastOK     time.Time
	failed     bool
	// paused waits for the user to confirm the destination again. Background
	// rounds never send consent.
	paused bool
}

func (c syncConnection) every() time.Duration {
	n := c.Minutes
	if n <= 0 {
		n = syncDefaultMinutes
	}
	return time.Duration(n) * syncMinute
}

func (c syncConnection) interval() int {
	if c.Minutes <= 0 {
		return syncDefaultMinutes
	}
	return c.Minutes
}

// syncRunner returns the session runner, creating it for built-in Shiki.
// Creation loads the saved record and runs the launch round when enabled.
func (a *app) syncRunner() *autoSync {
	if a.syncAuto != nil || !a.hasLocalSync() {
		return a.syncAuto
	}
	r := &autoSync{host: syncHost(a.dial)}
	a.syncAuto = r
	post := a.post
	a.dial.OnLocalWrite(func() {
		post(func() {
			if a.syncAuto == r {
				a.localWrote(r)
			}
		})
	})
	keys, account := a.keys, a.account
	a.later(func() func() {
		raw, err := backend.LoadSecret(syncSlot(keys, account))
		var c syncConnection
		ok := err == nil && json.Unmarshal([]byte(raw), &c) == nil && c.valid()
		return func() {
			if ok && a.syncAuto == r && !r.loaded {
				a.syncSaved(r, c, true)
			}
		}
	})
	return r
}

func (r *autoSync) clearTimers() {
	r.writeAt++
	r.tickAt++
	if r.writeTimer != nil {
		r.writeTimer.Stop()
		r.writeTimer = nil
	}
	if r.tickTimer != nil {
		r.tickTimer.Stop()
		r.tickTimer = nil
	}
	r.writeDue, r.tickDue = time.Time{}, time.Time{}
	r.writeWait, r.tickWait = 0, 0
}

func (a *app) stopSyncRunner() {
	r := a.syncAuto
	if r == nil {
		return
	}
	a.syncAuto = nil
	r.clearTimers()
	if r.cancel != nil {
		r.cancel()
	}
	a.dial.OnLocalWrite(nil)
}

// syncSaved applies a record the user stored or forgot. A new destination
// starts over. launch runs a round at once, as on startup or when enabled.
func (a *app) syncSaved(r *autoSync, c syncConnection, launch bool) {
	if c.URL != r.conn.URL || c.Token != r.conn.Token {
		r.paused, r.failed, r.retries, r.lastOK = false, false, 0, time.Time{}
	}
	r.conn, r.loaded = c, true
	r.clearTimers()
	if !r.auto() {
		if r.running && !r.manual {
			r.cancel()
		}
		return
	}
	if launch {
		a.autoSyncRun(r)
		return
	}
	if !r.running {
		a.syncTick(r, c.every())
	}
}

func (r *autoSync) auto() bool { return r.conn.Auto && r.conn.URL != "" }

func (a *app) localWrote(r *autoSync) {
	if !r.auto() {
		return
	}
	r.dirty = true
	// Reading saves progress page by page. Wait until the reader closes.
	if r.running || r.paused || a.reader != nil {
		return
	}
	a.syncSoon(r)
}

// readerClosedSync schedules the round for progress saved while reading.
// The final progress write lands later and restarts the delay.
func (a *app) readerClosedSync() {
	if r := a.syncAuto; r != nil && r.dirty && r.auto() && !r.running && !r.paused {
		a.syncSoon(r)
	}
}

func (a *app) syncSoon(r *autoSync) {
	a.syncSoonAfter(r, syncAfterWrite)
}

func (a *app) syncSoonAfter(r *autoSync, wait time.Duration) {
	if r.writeTimer != nil {
		r.writeTimer.Stop()
		r.writeTimer = nil
	}
	if wait < 0 {
		wait = 0
	}
	r.writeAt++
	token := r.writeAt
	r.writeDue = a.wallNow().Add(wait)
	r.writeWait = wait
	r.writeTimer = a.syncAfter(r, wait, func() {
		if r.writeAt == token {
			r.writeTimer, r.writeDue, r.writeWait = nil, time.Time{}, 0
			// A reader opened during the delay holds the round. dirty stays set,
			// so readerClosedSync schedules it again.
			if a.reader == nil {
				a.autoSyncRun(r)
			}
		}
	})
}

func (a *app) syncTick(r *autoSync, wait time.Duration) {
	if r.tickTimer != nil {
		r.tickTimer.Stop()
		r.tickTimer = nil
	}
	if wait < 0 {
		wait = 0
	}
	r.tickAt++
	token := r.tickAt
	r.tickDue = a.wallNow().Add(wait)
	r.tickWait = wait
	r.tickTimer = a.syncAfter(r, wait, func() {
		if r.tickAt == token {
			r.tickTimer, r.tickDue, r.tickWait = nil, time.Time{}, 0
			a.autoSyncRun(r)
		}
	})
}

func (a *app) syncAfter(r *autoSync, wait time.Duration, fn func()) *time.Timer {
	gen := a.gen
	return time.AfterFunc(wait, func() {
		a.post(func() {
			if gen == a.gen && a.syncAuto == r {
				fn()
			}
		})
	})
}

// resumeAutoSync checks wall-clock deadlines after system wake so timers paused during sleep
// either fire immediately when overdue or re-arm for their remaining wall-clock time.
func (a *app) resumeAutoSync() {
	r := a.syncAuto
	if r == nil || !r.auto() || r.paused || r.running {
		return
	}
	now := a.wallNow()
	writeOverdue := !r.writeDue.IsZero() && !now.Before(r.writeDue)
	tickOverdue := !r.tickDue.IsZero() && !now.Before(r.tickDue)
	if tickOverdue || (writeOverdue && a.reader == nil) {
		a.autoSyncRun(r)
		return
	}
	if writeOverdue {
		// A reader opened during the delay holds the round. dirty stays set,
		// so readerClosedSync schedules it again.
		r.writeAt++
		if r.writeTimer != nil {
			r.writeTimer.Stop()
			r.writeTimer = nil
		}
		r.writeDue, r.writeWait = time.Time{}, 0
	} else if !r.writeDue.IsZero() {
		a.syncSoonAfter(r, min(r.writeDue.Sub(now), r.writeWait, syncAfterWrite))
	}
	if !r.tickDue.IsZero() {
		a.syncTick(r, min(r.tickDue.Sub(now), r.tickWait, r.conn.every()))
	}
}

func (a *app) autoSyncRun(r *autoSync) {
	if r.auto() && !r.paused {
		a.syncRound(r, r.conn, false, false, nil, nil)
	}
}

// syncRound starts one exchange unless another is in flight. Only a manual
// round may carry the user's consent.
func (a *app) syncRound(r *autoSync, c syncConnection, confirm, manual bool, progress func(string), done func(error, bool)) bool {
	if r.running {
		return false
	}
	ctx, cancel := context.WithCancel(a.sessionCtx)
	r.running, r.manual, r.cancel, r.dirty = true, manual, cancel, false
	r.clearTimers()
	host, cfg := r.host, connect.SyncYomiConfig{URL: c.URL, Token: c.Token, Confirm: confirm}
	a.later(func() func() {
		err := host.SyncYomi(ctx, cfg, func(stage string) {
			if progress != nil {
				a.post(func() {
					if ctx.Err() == nil {
						progress(stage)
					}
				})
			}
		})
		return func() {
			canceled := ctx.Err() != nil || errors.Is(err, context.Canceled)
			cancel()
			r.running, r.manual, r.cancel = false, false, nil
			switch {
			case err == nil:
				r.lastOK, r.failed, r.retries, r.paused = time.Now(), false, 0, false
				a.loadLibrary()
			case canceled:
			case errors.Is(err, connect.ErrSyncYomiConsent):
				if !manual && !r.paused {
					a.say(a.messages().SettingsSyncYomiAutoPausedNotice())
				}
				r.paused = true
			default:
				r.failed = true
				if !manual {
					r.retries++
				}
			}
			if done != nil {
				done(err, canceled)
			}
			if a.syncAuto == r {
				a.syncNext(r)
			}
		}
	})
	return true
}

// syncNext runs pending local changes after the write delay, then keeps the
// interval so remote changes arrive without local edits. Failures back off.
func (a *app) syncNext(r *autoSync) {
	if !r.auto() || r.paused {
		return
	}
	if r.dirty && a.reader == nil {
		a.syncSoon(r)
	}
	wait := r.conn.every()
	if r.failed && r.retries > 0 {
		wait = min(wait, syncRetryFirst<<min(r.retries-1, 10))
	}
	a.syncTick(r, wait)
}
