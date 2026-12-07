package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var rowSlideAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond}}

type rowSlideMark struct{ group any }

// 在项的 Children 内调用，用可跨项滑动的共享底色替代 Background。
func rowSlide(group any, fill s.Color, r float32) {
	b := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.ZIndex(-1), s.Radius(r), s.Background(fill))
	if !kitPrefs().ReduceMotion {
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
		b.Transition(ui.ElementTransition{Match: rowSlideMark{group}, Animation: &rowSlideAnim})
	}
}
