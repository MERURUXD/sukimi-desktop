package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

var rowSlideAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond}}

type rowSlideMark struct{ group any }

// 在项的 Children 内调用，用可跨项滑动的共享底色替代 Background。
func rowSlide(c *ui.Context, group any, fill ui.Color, r float32) {
	b := ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).ZIndex(-1).Radius(r).Background(fill)
	if !c.Preferences().ReduceMotion {
		b.Transition(ui.ElementTransition{Match: rowSlideMark{group}, Animation: &rowSlideAnim})
	}
}
