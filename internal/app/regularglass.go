package app

import (
	_ "embed"
	"math"
	"regexp"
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

// edgeDeltaSource is what the colors beside a panel's right edge add to it. It is apart from regular.kage so that one shader
// can read the backdrop here alone.
const edgeDeltaSource = `
func edgeDelta(p vec2) vec3 {
	right := Platter.x + Platter.z
	v := vec3(0)
	origin := floor((p.y-Platter.y)/24.0)*24.0 + Platter.y
	t := p.y - origin
	// Sample at fixed points along the edge and vary only the weights between fragments, so no bright band follows the content.
	// The Gaussian weights exp(-(x0+i*24)^2/9522) come from a second-order recurrence instead of 12 exp calls.
	x0 := t + 120.0
	w := exp(-x0 * x0 / 9522.0)
	stepMul := exp((48.0*x0 - 576.0) / 9522.0)
	for i := 0; i < 12; i++ {
		offset := float(i-5) * 24.0
		dx := t - offset
		if abs(dx) < 144.0 {
			y := origin + offset
			far := backdropAt(vec2(right+16.0, y)).rgb*0.49 + backdropAt(vec2(right+54.0, y)).rgb*0.51
			wi := w
			if abs(dx) > 108.0 {
				wi *= 1.0 - smoothstep(108.0, 144.0, abs(dx))
			}
			v += (far - backdropAt(vec2(right-30.0, y)).rgb) * wi
		}
		w *= stepMul
		stepMul *= 0.88604905
	}
	return v * 0.121
}
`

var (
	regularShader   = shader.MustCompile(regularSource + edgeDeltaSource + glassFieldSource)
	regularValues   = sync.Pool{New: func() any { return regularShader.NewValues() }}
	regularUniforms = newRegularUniforms(regularShader)

	// The flat twins paint what their originals do over a backdrop of one known color, without reading it back.
	regularFlatShader   = shader.MustCompile(flatGlassSource(regularSource + edgeDeltaSource + glassFieldSource))
	regularFlatValues   = sync.Pool{New: func() any { return regularFlatShader.NewValues() }}
	regularFlatUniforms = newRegularUniforms(regularFlatShader)
	regularFlatBackdrop = regularFlatShader.Uniform("FlatBackdrop")

	// The edge twin is flat except for the reflection of what lies beside the panel.
	regularEdgeShader   = shader.MustCompile(flatGlassSource(regularSource+glassFieldSource) + edgeDeltaSource)
	regularEdgeValues   = sync.Pool{New: func() any { return regularEdgeShader.NewValues() }}
	regularEdgeUniforms = newRegularUniforms(regularEdgeShader)
	regularEdgeBackdrop = regularEdgeShader.Uniform("FlatBackdrop")

	glassInkShader      = shader.MustCompile(glassInkSource)
	glassInkFlatShader  = shader.MustCompile(flatGlassSource(glassInkSource))
	glassInkEffects     = glassInkEffectsOf(glassInkShader, nil)
	glassInkFlatEffects = glassInkEffectsOf(glassInkFlatShader, func(v *shader.Values, dark float32) {
		// Glass keeps the theme's side of mid gray over an opaque surface of the same theme.
		luma := 1 - dark
		v.Vec4(glassInkFlatShader.Uniform("FlatBackdrop"), luma, luma, luma, 1)
	})
)

// MyGo captures the backdrop for any shader whose source names one of these, even in a comment.
var backdropFuncs = regexp.MustCompile(`\bbackdrop(At|Sample)\b`)

// flatGlassSource makes a shader read a uniform color where src reads its backdrop.
func flatGlassSource(src string) string {
	return backdropFuncs.ReplaceAllString(src, "flatBackdrop") + `
var FlatBackdrop vec4

func flatBackdrop(p vec2) vec4 {
	return FlatBackdrop
}
`
}

func glassInkEffectsOf(sh *shader.Shader, set func(v *shader.Values, dark float32)) [2]ui.ElementEffect {
	var fx [2]ui.ElementEffect
	for dark := range 2 {
		th := lightTheme
		if dark == 1 {
			th = darkTheme
		}
		v := sh.NewValues().
			Float(sh.Uniform("LightInk"), float32(dark)).
			Float(sh.Uniform("TextLuma"), glassInkColorLuma(th.Text)).
			Float(sh.Uniform("MutedLuma"), glassInkColorLuma(kitTokensFor(th, false).InkSecondary))
		if set != nil {
			set(v, float32(dark))
		}
		fx[dark] = sh.Effect(shader.Options{Values: v})
	}
	return fx
}

// flatGround is the opaque single-color surface under the controls being built, or transparent when anything can lie behind them.
var flatGround style.Color

// onFlat runs build for controls that stay on an opaque surface painted in c, such as the page or a card.
// Reading the backdrop splits the GPU pass at every label and capsule, on every frame that scrolls them, only to find c again.
// Controls that build adds later, in a popup or a rebuilt branch, fall outside and read their backdrop as usual.
func onFlat(c style.Color, build func()) {
	was := flatGround
	flatGround = c
	defer func() { flatGround = was }()
	build()
}

// onPage is onFlat for controls laid out in a page's flow, where only the window background shows.
func onPage(build func()) { onFlat(ui.Untrack(ui.Current().Theme).Background, build) }

// pageRowHoverColor is the opaque surface under controls on a hovered or focused page list row.
func pageRowHoverColor(t *ui.Theme) style.Color { return compositeOpaque(t.Background, rowHover) }

// onPageRowHover is onFlat for controls shown only while a page list row paints rowHover.
func onPageRowHover(build func()) { onFlat(pageRowHoverColor(ui.Untrack(ui.Current().Theme)), build) }

// onPageRow keeps a flat glass button's backdrop aligned with a page row that switches between transparent and rowHover.
func onPageRow(b ui.Element, t *ui.Theme, hovered func() bool) ui.Element {
	page, hover := t.Background, pageRowHoverColor(t)
	applied, hasApplied := flatGround, flatGround.A != 0
	ui.Effect(func() {
		ground := page
		if hovered() {
			ground = hover
		}
		if hasApplied && ground == applied {
			return
		}
		applied, hasApplied = ground, true
		onFlat(ground, func() { glassButton(b, t, false) })
	})
	return b
}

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
	if flatGround.A == 255 {
		label.Effect(glassInkFlatEffects[dark])
		return
	}
	label.Effect(glassInkEffects[dark])
}

// setGlassInkWhen is setGlassInk for a label whose backdrop is flat only while flat reports true.
func setGlassInkWhen(label ui.Element, flat func() bool) {
	ui.Effect(func() {
		ground := style.Color{}
		if flat() {
			ground = ui.Untrack(ui.Current().Theme).Background
		}
		onFlat(ground, func() { setGlassInk(label) })
	})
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

// edgeReach covers the 142 DIP over which edgeDelta fades out. As a multiple of 8 DIP it keeps the captured area on the
// downsampling grid that regularPadFor describes.
const edgeReach = 144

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
	ambient := min(sh.platter.W, sh.platter.H) > 112 && sh.role != glassClear && !sh.bare && (sh.role != glassAmbient || glassEnvReflectNow)
	mergePad := sh.merge / 4
	padL, padR, padY := regularPadFor(sigma, mergePad)
	padT, padB := padY, padY
	if ambient {
		// edgeDelta samples along the vertical edge on a fixed 24 DIP grid and reaches right+54; keep the top and bottom padding equal.
		padT = 24 + mergePad
		padB = 24 + mergePad
		padR = max(padR, (sh.platter.X+sh.platter.W+56)-(sample.X+sample.W))
	}
	flat := sh.ground.A == 255
	edge := flat && ambient
	if edge {
		// Only this strip shows the reflection, so read the backdrop for it alone and paint the rest flat.
		k := p.Scale()
		cut := float32(math.Floor(float64((area.X+sh.platter.X+sh.platter.W-edgeReach)*k))) / k
		if body := intersectClip(clip, ui.Rect{X: clip.X, Y: clip.Y, W: cut - clip.X, H: clip.H}); body.W > 0 {
			rest := sh
			rest.bare = true
			drawRegularGlassClipped(p, area, body, rest, sample, plTint, drTint, alpha)
		}
		clip = intersectClip(clip, ui.Rect{X: cut, Y: clip.Y, W: clip.X + clip.W - cut, H: clip.H})
		padL = area.X + sample.X - cut
	}
	draw := ui.Rect{
		X: area.X + sample.X - padL,
		Y: area.Y + sample.Y - padT,
		W: sample.W + padL + padR,
		H: sample.H + padT + padB,
	}
	sd, pool, u := regularShader, &regularValues, &regularUniforms
	backdrop := regularFlatBackdrop
	switch {
	case edge:
		sd, pool, u, backdrop = regularEdgeShader, &regularEdgeValues, &regularEdgeUniforms, regularEdgeBackdrop
	case flat:
		sd, pool, u = regularFlatShader, &regularFlatValues, &regularFlatUniforms
	}
	v := pool.Get().(*shader.Values)
	u.fill(v, sh, sample, padL, padT, mix, alpha, ambient, dropSize, localBlur, sigma, size, panel, plTint, drTint, !p.Theme().Dark)
	opts := shader.Options{Values: v}
	if flat {
		c, _ := p.EffectColor(sh.ground)
		v.Vec4(backdrop, c[0], c[1], c[2], 1)
	}
	if edge || !flat {
		opts.BackdropBlur = sigma
	}
	if len(glassTestClips) > 0 {
		drawGlassShaderClipped(p, sd, draw, opts, clip)
	} else {
		p.Clip(clip, 0, func() { sd.Draw(p, draw, opts) })
	}
	pool.Put(v)
}

func fillRegularGlassValues(v *shader.Values, sh glassShape, sample ui.Rect, padL, padT, mix, alpha float32, ambient bool, dropSize, localBlur, sigma, size, panel float32, plTint, drTint [4]float32, light bool) {
	regularUniforms.fill(v, sh, sample, padL, padT, mix, alpha, ambient, dropSize, localBlur, sigma, size, panel, plTint, drTint, light)
}

func (u *regularUniformSet) fill(v *shader.Values, sh glassShape, sample ui.Rect, padL, padT, mix, alpha float32, ambient bool, dropSize, localBlur, sigma, size, panel float32, plTint, drTint [4]float32, light bool) {
	v.Vec4(u.platter, sh.platter.X-sample.X+padL, sh.platter.Y-sample.Y+padT, sh.platter.W, sh.platter.H).
		Vec4(u.radii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
		Vec4(u.drop, sh.drop.X-sample.X+padL, sh.drop.Y-sample.Y+padT, sh.drop.W, sh.drop.H).
		Float(u.dropRadius, sh.dropRadius).Float(u.merge, sh.merge).
		Vec4(u.platterTint, plTint[0], plTint[1], plTint[2], plTint[3]).
		Vec4(u.dropTint, drTint[0], drTint[1], drTint[2], drTint[3]).
		Vec4(u.state, mix, alpha, float32(b2i(sh.role == glassAmbient)), float32(b2i(ambient))).
		Float(u.lensZoom, sh.lensZoom).Float(u.panel, panel).Vec2(u.bridge, dropSize, localBlur).Float(u.sigma, sigma).Float(u.size, size).Bool(u.light, light)
}

type regularUniformSet struct {
	lensZoom, panel, platter, radii, drop, dropRadius, merge, state, platterTint, dropTint, bridge, sigma, size, light shader.Uniform
}

func newRegularUniforms(sh *shader.Shader) regularUniformSet {
	return regularUniformSet{
		lensZoom:    sh.Uniform("LensZoom"),
		panel:       sh.Uniform("Panel"),
		platter:     sh.Uniform("Platter"),
		radii:       sh.Uniform("PlatterRadii"),
		drop:        sh.Uniform("Drop"),
		dropRadius:  sh.Uniform("DropRadius"),
		merge:       sh.Uniform("Merge"),
		state:       sh.Uniform("State"),
		platterTint: sh.Uniform("PlatterTint"),
		dropTint:    sh.Uniform("DropTint"),
		bridge:      sh.Uniform("Bridge"),
		sigma:       sh.Uniform("Sigma"),
		size:        sh.Uniform("Size"),
		light:       sh.Uniform("Light"),
	}
}
