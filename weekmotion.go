package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// 这一周托盘展开、收起的动效，参数照网页版 WeekSection（design/motion.ts 的 spring.default / spring.fast / fade）：
// 叠放的封面和托盘里同一部的那张，展开时飞进托盘、收起时飞回；首页下面的模块是列表的另一行，
// 列表的行不会跟着 Transition 滑，所以让这一周这一块的高度自己弹到新高，下面的行跟着排；
// 收起的托盘靠 Exit 留一份不占位置的拷贝淡出，下面的模块同时往上收。
//
// 封面飞不用 mygo 的 Match + Fly：那是按窗口坐标追目标，飞的途中一滚动，目标跟着走、弹簧在后面追，封面上下晃。
// 改成 FLIP：记下两头上一帧排在哪，新出现的那张先用姿势摆回旧位置，再弹回原位；姿势相对它自己，跟着内容一起滚。
var (
	weekFlySpring  = webSpring(500*time.Millisecond, 0.18)
	weekPushSpring = webSpring(350*time.Millisecond, 0.12)
	weekFade       = ui.Animation{Duration: 200 * time.Millisecond, Ease: flightEase}
)

// webSpring 把网页版（Motion）的「时长 + 回弹」换成 mygo 的弹簧。两边同名不同义：Motion 的时长是弹到离终点千分之一的时间，
// mygo 照 SwiftUI 是不带阻尼时一来回的周期，直接照搬数字要慢三成左右。
// 阻尼比都是 1 − 回弹，按 Motion 的算法反推出角频率，再换成周期。
func webSpring(d time.Duration, bounce float64) ui.Animation {
	z, s := 1-bounce, d.Seconds()
	w := math.Log(z*s/math.Sqrt(1-z*z)/0.001) / (z * s)
	return ui.Animation{Spring: ui.SpringOptions{Duration: time.Duration(2 * math.Pi / w * float64(time.Second)), Bounce: bounce}}
}

const (
	weekTileFrom   = 0.92 // 没有叠放封面可飞的格子从这么大长出来
	weekTileStep   = 25 * time.Millisecond
	weekTileSteps  = 12 // 再往后的格子不再更晚
	weekHeadDelay  = 100 * time.Millisecond
	weekTextDelay  = 150 * time.Millisecond
	weekTrayExit   = 200 * time.Millisecond
	weekEnterSince = 150 * time.Millisecond // 点开后这么久以内刚出现的才从起点进来：从详情回来、滚回来时不重放
	weekMoveSince  = time.Second            // 点开、收起后这么久以内托盘里的姿势和这一块的高度在动，之后照常排版
)

// weekCoverMatch 是叠放的一张封面和托盘里同一部的那张共用的身份：两头的位置按它记在 homeWeek 里。
type weekCoverMatch struct {
	lane  string
	day   int
	manga int
}

type weekFitKey struct{}

// weekMotion 是这一帧这一周的动效状态：fresh 是刚点开或收起（刚出现的从起点进来），moving 是还在动的那段时间。
// 系统要求减少动画时都是假，什么都直接到位。
type weekMotion struct{ fresh, moving bool }

// motion 在每次构建时对一下托盘换过没有：换了就从这一帧起计时（同一帧重建几次结果一样）。
func (w *homeWeek) motion(c *ui.Context) weekMotion {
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

// enterPose 让 e 刚出现时摆在 from，下一帧起按 an 回到原位。用的是只重画不重建的姿势；
// 「刚出现」看上一帧有没有排过它，同一帧重建几次都认得出来。
func enterPose(c *ui.Context, e ui.Element, m weekMotion, from ui.Pose, an ui.Animation) {
	if !m.moving {
		return
	}
	p := ui.Pose{}
	if m.fresh && e.LayoutBounds() == (ui.Rect{}) {
		p = from
		c.Invalidate()
	}
	e.AnimatePose(p, an)
}

// weekFit 包住这一周的格子：托盘一变，这一块的高度从上一帧的高弹到新的，下面的模块跟着挪。
// 量的是上一帧里面排出来的高，所以换的那一帧先停在原来的高，下一帧才开始弹；平时不定高，照常排版。
func weekFit(c *ui.Context, m weekMotion, body func()) {
	outer := ui.Column(c.Key("weekFit"))
	var inner ui.Element
	outer.Children(func() { inner = ui.Column(c).Shrink(0).Children(body) })
	h := inner.LayoutBounds().H
	if h <= 0 {
		return
	}
	if !m.moving {
		outer.Jump(weekFitKey{}, h)
		return
	}
	outer.Height(outer.AnimateTo(weekFitKey{}, h, weekPushSpring))
}

var weekTextFade = func() ui.Animation { a := weekFade; a.Delay = weekTextDelay; return a }()

// flipPose 是把一个排在 to 的元素摆到 from 那里的姿势（按中心对齐，元素的变换原点要在中心），再转 deg 度。
// 叠放的和托盘里的封面都是 3:4，等比缩放就对得上。
func flipPose(from, to ui.Rect, deg float32) ui.Pose {
	return ui.Pose{X: from.X + from.W/2 - to.X - to.W/2, Y: from.Y + from.H/2 - to.Y - to.H/2, Scale: from.W / to.W, Rotate: deg}
}

// weekTileCover 给托盘里一格的封面接上动效：叠放过来的那几张从叠放的位置飞来，其余的错开一点从 0.92 长出来、淡入。
// 飞来的那张头一帧还没排版、不知道落在哪，先藏着（叠放那张这一帧还画着）；下一帧摆回叠放处，再弹回原位。
func weekTileCover(c *ui.Context, cover ui.Element, x homeTile) {
	k, ok := x.match.(weekCoverMatch)
	if !ok || x.wk == nil {
		a := weekPushSpring
		a.Delay = time.Duration(min(x.order, weekTileSteps)) * weekTileStep
		enterPose(c, cover, x.motion, ui.Pose{Scale: weekTileFrom, Fade: 1}, a)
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
		w.tileAt[k] = r // 收起时从这里飞回去
	}
	switch {
	case seen:
	case r.W == 0:
		cover.Opacity(0)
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
		cover.AnimatePose(ui.Pose{}, weekFlySpring)
	}
}

// stackFrom 是叠放的一张封面上一帧排在哪（转之前的框）、转了几度。
type stackFrom struct {
	r   ui.Rect
	deg float32
}

// weekStackCover 给叠放的一张封面接上动效。记下它在哪，托盘里那张飞来时用；刚收起的那张从托盘里那格飞回来：
// 头一帧还没排版先藏着（托盘的拷贝这时还在原处淡出），下一帧摆到托盘那格、转正，再弹回叠放的样子。
func weekStackCover(c *ui.Context, w *homeWeek, cover ui.Element, k weekCoverMatch, deg float32, m weekMotion) {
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
			cover.Opacity(0)
			c.Invalidate()
			return
		}
		delete(w.backFrom, k)
		cover.AnimatePose(flipPose(from, r, -deg), weekFlySpring)
		c.Invalidate()
		return
	}
	if m.moving {
		cover.AnimatePose(ui.Pose{}, weekFlySpring)
	}
}
