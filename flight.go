package main

import (
	"time"

	"github.com/egoist/mygo/style"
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
	// 起落的格子所在栏（详情页也挂在这一栏下面）；都空着表示书库（slot 区分同作品在不同格子的实例）。
	section, slot string
	cellR         float32
	// 格子那一端的阴影（悬停抬起时有）；详情页那一端固定是 heroShadow。
	cellShadow coverShadow
}

type feedFlight struct {
	slot string
	from ui.Rect
	r    float32
	sh   coverShadow
}

// coverShadow 为黑色投影；飞行封面在两端真封面的阴影之间插值，落地那帧与真封面一致、不跳。
type coverShadow struct{ y, blur, alpha float32 }

func heroShadow(t *ui.Theme) coverShadow { return coverShadow{14, 34, pickAlpha(t.Dark, 0.5, 0.22)} }

var liftShadow = coverShadow{10, 24, 0.25}

func (s coverShadow) on(e ui.Element) ui.Element {
	if s.alpha <= 0 {
		return e
	}
	return e.Shadow(0, s.y, s.blur, 0, style.RGBA(0, 0, 0, s.alpha))
}

func (s coverShadow) mix(o coverShadow, k float32) coverShadow {
	return coverShadow{lerp(s.y, o.y, k), lerp(s.blur, o.blur, k), lerp(s.alpha, o.alpha, k)}
}

// 对齐网页版 spring-fast（350 ms，几乎不过冲）。
var liftSpring = webSpring(350*time.Millisecond, 0.04)

type liftKey struct{}

// liftCover 为封面格子的悬停抬起，上移与阴影一起随弹簧过渡；返回此刻画出的阴影供飞行对齐。
// 不抬起的格子（如多选中）也要调用，否则弹簧停在旧值，下次悬停从那里接着走。
func liftCover(cover ui.Element, on bool) coverShadow {
	var target float32
	if on {
		target = 1
	}
	k := cover.AnimateTo(liftKey{}, target, liftSpring)
	if k <= 0 {
		return coverShadow{}
	}
	cover.Transform(ui.Translation(0, -3*k))
	sh := coverShadow{}.mix(liftShadow, min(k, 1))
	sh.on(cover)
	return sh
}

// 必须在主界面每帧开头调用，保证飞完当帧真封面立即恢复显示，不空帧。
func (a *app) flightTick() {
	c := ui.Current()
	f := a.flight
	if f == nil {
		return
	}
	now := c.Now()
	if f.start.IsZero() {
		f.start = now
	}
	home := f.section
	if home == "" {
		home = sectionLib
	}
	if a.section != home || c.Preferences().ReduceMotion || now.Sub(f.start) >= flightDuration {
		a.flight = nil
	}
}

// sh 为目标封面此刻的阴影，详情页大封面传零值（那一端固定用 heroShadow）。
func (a *app) flyingTo(m *manga, toDetail bool, slot string, cover ui.Element, sh coverShadow) {
	f := a.flight
	if f == nil || f.m != m || f.toDetail != toDetail || !toDetail && f.slot != slot {
		return
	}
	f.to = cover.Bounds()
	if !toDetail {
		f.cellShadow = sh
	}
	cover.Style(ui.LiveOpacity(0))
}

func (a *app) flightView() {
	c := ui.Current()
	f := a.flight
	if f == nil || f.from.W == 0 {
		return
	}
	t := c.Theme()
	k := flightEase(min(float32(c.Now().Sub(f.start))/float32(flightDuration), 1))
	// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
	c.AnimationFrame()
	cellR := f.cellR
	if cellR == 0 {
		cellR = coverR // 书库格子
	}
	// 圆角与阴影从起点那张真封面的样子插值到终点那张，两端各与真封面一致。
	fromR, toR := float32(coverR), cellR
	fromSh, toSh := heroShadow(t), f.cellShadow
	if f.toDetail {
		fromR, toR = toR, fromR
		fromSh, toSh = toSh, fromSh
	}
	r, radius, sh, alpha := f.from, fromR, fromSh, float32(1)
	switch {
	case f.to.W > 0:
		r = ui.Rect{X: lerp(f.from.X, f.to.X, k), Y: lerp(f.from.Y, f.to.Y, k), W: lerp(f.from.W, f.to.W, k), H: lerp(f.from.H, f.to.H, k)}
		radius = lerp(fromR, toR, k)
		sh = fromSh.mix(toSh, k)
	case !f.toDetail:
		// 返回目标不在屏幕内（如从搜索/浏览打开，或已滚出视口）时就地淡出
		alpha = 1 - k
	}
	// TODO(mygo 1.0): .Left(r.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Top(r.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	sh.on(ui.Box().Style(style.Position(style.Absolute), style.Left(r.X), style.Top(r.Y), style.Radius(radius), style.Overflow(style.Clip), style.Opacity(alpha), style.Background(style.Palette.
		Surface)).Size(r.W, r.H).IgnoreInput(true)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if img := a.cover(f.m); img != nil {
			ui.Image(img).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
		}
	})
}

func lerp(a, b, k float32) float32 { return a + (b-a)*k }

// 仅在 since+delay 后的一段时间内生效，之后滚入视口的元素（如后续章节）直接静止显示。
func rise(e ui.Element, since time.Time, delay time.Duration, dy float32) {
	v := riseProgress(since, delay)
	if v >= 1 {
		return
	}
	e.Style(ui.LiveOpacity(v))
	if dy != 0 {
		e.Transform(ui.Translation(0, dy*(1-v)))
	}
}

func riseProgress(since time.Time, delay time.Duration) float32 {
	c := ui.Current()
	k := float32(c.Now().Sub(since)-delay) / float32(riseDuration)
	if since.IsZero() || k >= 1 || c.Preferences().ReduceMotion {
		return 1
	}
	// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
	c.AnimationFrame()
	return flightEase(max(k, 0))
}
