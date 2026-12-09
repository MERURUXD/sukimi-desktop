package main

import (
	"math"
	"sync"

	s "github.com/egoist/mygo/style"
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
	lift       float32 // 0..1：镜片光学抬起强度（按下、拖动或滑动中），控制折射、放大、色散与浮影
	alpha      float32 // 0..1：整片可见度（零值或小于 lift 时取 lift），供落定柔光阶段保持连续淡出
	zoom       float32 // 中心放大倍率增量，例如 0.08 表示 1.08×
	rimRatio   float32 // 折射边宽占短边的比例（液态玻璃用）
	rimMax     float32 // 折射边宽上限（DIP）
	shiftRatio float32 // 折射峰值偏移占边宽的比例
	dispersion float32 // 红蓝通道色散比例
	blur       float32 // 背景微模糊（DIP）：用于落定磨砂态与清透镜片之间的连续材质过渡
	// 交互光照（指针追光或落定柔光）：lightStrength <= 0 时不绘制额外局部光斑
	lightPos      ui.Point // 光源坐标（与 box 同坐标系）
	lightRadius   float32  // 径向光斑高斯半径（DIP）
	lightStrength float32  // 光斑强度（0..1）
	lightShiftX   float32  // 边缘倒角高光方向随指针/运动速度的水平偏转（-1..1）
}

// paintSliderLens 在已绘制好的底轨或文字上方叠加滑块镜片：
//   - 液态玻璃模式：通透镜片 + 中心微放大 + 边缘斯涅尔折射/色散 + 方向性高光轮廓 + 交互追光/落定柔光；
//   - MyGo 标准玻璃：通透折射镜片 + 交互光照（无色散）；
//   - 磨砂模式：轻透半透明胶囊 + 干净放大 + 交互光照（无折射色散）；
//   - 实底 / 减少透明度：不绘制镜片（由调用方保留实底滑块）。
func paintSliderLens(p *ui.Painter, params sliderLensParams) {
	lift := min(max(params.lift, 0), 1)
	alpha := min(max(params.alpha, 0), 1)
	if alpha < lift {
		alpha = lift
	}
	box := params.box
	if alpha <= 0.004 || box.W <= 0 || box.H <= 0 {
		return
	}
	kind := sliderLensMode(p)
	if kind == sliderLensSolid {
		return
	}
	rad := min(box.W, box.H) * 0.5
	dark := p.Theme().Dark
	// 光学响应曲线：起落两端斜率归零，折射、色散、倍率与色调从静息滑块无接缝过渡到清透镜片。
	opt := lift * lift * (3 - 2*lift)

	// 抬起时的柔和投影，让镜片浮于轨道与文字之上；随 lift 平滑收拢，落定柔光阶段不再重复叠重影。
	if lift > 0.004 {
		dropA := float32(0.18)
		if dark {
			dropA = 0.36
		}
		p.Shadow(box, rad, 0, 4.5*lift, 14*lift, -2*lift, s.RGBA(0, 0, 0, dropA*lift))
	}

	if !p.Accelerated() && !glassShaderOnCPU {
		paintSliderLensCheap(p, box, rad, kind, dark, lift, alpha, params.lightPos, params.lightRadius, params.lightStrength)
		return
	}

	const pad = float32(1)
	area := ui.Rect{X: box.X - pad, Y: box.Y - pad, W: box.W + 2*pad, H: box.H + 2*pad}
	local := ui.Rect{X: pad, Y: pad, W: box.W, H: box.H}

	var rim, shift, disp, zoom float32
	var tint [4]float32
	var tone [2]float32
	var rimLight [3]float32
	var ref resolvedReflect

	rimRamp := 0.62 + 0.38*opt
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
		rim = min(short*params.rimRatio*rimScale, params.rimMax*rimScale) * rimRamp
		shift = rim * params.shiftRatio * edgeScale * opt
		if def.Dispersion > 0 {
			disp = min(max(params.dispersion*(v.Dispersion/def.Dispersion), 0), 0.40) * opt
		}
		zoom = params.zoom * opt
		sat := 1 + (min(max(1+(v.Sat-1)*0.4, 0.8), 1.8)-1)*opt
		bri := 1 + (min(max(v.Bri, 0.7), 1.25)-1)*opt
		hair := min(max(v.Hair*2.2, 0.08), 0.6)
		if dark {
			tint = [4]float32{0.96, 0.96, 0.96, 0.10 * lift}
			tone = [2]float32{sat, bri}
			rimLight = [3]float32{0.58 * (0.25 + 0.75*lift), hair * (0.35 + 0.65*lift), 0.34 * lift}
		} else {
			tint = [4]float32{1.0, 1.0, 1.0, 0.14 * lift}
			tone = [2]float32{sat, bri}
			rimLight = [3]float32{0.72 * (0.25 + 0.75*lift), hair * (0.35 + 0.65*lift), 0.18 * lift}
		}
		if glassReflectLab != nil {
			ref = resolveReflect(*glassReflectLab, short, false)
			ref.gain[0] *= lift
			ref.glow[0] *= lift
		}
	case sliderLensStandard:
		// MyGo 标准玻璃：干净折射、无色散、不读液态玻璃调参。
		short := min(box.W, box.H)
		rim = min(short*params.rimRatio, params.rimMax) * rimRamp
		shift = rim * params.shiftRatio * opt
		zoom = params.zoom * opt
		if dark {
			tint = [4]float32{0.96, 0.96, 0.96, 0.11 * lift}
			tone = [2]float32{1 + 0.16*opt, 1 + 0.04*opt}
			rimLight = [3]float32{0.55 * (0.25 + 0.75*lift), 0.24 * (0.35 + 0.65*lift), 0.32 * lift}
		} else {
			tint = [4]float32{1.0, 1.0, 1.0, 0.15 * lift}
			tone = [2]float32{1 + 0.12*opt, 1 + 0.03*opt}
			rimLight = [3]float32{0.68 * (0.25 + 0.75*lift), 0.26 * (0.35 + 0.65*lift), 0.16 * lift}
		}
	case sliderLensMagnify:
		zoom = max(params.zoom, 0.12) * opt
		if dark {
			tint = [4]float32{1.0, 1.0, 1.0, 0.16 * lift}
			tone = [2]float32{1 + 0.04*opt, 1 + 0.04*opt}
			rimLight = [3]float32{0.22 * (0.25 + 0.75*lift), 0.18 * (0.35 + 0.65*lift), 0.22 * lift}
		} else {
			tint = [4]float32{1.0, 1.0, 1.0, 0.26 * lift}
			tone = [2]float32{1 + 0.02*opt, 1 + 0.03*opt}
			rimLight = [3]float32{0.28 * (0.25 + 0.75*lift), 0.20 * (0.35 + 0.65*lift), 0.12 * lift}
		}
	}
	if kitPainterPrefs(p).HighContrast {
		rimLight[1] = min(rimLight[1]+0.25*alpha, 1)
	}

	drawArea := area
	if m := ref.captureMargin; m > 0 {
		drawArea = ui.Rect{X: area.X - m, Y: area.Y - m, W: area.W + 2*m, H: area.H + 2*m}
		local.X += m
		local.Y += m
	}

	lightShift := min(max(params.lightShiftX, -1), 1)
	ldx := float64(-0.55 + 0.45*lightShift)
	ldy := float64(-0.835)
	ldLen := math.Hypot(ldx, ldy)
	ldx /= ldLen
	ldy /= ldLen

	lightStr := min(max(params.lightStrength, 0), 1)
	lightRad := max(params.lightRadius, 1)
	localLightX := params.lightPos.X - drawArea.X
	localLightY := params.lightPos.Y - drawArea.Y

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
		Vec4(uLensLight, localLightX, localLightY, lightRad, lightStr).
		Vec2(uLensLightDir, float32(ldx), float32(ldy)).
		Float(uLensAlpha, alpha).
		Vec4(uLensReflectGeom, ref.geom[0], ref.geom[1], ref.geom[2], ref.geom[3]).
		Vec4(uLensReflectGain, ref.gain[0], ref.gain[1], ref.gain[2], ref.gain[3]).
		Vec4(uLensReflectGlow, ref.glow[0], ref.glow[1], ref.glow[2], ref.glow[3]).
		Vec4(uLensReflectMulti, ref.multi[0], ref.multi[1], ref.multi[2], ref.multi[3]).
		Float(uLensReflectBlur, ref.blur)
	shOpts := shader.Options{
		Values:       v,
		BackdropBlur: max(params.blur, 0),
	}
	if ref.captureMargin > 0 {
		p.Clip(area, 0, func() {
			sliderLensShader.Draw(p, drawArea, shOpts)
		})
	} else {
		sliderLensShader.Draw(p, drawArea, shOpts)
	}
	sliderLensValuesPool.Put(v)
}

// 无 GPU 时的快速降级：用半透明填充、内外描边与柔光光斑表达镜片轮廓与光照，不跑逐像素着色器。
func paintSliderLensCheap(p *ui.Painter, box ui.Rect, rad float32, kind sliderLensKind, dark bool, lift, alpha float32, lightPos ui.Point, lightRadius, lightStrength float32) {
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
	if lift > 0.004 {
		p.Fill(box, s.RGBA(255, 255, 255, fillA*lift), rad)
		p.Border(box, s.RGBA(0, 0, 0, outA*lift), 1, rad)
	}
	if lightStrength > 0.004 && lightRadius > 0 {
		cx := min(max((lightPos.X-box.X)/max(box.W, 1), 0), 1)
		cy := min(max((lightPos.Y-box.Y)/max(box.H, 1), 0), 1)
		p.FillRadialGradient(box, ui.RadialGradient{
			Center: ui.Point{X: cx, Y: cy},
			Radius: lightRadius,
			Stops: []ui.GradientStop{
				{Color: s.RGBA(255, 255, 255, 0.32*lightStrength*alpha), At: 0},
				{Color: s.RGBA(255, 255, 255, 0), At: 1},
			},
		}, rad)
	}
	if box.W > 2 && box.H > 2 {
		inner := ui.Rect{X: box.X + 1, Y: box.Y + 1, W: box.W - 2, H: box.H - 2}
		edgeA := rimA*(0.35+0.65*lift)*alpha + 0.28*lightStrength*alpha
		p.Border(inner, s.RGBA(255, 255, 255, min(edgeA, 1)), 1, max(rad-1, 0))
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
var Light vec4
var LightDir vec2
var Alpha float
var ReflectGeom vec4
var ReflectGain vec4
var ReflectGlow vec4
var ReflectMulti vec4
var ReflectBlur float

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

func sampleBgSoft(p vec2, radius float) vec3 {
	if radius <= 0.35 {
		return sampleBg(p)
	}
	r1 := radius * 0.72
	r2 := radius * 1.15 * 0.70710678
	c := sampleBg(p) * 0.24
	c += sampleBg(p+vec2(r1, 0.0)) * 0.115
	c += sampleBg(p+vec2(-r1, 0.0)) * 0.115
	c += sampleBg(p+vec2(0.0, r1)) * 0.115
	c += sampleBg(p+vec2(0.0, -r1)) * 0.115
	c += sampleBg(p+vec2(r2, r2)) * 0.075
	c += sampleBg(p+vec2(-r2, r2)) * 0.075
	c += sampleBg(p+vec2(r2, -r2)) * 0.075
	c += sampleBg(p+vec2(-r2, -r2)) * 0.075
	return c
}

func sampleBgCross5(p vec2, radius float) vec3 {
	if radius <= 0.35 {
		return sampleBg(p)
	}
	r := radius * 0.85
	return sampleBg(p)*0.32 +
		(sampleBg(p+vec2(r, 0.0))+sampleBg(p+vec2(-r, 0.0))+sampleBg(p+vec2(0.0, r))+sampleBg(p+vec2(0.0, -r)))*0.17
}

func sampleBgDiag5(p vec2, radius float) vec3 {
	if radius <= 0.35 {
		return sampleBg(p)
	}
	r := radius * 0.85 * 0.70710678
	return sampleBg(p)*0.32 +
		(sampleBg(p+vec2(r, r))+sampleBg(p+vec2(-r, r))+sampleBg(p+vec2(r, -r))+sampleBg(p+vec2(-r, -r)))*0.17
}

func smoothCapsuleNormal(p vec2, r vec4, rad float) vec2 {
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
	k := max(rd*0.5, 6.0)
	mx := 0.5 * (q.x + sqrt(q.x*q.x+k*k))
	my := 0.5 * (q.y + sqrt(q.y*q.y+k*k))
	v := vec2(sx*max(mx, 0.0001), sy*max(my, 0.0001))
	return v / max(length(v), 0.0001)
}

func saturateLinear(c vec3, s float) vec3 {
	l := dot(c, vec3(0.2126, 0.7152, 0.0722))
	return max(vec3(l)+(c-vec3(l))*s, vec3(0.0, 0.0, 0.0))
}

func srgbToLinear(c vec3) vec3 {
	return pow(clamp(c, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0)), vec3(2.2, 2.2, 2.2))
}

func linearToSrgb(c vec3) vec3 {
	return pow(clamp(c, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0)), vec3(1.0/2.2, 1.0/2.2, 1.0/2.2))
}

func softClip3(v vec3, lim float) vec3 {
	if lim <= 0.001 {
		return vec3(0.0, 0.0, 0.0)
	}
	return v / (vec3(1.0, 1.0, 1.0) + abs(v)/lim)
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
	// 环境反射层只在 Component Lab 里打开，叠加在折射底色之上，不改折射采样。
	if ReflectGeom.z > 0.0 && (ReflectGain.x > 0.001 || ReflectGlow.x > 0.001) && t < ReflectGeom.z {
		n := smoothCapsuleNormal(pos, Box, Radius)
		outsideDist := ReflectGeom.x
		insideDist := ReflectGeom.y
		bandDepth := ReflectGeom.z
		falloffPow := ReflectGeom.w
		envBlur := ReflectBlur
		u := clamp(t/bandDepth, 0.0, 1.0)
		e := 1.0 - u
		wBloom := pow(e*e*(3.0-2.0*e), falloffPow*0.5)
		rEdge := t / max(ReflectGlow.y, 0.8)
		wRim := exp(-rEdge * rEdge)

		var seenBloomLin vec3
		var underBloomLin vec3
		var seenRimLin vec3
		var underRimLin vec3
		envMaskBloom := 0.0
		envMaskRim := 0.0

		if ReflectMulti.x > 0.5 {
			edgePos := pos + n*t
			spread := ReflectMulti.y
			farBias := ReflectMulti.z
			insideFar := ReflectMulti.w
			pNear := edgePos + n*max(outsideDist*(1.0-0.55*spread), 6.0)
			pMid := edgePos + n*outsideDist
			pFar := edgePos + n*(outsideDist*(1.0+0.75*spread))
			vNear := 1.0
			vMid := 1.0
			vFar := 1.0
			if ReflectGain.w > 0.5 {
				vNear = backdropAt(pNear).a
				vMid = backdropAt(pMid).a
				vFar = backdropAt(pFar).a
			}
			if vNear+vMid+vFar > 0.001 {
				cNear := srgbToLinear(sampleBgDiag5(pNear, envBlur*0.55))
				cMid := srgbToLinear(sampleBgCross5(pMid, envBlur))
				cFar := srgbToLinear(sampleBgDiag5(pFar, envBlur*1.45))
				rn := mix(0.66, 0.34, farBias) * vNear
				rm := mix(0.28, 0.42, farBias) * vMid
				rf := mix(0.06, 0.24, farBias) * vFar
				rSum := rn + rm + rf
				envMaskRim = clamp(rSum, 0.0, 1.0)
				if rSum > 0.001 {
					seenRimLin = (cNear*rn + cMid*rm + cFar*rf) / rSum
				}
				fb := clamp(farBias+0.25*u, 0.0, 1.0)
				bn := mix(0.36, 0.08, fb) * vNear
				bm := mix(0.44, 0.38, fb) * vMid
				bf := mix(0.20, 0.54, fb) * vFar
				bSum := bn + bm + bf
				envMaskBloom = clamp(bSum, 0.0, 1.0)
				if bSum > 0.001 {
					seenBloomLin = (cNear*bn + cMid*bm + cFar*bf) / bSum
				}
				uNearLin := srgbToLinear(sampleBgCross5(edgePos-n*insideDist, envBlur*0.55))
				uFarLin := srgbToLinear(sampleBgDiag5(edgePos-n*insideFar, envBlur*0.90))
				underRimLin = mix(uNearLin, uFarLin, 0.25)
				underBloomLin = mix(uNearLin, uFarLin, 0.55)
			}
		} else {
			seenPos := pos + n*outsideDist
			underPos := pos - n*insideDist
			envMask := 1.0
			if ReflectGain.w > 0.5 {
				midA := backdropAt(pos + n*(outsideDist*0.5)).a
				farA := backdropAt(seenPos).a
				envMask = clamp(0.35*midA+0.65*farA, 0.0, 1.0)
			}
			envMaskBloom = envMask
			envMaskRim = envMask
			if envMask > 0.001 {
				seenBloomLin = srgbToLinear(sampleBgSoft(seenPos, envBlur))
				underBloomLin = srgbToLinear(sampleBgSoft(underPos, envBlur*0.65))
				seenRimLin = seenBloomLin
				underRimLin = underBloomLin
			}
		}

		if envMaskBloom > 0.001 || envMaskRim > 0.001 {
			bloomDelta := seenBloomLin - underBloomLin
			rimDelta := seenRimLin - underRimLin
			rimMask := smoothstep(0.015, 0.20, length(rimDelta))
			glowChroma := max(ReflectGlow.w, 0.5)
			seenRimChroma := saturateLinear(seenRimLin, glowChroma)
			baseLin := srgbToLinear(c)
			posBloom := saturateLinear(softClip3(max(bloomDelta, vec3(0.0, 0.0, 0.0))*ReflectGain.y, ReflectGain.z), glowChroma)
			outLin := clamp(baseLin+posBloom*(vec3(1.0, 1.0, 1.0)-baseLin)*(wBloom*ReflectGain.x*ReflectGlow.z*envMaskBloom), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
			posRim := saturateLinear(softClip3(max(rimDelta, vec3(0.0, 0.0, 0.0))*ReflectGain.y, ReflectGain.z), glowChroma)
			rimEmit := clamp(posRim*1.1+seenRimChroma*(rimMask*0.28), vec3(0.0, 0.0, 0.0), vec3(1.4, 1.4, 1.4))
			outLin = clamp(outLin+rimEmit*(vec3(1.0, 1.0, 1.0)-outLin*0.55)*(wRim*ReflectGlow.x*rimMask*envMaskRim), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
			c = linearToSrgb(outLin)
		}
	}

	edge := clamp(1.0-t/2.0, 0.0, 1.0)
	hair := clamp(0.5-(t-0.65)*ps, 0.0, 1.0)
	ndotl := dot(info.yz, LightDir)
	specTop := pow(max(ndotl, 0.0), 2.2)
	specBot := pow(max(-ndotl, 0.0), 3.0) * 0.65
	highlight := clamp((specTop+specBot)*edge*RimLight.x+hair*RimLight.y, 0.0, 1.0)

	if Light.w > 0.001 && Light.z > 0.0 {
		dp := pos - Light.xy
		dist2 := dot(dp, dp)
		glow := exp(-dist2/(2.0*Light.z*Light.z)) * Light.w
		// 镜片内部给轻柔体积光，倒角边缘更集中地承接指针追光与落定柔光。
		highlight = clamp(highlight+glow*(0.24+0.82*edge), 0.0, 0.92)
	}
	c = mix(c, vec3(1.0, 1.0, 1.0), highlight)

	return (vec4(c*a, a) + vec4(0.0, 0.0, 0.0, RimLight.z*ring)) * alpha
}
`)

var (
	uLensBox          = sliderLensShader.Uniform("Box")
	uLensRadius       = sliderLensShader.Uniform("Radius")
	uLensRim          = sliderLensShader.Uniform("Rim")
	uLensShift        = sliderLensShader.Uniform("Shift")
	uLensDispersion   = sliderLensShader.Uniform("Dispersion")
	uLensZoom         = sliderLensShader.Uniform("Zoom")
	uLensTint         = sliderLensShader.Uniform("Tint")
	uLensTone         = sliderLensShader.Uniform("Tone")
	uLensRimLight     = sliderLensShader.Uniform("RimLight")
	uLensLight        = sliderLensShader.Uniform("Light")
	uLensLightDir     = sliderLensShader.Uniform("LightDir")
	uLensAlpha        = sliderLensShader.Uniform("Alpha")
	uLensReflectGeom  = sliderLensShader.Uniform("ReflectGeom")
	uLensReflectGain  = sliderLensShader.Uniform("ReflectGain")
	uLensReflectGlow  = sliderLensShader.Uniform("ReflectGlow")
	uLensReflectMulti = sliderLensShader.Uniform("ReflectMulti")
	uLensReflectBlur  = sliderLensShader.Uniform("ReflectBlur")

	sliderLensValuesPool = sync.Pool{New: func() any { return sliderLensShader.NewValues() }}
)
