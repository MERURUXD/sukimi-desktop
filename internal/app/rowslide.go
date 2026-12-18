package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var rowSlideAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond}}

type rowSlideMark struct{ group any }

// Call from an item's Children to draw a shared background that can slide between items, instead of using Background.
func rowSlide(group any, fill s.Color, r float32) {
	b := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.ZIndex(-1), s.Radius(r), s.Background(fill))
	if !kitPrefs().ReduceMotion {
		b.Style(ui.Animate(&ui.Transition{Position: true, Size: true, Match: rowSlideMark{group}, Animation: rowSlideAnim}))
	}
}
