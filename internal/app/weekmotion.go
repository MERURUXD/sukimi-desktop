package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	weekPushSpring = webSpring(350*time.Millisecond, 0.12)
	weekFade       = ui.Animation{Duration: 200 * time.Millisecond, Ease: flightEase}
)

// Motion's duration is time to settle within 0.1%; MyGo and SwiftUI use the undamped natural period, so copying the value runs about 30% slower.
// Use damping ratio 1 - bounce to derive angular frequency with the Motion formula, then convert it to a period.
func webSpring(d time.Duration, bounce float64) ui.Animation {
	z, s := 1-bounce, d.Seconds()
	w := math.Log(z*s/math.Sqrt(1-z*z)/0.001) / (z * s)
	return ui.Animation{Spring: ui.SpringOptions{Duration: time.Duration(2 * math.Pi / w * float64(time.Second)), Bounce: bounce}}
}

const (
	weekEnterSince = 150 * time.Millisecond // Only animate items first appearing inside the entry window, not those revisited by scrolling or returning from details.
	weekMoveSince  = time.Second            // Animation cutoff; resume normal layout afterward.
)

// fresh identifies the brief window after a transition, distinguishing new items from scrolled or restored ones.
type weekMotion struct{ fresh, moving bool }

// motionAt serves style bindings, which can run without a current window context.
func (w *homeWeek) motionAt(c *ui.Context) weekMotion {
	if ui.Untrack(c.Preferences).ReduceMotion {
		return weekMotion{}
	}
	now := c.Now()
	if w.moves != w.movesSeen {
		w.movesSeen, w.movedAt = w.moves, now
	}
	d := now.Sub(w.movedAt)
	return weekMotion{fresh: d < weekEnterSince, moving: d < weekMoveSince}
}

func (w *homeWeek) railMotion() weekMotion {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceMotion {
		return weekMotion{}
	}
	now := c.Now()
	if w.railMoves != w.railMovesSeen {
		w.railMovesSeen, w.railMovedAt = w.railMoves, now
	}
	d := now.Sub(w.railMovedAt)
	return weekMotion{fresh: d < weekEnterSince, moving: d < weekMoveSince}
}

// Use Style Enter for a paint-only transition into layout bounds.
func enterPose(e ui.Element, m weekMotion, from style.Transform, an ui.Animation) {
	if !m.moving || !m.fresh {
		return
	}
	e.Style(
		style.Enter(style.Pose(from), style.Opacity(0)),
		ui.Animate(&ui.Transition{Animation: an, Pose: true, Opacity: true}),
	)
}
