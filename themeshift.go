package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// 深浅色切换：侧栏顶上一颗太阳 / 月亮按钮，点了以后新外观从按钮那里一圈圆扩散到整个窗口。
// mygo 没有现成的整屏过渡，这里分两步：
//  1. 拍：点击后的那一帧仍按旧外观画，根元素挂 shiftCamera，把画出来的整屏存进一张 Canvas；
//  2. 揭：之后界面按新外观照常画，最上面盖着那张旧画面，中间挖一个越来越大的圆洞。
// 外观设置在点击时就已经写好、生效，过渡只管怎么显示；拍不到（没画、窗口变了大小）就直接换，不卡住。

const (
	shiftDuration = 560 * time.Millisecond
	// 拍照最多等这么多次构建；一帧可能构建好几次，所以不是 1
	shiftPatience = 8
	// 拍好以后等新外观生效最多这么久，到时间还没变就当没换
	shiftWait = 250 * time.Millisecond
)

// 半径匀速时面积越涨越快，看着像越来越急；先快后慢，扫到远处的角时收住
var shiftEase = ui.CubicBezier(0.3, 0, 0.1, 1)

type shiftStage int

const (
	shiftShoot  shiftStage = iota // 还按旧外观画，等 shiftCamera 拍下来
	shiftReveal                   // 旧画面盖在上面，圆洞往外扩
)

// themeShift 是一次正在进行的外观过渡。
type themeShift struct {
	stage    shiftStage
	fromDark bool
	origin   ui.Point   // 圆心，窗口坐标
	snap     *ui.Canvas // 旧外观的最后一帧
	size     ui.Point   // 拍的时候窗口多大；之后变了就不再盖
	shot     bool
	builds   int       // 拍照阶段构建了几次，见 shiftPatience
	shotAt   time.Time // 发现拍到了的那一帧，见 shiftWait
	start    time.Time // 第一次按新外观构建的那一帧
}

// beginShift 在换外观之前调用：记下现在是深是浅、从哪里扩散。减少动画时不做过渡。
func (a *app) beginShift(fromDark, reduceMotion bool, origin ui.Point) {
	a.shift = nil
	if !reduceMotion && a.screen == screenMain {
		a.shift = &themeShift{fromDark: fromDark, origin: origin}
	}
}

// shiftTick 在每次构建开头调用，dark 是程序现在的外观，返回这次构建该按深色还是浅色画。
func (a *app) shiftTick(c *ui.Context, dark bool) bool {
	s := a.shift
	if s == nil {
		return dark
	}
	if c.Preferences().ReduceMotion || a.screen != screenMain {
		a.shift = nil
		return dark
	}
	now := c.Now()
	if s.stage == shiftShoot && s.shot {
		s.stage, s.shotAt = shiftReveal, now
	}
	// 没拍到，或者拍到了但新外观还没到（选了「跟随系统」而系统和现在一样时永远不会到）：照旧外观画着等
	if s.stage == shiftShoot || dark == s.fromDark {
		if s.builds++; s.stage == shiftShoot && s.builds > shiftPatience || s.stage == shiftReveal && now.Sub(s.shotAt) > shiftWait {
			a.shift = nil
			return dark
		}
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

// shiftCamera 挂在主界面的根元素上，只挂拍照那几次构建：照原样把内容画出来，顺手存一份。
// 效果层每帧重画，留不住，所以另存进自己的 Canvas。
type shiftCamera struct{ s *themeShift }

func (shiftCamera) EffectMargin() ui.Point { return ui.Point{} }

func (f shiftCamera) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, _ ui.Point) {
	p.ImageRegion(content, ui.Rect{}, box, ui.ImageOptions{})
	s := f.s
	if s.shot {
		return
	}
	w, h := content.Size()
	s.snap = ui.NewCanvas(w, h)
	s.snap.Draw(p, func(cp *ui.Painter) {
		cp.ImageRegion(content, ui.Rect{}, ui.Rect{W: float32(w), H: float32(h)}, ui.ImageOptions{})
	})
	s.size, s.shot = ui.Point{X: box.W, Y: box.H}, true
}

// shiftCover 画在主界面所有东西上面：旧画面，从圆心挖开一个洞露出底下的新外观。
func (a *app) shiftCover(c *ui.Context) {
	s := a.shift
	if s == nil || s.stage != shiftReveal {
		return
	}
	k := float32(0)
	if !s.start.IsZero() {
		k = shiftEase(min(float32(c.Now().Sub(s.start))/float32(shiftDuration), 1))
	}
	ui.Box(c.Key("themeShift")).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W != s.size.X || r.H != s.size.Y {
			return
		}
		old := func() { p.ImageRegion(s.snap.Bitmap(), ui.Rect{}, r, ui.ImageOptions{}) }
		if k <= 0 {
			old()
			return
		}
		// 洞要盖到离圆心最远的那个角
		dx, dy := max(s.origin.X-r.X, r.X+r.W-s.origin.X), max(s.origin.Y-r.Y, r.Y+r.H-s.origin.Y)
		far := float32(math.Hypot(float64(dx), float64(dy)))
		var hole ui.Path
		hole.MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close()
		hole.Circle(s.origin.X, s.origin.Y, far*k).FillRule(ui.EvenOdd)
		p.ClipPath(&hole, old)
	})
}

// toggleTheme 把外观换到另一边，从 origin 扩散开。设置里选的是浅色或深色时改设置；
// 选的是「跟随系统」时不动设置，只在这次运行里临时换（themeOverride），下次打开照旧跟系统。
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

// followsSystem：设置里的外观是「跟随系统」（没选过也是）。
func (a *app) followsSystem() bool { return pick(appearances, a.cfg.Appearance) == 0 }

type (
	toggleHoverKey struct{}
	togglePressKey struct{}
	toggleMoonKey  struct{}
)

// 太阳变月亮的弹簧：不冲过头，月牙的缺口冲过头会抖
var toggleMorph = ui.Animation{Spring: ui.SpringOptions{Duration: 420 * time.Millisecond}}

const toggleSize = 28

// themeToggle 是侧栏顶行右端的深浅色切换按钮。它在玻璃侧栏里面，不再叠一层玻璃，
// 悬停时铺侧栏选中项那种半透明灰。图标自己画（paintSunMoon）：浅色是太阳、深色是月亮，切换时一个变成另一个。
func (a *app) themeToggle(c *ui.Context) {
	t := c.Theme()
	dark, reduce := t.Dark, c.Preferences().ReduceMotion
	label := "切换到深色"
	if dark {
		label = "切换到浅色"
	}
	tip := label
	if a.followsSystem() {
		tip += "（只在这次运行，设置仍是跟随系统）"
	}
	// 读屏标签跟着外观变，身份不能跟着变，不然切换那一下动画值全丢
	b := ui.ButtonBase(c.Key("themeToggle")).Label(label).Tooltip(tip).Size(toggleSize, toggleSize).Radius(toggleSize / 2).Shrink(0)
	level := func(on bool) float32 {
		if on {
			return 1
		}
		return 0
	}
	hover, press, moon := level(b.Hovered()), level(b.Pressed()), level(dark)
	if !reduce {
		hover = b.Animate(toggleHoverKey{}, hover, 180*time.Millisecond)
		press = b.Animate(togglePressKey{}, press, 120*time.Millisecond)
		moon = b.AnimateTo(toggleMoonKey{}, moon, toggleMorph)
	}
	b.Background(ui.RGBA(128, 128, 128, pickAlpha(dark, 0.3, 0.16)*hover))
	b.Draw(func(p *ui.Painter, r ui.Rect) { paintSunMoon(p, r, moon, hover, press) })
	at := b.Bounds()
	b.OnClick(func() { a.toggleTheme(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}) })
}

// paintSunMoon 在 r 正中画太阳（moon 0）到月亮（moon 1）之间的样子，线条照 Lucide 的 24 格、1.8 线宽。
// 太阳的圆变大，旁边一个圆滑过来在它上面咬出月牙，光芒一边转一边缩回去。
// 悬停时太阳的光芒转八分之一圈、伸长一点；月亮歪一下头，右上角亮一颗星。按下整个缩一点。
func paintSunMoon(p *ui.Painter, r ui.Rect, moon, hover, press float32) {
	moon = min(max(moon, 0), 1)
	const icon = 17
	u := float32(icon) / 24 * (1 - 0.1*press) // Lucide 的一格是多少 DIP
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

	// 咬月牙的圆从右上方过来；还没碰到时就是一个整圆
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

// crescent 是圆心 (cx, cy)、半径 r 的圆，被 dir 方向上圆心相距 d、半径 cut 的另一个圆咬掉一块之后的轮廓。
// 底下是玻璃，没有固定的底色可以拿来盖，所以缺口是真的算出来的：外圆上绕远的那段弧，接咬它的圆落在里面的那段弧。
func crescent(cx, cy, r, d, cut float32, dir float64) *ui.Path {
	path := &ui.Path{}
	if d >= r+cut || d <= 0 {
		return path.Circle(cx, cy, r)
	}
	// 两圆交点连线离外圆圆心 a；交点在外圆上是 dir±alpha，在咬它的圆上是 (dir+π)∓beta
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
