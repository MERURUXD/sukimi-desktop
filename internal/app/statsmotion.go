package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// On entry, stagger the cards, count up the summary, grow the chart bars, and scale in calendar cells.
// Range changes zoom by time, paging slides periods, and metric changes update the chart scale. Range changes and paging also roll the summary's digits (numbermotion.go).
// With reduced motion, swap states directly and only fade the chart and calendar for range changes or paging. Use the Home stats and control timings.
const (
	rsCardStep  = 40 * time.Millisecond
	rsCardIn    = 260 * time.Millisecond
	rsCardRise  = 8
	rsBarAt     = 80 * time.Millisecond
	rsCalAt     = 160 * time.Millisecond
	rsCalSweep  = 200 * time.Millisecond // Stagger calendar columns across this total delay.
	rsRankAt    = 200 * time.Millisecond
	rsRankStep  = 40 * time.Millisecond
	rsZoomDur   = 460 * time.Millisecond
	rsFlipDur   = 340 * time.Millisecond
	rsMetricDur = 260 * time.Millisecond
	rsFadeDur   = 150 * time.Millisecond
)

type rsKind int

const (
	rsStill  rsKind = iota
	rsEnter         // Entered from the sidebar.
	rsZoom          // Changed the date range.
	rsFlip          // Paged to the preceding or following period.
	rsMetric        // Changed the chart metric.
)

// rsShot records the period, metric, and visible summary values before the transition.
type rsShot struct {
	per    readstats.Period
	metric int
	figs   [5]float64
}

type rsMotion struct {
	kind   rsKind
	at     time.Time
	dir    int
	from   rsShot
	reduce bool
	head   bool // Reveal the header too when data was already present on entry.
	seq    int
	// prev is the interrupted transition and cut is the interruption time. Continue from its rendered frame at cut, not its final frame.
	prev *rsMotion
	cut  time.Time
}

// rsChainDepth caps the number of interrupted transitions to retain. Start older layers at their settled state.
const rsChainDepth = 3

// dur is the main chart and calendar transition duration, excluding delayed axis fades and number rolls.
func (mo rsMotion) dur() time.Duration {
	switch mo.kind {
	case rsZoom:
		return rsZoomDur
	case rsFlip:
		return rsFlipDur
	case rsMetric:
		return rsMetricDur
	}
	return 0
}

// cuts reports an active transition that began by interrupting another one.
func (mo rsMotion) cuts(now time.Time) bool {
	return mo.prev != nil && !mo.reduce && now.Sub(mo.at) < mo.dur()
}

// span includes the full transition lifetime, including any trailing effects.
func (mo rsMotion) span() time.Duration {
	if mo.reduce {
		if mo.kind == rsZoom || mo.kind == rsFlip {
			return rsFadeDur
		}
		return 0
	}
	switch mo.kind {
	case rsEnter:
		return enterRollAt + enterRoll
	case rsZoom:
		return rsZoomDur + rsCardIn // Allow extra time for the axis fade.
	case rsFlip:
		return rsFlipDur
	case rsMetric:
		return rsMetricDur
	}
	return 0
}

func (mo rsMotion) running(now time.Time) bool {
	return mo.kind != rsStill && now.Sub(mo.at) < mo.span()
}

// prog runs from 0 to 1 using kitEaseOut, starting after delay and taking dur.
func (mo rsMotion) prog(now time.Time, delay, dur time.Duration) float32 {
	return kitEaseOut(clamp01(float32(now.Sub(mo.at)-delay) / float32(dur)))
}

// moves reports active geometry motion, which is disabled under reduced motion.
func (mo rsMotion) moves(kind rsKind, now time.Time) bool {
	return mo.kind == kind && !mo.reduce && mo.running(now)
}

// fade is the chart and calendar fade used for reduced-motion range changes and paging.
func (mo rsMotion) fade(now time.Time) float32 {
	if !mo.reduce || mo.kind != rsZoom && mo.kind != rsFlip {
		return 1
	}
	return clamp01(float32(now.Sub(mo.at)) / float32(rsFadeDur))
}

// rsClock updates bound animation values once per frame while there is active work.
type rsClock struct {
	now  *ui.Signal[time.Time]
	ctx  *ui.Context
	loop *ui.FrameLoop
}

// rsStartClock creates a frame loop scoped to the mounted stats page.
func (a *app) rsStartClock(p *readStatsPage, c *ui.Context) {
	p.clock = &rsClock{now: ui.NewSignal(c.Now()), ctx: c}
	clk := p.clock
	clk.loop = ui.OnFrame(func(f ui.Frame) bool {
		clk.now.Set(f.Now)
		// Keep ticking through the latest deadline; for example, the calendar can still be zooming after a metric change interrupts the range change.
		return f.Now.Before(p.busy)
	})
}

// rsTime returns the animation clock time, or zero before the page is mounted.
func (p *readStatsPage) rsTime() time.Time {
	if p.clock == nil {
		return time.Time{}
	}
	return p.clock.now.Get()
}

// rsMoving suppresses hover tooltips while a state change is in flight.
func (p *readStatsPage) rsMoving() bool {
	return p.rsMovingAt(p.rsTime())
}

func (p *readStatsPage) rsMovingAt(now time.Time) bool { return now.Before(p.moving) }

// rsPlay starts a transition from the captured pre-change state.
func (p *readStatsPage) rsPlay(kind rsKind, dir int, from rsShot) {
	clk := p.clock
	if clk == nil {
		return
	}
	now := clk.ctx.Now()
	next := rsMotion{kind: kind, at: now, dir: dir, from: from, reduce: ui.Untrack(clk.ctx.Preferences).ReduceMotion, seq: p.motion.seq + 1}
	if cur := p.motion; cur.kind != rsStill && !cur.reduce && !next.reduce && now.Before(p.busy) {
		next.prev, next.cut = &cur, now
		// Cap the retained history so older transitions need not be evaluated.
		at := next.prev
		for range rsChainDepth - 1 {
			if at.prev == nil {
				break
			}
			c := *at.prev
			at.prev = &c
			at = at.prev
		}
		at.prev = nil
	}
	p.motion = next
	end := now.Add(next.span())
	if end.After(p.busy) {
		p.busy = end
	}
	if kind != rsEnter && end.After(p.moving) {
		p.moving = end
	}
	clk.loop.Start()
}

// rsShotOf captures the current state as the next transition's starting point.
func (p *readStatsPage) rsShotOf() rsShot {
	s := rsShot{per: p.period, metric: p.rsMetric()}
	if p.book != nil {
		// Capture the summary number actually visible, not its target, so an interrupted count-up resumes without a jump.
		s.figs = rsRaws(p)
		for i, v := range s.figs {
			if v >= 0 {
				s.figs[i] = p.rsRoll(i, v)
			}
		}
	}
	return s
}

// rsCardIn returns the entrance progress for card i; index zero is the header.
func (p *readStatsPage) rsCardIn(i int) float32 {
	now := p.rsTime()
	mo := p.motion
	if mo.kind != rsEnter || mo.reduce || i == 0 && !mo.head {
		return 1
	}
	return mo.prog(now, time.Duration(i)*rsCardStep, rsCardIn)
}

// rsRise raises and fades in a card on entry.
func (p *readStatsPage) rsRise(el ui.Element, i int) ui.Element {
	return el.Style(
		ui.LiveOpacity(func() float32 { return p.rsCardIn(i) }),
		ui.LivePose(func() style.Transform { return style.Transform{Y: (1 - p.rsCardIn(i)) * rsCardRise} }),
	)
}

// rsRoll displays the value of summary item i as it counts up from zero on entry.
func (p *readStatsPage) rsRoll(i int, v float64) float64 {
	mo := p.motion
	return rsRollAt(&mo, i, v, p.rsTime())
}

func rsRollAt(mo *rsMotion, i int, v float64, now time.Time) float64 {
	if mo == nil || mo.reduce || !mo.running(now) && mo.kind != rsMetric {
		return v
	}
	switch mo.kind {
	case rsEnter:
		x := float32(now.Sub(mo.at)-enterRollAt) / float32(enterRoll)
		return v * float64(statsEase(clamp01(x)))
	case rsMetric:
		// A metric change leaves summary values alone; let the interrupted count-up continue.
		return rsRollAt(mo.prev, i, v, now)
	}
	return v
}

// rsCounts reports whether the entrance still counts the summary up, also under a metric change that leaves it alone.
func rsCounts(mo *rsMotion, now time.Time) bool {
	for mo != nil && mo.kind == rsMetric {
		mo = mo.prev
	}
	return mo != nil && mo.kind == rsEnter && !mo.reduce && mo.running(now)
}

func rsLerp(a, b, k float32) float32 { return a + (b-a)*k }

// rsOpaque composites col against under so overlapping merged-bar edges do not accumulate opacity and appear darker.
func rsOpaque(col, under style.Color) style.Color {
	k := float32(col.A) / 255
	mix := func(a, b uint8) uint8 { return uint8(float32(a)*k + float32(b)*(1-k) + 0.5) }
	return style.Color{R: mix(col.R, under.R), G: mix(col.G, under.G), B: mix(col.B, under.B), A: under.A}
}

// rsAnchor uses today when in the period, otherwise Thursday for a week (matching the chosen calendar month) or the last day for other ranges.
func rsAnchor(per readstats.Period, now time.Time) time.Time {
	switch {
	case per.Contains(now):
		return readstats.Midnight(now, now.Location())
	case per.Range == readstats.Week:
		return per.Start.AddDate(0, 0, 3)
	}
	return per.End.AddDate(0, 0, -1)
}

// Match the entry that opened the list, even after changing its filter.
type rsWorksOrigin struct {
	page *readStatsPage
	key  string
}

func (a *app) rsWorksLink(p *readStatsPage, key string) style.Attr {
	return style.Dynamic(func() style.Attr {
		if a.sidePose != nil && a.sidePose.Get() != boolF(a.sideOpen()) {
			return style.Of() // Its card, made anew, already takes it along.
		}
		return ui.Animate(&ui.Transition{
			Match: rsWorksOrigin{p, key}, ScaleContent: true,
			Animation: ui.Animation{Duration: 300 * time.Millisecond, Ease: flightEase},
		})
	})
}
