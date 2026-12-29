package app

import (
	"fmt"
	"math"
	"sync"

	"github.com/egoist/mygo/plugins/glass"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// morphContourPathFn extracts the fused SDF contour; the package-level hook lets tests exercise the fallback path.
var morphContourPathFn func(platter ui.Rect, platterR float32, drop ui.Rect, dropR, merge float32) ui.Path

func init() {
	morphContourPathFn = morphContourPath
}

// morphSurface draws morphing or static liquid glass, standard glass, frost, solid fill, and the reduced-transparency fallback.
// Platter and Drop use DIP relative to the host element's top-left corner.
type morphSurface struct {
	Platter, Drop      ui.Rect
	PlatterR, DropR    float32
	Merge              float32
	StyleMix           float32
	Hover              float32
	Alpha              float32
	PlatterTint        mygostyle.Color
	DropTint           mygostyle.Color
	PlatterInteractive bool
	DropInteractive    bool
	ExternalTrigger    bool
	role               glassRole
	form               bool // As liquid.form.
	AnchorMinSide      float32
	CardMinSide        float32
	Rev                int
	Reflect            *glassReflectParams // Component Lab reflection override.
}

var _ ui.Material = morphSurface{}

func (m morphSurface) String() string {
	return fmt.Sprintf("morphSurface(merge=%.1f mix=%.2f alpha=%.2f)", m.Merge, m.StyleMix, m.Alpha)
}

func (m morphSurface) PaintMaterial(p *ui.Painter, box ui.Rect, _ [4]float32) {
	alpha := min(max(m.Alpha, 0), 1)
	if box.W <= 0 || box.H <= 0 || alpha <= 0.001 {
		return
	}
	platter, platterR := m.Platter, m.PlatterR
	drop, dropR := m.Drop, m.DropR
	merge := m.Merge
	platterTint, dropTint := m.PlatterTint, m.DropTint
	platterInter, dropInter := m.PlatterInteractive, m.DropInteractive
	if platter.W <= 0 || platter.H <= 0 {
		if drop.W <= 0 || drop.H <= 0 {
			return
		}
		platter, platterR = drop, dropR
		platterTint, platterInter = dropTint, dropInter
		drop, dropR, merge = ui.Rect{}, 0, 0
	}
	hasDrop := drop.W > 0 && drop.H > 0
	if !hasDrop {
		merge = 0
	}

	style := glassStyleNow
	prefs := kitPainterPrefs(p)
	solid := style == glassSolid || prefs.ReduceTransparency || prefs.HighContrast
	if !p.Accelerated() && !glassShaderOnCPU {
		m.paintCPUFallback(p, box, style, solid, platter, platterR, drop, dropR, merge, platterTint, dropTint, platterInter, dropInter, hasDrop, alpha)
		if m.form && !solid && formVeil > 0 {
			veil := formVeilColor(p.Theme()).Alpha(alpha * min(max(m.StyleMix, 0), 1))
			p.FillRadii(ui.Rect{X: box.X + platter.X, Y: box.Y + platter.Y, W: platter.W, H: platter.H}, [4]float32{platterR, platterR, platterR, platterR}, veil)
		}
		return
	}

	// Leave at least glassPad outside the shape (plus merge/4 when fused) to avoid clipping the outer dark line or antialiasing the edge twice.
	needPad := float32(glassPad)
	if hasDrop && merge > 0 {
		needPad += merge / 4
	}
	pad := float32(0)
	if platter.X < glassPad || platter.Y < glassPad ||
		box.W-(platter.X+platter.W) < glassPad || box.H-(platter.Y+platter.H) < glassPad {
		pad = glassPad
	}
	if hasDrop && (drop.X < pad || drop.Y < pad ||
		box.W-(drop.X+drop.W) < pad || box.H-(drop.Y+drop.H) < pad) {
		pad = max(pad, needPad)
	}
	area := ui.Rect{X: box.X - pad, Y: box.Y - pad, W: box.W + 2*pad, H: box.H + 2*pad}
	plSh := ui.Rect{X: platter.X + pad, Y: platter.Y + pad, W: platter.W, H: platter.H}
	var drSh ui.Rect
	if hasDrop {
		drSh = ui.Rect{X: drop.X + pad, Y: drop.Y + pad, W: drop.W, H: drop.H}
	}
	radii := [4]float32{platterR, platterR, platterR, platterR}

	switch {
	case solid:
		t := p.Theme()
		paintSolidMorph(p, area, solidMorphShape{
			platter: plSh, radii: radii, drop: drSh, dropRadius: dropR, merge: merge,
			platterColor: solidSurfaceColor(t, platterInter, platterTint, platterHover(m.Hover, hasDrop)),
			dropColor:    solidSurfaceColor(t, dropInter, dropTint, m.Hover),
			styleMix:     m.StyleMix, alpha: alpha,
		})
	case style == glassMygo:
		anchorMin := m.AnchorMinSide
		if anchorMin <= 0 {
			if hasDrop {
				anchorMin = min(drop.W, drop.H)
			} else {
				anchorMin = min(platter.W, platter.H)
			}
		}
		cardMin := m.CardMinSide
		if cardMin <= 0 {
			cardMin = min(platter.W, platter.H)
		}
		effMinSide := lerp(anchorMin, cardMin, min(max(m.StyleMix, 0), 1))
		paintStandardGlass(p, area, standardGlassShape{
			platter: plSh, radii: radii, drop: drSh, dropRadius: dropR, merge: merge,
			platterTint: platterTint, dropTint: dropTint,
			styleMix: m.StyleMix, alpha: alpha, minSide: effMinSide,
		}, m.Hover)
	default:
		var veil mygostyle.Color
		if m.form {
			veil = formVeilColor(p.Theme())
		}
		paintLiquidGlass(p, area, glassShape{
			veil:    veil,
			platter: plSh, radii: radii, drop: drSh, dropRadius: dropR, merge: merge,
			platterTint: platterTint, dropTint: dropTint,
			styleMix: m.StyleMix, alpha: alpha, frost: style == glassFrost,
			role: m.role, externalGlass: hasDrop && m.ExternalTrigger && m.DropInteractive, reflect: m.Reflect,
		}, glassLookFor(p.Theme().Dark, style), m.Hover)
	}
}

func (m morphSurface) paintCPUFallback(
	p *ui.Painter, box ui.Rect, style glassStyle, solid bool,
	platter ui.Rect, platterR float32, drop ui.Rect, dropR, merge float32,
	platterTint, dropTint mygostyle.Color, platterInter, dropInter, hasDrop bool, alpha float32,
) {
	pl := ui.Rect{X: box.X + platter.X, Y: box.Y + platter.Y, W: platter.W, H: platter.H}
	dr := ui.Rect{X: box.X + drop.X, Y: box.Y + drop.Y, W: drop.W, H: drop.H}
	styleMix := min(max(m.StyleMix, 0), 1)
	if solid {
		t := p.Theme()
		plCol := solidSurfaceColor(t, platterInter, platterTint, platterHover(m.Hover, hasDrop))
		drCol := solidSurfaceColor(t, dropInter, dropTint, m.Hover)
		highContrast := kitPainterPrefs(p).HighContrast
		if !hasDrop {
			paintSolidRectAlpha(p, pl, platterR, plCol, alpha, highContrast, t.Border)
			return
		}
		if merge <= 0.01 {
			if morphRectContains(dr, dropR, pl, platterR) {
				paintSolidRectAlpha(p, dr, dropR, drCol.Mix(plCol, styleMix), alpha, highContrast, t.Border)
				return
			}
			if morphRectContains(pl, platterR, dr, dropR) {
				paintSolidRectAlpha(p, pl, platterR, plCol, alpha, highContrast, t.Border)
				return
			}
		}
		path := morphBuildContour(pl, platterR, dr, dropR, merge)
		if drCol == plCol {
			p.FillPath(&path, plCol.Alpha(alpha))
		} else {
			paintSolidContourGradient(p, &path, pl, dr, plCol, drCol, styleMix, alpha)
		}
		if highContrast {
			// Center a 2 DIP stroke on ClipPath; clipping its outer half leaves a 1 DIP inset stroke.
			p.ClipPath(&path, func() { p.StrokePath(&path, 2, t.Border.Alpha(alpha)) })
		}
		return
	}

	if !hasDrop || merge <= 0.01 {
		if hasDrop && morphRectContains(pl, platterR, dr, dropR) {
			paintGlassCPUUnit(p, style, pl, [4]float32{platterR, platterR, platterR, platterR}, m.Hover, platterTint, min(pl.W, pl.H))
			return
		}
		if hasDrop && morphRectContains(dr, dropR, pl, platterR) {
			side := min(dr.W, dr.H)
			if m.AnchorMinSide > 0 {
				side = lerp(m.AnchorMinSide, max(m.CardMinSide, side), styleMix)
			}
			paintGlassCPUUnit(p, style, dr, [4]float32{dropR, dropR, dropR, dropR}, m.Hover, morphMixColor(dropTint, platterTint, styleMix), side)
			return
		}
		plSide := min(pl.W, pl.H)
		if m.CardMinSide > 0 {
			plSide = m.CardMinSide
		}
		paintGlassCPUUnit(p, style, pl, [4]float32{platterR, platterR, platterR, platterR}, 0, platterTint, plSide)
		if hasDrop {
			var outside ui.Path
			morphAppendRoundRect(&outside, dr, dropR)
			morphAppendRoundRect(&outside, pl, platterR)
			outside.FillRule(ui.EvenOdd)
			drSide := min(dr.W, dr.H)
			if m.AnchorMinSide > 0 {
				drSide = m.AnchorMinSide
			}
			p.ClipPath(&outside, func() {
				paintGlassCPUUnit(p, style, dr, [4]float32{dropR, dropR, dropR, dropR}, m.Hover, dropTint, drSide)
			})
		}
		return
	}

	path := morphBuildContour(pl, platterR, dr, dropR, merge)
	bounds := path.Bounds()
	if bounds.W <= 0 || bounds.H <= 0 {
		return
	}
	tint := morphMixColor(morphMixColor(dropTint, platterTint, styleMix), platterTint, 0.5)
	if style == glassMygo {
		anchorMin := m.AnchorMinSide
		if anchorMin <= 0 {
			anchorMin = min(dr.W, dr.H)
		}
		cardMin := m.CardMinSide
		if cardMin <= 0 {
			cardMin = min(pl.W, pl.H)
		}
		effMinSide := lerp(anchorMin, cardMin, styleMix)
		mat := standardGlassMaterial(effMinSide, p.Scale(), m.Hover, kitPainterPrefs(p).HighContrast, p.Theme().Dark)
		p.ClipPath(&path, func() {
			p.Effect(glass.Effect, bounds, [4]float32{}, mat.blur, standardEffectParams(p, mat, tint, m.Hover))
		})
		return
	}
	l := glassLookFor(p.Theme().Dark, style)
	p.ClipPath(&path, func() {
		paintGlassCheap(p, bounds, [4]float32{}, l, m.Hover, tint)
	})
}

func paintGlassCPUUnit(p *ui.Painter, style glassStyle, r ui.Rect, radii [4]float32, hover float32, tint mygostyle.Color, minSide float32) {
	if style == glassMygo {
		mat := standardGlassMaterial(minSide, p.Scale(), hover, kitPainterPrefs(p).HighContrast, p.Theme().Dark)
		p.Effect(glass.Effect, r, radii, mat.blur, standardEffectParams(p, mat, tint, hover))
		return
	}
	paintGlassCheap(p, r, radii, glassLookFor(p.Theme().Dark, style), hover, tint)
}

func paintSolidRectAlpha(p *ui.Painter, r ui.Rect, radius float32, fill mygostyle.Color, alpha float32, highContrast bool, border mygostyle.Color) {
	p.Fill(r, fill.Alpha(alpha), radius)
	if highContrast {
		p.Border(r, border.Alpha(alpha), 1, radius)
	}
}

func paintSolidContourGradient(p *ui.Painter, path *ui.Path, pl, dr ui.Rect, plCol, drCol mygostyle.Color, styleMix, alpha float32) {
	dropEff := drCol.Mix(plCol, styleMix)
	dcx, dcy := dr.X+dr.W/2, dr.Y+dr.H/2
	pcx, pcy := pl.X+pl.W/2, pl.Y+pl.H/2
	vx, vy := pcx-dcx, pcy-dcy
	if vx*vx+vy*vy < 1 {
		p.FillPath(path, dropEff.Mix(plCol, 0.5).Alpha(alpha))
		return
	}
	b := path.Bounds()
	angle := float32(math.Atan2(float64(vx), float64(-vy)) * 180 / math.Pi)
	a := float64(angle) * math.Pi / 180
	dx, dy := float32(math.Sin(a)), float32(-math.Cos(a))
	half := (max(b.W*dx, -b.W*dx) + max(b.H*dy, -b.H*dy)) / 2
	if half < 0.5 {
		p.FillPath(path, dropEff.Mix(plCol, 0.5).Alpha(alpha))
		return
	}
	cx, cy := b.X+b.W/2, b.Y+b.H/2
	tAt := func(x, y float32) float32 {
		return min(max(0.5+((x-cx)*dx+(y-cy)*dy)/(2*half), 0), 1)
	}
	t0, t1 := tAt(dcx, dcy), tAt(pcx, pcy)
	if t1 < t0 {
		t0, t1 = t1, t0
	}
	p.FillPathGradient(path, ui.LinearGradient{
		Angle: angle,
		Stops: []ui.GradientStop{
			{Color: dropEff.Alpha(alpha), At: t0},
			{Color: plCol.Alpha(alpha), At: t1},
		},
	})
}

func morphMixColor(a, b mygostyle.Color, t float32) mygostyle.Color {
	t = min(max(t, 0), 1)
	if a.A == 0 && b.A == 0 {
		return mygostyle.Color{}
	}
	aa := float32(a.A) / 255 * (1 - t)
	ba := float32(b.A) / 255 * t
	oa := aa + ba
	if oa <= 0 {
		return mygostyle.Color{}
	}
	r := (float32(a.R)*aa + float32(b.R)*ba) / oa
	g := (float32(a.G)*aa + float32(b.G)*ba) / oa
	bl := (float32(a.B)*aa + float32(b.B)*ba) / oa
	return mygostyle.RGBA(uint8(min(max(r+0.5, 0), 255)), uint8(min(max(g+0.5, 0), 255)), uint8(min(max(bl+0.5, 0), 255)), oa)
}

func morphBuildContour(pl ui.Rect, plR float32, dr ui.Rect, drR, merge float32) ui.Path {
	if morphContourPathFn != nil {
		return morphContourPathFn(pl, plR, dr, drR, merge)
	}
	var path ui.Path
	morphAppendRoundRect(&path, pl, plR)
	if dr.W > 0 && dr.H > 0 {
		morphAppendRoundRect(&path, dr, drR)
	}
	return path
}

// morphAppendRoundRect adds a closed rounded rectangle using cubic Bézier approximations of quarter circles.
func morphAppendRoundRect(path *ui.Path, r ui.Rect, rad float32) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	rad = min(max(rad, 0), r.W/2, r.H/2)
	k := rad * (1 - 0.5523)
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	path.MoveTo(x0+rad, y0).LineTo(x1-rad, y0).CubeTo(x1-k, y0, x1, y0+k, x1, y0+rad).
		LineTo(x1, y1-rad).CubeTo(x1, y1-k, x1-k, y1, x1-rad, y1).
		LineTo(x0+rad, y1).CubeTo(x0+k, y1, x0, y1-k, x0, y1-rad).
		LineTo(x0, y0+rad).CubeTo(x0, y0+k, x0+k, y0, x0+rad, y0).Close()
}

// morphRectContains uses convexity and the Minkowski sum to test full containment of inner in outer.
func morphRectContains(outer ui.Rect, rOut float32, inner ui.Rect, rIn float32) bool {
	if outer.W <= 0 || outer.H <= 0 || inner.W <= 0 || inner.H <= 0 {
		return false
	}
	rIn = min(max(rIn, 0), inner.W/2, inner.H/2)
	rOut = min(max(rOut, 0), outer.W/2, outer.H/2)
	icx, icy := inner.X+inner.W/2, inner.Y+inner.H/2
	hx, hy := max(0, inner.W/2-rIn), max(0, inner.H/2-rIn)

	ohx, ohy := outer.W/2, outer.H/2
	ocx, ocy := outer.X+ohx, outer.Y+ohy
	for _, sx := range [2]float32{-1, 1} {
		for _, sy := range [2]float32{-1, 1} {
			px, py := icx+sx*hx, icy+sy*hy
			qx := max(px-ocx, ocx-px) - (ohx - rOut)
			qy := max(py-ocy, ocy-py) - (ohy - rOut)
			mx, my := max(qx, 0), max(qy, 0)
			sd := float32(math.Hypot(float64(mx), float64(my))) + min(max(qx, qy), 0) - rOut
			if -sd-rIn < 0 {
				return false
			}
		}
	}
	return true
}

// morphMaskEffect clips panel content to the platter/drop contour blended by Merge and applies group alpha.
// Use morphMaskShader with GPU acceleration or glassShaderOnCPU; otherwise use native Clip/ClipPath and ImageRegion.
type morphMaskEffect struct {
	Platter       ui.Rect
	PlatterRadius float32
	Drop          ui.Rect
	DropRadius    float32
	Merge         float32
	CardCenter    ui.Point
	Zoom          float32
	Alpha         float32
}

var _ ui.ElementEffect = morphMaskEffect{}

func (m morphMaskEffect) EffectMargin() ui.Point { return ui.Point{} }

func (m morphMaskEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	if content == nil || m.Alpha <= 0.001 || m.Zoom <= 0.001 || m.Platter.W <= 0 || m.Platter.H <= 0 {
		return
	}
	alpha := min(max(m.Alpha, 0), 1)
	cardCenter := m.CardCenter
	if cardCenter == (ui.Point{}) {
		cardCenter = ui.Point{X: box.W / 2, Y: box.H / 2}
	}
	if p.Accelerated() || glassShaderOnCPU {
		v := morphMaskValuesPool.Get().(*shader.Values)
		v.Vec4(uMaskPlatter, m.Platter.X, m.Platter.Y, m.Platter.W, m.Platter.H).
			Float(uMaskPlatterR, m.PlatterRadius).
			Vec4(uMaskDrop, m.Drop.X, m.Drop.Y, m.Drop.W, m.Drop.H).
			Float(uMaskDropR, m.DropRadius).
			Float(uMaskMerge, m.Merge).
			Vec2(uMaskCardCenter, cardCenter.X, cardCenter.Y).
			Float(uMaskZoom, m.Zoom).
			Float(uMaskAlpha, alpha)
		morphMaskShader.Effect(shader.Options{Values: v}).PaintEffect(p, box, content, inset)
		morphMaskValuesPool.Put(v)
		return
	}

	s := p.Scale()
	w, h := content.Size()
	if w <= 0 || h <= 0 {
		return
	}
	var opts ui.ImageOptions
	if alpha < 1 {
		tint := mygostyle.RGBA(255, 255, 255, alpha)
		if tint.A == 0 {
			return
		}
		if tint.A < 255 {
			opts.Tint = tint
		}
	}
	src := ui.Rect{W: float32(w), H: float32(h)}
	area := ui.Rect{X: box.X - inset.X/s, Y: box.Y - inset.Y/s, W: float32(w) / s, H: float32(h) / s}

	platterCenter := ui.Point{X: m.Platter.X + m.Platter.W/2, Y: m.Platter.Y + m.Platter.H/2}
	toLocal := func(r ui.Rect) ui.Rect {
		return ui.Rect{
			X: box.X + cardCenter.X + (r.X-platterCenter.X)/m.Zoom,
			Y: box.Y + cardCenter.Y + (r.Y-platterCenter.Y)/m.Zoom,
			W: r.W / m.Zoom,
			H: r.H / m.Zoom,
		}
	}
	plLocal := toLocal(m.Platter)
	plR := m.PlatterRadius / m.Zoom
	if m.Drop.W > 0 && m.Drop.H > 0 && m.Merge > 0.01 {
		drLocal := toLocal(m.Drop)
		path := morphBuildContour(plLocal, plR, drLocal, m.DropRadius/m.Zoom, m.Merge/m.Zoom)
		p.ClipPath(&path, func() {
			p.ImageRegion(content, src, area, opts)
		})
		return
	}
	p.Clip(plLocal, plR, func() {
		p.ImageRegion(content, src, area, opts)
	})
}

var morphMaskShader = shader.MustCompile(`package main

var Platter vec4
var PlatterRadius float
var Drop vec4
var DropRadius float
var Merge float
var CardCenter vec2
var Zoom float
var Alpha float

func sdBox(p vec2, r vec4, rad float) float {
	h := r.zw * 0.5
	rd := min(rad, min(h.x, h.y))
	q := abs(p-r.xy-h) - (h - vec2(rd, rd))
	return length(max(q, vec2(0.0, 0.0))) + min(max(q.x, q.y), 0.0) - rd
}

func ColorEffect(pos vec2, color vec4) vec4 {
	alpha := clamp(Alpha, 0.0, 1.0)
	if alpha <= 0.001 || Zoom <= 0.001 || color.a <= 0.0 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	platterCenter := Platter.xy + Platter.zw*0.5
	gp := platterCenter + (pos-CardCenter)*Zoom
	d := sdBox(gp, Platter, PlatterRadius)
	if Drop.z > 0.0 && Drop.w > 0.0 && Merge > 0.01 {
		db := sdBox(gp, Drop, DropRadius)
		h := clamp(0.5+0.5*(db-d)/Merge, 0.0, 1.0)
		d = mix(db, d, h) - Merge*h*(1.0-h)
	}
	cov := clamp(0.5-d*pixelScale(), 0.0, 1.0)
	return color * (cov * alpha)
}
`)

var (
	uMaskPlatter    = morphMaskShader.Uniform("Platter")
	uMaskPlatterR   = morphMaskShader.Uniform("PlatterRadius")
	uMaskDrop       = morphMaskShader.Uniform("Drop")
	uMaskDropR      = morphMaskShader.Uniform("DropRadius")
	uMaskMerge      = morphMaskShader.Uniform("Merge")
	uMaskCardCenter = morphMaskShader.Uniform("CardCenter")
	uMaskZoom       = morphMaskShader.Uniform("Zoom")
	uMaskAlpha      = morphMaskShader.Uniform("Alpha")

	morphMaskValuesPool = sync.Pool{New: func() any { return morphMaskShader.NewValues() }}
)

// platterHover mirrors the glass shader: while a drop exists, hover affects only the drop (button), not the panel.
func platterHover(hover float32, hasDrop bool) float32 {
	if hasDrop {
		return 0
	}
	return hover
}
