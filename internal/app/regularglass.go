package app

import (
	_ "embed"
	"math"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// A glass role describes usage independently of material preference. Older callers without a role keep size-based behavior.
type glassRole uint8

const (
	glassAuto glassRole = iota
	glassClear
	glassPanel
	glassAmbient
)

//go:embed regular.kage
var regularSource string

//go:embed glassink.kage
var glassInkSource string

var (
	regularShader     = shader.MustCompile(regularSource + glassFieldSource)
	regularValues     = sync.Pool{New: func() any { return regularShader.NewValues() }}
	glassInkShader    = shader.MustCompile(glassInkSource)
	glassInkLightInk  = glassInkShader.Uniform("LightInk")
	glassInkTextLuma  = glassInkShader.Uniform("TextLuma")
	glassInkMutedLuma = glassInkShader.Uniform("MutedLuma")
	glassInkEffects   = func() [2]ui.ElementEffect {
		var fx [2]ui.ElementEffect
		for dark := range 2 {
			th := lightTheme
			if dark == 1 {
				th = darkTheme
			}
			v := glassInkShader.NewValues().
				Float(glassInkLightInk, float32(dark)).
				Float(glassInkTextLuma, glassInkColorLuma(th.Text)).
				Float(glassInkMutedLuma, glassInkColorLuma(kitTokensFor(th, false).InkSecondary))
			fx[dark] = glassInkShader.Effect(shader.Options{Values: v})
		}
		return fx
	}()
)

func glassInkColorLuma(c style.Color) float32 {
	return (0.2126*float32(c.R) + 0.7152*float32(c.G) + 0.0722*float32(c.B)) / 255
}

// Apply only to neutral text and icons on glass so panels and body content do not incur a second composition pass.
func glassText[V ui.StringValue](value V) ui.Element {
	label := ui.Text(value)
	applyGlassInk(label)
	return label
}

func applyGlassInk(label ui.Element) {
	setGlassInk(label)
}

// glassGlyph keeps drawing in an animated child and puts the ink effect on its wrapper; Element.Effect updates for child repaints.
// Applying the effect directly to a self-drawing animated element can freeze it on the first frame.
func glassGlyph(icon *ui.SVG, size float32, opts iconAnimOpts) ui.Element {
	if glassStyleNow != glassRegular {
		return animIcon(icon, size, opts)
	}
	box := ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true))
	box.Children(func() { animIcon(icon, size, opts) })
	setGlassInk(box)
	return box
}

func setGlassInk(label ui.Element) {
	if glassStyleNow != glassRegular {
		return
	}
	prefs := kitPrefs()
	if prefs.HighContrast || prefs.ReduceTransparency {
		return
	}
	dark := b2i(ui.Untrack(ui.Current().Theme).Dark)
	label.Effect(glassInkEffects[dark])
}

// Clear controls retain background detail. Gradually increase the main blur above a short side of 64 DIP.
func regularBlur(size float32) float32 {
	return min(5, max(0, (size-64)*(.075+.014*max(0, 1-(size-64)/20))))
}

// Once smoothing ends, treat shapes rebounding within half a DIP of the contact edge as detached.
func regularDetached(a, b ui.Rect, merge float32) bool {
	gap := max(a.X-(b.X+b.W), b.X-(a.X+a.W), a.Y-(b.Y+b.H), b.Y-(a.Y+a.H))
	return gap >= merge || (merge == 0 && gap >= -0.5)
}

func intersectClip(a, b ui.Rect) ui.Rect {
	x0, y0 := max(a.X, b.X), max(a.Y, b.Y)
	x1, y1 := min(a.X+a.W, b.X+b.W), min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return ui.Rect{}
	}
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func paintRegularGlass(p *ui.Painter, area ui.Rect, sh glassShape, sample ui.Rect, plTint, drTint [4]float32, alpha float32) {
	if sh.externalGlass && regularDetached(sh.platter, sh.drop, sh.merge) {
		// Once detached, pre-blur each shape independently so the button samples on its own and keeps its selection and hover tint.
		r := sh.dropRadius
		button := glassShape{platter: sh.drop, radii: [4]float32{r, r, r, r}}
		panel := glassShape{platter: sh.platter, radii: sh.radii, role: sh.role, styleMix: sh.styleMix}
		clipFor := func(box ui.Rect) ui.Rect {
			return intersectClip(area, ui.Rect{X: area.X + box.X - glassPad, Y: area.Y + box.Y - glassPad, W: box.W + 2*glassPad, H: box.H + 2*glassPad})
		}
		if clip := clipFor(panel.platter); clip.W > 0 && clip.H > 0 {
			drawRegularGlassClipped(p, area, clip, panel, panel.platter, plTint, [4]float32{}, alpha)
		}
		if clip := clipFor(button.platter); clip.W > 0 && clip.H > 0 {
			drawRegularGlassClipped(p, area, clip, button, button.platter, drTint, [4]float32{}, alpha)
		}
		return
	}
	drawRegularGlassClipped(p, area, area, sh, sample, plTint, drTint, alpha)
}

func regularPadFor(sigma float32, mergePad float32) (padL, padR, padY float32) {
	// Align padding to 4 DIP (left and top to 8 DIP when sigma > 0) to match BackdropOf's pixel downsampling phase at 1×, 1.25×, 1.5×, and 2×.
	align := func(v float32, step int) float32 {
		return float32(((int(math.Ceil(float64(v))) + step - 1) / step) * step)
	}
	switch {
	case sigma <= 0:
		p := 20 + mergePad
		return p, p, p
	case sigma >= 3.5:
		r := float32(math.Sqrt(max(0, 90.25-float64(sigma*sigma)))) * 1.46
		pl := align(r+3, 8) + mergePad
		pr := align(r+3, 4) + mergePad
		return pl, pr, pl
	default:
		r := float32(math.Sqrt(max(0, 90.25-float64(sigma*sigma))))
		px := align(r*2.033+2, 8) + mergePad
		py := align(r*1.738+2, 8) + mergePad
		if sigma > 2.5 {
			broadPad := align(r*1.46+3, 8) + mergePad
			px = max(px, broadPad)
			py = max(py, broadPad)
		}
		return px, px, py
	}
}

func drawRegularGlass(p *ui.Painter, area ui.Rect, sh glassShape, sample ui.Rect, plTint, drTint [4]float32, alpha float32) {
	drawRegularGlassClipped(p, area, area, sh, sample, plTint, drTint, alpha)
}

func drawRegularGlassClipped(p *ui.Painter, area, clip ui.Rect, sh glassShape, sample ui.Rect, plTint, drTint [4]float32, alpha float32) {
	size := min(sh.platter.W, sh.platter.H)
	mix := clamp01(sh.styleMix)
	hasDrop := sh.drop.W > 0 && sh.drop.H > 0
	if hasDrop {
		// The springs already interpolate both outlines. Multiplying by progress again delays blur and makes it jump when the drop disappears.
		size = max(min(sh.drop.W, sh.drop.H), size)
	}
	if size <= 0 {
		return
	}
	// Start with the clear button backdrop, then diffuse the panel with progress so even a short menu hides the text behind it.
	var panel float32
	switch sh.role {
	case glassClear:
		size = min(size, 64)
	case glassPanel:
		panel = morphSmoothstep(0.10, 0.85, mix)
	}
	sigma := max(regularBlur(size), 10.5*panel)
	var dropSize, localBlur float32
	if sh.externalGlass {
		// When the shapes share a backdrop, don't pre-blur the external button. Apply the extra diffusion only on the panel side.
		dropSize = min(sh.drop.W, sh.drop.H)
		mix = 0
		localBlur, sigma = sigma, 0
	}
	// Reflection comes in with the panel's short side; do not wait until the drop is removed to sample.
	ambient := min(sh.platter.W, sh.platter.H) > 112 && sh.role != glassClear && (sh.role != glassAmbient || glassEnvReflectNow)
	mergePad := sh.merge / 4
	padL, padR, padY := regularPadFor(sigma, mergePad)
	padT, padB := padY, padY
	if ambient {
		// edgeDelta samples along the vertical edge on a fixed 24 DIP grid and reaches right+54; keep the top and bottom padding equal.
		padT = 24 + mergePad
		padB = 24 + mergePad
		padR = max(padR, (sh.platter.X+sh.platter.W+56)-(sample.X+sample.W))
	}
	draw := ui.Rect{
		X: area.X + sample.X - padL,
		Y: area.Y + sample.Y - padT,
		W: sample.W + padL + padR,
		H: sample.H + padT + padB,
	}
	v := regularValues.Get().(*shader.Values)
	fillRegularGlassValues(v, sh, sample, padL, padT, mix, alpha, ambient, dropSize, localBlur, sigma, size, panel, plTint, drTint, !p.Theme().Dark)
	opts := shader.Options{Values: v, BackdropBlur: sigma}
	if len(glassTestClips) > 0 {
		drawGlassShaderClipped(p, regularShader, draw, opts, clip)
	} else {
		p.Clip(clip, 0, func() { regularShader.Draw(p, draw, opts) })
	}
	regularValues.Put(v)
}

func fillRegularGlassValues(v *shader.Values, sh glassShape, sample ui.Rect, padL, padT, mix, alpha float32, ambient bool, dropSize, localBlur, sigma, size, panel float32, plTint, drTint [4]float32, light bool) {
	v.Vec4(regularPlatter, sh.platter.X-sample.X+padL, sh.platter.Y-sample.Y+padT, sh.platter.W, sh.platter.H).
		Vec4(regularRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
		Vec4(regularDrop, sh.drop.X-sample.X+padL, sh.drop.Y-sample.Y+padT, sh.drop.W, sh.drop.H).
		Float(regularDropRadius, sh.dropRadius).Float(regularMerge, sh.merge).
		Vec4(regularPlatterTint, plTint[0], plTint[1], plTint[2], plTint[3]).
		Vec4(regularDropTint, drTint[0], drTint[1], drTint[2], drTint[3]).
		Vec4(regularState, mix, alpha, float32(b2i(sh.role == glassAmbient)), float32(b2i(ambient))).
		Float(regularLensZoom, sh.lensZoom).Float(regularPanel, panel).Vec2(regularBridge, dropSize, localBlur).Float(regularSigma, sigma).Float(regularSize, size).Bool(regularLight, light)
}

var (
	regularLensZoom    = regularShader.Uniform("LensZoom")
	regularPanel       = regularShader.Uniform("Panel")
	regularPlatter     = regularShader.Uniform("Platter")
	regularRadii       = regularShader.Uniform("PlatterRadii")
	regularDrop        = regularShader.Uniform("Drop")
	regularDropRadius  = regularShader.Uniform("DropRadius")
	regularMerge       = regularShader.Uniform("Merge")
	regularState       = regularShader.Uniform("State")
	regularPlatterTint = regularShader.Uniform("PlatterTint")
	regularDropTint    = regularShader.Uniform("DropTint")
	regularBridge      = regularShader.Uniform("Bridge")
	regularSigma       = regularShader.Uniform("Sigma")
	regularSize        = regularShader.Uniform("Size")
	regularLight       = regularShader.Uniform("Light")
)
