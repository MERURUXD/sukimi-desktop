package main

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// motionProbe 只画五颗星的动效值和十根分布柱，记下动画句柄供断言读 Peek。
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
		t.Fatal("motionProbe 未建起")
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
			t.Fatalf("第 %d 颗星首帧应为空，实际填充 %v", i+1, fills[i])
		}
	}
	bars := p.barsNow()
	for i, h := range bars {
		if h != 0 {
			t.Fatalf("第 %d 根柱子首帧应从 0 长起，实际 %v", i+1, h)
		}
	}
	tt.Advance(starEnterDelay + 60*time.Millisecond)
	tt.Frame()
	fills = p.fillNow()
	bars = p.barsNow()
	if fills[0] <= 0 || fills[3] != 0 {
		t.Fatalf("星星应从左到右依次点亮，实际填充 %v", fills)
	}
	if bars[0] <= 0 || bars[9] != 0 {
		t.Fatalf("柱子应从左到右依次长出，实际高度 %v", bars)
	}
	settleProbe(tt)
	fills = p.fillNow()
	pops := p.popNow()
	want := [5]float32{1, 1, 1, 0.5, 0}
	for i := range 5 {
		if !near(fills[i], want[i]) {
			t.Fatalf("7 分停稳后第 %d 颗星填充应为 %v，实际 %v", i+1, want[i], fills[i])
		}
		if wantPop := map[bool]float32{true: 1, false: starPopFrom}[want[i] > 0]; !near(pops[i], wantPop) {
			t.Fatalf("停稳后第 %d 颗星缩放应为 %v，实际 %v", i+1, wantPop, pops[i])
		}
	}
	bars = p.barsNow()
	for i, h := range bars {
		if !near(h, p.heights[i]) {
			t.Fatalf("停稳后第 %d 根柱子应为 %v，实际 %v", i+1, p.heights[i], h)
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
		t.Fatalf("改分不应让已亮且不变的星重播，第一颗填充 %v", fills[0])
	}
	// 原分在第 4 颗（pivot）：它应先动；更左边的第 3 颗带延迟，短时内仍接近满亮。
	if fills[3] >= 0.5 {
		t.Fatalf("减分应从原来那颗星先熄，第 4 颗填充 %v", fills[3])
	}
	if fills[2] < 0.75 {
		t.Fatalf("第 3 颗应仍接近满亮（错开延迟），实际填充 %v", fills)
	}
	settleProbe(tt)
	fills = p.fillNow()
	if want := [5]float32{1, 0.5, 0, 0, 0}; fills != want {
		t.Fatalf("3 分停稳后填充应为 %v，实际 %v", want, fills)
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
			t.Fatalf("第 %d 根柱子应在 %v 和 %v 之间过渡，实际 %v", i+1, before[i], p.heights[i], h)
		}
	}
	if near(bars[9], before[9]) {
		t.Fatal("进场窗口过后数据变化不应再错开，最后一根柱子也应立刻开始动")
	}
	settleProbe(tt)
	bars = p.barsNow()
	for i, h := range bars {
		if !near(h, p.heights[i]) {
			t.Fatalf("停稳后第 %d 根柱子应为 %v，实际 %v", i+1, p.heights[i], h)
		}
	}
}

func TestRatingMotionReduceMotion(t *testing.T) {
	p, _ := newMotionProbe(t, true)
	fills := p.fillNow()
	if want := [5]float32{1, 1, 1, 0.5, 0}; fills != want {
		t.Fatalf("ReduceMotion 时首帧星星就应到位，实际 %v", fills)
	}
	bars := p.barsNow()
	for i, h := range bars {
		if h != p.heights[i] {
			t.Fatalf("ReduceMotion 时首帧第 %d 根柱子就应到位，实际 %v", i+1, h)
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
		t.Fatalf("预览 10 分时最后一颗星应立刻开始点亮，实际填充 %v", fills)
	}
	settleProbe(tt)
	p.preview = 0
	touch()
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	fills = p.fillNow()
	if fills[4] >= 1 {
		t.Fatalf("移开后应立刻回落，实际填充 %v", fills)
	}
	settleProbe(tt)
	fills = p.fillNow()
	if want := [5]float32{1, 1, 1, 0.5, 0}; fills != want {
		t.Fatalf("移开后应回到 7 分，实际 %v", fills)
	}
}

func TestStarHoverValue(t *testing.T) {
	step := float32(starSize + starGap)
	for _, c := range []struct {
		x    float32
		want int
	}{{-3, 1}, {0, 1}, {starSize/2 - 1, 1}, {starSize / 2, 2}, {starSize + 1, 2}, {step, 3}, {4*step + starSize - 1, 10}, {5 * step, 10}} {
		if got := starHoverValue(c.x); got != c.want {
			t.Errorf("starHoverValue(%v) = %d，应为 %d", c.x, got, c.want)
		}
	}
}
