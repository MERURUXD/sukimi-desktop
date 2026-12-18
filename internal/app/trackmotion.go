package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Bangumi ratings panel lights five stars in order on entry and grows the distribution bars from the baseline.
// Subsequent score or distribution changes animate from the current values without replaying entry. Hover previews the half-star under the pointer.
// Pressing compresses that star and release springs it back. Use NewAnimated; reduced motion jumps to the new pose, with color and opacity fades only.

const (
	starSize = 26
	starGap  = 2
	// The star's leftmost stroke is about 2.3 units from the left of the 24-unit view box; the shape is horizontally symmetric.
	starInset = starSize * 2.3 / 24
	// The arrow stroke ends at x=15.9 in the 24-unit view box.
	chevronSize  = 14
	chevronInset = chevronSize * (24 - 15.9) / 24

	starPopFrom    = 0.55 // Scale the solid star up from this ratio when it lights.
	starEnterDelay = 120 * time.Millisecond
	starEnterStep  = 70 * time.Millisecond
	starMoveStep   = 45 * time.Millisecond

	starPressScale     = 0.86
	starPreviewOpacity = 0.55

	distH          = 44
	distMinH       = 4
	distEnterDelay = 60 * time.Millisecond
	distEnterStep  = 28 * time.Millisecond
	distEnterSince = time.Second // Stagger the bars only during the initial entry window; later data changes animate together.
)

var (
	starFillMotion    = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond}}
	starHoverMotion   = ui.Animation{Spring: ui.SpringOptions{Duration: 160 * time.Millisecond}}
	starPopMotion     = webSpring(450*time.Millisecond, 0.4)
	starPressMotion   = webSpring(300*time.Millisecond, 0.45)
	starPreviewMotion = ui.Animation{Duration: 120 * time.Millisecond, NonMotion: true}
	distGrowMotion    = webSpring(500*time.Millisecond, 0.12)
	distTintMotion    = ui.Animation{Duration: 200 * time.Millisecond, NonMotion: true}
)

type (
	starMotionKey  struct{}
	starFreshKey   struct{}
	starFillKey    struct{}
	starPopKey     struct{}
	starPressKey   struct{}
	starPreviewKey struct{}
	distBornKey    struct{}
	distFreshKey   struct{}
	distHeightKey  struct{}
	distTintKey    struct{}
)

// starMotion belongs to the star row. shown is the last score drawn, including hover; from is the score before the latest change
// (-1 before any change). quick skips the stagger on hover; pressed is the score represented by the pressed half-star.
type starMotion struct {
	shown, from int
	quick       bool
	previewed   bool
	pressed     int
}

// target returns the score for this frame: use the hover preview when active, or the saved rating otherwise.
// Hover movements and transitions in or out follow the pointer. Stagger only non-preview score changes, such as saving or reverting.
func (m *starMotion) target(score, preview int) int {
	v := score
	if preview > 0 {
		v = preview
	}
	if v != m.shown {
		m.quick = preview > 0 || m.previewed
		m.from, m.shown = m.shown, v
	}
	m.previewed = preview > 0
	return v
}

// starHoverValue maps x to a half-star score of 1–10. The gap between stars belongs to the preceding star's right half.
func starHoverValue(x float32) int {
	step := float32(starSize + starGap)
	i := min(max(int(x/step), 0), 4)
	if x-float32(i)*step < starSize/2 {
		return i*2 + 1
	}
	return i*2 + 2
}

// starFillFor returns star i's fill for score: 0, 0.5, or 1.
func starFillFor(score, i int) float32 {
	switch {
	case score >= (i+1)*2:
		return 1
	case score == i*2+1:
		return 0.5
	}
	return 0
}

// delay staggers star i: initial entry lights from left to right; later changes start at the previous rating.
// Light successively rightward for increases, and extinguish right to left for decreases. Hover has no delay.
func (m *starMotion) delay(i int) time.Duration {
	if m.from < 0 {
		return starEnterDelay + time.Duration(i)*starEnterStep
	}
	if m.quick {
		return 0
	}
	pivot := (m.from - 1) / 2 // Star containing the old score; zero maps to -1, before the first star.
	if m.from == 0 {
		pivot = -1
	}
	d := i - pivot
	if d < 0 {
		d = -d
	}
	return time.Duration(d) * starMoveStep
}

// newStarAnims initializes fill and scale animations for five empty stars.
func newStarAnims() (fill, pop [5]*ui.Animated) {
	for i := range 5 {
		fill[i] = ui.NewAnimated(0, starFillMotion)
		pop[i] = ui.NewAnimated(starPopFrom, starPopMotion)
	}
	return fill, pop
}

// drive updates star i's fill and scale targets according to the current delay and spring state.
func (m *starMotion) drive(fillA, popA *ui.Animated, i int, fill float32) {
	delay := m.delay(i)
	fa, pa := starFillMotion, starPopMotion
	if m.quick {
		fa = starHoverMotion
	}
	fa.Delay, pa.Delay = delay, delay
	pop := float32(starPopFrom)
	if fill > 0 {
		pop = 1
	}
	fillA.Animate(fill, fa)
	popA.Animate(pop, pa)
}

// animate is a compatibility wrapper that constructs and immediately drives an animation to fill, returning its current value (often zero in the first frame).
// For persistent animations, use newStarAnims and drive instead.
func (m *starMotion) animate(i int, fill float32) (float32, float32) {
	fillA := ui.NewAnimated(0, starFillMotion)
	popA := ui.NewAnimated(starPopFrom, starPopMotion)
	m.drive(fillA, popA, i, fill)
	return fillA.Peek(), popA.Peek()
}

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
