package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// motionProbe draws only the animated values for five stars and ten distribution bars. Save animation handles for assertions with Peek.
type motionProbe struct {
	score, preview int
	heights        [10]float32
	fill, pop      [5]*ui.Animated
	bars           [10]*ui.Animated
	st             *starMotion
	ready          bool
}

func (p *motionProbe) view() {
	c := ui.Current()
	ui.Column().Children(func() {
		score := ui.NewSignal(p.score)
		preview := ui.NewSignal(p.preview)
		ui.Watch(live(func() int { return p.score }), func(v, _ int) { score.Set(v) })
		ui.Watch(live(func() int { return p.preview }), func(v, _ int) { preview.Set(v) })

		p.st = &starMotion{shown: score.Peek(), from: -1}
		p.fill, p.pop = newStarAnims()
		drive := func() {
			shown := p.st.target(score.Get(), preview.Get())
			for i := range 5 {
				p.st.drive(p.fill[i], p.pop[i], i, starFillFor(shown, i))
			}
		}
		ui.Watch(score.Get, func(_, _ int) { drive() })
		ui.Watch(preview.Get, func(_, _ int) { drive() })
		drive()

		ui.Row().Children(func() {
			for i := range 5 {
				ui.Box().Style(s.Width(starSize), s.Height(starSize), s.Opacity(p.fill[i].Get))
			}
		})
		chart := ui.Row().Style(s.Height(distH), s.Align(s.End))
		born := c.Now()
		chart.Children(func() {
			for i, h := range p.heights {
				p.bars[i] = distBar(i, h, func() s.Color { return s.Hex("#888888") }, c.Now().Sub(born) < distEnterSince)
			}
		})
		p.ready = true
	})
}

func (p *motionProbe) fillNow() (out [5]float32) {
	for i := range 5 {
		out[i] = p.fill[i].Peek()
	}
	return out
}

func (p *motionProbe) popNow() (out [5]float32) {
	for i := range 5 {
		out[i] = p.pop[i].Peek()
	}
	return out
}

func (p *motionProbe) barsNow() (out [10]float32) {
	for i := range 10 {
		out[i] = p.bars[i].Peek()
	}
	return out
}

func newMotionProbe(t *testing.T, reduce bool) (*motionProbe, *ui.Tester) {
	t.Helper()
	p := &motionProbe{score: 7}
	for i := range p.heights {
		p.heights[i] = float32(4 + 4*i)
	}
	tt := ui.NewTester(p.view, 400, 200)
	setPrefs(tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	if !p.ready {
		t.Fatal("motionProbe was not created")
	}
	return p, tt
}

func settleProbe(tt *ui.Tester) {
	for range 40 {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
}

func near(a, b float32) bool { return a-b < 0.01 && b-a < 0.01 }

func TestRatingMotionEnters(t *testing.T) {
	p, tt := newMotionProbe(t, false)
	fills := p.fillNow()
	for i := range 5 {
		if fills[i] != 0 {
			t.Fatalf("Star %d should start empty on the first frame, got fill %v", i+1, fills[i])
		}
	}
	bars := p.barsNow()
	for i, h := range bars {
		if h != 0 {
			t.Fatalf("Bar %d should start at height 0 on the first frame, got %v", i+1, h)
		}
	}
	tt.Advance(starEnterDelay + 60*time.Millisecond)
	tt.Frame()
	fills = p.fillNow()
	bars = p.barsNow()
	if fills[0] <= 0 || fills[3] != 0 {
		t.Fatalf("Stars should fill from left to right in sequence, got %v", fills)
	}
	if bars[0] <= 0 || bars[9] != 0 {
		t.Fatalf("Bars should grow from left to right in sequence, got heights %v", bars)
	}
	settleProbe(tt)
	fills = p.fillNow()
	pops := p.popNow()
	want := [5]float32{1, 1, 1, 0.5, 0}
	for i := range 5 {
		if !near(fills[i], want[i]) {
			t.Fatalf("After settling at score 7, star %d should have fill %v, got %v", i+1, want[i], fills[i])
		}
		if wantPop := map[bool]float32{true: 1, false: starPopFrom}[want[i] > 0]; !near(pops[i], wantPop) {
			t.Fatalf("After settling, star %d should be scaled to %v, got %v", i+1, wantPop, pops[i])
		}
	}
	bars = p.barsNow()
	for i, h := range bars {
		if !near(h, p.heights[i]) {
			t.Fatalf("After settling, bar %d should be %v, got %v", i+1, p.heights[i], h)
		}
	}
}

func TestRatingMotionChangesFromWhereItWas(t *testing.T) {
	p, tt := newMotionProbe(t, false)
	settleProbe(tt)

	p.score = 3
	touch()
	tt.Frame()
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	fills := p.fillNow()
	if fills[0] != 1 {
		t.Fatalf("Changing the score should not replay unchanged lit stars; first star fill %v", fills[0])
	}
	// The old rating is on star 4 (pivot), which moves first. Star 3 to its left is delayed and briefly stays almost fully lit.
	if fills[3] >= 0.5 {
		t.Fatalf("Lowering the score should start dimming at the previous star; fourth star fill %v", fills[3])
	}
	if fills[2] < 0.75 {
		t.Fatalf("The third star should still be nearly full during the stagger delay, got fill %v", fills)
	}
	settleProbe(tt)
	fills = p.fillNow()
	if want := [5]float32{1, 0.5, 0, 0, 0}; fills != want {
		t.Fatalf("After settling at score 3, expected fill %v, got %v", want, fills)
	}

	before := p.barsNow()
	for i := range p.heights {
		p.heights[i] = 44 - float32(4*i)
		p.bars[i].Set(p.heights[i])
	}
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	bars := p.barsNow()
	for i, h := range bars {
		if h < min(before[i], p.heights[i])-0.01 || h > max(before[i], p.heights[i])+0.01 {
			t.Fatalf("Bar %d should transition between %v and %v, got %v", i+1, before[i], p.heights[i], h)
		}
	}
	if near(bars[9], before[9]) {
		t.Fatal("Data changes after the entrance interval should not stagger; the last bar should start moving immediately")
	}
	settleProbe(tt)
	bars = p.barsNow()
	for i, h := range bars {
		if !near(h, p.heights[i]) {
			t.Fatalf("After settling, bar %d should be %v, got %v", i+1, p.heights[i], h)
		}
	}
}

func TestRatingMotionReduceMotion(t *testing.T) {
	p, _ := newMotionProbe(t, true)
	fills := p.fillNow()
	if want := [5]float32{1, 1, 1, 0.5, 0}; fills != want {
		t.Fatalf("With ReduceMotion, stars should reach their final state on the first frame, got %v", fills)
	}
	bars := p.barsNow()
	for i, h := range bars {
		if h != p.heights[i] {
			t.Fatalf("With ReduceMotion, bar %d should reach its final state on the first frame, got %v", i+1, h)
		}
	}
}

func TestRatingMotionHoverFollowsPointer(t *testing.T) {
	p, tt := newMotionProbe(t, false)
	settleProbe(tt)

	p.preview = 10
	touch()
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	fills := p.fillNow()
	if fills[4] <= 0 {
		t.Fatalf("Previewing score 10 should start filling the last star immediately, got fill %v", fills)
	}
	settleProbe(tt)
	p.preview = 0
	touch()
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	fills = p.fillNow()
	if fills[4] >= 1 {
		t.Fatalf("The star fill should fall immediately on pointer exit, got %v", fills)
	}
	settleProbe(tt)
	fills = p.fillNow()
	if want := [5]float32{1, 1, 1, 0.5, 0}; fills != want {
		t.Fatalf("Pointer exit should restore score 7, got %v", fills)
	}
}

func TestStarHoverValue(t *testing.T) {
	step := float32(starSize + starGap)
	for _, c := range []struct {
		x    float32
		want int
	}{{-3, 1}, {0, 1}, {starSize/2 - 1, 1}, {starSize / 2, 2}, {starSize + 1, 2}, {step, 3}, {4*step + starSize - 1, 10}, {5 * step, 10}} {
		if got := starHoverValue(c.x); got != c.want {
			t.Errorf("starHoverValue(%v) = %d, want %d", c.x, got, c.want)
		}
	}
}
