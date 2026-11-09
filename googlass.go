package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// gooGlass 是弹出面板变形时的玻璃：面板那块和带图标的水滴粘成一整块，靠近时边缘平滑地融在一起，
// 像 FlClash（prism_ui）那样。mygo 的 glass.Group 也能粘，但它按最小的一块（水滴）算材质，
// 几乎不模糊，跟长好后的面板（navGlass）对不上，也没有亮边、每块只能一个圆角；这里照它的写法
// 自己画：材质按面板那块的大小算，跟 navGlass 的 glass.Glass{Clarity: 0.5} 一样，亮边画在着色器里。
// 材质的数值和透镜、色调的算法照 mygo plugins/glass（MIT，许可证见第三方清单里 mygo 那段）。
//
// 元素的盒子要正好包住两块（加上粘连鼓出来的余量），两块的位置相对这个盒子。
type gooGlass struct {
	platter, drop   ui.Rect
	platterR, dropR float32
	merge           float32 // 两块相距多远以内粘在一起
	edge            ui.Color
	// hover 是水滴所从出的玻璃按钮被悬停的程度：glass 的可交互玻璃悬停时亮边更亮、整块微微提亮，
	// 刚点开那一刻水滴还得是这个样子
	hover float32
}

// gooClarity 跟 navGlass 的大面板一样。
const gooClarity = 0.5

func (g gooGlass) PaintMaterial(p *ui.Painter, box ui.Rect, _ [4]float32) {
	if box.W <= 0 || box.H <= 0 || g.platter.W <= 0 || g.platter.H <= 0 {
		return
	}
	if p.Preferences().ReduceTransparency {
		// 系统要求减少透明：跟 glass 一样换成不透明的面
		c := p.Theme().Surface
		at := func(r ui.Rect) ui.Rect { return ui.Rect{X: box.X + r.X, Y: box.Y + r.Y, W: r.W, H: r.H} }
		p.FillRadii(at(g.platter), [4]float32{g.platterR, g.platterR, g.platterR, g.platterR}, c)
		if g.drop.W > 0 && g.drop.H > 0 {
			p.FillRadii(at(g.drop), [4]float32{g.dropR, g.dropR, g.dropR, g.dropR}, c)
		}
		return
	}
	s := p.Scale()
	// 材质按两块里大的那块算：刚开时面板那块比水滴小，水滴就是按钮，得跟按钮的玻璃一样
	m := gooMaterial(max(min(g.platter.W, g.platter.H), min(g.drop.W, g.drop.H)), gooClarity, p.Theme().Dark)
	if g.hover > 0 {
		m.rim = min(m.rim+0.18*g.hover, 1)
		m.low = min(m.low+0.02*g.hover, 1)
		m.high = min(m.high+0.02*g.hover, 1)
	}
	if p.Preferences().HighContrast {
		m.rim = min(m.rim+0.15, 1)
		m.rimWidth = max(m.rimWidth, 1.5)
	}
	rect := func(r ui.Rect) []float32 { return []float32{r.X, r.Y, r.W, r.H} }
	gooShader.Draw(p, box, shader.Options{
		Uniforms: map[string]any{
			"Platter":       rect(g.platter),
			"PlatterRadius": g.platterR,
			"Drop":          rect(g.drop),
			"DropRadius":    g.dropR,
			"Merge":         g.merge,
			"Bezel":         m.bezel,
			"Refraction":    1.6 * m.bezel,
			"Rim":           m.rim,
			"RimWidth":      m.rimWidth / s,
			"Low":           m.low,
			"High":          m.high,
			"Curve":         m.curve,
			"Saturation":    m.saturation,
			"Light":         []float32{0, 1}, // 光从上下来
			"Edge":          g.edge,
		},
		BackdropBlur: m.blur,
	})
}

// gooTone 是材质的一项在清晰度 0、0.5、1 时的值，照 glass 的 paneTone。
type gooTone struct{ frost, mid, clear float32 }

func (v gooTone) at(k float32) float32 {
	if k <= 0.5 {
		return v.frost + (v.mid-v.frost)*k*2
	}
	return v.mid + (v.clear-v.mid)*(k-0.5)*2
}

// gooParams 是材质，长度都按 DIP 算：模糊、透镜宽、边上亮多少和多宽、黑白映射到的亮度和曲线、饱和度。
type gooParams struct {
	blur, bezel, rim, rimWidth   float32
	low, high, curve, saturation float32
}

// gooMaterial 照 glass 的 paneMaterial（Regular 样式）：短边 side DIP、清晰度 k 的一块玻璃。
// 一百以内是控件的磨砂，两百以上是大面板的清晰度，中间平滑过渡。
func gooMaterial(side, k float32, dark bool) gooParams {
	f := min(max((side-100)/100, 0), 1)
	f = f * f * (3 - 2*f)
	at := func(v gooTone) float32 { return v.frost + (v.at(k)-v.frost)*f }
	p := gooParams{
		bezel:    min(at(gooTone{36, 48, 48}), side/2),
		rim:      at(gooTone{0.35, 0.5, 0.5}),
		rimWidth: 1,
		blur:     min(max(side*0.035, 1), at(gooTone{10, 5, 2})),
	}
	if dark {
		p.low, p.high, p.curve, p.saturation = at(gooTone{0.15, 0.15, 0.1}), at(gooTone{0.51, 0.6, 0.85}), 2, 2.2
	} else {
		p.low, p.high, p.curve, p.saturation = at(gooTone{0.541, 0.35, 0.2}), 1, 1.2, 1
	}
	return p
}

// gooBounds 是包住两块的盒子（相对它们所在的坐标），多留出粘连鼓出来的地方。
func gooBounds(a, b ui.Rect, merge float32) ui.Rect {
	if b.W <= 0 || b.H <= 0 {
		return a
	}
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
	pad := merge / 4
	return ui.Rect{X: x0 - pad, Y: y0 - pad, W: x1 - x0 + 2*pad, H: y1 - y0 + 2*pad}
}

// gooShader 画两块圆角矩形平滑合起来的玻璃。只剩一块的地方（离水滴超过 Merge）法线照 glass
// 的做法取圆角放大一半的圆角矩形的，转角处折射得平缓，跟 navGlass 画的面板一样；粘连处取合起来的
// 形状的梯度。最后在边上一 DIP 盖一圈亮边，跟 navGlass 的 Border 一样。
var gooShader = shader.MustCompile(`package main

var Platter vec4
var PlatterRadius float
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
var Light vec2
var Edge vec4

func sdBox(p vec2, r vec4, rad float) float {
	h := r.zw / 2
	rd := min(rad, min(h.x, h.y))
	q := abs(p-r.xy-h) - (h - vec2(rd, rd))
	return length(max(q, vec2(0, 0))) + min(max(q.x, q.y), 0.0) - rd
}

func smin(a float, b float, k float) float {
	if k <= 0.0 {
		return min(a, b)
	}
	h := clamp(0.5+0.5*(b-a)/k, 0.0, 1.0)
	return mix(b, a, h) - k*h*(1.0-h)
}

func field(p vec2) float {
	a := sdBox(p, Platter, PlatterRadius)
	if Drop.z <= 0.0 || Drop.w <= 0.0 {
		return a
	}
	return smin(a, sdBox(p, Drop, DropRadius), Merge)
}

func smoothNormal(p vec2, r vec4, rad float) vec2 {
	h := r.zw / 2
	q := p - r.xy - h
	rd := min(rad*1.5, min(h.x, h.y))
	a := abs(q) - (h - vec2(rd, rd))
	if a.x > 0.0 || a.y > 0.0 {
		m := max(a, vec2(0, 0))
		return sign(q) * m / length(m)
	}
	if a.x > a.y {
		return vec2(sign(q.x), 0)
	}
	return vec2(0, sign(q.y))
}

func normalAt(p vec2) vec2 {
	alone := Drop.z <= 0.0 || Drop.w <= 0.0 || sdBox(p, Drop, DropRadius)-sdBox(p, Platter, PlatterRadius) > Merge
	if alone {
		return smoothNormal(p, Platter, PlatterRadius)
	}
	e := 1.0 / pixelScale()
	n := vec2(field(p+vec2(e, 0))-field(p-vec2(e, 0)), field(p+vec2(0, e))-field(p-vec2(0, e)))
	l := length(n)
	if l < 0.00001 {
		return vec2(0, 1)
	}
	return n / l
}

func lens(t float, bezel float) float {
	if bezel <= 0.0 || t >= bezel {
		return 0.0
	}
	u := 1.0 - max(t, 0.0)/bezel
	v := 1.0 - u*u*u*u
	a := sqrt(v * sqrt(v))
	b := u * u * u
	n := sqrt(a*a + b*b)
	s := b / n
	c := a / n
	st := s / 1.5
	ct := sqrt(1.0 - st*st)
	return (s*ct - c*st) / (c*ct + s*st) / 1.118034
}

func tone(c vec3) vec3 {
	l := 0.2126*c.r + 0.7152*c.g + 0.0722*c.b
	t := Low + (High-Low)*(1.0-pow(max(1.0-l, 0.0), Curve))
	k := (High - Low) * Saturation
	return clamp(vec3(t, t, t)+(c-vec3(l, l, l))*k, vec3(0, 0, 0), vec3(1, 1, 1))
}

func Fragment(dst vec4, pos vec2) vec4 {
	d := field(pos)
	a := clamp(0.5-d*pixelScale(), 0.0, 1.0)
	if a <= 0.0 {
		return vec4(0, 0, 0, 0)
	}
	t := max(-d, 0.0)
	n := vec2(0, 1)
	if t < Bezel || t < 3.0*RimWidth {
		n = normalAt(pos)
	}
	q := pos
	if t < Bezel {
		q = q - n*(Refraction*lens(t, Bezel))
	}
	c := tone(backdropSample(q).rgb)
	if Rim > 0.0 && t < 3.0*RimWidth {
		r := t / RimWidth
		lit := Rim * exp(-r*r)
		l := abs(dot(n, Light))
		c = c + (vec3(l, l, l)-c)*lit
	}
	if Edge.a > 0.0 {
		e := clamp((1.0-t)*pixelScale()+0.5, 0.0, 1.0) * Edge.a
		c = c + (Edge.rgb-c)*e
	}
	return vec4(c.x*a, c.y*a, c.z*a, a)
}
`)
