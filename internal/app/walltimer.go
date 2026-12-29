package app

import "time"

// wallTimer belongs to the UI thread. Stop also invalidates a callback
// already posted to the UI. A clock rollback cannot extend the last wait.
type wallTimer struct {
	timer *time.Timer
	due   time.Time
	wait  time.Duration
	seq   uint64
}

func (w *wallTimer) stop() {
	w.seq++
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.due, w.wait = time.Time{}, 0
}

func (w *wallTimer) remaining(now time.Time) time.Duration {
	return min(w.due.Sub(now), w.wait)
}

func (w *wallTimer) schedule(a *app, wait time.Duration, fire func()) {
	w.stop()
	seq := w.seq
	w.wait = max(wait, 0)
	w.due = a.wallNow().Add(w.wait)
	w.timer = time.AfterFunc(w.wait, func() {
		a.post(func() {
			if w.seq == seq {
				w.stop()
				fire()
			}
		})
	})
}
