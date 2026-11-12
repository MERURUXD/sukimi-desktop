package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// liquid 是全应用的玻璃：导航层的浮层（navGlass）和胶囊按钮（glassButton）都用它。
// 材质照 lumno 的液态玻璃（kubai087/glasswork，MIT，许可证见第三方清单）：背后轻轻模糊，
// 饱和度和亮度拉高，玻璃从背后取色而不发白；边缘一圈把背后往里弯、带很淡的色散。
// 只用一圈很淡的细线勾轮廓，不要 lumno 的边缘光。底色浓度跟着背后走（lumno 的 adapt.js）：背后越花越浓，越艳越少拉饱和度，
// 并且不低于让字够 4.5:1 的那一档。这些都在着色器里按背后的画面现算，不用把画面读回来。
// 字色读不到着色器算的结果，所以不像 lumno 那样随背后换深浅，跟主题走，靠底色下限保证看得清。
// 变形时的粘连玻璃（googlass.go）用同一个着色器，两边画得一样，切换那一下才不跳。
type liquid struct {
	tint        ui.Color // 选中时染的灰，按透明度混进去
	interactive bool
	grow, hover float32 // 按下胀大、悬停的程度，0 到 1
	gone        float32 // 淡出了多少：0 是整块玻璃，1 是没有。吸顶条吸住、松开时过渡用，零值就是平常的玻璃
	rev         int     // glassRev：参数改了，材质跟着变，元素才会重画
}

type liquidPressKey struct{}
type liquidHoverKey struct{}

// BuildMaterial 跟着元素的按下、悬停走，150 / 120 毫秒。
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
		// 按下时左右胀 1.1、上下胀 0.45 DIP，跟 mygo glass 量的 macOS 一样
		dx, dy := 1.1*g.grow, 0.45*g.grow
		box = ui.Rect{X: box.X - dx, Y: box.Y - dy, W: box.W + 2*dx, H: box.H + 2*dy}
		for i := range radii {
			if radii[i] > 0 {
				radii[i] += dy
			}
		}
	}
	if p.Preferences().ReduceTransparency {
		// 系统要求减少透明：换成不透明的面
		c := p.Theme().Surface
		if g.tint.A > 0 {
			c = c.Mix(g.tint, float32(g.tint.A)/255*0.88)
		}
		c.A = uint8(float32(c.A) * (1 - g.gone))
		p.FillRadii(box, radii, c)
		return
	}
	if !p.Accelerated() && !glassShaderOnCPU {
		paintGlassCheap(p, box, radii, g.hover, g.tint, 1-g.gone)
		return
	}
	// 外侧那圈暗线画在盒子外面半个 DIP，着色器多画出 glassPad
	area := ui.Rect{X: box.X - glassPad, Y: box.Y - glassPad, W: box.W + 2*glassPad, H: box.H + 2*glassPad}
	shape := ui.Rect{X: glassPad, Y: glassPad, W: box.W, H: box.H}
	paintGlass(p, area, glassShape{platter: shape, radii: radii}, g.hover, g.tint, 1-g.gone)
}

// String 给检查器看。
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

// glassPad 是着色器在玻璃外多画的一圈，放外侧暗线。
const glassPad = 1

// glassShaderOnCPU 让没有 GPU 时（测试、虚拟机）也跑 glassShader。它在 CPU 上逐像素解释执行，
// 每个像素还要读背后几十次，铺满侧栏、吸顶条要几秒一帧，所以平时换成 paintGlassCheap；
// 只有玻璃自己的测试打开它。
var glassShaderOnCPU = false

// paintGlassCheap 是没有 GPU 时的玻璃：用 mygo glass 的效果（CPU 上是原生 Go，快），
// 调色、底色、折射照同一套数值换算，底色按最浓那档（不读背后，宁可浓也要看得清），没有色散。
func paintGlassCheap(p *ui.Painter, box ui.Rect, radii [4]float32, hover float32, on ui.Color, amount float32) {
	l := glassLookFor(p.Theme().Dark)
	// 这个效果没有整体透明度，淡出时把各项都往「什么都不做」收：底色、细线、模糊、折射归零，调色归一
	l.Dense, l.Hair, l.Blur, l.Edge = l.Dense*amount, l.Hair*amount, l.Blur*amount, l.Edge*amount
	l.Sat, l.Bri = lerp(1, l.Sat, amount), lerp(1, l.Bri, amount)
	bri := l.Bri + 0.02*hover
	rim := l.rimFor(min(box.W, box.H))
	// 底色和选中的灰两层合成一层：先混底色 a1，再混灰 a2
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
	// glass 的调色：亮度从 low 到 high、颜色离亮度拉开 (high-low)×saturation 倍；
	// CSS 的 brightness(b) saturate(s) 就是 low 0、high b、saturation s
	p.Effect(glass.Effect, box, radii, l.Blur*s, [5][4]float32{
		{rim * s, l.Edge * rim * s, min(l.Hair*(1+0.5*hover), 1), 1},
		tint,
		{0, bri, 1, l.Sat},
		{-0.7071, -0.7071},
		tint,
	})
}

// glassTuning 是设置 › 外观里能调的玻璃参数，深浅色各一套，存在配置里。长度按 DIP。
type glassTuning struct {
	Tint       float32 `json:"tint"`       // 底色的灰：1 是白
	Thin       float32 `json:"thin"`       // 背后最素时底色浓度
	Dense      float32 `json:"dense"`      // 背后最花时底色浓度
	Blur       float32 `json:"blur"`       // 背后模糊
	Sat        float32 `json:"sat"`        // 饱和度，按 CSS saturate
	Bri        float32 `json:"bri"`        // 亮度，按 CSS brightness
	Rim        float32 `json:"rim"`        // 折射边宽上限；小块收到短边的 1/3.5
	Edge       float32 `json:"edge"`       // 最外沿往里取几个边宽处的画面
	Dispersion float32 `json:"dispersion"` // 红光多弯、蓝光少弯的比例
	Hair       float32 `json:"hair"`       // 内侧那圈亮细线
}

// glassDefaults 是两种主题的默认值。起点是 lumno（glasswork 的 glass.css），之后用户在设置 › 外观 › 玻璃里
// 对着真窗口手调（11-11）：去掉边缘光；底色比 lumno 浓得多，浅色才不会太通透、深色按钮才和底色分得开；
// 模糊留在 lumno 的 2；折射边宽 30、强度 1.3；色散 0.03。深色背后素时底色反而比背后花时浓（0.8 对 0.68）也是手调的结果。
func glassDefaults(dark bool) glassTuning {
	if dark {
		return glassTuning{Tint: 0.12, Thin: 0.8, Dense: 0.68, Blur: 2, Sat: 1.6, Bri: 1, Rim: 30, Edge: 1.3, Dispersion: 0.03, Hair: 0.1}
	}
	return glassTuning{Tint: 1, Thin: 0.5, Dense: 0.8, Blur: 2, Sat: 1.6, Bri: 1.06, Rim: 30, Edge: 1.3, Dispersion: 0.03, Hair: 0.11}
}

// glassTuned 是现在用的参数（[0] 浅色、[1] 深色），从配置读进来，设置页里改了直接写这里。
// glassRev 每改一次加一，带进材质里，好让没重建的玻璃也重画。
var (
	glassTuned = [2]glassTuning{glassDefaults(false), glassDefaults(true)}
	glassRev   int
)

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

// glassLook 是画一块玻璃要的全部数值：能调的，加上不让调的外侧暗线和字色。
type glassLook struct {
	glassTuning
	outline float32    // 外侧半个 DIP 的暗线
	ink     [3]float32 // 玻璃上的字，按它算底色下限
}

func glassLookFor(dark bool) glassLook {
	if dark {
		return glassLook{glassTuned[1], 0.28, [3]float32{245, 245, 247}}
	}
	return glassLook{glassTuned[0], 0.12, [3]float32{29, 29, 31}}
}

// 边缘折射照 lumno 的 lens.js：边宽小块收到短边的 1/3.5，往里按 (1-深度)^2.6 减弱；
// 短边不到 32 的太小，没有平的中间，不弯。
const (
	lensRimShare = 3.5
	lensPower    = 2.6
	lensMin      = 32
)

// rimFor 是短边 side 的一块玻璃的折射边宽。
func (l glassLook) rimFor(side float32) float32 {
	if side < lensMin {
		return 0
	}
	return min(l.Rim, side/lensRimShare)
}

// glassShape 是玻璃的形状，相对着色器画的那块：一块圆角矩形，或者再粘上一颗水滴（googlass.go）。
type glassShape struct {
	platter    ui.Rect
	radii      [4]float32 // 左上、右上、右下、左下
	drop       ui.Rect
	dropRadius float32
	merge      float32
}

// paintGlass 用 glassShader 在 area 里画玻璃。hover 是悬停的程度，on 是选中时染的灰，amount 是整块的不透明度（平常 1）。
func paintGlass(p *ui.Painter, area ui.Rect, sh glassShape, hover float32, on ui.Color, amount float32) {
	l := glassLookFor(p.Theme().Dark)
	// 悬停：细线亮一点、整块微微提亮，跟 mygo 的可交互玻璃一样
	hairK := 1 + 0.5*hover
	bri := l.Bri + 0.02*hover
	hair := l.Hair
	if p.Preferences().HighContrast {
		hair = min(hair+0.3, 1)
	}
	// 取样范围是两块的外接框：刚开时面板藏在水滴（按钮）里，取样跟按钮一样；开好时水滴沉进面板，跟面板一样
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
			"Amount":       amount,
		},
		BackdropBlur: l.Blur,
	})
}

// inkTarget 是字（0～255 的灰）要跟底下有 4.5:1 时底下的灰：深色字要底下至少这么亮，浅色字至多这么亮。
// 返回 (那一档的灰, 是否浅色字)。照 lumno 的 tintFloor，只是二分换成了直接解。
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
	// 相对亮度换回 sRGB 的灰
	g := lg * 12.92
	if lg > 0.0031308 {
		g = 1.055*math.Pow(lg, 1/2.4) - 0.055
	}
	if light {
		return []float32{float32(g), 1}
	}
	return []float32{float32(g), 0}
}

// glassShader 画玻璃：形状、读背后定底色浓度、透镜与色散、CSS filter 那一串调色、底色、内外两圈细线。
// 形状是一块圆角矩形，或者跟水滴平滑地合成一块（Drop 宽高为 0 时没有水滴）。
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
var Amount float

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

// within 是离拐角两条边 x、y 的一点是否在深度 d 那条等深线里面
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

// cornerBend 是离拐角两条边 x、y 的一点往里弯的方向（相对拐角，指向里面）和强度
func cornerBend(x float, y float, r float, b float) vec3 {
	if within(x, y, 1, r, b) {
		return vec3(0)
	}
	depth := 0.0
	if within(x, y, 0, r, b) {
		// 等深线一层套一层，二分找到这一点在哪一层；14 次比一个像素还细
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

// lensAt 是这一点往里弯多少（DIP 的位移，不含色散）。只有面板一块的地方按圆角等深线算；
// 跟水滴粘连处取合起来的形状的法线，强度按离边的距离。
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

// 读背后 5×3 个点，去掉最暗、最亮各两个求平均（lumno 的 adapt.js）：
// 返回底色浓度、留下几成饱和度、字要的底色下限
func adapt() vec3 {
	sum := vec3(0)
	lo0 := vec4(0, 0, 0, 2)
	lo1 := vec4(0, 0, 0, 2)
	hi0 := vec4(0, 0, 0, -1)
	hi1 := vec4(0, 0, 0, -1)
	for j := 0; j < 3; j++ {
		for i := 0; i < 5; i++ {
			at := Sample.xy + Sample.zw*vec2(0.18+0.16*float(i), 0.24+0.26*float(j))
			// lumno 读的是缩到 1/8 的壁纸，每个点约是 8 像素见方的平均；这里背后只模糊了 2，
			// 每个点再取四角平均，不然封面的细节会被当成背后很花，底色一下就浓了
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
	// 浅色字看最亮处，深色字看最暗处；底色混进去多少，那里才够 4.5:1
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

// CSS 的 saturate、contrast、brightness、saturate(keep)，每步都截到 0～1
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
	// 外侧半个 DIP 的暗线
	ring := clamp(0.5-(d-0.5)*ps, 0.0, 1.0) - a
	if a <= 0.0 {
		return vec4(0, 0, 0, Lines.y*ring) * Amount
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
	// 内侧一圈很淡的细线
	c = mix(c, vec3(1), Lines.x*clamp(0.5-(t-0.5)*ps, 0.0, 1.0))
	// 预乘过的颜色整个乘上 Amount，盖回去就是和背后原样的画面按比例混
	return (vec4(c*a, a) + vec4(0, 0, 0, Lines.y*ring)) * Amount
}
`)
