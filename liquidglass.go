package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// liquid 材质参考 lumno（kubai087/glasswork，MIT，许可证见第三方清单），去掉了边缘光；
// 无法从着色器回读结果来动态切字色，故字色随主题固定，在着色器内按背后亮度保底 4.5:1 对比度。
// 须与变形粘连玻璃（googlass.go）共用同一着色器与参数，避免切换跳变。
type liquid struct {
	tint        ui.Color
	interactive bool
	grow, hover float32
	rev         int // 关联 glassRev，调参后触发材质重绘
}

type liquidPressKey struct{}
type liquidHoverKey struct{}

func (g liquid) BuildMaterial(e ui.Element) ui.Material {
	g.rev = glassRev
	if !g.interactive {
		return g
	}
	press, hover := float32(0), float32(0)
	if e.Pressed() {
		press = 1
	}
	if e.Hovered() {
		hover = 1
	}
	g.grow = e.Animate(liquidPressKey{}, press, 150*time.Millisecond)
	g.hover = e.Animate(liquidHoverKey{}, hover, 120*time.Millisecond)
	return g
}

func (g liquid) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if box.W <= 0 || box.H <= 0 {
		return
	}
	if g.grow > 0 {
		// 匹配 mygo glass 实测的 macOS 按下外扩量
		dx, dy := 1.1*g.grow, 0.45*g.grow
		box = ui.Rect{X: box.X - dx, Y: box.Y - dy, W: box.W + 2*dx, H: box.H + 2*dy}
		for i := range radii {
			if radii[i] > 0 {
				radii[i] += dy
			}
		}
	}
	style := glassStyleNow
	switch {
	case style == glassSolid || p.Preferences().ReduceTransparency:
		paintSolid(p, box, radii, g.interactive, g.tint)
	case style == glassMygo:
		// 不传 Interactive：按下外扩上面已做；悬停高亮边随之没有
		glass.Glass{Tint: g.tint}.PaintMaterial(p, box, radii)
	case !p.Accelerated() && !glassShaderOnCPU:
		paintGlassCheap(p, box, radii, glassLookFor(p.Theme().Dark, style), g.hover, g.tint)
	default:
		// 外侧暗线画在盒子外 0.5 DIP，着色器区域外扩 glassPad
		area := ui.Rect{X: box.X - glassPad, Y: box.Y - glassPad, W: box.W + 2*glassPad, H: box.H + 2*glassPad}
		shape := ui.Rect{X: glassPad, Y: glassPad, W: box.W, H: box.H}
		paintGlass(p, area, glassShape{platter: shape, radii: radii}, glassLookFor(p.Theme().Dark, style), g.hover, g.tint)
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

// 实底面板同首页卡片，比页面亮一档；按钮再叠一层分段控件的灰，放在页面上和实底条上都分得开，且始终不透明。
func paintSolid(p *ui.Painter, box ui.Rect, radii [4]float32, interactive bool, tint ui.Color) {
	t := p.Theme()
	p.FillRadii(box, radii, homeCardColor(t))
	if interactive {
		p.FillRadii(box, radii, fillColor(t))
	}
	if tint.A > 0 {
		p.FillRadii(box, radii, tint)
	}
}

const glassPad = 1

// 测试开关：无 GPU 时 glassShader 在 CPU 上逐像素解释执行且多次采样背景、帧耗极高，平时走 paintGlassCheap。
var glassShaderOnCPU = false

// 无 GPU 降级绘制：基于原生 Go 实现的 mygo glass 效果，不采样背景故直接按 Dense 保底，无色散。
func paintGlassCheap(p *ui.Painter, box ui.Rect, radii [4]float32, l glassLook, hover float32, on ui.Color) {
	bri := l.Bri + 0.02*hover
	rim := l.rimFor(min(box.W, box.H))
	// 先叠底色 a1 再叠选中灰 a2，合成单层预乘 tint
	a1 := l.Dense
	tint := [4]float32{l.Tint * a1, l.Tint * a1, l.Tint * a1, a1}
	if on.A > 0 {
		c, _ := p.EffectColor(on)
		a2 := min(c[3]*0.88*(1+0.1*hover), 1)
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
	// glass.Effect 的调色参数映射：CSS brightness(b) saturate(s) 对应 low=0, high=b, sat=s
	p.Effect(glass.Effect, box, radii, l.Blur*s, [5][4]float32{
		{rim * s, l.Edge * rim * s, min(l.Hair*(1+0.5*hover), 1), 1},
		tint,
		{0, bri, 1, l.Sat},
		{-0.7071, -0.7071},
		tint,
	})
}

// 玻璃可调参数（长度单位为 DIP）。
type glassTuning struct {
	Tint       float32 `json:"tint"`
	Thin       float32 `json:"thin"`
	Dense      float32 `json:"dense"`
	Blur       float32 `json:"blur"`
	Sat        float32 `json:"sat"`
	Bri        float32 `json:"bri"`
	Rim        float32 `json:"rim"`        // 折射边宽上限，小元素自动收窄至短边的 1/3.5
	Edge       float32 `json:"edge"`       // 外沿采样偏移倍率（相对折射边宽）
	Dispersion float32 `json:"dispersion"` // 红蓝通道相对绿通道的折射偏移比例
	Hair       float32 `json:"hair"`
}

// 默认值在 lumno 基础上调高了底色浓度以保证文字与按钮轮廓清晰；
// 深色模式下 Thin(0.8) 高于 Dense(0.68) 属故意权衡，避免纯暗底上按钮与背景融在一起。
func glassDefaults(dark bool) glassTuning {
	if dark {
		return glassTuning{Tint: 0.12, Thin: 0.8, Dense: 0.68, Blur: 2, Sat: 1.6, Bri: 1, Rim: 30, Edge: 1.3, Dispersion: 0.03, Hair: 0.1}
	}
	return glassTuning{Tint: 1, Thin: 0.5, Dense: 0.8, Blur: 2, Sat: 1.6, Bri: 1.06, Rim: 30, Edge: 1.3, Dispersion: 0.03, Hair: 0.11}
}

// 磨砂不吃用户调参：只铺底色加重模糊，没有折射、色散和内侧细线。
// 液态玻璃在深色底上靠折射边和细线勾出轮廓，磨砂没有，故深色底色提亮到能和页面分开。
func frostTuning(dark bool) glassTuning {
	v := glassDefaults(dark)
	v.Rim, v.Edge, v.Dispersion, v.Hair = 0, 0, 0, 0
	v.Sat, v.Bri, v.Blur = 1.2, 1, 12
	if dark {
		// 无 GPU 的降级画法不按背后亮度补底色，Dense 要够白底上浅色字的 4.5:1
		v.Tint, v.Dense = 0.2, 0.72
	}
	return v
}

// 导航与浮层玻璃的材质，顺序同 glassStyles。
type glassStyle uint8

const (
	glassLiquid glassStyle = iota
	glassMygo              // mygo 自带的 glass.Glass
	glassFrost
	glassSolid
)

// [0] 浅色、[1] 深色；glassRev 递增以触发未重建元素的材质重绘。
var (
	glassTuned    = [2]glassTuning{glassDefaults(false), glassDefaults(true)}
	glassStyleNow glassStyle
	glassRev      int
)

func setGlassStyle(s glassStyle) {
	glassStyleNow = s
	glassRev++
}

func setGlassTuning(dark bool, v glassTuning) {
	glassTuned[b2i(dark)] = v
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
	ink     [3]float32 // 固定字色，用于计算 4.5:1 保底底色下限
}

func glassLookFor(dark bool, s glassStyle) glassLook {
	v := glassTuned[b2i(dark)]
	if s == glassFrost {
		v = frostTuning(dark)
	}
	if dark {
		return glassLook{v, 0.28, [3]float32{245, 245, 247}}
	}
	return glassLook{v, 0.12, [3]float32{29, 29, 31}}
}

// 边缘折射参考 lumno lens.js；短边不足 lensMin 时无平坦中心区，不做折射弯曲。
const (
	lensRimShare = 3.5
	lensPower    = 2.6
	lensMin      = 32
)

func (l glassLook) rimFor(side float32) float32 {
	if side < lensMin {
		return 0
	}
	return min(l.Rim, side/lensRimShare)
}

type glassShape struct {
	platter    ui.Rect
	radii      [4]float32 // 左上、右上、右下、左下
	drop       ui.Rect
	dropRadius float32
	merge      float32
}

func paintGlass(p *ui.Painter, area ui.Rect, sh glassShape, l glassLook, hover float32, on ui.Color) {
	hairK := 1 + 0.5*hover
	bri := l.Bri + 0.02*hover
	hair := l.Hair
	if p.Preferences().HighContrast {
		hair = min(hair+0.3, 1)
	}
	// 取样框取 platter 与 drop 的并集：初开时按按钮取样，开好后水滴沉入面板则与面板一致
	sample := sh.platter
	if sh.drop.W > 0 && sh.drop.H > 0 {
		x0, y0 := min(sample.X, sh.drop.X), min(sample.Y, sh.drop.Y)
		x1, y1 := max(sample.X+sample.W, sh.drop.X+sh.drop.W), max(sample.Y+sample.H, sh.drop.Y+sh.drop.H)
		sample = ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	rim := l.rimFor(min(sample.W, sample.H))
	var onTint [4]float32
	if on.A > 0 {
		c, _ := p.EffectColor(on)
		onTint = c
		onTint[3] = min(onTint[3]*0.88*(1+0.1*hover), 1)
	}
	rect := func(r ui.Rect) []float32 { return []float32{r.X, r.Y, r.W, r.H} }
	glassShader.Draw(p, area, shader.Options{
		Uniforms: map[string]any{
			"Platter":      rect(sh.platter),
			"PlatterRadii": sh.radii[:],
			"Drop":         rect(sh.drop),
			"DropRadius":   sh.dropRadius,
			"Merge":        sh.merge,
			"Sample":       rect(sample),
			"Rim":          rim,
			"Shift":        l.Edge * rim,
			"Power":        float32(lensPower),
			"Dispersion":   l.Dispersion,
			"Tone":         []float32{l.Sat, 1, bri},
			"Tint":         []float32{l.Tint, l.Tint, l.Tint},
			"TintLevel":    l.Tint,
			"Density":      []float32{l.Thin, l.Dense},
			"Ink":          inkTarget(l.ink),
			"Lines":        []float32{min(hair*hairK, 1), l.outline},
			"OnTint":       onTint[:],
		},
		BackdropBlur: l.Blur,
	})
}

// 解析满足 4.5:1 对比度的目标灰度阈值，返回 [阈值灰度, 是否浅色字]。
func inkTarget(ink [3]float32) []float32 {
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
		return []float32{float32(g), 1}
	}
	return []float32{float32(g), 0}
}

var glassShader = shader.MustCompile(`package main

var Platter vec4
var PlatterRadii vec4
var Drop vec4
var DropRadius float
var Merge float
var Sample vec4
var Rim float
var Shift float
var Power float
var Dispersion float
var Tone vec3
var Tint vec3
var TintLevel float
var Density vec2
var Ink vec2
var Lines vec2
var OnTint vec4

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
	h := r.zw / 2
	rd := min(rad, min(h.x, h.y))
	q := abs(p-r.xy-h) - (h - vec2(rd, rd))
	return length(max(q, vec2(0, 0))) + min(max(q.x, q.y), 0.0) - rd
}

func sdPlatter(p vec2) float {
	return sdBox(p, Platter, cornerRadius(p-Platter.xy-Platter.zw/2, PlatterRadii))
}

func smin(a float, b float, k float) float {
	if k <= 0.0 {
		return min(a, b)
	}
	h := clamp(0.5+0.5*(b-a)/k, 0.0, 1.0)
	return mix(b, a, h) - k*h*(1.0-h)
}

func hasDrop() bool {
	return Drop.z > 0.0 && Drop.w > 0.0
}

func field(p vec2) float {
	a := sdPlatter(p)
	if !hasDrop() {
		return a
	}
	return smin(a, sdBox(p, Drop, DropRadius), Merge)
}

// 圆角折射照 lumno 的 lens.js：透镜带里的等深线是外轮廓往里收的圆角，深度 d（0 外沿到 1 带的内沿）处
// 圆角半径 contourR。圆角比边宽小时，往里的等深线圆角不是缩没了（那样在对角线上弯折方向会突然转 90°，
// 色散一照就是一道缝），而是放大到跟边宽一样圆，弯折转过拐角才是平滑的。
func contourR(d float, r float, b float) float {
	if r >= b {
		return r - d*b
	}
	return (1 - d) * (r + (b-r)*d*(2-d))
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
	if within(x, y, 1, r, b) {
		return vec3(0)
	}
	depth := 0.0
	if within(x, y, 0, r, b) {
		// 14 次二分精度已小于 1 像素
		lo := 0.0
		hi := 1.0
		for i := 0; i < 14; i++ {
			mid := (lo + hi) / 2
			if within(x, y, mid, r, b) {
				lo = mid
			} else {
				hi = mid
			}
		}
		depth = lo
	}
	s := pow(1-depth, Power)
	cr := contourR(depth, r, b)
	cn := depth*b + cr
	if x < cn && y < cn && cr > 0 {
		v := vec2(cn-x, cn-y)
		l := length(v)
		if l > 0 {
			return vec3(v/l*s, s)
		}
	}
	if x < y {
		return vec3(s, 0, s)
	}
	return vec3(0, s, s)
}

// 仅面板区域用圆角等深线折射，与水滴粘连处改用场梯度以免接缝。
func lensAt(p vec2, t float) vec2 {
	if Rim <= 0 {
		return vec2(0)
	}
	alone := !hasDrop() || sdBox(p, Drop, DropRadius)-sdPlatter(p) > Merge
	if alone {
		h := Platter.zw / 2
		q := p - Platter.xy - h
		r := min(cornerRadius(q, PlatterRadii), min(h.x, h.y))
		b := min(Rim, min(h.x, h.y))
		local := max(h-abs(q), vec2(0))
		bend := cornerBend(local.x, local.y, r, b)
		return -sign(q) * bend.xy * Shift
	}
	if t >= Rim {
		return vec2(0)
	}
	e := 1.0 / pixelScale()
	n := vec2(field(p+vec2(e, 0))-field(p-vec2(e, 0)), field(p+vec2(0, e))-field(p-vec2(0, e)))
	l := length(n)
	if l < 0.00001 {
		return vec2(0)
	}
	return -n / l * Shift * pow(1.0-t/Rim, Power)
}

func luma(c vec3) float {
	return dot(c, vec3(0.299, 0.587, 0.114))
}

func chroma(c vec3) float {
	return max(c.r, max(c.g, c.b)) - min(c.r, min(c.g, c.b))
}

// 采样背后 5×3 点并剔除最暗/最亮各两点求截尾均值（lumno adapt.js），返回 (density, keep, need)。
func adapt() vec3 {
	sum := vec3(0)
	lo0 := vec4(0, 0, 0, 2)
	lo1 := vec4(0, 0, 0, 2)
	hi0 := vec4(0, 0, 0, -1)
	hi1 := vec4(0, 0, 0, -1)
	for j := 0; j < 3; j++ {
		for i := 0; i < 5; i++ {
			at := Sample.xy + Sample.zw*vec2(0.18+0.16*float(i), 0.24+0.26*float(j))
			// lumno 采样缩至 1/8 的壁纸，此处背景仅模糊 2px，故每点再取四角平均以免封面细节误判为高花纹度
			c := (backdropSample(at+vec2(-3, -3)).rgb + backdropSample(at+vec2(3, -3)).rgb +
				backdropSample(at+vec2(-3, 3)).rgb + backdropSample(at+vec2(3, 3)).rgb) / 4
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
	spread := texture / 2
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
	return clamp(vec3(l)+(c-vec3(l))*s, vec3(0), vec3(1))
}

func tone(c vec3, keep float) vec3 {
	c = saturateBy(c, Tone.x)
	c = clamp((c-vec3(0.5))*Tone.y+vec3(0.5), vec3(0), vec3(1))
	c = clamp(c*Tone.z, vec3(0), vec3(1))
	return saturateBy(c, keep)
}

func Fragment(dst vec4, pos vec2) vec4 {
	d := field(pos)
	ps := pixelScale()
	a := clamp(0.5-d*ps, 0.0, 1.0)
	ring := clamp(0.5-(d-0.5)*ps, 0.0, 1.0) - a
	if a <= 0.0 {
		return vec4(0, 0, 0, Lines.y*ring)
	}
	t := max(-d, 0.0)
	ad := adapt()
	var c vec3
	k := vec2(0)
	if t < Rim+1 {
		k = lensAt(pos, t)
	}
	if k.x != 0 || k.y != 0 {
		r := backdropSample(pos + k*(1+Dispersion)).r
		g := backdropSample(pos + k).g
		b := backdropSample(pos + k*(1-Dispersion)).b
		c = vec3(r, g, b)
	} else {
		c = backdropSample(pos).rgb
	}
	c = tone(c, ad.y)
	tintA := min(0.95, max(ad.z, Density.x+(Density.y-Density.x)*ad.x))
	c = mix(c, Tint, tintA)
	c = mix(c, OnTint.rgb, OnTint.a)
	c = mix(c, vec3(1), Lines.x*clamp(0.5-(t-0.5)*ps, 0.0, 1.0))
	return vec4(c*a, a) + vec4(0, 0, 0, Lines.y*ring)
}
`)
