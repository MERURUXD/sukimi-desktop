package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 封面飞入飞出和内容上移淡入，时长和曲线照网页版（0.45 秒、cubic-bezier(0.2, 0, 0, 1)）。
// 不用 mygo 的 Transition Match：飞的封面画在它自己的层级上，飞回书库时会被后面的格子盖住。
// 这里在内容上面、导航层的玻璃（侧栏、窗口按钮、顶栏）底下另画一张封面，飞的时候把真的那张藏起来，飞完再换回去。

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
	// 飞回的不是书库格子时：section 是飞回的那一栏，slot 是那一栏里哪一格（同一部可能在几天里都有），
	// cellR 是那一格封面的圆角。都空着是书库
	section, slot string
	cellR         float32
}

// feedFlight 是从更新、历史、首页一格的封面飞进详情、返回时飞回那一格要记的；r 是那一格封面的圆角。
type feedFlight struct {
	slot string
	from ui.Rect
	r    float32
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
	home := f.section
	if home == "" || f.toDetail {
		home = sectionLib // 详情页挂在书库下面
	}
	if a.section != home || c.Preferences().ReduceMotion || now.Sub(f.start) >= flightDuration {
		a.flight = nil
	}
}

// flyingTo：这张封面是 f 要飞去的，记下它的位置并先藏起来。slot 是这张封面在哪一格，
// 飞回时要对得上（书库格子和详情大封面是空的）。
func (a *app) flyingTo(m *manga, toDetail bool, slot string, cover ui.Element) {
	f := a.flight
	if f == nil || f.m != m || f.toDetail != toDetail || !toDetail && f.slot != slot {
		return
	}
	f.to = cover.Bounds()
	cover.Opacity(0)
}

// flightView 画飞着的封面，放在内容之后、导航层之前：盖住所有格子，从玻璃底下飞过。
func (a *app) flightView(c *ui.Context) {
	f := a.flight
	if f == nil || f.from.W == 0 {
		return
	}
	t := c.Theme()
	k := flightEase(min(float32(c.Now().Sub(f.start))/float32(flightDuration), 1))
	c.AnimationFrame()
	small := f.cellR // 小的那头（书库格子、更新历史的封面）的圆角
	if small == 0 {
		small = 6
	}
	r, radius, alpha := f.from, float32(10), float32(1)
	if f.toDetail {
		radius = small
	}
	switch {
	case f.to.W > 0:
		r = ui.Rect{X: lerp(f.from.X, f.to.X, k), Y: lerp(f.from.Y, f.to.Y, k), W: lerp(f.from.W, f.to.W, k), H: lerp(f.from.H, f.to.H, k)}
		if f.toDetail {
			radius = lerp(small, 10, k)
		} else {
			radius = lerp(10, small, k)
		}
	case !f.toDetail:
		// 要飞回的格子不在屏幕上（从搜索、浏览打开的详情，或那一格滚走了），就地淡出
		alpha = 1 - k
	}
	ui.Box(c).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).Radius(radius).Clip().Opacity(alpha).IgnoreInput(true).
		Background(t.Surface).Shadow(0, 18*k, 40, 0, ui.RGBA(0, 0, 0, 0.3)).Children(func() {
		if img := a.cover(f.m); img != nil {
			ui.Image(c, img).Fill().Fit(ui.Cover)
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
