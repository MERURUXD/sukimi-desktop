package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 封面飞入飞出和内容上移淡入，时长和曲线照网页版（0.45 秒、cubic-bezier(0.2, 0, 0, 1)）。
// 不用 mygo 的 Transition Match：飞的封面画在它自己的层级上，飞回书库时会被后面的格子盖住。
// 这里在主界面最上层另画一张封面，飞的时候把真的那张藏起来，飞完再换回去。

const (
	flightDuration = 450 * time.Millisecond
	riseDuration   = 400 * time.Millisecond
)

var flightEase = ui.CubicBezier(0.2, 0, 0, 1)

// flight 是正在飞的封面。from、to 是窗口里的位置；to 要等目标那张封面排好版才知道，
// 之前一直是零，这期间封面停在 from。
type flight struct {
	m        *manga
	from, to ui.Rect
	toDetail bool
	start    time.Time // 第一帧时才定
}

// flightTick 在主界面每帧开头调用：飞完了（或系统要求减少动画、换到别的栏）就收掉，
// 这一帧里真的封面直接显示，不会空一帧。
func (a *app) flightTick(c *ui.Context) {
	f := a.flight
	if f == nil {
		return
	}
	now := c.Now()
	if f.start.IsZero() {
		f.start = now
	}
	if a.section != sectionLib || c.Preferences().ReduceMotion || now.Sub(f.start) >= flightDuration {
		a.flight = nil
	}
}

// flyingTo：这张封面是 f 要飞去的，记下它的位置并先藏起来。
func (a *app) flyingTo(m *manga, toDetail bool, cover ui.Element) {
	f := a.flight
	if f == nil || f.m != m || f.toDetail != toDetail {
		return
	}
	f.to = cover.Bounds()
	cover.Opacity(0)
}

// flightView 画飞着的封面，放在主界面最后，盖在所有内容上面。
func (a *app) flightView(c *ui.Context) {
	f := a.flight
	if f == nil || f.from.W == 0 {
		return
	}
	t := c.Theme()
	k := flightEase(min(float32(c.Now().Sub(f.start))/float32(flightDuration), 1))
	c.AnimationFrame()
	r, radius, alpha := f.from, float32(10), float32(1)
	if f.toDetail {
		radius = 6
	}
	switch {
	case f.to.W > 0:
		r = ui.Rect{X: lerp(f.from.X, f.to.X, k), Y: lerp(f.from.Y, f.to.Y, k), W: lerp(f.from.W, f.to.W, k), H: lerp(f.from.H, f.to.H, k)}
		if f.toDetail {
			radius = lerp(6, 10, k)
		} else {
			radius = lerp(10, 6, k)
		}
	case !f.toDetail:
		// 要飞回的格子不在屏幕上（从更新页打开的详情，或书库滚走了），就地淡出
		alpha = 1 - k
	}
	ui.Box(c).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).Radius(radius).Clip().Opacity(alpha).IgnoreInput(true).
		Background(t.Surface).Shadow(0, 18*k, 40, 0, ui.RGBA(0, 0, 0, 0.3)).Children(func() {
		if f.m.image != nil {
			ui.Image(c, f.m.image).Fill().Fit(ui.Cover)
		}
	})
}

func lerp(a, b, k float32) float32 { return a + (b-a)*k }

// rise 让刚出现的内容上移 dy 并淡入：从 since 起等 delay，再用 riseDuration 走完。
// 之后才出现的（比如往下滚出来的章节）早过了时间，不再动。
func rise(c *ui.Context, e ui.Element, since time.Time, delay time.Duration, dy float32) {
	v := riseProgress(c, since, delay)
	if v >= 1 {
		return
	}
	e.Opacity(v)
	if dy != 0 {
		e.Transform(ui.Translation(0, dy*(1-v)))
	}
}

// riseProgress 是 rise 走到哪了：0 还没开始，1 走完；没走完时要下一帧。
func riseProgress(c *ui.Context, since time.Time, delay time.Duration) float32 {
	k := float32(c.Now().Sub(since)-delay) / float32(riseDuration)
	if since.IsZero() || k >= 1 || c.Preferences().ReduceMotion {
		return 1
	}
	c.AnimationFrame()
	return flightEase(max(k, 0))
}
