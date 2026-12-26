package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// On macOS MyGo turns a two-finger swipe into KeyBack only as the fingers lift, and says nothing before that.
// backSwipe applies the same rule to the scrolls it sees, so the hint can tell what lifting now would do. It never goes back itself.
// MyGo also drops a swipe that scrolled a row sideways. The hint cannot see that, so a page with such a row needs a check before it gets a way back.
const (
	backSwipeDistance = 60  // MyGo's swipeDistance, in DIP
	backSwipeSlope    = 0.5 // MyGo's swipeSlope: vertical travel allowed per unit of horizontal travel
	backSwipeStart    = 6   // Travel before the hint appears, so a slightly slanted vertical scroll does not flash it.
)

type backSwipe struct {
	on     bool
	dx, dy float32
}

// feed follows one scroll event. lifted reports a gesture that ended, and back whether it goes back.
func (b *backSwipe) feed(ev ui.ScrollEvent) (lifted, back bool) {
	switch ev.Phase {
	case ui.ScrollBegan:
		*b = backSwipe{on: true}
	case ui.ScrollMoved:
		if !b.on {
			*b = backSwipe{on: true} // ScrollBegan may have gone to another surface.
		}
	case ui.ScrollEnded:
		lifted, back = b.on, b.armed()
		*b = backSwipe{}
		return lifted, back
	default: // Canceled, or a scroll outside a gesture, whose end was missed.
		lifted = b.on
		*b = backSwipe{}
		return lifted, false
	}
	b.dx, b.dy = b.dx-ev.DX, b.dy-ev.DY
	return false, false
}

// level reports whether the travel so far is a swipe toward the previous page rather than a scroll.
func (b *backSwipe) level() bool {
	return b.on && b.dx > 0 && float32(math.Abs(float64(b.dy))) < b.dx*backSwipeSlope
}

func (b *backSwipe) armed() bool { return b.level() && b.dx >= backSwipeDistance }

// progress runs from 0 to 1 at the distance that goes back.
func (b *backSwipe) progress() float32 {
	if !b.level() || b.dx < backSwipeStart {
		return 0
	}
	return min(b.dx/backSwipeDistance, 1)
}

// backHintState is what the hint shows: whether it is mounted, and whether lifting now goes back.
type backHintState struct{ shown, armed *ui.Signal[bool] }

const (
	backHintD      = 44
	backHintGap    = 14 // Distance from the edge the hint slides out of.
	backHintTravel = 40
	backHintOut    = 220 * time.Millisecond
)

var (
	// Short enough to feel attached to the fingers while smoothing the steps between scroll events.
	backHintFollow = ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut}
	backHintLeave  = ui.Animation{Duration: backHintOut, Ease: kitEaseOut}
)

// backHint slides a chevron out from left as a swipe back moves. It fills with the accent once lifting goes back, and empties again
// if the fingers return. target is nil where there is nothing to go back to. work returns the detail whose cover colors the page,
// or nil for the theme accent. Give the returned function to OnScroll of the element that spans the page.
func (a *app) backHint(left func() float32, target func() func(), work func() *detail) func(ui.ScrollEvent) bool {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	var swipe backSwipe
	shown, armed := ui.NewSignal(false), ui.NewSignal(false)
	a.backHinted = backHintState{shown, armed}
	fade := func(d time.Duration) ui.Animation {
		return ui.Animation{Duration: d, Ease: ui.EaseOut, NonMotion: true}
	}
	pull := ui.NewAnimated(0, backHintFollow)
	seen := ui.NewAnimated(0, fade(90*time.Millisecond))
	fill := ui.NewAnimated(0, fade(120*time.Millisecond))
	pop := ui.NewAnimated(1, ui.Bouncy)

	var unmount func()
	keep := func() {
		if unmount != nil {
			unmount()
			unmount = nil
		}
	}
	ui.OnCleanup(keep)
	arm := func(on bool) {
		if armed.Peek() == on {
			return
		}
		armed.Set(on)
		if on {
			fill.Set(1)
			pop.Set(1.14)
		} else {
			fill.Set(0)
			pop.Set(1)
		}
	}
	leave := func(back bool) {
		if !shown.Peek() || unmount != nil {
			return
		}
		if !back {
			arm(false)
			pull.Animate(0, backHintLeave)
		}
		seen.Animate(0, fade(backHintOut)) // Going back, it fades where it is, still filled.
		unmount = c.After(backHintOut+50*time.Millisecond, func() {
			unmount = nil
			shown.Set(false)
			arm(false)
			pull.Jump(0)
		})
	}

	watch := func(ev ui.ScrollEvent) bool {
		if a.shell.swipesBack == nil {
			return false
		}
		lifted, back := swipe.feed(ev)
		p := swipe.progress()
		switch {
		case lifted:
			leave(back && target() != nil)
		case p == 0 || target() == nil || !a.shell.swipesBack():
			leave(false)
		default:
			keep()
			shown.Set(true)
			arm(swipe.armed())
			pull.Animate(p, backHintFollow)
			seen.Animate(min(p*1.6, 1), fade(90*time.Millisecond))
		}
		return false
	}

	// The reader's exit animation starts from a snapshot of the page, which must not carry the hint along.
	leaving := live(func() bool { return a.motion != nil && a.motion.exit })
	ui.Show(func() bool { return shown.Get() && !leaving() }, func() {
		reduce := kitPrefs().ReduceMotion
		accent, on := t.Accent, t.AccentText
		if d := work(); d != nil {
			accent, on = coverAccent(d.m, t)
		}
		ui.Column().Key("backHint").IgnoreInput(true).AccessHidden(true).Style(
			style.Position(style.Absolute), style.Left(func() float32 { return left() + backHintGap }), style.Top(0), style.Bottom(0), style.Justify(style.Center),
		).Children(func() {
			chip := navGlass(ui.Box()).Style(
				style.Width(backHintD), style.Height(backHintD), style.Radius(backHintD/2),
				style.Align(style.Center), style.Justify(style.Center),
				ui.LiveOpacity(seen),
				ui.LivePose(func() style.Transform {
					if reduce {
						return style.Transform{}
					}
					k := pop.Get()
					return style.Transform{X: (pull.Get() - 1) * backHintTravel, ScaleX: k, ScaleY: k}
				}),
			)
			chip.Children(func() {
				ui.Icon(iconBack).Style(style.Width(22), style.Height(22), style.TextColor(glassMuted()))
				ui.Box().Style(
					style.Position(style.Absolute), style.Left(-1), style.Top(-1), style.Width(backHintD), style.Height(backHintD), style.Radius(backHintD/2),
					style.Align(style.Center), style.Justify(style.Center), style.Background(accent), ui.LiveOpacity(fill),
				).Children(func() {
					ui.Icon(iconBack).Style(style.Width(22), style.Height(22), style.TextColor(on))
				})
			})
		})
	})
	return watch
}
