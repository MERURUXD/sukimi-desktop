package main

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// mygo 无内置整屏主题过渡，通过两步实现：
//  1. 拍：点击后首帧仍按旧外观绘制，经根元素 shotCamera（readermotion.go）截存整屏；
//  2. 揭：随后按新外观绘制，在最上层叠加旧画面并挖出扩散圆洞。
// 主题设置已在点击时生效；若截屏失败或窗口尺寸变化则直接结束过渡，不阻塞。

const (
	shiftDuration = 560 * time.Millisecond
	// 一帧可能构建多次，拍照阶段最多等待构建次数
	shiftPatience = 8
	// 截屏后等待新外观生效的超时，避免「跟随系统」下主题未变化时卡住
	shiftWait = 250 * time.Millisecond
)

// 半径匀速时面积按平方增长会显得越来越快，故采用先快后慢曲线使扫角收尾自然
var shiftEase = ui.CubicBezier(0.3, 0, 0.1, 1)

type shiftStage int

const (
	shiftShoot shiftStage = iota
	shiftReveal
)

type themeShift struct {
	screenShot
	stage    shiftStage
	fromDark bool
	origin   ui.Point // 窗口坐标
	builds   int
	shotAt   time.Time
	start    time.Time
}

func (a *app) beginShift(fromDark, reduceMotion bool, origin ui.Point) {
	a.shift = nil
	if !reduceMotion && a.screen == screenMain {
		a.shift = &themeShift{fromDark: fromDark, origin: origin}
	}
}

// 返回本次构建应使用的深浅色状态（拍照与等待期间维持旧外观）。
func (a *app) shiftTick(dark bool) bool {
	c := ui.Current()
	s := a.shift
	if s == nil {
		return dark
	}
	if kitPrefs().ReduceMotion || a.screen != screenMain {
		a.shift = nil
		return dark
	}
	now := c.Now()
	if s.stage == shiftShoot && s.shot {
		s.stage, s.shotAt = shiftReveal, now
	}
	// 截屏未完成，或新外观尚未到达（「跟随系统」下系统主题未变时永不到达）时保持旧外观等待
	if s.stage == shiftShoot || dark == s.fromDark {
		if s.builds++; s.stage == shiftShoot && s.builds > shiftPatience || s.stage == shiftReveal && now.Sub(s.shotAt) > shiftWait {
			a.shift = nil
			return dark
		}
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
		return s.fromDark
	}
	if s.start.IsZero() {
		s.start = now
	}
	if now.Sub(s.start) >= shiftDuration {
		a.shift = nil
		return dark
	}
	c.AnimationFrame()
	return dark
}

func (a *app) shiftCover() {
	c := ui.Current()
	s := a.shift
	if s == nil || s.stage != shiftReveal {
		return
	}
	k := float32(0)
	if !s.start.IsZero() {
		k = shiftEase(min(float32(c.Now().Sub(s.start))/float32(shiftDuration), 1))
	}
	ui.Box().Key("themeShift").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W != s.size.X || r.H != s.size.Y {
			return
		}
		old := func() { p.ImageRegion(s.snap.Bitmap(), ui.Rect{}, r, ui.ImageOptions{}) }
		if k <= 0 {
			old()
			return
		}
		dx, dy := max(s.origin.X-r.X, r.X+r.W-s.origin.X), max(s.origin.Y-r.Y, r.Y+r.H-s.origin.Y)
		far := float32(math.Hypot(float64(dx), float64(dy)))
		var hole ui.Path
		hole.MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close()
		hole.Circle(s.origin.X, s.origin.Y, far*k).FillRule(ui.EvenOdd)
		p.ClipPath(&hole, old)
	})
}

// 设定为「跟随系统」时不改配置，仅写入本次运行的临时覆盖 themeOverride。
func (a *app) toggleTheme(dark, reduceMotion bool, origin ui.Point) {
	a.beginShift(dark, reduceMotion, origin)
	to := "dark"
	if dark {
		to = "light"
	}
	if a.followsSystem() {
		a.themeOverride = to
	} else {
		a.cfg.Appearance = to
		a.saveConfig()
	}
	a.applyAppearance()
}

func (a *app) followsSystem() bool { return pick(appearances, a.cfg.Appearance) == 0 }

type (
	toggleHoverKey struct{}
	togglePressKey struct{}
	toggleMoonKey  struct{}
)

// 无过冲弹簧，防止月牙缺口动画抖动
var toggleMorph = ui.Animation{Spring: ui.SpringOptions{Duration: 420 * time.Millisecond}}

const toggleSize = 28

// 置于玻璃侧栏内，不重复叠加玻璃材质。
func (a *app) themeToggle() {
	c := ui.Current()
	t := c.Theme()
	dark, reduce := t.Dark, c.Preferences().ReduceMotion
	m := locales.In(c.Locale())
	label := m.ThemeSwitchDark()
	if dark {
		label = m.ThemeSwitchLight()
	}
	tip := label
	if a.followsSystem() {
		tip = m.ThemeSystemOverride(label)
	}
	// 读屏标签随外观变，Key 必须保持固定以保留切换动画状态
	b := ui.ButtonBase().Key("themeToggle").Label(label).Tooltip(tip).Size(toggleSize, toggleSize).Style(style.Radius(toggleSize/2), style.NoShrink(true))
	level := func(on bool) float32 {
		if on {
			return 1
		}
		return 0
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	hover, press, moon := level(b.Hovered()), level(b.Pressed()), level(dark)
	if !reduce {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
		hover = b.Animate(toggleHoverKey{}, hover, 180*time.Millisecond)
		press = b.Animate(togglePressKey{}, press, 120*time.Millisecond)
		moon = b.AnimateTo(toggleMoonKey{}, moon, toggleMorph)
	}
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	b.Background(style.RGBA(128, 128, 128, pickAlpha(dark, 0.3, 0.16)*hover))
	b.Draw(func(p *ui.Painter, r ui.Rect) { paintSunMoon(p, r, moon, hover, press) })
	at := b.Bounds()
	b.OnClick(func() { a.toggleTheme(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}) })
}

// 按 Lucide 24×24 网格与 1.8 线宽绘制太阳（moon=0）到月亮（moon=1）的变形图标。
func paintSunMoon(p *ui.Painter, r ui.Rect, moon, hover, press float32) {
	moon = min(max(moon, 0), 1)
	const icon = 17
	u := float32(icon) / 24 * (1 - 0.1*press)
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	ink, width := p.Theme().Text, 1.8*u
	at := func(deg float64, dist float32) (float32, float32) {
		sin, cos := math.Sincos(deg * math.Pi / 180)
		return cx + dist*u*float32(cos), cy + dist*u*float32(sin)
	}

	if sun := 1 - moon; sun > 0.01 {
		turn := float64(45*hover - 90*moon)
		in, out := lerp(8, 6, moon), lerp(10+0.7*hover, 6, moon)
		var rays ui.Path
		for i := range 8 {
			deg := float64(i)*45 + turn
			x0, y0 := at(deg, in)
			x1, y1 := at(deg, out)
			rays.MoveTo(x0, y0).LineTo(x1, y1)
		}
		p.StrokePath(&rays, width, ink.Alpha(sun))
	}

	dir := float64(-45 - 16*hover*moon)
	p.StrokePath(crescent(cx, cy, lerp(4, 8.4, moon)*u, lerp(16, 6, moon)*u, 7.4*u, dir*math.Pi/180), width, ink)

	if star := moon * hover; star > 0.01 {
		sx, sy := at(-42, 9.2)
		arm := 1.7 * u * star
		var s ui.Path
		s.MoveTo(sx-arm, sy).LineTo(sx+arm, sy).MoveTo(sx, sy-arm).LineTo(sx, sy+arm)
		p.StrokePath(&s, width*0.8, ink.Alpha(star))
	}
}

// 底层为半透明玻璃无法用背景色圆遮盖，故精确求交以外圆大弧与内咬圆弧拼接月牙轮廓。
func crescent(cx, cy, r, d, cut float32, dir float64) *ui.Path {
	path := &ui.Path{}
	if d >= r+cut || d <= 0 {
		return path.Circle(cx, cy, r)
	}
	// 两圆交点连线距外圆心 a；交点在外圆位于 dir±alpha，在咬圆位于 (dir+π)∓beta
	a := (r*r - cut*cut + d*d) / (2 * d)
	alpha := math.Acos(float64(min(max(a/r, -1), 1)))
	beta := math.Acos(float64(min(max((d-a)/cut, -1), 1)))
	sin, cos := math.Sincos(dir)
	bx, by := cx+d*float32(cos), cy+d*float32(sin)
	const steps = 40
	for i := range steps + 1 {
		sin, cos := math.Sincos(dir + alpha + (2*math.Pi-2*alpha)*float64(i)/steps)
		x, y := cx+r*float32(cos), cy+r*float32(sin)
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	for i := 1; i < steps; i++ {
		sin, cos := math.Sincos(dir + math.Pi + beta - 2*beta*float64(i)/steps)
		path.LineTo(bx+cut*float32(cos), by+cut*float32(sin))
	}
	return path.Close()
}
