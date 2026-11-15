package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 这一周托盘展开、收起的动效，参数照网页版 WeekSection（design/motion.ts 的 spring.default / spring.fast / fade）：
// 叠放的封面和托盘里那几张共用一个 Match，展开时飞进托盘、收起时飞回；首页下面的模块是列表的另一行，
// 列表的行不会跟着 Transition 滑，所以让这一周这一块的高度自己弹到新高，下面的行跟着排；
// 收起的托盘靠 Exit 留一份不占位置的拷贝淡出，下面的模块同时往上收。
var (
	weekFlySpring  = ui.Animation{Spring: ui.SpringOptions{Duration: 500 * time.Millisecond, Bounce: 0.18}}
	weekPushSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 350 * time.Millisecond, Bounce: 0.12}}
	weekFade       = ui.Animation{Duration: 200 * time.Millisecond, Ease: flightEase}
)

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

// weekCoverMatch 是叠放的一张封面和托盘里同一部的那张共用的身份。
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

// weekTileCover 给托盘里一格的封面接上动效：叠放过来的那几张跟着 Match 飞，其余的错开一点从 0.92 长出来、淡入。
func weekTileCover(c *ui.Context, cover ui.Element, x homeTile) {
	if x.match != nil {
		if !c.Preferences().ReduceMotion {
			cover.Transition(ui.ElementTransition{Match: x.match, Fly: true, Animation: &weekFlySpring, Colors: true})
		}
		return
	}
	a := weekPushSpring
	a.Delay = time.Duration(min(x.order, weekTileSteps)) * weekTileStep
	enterPose(c, cover, x.motion, ui.Pose{Scale: weekTileFrom, Fade: 1}, a)
}
