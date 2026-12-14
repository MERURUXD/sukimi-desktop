package app

import (
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/readstats"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 统计页的动效：进页面时卡片依次浮现、数字从 0 滚到终值、柱子逐列长出、日历格子由小变大；
// 换范围时柱子和日历按时间对齐连续缩放，翻页时整段推过去，换指标时柱子换刻度。
// 系统要求减少动画时一律直接换成新的，图和日历只淡入。时长和缓动沿用首页统计卡和控件的参数。
const (
	rsCardStep  = 40 * time.Millisecond
	rsCardIn    = 260 * time.Millisecond
	rsCardRise  = 8
	rsBarAt     = 80 * time.Millisecond
	rsCalAt     = 160 * time.Millisecond
	rsCalSweep  = 200 * time.Millisecond // 日历从左到右依次浮现，最右边晚这么久
	rsRankAt    = 200 * time.Millisecond
	rsRankStep  = 40 * time.Millisecond
	rsZoomDur   = 460 * time.Millisecond
	rsFlipDur   = 340 * time.Millisecond
	rsMetricDur = 260 * time.Millisecond
	rsRollDur   = 400 * time.Millisecond
	rsFadeDur   = 150 * time.Millisecond
)

type rsKind int

const (
	rsStill  rsKind = iota
	rsEnter         // 从侧栏进来
	rsZoom          // 换范围
	rsFlip          // 翻到前一段或后一段
	rsMetric        // 换指标
)

// rsShot 是变化前的样子：哪段、按哪项画、概览的数。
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
	head   bool // 页头也跟着浮现：进来时数据已经在了
	seq    int
	// prev 是被这次打断、还没放完的那次；cut 是打断的时刻。打断时从 prev 在 cut 那一刻画出的样子接着变，不跳回它的终点。
	prev *rsMotion
	cut  time.Time
}

// rsChainDepth 是最多往回接几次被打断的变化；再早的直接落到它的终点。
const rsChainDepth = 3

// dur 是柱子和日历这次变化的时长（不含数字滚动和刻度淡出）。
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

// cuts 说这次是不是打断了上一次、而且还在接着变。
func (mo rsMotion) cuts(now time.Time) bool {
	return mo.prev != nil && !mo.reduce && now.Sub(mo.at) < mo.dur()
}

// span 是这次变化要动多久。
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
		return rsZoomDur + rsCardIn // 刻度晚一点淡完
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

// prog 是从 delay 起、用 dur 走完的一段，按 kitEaseOut 走：0 到 1。
func (mo rsMotion) prog(now time.Time, delay, dur time.Duration) float32 {
	return kitEaseOut(clamp01(float32(now.Sub(mo.at)-delay) / float32(dur)))
}

// moves 说这次变化要不要真的动（减少动画时只淡入）。
func (mo rsMotion) moves(kind rsKind, now time.Time) bool {
	return mo.kind == kind && !mo.reduce && mo.running(now)
}

// fade 是减少动画时换范围、翻页后图和日历的淡入。
func (mo rsMotion) fade(now time.Time) float32 {
	if !mo.reduce || mo.kind != rsZoom && mo.kind != rsFlip {
		return 1
	}
	return clamp01(float32(now.Sub(mo.at)) / float32(rsFadeDur))
}

// rsClock 是页面的动画时钟：动的时候每帧更新，读它的绑定跟着重算。
type rsClock struct {
	now  *ui.Signal[time.Time]
	ctx  *ui.Context
	loop *ui.FrameLoop
}

// rsStartClock 在统计页建起时调用：时钟跟着页面走，页面离开就停。
func (a *app) rsStartClock(p *readStatsPage, c *ui.Context) {
	p.clock = &rsClock{now: ui.NewSignal(c.Now()), ctx: c}
	clk := p.clock
	clk.loop = ui.OnFrame(func(f ui.Frame) bool {
		clk.now.Set(f.Now)
		// 被打断的那次可能比这次放得久（换指标打断换范围时日历还在缩放），时钟走到最晚的那个结束
		return f.Now.Before(p.busy)
	})
}

// rsTime 读动画时钟；页面没建起时是零。
func (p *readStatsPage) rsTime() time.Time {
	if p.clock == nil {
		return time.Time{}
	}
	return p.clock.now.Get()
}

// rsMoving 说这会儿是不是正在变：悬停提示等它停下再出来。
func (p *readStatsPage) rsMoving() bool {
	return p.rsMovingAt(p.rsTime())
}

func (p *readStatsPage) rsMovingAt(now time.Time) bool { return now.Before(p.moving) }

// rsPlay 开始一次变化；from 是变化前的样子。
func (p *readStatsPage) rsPlay(kind rsKind, dir int, from rsShot) {
	clk := p.clock
	if clk == nil {
		return
	}
	now := clk.ctx.Now()
	next := rsMotion{kind: kind, at: now, dir: dir, from: from, reduce: ui.Untrack(clk.ctx.Preferences).ReduceMotion, seq: p.motion.seq + 1}
	if cur := p.motion; cur.kind != rsStill && !cur.reduce && !next.reduce && now.Before(p.busy) {
		next.prev, next.cut = &cur, now
		// 只往回接几层，再早的就当已经放完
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

// rsShotOf 记下现在的样子，好从它变过去。
func (p *readStatsPage) rsShotOf() rsShot {
	s := rsShot{per: p.period, metric: p.rsMetric()}
	if p.book != nil {
		// 概览的数记这会儿显示的那个：上一次还在滚时从滚到一半的数接着滚
		s.figs = rsRaws(p)
		for i, v := range s.figs {
			if v >= 0 {
				s.figs[i] = p.rsRoll(i, v)
			}
		}
	}
	return s
}

// rsCardIn 是第 i 张卡片进场的进度（0 是页头）。
func (p *readStatsPage) rsCardIn(i int) float32 {
	now := p.rsTime()
	mo := p.motion
	if mo.kind != rsEnter || mo.reduce || i == 0 && !mo.head {
		return 1
	}
	return mo.prog(now, time.Duration(i)*rsCardStep, rsCardIn)
}

// rsRise 让一张卡片在进页面时浮起淡入。
func (p *readStatsPage) rsRise(el ui.Element, i int) ui.Element {
	return el.Style(
		ui.LiveOpacity(func() float32 { return p.rsCardIn(i) }),
		ui.LivePose(func() style.Transform { return style.Transform{Y: (1 - p.rsCardIn(i)) * rsCardRise} }),
	)
}

// rsRoll 是概览第 i 项这会儿显示的数：进页面从 0 滚上来，换段从旧值滚到新值。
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
	case rsZoom, rsFlip:
		old := mo.from.figs[i]
		if old < 0 || now.Sub(mo.at) >= rsRollDur {
			return v
		}
		return old + (v-old)*float64(mo.prog(now, 0, rsRollDur))
	case rsMetric:
		// 换指标不改概览的数：被它打断的那次接着滚
		return rsRollAt(mo.prev, i, v, now)
	}
	return v
}

func rsLerp(a, b, k float32) float32 { return a + (b-a)*k }

// rsOpaque 是半透明的 col 叠在 under 上的等效实色：并拢的几根柱子用它，相邻的边互相压一点也不会叠深。
func rsOpaque(col, under style.Color) style.Color {
	k := float32(col.A) / 255
	mix := func(a, b uint8) uint8 { return uint8(float32(a)*k + float32(b)*(1-k) + 0.5) }
	return style.Color{R: mix(col.R, under.R), G: mix(col.G, under.G), B: mix(col.B, under.B), A: under.A}
}

// rsAnchor 是一段里定位用的那天：含今天就是今天，周取周四（和日历画的月一致），其余取最后一天。
func rsAnchor(per readstats.Period, now time.Time) time.Time {
	switch {
	case per.Contains(now):
		return readstats.Midnight(now, now.Location())
	case per.Range == readstats.Week:
		return per.Start.AddDate(0, 0, 3)
	}
	return per.End.AddDate(0, 0, -1)
}
