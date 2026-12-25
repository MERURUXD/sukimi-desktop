package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The rating chart grows its bars from the baseline on entry. Later changes animate from the current values without replaying it.
// Use NewAnimated; reduced motion jumps to the new pose, with color fades only.

const (
	// The arrow stroke ends at x=15.9 in the 24-unit view box.
	chevronSize  = 14
	chevronInset = chevronSize * (24 - 15.9) / 24

	distH          = 44
	distMinH       = 4
	distEnterDelay = 60 * time.Millisecond
	distEnterStep  = 28 * time.Millisecond
)

var (
	distGrowMotion = webSpring(500*time.Millisecond, 0.12)
	distTintMotion = ui.Animation{Duration: 200 * time.Millisecond, NonMotion: true}
)

// distBar renders distribution bar i. It grows from zero on entry, staggered left to right within the entry window, and animates its tint.
// Return the height animation for test assertions with Peek; the bar itself is already in the layout.
func distBar(i int, h float32, tint func() s.Color, entering bool) *ui.Animated {
	cur := ui.NewAnimated(0, distGrowMotion)
	if entering {
		enter := distGrowMotion
		enter.Delay = distEnterDelay + time.Duration(i)*distEnterStep
		cur.Animate(h, enter)
	} else {
		cur.Set(h)
	}
	col := ui.NewAnimatedColor(ui.Untrack(tint), distTintMotion)
	ui.Watch(tint, func(v, _ s.Color) { col.Set(v) })
	ui.Box().Style(
		s.Grow(1), s.Basis(0), s.Radius(4),
		s.Height(cur.Get),
		s.Background(col.Get),
	)
	return cur
}
