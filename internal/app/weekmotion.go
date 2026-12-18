package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Match the web WeekSection parameters in design/motion.ts. The overlay floats above the card without taking layout space; Exit retains a copy for the fade-out.
//
// Avoid MyGo Match + Fly for covers. Its window-space target moves with scrolling, and the spring chase makes the cover bob.
// Use FLIP: record the previous layout, pose the new cover at the old location, then spring to its normal bounds. Its local pose scrolls with content.
var (
	weekFlySpring  = webSpring(500*time.Millisecond, 0.18)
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
	weekTileFrom   = 0.92
	weekTileStep   = 25 * time.Millisecond
	weekTileSteps  = 12 // Cap the number of stagger increments at this count.
	weekHeadDelay  = 100 * time.Millisecond
	weekTextDelay  = 150 * time.Millisecond
	weekTrayExit   = 200 * time.Millisecond
	weekEnterSince = 150 * time.Millisecond // Only animate items first appearing inside the entry window, not those revisited by scrolling or returning from details.
	weekMoveSince  = time.Second            // Animation cutoff; resume normal layout afterward.
)

type weekCoverMatch struct {
	lane  string
	day   int
	manga int
}

// fresh identifies the brief window after a transition, distinguishing new items from scrolled or restored ones.
type weekMotion struct{ fresh, moving bool }

func (w *homeWeek) motion() weekMotion { return w.motionAt(ui.Current()) }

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

var weekTextFade = func() ui.Animation { a := weekFade; a.Delay = weekTextDelay; return a }()

// Use a centered origin and the shared 3:4 aspect ratio of stacked and tray covers for uniform scaling.
func flipPose(from, to ui.Rect, deg float32) style.Transform {
	return style.Transform{X: from.X + from.W/2 - to.X - to.W/2, Y: from.Y + from.H/2 - to.Y - to.H/2, Scale: from.W / to.W, Rotate: deg}
}

func weekTileCover(cover ui.Element, x homeTile) {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return
	}
	k, ok := x.match.(weekCoverMatch)
	if !ok || x.wk == nil {
		an := weekPushSpring
		an.Delay = time.Duration(min(x.order, weekTileSteps)) * weekTileStep
		enterPose(cover, x.motion, style.Transform{Scale: weekTileFrom}, an)
		return
	}
	w := x.wk
	cover.Style(style.Origin(0.5, 0.5))
	if x.motion.moving && x.motion.fresh {
		if from, has := w.stackAt[k]; has {
			r := cover.LayoutBounds()
			if r.W > 0 {
				cover.Style(
					style.Enter(style.Pose(flipPose(from.r, r, from.deg))),
					ui.Animate(&ui.Transition{Animation: weekFlySpring, Pose: true}),
				)
			}
		}
	}
}

type stackFrom struct {
	r   ui.Rect // Layout bounds before rotation.
	deg float32
}

func weekStackCover(w *homeWeek, cover ui.Element, k weekCoverMatch, deg float32, m weekMotion) {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return
	}
	r := cover.LayoutBounds()
	if r.W > 0 {
		if w.stackAt == nil {
			w.stackAt = map[weekCoverMatch]stackFrom{}
		}
		w.stackAt[k] = stackFrom{r, deg}
	}
	if from, ok := w.backFrom[k]; ok && m.moving {
		delete(w.backFrom, k)
		if r.W > 0 {
			cover.Style(
				style.Enter(style.Pose(flipPose(from, r, -deg))),
				ui.Animate(&ui.Transition{Animation: weekFlySpring, Pose: true}),
			)
		}
	}
}
