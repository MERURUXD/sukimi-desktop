package app

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// motionProbe draws only ten distribution bars. Save animation handles for assertions with Peek.
type motionProbe struct {
	heights [10]float32
	bars    [10]*ui.Animated
}

func (p *motionProbe) view() {
	ui.Row().Style(s.Height(distH), s.Align(s.End)).Children(func() {
		for i, h := range p.heights {
			p.bars[i] = distBar(i, h, func() s.Color { return s.Hex("#888888") }, true)
		}
	})
}

func (p *motionProbe) barsNow() (out [10]float32) {
	for i := range 10 {
		out[i] = p.bars[i].Peek()
	}
	return out
}

func newMotionProbe(reduce bool) (*motionProbe, *ui.Tester) {
	p := &motionProbe{}
	for i := range p.heights {
		p.heights[i] = float32(4 + 4*i)
	}
	tt := ui.NewTester(p.view, 400, 200)
	setPrefs(tt, ui.Preferences{ReduceMotion: reduce, TextScale: 1})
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
	p, tt := newMotionProbe(false)
	for i, h := range p.barsNow() {
		if h != 0 {
			t.Fatalf("Bar %d should start at height 0 on the first frame, got %v", i+1, h)
		}
	}
	tt.Advance(distEnterDelay + 60*time.Millisecond)
	tt.Frame()
	if bars := p.barsNow(); bars[0] <= 0 || bars[9] != 0 {
		t.Fatalf("Bars should grow from left to right in sequence, got heights %v", bars)
	}
	settleProbe(tt)
	for i, h := range p.barsNow() {
		if !near(h, p.heights[i]) {
			t.Fatalf("After settling, bar %d should be %v, got %v", i+1, p.heights[i], h)
		}
	}
}

func TestRatingMotionReduceMotion(t *testing.T) {
	p, _ := newMotionProbe(true)
	for i, h := range p.barsNow() {
		if h != p.heights[i] {
			t.Fatalf("With ReduceMotion, bar %d should reach its final state on the first frame, got %v", i+1, h)
		}
	}
}
