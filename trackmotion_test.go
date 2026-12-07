//go:build mygo1pending

package main

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// motionProbe 只画五颗星的动效值和十根分布柱，记下每一帧算出来的值。
type motionProbe struct {
	score   int
	preview int
	heights [10]float32
	fill    [5]float32
	pop     [5]float32
	bars    [10]float32
}

func (p *motionProbe) view() {
	c := ui.Current()
	ui.Column().Children(func() {
		row := ui.Row()
		// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
		st := ui.Local(row, starMotionKey{}, func() starMotion { return starMotion{shown: p.score, from: -1} })
		// TODO(mygo 1.0): .target is not in 1.0: see docs/ui/migration.md
		shown := st.target(p.score, p.preview)
		row.Children(func() {
			for i := range 5 {
				// TODO(mygo 1.0): .animate is not in 1.0: see docs/ui/migration.md
				p.fill[i], p.pop[i] = st.animate(ui.Box().Size(starSize, starSize), i, starFillFor(shown, i))
			}
		})
		chart := ui.Row().Style(s.Height(distH), s.Align(s.End))
		born := ui.Local(chart, distBornKey{}, c.Now)
		entering := c.Now().Sub(*born) < distEnterSince
		chart.Children(func() {
			for i, h := range p.heights {
				p.bars[i] = distBar(i, h, s.Hex("#888888"), entering)
			}
		})
	})
}

func newMotionProbe(t *testing.T, reduce bool) (*motionProbe, *ui.Tester) {
	t.Helper()
	p := &motionProbe{score: 7}
	for i := range p.heights {
		p.heights[i] = float32(4 + 4*i)
	}
	tt := ui.NewTester(p.view, 400, 200)
	tt.SetPreferences(ui.Preferences{ReduceMotion: reduce, TextScale: 1})
	tt.Frame()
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
	for i := range 5 {
		if p.fill[i] != 0 {
			t.Fatalf("第 %d 颗星首帧应为空，实际填充 %v", i+1, p.fill[i])
		}
	}
	for i, h := range p.bars {
		if h != 0 {
			t.Fatalf("第 %d 根柱子首帧应从 0 长起，实际 %v", i+1, h)
		}
	}
	// 进场错开：刚过第一颗星的延迟时，第一颗已经在动，最后一颗还没动
	tt.Advance(starEnterDelay + 60*time.Millisecond)
	tt.Frame()
	if p.fill[0] <= 0 || p.fill[3] != 0 {
		t.Fatalf("星星应从左到右依次点亮，实际填充 %v", p.fill)
	}
	if p.bars[0] <= 0 || p.bars[9] != 0 {
		t.Fatalf("柱子应从左到右依次长出，实际高度 %v", p.bars)
	}
	settleProbe(tt)
	want := [5]float32{1, 1, 1, 0.5, 0}
	for i := range 5 {
		if !near(p.fill[i], want[i]) {
			t.Fatalf("7 分停稳后第 %d 颗星填充应为 %v，实际 %v", i+1, want[i], p.fill[i])
		}
		if wantPop := map[bool]float32{true: 1, false: starPopFrom}[want[i] > 0]; !near(p.pop[i], wantPop) {
			t.Fatalf("停稳后第 %d 颗星缩放应为 %v，实际 %v", i+1, wantPop, p.pop[i])
		}
	}
	for i, h := range p.bars {
		if !near(h, p.heights[i]) {
			t.Fatalf("停稳后第 %d 根柱子应为 %v，实际 %v", i+1, p.heights[i], h)
		}
	}
}

func TestRatingMotionChangesFromWhereItWas(t *testing.T) {
	p, tt := newMotionProbe(t, false)
	settleProbe(tt)

	// 7 分改 3 分：第四颗（原分数所在）先熄，第三颗随后；不重播进场，第一颗一直亮着
	p.score = 3
	tt.Frame()
	tt.Advance(30 * time.Millisecond)
	tt.Frame()
	if p.fill[0] != 1 {
		t.Fatalf("改分不应让已亮且不变的星重播，第一颗填充 %v", p.fill[0])
	}
	if p.fill[3] >= 0.5 || p.fill[2] != 1 {
		t.Fatalf("减分应从原来那颗星往回熄灭，实际填充 %v", p.fill)
	}
	settleProbe(tt)
	if want := [5]float32{1, 0.5, 0, 0, 0}; p.fill != want {
		t.Fatalf("3 分停稳后填充应为 %v，实际 %v", want, p.fill)
	}

	// 分布变了：从当前高度直接过渡，不回到 0，也不再错开
	before := p.bars
	for i := range p.heights {
		p.heights[i] = 44 - float32(4*i)
	}
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	for i, h := range p.bars {
		if h < min(before[i], p.heights[i])-0.01 || h > max(before[i], p.heights[i])+0.01 {
			t.Fatalf("第 %d 根柱子应在 %v 和 %v 之间过渡，实际 %v", i+1, before[i], p.heights[i], h)
		}
	}
	if near(p.bars[9], before[9]) {
		t.Fatal("进场窗口过后数据变化不应再错开，最后一根柱子也应立刻开始动")
	}
	settleProbe(tt)
	for i, h := range p.bars {
		if !near(h, p.heights[i]) {
			t.Fatalf("停稳后第 %d 根柱子应为 %v，实际 %v", i+1, p.heights[i], h)
		}
	}
}

func TestRatingMotionReduceMotion(t *testing.T) {
	p, _ := newMotionProbe(t, true)
	if want := [5]float32{1, 1, 1, 0.5, 0}; p.fill != want {
		t.Fatalf("ReduceMotion 时首帧星星就应到位，实际 %v", p.fill)
	}
	for i, h := range p.bars {
		if h != p.heights[i] {
			t.Fatalf("ReduceMotion 时首帧第 %d 根柱子就应到位，实际 %v", i+1, h)
		}
	}
}

func TestRatingMotionHoverFollowsPointer(t *testing.T) {
	p, tt := newMotionProbe(t, false)
	settleProbe(tt)

	// 悬停预览跟手：5 颗星同时动，不像改分那样从原处一颗颗传开
	p.preview = 10
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if p.fill[4] <= 0 {
		t.Fatalf("预览 10 分时最后一颗星应立刻开始点亮，实际填充 %v", p.fill)
	}
	settleProbe(tt)
	p.preview = 0
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if p.fill[4] >= 1 {
		t.Fatalf("移开后应立刻回落，实际填充 %v", p.fill)
	}
	settleProbe(tt)
	if want := [5]float32{1, 1, 1, 0.5, 0}; p.fill != want {
		t.Fatalf("移开后应回到 7 分，实际 %v", p.fill)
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
