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
	panic(unported("flight.go:coverShadow.on"))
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
	panic(unported("flight.go:liftCover"))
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
	unported("flight.go:app.flyingTo")
}

func (a *app) flightView() {
	unported("flight.go:app.flightView")
}

func lerp(a, b, k float32) float32 { return a + (b-a)*k }

// 仅在 since+delay 后的一段时间内生效，之后滚入视口的元素（如后续章节）直接静止显示。
func rise(e ui.Element, since time.Time, delay time.Duration, dy float32) {
	unported("flight.go:rise")
}

func riseProgress(since time.Time, delay time.Duration) float32 {
	panic(unported("flight.go:riseProgress"))
}
