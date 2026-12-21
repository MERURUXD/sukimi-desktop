package app

import (
	"math"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// MyGo has no built-in window-wide theme transition, so use two stages:
// Capture: after the click, leave the old theme in place while the root shotCamera captures it (see readermotion.go).
// Reveal: apply the new theme after capture, overlay the old image above it, and expand a circular cutout.
// If capture fails, the theme does not change in time, or the window resizes, end the animation without blocking.

const (
	shiftDuration = 560 * time.Millisecond
	// Maximum frames to wait for a capture.
	shiftPatience = 8
	// Wait limit after applying appearance; a system-following theme may remain unchanged.
	shiftWait = 250 * time.Millisecond
)

// Since area grows quadratically with radius, use an ease-out radius to avoid an accelerating reveal near the end.
var shiftEase = ui.CubicBezier(0.3, 0, 0.1, 1)

// Test switch: without GPU support, interpret the reveal shader per pixel on the CPU. Normal CPU runs fall back to ClipPath.
var shiftShaderOnCPU = false

// Radial cutout shader for the old-theme snapshot overlay.
// Sampling the static snapshot directly avoids rebuilding an EvenOdd ClipPath mask every frame on the CPU.
const shiftRevealSource = `package main

var Origin vec2
var Radius float
var Feather float

func Fragment(dst vec4, pos vec2) vec4 {
	dist := distance(pos, Origin)
	f := max(Feather, 0.0001)
	alpha := smoothstep(Radius-f, Radius+f, dist)
	if alpha <= 0.001 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	rs := max(rectSize(), vec2(0.00001, 0.00001))
	sz := image0Size()
	uv := pos / rs * sz
	lo := vec2(0.5, 0.5)
	hi := max(lo, sz-vec2(0.5, 0.5))
	return image0Sample(clamp(uv, lo, hi)) * alpha
}
`

var (
	shiftShader    *shader.Shader
	shiftShaderErr error
	uShiftOrigin   shader.Uniform
	uShiftRadius   shader.Uniform
	uShiftFeather  shader.Uniform
)

func init() {
	shiftShader, shiftShaderErr = shader.Compile(shiftRevealSource)
	if shiftShader != nil {
		uShiftOrigin = shiftShader.Uniform("Origin")
		uShiftRadius = shiftShader.Uniform("Radius")
		uShiftFeather = shiftShader.Uniform("Feather")
	}
}

type shiftStage int

const (
	shiftShoot shiftStage = iota
	shiftReveal
)

type themeShift struct {
	screenShot
	stage    shiftStage
	fromDark bool
	origin   ui.Point // Window coordinates.
	apply    func()   // New appearance pending application.
	frames   int
	shotAt   time.Time
	start    time.Time
	k        float32 // Circular reveal progress.
	repaint  func()
	vals     *shader.Values // Reused across reveal frames to avoid per-frame uniform allocations.
	resized  bool           // Set if the window size diverges from the captured snapshot mid-transition.
}

// beginShift delays apply until the old frame is captured when animation is possible; otherwise apply immediately.
func (a *app) beginShift(fromDark, reduceMotion bool, origin ui.Point, apply func()) {
	a.shift = nil
	if reduceMotion || a.screen != screenMain {
		apply()
		return
	}
	a.shift = &themeShift{fromDark: fromDark, origin: origin, apply: apply}
}

// Mount shiftDriver once at the root to advance active transitions frame by frame.
func (a *app) shiftDriver() {
	c := ui.Current()
	loop := ui.OnFrame(func(f ui.Frame) bool {
		s := a.shift
		if s == nil {
			return false
		}
		if !a.shiftTick(s, f.Now, c.Theme().Dark, kitPrefs().ReduceMotion) {
			s.applyOnce()
			a.shift = nil
			touch()
			return false
		}
		return true
	})
	ui.Watch(live(func() *themeShift { return a.shift }), func(s, _ *themeShift) {
		if s != nil {
			loop.Start()
		}
	})
}

func (s *themeShift) applyOnce() {
	if apply := s.apply; apply != nil {
		s.apply = nil
		apply()
	}
}

// shiftTick reports whether to keep the transition running.
func (a *app) shiftTick(s *themeShift, now time.Time, dark, reduceMotion bool) bool {
	if reduceMotion || a.screen != screenMain || s.resized {
		return false
	}
	if s.stage == shiftShoot {
		if !s.shot {
			s.frames++
			return s.frames <= shiftPatience
		}
		s.stage, s.shotAt = shiftReveal, now
		s.applyOnce()
		touch()
		return true
	}
	if s.start.IsZero() {
		if dark == s.fromDark {
			return now.Sub(s.shotAt) <= shiftWait
		}
		s.start = now
	}
	if now.Sub(s.start) >= shiftDuration {
		return false
	}
	s.k = shiftEase(float32(now.Sub(s.start)) / float32(shiftDuration))
	if s.repaint != nil {
		s.repaint()
	}
	return true
}

func (a *app) shiftCover() {
	ui.DynamicOn(live(func() *themeShift {
		if s := a.shift; s != nil && s.stage == shiftReveal {
			return s
		}
		return nil
	}), func(s *themeShift) {
		if s == nil {
			return
		}
		box := ui.Box().Key("themeShift").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).IgnoreInput(true)
		s.repaint = box.Repaint
		box.Draw(func(p *ui.Painter, r ui.Rect) {
			if s.snap == nil {
				return
			}
			bmp := s.snap.Bitmap()
			if bmp == nil {
				return
			}
			if r.W != s.size.X || r.H != s.size.Y {
				s.resized = true
				return
			}
			old := func() { p.ImageRegion(bmp, ui.Rect{}, r, ui.ImageOptions{}) }
			if s.k <= 0 {
				old()
				return
			}
			dx, dy := max(s.origin.X-r.X, r.X+r.W-s.origin.X), max(s.origin.Y-r.Y, r.Y+r.H-s.origin.Y)
			far := float32(math.Hypot(float64(dx), float64(dy)))
			radius := far * s.k
			if shiftShader != nil && (p.Accelerated() || shiftShaderOnCPU) {
				if s.vals == nil {
					s.vals = shiftShader.NewValues()
				}
				feather := float32(0.5) / max(p.Scale(), 1)
				s.vals.Vec2(uShiftOrigin, s.origin.X-r.X, s.origin.Y-r.Y).
					Float(uShiftRadius, radius).
					Float(uShiftFeather, feather)
				shiftShader.Draw(p, r, shader.Options{
					Values: s.vals,
					Images: [4]*ui.Bitmap{bmp},
				})
				return
			}
			var hole ui.Path
			hole.MoveTo(r.X, r.Y).LineTo(r.X+r.W, r.Y).LineTo(r.X+r.W, r.Y+r.H).LineTo(r.X, r.Y+r.H).Close()
			hole.Circle(s.origin.X, s.origin.Y, radius).FillRule(ui.EvenOdd)
			p.ClipPath(&hole, old)
		})
	})
}

// When following the system, set a temporary themeOverride for this run without changing preferences.
func (a *app) toggleTheme(dark, reduceMotion bool, origin ui.Point) {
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
	a.beginShift(dark, reduceMotion, origin, a.applyAppearance)
}

func (a *app) followsSystem() bool { return pick(appearances, a.cfg.Appearance) == 0 }

type (
	toggleHoverKey struct{}
	togglePressKey struct{}
	toggleMoonKey  struct{}
)

// Use a no-overshoot spring to keep the crescent cutout stable.
var toggleMorph = ui.Animation{Spring: ui.SpringOptions{Duration: 420 * time.Millisecond}}

const toggleSize = 28

// This sits inside the glass sidebar, so do not add another glass layer.
func (a *app) themeToggle() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	dark := t.Dark
	reduce := kitPrefs().ReduceMotion
	m := locales.In(c.Locale())
	label := m.ThemeSwitchDark()
	if dark {
		label = m.ThemeSwitchLight()
	}
	tip := label
	if a.followsSystem() {
		tip = m.ThemeSystemOverride(label)
	}
	hover := ui.NewAnimated(0, ui.Animation{Duration: 180 * time.Millisecond})
	press := ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond})
	// The theme change rebuilds the page; resume the in-progress button morph from its old shape.
	from := dark
	if a.shift != nil {
		from = a.shift.fromDark
	}
	moon := ui.NewAnimated(float32(b2i(from)), toggleMorph)
	moon.Set(float32(b2i(dark)))

	b := ui.ButtonBase().Key("themeToggle").Label(label).Tooltip(tip).Style(
		style.Width(toggleSize), style.Height(toggleSize), style.Radius(toggleSize/2), style.NoShrink(true),
		style.Background(func() style.Color {
			return style.RGBA(128, 128, 128, pickAlpha(dark, 0.3, 0.16)*hover.Get())
		}),
	)
	b.OnHover(func(in bool) {
		target := float32(b2i(in))
		if reduce {
			hover.Jump(target)
		} else {
			hover.Set(target)
		}
	})
	b.OnPress(func(down bool) {
		target := float32(b2i(down))
		if reduce {
			press.Jump(target)
		} else {
			press.Set(target)
		}
	})
	ui.Effect(func() {
		hover.Get()
		press.Get()
		moon.Get()
		b.Repaint()
	})
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		paintSunMoon(p, r, moon.Peek(), hover.Peek(), press.Peek())
	})
	b.OnClick(act(func() {
		at := b.Bounds()
		a.toggleTheme(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
	}))
}

// Morph a sun (moon=0) into a moon (moon=1) on the Lucide 24-by-24 grid with 1.8-unit strokes.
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

// A background-colored mask would show on translucent glass. Use exact circle intersections to join the outer arc and inner bite arc.
func crescent(cx, cy, r, d, cut float32, dir float64) *ui.Path {
	path := &ui.Path{}
	if d >= r+cut || d <= 0 {
		return path.Circle(cx, cy, r)
	}
	// The intersection chord is distance a from the outer center, at outer angles dir±alpha and bite-circle angles (dir+π)∓beta.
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
