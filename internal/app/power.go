package app

import "time"

// wakeDebounce suppresses duplicate SSE reconnect triggers when OnResume and OnUnlockScreen
// (or repeated OS wake notifications) arrive back-to-back.
var wakeDebounce = 5 * time.Second

// wallNow returns the current wall-clock time with the monotonic reading stripped so deadline
// comparisons reflect actual time elapsed across system sleep.
func (a *app) wallNow() time.Time {
	if a.clock != nil {
		return a.clock().Round(0)
	}
	return time.Now().Round(0)
}

func (a *app) systemAway() bool {
	return a.systemLocked || a.systemSuspended
}

func (a *app) setWindowHidden(hidden bool) {
	a.windowHidden = hidden
	a.syncAwake()
	if !hidden {
		a.quickenDownloads()
	}
}

// onSystemSuspend releases keep-awake and pauses reading synchronously without launching
// network sends while the OS is suspending.
func (a *app) onSystemSuspend() {
	a.systemSuspended = true
	a.syncAwake()
	a.readingPause()
}

func (a *app) onScreenLock() {
	a.systemLocked = true
	a.syncAwake()
	a.readingPause()
}

func (a *app) onSystemResume() {
	if a.quitting != quitRunning {
		return
	}
	a.systemSuspended = false
	a.syncAwake()
	a.readingResume()
	a.refreshDayTurn()
	a.resumeTimers()
	a.reconnectWatchDebounced()
}

func (a *app) onScreenUnlock() {
	if a.quitting != quitRunning {
		return
	}
	a.systemLocked = false
	a.systemSuspended = false
	a.syncAwake()
	a.readingResume()
	a.refreshDayTurn()
	a.resumeTimers()
	a.reconnectWatchDebounced()
}

func (a *app) refreshDayTurn() {
	if a.resetDayTurn != nil {
		a.resetDayTurn()
		return
	}
	a.now = a.wallNow()
	a.touchActiveDetailStrip()
}

func (a *app) resumeTimers() {
	a.resumeAutoSync()
	a.resumeUpdateCheck()
	a.sendReading()
}

func (a *app) reconnectWatchDebounced() {
	if a.watchWake == nil {
		return
	}
	now := a.wallNow()
	if !a.lastWakeReconnect.IsZero() {
		if d := now.Sub(a.lastWakeReconnect); d >= 0 && d < wakeDebounce {
			return
		}
	}
	a.lastWakeReconnect = now
	select {
	case a.watchWake <- struct{}{}:
	default:
	}
}
