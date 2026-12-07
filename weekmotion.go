package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 参数对齐网页版 WeekSection（design/motion.ts）。浮层压在卡片上不占位，收起时靠 Exit 保留的拷贝淡出。
//
// 封面飞不用 mygo 的 Match + Fly：那是按窗口坐标追目标，飞的途中一滚动，目标跟着走、弹簧在后面追，封面上下晃。
// 改成 FLIP：记下两头上一帧排在哪，新出现的那张先用姿势摆回旧位置，再弹回原位；姿势相对它自己，跟着内容一起滚。
var (
	weekFlySpring  = webSpring(500*time.Millisecond, 0.18)
	weekPushSpring = webSpring(350*time.Millisecond, 0.12)
	weekFade       = ui.Animation{Duration: 200 * time.Millisecond, Ease: flightEase}
)

// Motion 的时长为收敛至 0.1% 的耗时，mygo（同 SwiftUI）为无阻尼固有周期，直接沿用会慢约三成；
// 按阻尼比 1 - bounce 从 Motion 算法反推角频率后换算为周期。
func webSpring(d time.Duration, bounce float64) ui.Animation {
	z, s := 1-bounce, d.Seconds()
	w := math.Log(z*s/math.Sqrt(1-z*z)/0.001) / (z * s)
	return ui.Animation{Spring: ui.SpringOptions{Duration: time.Duration(2 * math.Pi / w * float64(time.Second)), Bounce: bounce}}
}

const (
	weekTileFrom   = 0.92
	weekTileStep   = 25 * time.Millisecond
	weekTileSteps  = 12 // 超过该数量不再累加延迟
	weekHeadDelay  = 100 * time.Millisecond
	weekTextDelay  = 150 * time.Millisecond
	weekTrayExit   = 200 * time.Millisecond
	weekEnterSince = 150 * time.Millisecond // 仅此窗口内新出现的元素播进场动画，避免从详情返回或滚动重现时重播
	weekMoveSince  = time.Second            // 动效截止窗口，超时后恢复常规排版
)

type weekCoverMatch struct {
	lane  string
	day   int
	manga int
}

// fresh 仅在刚切换后的短暂窗口为真，用于区分新进场元素与滚动/返回重现的元素。
type weekMotion struct{ fresh, moving bool }

func (w *homeWeek) motion() weekMotion {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return weekMotion{}
	}
	now := c.Now()
	if w.moves != w.movesSeen {
		w.movesSeen, w.movedAt = w.moves, now
	}
	d := now.Sub(w.movedAt)
	return weekMotion{fresh: d < weekEnterSince, moving: d < weekMoveSince}
}

func (w *homeWeek) railMotion() weekMotion {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return weekMotion{}
	}
	now := c.Now()
	if w.railMoves != w.railMovesSeen {
		w.railMovesSeen, w.railMovedAt = w.railMoves, now
	}
	d := now.Sub(w.railMovedAt)
	return weekMotion{fresh: d < weekEnterSince, moving: d < weekMoveSince}
}

// 借助 LayoutBounds()==0 判断首次排版（同帧多次重建亦稳定），通过 Pose 做纯绘制级回摆进场。
func enterPose(e ui.Element, m weekMotion, from style.Transform, an ui.Animation) {
	c := ui.Current()
	if !m.moving {
		return
	}
	p := style.Transform{}
	if m.fresh && e.LayoutBounds() == (ui.Rect{}) {
		p = from
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
	}
	e.AnimatePose(p, an)
}

var weekTextFade = func() ui.Animation { a := weekFade; a.Delay = weekTextDelay; return a }()

// 需配合中心 TransformOrigin，利用叠放与托盘封面均为 3:4 比例做等比缩放。
func flipPose(from, to ui.Rect, deg float32) style.Transform {
	return style.Transform{X: from.X + from.W/2 - to.X - to.W/2, Y: from.Y + from.H/2 - to.Y - to.H/2, Scale: from.W / to.W, Rotate: deg}
}

// 飞入封面首帧尚无 LayoutBounds，先隐藏（叠放封面同帧仍保留避免空帧），次帧起用 FLIP 姿势弹回。
func weekTileCover(cover ui.Element, x homeTile) {
	c := ui.Current()
	k, ok := x.match.(weekCoverMatch)
	if !ok || x.wk == nil {
		a := weekPushSpring
		a.Delay = time.Duration(min(x.order, weekTileSteps)) * weekTileStep
		// TODO(mygo 1.0): style.Transform has no Fade: fade with s.Opacity(1 - fade) (Fade 1 was left out)
		enterPose(cover, x.motion, style.Transform{Scale: weekTileFrom}, a)
		return
	}
	if c.Preferences().ReduceMotion {
		return
	}
	w := x.wk
	cover.TransformOrigin(0.5, 0.5)
	r := cover.LayoutBounds()
	_, seen := w.tileAt[k]
	if r.W > 0 {
		if w.tileAt == nil {
			w.tileAt = map[weekCoverMatch]ui.Rect{}
		}
		w.tileAt[k] = r
	}
	switch {
	case seen:
	case r.W == 0:
		cover.Style(ui.LiveOpacity(0))
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
		return
	case x.motion.moving:
		if from, ok := w.stackAt[k]; ok {
			cover.AnimatePose(flipPose(from.r, r, from.deg), weekFlySpring)
			c.Invalidate()
			return
		}
	}
	if x.motion.moving {
		cover.AnimatePose(style.Transform{}, weekFlySpring)
	}
}

type stackFrom struct {
	r   ui.Rect // 旋转前的布局框
	deg float32
}

// 飞回封面首帧先隐藏（托盘拷贝此时在原处淡出），次帧起从托盘位置转正并弹回叠放状态。
func weekStackCover(w *homeWeek, cover ui.Element, k weekCoverMatch, deg float32, m weekMotion) {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return
	}
	r := cover.LayoutBounds()
	if r.W > 0 {
		if w.stackAt == nil {
			w.stackAt = map[weekCoverMatch]stackFrom{}
		}
		w.stackAt[k] = stackFrom{r, deg}
	}
	if from, ok := w.backFrom[k]; ok && m.moving {
		if r.W == 0 {
			cover.Style(ui.LiveOpacity(0))
			// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
			c.Invalidate()
			return
		}
		delete(w.backFrom, k)
		cover.AnimatePose(flipPose(from, r, -deg), weekFlySpring)
		c.Invalidate()
		return
	}
	if m.moving {
		cover.AnimatePose(style.Transform{}, weekFlySpring)
	}
}
