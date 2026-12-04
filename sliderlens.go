package main

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// 滑块镜片风格，跟随应用当前的材质设置（glassStyleNow）与系统减少透明度偏好。
type sliderLensKind uint8

const (
	sliderLensSolid    sliderLensKind = iota // 实底或减少透明度：不采样背景，只用实色滑块
	sliderLensMagnify                        // 磨砂模式：Sukimi 网页式轻透放大胶囊（无折射色散）
	sliderLensStandard                       // MyGo 标准玻璃：通透折射镜片（无色散，不吃液态玻璃调参）
	sliderLensLiquid                         // 液态玻璃：通透折射镜片 + 色散，折射/色散/色调跟随液态玻璃调参
)

func sliderLensMode(p *ui.Painter) sliderLensKind {
	if kitPainterPrefs(p).ReduceTransparency {
		return sliderLensSolid
	}
	switch glassStyleNow {
	case glassSolid:
		return sliderLensSolid
	case glassFrost:
		return sliderLensMagnify
	case glassMygo:
		return sliderLensStandard
	default:
		return sliderLensLiquid
	}
}

type sliderLensParams struct {
	box        ui.Rect
	lift       float32 // 0..1：镜片抬起强度（按下、拖动或滑动中）
	zoom       float32 // 中心放大倍率增量，例如 0.08 表示 1.08×
	rimRatio   float32 // 折射边宽占短边的比例（液态玻璃用）
	rimMax     float32 // 折射边宽上限（DIP）
	shiftRatio float32 // 折射峰值偏移占边宽的比例
	dispersion float32 // 红蓝通道色散比例
}

// paintSliderLens 在已绘制好的底轨或文字上方叠加滑块镜片：
//   - 液态玻璃模式：通透镜片 + 中心微放大 + 边缘斯涅尔折射/色散 + 方向性高光轮廓；
//   - 磨砂模式：轻透半透明胶囊 + 干净放大（无折射色散）；
//   - 实底 / 减少透明度：不绘制镜片（由调用方保留实底滑块）。
func paintSliderLens(p *ui.Painter, params sliderLensParams) {
	lift := min(max(params.lift, 0), 1)
	box := params.box
	if lift <= 0.004 || box.W <= 0 || box.H <= 0 {
		return
	}
	kind := sliderLensMode(p)
	if kind == sliderLensSolid {
		return
	}
	rad := min(box.W, box.H) * 0.5
	dark := p.Theme().Dark

	// 抬起时的柔和投影，让镜片浮于轨道与文字之上。
	dropA := float32(0.18)
	if dark {
		dropA = 0.36
	}
	p.Shadow(box, rad, 0, 4*lift, 12*lift, -2*lift, ui.RGBA(0, 0, 0, dropA*lift))

	if !p.Accelerated() && !glassShaderOnCPU {
		paintSliderLensCheap(p, box, rad, kind, dark, lift)
		return
	}

	const pad = float32(1)
	area := ui.Rect{X: box.X - pad, Y: box.Y - pad, W: box.W + 2*pad, H: box.H + 2*pad}
	local := ui.Rect{X: pad, Y: pad, W: box.W, H: box.H}

	var rim, shift, disp, zoom float32
	var tint [4]float32
	var tone [2]float32
	var rimLight [3]float32

	switch kind {
	case sliderLensLiquid:
		// 跟随设置里的液态玻璃调参（边宽、折射强度、色散、饱和度、亮度、细线），
		// 但滑块镜片要透出下方文字与轨道，故不叠加面板的 Thin/Dense 高浓底色。
		v := glassTuned[b2i(dark)]
		def := glassDefaults(dark)
		rimScale := float32(0)
		if def.Rim > 0 {
			rimScale = min(max(v.Rim/def.Rim, 0), 1.6)
		}
		edgeScale := float32(0)
		if def.Edge > 0 {
			edgeScale = min(max(v.Edge/def.Edge, 0), 1.6)
		}
		short := min(box.W, box.H)
		rim = min(short*params.rimRatio*rimScale, params.rimMax*rimScale)
		shift = rim * params.shiftRatio * edgeScale * lift
		if def.Dispersion > 0 {
			disp = min(max(params.dispersion*(v.Dispersion/def.Dispersion), 0), 0.40) * lift
		}
		zoom = params.zoom * lift
		sat := min(max(1+(v.Sat-1)*0.4, 0.8), 1.8)
		bri := min(max(v.Bri, 0.7), 1.25)
		hair := min(max(v.Hair*2.2, 0.08), 0.6)
		if dark {
			tint = [4]float32{0.96, 0.96, 0.96, 0.10}
			tone = [2]float32{sat, bri}
			rimLight = [3]float32{0.58, hair, 0.34}
		} else {
			tint = [4]float32{1.0, 1.0, 1.0, 0.14}
			tone = [2]float32{sat, bri}
			rimLight = [3]float32{0.72, hair, 0.18}
		}
	case sliderLensStandard:
		// MyGo 标准玻璃：干净折射、无色散、不读液态玻璃调参。
		short := min(box.W, box.H)
		rim = min(short*params.rimRatio, params.rimMax)
		shift = rim * params.shiftRatio * lift
		zoom = params.zoom * lift
		if dark {
			tint = [4]float32{0.96, 0.96, 0.96, 0.11}
			tone = [2]float32{1.16, 1.04}
			rimLight = [3]float32{0.55, 0.24, 0.32}
		} else {
			tint = [4]float32{1.0, 1.0, 1.0, 0.15}
			tone = [2]float32{1.12, 1.03}
			rimLight = [3]float32{0.68, 0.26, 0.16}
		}
	case sliderLensMagnify:
		zoom = max(params.zoom, 0.12) * lift
		if dark {
			tint = [4]float32{1.0, 1.0, 1.0, 0.16}
			tone = [2]float32{1.04, 1.04}
			rimLight = [3]float32{0.22, 0.18, 0.22}
		} else {
			tint = [4]float32{1.0, 1.0, 1.0, 0.26}
			tone = [2]float32{1.02, 1.03}
			rimLight = [3]float32{0.28, 0.20, 0.12}
		}
	}
	if kitPainterPrefs(p).HighContrast {
		rimLight[1] = min(rimLight[1]+0.25, 1)
	}

	v := sliderLensValuesPool.Get().(*shader.Values)
	v.Vec4(uLensBox, local.X, local.Y, local.W, local.H).
		Float(uLensRadius, rad).
		Float(uLensRim, rim).
		Float(uLensShift, shift).
		Float(uLensDispersion, disp).
		Float(uLensZoom, zoom).
		Vec4(uLensTint, tint[0], tint[1], tint[2], tint[3]).
		Vec2(uLensTone, tone[0], tone[1]).
		Vec3(uLensRimLight, rimLight[0], rimLight[1], rimLight[2]).
		Float(uLensAlpha, lift)
	sliderLensShader.Draw(p, area, shader.Options{Values: v})
	sliderLensValuesPool.Put(v)
}

// 无 GPU 时的快速降级：用半透明填充与内外描边表达镜片轮廓，不跑逐像素着色器。
func paintSliderLensCheap(p *ui.Painter, box ui.Rect, rad float32, kind sliderLensKind, dark bool, lift float32) {
	fillA := float32(0.16)
	rimA := float32(0.28)
	outA := float32(0.22)
	if kind == sliderLensMagnify {
		fillA = 0.22
		rimA = 0.22
	}
	if dark {
		outA = 0.45
	}
	p.Fill(box, ui.RGBA(255, 255, 255, fillA*lift), rad)
	p.Stroke(box, ui.RGBA(0, 0, 0, outA*lift), rad, 1)
	if box.W > 2 && box.H > 2 {
		inner := ui.Rect{X: box.X + 1, Y: box.Y + 1, W: box.W - 2, H: box.H - 2}
		p.Stroke(inner, ui.RGBA(255, 255, 255, rimA*lift), max(rad-1, 0), 1)
	}
}

var sliderLensShader = shader.MustCompile(`package main

var Box vec4
var Radius float
var Rim float
var Shift float
var Dispersion float
var Zoom float
var Tint vec4
var Tone vec2
var RimLight vec3
var Alpha float

func sdCapsuleGrad(p vec2, r vec4, rad float) vec3 {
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

func sampleBg(p vec2) vec3 {
	b := backdropSample(p)
	return b.rgb + Tint.rgb*(1.0-b.a)
}

func saturateBy(c vec3, s float) vec3 {
	l := dot(c, vec3(0.213, 0.715, 0.072))
	return clamp(vec3(l)+(c-vec3(l))*s, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
}

func Fragment(dst vec4, pos vec2) vec4 {
	alpha := clamp(Alpha, 0.0, 1.0)
	if alpha <= 0.001 {
		return vec4(0.0, 0.0, 0.0, 0.0)
	}
	info := sdCapsuleGrad(pos, Box, Radius)
	d := info.x
	ps := pixelScale()
	a := clamp(0.5-d*ps, 0.0, 1.0)
	ring := clamp(0.5-(d-0.5)*ps, 0.0, 1.0) - a
	if a <= 0.0 {
		return vec4(0.0, 0.0, 0.0, RimLight.z*ring*alpha)
	}
	t := max(-d, 0.0)
	center := Box.xy + Box.zw*0.5
	base := center + (pos-center)/(1.0+max(Zoom, 0.0))
	k := vec2(0.0, 0.0)
	if Rim > 0.0 && t < Rim {
		s := snellLens(t / Rim)
		k = -info.yz * (Shift * s)
	}
	var c vec3
	if Dispersion > 0.0 && (k.x != 0.0 || k.y != 0.0) {
		r := sampleBg(base + k*(1.0+Dispersion)).r
		g := sampleBg(base + k).g
		b := sampleBg(base + k*(1.0-Dispersion)).b
		c = vec3(r, g, b)
	} else {
		c = sampleBg(base + k)
	}
	c = saturateBy(c, Tone.x)
	c = clamp(c*Tone.y, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
	c = mix(c, Tint.rgb, Tint.a)

	edge := clamp(1.0-t/1.8, 0.0, 1.0)
	hair := clamp(0.5-(t-0.65)*ps, 0.0, 1.0)
	ndotl := dot(info.yz, vec2(-0.55, -0.835))
	specTop := pow(max(ndotl, 0.0), 2.2)
	specBot := pow(max(-ndotl, 0.0), 3.0) * 0.65
	highlight := clamp((specTop+specBot)*edge*RimLight.x+hair*RimLight.y, 0.0, 1.0)
	c = mix(c, vec3(1.0, 1.0, 1.0), highlight)

	return (vec4(c*a, a) + vec4(0.0, 0.0, 0.0, RimLight.z*ring)) * alpha
}
`)

var (
	uLensBox        = sliderLensShader.Uniform("Box")
	uLensRadius     = sliderLensShader.Uniform("Radius")
	uLensRim        = sliderLensShader.Uniform("Rim")
	uLensShift      = sliderLensShader.Uniform("Shift")
	uLensDispersion = sliderLensShader.Uniform("Dispersion")
	uLensZoom       = sliderLensShader.Uniform("Zoom")
	uLensTint       = sliderLensShader.Uniform("Tint")
	uLensTone       = sliderLensShader.Uniform("Tone")
	uLensRimLight   = sliderLensShader.Uniform("RimLight")
	uLensAlpha      = sliderLensShader.Uniform("Alpha")

	sliderLensValuesPool = sync.Pool{New: func() any { return sliderLensShader.NewValues() }}
)
