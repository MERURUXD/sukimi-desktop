package app

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A panel that opens a level of its own in place, instead of another popup: the deeper level comes in from the right
// and a returning one from the left, the level left behind stops taking input as it fades, and the height follows
// the content. An interruption starts the next motion from where things are.

const (
	drillIn  float32 = 40 // Incoming offset from the right when going deeper; on return, use -drillOut instead.
	drillOut float32 = 28
)

var (
	drillMotion = ui.Animation{Duration: kitSpringFluid.Duration, Ease: kitEaseOut}
	// Fade the outgoing level faster than it slides, so the two levels' text does not overlap visibly.
	drillExit   = 110 * time.Millisecond
	drillReduce = ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.Linear, NonMotion: true}
)

// drillBox shows the level that level returns. back reports whether the latest move returned to an earlier level.
// draw fills the new level; the returned box is for the caller to limit and clip.
func drillBox[K comparable](key any, level func() K, back func() bool, draw func(layer ui.Element, k K)) ui.Element {
	reduce := kitPrefs().ReduceMotion
	layerMotion := ui.Transition{Animation: drillMotion, Pose: true, Opacity: true, ExitDuration: drillExit}
	if reduce {
		layerMotion = ui.Transition{Animation: drillReduce, Opacity: true}
	}
	box := ui.Column().Key(key).Style(style.Shrink(1), style.MinHeight(0), ui.Animate(&ui.Transition{Animation: drillMotion, Height: true}))
	// Choose the exit direction at departure: the current level moves left going deeper and right returning.
	box.ChildExit(style.Dynamic(func() style.Attr {
		if reduce {
			return style.Opacity(0)
		}
		x := -drillOut
		if back() {
			x = drillIn
		}
		return style.Of(style.Opacity(0), style.X(x))
	}))
	box.Children(func() {
		ui.DynamicOn(level, func(k K) {
			from := drillIn
			if back() {
				from = -drillOut
			}
			enter := style.Enter(style.Opacity(0), style.X(from))
			if reduce {
				enter = style.Enter(style.Opacity(0))
			}
			layer := ui.Column().Key(k).Style(
				style.Shrink(1), style.MinHeight(0),
				enter, style.Exit(style.Opacity(0)), ui.Animate(&layerMotion),
			)
			layer.Children(func() { draw(layer, k) })
		})
	})
	return box
}
