package app

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// liquid is the shared material entry point for static glass and morphing surfaces. Regular adapts its foreground;
// frosted and high-contrast fallbacks retain luminance protection from lumno (kubai087/glasswork, MIT; see third-party notices).
type liquid struct {
	tint        mygostyle.Color
	interactive bool
	grow, hover float32
	rev         int // Track glassRev so a settings change repaints the material.
	role        glassRole
	reflect     *glassReflectParams // Component Lab per-element reflection override.
	ground      mygostyle.Color     // The opaque color under the element, when known (see onFlat).
	dye         bool                // The tint colors the glass itself (see readFace).
	calm        *ui.Memo[bool]      // While true, an interactive element does not answer the pointer, as an open field.
	form        bool                // A large form panel, which covers more of what its glass shows by formVeil.
}

// AttachMaterial gives each interactive glass element its own hover and press tweens.
func (g liquid) AttachMaterial(el ui.Element) ui.Material {
	g.rev = glassRev
	if !g.interactive {
		return g
	}
	return &liquidTouch{liquid: g, el: el}
}

type liquidTouch struct {
	liquid
	press, over tween
	el          ui.Element
	hovered     bool
}

func (g *liquidTouch) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	press, over := float32(0), float32(0)
	calm := g.calm != nil && g.calm.Peek()
	if p.Pressed() && !calm {
		press = 1
	}
	if p.Hovered() && !calm {
		over = 1
	}
	now, jump := p.Now(), kitPainterPrefs(p).ReduceMotion
	if on := over > 0 && !jump; on != g.hovered {
		g.hovered = on
		if bp := buttonPresses[g.el]; bp != nil {
			bp.c.Post(func() { bp.hover(on) })
		}
	}
	frame := g.liquid
	frame.grow = g.press.at(press, 150*time.Millisecond, now, jump)
	frame.hover = g.over.at(over, 120*time.Millisecond, now, jump)
	if !jump && !p.Theme().Dark {
		// The light wash darkens a capsule to about the color of the page, which would hide its swelling.
		// Most of it is gone under a resting pointer already, as the button swells there too.
		frame.hover *= 0.3 * (1 - frame.grow)
	}
	if g.press.moving() || g.over.moving() {
		p.RepaintNext()
	}
	frame.PaintMaterial(p, box, radii)
}

// tween uses ui.EaseOut from the value at retargeting to the new target.
type tween struct {
	from, to, v float32
	start       time.Time
	run         bool
	set         bool
}

func (t *tween) at(target float32, d time.Duration, now time.Time, jump bool) float32 {
	if !t.set || jump {
		*t = tween{from: target, to: target, v: target, start: now, set: true}
		return target
	}
	if target != t.to {
		t.from, t.to, t.start, t.run = t.v, target, now, true
	}
	if !t.run {
		return t.v
	}
	k := float32(now.Sub(t.start)) / float32(d)
	if k >= 1 {
		t.v, t.run = t.to, false
		return t.v
	}
	t.v = t.from + (t.to-t.from)*ui.EaseOut(max(k, 0))
	return t.v
}

func (t *tween) moving() bool { return t.run }

func (g liquid) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if box.W <= 0 || box.H <= 0 {
		return
	}
	if g.grow > 0 {
		// Match the measured pressed expansion of MyGo glass on macOS.
		dx, dy := 1.1*g.grow, 0.45*g.grow
		box = ui.Rect{X: box.X - dx, Y: box.Y - dy, W: box.W + 2*dx, H: box.H + 2*dy}
		for i := range radii {
			if radii[i] > 0 {
				radii[i] += dy
			}
		}
	}
	style, prefs := glassStyleNow, kitPainterPrefs(p)
	var veil mygostyle.Color
	if g.form {
		veil = formVeilColor(p.Theme())
	}
	switch {
	case style == glassSolid || prefs.ReduceTransparency || prefs.HighContrast:
		paintSolid(p, box, radii, g.interactive, g.tint, g.hover)
	case style == glassMygo:
		paintStandardGlassSingle(p, box, radii, g.hover, g.tint)
	case g.dye && !p.Accelerated() && !glassShaderOnCPU:
		paintSolid(p, box, radii, g.interactive, g.tint, g.hover) // The cheap glass would wash the color out.
	case !p.Accelerated() && !glassShaderOnCPU:
		if g.ground.A == 255 {
			p.FillRadii(box, radii, g.ground) // An offscreen layer may hold nothing to read.
		}
		paintGlassCheap(p, box, radii, glassLookFor(p.Theme().Dark, style), g.hover, g.tint)
		if veil.A > 0 {
			p.FillRadii(box, radii, veil)
		}
	default:
		// The outer dark line sits 0.5 DIP outside the box; extend the shader area by glassPad.
		area := ui.Rect{X: box.X - glassPad, Y: box.Y - glassPad, W: box.W + 2*glassPad, H: box.H + 2*glassPad}
		shape := ui.Rect{X: glassPad, Y: glassPad, W: box.W, H: box.H}
		paintLiquidGlass(p, area, glassShape{
			platter: shape, radii: radii, platterTint: g.tint, alpha: 1, frost: style == glassFrost,
			role: g.role, styleMix: 1, reflect: g.reflect, ground: g.ground, dye: g.dye, veil: veil,
		}, glassLookFor(p.Theme().Dark, style), g.hover)
	}
}

func (g liquid) String() string {
	s := "liquid"
	if g.tint.A > 0 {
		s += fmt.Sprintf(" tint(#%02x%02x%02x%02x)", g.tint.R, g.tint.G, g.tint.B, g.tint.A)
	}
	if g.interactive {
		s += " interactive"
	}
	return s
}

// compositeOpaque blends a translucent foreground over an opaque base using MyGo raster rounding, preserving alpha 255.
func compositeOpaque(bg, fg mygostyle.Color) mygostyle.Color {
	if fg.A == 0 {
		return bg
	}
	if fg.A == 255 {
		return fg
	}
	out := bg.Mix(fg, float32(fg.A)/255)
	out.A = 255
	return out
}

// solidSurfaceColor blends fillColor, selection tint, and hover wash to yield an opaque panel or button color.
// Panels are one shade lighter than the page, like Home cards. Buttons add segmented-control gray to stand out on either surface.
func solidSurfaceColor(t *ui.Theme, interactive bool, tint mygostyle.Color, hover float32) mygostyle.Color {
	c := homeCardColor(t)
	if interactive {
		c = compositeOpaque(c, fillColor(t))
	}
	if tint.A > 0 {
		c = compositeOpaque(c, tint)
	}
	if hover > 0 {
		c = compositeOpaque(c, surfaceHover(t.Dark).Alpha(min(hover, 1)))
	}
	return c
}

func paintSolid(p *ui.Painter, box ui.Rect, radii [4]float32, interactive bool, tint mygostyle.Color, hover float32) {
	t := p.Theme()
	p.FillRadii(box, radii, solidSurfaceColor(t, interactive, tint, hover))
	if kitPainterPrefs(p).HighContrast {
		p.Border(box, t.Border, 1, max(radii[0], radii[1], radii[2], radii[3]))
	}
}

const glassPad = 1

// Test switch: off-GPU shader interpretation is per pixel and slow, so normal rendering uses the faster fallback.
var glassShaderOnCPU = false

// Test switch: on CPU, shade only the assertion's sample area while capturing and blurring the full backdrop;
// sampled pixels remain bit-for-bit identical to a full render, without interpreting the shader for unread pixels.
var glassTestClips []ui.Rect

func drawGlassShaderClipped(p *ui.Painter, sh *shader.Shader, drawArea ui.Rect, opts shader.Options, bound ui.Rect) {
	if len(glassTestClips) == 1 {
		c := glassTestClips[0]
		x0, y0 := max(c.X, bound.X), max(c.Y, bound.Y)
		x1, y1 := min(c.X+c.W, bound.X+bound.W), min(c.Y+c.H, bound.Y+bound.H)
		if x1 <= x0 || y1 <= y0 {
			return
		}
		p.Clip(ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, 0, func() {
			sh.Draw(p, drawArea, opts)
		})
		return
	}
	var path ui.Path
	any := false
	for _, c := range glassTestClips {
		x0, y0 := max(c.X, bound.X), max(c.Y, bound.Y)
		x1, y1 := min(c.X+c.W, bound.X+bound.W), min(c.Y+c.H, bound.Y+bound.H)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		path.MoveTo(x0, y0).LineTo(x1, y0).LineTo(x1, y1).LineTo(x0, y1).Close()
		any = true
	}
	if !any {
		return
	}
	p.ClipPath(&path, func() {
		sh.Draw(p, drawArea, opts)
	})
}

// surfaceHover is the shared hover wash for list rows, sidebar items, and glass capsules: darken in light mode, lighten in dark mode.
func surfaceHover(dark bool) mygostyle.Color {
	if dark {
		return mygostyle.RGBA(255, 255, 255, 0.08)
	}
	return mygostyle.RGBA(0, 0, 0, 0.055)
}

// glassStateTint layers selection gray at 0.88, then glassHoverWash.
// Hover is about one-third as strong as selection so the two remain distinct. Brightness adjustments on white glass would just clip.
// During morphs the drop uses the button's hover amount, keeping them in sync.
func glassStateTint(dark bool, tint mygostyle.Color, hover float32) mygostyle.Color {
	out := tint.Alpha(0.88)
	if hover <= 0 {
		return out
	}
	return overStraight(glassHoverWash(dark).Alpha(min(hover, 1)), out)
}

// glassHoverWash lightens dark glass like surfaceHover. Applying the normal light-mode wash to white glass
// would match the #efefef canvas and erase the outline. Instead darken it by 3.5% and use a twice-as-strong outer dark line.
func glassHoverWash(dark bool) mygostyle.Color {
	if dark {
		return surfaceHover(true)
	}
	return mygostyle.RGBA(0, 0, 0, 0.035)
}

// overStraight composites top over a possibly translucent bottom using straight alpha.
func overStraight(top, bottom mygostyle.Color) mygostyle.Color {
	ta, ba := float32(top.A)/255, float32(bottom.A)/255
	a := ta + ba*(1-ta)
	if a <= 0 {
		return mygostyle.Color{}
	}
	ch := func(t, b uint8) uint8 {
		return uint8((float32(t)*ta+float32(b)*ba*(1-ta))/a + 0.5)
	}
	return mygostyle.RGBA(ch(top.R, bottom.R), ch(top.G, bottom.G), ch(top.B, bottom.B), a)
}

// standardTintRGBA matches selection gray in MyGo glass.Glass. Hover deepens the tint by 10% without a surfaceHover overlay.
func standardTintRGBA(p *ui.Painter, c mygostyle.Color, hover float32) [4]float32 {
	if c.A == 0 {
		return [4]float32{}
	}
	out, _ := p.EffectColor(c)
	out[3] = min(out[3]*0.88*(1+0.1*hover), 1)
	return out
}

// glassTintRGBA returns straight RGBA from glassStateTint for the liquid and frosted shaders and the non-GPU fallback.
func glassTintRGBA(p *ui.Painter, c mygostyle.Color, hover float32) [4]float32 {
	st := glassStateTint(p.Theme().Dark, c, hover)
	if st.A == 0 {
		return [4]float32{}
	}
	out, _ := p.EffectColor(st)
	return out
}

// The no-GPU fallback draws with MyGo's native Go glass effect. Without backdrop sampling, it uses Dense and omits dispersion.
func paintGlassCheap(p *ui.Painter, box ui.Rect, radii [4]float32, l glassLook, hover float32, on mygostyle.Color) {
	bri := l.Bri + 0.02*hover
	rim := l.rimFor(min(box.W, box.H))
	// Composite the base color at a1 and selection gray at a2 into one premultiplied tint.
	a1 := l.Dense
	tint := [4]float32{l.Tint * a1, l.Tint * a1, l.Tint * a1, a1}
	if c := glassTintRGBA(p, on, hover); c[3] > 0 {
		a2 := c[3]
		for i := range 3 {
			tint[i] = tint[i]*(1-a2) + c[i]*a2
		}
		tint[3] = 1 - (1-a1)*(1-a2)
	}
	if tint[3] > 0 {
		for i := range 3 {
			tint[i] /= tint[3]
		}
	}
	s := p.Scale()
	// For glass.Effect, CSS brightness(b) saturate(s) maps to low=0, high=b, sat=s.
	p.Effect(glass.Effect, box, radii, l.Blur*s, [5][4]float32{
		{rim * s, l.Edge * rim * s, min(l.Hair*(1+0.5*hover), 1), 1},
		tint,
		{0, bri, 1, l.Sat},
		{-0.7071, -0.7071},
		tint,
	})
}

// Glass settings. Lengths are in DIP.
type glassTuning struct {
	Tint       float32 `json:"tint"`
	Thin       float32 `json:"thin"`
	Dense      float32 `json:"dense"`
	Blur       float32 `json:"blur"`
	Sat        float32 `json:"sat"`
	Bri        float32 `json:"bri"`
	Rim        float32 `json:"rim"`        // Refraction band limit; small elements narrow it to at most the short side divided by 3.5.
	Edge       float32 `json:"edge"`       // Rim sampling offset as a multiple of the refraction band width.
	Dispersion float32 `json:"dispersion"` // Refraction offset of red and blue relative to green.
	Hair       float32 `json:"hair"`
}

// The lumno-derived presets use denser base tint to keep text and button outlines clear.
// In dark mode Thin (0.8) intentionally exceeds Dense (0.68) so buttons do not disappear into very dark backgrounds.
func glassDefaults(dark bool) glassTuning {
	if dark {
		return glassTuning{Tint: 0.12, Thin: 0.8, Dense: 0.68, Blur: 2, Sat: 1.6, Bri: 1, Rim: 30, Edge: 1.3, Dispersion: 0.03, Hair: 0.1}
	}
	return glassTuning{Tint: 1, Thin: 0.5, Dense: 0.8, Blur: 2, Sat: 1.6, Bri: 1.06, Rim: 30, Edge: 1.3, Dispersion: 0.03, Hair: 0.11}
}

// Frost ignores the user's optical settings: only stronger blur and base tint, with no refraction, dispersion, or inner hairline.
// Liquid glass uses refraction and hairlines to define its outline on dark backgrounds. Frost lacks those and uses a brighter tint.
func frostTuning(dark bool) glassTuning {
	v := glassDefaults(dark)
	v.Rim, v.Edge, v.Dispersion, v.Hair = 0, 0, 0, 0
	v.Sat, v.Bri, v.Blur = 1.2, 1, 12
	if dark {
		// The no-GPU fallback cannot adapt tint to the backdrop; Dense must preserve 4.5:1 contrast for light text over white.
		v.Tint, v.Dense = 0.2, 0.72
	}
	return v
}

// Material choices for navigation and overlays, in the same order as glassStyles.
type glassStyle uint8

const (
	glassRegular glassStyle = iota
	glassFrost
	glassSolid

	// The old renderer is only an optics reference, not a setting or selectable material.
	glassLiquid
	glassMygo
)

// Increment glassRev to repaint materials even when the elements are not rebuilt.
var (
	glassStyleNow glassStyle
	glassRev      int
)

func setGlassStyle(s glassStyle) {
	glassStyleNow = s
	glassRev++
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

type glassLook struct {
	glassTuning
	outline float32
	ink     [3]float32 // Fixed text RGB used to calculate the 4.5:1 contrast floor for the base tint.
}

func glassLookFor(dark bool, s glassStyle) glassLook {
	v := glassDefaults(dark)
	if s == glassFrost {
		v = frostTuning(dark)
	}
	if dark {
		return glassLook{v, 0.28, [3]float32{245, 245, 247}}
	}
	return glassLook{v, 0.12, [3]float32{29, 29, 31}}
}

// The band follows lumno's lens.js. Below lensMin the short side has no flat center, so refraction curvature is disabled.
const (
	lensRimShare = 3.5
	lensMin      = 32
)

func (l glassLook) rimFor(side float32) float32 {
	if side < lensMin {
		return 0
	}
	return min(l.Rim, side/lensRimShare)
}

type glassShape struct {
	lensZoom      float32
	platter       ui.Rect
	radii         [4]float32 // Top left, top right, bottom right, bottom left.
	drop          ui.Rect
	dropRadius    float32
	merge         float32
	platterTint   mygostyle.Color
	dropTint      mygostyle.Color
	styleMix      float32
	alpha         float32
	frost         bool
	role          glassRole
	externalGlass bool
	reflect       *glassReflectParams
	ground        mygostyle.Color // Paint over this color instead of reading the backdrop. Regular glass only.
	lens          bool            // A slider or tab lens, which has no lit edge.
	dye           bool            // The platter's tint colors the glass itself.
	bare          bool            // Leave out the reflection of what lies beside the shape.
	veil          mygostyle.Color // Covers the panel by its alpha, under the rim light. Zero for all but form panels.
}

func paintLiquidGlass(p *ui.Painter, area ui.Rect, sh glassShape, l glassLook, hover float32) {
	alpha := min(max(sh.alpha, 0), 1)
	if area.W <= 0 || area.H <= 0 || sh.platter.W <= 0 || sh.platter.H <= 0 || alpha <= 0.001 {
		return
	}
	prefs := kitPainterPrefs(p)
	sample := glassSampleRect(sh.platter, sh.drop)
	hasDrop := sh.drop.W > 0 && sh.drop.H > 0
	plHover := hover
	if hasDrop {
		plHover = 0
	}
	plTint := glassTintRGBA(p, sh.platterTint, plHover)
	var drTint [4]float32
	if hasDrop {
		drTint = glassTintRGBA(p, sh.dropTint, hover)
	}
	// The optics Lab reflection settings only apply to the original sampling model.
	if glassStyleNow == glassRegular && !prefs.HighContrast && glassReflectLab == nil && sh.reflect == nil {
		paintRegularGlass(p, area, sh, sample, plTint, drTint, alpha)
		return
	}
	hairK := 1 + 0.5*hover
	bri := l.Bri + 0.02*hover
	hair := l.Hair
	if prefs.HighContrast {
		hair = min(hair+0.3, 1)
	}
	short := min(sample.W, sample.H)
	rim := l.rimFor(short)
	ref := resolveReflect(activeGlassReflect(sh.reflect, sh.role == glassAmbient, p.Theme().Dark), short, sh.frost)
	ink := inkTarget(l.ink)
	if !p.Theme().Dark {
		l.outline *= 1 + hover
	}

	// Reflection reads beyond the outline. Enlarge MyGo's shader area for capture, then clip drawing to the glass rectangle.
	// No fragments run in the extra margin. Refraction coordinates move with the shape and read the same backdrop as before.
	drawArea := area
	shLocal := sh
	sampleLocal := sample
	if m := ref.captureMargin; m > 0 {
		drawArea = ui.Rect{X: area.X - m, Y: area.Y - m, W: area.W + 2*m, H: area.H + 2*m}
		shLocal.platter.X += m
		shLocal.platter.Y += m
		if hasDrop {
			shLocal.drop.X += m
			shLocal.drop.Y += m
		}
		sampleLocal.X += m
		sampleLocal.Y += m
	}

	v := glassValuesPool.Get().(*shader.Values)
	fillLiquidGlassValues(v, shLocal, l, sampleLocal, rim, hair, hairK, bri, ink, plTint, drTint, alpha, ref)
	opts := shader.Options{
		Values:       v,
		BackdropBlur: l.Blur,
	}
	if len(glassTestClips) > 0 {
		drawClip := drawArea
		if ref.captureMargin > 0 {
			drawClip = area
		}
		drawGlassShaderClipped(p, glassShader, drawArea, opts, drawClip)
	} else if ref.captureMargin > 0 {
		p.Clip(area, 0, func() {
			glassShader.Draw(p, drawArea, opts)
		})
	} else {
		glassShader.Draw(p, drawArea, opts)
	}
	glassValuesPool.Put(v)
}

// glassSampleRect bounds both shapes for adaptive tint: it follows the button initially and reduces to the panel once the drop is inside it.
func glassSampleRect(platter, drop ui.Rect) ui.Rect {
	if drop.W <= 0 || drop.H <= 0 {
		return platter
	}
	x0, y0 := min(platter.X, drop.X), min(platter.Y, drop.Y)
	x1, y1 := max(platter.X+platter.W, drop.X+drop.W), max(platter.Y+platter.H, drop.Y+drop.H)
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func fillLiquidGlassValues(v *shader.Values, sh glassShape, l glassLook, sample ui.Rect, rim, hair, hairK, bri float32, ink [2]float32, plTint, drTint [4]float32, alpha float32, ref resolvedReflect) {
	v.Vec4(uGlassPlatter, sh.platter.X, sh.platter.Y, sh.platter.W, sh.platter.H).
		Vec4(uGlassPlatterRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
		Vec4(uGlassDrop, sh.drop.X, sh.drop.Y, sh.drop.W, sh.drop.H).
		Float(uGlassDropRadius, sh.dropRadius).
		Float(uGlassMerge, sh.merge).
		Vec4(uGlassSample, sample.X, sample.Y, sample.W, sample.H).
		Float(uGlassRim, rim).
		Float(uGlassShift, l.Edge*rim).
		Float(uGlassDispersion, l.Dispersion).
		Vec3(uGlassTone, l.Sat, 1, bri).
		Vec3(uGlassTint, l.Tint, l.Tint, l.Tint).
		Float(uGlassTintLevel, l.Tint).
		Vec2(uGlassDensity, l.Thin, l.Dense).
		Vec2(uGlassInk, ink[0], ink[1]).
		Vec2(uGlassLines, min(hair*hairK, 1), l.outline).
		Vec4(uGlassPlatterTint, plTint[0], plTint[1], plTint[2], plTint[3]).
		Vec4(uGlassDropTint, drTint[0], drTint[1], drTint[2], drTint[3]).
		Float(uGlassStyleMix, min(max(sh.styleMix, 0), 1)).
		Float(uGlassAlpha, alpha).
		Bool(uGlassFrostMode, sh.frost).
		Vec4(uGlassReflectGeom, ref.geom[0], ref.geom[1], ref.geom[2], ref.geom[3]).
		Vec4(uGlassReflectGain, ref.gain[0], ref.gain[1], ref.gain[2], ref.gain[3])
	veil := straightRGBA(sh.veil)
	v.Vec4(uGlassVeil, veil[0], veil[1], veil[2], veil[3])
}

// straightRGBA is a color as a shader takes it, without premultiplying.
func straightRGBA(c mygostyle.Color) [4]float32 {
	return [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, float32(c.A) / 255}
}

// Compute the target gray for 4.5:1 contrast. Return the gray threshold and whether the text is light.
func inkTarget(ink [3]float32) [2]float32 {
	channel := func(v float32) float64 {
		c := float64(v) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	lk := 0.2126*channel(ink[0]) + 0.7152*channel(ink[1]) + 0.0722*channel(ink[2])
	light := lk > 0.5
	var lg float64
	if light {
		lg = (lk+0.05)/4.5 - 0.05
	} else {
		lg = 4.5*(lk+0.05) - 0.05
	}
	lg = min(max(lg, 0), 1)
	g := lg * 12.92
	if lg > 0.0031308 {
		g = 1.055*math.Pow(lg, 1/2.4) - 0.055
	}
	if light {
		return [2]float32{float32(g), 1}
	}
	return [2]float32{float32(g), 0}
}

const glassFieldSource = `
func cornerRadius(q vec2, r vec4) float {
	if q.x < 0.0 {
		if q.y < 0.0 {
			return r.x
		}
		return r.w
	}
	if q.y < 0.0 {
		return r.y
	}
	return r.z
}

// sdBoxGrad 返回 vec3(有向距离, 外法线x, 外法线y)，解析求导消除有限差分噪点与多点采样。
func sdBoxGrad(p vec2, r vec4, rad float) vec3 {
	h := r.zw * 0.5
	rd := min(rad, min(h.x, h.y))
	rel := p - r.xy - h
	sx := 1.0
	if rel.x < 0.0 {
		sx = -1.0
	}
	sy := 1.0
	if rel.y < 0.0 {
		sy = -1.0
	}
	q := abs(rel) - (h - vec2(rd, rd))
	m := max(q, vec2(0.0, 0.0))
	outside := length(m)
	dist := outside + min(max(q.x, q.y), 0.0) - rd
	nx := 0.0
	ny := 0.0
	if outside > 0.00001 {
		nx = sx * m.x / outside
		ny = sy * m.y / outside
	} else if q.x > q.y {
		nx = sx
	} else if q.y > q.x {
		ny = sy
	} else {
		nx = sx * 0.70710678
		ny = sy * 0.70710678
	}
	return vec3(dist, nx, ny)
}

func hasDrop() bool {
	return Drop.z > 0.0 && Drop.w > 0.0
}

// neckNormLen 是液桥混合法线的除数（Sessile 的 NORMAL_FLOOR）：颈部两侧法线相对、混合后几乎抵消，
// 直接归一化会让方向在鞍点翻转成一道接缝；长度不足 0.25 时不再放大，折射随之平滑减弱到 0。
func neckNormLen(n vec2) float {
	return max(length(n), 0.25)
}

// fieldInfo 返回 vec4(距离, 解析梯度x, 解析梯度y, smin混合权重h)。
func fieldInfo(p vec2) vec4 {
	a := sdBoxGrad(p, Platter, cornerRadius(p-Platter.xy-Platter.zw*0.5, PlatterRadii))
	if !hasDrop() {
		return vec4(a.x, a.y, a.z, 1.0)
	}
	b := sdBoxGrad(p, Drop, DropRadius)
	if Merge <= 0.001 {
		if a.x <= b.x {
			return vec4(a.x, a.y, a.z, 1.0)
		}
		return vec4(b.x, b.y, b.z, 0.0)
	}
	h := clamp(0.5+0.5*(b.x-a.x)/Merge, 0.0, 1.0)
	d := mix(b.x, a.x, h) - Merge*h*(1.0-h)
	n := mix(b.yz, a.yz, h)
	return vec4(d, n.x, n.y, h)
}
`

var glassShader = shader.MustCompile(`package main

var Platter vec4
var PlatterRadii vec4
var Drop vec4
var DropRadius float
var Merge float
var Sample vec4
var Rim float
var Shift float
var Dispersion float
var Tone vec3
var Tint vec3
var TintLevel float
var Density vec2
var Ink vec2
var Lines vec2
var PlatterTint vec4
var DropTint vec4
var StyleMix float
var Alpha float
var FrostMode bool
var ReflectGeom vec4
var ReflectGain vec4
var Veil vec4

` + glassFieldSource + `
// snellLens 是深度 d（0 外沿到 1 带的内沿）处的弯折量，外沿为 1：与 mygo plugins/glass 的 lens 同一条曲线
// （squircle 截面斜率、折射率 1.5 的斯涅尔偏折角，按外沿归一化），无 GPU 时 glass.Effect 画的也是它。
// 弯折集中在最外沿，外侧一窄条把内侧镜像进来，同 AppKit。
func snellLens(d float) float {
	if d >= 1.0 {
		return 0.0
	}
	u := 1.0 - max(d, 0.0)
	v := max(1.0-u*u*u*u, 0.0)
	a := sqrt(v * sqrt(v))
	b := u * u * u
	n := sqrt(a*a + b*b)
	s := b / n
	c := a / n
	st := s / 1.5
	ct := sqrt(max(1.0-st*st, 0.0))
	return (s*ct - c*st) / (c*ct + s*st) / 1.1180340
}

// 圆角折射照 lumno 的 lens.js：透镜带里的等深线是外轮廓往里收的圆角，深度 d（0 外沿到 1 带的内沿）处
// 圆角半径 contourR。圆角比边宽小时，往里的等深线圆角不是缩没了（那样在对角线上弯折方向会突然转 90°，
// 色散一照就是一道缝），而是放大到跟边宽一样圆，弯折转过拐角才是平滑的。
func contourR(d float, r float, b float) float {
	if r >= b {
		return r - d*b
	}
	return (1.0 - d) * (r + (b-r)*d*(2.0-d))
}

// 判断拐角局部坐标 (x,y) 是否在深度 d 的等深线内
func within(x float, y float, d float, r float, b float) bool {
	inset := d * b
	if x < inset || y < inset {
		return false
	}
	cr := contourR(d, r, b)
	cn := inset + cr
	if x >= cn || y >= cn {
		return true
	}
	return (cn-x)*(cn-x)+(cn-y)*(cn-y) <= cr*cr
}

// 返回 (bend.xy, strength)
func cornerBend(x float, y float, r float, b float) vec3 {
	if within(x, y, 1.0, r, b) {
		return vec3(0.0, 0.0, 0.0)
	}
	depth := 0.0
	if within(x, y, 0.0, r, b) {
		// 14 次二分精度已小于 1 像素
		lo := 0.0
		hi := 1.0
		for i := 0; i < 14; i++ {
			mid := (lo + hi) * 0.5
			if within(x, y, mid, r, b) {
				lo = mid
			} else {
				hi = mid
			}
		}
		depth = lo
	}
	s := snellLens(depth)
	cr := contourR(depth, r, b)
	cn := depth*b + cr
	if x < cn && y < cn && cr > 0.0 {
		v := vec2(cn-x, cn-y)
		l := length(v)
		if l > 0.0 {
			return vec3(v/l*s, s)
		}
	}
	if x < y {
		return vec3(s, 0.0, s)
	}
	return vec3(0.0, s, s)
}

func rectBend(p vec2, r vec4, rad float) vec2 {
	half := r.zw * 0.5
	q := p - r.xy - half
	sx := 1.0
	if q.x < 0.0 {
		sx = -1.0
	}
	sy := 1.0
	if q.y < 0.0 {
		sy = -1.0
	}
	rd := min(rad, min(half.x, half.y))
	b := min(Rim, min(half.x, half.y))
	local := max(half-abs(q), vec2(0.0, 0.0))
	bend := cornerBend(local.x, local.y, rd, b)
	return -vec2(sx, sy) * bend.xy * Shift
}

// 纯块区用精确 cornerBend，液桥颈部随 wNeck 平滑过渡到解析 smin 梯度折射，消除接缝。
func lensAt(p vec2, info vec4) vec2 {
	if Rim <= 0.0 {
		return vec2(0.0, 0.0)
	}
	if !hasDrop() || Merge <= 0.001 {
		if info.w >= 0.5 {
			return rectBend(p, Platter, cornerRadius(p-Platter.xy-Platter.zw*0.5, PlatterRadii))
		}
		return rectBend(p, Drop, DropRadius)
	}
	h := info.w
	wNeck := smoothstep(0.0, 1.0, 4.0*h*(1.0-h))
	pureBend := vec2(0.0, 0.0)
	if wNeck < 0.9999 {
		if h >= 0.5 {
			pureBend = rectBend(p, Platter, cornerRadius(p-Platter.xy-Platter.zw*0.5, PlatterRadii))
		} else {
			pureBend = rectBend(p, Drop, DropRadius)
		}
	}
	gradBend := vec2(0.0, 0.0)
	t := max(-info.x, 0.0)
	if wNeck > 0.0001 && t < Rim {
		gradBend = -info.yz / neckNormLen(info.yz) * Shift * snellLens(t/Rim)
	}
	return mix(pureBend, gradBend, wNeck)
}

func luma(c vec3) float {
	return dot(c, vec3(0.299, 0.587, 0.114))
}

func chroma(c vec3) float {
	return max(c.r, max(c.g, c.b)) - min(c.r, min(c.g, c.b))
}

func sampleBg(p vec2) vec3 {
	b := backdropSample(p)
	return b.rgb + Tint*(1.0-b.a)
}

// 采样背后 5×3 点并剔除最暗/最亮各两点求截尾均值（lumno adapt.js），返回 (density, keep, need)。
// 结果对整块玻璃是常量却逐像素算，每点只采一次：每点四角平均（60 次）占液态玻璃约六成 GPU 开销，
// 截尾均值已能挡住个别封面细节。
func adapt() vec3 {
	sum := vec3(0.0, 0.0, 0.0)
	lo0 := vec4(0.0, 0.0, 0.0, 2.0)
	lo1 := vec4(0.0, 0.0, 0.0, 2.0)
	hi0 := vec4(0.0, 0.0, 0.0, -1.0)
	hi1 := vec4(0.0, 0.0, 0.0, -1.0)
	for j := 0; j < 3; j++ {
		for i := 0; i < 5; i++ {
			at := Sample.xy + Sample.zw*vec2(0.18+0.16*float(i), 0.24+0.26*float(j))
			c := sampleBg(at)
			v := vec4(c, luma(c))
			sum += c
			if v.w < lo0.w {
				lo1 = lo0
				lo0 = v
			} else if v.w < lo1.w {
				lo1 = v
			}
			if v.w > hi0.w {
				hi1 = hi0
				hi0 = v
			} else if v.w > hi1.w {
				hi1 = v
			}
		}
	}
	mean := (sum - lo0.rgb - lo1.rgb - hi0.rgb - hi1.rgb) / 11.0
	l := luma(mean)
	texture := hi0.w - lo0.w
	c := chroma(mean)
	near := 0.0
	if Ink.y > 0.5 {
		near = smoothstep(0.0, 1.0, (l-0.12)/0.4)
	} else {
		near = smoothstep(0.0, 1.0, (0.8-l)/0.35)
	}
	density := clamp(near*0.55+texture*0.7+c*0.3, 0.0, 1.0)
	keep := clamp(1.0-c*0.75, 0.45, 1.0)
	// 按最坏极值（浅色字取最亮处、深色字取最暗处）求满足 4.5:1 所需的最小底色混入度
	spread := texture * 0.5
	need := 0.0
	if Ink.y > 0.5 {
		b := min(1.0, l+spread)
		if b > Ink.x {
			need = 0.9
			if TintLevel < Ink.x {
				need = min((b-Ink.x)/(b-TintLevel), 0.9)
			}
		}
	} else {
		b := max(0.0, l-spread)
		if b < Ink.x {
			need = 0.9
			if TintLevel > Ink.x {
				need = min((Ink.x-b)/(TintLevel-b), 0.9)
			}
		}
	}
	return vec3(density, keep, need)
}

func saturateBy(c vec3, s float) vec3 {
	l := dot(c, vec3(0.213, 0.715, 0.072))
	return clamp(vec3(l)+(c-vec3(l))*s, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
}

func tone(c vec3, keep float) vec3 {
	c = saturateBy(c, Tone.x)
	c = clamp((c-vec3(0.5))*Tone.y+vec3(0.5), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
	c = clamp(c*Tone.z, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
	return saturateBy(c, keep)
}

// sampleEnvRow 沿边缘切向 tg 取 7 点高斯（σ = 1.5h），给反射层的外采与内采用；折射段不用它。
// 背景纹理本身只有玻璃的那点模糊，点距大了会把封面边缘采成台阶：调用方让两环错开半个点距（phase），
// 一道硬边被拆成十几个小台阶，每级不到一个色阶。
func sampleEnvRow(p vec2, tg vec2, h float, phase float) vec3 {
	if h <= 0.05 {
		return sampleBg(p)
	}
	c := sampleBg(p+tg*(phase*h)) * 0.271
	c += (sampleBg(p+tg*((phase+1.0)*h)) + sampleBg(p+tg*((phase-1.0)*h))) * 0.217
	c += (sampleBg(p+tg*((phase+2.0)*h)) + sampleBg(p+tg*((phase-2.0)*h))) * 0.111
	c += (sampleBg(p+tg*((phase+3.0)*h)) + sampleBg(p+tg*((phase-3.0)*h))) * 0.037
	return c
}

// smoothBoxNormal 计算 C∞ 连续的外法线：用 softplus 替代 sdBoxGrad 的硬分支，
// 即使折射/反射带宽大于圆角半径，在 45° 对角线上也彻底没有法线 90° 跳变与拐角折痕。
func smoothBoxNormal(p vec2, r vec4, rad float, band float) vec2 {
	h := r.zw * 0.5
	rd := min(max(rad, band*0.9), min(h.x, h.y))
	rel := p - r.xy - h
	sx := 1.0
	if rel.x < 0.0 {
		sx = -1.0
	}
	sy := 1.0
	if rel.y < 0.0 {
		sy = -1.0
	}
	q := abs(rel) - (h - vec2(rd, rd))
	k := max(rd*0.5, 8.0)
	mx := 0.5 * (q.x + sqrt(q.x*q.x+k*k))
	my := 0.5 * (q.y + sqrt(q.y*q.y+k*k))
	v := vec2(sx*max(mx, 0.0001), sy*max(my, 0.0001))
	return v / max(length(v), 0.0001)
}

// smoothBoxDepth 返回 C1 连续的内部深度 t >= 0：在圆角外沿精确等于 0，
// 超过圆角半径后以调和均值 a*b/sqrt(a²+b²) 替换硬 min(a,b)，彻底消除超过圆角深度时的 45° V 形折脊。
func smoothBoxDepth(p vec2, r vec4, rad float) float {
	h := r.zw * 0.5
	rd := min(rad, min(h.x, h.y))
	rel := p - r.xy - h
	local := max(h-abs(rel), vec2(0.0, 0.0))
	a := local.x - rd
	b := local.y - rd
	if a > 0.0 && b > 0.0 {
		return rd + (a*b)/sqrt(a*a+b*b)
	}
	q := vec2(max(-a, 0.0), max(-b, 0.0))
	return max(rd-length(q), 0.0)
}

func smoothFieldNormal(p vec2, info vec4, band float) vec2 {
	plRad := cornerRadius(p-Platter.xy-Platter.zw*0.5, PlatterRadii)
	na := smoothBoxNormal(p, Platter, plRad, band)
	if !hasDrop() {
		return na
	}
	nb := smoothBoxNormal(p, Drop, DropRadius, band)
	if Merge <= 0.001 {
		if info.w >= 0.5 {
			return na
		}
		return nb
	}
	n := mix(nb, na, info.w)
	return n / neckNormLen(n)
}

func smoothFieldDepth(p vec2, info vec4) float {
	if hasDrop() && Merge > 0.001 {
		// 融合液桥过渡态以 SDF 连续深度为主，与纯块边界保持平滑
		plRad := cornerRadius(p-Platter.xy-Platter.zw*0.5, PlatterRadii)
		ta := smoothBoxDepth(p, Platter, plRad)
		tb := smoothBoxDepth(p, Drop, DropRadius)
		pureT := tb
		if info.w >= 0.5 {
			pureT = ta
		}
		wNeck := smoothstep(0.0, 1.0, 4.0*info.w*(1.0-info.w))
		return mix(pureT, max(-info.x, 0.0), wNeck)
	}
	if hasDrop() && info.w < 0.5 {
		return smoothBoxDepth(p, Drop, DropRadius)
	}
	plRad := cornerRadius(p-Platter.xy-Platter.zw*0.5, PlatterRadii)
	return smoothBoxDepth(p, Platter, plRad)
}

// envReflect 是叠加在折射底色 c 上的外部环境溢光：轮廓外近 / 远两环沿切向宽模糊采样（seen）与轮廓内参考
// （under）的差分，按色相为主、亮度为辅加到 c 上，从外沿向内缓慢衰减。它只读背景、只改 c，不碰折射段的
// 采样位置、位移、模糊和色散；均匀背景下 seen == under，像素不变。
// 克制取向（对照 macOS 26 的侧栏）：不画导光亮边，比底色暗的环境不压暗深色玻璃；差分在 sRGB 里做，
// 强度直接对应外沿加上的色阶。法线与深度用 C∞ 平滑版，晕染带宽过圆角时拐角也没有折痕。
func envReflect(c vec3, pos vec2, info vec4) vec3 {
	strength := ReflectGain.x
	band := ReflectGeom.z
	if strength <= 0.0001 {
		return c
	}
	tEff := smoothFieldDepth(pos, info)
	if tEff >= band {
		return c
	}
	n := smoothFieldNormal(pos, info, band)
	edgePos := pos + n*tEff
	out := ReflectGeom.x
	blur := ReflectGain.w
	pNear := edgePos + n*(out*0.6)
	pFar := edgePos + n*(out*1.3)
	wn := 0.5
	wf := 0.5
	if ReflectGain.z > 0.5 {
		// 外采落到窗口外时按捕获纹理的透明度减弱，贴窗边不出现夹紧条纹
		wn *= backdropAt(pNear).a
		wf *= backdropAt(pFar).a
	}
	wSum := wn + wf
	if wSum <= 0.001 {
		return c
	}
	tg := vec2(-n.y, n.x)
	h := blur / 3.0
	seen := (sampleEnvRow(pNear, tg, h, -0.25)*wn + sampleEnvRow(pFar, tg, h, 0.25)*wf) / wSum
	pu := edgePos - n*ReflectGeom.y
	under := sampleBg(pu)*0.5 + (sampleBg(pu+tg*h)+sampleBg(pu-tg*h))*0.25
	delta := (seen - under) * wSum
	// 细微色差（捕获噪声、中性描边）不响应
	mask := smoothstep(0.004, 0.03, length(delta))
	if mask <= 0.0 {
		return c
	}
	dl := dot(delta, vec3(0.2126, 0.7152, 0.0722))
	lum := max(dl, 0.0)
	if Ink.y <= 0.5 {
		// 浅色玻璃上深色封面只留一点阴影，避免灰脏
		lum += min(dl, 0.0) * 0.3
	}
	spill := (delta-vec3(dl))*ReflectGain.y + vec3(lum)
	w := pow(1.0-tEff/band, ReflectGeom.w)
	return clamp(c+spill*(strength*w*mask), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
}

func Fragment(dst vec4, pos vec2) vec4 {
	alpha := clamp(Alpha, 0.0, 1.0)
	if alpha <= 0.001 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	info := fieldInfo(pos)
	d := info.x
	ps := pixelScale()
	a := clamp(0.5-d*ps, 0.0, 1.0)
	ring := clamp(0.5-(d-0.5)*ps, 0.0, 1.0) - a
	if a <= 0.0 {
		return vec4(0.0, 0.0, 0.0, Lines.y*ring*alpha)
	}
	t := max(-d, 0.0)
	ad := adapt()
	var c vec3
	k := vec2(0.0, 0.0)
	if Rim > 0.0 && t < Rim+1.0 {
		k = lensAt(pos, info)
	}
	if k.x != 0.0 || k.y != 0.0 {
		r := sampleBg(pos + k*(1.0+Dispersion)).r
		g := sampleBg(pos + k).g
		b := sampleBg(pos + k*(1.0-Dispersion)).b
		c = vec3(r, g, b)
	} else {
		c = sampleBg(pos)
	}
	c = tone(c, ad.y)
	tintA := min(0.95, max(ad.z, Density.x+(Density.y-Density.x)*ad.x))
	c = mix(c, Tint, tintA)
	if ReflectGeom.z > 0.0 {
		c = envReflect(c, pos, info)
	}
	pt := vec4(PlatterTint.rgb*PlatterTint.a, PlatterTint.a)
	activeTint := pt
	if hasDrop() {
		dt := vec4(DropTint.rgb*DropTint.a, DropTint.a)
		dropEff := mix(dt, pt, clamp(StyleMix, 0.0, 1.0))
		activeTint = mix(dropEff, pt, info.w)
	}
	c = c*(1.0-activeTint.a) + activeTint.rgb
	if Veil.a > 0.0 {
		// A form panel's cover grows with the panel: a button morphing into it keeps its own face.
		k := Veil.a * clamp(StyleMix, 0.0, 1.0)
		if hasDrop() {
			k *= info.w
		}
		c = mix(c, Veil.rgb, k)
	}
	if Lines.x > 0.0 {
		c = mix(c, vec3(1.0, 1.0, 1.0), Lines.x*clamp(0.5-(t-0.5)*ps, 0.0, 1.0))
	}
	return (vec4(c*a, a) + vec4(0.0, 0.0, 0.0, Lines.y*ring)) * alpha
}
`)

var (
	uGlassPlatter      = glassShader.Uniform("Platter")
	uGlassPlatterRadii = glassShader.Uniform("PlatterRadii")
	uGlassDrop         = glassShader.Uniform("Drop")
	uGlassDropRadius   = glassShader.Uniform("DropRadius")
	uGlassMerge        = glassShader.Uniform("Merge")
	uGlassSample       = glassShader.Uniform("Sample")
	uGlassRim          = glassShader.Uniform("Rim")
	uGlassShift        = glassShader.Uniform("Shift")
	uGlassDispersion   = glassShader.Uniform("Dispersion")
	uGlassTone         = glassShader.Uniform("Tone")
	uGlassTint         = glassShader.Uniform("Tint")
	uGlassTintLevel    = glassShader.Uniform("TintLevel")
	uGlassDensity      = glassShader.Uniform("Density")
	uGlassInk          = glassShader.Uniform("Ink")
	uGlassLines        = glassShader.Uniform("Lines")
	uGlassPlatterTint  = glassShader.Uniform("PlatterTint")
	uGlassDropTint     = glassShader.Uniform("DropTint")
	uGlassStyleMix     = glassShader.Uniform("StyleMix")
	uGlassAlpha        = glassShader.Uniform("Alpha")
	uGlassFrostMode    = glassShader.Uniform("FrostMode")
	uGlassReflectGeom  = glassShader.Uniform("ReflectGeom")
	uGlassReflectGain  = glassShader.Uniform("ReflectGain")
	uGlassVeil         = glassShader.Uniform("Veil")

	glassValuesPool = sync.Pool{New: func() any { return glassShader.NewValues() }}
)

// standardMaterial matches MyGo plugins/glass material field for field, with lengths in physical pixels.
type standardMaterial struct {
	blur, bezel, refraction, rim, rimWidth, low, high, curve, saturation float32
}

// standardGlassMaterial matches MyGo plugins/glass paneMaterial(m, s, 0, false, dark) for tone, blur, and rim-light intensity,
// adding hover and high-contrast behavior. MyGo's half-short-side bezel and 1.6× offset refract capsules too strongly.
// Use the default liquid glass band width and peak instead, ignoring user tuning; both materials already share the same curve.
func standardGlassMaterial(m, s, hover float32, highContrast, dark bool) standardMaterial {
	d := glassDefaults(dark)
	bezel := glassLook{glassTuning: d}.rimFor(m)
	mat := standardMaterial{
		bezel:      bezel * s,
		refraction: d.Edge * bezel * s,
		rim:        0.35,
		rimWidth:   1,
	}
	if dark {
		mat.blur = min(max(m*0.035, 1), 10) * s
		mat.low, mat.high, mat.curve, mat.saturation = 0.15, 0.51, 2, 2.2
	} else {
		mat.blur = min(max(m*0.035, 1), 10) * s
		mat.low, mat.high, mat.curve, mat.saturation = 0.541, 1, 1.2, 1
	}
	if highContrast {
		mat.rim = min(mat.rim+0.15, 1)
		mat.rimWidth = max(mat.rimWidth, 1.5)
	}
	if hover > 0 {
		mat.rim = min(mat.rim+0.18*hover, 1)
		mat.low = min(mat.low+0.02*hover, 1)
		mat.high = min(mat.high+0.02*hover, 1)
	}
	return mat
}

// tone matches the shader's glassTone.
func (m standardMaterial) tone(c [3]float32) [3]float32 {
	l := 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
	t := m.low + (m.high-m.low)*(1-float32(math.Pow(float64(max(1-l, 0)), float64(m.curve))))
	k := (m.high - m.low) * m.saturation
	for i := range c {
		c[i] = min(max(t+(c[i]-l)*k, 0), 1)
	}
	return c
}

// encodedGray reduces color to equivalent-luminance sRGB gray using the shader's power-mean approximation (exponent 2.2).
// This weighted norm satisfies the triangle inequality for tint blends, so the contrast floor never asks for too little tint.
func encodedGray(c [3]float32) float32 {
	l := 0.0
	for i, w := range [3]float64{0.2126, 0.7152, 0.0722} {
		l += w * math.Pow(float64(c[i]), 2.2)
	}
	return float32(math.Pow(l, 1/2.2))
}

// standardFloorNeed mirrors shader floorNeed. worst is the tone-mapped backdrop sample with the worst grayscale contrast
// (brightest for light text, darkest for dark text). Return the black or white tint fraction needed for 4.5:1 contrast.
// Blending toward black scales colors uniformly: the brightest reaches the target while hue and local contrast remain. A mid-gray tint would flatten the backdrop.
func standardFloorNeed(ink [2]float32, worst float32) float32 {
	if ink[1] > 0.5 {
		if worst <= ink[0] {
			return 0
		}
		return (worst - ink[0]) / worst
	}
	if worst >= ink[0] {
		return 0
	}
	return (ink[0] - worst) / max(1-worst, 0.001)
}

// standardFloorRefs bounds the worst colors without GPU backdrop sampling, covering the brightest, darkest, and most saturated cases.
var standardFloorRefs = [][3]float32{{0, 0, 0}, {1, 1, 1}, {1, 1, 0}, {0, 1, 1}, {1, 0, 1}, {1, 0, 0}, {0, 1, 0}, {0, 0, 1}}

func standardInk(dark bool) [2]float32 {
	return inkTarget(glassLookFor(dark, glassMygo).ink)
}

// standardEffectParams combines the worst-case contrast floor with the selection tint as one tint for the no-GPU glass.Effect.
func standardEffectParams(p *ui.Painter, mat standardMaterial, tint mygostyle.Color, hover float32) [5][4]float32 {
	ink := standardInk(p.Theme().Dark)
	worst := float32(1)
	if ink[1] > 0.5 {
		worst = 0
	}
	for _, c := range standardFloorRefs {
		g := encodedGray(mat.tone(c))
		if ink[1] > 0.5 {
			worst = max(worst, g)
		} else {
			worst = min(worst, g)
		}
	}
	a1 := standardFloorNeed(ink, worst)
	fl := float32(1)
	if ink[1] > 0.5 {
		fl = 0
	}
	var c, w [4]float32
	if tint.A > 0 {
		c, w = p.EffectColor(tint)
		a := min(0.88*(1+0.1*hover), 1)
		c[3] = min(c[3]*a, 1)
		w[3] = min(w[3]*a, 1)
	}
	under := func(t [4]float32) [4]float32 {
		if a1 <= 0 {
			return t
		}
		a2 := t[3]
		out := [4]float32{0, 0, 0, 1 - (1-a1)*(1-a2)}
		for i := range 3 {
			out[i] = (fl*a1*(1-a2) + t[i]*a2) / out[3]
		}
		return out
	}
	return [5][4]float32{
		{mat.bezel, mat.refraction, mat.rim, mat.rimWidth},
		under(c),
		{mat.low, mat.high, mat.curve, mat.saturation},
		{0, 1},
		under(w),
	}
}

type standardGlassShape struct {
	platter     ui.Rect
	radii       [4]float32
	drop        ui.Rect
	dropRadius  float32
	merge       float32
	platterTint mygostyle.Color
	dropTint    mygostyle.Color
	styleMix    float32
	alpha       float32
	minSide     float32
}

func paintStandardGlassSingle(p *ui.Painter, box ui.Rect, radii [4]float32, hover float32, tint mygostyle.Color) {
	if !p.Accelerated() && !glassShaderOnCPU {
		s := p.Scale()
		mat := standardGlassMaterial(min(box.W, box.H), s, hover, kitPainterPrefs(p).HighContrast, p.Theme().Dark)
		p.Effect(glass.Effect, box, radii, mat.blur, standardEffectParams(p, mat, tint, hover))
		return
	}
	area := ui.Rect{X: box.X - glassPad, Y: box.Y - glassPad, W: box.W + 2*glassPad, H: box.H + 2*glassPad}
	shape := ui.Rect{X: glassPad, Y: glassPad, W: box.W, H: box.H}
	paintStandardGlass(p, area, standardGlassShape{
		platter: shape, radii: radii, platterTint: tint,
		styleMix: 1, alpha: 1, minSide: min(box.W, box.H),
	}, hover)
}

func paintStandardGlass(p *ui.Painter, area ui.Rect, sh standardGlassShape, hover float32) {
	alpha := min(max(sh.alpha, 0), 1)
	if area.W <= 0 || area.H <= 0 || sh.platter.W <= 0 || sh.platter.H <= 0 || alpha <= 0.001 {
		return
	}
	s := p.Scale()
	minSide := sh.minSide
	if minSide <= 0 {
		minSide = min(sh.platter.W, sh.platter.H)
	}
	mat := standardGlassMaterial(minSide, s, hover, kitPainterPrefs(p).HighContrast, p.Theme().Dark)
	hasDrop := sh.drop.W > 0 && sh.drop.H > 0
	plHover := hover
	if hasDrop {
		plHover = 0
	}
	plTint := standardTintRGBA(p, sh.platterTint, plHover)
	drTint := standardTintRGBA(p, sh.dropTint, hover)
	sample := glassSampleRect(sh.platter, sh.drop)
	ink := standardInk(p.Theme().Dark)

	v := standardGlassValuesPool.Get().(*shader.Values)
	v.Vec4(uStdPlatter, sh.platter.X, sh.platter.Y, sh.platter.W, sh.platter.H).
		Vec4(uStdPlatterRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
		Vec4(uStdDrop, sh.drop.X, sh.drop.Y, sh.drop.W, sh.drop.H).
		Float(uStdDropRadius, sh.dropRadius).
		Float(uStdMerge, sh.merge).
		Float(uStdBezel, mat.bezel/s).
		Float(uStdRefraction, mat.refraction/s).
		Float(uStdRim, mat.rim).
		Float(uStdRimWidth, mat.rimWidth/s).
		Float(uStdLow, mat.low).
		Float(uStdHigh, mat.high).
		Float(uStdCurve, mat.curve).
		Float(uStdSaturation, mat.saturation).
		Vec4(uStdSample, sample.X, sample.Y, sample.W, sample.H).
		Vec2(uStdInk, ink[0], ink[1]).
		Vec4(uStdPlatterTint, plTint[0], plTint[1], plTint[2], plTint[3]).
		Vec4(uStdDropTint, drTint[0], drTint[1], drTint[2], drTint[3]).
		Float(uStdStyleMix, min(max(sh.styleMix, 0), 1)).
		Float(uStdAlpha, alpha)
	stdOpts := shader.Options{
		Values:       v,
		BackdropBlur: mat.blur / s,
	}
	if len(glassTestClips) > 0 {
		drawGlassShaderClipped(p, standardGlassShader, area, stdOpts, area)
	} else {
		standardGlassShader.Draw(p, area, stdOpts)
	}
	standardGlassValuesPool.Put(v)
}

var standardGlassShader = shader.MustCompile(`package main

var Platter vec4
var PlatterRadii vec4
var Drop vec4
var DropRadius float
var Merge float
var Bezel float
var Refraction float
var Rim float
var RimWidth float
var Low float
var High float
var Curve float
var Saturation float
var Sample vec4
var Ink vec2
var PlatterTint vec4
var DropTint vec4
var StyleMix float
var Alpha float

func cornerRadius(q vec2, r vec4) float {
	if q.x < 0.0 {
		if q.y < 0.0 {
			return r.x
		}
		return r.w
	}
	if q.y < 0.0 {
		return r.y
	}
	return r.z
}

func sdBox(p vec2, r vec4, rad float) float {
	h := r.zw * 0.5
	rd := min(rad, min(h.x, h.y))
	q := abs(p-r.xy-h) - (h - vec2(rd, rd))
	return length(max(q, vec2(0.0, 0.0))) + min(max(q.x, q.y), 0.0) - rd
}

// glassNormalGrad 使用 1.5 倍圆角半径求平滑法线，与 mygo plugins/glass 的 glassNormal 一致。
func glassNormalGrad(p vec2, r vec4, rad float) vec2 {
	h := r.zw * 0.5
	rd := min(rad*1.5, min(h.x, h.y))
	rel := p - r.xy - h
	sx := 1.0
	if rel.x < 0.0 {
		sx = -1.0
	}
	sy := 1.0
	if rel.y < 0.0 {
		sy = -1.0
	}
	q := abs(rel) - (h - vec2(rd, rd))
	m := max(q, vec2(0.0, 0.0))
	outside := length(m)
	if outside > 0.00001 {
		return vec2(sx*m.x/outside, sy*m.y/outside)
	}
	if q.x > q.y {
		return vec2(sx, 0.0)
	}
	if q.y > q.x {
		return vec2(0.0, sy)
	}
	return vec2(sx*0.70710678, sy*0.70710678)
}

func hasDrop() bool {
	return Drop.z > 0.0 && Drop.w > 0.0
}

// neckNormLen 是液桥混合法线的除数（Sessile 的 NORMAL_FLOOR）：颈部两侧法线相对、混合后几乎抵消，
// 直接归一化会让方向在鞍点翻转成一道接缝；长度不足 0.25 时不再放大，折射随之平滑减弱到 0。
func neckNormLen(n vec2) float {
	return max(length(n), 0.25)
}

// glassLens 精确复刻 plugins/glass 的折射率 1.5 斯涅尔公式。
func glassLens(t float, bezel float) float {
	if bezel <= 0.0 || t >= bezel {
		return 0.0
	}
	u := 1.0 - max(t, 0.0)/bezel
	v := max(1.0-u*u*u*u, 0.0)
	a := sqrt(v * sqrt(v))
	b := u * u * u
	n := sqrt(a*a + b*b)
	if n <= 0.00001 {
		return 0.0
	}
	s := b / n
	c := a / n
	st := s / 1.5
	ct := sqrt(max(1.0-st*st, 0.0))
	return (s*ct - c*st) / (c*ct + s*st) / 1.1180340
}

func glassTone(c vec3) vec3 {
	l := 0.2126*c.r + 0.7152*c.g + 0.0722*c.b
	base := max(1.0-l, 0.0)
	pw := 0.0
	if base > 0.0 {
		pw = pow(base, Curve)
	}
	t := Low + (High-Low)*(1.0-pw)
	k := (High - Low) * Saturation
	return clamp(vec3(t)+(c-vec3(l))*k, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
}

// encodedGray 把颜色折成同亮度的 sRGB 灰度（2.2 次幂均值，同 Go 侧 encodedGray）。
func encodedGray(c vec3) float {
	return pow(dot(pow(c, vec3(2.2)), vec3(0.2126, 0.7152, 0.0722)), 1.0/2.2)
}

func sampleBg(p vec2) vec3 {
	b := backdropSample(p)
	bg := 1.0
	if Ink.y > 0.5 {
		bg = 0.15
	}
	return b.rgb + vec3(bg)*(1.0-b.a)
}

// floorNeed 取背后 5×3 点经色调映射后最坏的一点（浅色字取最亮、深色字取最暗），
// 求为保住 4.5:1 要向黑或白混入的比例（同 Go 侧 standardFloorNeed）；背景不碍事时为 0，玻璃保持 mygo 原样。
func floorNeed() float {
	light := Ink.y > 0.5
	worst := 1.0
	if light {
		worst = 0.0
	}
	for j := 0; j < 3; j++ {
		for i := 0; i < 5; i++ {
			at := Sample.xy + Sample.zw*vec2(0.18+0.16*float(i), 0.24+0.26*float(j))
			g := encodedGray(glassTone(sampleBg(at)))
			if light {
				worst = max(worst, g)
			} else {
				worst = min(worst, g)
			}
		}
	}
	if light {
		if worst <= Ink.x {
			return 0.0
		}
		return (worst - Ink.x) / worst
	}
	if worst >= Ink.x {
		return 0.0
	}
	return (Ink.x - worst) / max(1.0-worst, 0.001)
}

func Fragment(dst vec4, pos vec2) vec4 {
	alpha := clamp(Alpha, 0.0, 1.0)
	if alpha <= 0.001 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	plRad := cornerRadius(pos-Platter.xy-Platter.zw*0.5, PlatterRadii)
	da := sdBox(pos, Platter, plRad)
	d := da
	h := 1.0
	if hasDrop() {
		db := sdBox(pos, Drop, DropRadius)
		if Merge <= 0.001 {
			if db < da {
				d = db
				h = 0.0
			}
		} else {
			h = clamp(0.5+0.5*(db-da)/Merge, 0.0, 1.0)
			d = mix(db, da, h) - Merge*h*(1.0-h)
		}
	}
	a := clamp(0.5-d*pixelScale(), 0.0, 1.0)
	if a <= 0.0 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	t := max(-d, 0.0)
	n := vec2(0.0, 1.0)
	if t < Bezel || t < 3.0*RimWidth {
		na := glassNormalGrad(pos, Platter, plRad)
		if !hasDrop() {
			n = na
		} else if Merge <= 0.001 {
			if h < 0.5 {
				n = glassNormalGrad(pos, Drop, DropRadius)
			} else {
				n = na
			}
		} else {
			nb := glassNormalGrad(pos, Drop, DropRadius)
			nRaw := mix(nb, na, h)
			n = nRaw / neckNormLen(nRaw)
		}
	}
	q := pos
	if t < Bezel {
		q = pos - n*(Refraction*glassLens(t, Bezel))
	}
	c := glassTone(sampleBg(q))
	if need := floorNeed(); need > 0.0 {
		fl := 1.0
		if Ink.y > 0.5 {
			fl = 0.0
		}
		c = mix(c, vec3(fl), need)
	}
	pt := vec4(PlatterTint.rgb*PlatterTint.a, PlatterTint.a)
	activeTint := pt
	if hasDrop() {
		dt := vec4(DropTint.rgb*DropTint.a, DropTint.a)
		dropEff := mix(dt, pt, clamp(StyleMix, 0.0, 1.0))
		activeTint = mix(dropEff, pt, h)
	}
	c = c*(1.0-activeTint.a) + activeTint.rgb
	// 边缘光只提亮、不压暗：mygo 原式往灰度 |n.y| 混，左右两侧被混向黑，深色下侧边发糊、
	// 只剩上下两段亮弧。改为一圈连续的亮边，上下仍比侧边亮一倍，保留顶光的感觉。
	if Rim > 0.0 && t < 3.0*RimWidth {
		r := t / RimWidth
		lit := Rim * exp(-r*r) * (0.5 + 0.5*abs(n.y))
		c = mix(c, vec3(1.0, 1.0, 1.0), lit)
	}
	return vec4(c*a, a) * alpha
}
`)

var (
	uStdPlatter      = standardGlassShader.Uniform("Platter")
	uStdPlatterRadii = standardGlassShader.Uniform("PlatterRadii")
	uStdDrop         = standardGlassShader.Uniform("Drop")
	uStdDropRadius   = standardGlassShader.Uniform("DropRadius")
	uStdMerge        = standardGlassShader.Uniform("Merge")
	uStdBezel        = standardGlassShader.Uniform("Bezel")
	uStdRefraction   = standardGlassShader.Uniform("Refraction")
	uStdRim          = standardGlassShader.Uniform("Rim")
	uStdRimWidth     = standardGlassShader.Uniform("RimWidth")
	uStdLow          = standardGlassShader.Uniform("Low")
	uStdHigh         = standardGlassShader.Uniform("High")
	uStdCurve        = standardGlassShader.Uniform("Curve")
	uStdSaturation   = standardGlassShader.Uniform("Saturation")
	uStdSample       = standardGlassShader.Uniform("Sample")
	uStdInk          = standardGlassShader.Uniform("Ink")
	uStdPlatterTint  = standardGlassShader.Uniform("PlatterTint")
	uStdDropTint     = standardGlassShader.Uniform("DropTint")
	uStdStyleMix     = standardGlassShader.Uniform("StyleMix")
	uStdAlpha        = standardGlassShader.Uniform("Alpha")

	standardGlassValuesPool = sync.Pool{New: func() any { return standardGlassShader.NewValues() }}
)

type solidMorphShape struct {
	platter      ui.Rect
	radii        [4]float32
	drop         ui.Rect
	dropRadius   float32
	merge        float32
	platterColor mygostyle.Color
	dropColor    mygostyle.Color
	styleMix     float32
	alpha        float32
}

func paintSolidMorph(p *ui.Painter, area ui.Rect, sh solidMorphShape) {
	alpha := min(max(sh.alpha, 0), 1)
	if area.W <= 0 || area.H <= 0 || sh.platter.W <= 0 || sh.platter.H <= 0 || alpha <= 0.001 {
		return
	}
	plCol, _ := p.EffectColor(sh.platterColor)
	drCol, _ := p.EffectColor(sh.dropColor)
	var borderCol [4]float32
	var borderW float32
	if kitPainterPrefs(p).HighContrast {
		borderCol, _ = p.EffectColor(p.Theme().Border)
		s := p.Scale()
		borderW = max(float32(math.Round(float64(s))), 1) / s
	}

	v := solidMorphValuesPool.Get().(*shader.Values)
	v.Vec4(uSolidPlatter, sh.platter.X, sh.platter.Y, sh.platter.W, sh.platter.H).
		Vec4(uSolidPlatterRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
		Vec4(uSolidDrop, sh.drop.X, sh.drop.Y, sh.drop.W, sh.drop.H).
		Float(uSolidDropRadius, sh.dropRadius).
		Float(uSolidMerge, sh.merge).
		Vec4(uSolidPlatterColor, plCol[0], plCol[1], plCol[2], plCol[3]).
		Vec4(uSolidDropColor, drCol[0], drCol[1], drCol[2], drCol[3]).
		Vec4(uSolidBorderColor, borderCol[0], borderCol[1], borderCol[2], borderCol[3]).
		Float(uSolidBorderWidth, borderW).
		Float(uSolidStyleMix, min(max(sh.styleMix, 0), 1)).
		Float(uSolidAlpha, alpha)
	if len(glassTestClips) > 0 {
		drawGlassShaderClipped(p, solidMorphShader, area, shader.Options{Values: v}, area)
	} else {
		solidMorphShader.Draw(p, area, shader.Options{Values: v})
	}
	solidMorphValuesPool.Put(v)
}

// The solid morph shader does not read the backdrop, avoiding capture and blur costs.
var solidMorphShader = shader.MustCompile(`package main

var Platter vec4
var PlatterRadii vec4
var Drop vec4
var DropRadius float
var Merge float
var PlatterColor vec4
var DropColor vec4
var BorderColor vec4
var BorderWidth float
var StyleMix float
var Alpha float

func cornerRadius(q vec2, r vec4) float {
	if q.x < 0.0 {
		if q.y < 0.0 {
			return r.x
		}
		return r.w
	}
	if q.y < 0.0 {
		return r.y
	}
	return r.z
}

func sdBox(p vec2, r vec4, rad float) float {
	h := r.zw * 0.5
	rd := min(rad, min(h.x, h.y))
	q := abs(p-r.xy-h) - (h - vec2(rd, rd))
	return length(max(q, vec2(0.0, 0.0))) + min(max(q.x, q.y), 0.0) - rd
}

func hasDrop() bool {
	return Drop.z > 0.0 && Drop.w > 0.0
}

func Fragment(dst vec4, pos vec2) vec4 {
	alpha := clamp(Alpha, 0.0, 1.0)
	if alpha <= 0.001 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	da := sdBox(pos, Platter, cornerRadius(pos-Platter.xy-Platter.zw*0.5, PlatterRadii))
	d := da
	h := 1.0
	if hasDrop() {
		db := sdBox(pos, Drop, DropRadius)
		if Merge <= 0.001 {
			if db < da {
				d = db
				h = 0.0
			}
		} else {
			h = clamp(0.5+0.5*(db-da)/Merge, 0.0, 1.0)
			d = mix(db, da, h) - Merge*h*(1.0-h)
		}
	}
	ps := pixelScale()
	cov := clamp(0.5-d*ps, 0.0, 1.0)
	if cov <= 0.0 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	c := PlatterColor.rgb
	if hasDrop() {
		dropEff := mix(DropColor.rgb, PlatterColor.rgb, clamp(StyleMix, 0.0, 1.0))
		c = mix(dropEff, PlatterColor.rgb, h)
	}
	if BorderColor.a > 0.0 && BorderWidth > 0.0 {
		innerCov := clamp(0.5-(d+BorderWidth)*ps, 0.0, 1.0)
		borderMix := (1.0 - innerCov) * BorderColor.a
		c = mix(c, BorderColor.rgb, borderMix)
	}
	return vec4(c*cov, cov) * alpha
}
`)

var (
	uSolidPlatter      = solidMorphShader.Uniform("Platter")
	uSolidPlatterRadii = solidMorphShader.Uniform("PlatterRadii")
	uSolidDrop         = solidMorphShader.Uniform("Drop")
	uSolidDropRadius   = solidMorphShader.Uniform("DropRadius")
	uSolidMerge        = solidMorphShader.Uniform("Merge")
	uSolidPlatterColor = solidMorphShader.Uniform("PlatterColor")
	uSolidDropColor    = solidMorphShader.Uniform("DropColor")
	uSolidBorderColor  = solidMorphShader.Uniform("BorderColor")
	uSolidBorderWidth  = solidMorphShader.Uniform("BorderWidth")
	uSolidStyleMix     = solidMorphShader.Uniform("StyleMix")
	uSolidAlpha        = solidMorphShader.Uniform("Alpha")

	solidMorphValuesPool = sync.Pool{New: func() any { return solidMorphShader.NewValues() }}
)
