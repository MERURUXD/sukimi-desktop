package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 不用 mygo 的 Transition Match：飞回书库时会被后续格子遮挡。
// 在内容之上、导航玻璃之下另画飞行封面，期间隐藏原封面（参数对齐网页版）。

const (
	flightDuration = 450 * time.Millisecond
	riseDuration   = 400 * time.Millisecond
)

var flightEase = ui.CubicBezier(0.2, 0, 0, 1)

// to 在目标封面完成排版前为零值，期间停在 from。
type flight struct {
	m        *manga
	from, to ui.Rect
	toDetail bool
	start    time.Time
	// 非书库格子的飞回目标；都空着表示书库（slot 区分同作品在不同格子的实例）。
	section, slot string
	cellR         float32
}

type feedFlight struct {
	slot string
	from ui.Rect
	r    float32
}

// 必须在主界面每帧开头调用，保证飞完当帧真封面立即恢复显示，不空帧。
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

func (a *app) flyingTo(m *manga, toDetail bool, slot string, cover ui.Element) {
	f := a.flight
	if f == nil || f.m != m || f.toDetail != toDetail || !toDetail && f.slot != slot {
		return
	}
	f.to = cover.Bounds()
	cover.Opacity(0)
}

func (a *app) flightView(c *ui.Context) {
	f := a.flight
	if f == nil || f.from.W == 0 {
		return
	}
	t := c.Theme()
	k := flightEase(min(float32(c.Now().Sub(f.start))/float32(flightDuration), 1))
	c.AnimationFrame()
	small := f.cellR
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
		// 返回目标不在屏幕内（如从搜索/浏览打开，或已滚出视口）时就地淡出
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

// 仅在 since+delay 后的一段时间内生效，之后滚入视口的元素（如后续章节）直接静止显示。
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

func riseProgress(c *ui.Context, since time.Time, delay time.Duration) float32 {
	k := float32(c.Now().Sub(since)-delay) / float32(riseDuration)
	if since.IsZero() || k >= 1 || c.Preferences().ReduceMotion {
		return 1
	}
	c.AnimationFrame()
	return flightEase(max(k, 0))
}
