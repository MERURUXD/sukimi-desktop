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
	toEl     ui.Element // 落点封面。它那一页是新建的，位置在绘制时读（布局已经算完）
	toDetail bool
	start    time.Time
	// 起落的格子所在栏（详情页也挂在这一栏下面）；都空着表示书库（slot 区分同作品在不同格子的实例）。
	section, slot string
	cellR         float32
	// 格子那一端的阴影（悬停抬起时有）；详情页那一端固定是 heroShadow。
	cellShadow coverShadow
	shadowOf   func() coverShadow // 落点格子的阴影，绘制时和位置一起读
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

func (s coverShadow) attr() style.Attr {
	if s.alpha <= 0 {
		return style.Of()
	}
	return style.Shadow(style.BoxShadow{X: 0, Y: s.y, Blur: s.blur, Color: style.RGBA(0, 0, 0, s.alpha)})
}

func (s coverShadow) on(e ui.Element) ui.Element {
	if s.alpha <= 0 {
		return e
	}
	return e.Style(s.attr())
}

func (s coverShadow) mix(o coverShadow, k float32) coverShadow {
	return coverShadow{lerp(s.y, o.y, k), lerp(s.blur, o.blur, k), lerp(s.alpha, o.alpha, k)}
}

// 对齐网页版 spring-fast（350 ms，几乎不过冲）。
var liftSpring = webSpring(350*time.Millisecond, 0.04)

type liftKey struct{}

// liftCover 为封面格子的悬停抬起，上移与阴影一起随弹簧过渡；返回此刻画出的阴影供飞行对齐。
func liftCover(cover ui.Element, on bool) coverShadow {
	if !on {
		return coverShadow{}
	}
	cover.Style(style.Y(-3), liftShadow.attr())
	return liftShadow
}

func liftCoverLive(cover ui.Element, on func() bool) func() coverShadow {
	reduce := kitPrefs().ReduceMotion
	k := ui.NewAnimated(float32(b2i(ui.Untrack(on))), liftSpring)
	ui.Watch(on, func(v, _ bool) {
		target := float32(b2i(v))
		if reduce {
			k.Jump(target)
		} else {
			k.Set(target)
		}
	})
	cover.Style(
		style.Y(func() float32 { return -3 * k.Get() }),
		style.Dynamic(func() style.Attr {
			v := min(max(k.Get(), 0), 1)
			if v <= 0.002 {
				return style.Of()
			}
			return coverShadow{}.mix(liftShadow, v).attr()
		}),
	)
	return func() coverShadow {
		v := min(max(k.Peek(), 0), 1)
		if v <= 0.002 {
			return coverShadow{}
		}
		return coverShadow{}.mix(liftShadow, v)
	}
}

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

// sh 读目标封面此刻的阴影（悬停抬起时有）；没有抬起效果的传 nil，详情页那一端固定用 heroShadow。
func (a *app) flyingTo(m *manga, toDetail bool, slot string, cover ui.Element, sh func() coverShadow) {
	f := a.flight
	if f == nil || f.m != m || f.toDetail != toDetail || !toDetail && f.slot != slot {
		return
	}
	f.toEl = cover
	if !toDetail {
		f.cellShadow, f.shadowOf = coverShadow{}, sh
	}
	// 落地后显出来：调用方的元素未必随之重建
	cover.Style(style.When(live(func() bool { return a.flight == f }), style.Opacity(0)))
}

func (a *app) flightView() {
	c := ui.Current()
	ui.DynamicOn(live(func() *flight { return a.flight }), func(f *flight) {
		if f == nil || f.from.W == 0 || kitPrefs().ReduceMotion {
			return
		}
		if f.start.IsZero() {
			f.start = c.Now()
		}
		prog := ui.NewSignal(float32(0))
		ui.OnFrame(func(fr ui.Frame) bool {
			if a.flight != f {
				return false
			}
			elapsed := fr.Now.Sub(f.start)
			if elapsed >= flightDuration {
				a.flight = nil
				touch()
				return false
			}
			prog.Set(flightEase(clamp01(float32(elapsed) / float32(flightDuration))))
			return true
		})
		t := ui.Untrack(c.Theme)
		cellR := f.cellR
		if cellR == 0 {
			cellR = coverR
		}
		fromR, toR := float32(coverR), cellR
		if f.toDetail {
			fromR, toR = toR, fromR
		}
		shadows := func() (from, to coverShadow) {
			if f.toDetail {
				return f.cellShadow, heroShadow(t)
			}
			return heroShadow(t), f.cellShadow
		}
		box := ui.Box().IgnoreInput(true).Style(
			style.Position(style.Absolute), style.Overflow(style.Clip), style.Background(style.Palette.Surface),
			style.Dynamic(func() style.Attr {
				k := prog.Get()
				fromSh, toSh := shadows()
				r, radius, sh, alpha := f.from, fromR, fromSh, float32(1)
				switch {
				case f.to.W > 0:
					r = ui.Rect{X: lerp(f.from.X, f.to.X, k), Y: lerp(f.from.Y, f.to.Y, k), W: lerp(f.from.W, f.to.W, k), H: lerp(f.from.H, f.to.H, k)}
					radius = lerp(fromR, toR, k)
					sh = fromSh.mix(toSh, k)
				case !f.toDetail:
					alpha = 1 - k
				}
				return style.Of(
					style.Left(r.X), style.Top(r.Y), style.Width(r.W), style.Height(r.H),
					style.Radius(radius), style.Opacity(alpha), sh.attr(),
				)
			}),
		)
		box.Draw(func(*ui.Painter, ui.Rect) {
			if b := f.toEl.Bounds(); b.W > 0 {
				f.to = b
			}
			if f.shadowOf != nil {
				f.cellShadow = f.shadowOf()
			}
		})
		box.Children(func() {
			ui.Show(live(func() bool { return a.cover(f.m) != nil }), func() {
				ui.Image(live(func() ui.ImageSource { return f.m.image })).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})
	})
}

func lerp(a, b, k float32) float32 { return a + (b-a)*k }

// 仅在 since+delay 后的一段时间内生效，之后滚入视口的元素（如后续章节）直接静止显示。
func rise(e ui.Element, since time.Time, delay time.Duration, dy float32) {
	if since.IsZero() || kitPrefs().ReduceMotion {
		return
	}
	c := ui.Current()
	if c.Now().Sub(since)-delay >= riseDuration {
		return
	}
	v := ui.NewSignal(float32(0))
	ui.OnFrame(func(fr ui.Frame) bool {
		k := float32(fr.Now.Sub(since)-delay) / float32(riseDuration)
		if k >= 1 {
			v.Set(1)
			return false
		}
		v.Set(flightEase(max(k, 0)))
		return true
	})
	e.Style(style.Opacity(v.Get))
	if dy != 0 {
		e.Style(style.Y(func() float32 { return dy * (1 - v.Get()) }))
	}
}

func riseProgress(since time.Time, delay time.Duration) float32 {
	c := ui.Current()
	k := float32(c.Now().Sub(since)-delay) / float32(riseDuration)
	if since.IsZero() || k >= 1 || kitPrefs().ReduceMotion {
		return 1
	}
	return flightEase(max(k, 0))
}
