package main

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

// liquid 材质参考 lumno（kubai087/glasswork，MIT，许可证见第三方清单），去掉了边缘光；
// 无法从着色器回读结果来动态切字色，故字色随主题固定，在着色器内按背后亮度保底 4.5:1 对比度。
// 须与形变材质（morph_material.go）共用同一着色器与参数，避免切换跳变。
type liquid struct {
	tint        mygostyle.Color
	interactive bool
	grow, hover float32
	rev         int // 关联 glassRev，调参后触发材质重绘
	role        glassRole
	optics      *glassOpticsParams
}

// AttachMaterial 给可交互的玻璃每个元素各自的悬停与按下补间。
func (g liquid) AttachMaterial(ui.Element) ui.Material {
	g.rev = glassRev
	if !g.interactive {
		return g
	}
	return &liquidTouch{liquid: g}
}

type liquidTouch struct {
	liquid
	press, over tween
}

func (g *liquidTouch) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	press, over := float32(0), float32(0)
	if p.Pressed() {
		press = 1
	}
	if p.Hovered() {
		over = 1
	}
	now, jump := p.Now(), kitPainterPrefs(p).ReduceMotion
	frame := g.liquid
	frame.grow = g.press.at(press, 150*time.Millisecond, now, jump)
	frame.hover = g.over.at(over, 120*time.Millisecond, now, jump)
	if g.press.moving() || g.over.moving() {
		p.RepaintNext()
	}
	frame.PaintMaterial(p, box, radii)
}

// tween 沿 ui.EaseOut 从改目标时的值走向目标。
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
	case style == glassSolid || kitPainterPrefs(p).ReduceTransparency:
		paintSolid(p, box, radii, g.interactive, g.tint, g.hover)
	case style == glassMygo:
		paintStandardGlassSingle(p, box, radii, g.hover, g.tint)
	case !p.Accelerated() && !glassShaderOnCPU:
		paintGlassCheap(p, box, radii, glassLookFor(p.Theme().Dark, style), g.hover, g.tint)
	default:
		// 外侧暗线画在盒子外 0.5 DIP，着色器区域外扩 glassPad
		area := ui.Rect{X: box.X - glassPad, Y: box.Y - glassPad, W: box.W + 2*glassPad, H: box.H + 2*glassPad}
		shape := ui.Rect{X: glassPad, Y: glassPad, W: box.W, H: box.H}
		paintLiquidGlass(p, area, glassShape{
			platter: shape, radii: radii, platterTint: g.tint, alpha: 1, frost: style == glassFrost,
			role: g.role, optics: g.optics,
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

// compositeOpaque 按 mygo 栅格混合舍入把半透明前景色叠到不透明底色上，保持 Alpha=255。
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

// solidSurfaceColor 计算实底面板或按钮叠完 fillColor、选中染灰与悬停淡色后的最终不透明实色。
// 面板同首页卡片比页面亮一档；按钮再叠一层分段控件的灰，放在页面和实底条上都分得开。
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

// 测试开关：无 GPU 时着色器在 CPU 上逐像素解释执行、帧耗较高，平时走快速降级路径。
var glassShaderOnCPU = false

// 测试开关：无 GPU 时只把玻璃着色器裁剪到断言要取样的区域，背后图仍按整块区域捕获模糊，
// 取样像素与整帧渲染逐位一致，避免在未读像素上逐点解释着色器。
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

// surfaceHover 是全应用的悬停淡色（列表行、侧栏项、玻璃胶囊共用）：浅色压暗、深色提亮。
func surfaceHover(dark bool) mygostyle.Color {
	if dark {
		return mygostyle.RGBA(255, 255, 255, 0.08)
	}
	return mygostyle.RGBA(0, 0, 0, 0.055)
}

// glassStateTint 合成玻璃胶囊的状态染色：选中染灰按 0.88 叠，悬停再盖一层 glassHoverWash。
// 悬停只有选中的三分之一左右，不会被误认成选中；亮度微调在白玻璃上会被截顶、看不出来，故靠这层淡色。
// 形变时水滴随按钮的悬停量一起变，与按钮本身同步。
func glassStateTint(dark bool, tint mygostyle.Color, hover float32) mygostyle.Color {
	out := tint.Alpha(0.88)
	if hover <= 0 {
		return out
	}
	return overStraight(glassHoverWash(dark).Alpha(min(hover, 1)), out)
}

// glassHoverWash 是玻璃胶囊悬停时盖的淡色。深色同 surfaceHover 提亮；浅色白玻璃若压暗到 surfaceHover
// 那么多就与 #efefef 画布同色、轮廓溶掉，故只压 3.5%，再由 paintLiquidGlass 把外侧暗线加深一倍守住轮廓。
func glassHoverWash(dark bool) mygostyle.Color {
	if dark {
		return surfaceHover(true)
	}
	return mygostyle.RGBA(0, 0, 0, 0.035)
}

// overStraight 按直通 Alpha 把 top 盖到可能半透明的 bottom 上。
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

// standardTintRGBA 是标准玻璃的选中染灰：照 mygo glass.Glass，悬停只把染灰加深一成，不叠 surfaceHover。
func standardTintRGBA(p *ui.Painter, c mygostyle.Color, hover float32) [4]float32 {
	if c.A == 0 {
		return [4]float32{}
	}
	out, _ := p.EffectColor(c)
	out[3] = min(out[3]*0.88*(1+0.1*hover), 1)
	return out
}

// glassTintRGBA 是 glassStateTint 的直通 RGBA，供液态 / 磨砂着色器与无 GPU 降级使用。
func glassTintRGBA(p *ui.Painter, c mygostyle.Color, hover float32) [4]float32 {
	st := glassStateTint(p.Theme().Dark, c, hover)
	if st.A == 0 {
		return [4]float32{}
	}
	out, _ := p.EffectColor(st)
	return out
}

// 无 GPU 降级绘制：基于原生 Go 实现的 mygo glass 效果，不采样背景故直接按 Dense 保底，无色散。
func paintGlassCheap(p *ui.Painter, box ui.Rect, radii [4]float32, l glassLook, hover float32, on mygostyle.Color) {
	bri := l.Bri + 0.02*hover
	rim := l.rimFor(min(box.W, box.H))
	// 先叠底色 a1 再叠选中灰 a2，合成单层预乘 tint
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

// 折射带宽沿用 lumno lens.js 的取法；短边不足 lensMin 时无平坦中心区，不做折射弯曲。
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
	platter     ui.Rect
	radii       [4]float32 // 左上、右上、右下、左下
	drop        ui.Rect
	dropRadius  float32
	merge       float32
	platterTint mygostyle.Color
	dropTint    mygostyle.Color
	styleMix    float32
	alpha       float32
	frost       bool
	role        glassRole
	optics      *glassOpticsParams
}

func paintLiquidGlass(p *ui.Painter, area ui.Rect, sh glassShape, l glassLook, hover float32) {
	alpha := min(max(sh.alpha, 0), 1)
	if area.W <= 0 || area.H <= 0 || sh.platter.W <= 0 || sh.platter.H <= 0 || alpha <= 0.001 {
		return
	}
	hairK := 1 + 0.5*hover
	bri := l.Bri + 0.02*hover
	sample := glassSampleRect(sh.platter, sh.drop)
	hasDrop := sh.drop.W > 0 && sh.drop.H > 0
	baseRim := l.rimFor(min(sample.W, sample.H))
	opt := activeGlassOptics(sh.optics, sh.role, p.Theme().Dark, sh.styleMix, hasDrop)
	res := resolveOptics(opt, min(sample.W, sample.H), l, baseRim, sh.frost)
	hair := res.hair
	if kitPainterPrefs(p).HighContrast {
		hair = min(hair+0.3, 1)
	}
	plHover := hover
	if hasDrop {
		plHover = 0
	}
	plTint := glassTintRGBA(p, sh.platterTint, plHover)
	drTint := glassTintRGBA(p, sh.dropTint, hover)
	ink := inkTarget(l.ink)
	if !p.Theme().Dark {
		l.outline *= 1 + hover
	}

	// 将绘制边界（drawClip）与 GPU 背景捕获边界（captureArea）解耦：
	// 当跨边界折射或外部环境反射需要读取轮廓外像素时，外扩 captureArea 让 MyGo BackdropOf 捕获更大背景纹理，
	// 同时用硬件 Scissor 级矩形 Clip 收紧绘制区，避免对外扩边距逐像素执行片元着色器。
	drawArea := area
	shLocal := sh
	sampleLocal := sample
	if res.captureMargin > 0 {
		m := res.captureMargin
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
	fillLiquidGlassValues(v, shLocal, l, res, sampleLocal, hair, hairK, bri, ink, plTint, drTint, alpha)
	opts := shader.Options{
		Values:       v,
		BackdropBlur: res.blur,
	}
	if len(glassTestClips) > 0 {
		drawClip := drawArea
		if res.captureMargin > 0 {
			drawClip = ui.Rect{X: area.X - 1, Y: area.Y - 1, W: area.W + 2, H: area.H + 2}
		}
		drawGlassShaderClipped(p, glassShader, drawArea, opts, drawClip)
	} else if res.captureMargin > 0 {
		drawClip := ui.Rect{X: area.X - 1, Y: area.Y - 1, W: area.W + 2, H: area.H + 2}
		p.Clip(drawClip, 0, func() {
			glassShader.Draw(p, drawArea, opts)
		})
	} else {
		glassShader.Draw(p, drawArea, opts)
	}
	glassValuesPool.Put(v)
}

// glassSampleRect 是自适应底色的取样框，取 platter 与 drop 的并集：初开时按按钮取样，开好后水滴沉入面板则与面板一致。
func glassSampleRect(platter, drop ui.Rect) ui.Rect {
	if drop.W <= 0 || drop.H <= 0 {
		return platter
	}
	x0, y0 := min(platter.X, drop.X), min(platter.Y, drop.Y)
	x1, y1 := max(platter.X+platter.W, drop.X+drop.W), max(platter.Y+platter.H, drop.Y+drop.H)
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func fillLiquidGlassValues(v *shader.Values, sh glassShape, l glassLook, res resolvedOptics, sample ui.Rect, hair, hairK, bri float32, ink [2]float32, plTint, drTint [4]float32, alpha float32) {
	v.Vec4(uGlassPlatter, sh.platter.X, sh.platter.Y, sh.platter.W, sh.platter.H).
		Vec4(uGlassPlatterRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
		Vec4(uGlassDrop, sh.drop.X, sh.drop.Y, sh.drop.W, sh.drop.H).
		Float(uGlassDropRadius, sh.dropRadius).
		Float(uGlassMerge, sh.merge).
		Vec4(uGlassSample, sample.X, sample.Y, sample.W, sample.H).
		Float(uGlassRim, res.rim).
		Float(uGlassShift, res.shift).
		Float(uGlassDispersion, res.dispersion).
		Vec3(uGlassTone, res.sat, 1, bri).
		Vec3(uGlassTint, l.Tint, l.Tint, l.Tint).
		Float(uGlassTintLevel, l.Tint).
		Vec2(uGlassDensity, res.thin, res.dense).
		Vec2(uGlassInk, ink[0], ink[1]).
		Vec2(uGlassLines, min(hair*hairK, 1), l.outline).
		Vec4(uGlassPlatterTint, plTint[0], plTint[1], plTint[2], plTint[3]).
		Vec4(uGlassDropTint, drTint[0], drTint[1], drTint[2], drTint[3]).
		Float(uGlassStyleMix, min(max(sh.styleMix, 0), 1)).
		Float(uGlassAlpha, alpha).
		Bool(uGlassFrostMode, sh.frost).
		Vec4(uGlassOpticsFlags, res.flags[0], res.flags[1], res.flags[2], res.flags[3]).
		Vec4(uGlassOpticsRefract, res.refract[0], res.refract[1], res.refract[2], res.refract[3]).
		Vec4(uGlassOpticsReflect, res.reflectGeom[0], res.reflectGeom[1], res.reflectGeom[2], res.reflectGeom[3]).
		Vec4(uGlassOpticsReflectGain, res.reflectGain[0], res.reflectGain[1], res.reflectGain[2], res.reflectGain[3]).
		Vec4(uGlassOpticsDualGlow, res.dualGlow[0], res.dualGlow[1], res.dualGlow[2], res.dualGlow[3]).
		Vec4(uGlassOpticsMultiSample, res.multiSample[0], res.multiSample[1], res.multiSample[2], res.multiSample[3]).
		Float(uGlassBodyTaps, res.bodyTaps)
}

// 解析满足 4.5:1 对比度的目标灰度阈值，返回 [阈值灰度, 是否浅色字]。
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
var OpticsFlags vec4
var OpticsRefract vec4
var OpticsReflect vec4
var OpticsReflectGain vec4
var OpticsDualGlow vec4
var OpticsMultiSample vec4
var BodyTaps float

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

// snellLens 是深度 d（0 外沿到 1 带的内沿）处的弯折量，外沿为 1。
// 当曲率幂次=4、折射率=1.5 时精确退化为原版 squircle 曲线（与 mygo plugins/glass 同源）；
// 其余参数下按广义超椭圆截面 (1 - u^p)^(1/p) 与 Snell 定律求偏折角并按掠射极限 sqrt(ior²-1) 归一化。
func snellLens(d float) float {
	if d >= 1.0 {
		return 0.0
	}
	u := 1.0 - max(d, 0.0)
	p := OpticsRefract.x
	ior := OpticsRefract.y
	if p <= 0.0 {
		p = 4.0
	}
	if ior <= 1.01 {
		ior = 1.5
	}
	var a float
	var b float
	if abs(p-4.0) < 0.01 {
		v := max(1.0-u*u*u*u, 0.0)
		a = sqrt(v * sqrt(v))
		b = u * u * u
	} else {
		up := pow(max(u, 0.00001), p)
		v := max(1.0-up, 0.0)
		a = pow(max(v, 0.000001), 1.0-1.0/p)
		if v <= 0.0 {
			a = 0.0
		}
		b = pow(max(u, 0.00001), p-1.0)
	}
	n := sqrt(a*a + b*b)
	if n <= 0.00001 {
		return 0.0
	}
	s := b / n
	c := a / n
	st := s / ior
	ct := sqrt(max(1.0-st*st, 0.0))
	norm := sqrt(max(ior*ior-1.0, 0.0001))
	return (s*ct - c*st) / (c*ct + s*st) / norm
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

// neckNormLen 是液桥混合法线的除数（Sessile 的 NORMAL_FLOOR）：颈部两侧法线相对、混合后几乎抵消，
// 直接归一化会让方向在鞍点翻转成一道接缝；长度不足 0.25 时不再放大，折射随之平滑减弱到 0。
func neckNormLen(n vec2) float {
	return max(length(n), 0.25)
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

// sampleBgSoft 在 MyGo 硬件 BackdropBlur 之上叠加 9 点各向同性高斯盘采样（中心 + 8 方向环），
// 利用高斯方差可加性实现双模糊：保持硬件低模糊折射边清晰的同时，让主体或外部环境光晕获得大半径奶油柔化。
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

// sampleBgGauss 在 MyGo 硬件模糊之上再做标准差 sigma（DIP）的高斯模糊：黄金角螺旋 BodyTaps 点，采样到 2.2 sigma。
// 等面积螺旋上第 i 点的高斯权重是 exp(-2.42 (i+0.5)/n)，与 sigma 无关，方向和权重都按递推算。
// 点数由 bodyGaussTaps 按 sigma 与基础模糊之比给出，保证点距不超过基础模糊的 2 倍。
func sampleBgGauss(p vec2, sigma float) vec3 {
	if sigma <= 0.35 {
		return sampleBg(p)
	}
	n := max(BodyTaps, 8.0)
	reach := sigma * 2.2
	dir := vec2(1.0, 0.0)
	rot := vec2(cos(2.39996323), sin(2.39996323))
	w := exp(-1.21 / n)
	decay := exp(-2.42 / n)
	sum := vec3(0.0, 0.0, 0.0)
	wsum := 0.0
	for i := 0; i < 64; i++ {
		if float(i) >= n {
			break
		}
		r := reach * sqrt((float(i)+0.5)/n)
		sum += sampleBg(p+dir*r) * w
		wsum += w
		w *= decay
		dir = vec2(dir.x*rot.x-dir.y*rot.y, dir.x*rot.y+dir.y*rot.x)
	}
	return sum / wsum
}

// 旋转 5 点高斯核（轴向/对角交替用于近/中/远三环，总计 15 tap 实现近似各向同性的锥形渐进模糊）。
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

func saturateLinear(c vec3, s float) vec3 {
	l := dot(c, vec3(0.2126, 0.7152, 0.0722))
	return max(vec3(l)+(c-vec3(l))*s, vec3(0.0, 0.0, 0.0))
}

func lumaLin(c vec3) float {
	return dot(c, vec3(0.2126, 0.7152, 0.0722))
}

func srgbToLinear(c vec3) vec3 {
	return pow(clamp(c, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0)), vec3(2.2, 2.2, 2.2))
}

func linearToSrgb(c vec3) vec3 {
	return pow(clamp(c, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0)), vec3(1.0/2.2, 1.0/2.2, 1.0/2.2))
}

// softClip3 保留正负号并对过大色差做平滑渐近压缩，在均匀背景下近乎恒等映射、在强反差边界避免脏色块与溢出。
func softClip3(v vec3, lim float) vec3 {
	if lim <= 0.001 {
		return vec3(0.0, 0.0, 0.0)
	}
	return v / (vec3(1.0, 1.0, 1.0) + abs(v)/lim)
}

// clampInside 把折射采样点投影回玻璃 SDF 内部（d <= 0），用于「仅内部折射」对照模式。
func clampInside(q vec2) vec2 {
	fi := fieldInfo(q)
	if fi.x > 0.0 {
		q -= fi.yz * fi.x
		fi2 := fieldInfo(q)
		if fi2.x > 0.0 {
			q -= fi2.yz * fi2.x
		}
	}
	return q
}

func sampleRefract(q vec2, allowCross bool) vec3 {
	if !allowCross {
		q = clampInside(q)
	}
	return sampleBg(q)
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
	// 实验双模糊/发光模式启用 C∞ 拐角平滑深度与法线；原版保持既有路径零回归。
	useSmoothOptics := OpticsRefract.z > 0.01 || OpticsRefract.w > 0.01 || OpticsDualGlow.x > 0.001 || OpticsFlags.z > 0.5
	tEff := t
	if useSmoothOptics {
		tEff = smoothFieldDepth(pos, info)
	}
	ad := adapt()
	var c vec3
	k := vec2(0.0, 0.0)
	if OpticsFlags.x > 0.5 && Rim > 0.0 && tEff < Rim+1.0 {
		if useSmoothOptics {
			sn := smoothFieldNormal(pos, info, Rim)
			s := snellLens(tEff / Rim)
			// 拐角对角处法线分量均接近 0.707，温和收敛 15% 位移防止强背景在圆角处径向捏紧
			cornerEase := 1.0 - 0.15*clamp(2.0*abs(sn.x*sn.y), 0.0, 1.0)
			k = sn * (Shift * s * OpticsFlags.w * cornerEase)
		} else {
			// lensAt 返回内弯位移（-n 方向）；OpticsFlags.w=-1 保持内弯，+1 转为外沿跨边界拉入。
			k = lensAt(pos, info) * (-OpticsFlags.w)
		}
	}
	allowCross := OpticsFlags.y > 0.5
	bodyExtra := OpticsRefract.z
	if k.x != 0.0 || k.y != 0.0 {
		r := sampleRefract(pos+k*(1.0+Dispersion), allowCross).r
		g := sampleRefract(pos+k, allowCross).g
		b := sampleRefract(pos+k*(1.0-Dispersion), allowCross).b
		c = vec3(r, g, b)
		// 主体柔化从折射带两成深处才开始接管：位移集中在外侧两三成，那里要读基础模糊的清晰背景。
		// 柔化取同一折射位置 pos+k，过渡里不会叠出一实一虚两层。
		if bodyExtra > 0.35 {
			bodyMix := smoothstep(0.2, 1.0, tEff/max(Rim, 10.0))
			if bodyMix > 0.01 {
				soft := sampleBgGauss(pos+k, bodyExtra)
				c = mix(c, soft, bodyMix)
			}
		}
	} else if bodyExtra > 0.35 {
		c = sampleBgGauss(pos, bodyExtra)
	} else {
		c = sampleBg(pos)
	}
	refractedRaw := c
	c = tone(c, ad.y)
	tintA := min(0.95, max(ad.z, Density.x+(Density.y-Density.x)*ad.x))
	c = mix(c, Tint, tintA)

	rimGlowStr := OpticsDualGlow.x
	rimGlowW := max(OpticsDualGlow.y, 0.8)
	innerBloomStr := OpticsDualGlow.z
	glowChroma := max(OpticsDualGlow.w, 0.5)

	// 仅内部折射/跨边界模式（未开外部反射）的自导光边缘：用折射色点亮最外沿 2–4 DIP 晶透亮边（参考图 3）
	if OpticsFlags.z < 0.5 && rimGlowStr > 0.001 && t < 3.5*rimGlowW {
		rEdge := t / rimGlowW
		wRim := exp(-rEdge * rEdge)
		refLin := saturateLinear(srgbToLinear(refractedRaw), glowChroma)
		baseLin := srgbToLinear(c)
		if Ink.y > 0.5 {
			outLin := clamp(baseLin+refLin*(1.0-baseLin*0.55)*(wRim*rimGlowStr*0.65), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
			c = linearToSrgb(outLin)
		} else {
			lumBoost := clamp(refLin*1.15+vec3(0.08, 0.08, 0.08), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
			outLin := mix(baseLin, lumBoost, clamp(wRim*rimGlowStr*0.52, 0.0, 0.72))
			c = linearToSrgb(outLin)
		}
	}

	// 双模糊 seen / under 外部环境发光反射（支持单距离与三环多距离锥形加权采样 A/B 对照，零拐角折痕）
	if OpticsFlags.z > 0.5 && OpticsReflect.z > 0.0 && (OpticsReflectGain.x > 0.001 || rimGlowStr > 0.001) && (tEff < OpticsReflect.z || t < 3.5*rimGlowW) {
		outsideDist := OpticsReflect.x
		insideDist := OpticsReflect.y
		bandDepth := OpticsReflect.z
		falloffPow := OpticsReflect.w
		envBlur := OpticsRefract.w
		n := smoothFieldNormal(pos, info, bandDepth)

		u := clamp(tEff/bandDepth, 0.0, 1.0)
		e := 1.0 - u
		wBloom := pow(e*e*(3.0-2.0*e), falloffPow*0.5)
		rEdge := t / rimGlowW
		wRim := exp(-rEdge * rEdge)

		var seenBloomLin vec3
		var underBloomLin vec3
		var seenRimLin vec3
		var underRimLin vec3
		envMaskBloom := 0.0
		envMaskRim := 0.0

		if OpticsMultiSample.x > 0.5 {
			// 多距离加权采样：从玻璃轮廓外沿 edgePos 起按 Near/Mid/Far 三环渐进模糊采样，
			// 避免往内深入时落回 12 DIP 间隙；导光亮边偏近中环、内部晕染随深度平滑向远环过渡。
			edgePos := pos + n*tEff
			spread := OpticsMultiSample.y
			farBias := OpticsMultiSample.z
			insideFar := OpticsMultiSample.w
			dNear := max(outsideDist*(1.0-0.55*spread), 6.0)
			dMid := outsideDist
			dFar := outsideDist * (1.0 + 0.75*spread)
			pNear := edgePos + n*dNear
			pMid := edgePos + n*dMid
			pFar := edgePos + n*dFar

			vNear := 1.0
			vMid := 1.0
			vFar := 1.0
			if OpticsReflectGain.w > 0.5 {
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
			if OpticsReflectGain.w > 0.5 {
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
			// 提高微弱中性灰边静默阈值，让普通控件描边保持干净、仅对明显封面或发光体响应
			bloomMask := smoothstep(0.03, 0.28, length(bloomDelta))
			rimMask := smoothstep(0.03, 0.28, length(rimDelta))
			seenBloomChroma := saturateLinear(seenBloomLin, glowChroma)
			seenRimChroma := saturateLinear(seenRimLin, glowChroma)

			baseLin := srgbToLinear(c)
			var outLin vec3
			if Ink.y > 0.5 {
				// 深色主题：以克制的正向滤色微光为主（背景封面自然泛光），辅以轻度负向阴影保留立体感
				posBloom := saturateLinear(softClip3(max(bloomDelta, vec3(0.0, 0.0, 0.0))*OpticsReflectGain.y, OpticsReflectGain.z), glowChroma)
				negShade := softClip3(min(bloomDelta, vec3(0.0, 0.0, 0.0))*OpticsReflectGain.y, OpticsReflectGain.z) * 0.18
				bloomTerm := (posBloom*(vec3(1.0, 1.0, 1.0)-baseLin) + negShade) * (wBloom * OpticsReflectGain.x * innerBloomStr * bloomMask * envMaskBloom)
				outLin = clamp(baseLin+bloomTerm, vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))

				posRim := saturateLinear(softClip3(max(rimDelta, vec3(0.0, 0.0, 0.0))*OpticsReflectGain.y, OpticsReflectGain.z), glowChroma)
				rimEmit := clamp(posRim*1.05+seenRimChroma*(rimMask*0.20), vec3(0.0, 0.0, 0.0), vec3(1.2, 1.2, 1.2))
				outLin = clamp(outLin+rimEmit*(vec3(1.0, 1.0, 1.0)-outLin*0.60)*(wRim*rimGlowStr*rimMask*envMaskRim), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
			} else {
				// 浅色主题：轻盈通透的淡彩边缘晕染，避免过浓染色或灰脏阴影；均匀底色下 bloomMask/rimMask=0 完全零扰动
				radiantBloom := clamp(mix(seenBloomChroma, vec3(1.0, 1.0, 1.0), 0.28), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
				dl := lumaLin(bloomDelta)
				chromaDelta := softClip3((bloomDelta-vec3(dl))*OpticsReflectGain.y, OpticsReflectGain.z)
				lumaTerm := softClip3(vec3(max(dl, 0.0)*0.75+min(dl, 0.0)*0.12)*OpticsReflectGain.y, OpticsReflectGain.z)
				bloomAmt := clamp(wBloom*OpticsReflectGain.x*innerBloomStr*bloomMask*envMaskBloom, 0.0, 0.42)
				outLin = mix(baseLin, radiantBloom, bloomAmt*0.42)
				outLin = clamp(outLin+(chromaDelta*0.34+lumaTerm*0.24)*(wBloom*OpticsReflectGain.x*innerBloomStr*bloomMask*envMaskBloom), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))

				radiantRim := clamp(mix(seenRimChroma, vec3(1.0, 1.0, 1.0), 0.24), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
				rimColor := clamp(radiantRim*1.08+vec3(0.06, 0.06, 0.06), vec3(0.0, 0.0, 0.0), vec3(1.0, 1.0, 1.0))
				outLin = mix(outLin, rimColor, clamp(wRim*rimGlowStr*rimMask*envMaskRim*0.62, 0.0, 0.65))
			}
			c = linearToSrgb(outLin)
		}
	}
	pt := vec4(PlatterTint.rgb*PlatterTint.a, PlatterTint.a)
	activeTint := pt
	if hasDrop() {
		dt := vec4(DropTint.rgb*DropTint.a, DropTint.a)
		dropEff := mix(dt, pt, clamp(StyleMix, 0.0, 1.0))
		activeTint = mix(dropEff, pt, info.w)
	}
	c = c*(1.0-activeTint.a) + activeTint.rgb
	if Lines.x > 0.0 {
		c = mix(c, vec3(1.0, 1.0, 1.0), Lines.x*clamp(0.5-(t-0.5)*ps, 0.0, 1.0))
	}
	return (vec4(c*a, a) + vec4(0.0, 0.0, 0.0, Lines.y*ring)) * alpha
}
`)

var (
	uGlassPlatter           = glassShader.Uniform("Platter")
	uGlassPlatterRadii      = glassShader.Uniform("PlatterRadii")
	uGlassDrop              = glassShader.Uniform("Drop")
	uGlassDropRadius        = glassShader.Uniform("DropRadius")
	uGlassMerge             = glassShader.Uniform("Merge")
	uGlassSample            = glassShader.Uniform("Sample")
	uGlassRim               = glassShader.Uniform("Rim")
	uGlassShift             = glassShader.Uniform("Shift")
	uGlassDispersion        = glassShader.Uniform("Dispersion")
	uGlassTone              = glassShader.Uniform("Tone")
	uGlassTint              = glassShader.Uniform("Tint")
	uGlassTintLevel         = glassShader.Uniform("TintLevel")
	uGlassDensity           = glassShader.Uniform("Density")
	uGlassInk               = glassShader.Uniform("Ink")
	uGlassLines             = glassShader.Uniform("Lines")
	uGlassPlatterTint       = glassShader.Uniform("PlatterTint")
	uGlassDropTint          = glassShader.Uniform("DropTint")
	uGlassStyleMix          = glassShader.Uniform("StyleMix")
	uGlassAlpha             = glassShader.Uniform("Alpha")
	uGlassFrostMode         = glassShader.Uniform("FrostMode")
	uGlassOpticsFlags       = glassShader.Uniform("OpticsFlags")
	uGlassOpticsRefract     = glassShader.Uniform("OpticsRefract")
	uGlassOpticsReflect     = glassShader.Uniform("OpticsReflect")
	uGlassOpticsReflectGain = glassShader.Uniform("OpticsReflectGain")
	uGlassOpticsDualGlow    = glassShader.Uniform("OpticsDualGlow")
	uGlassOpticsMultiSample = glassShader.Uniform("OpticsMultiSample")
	uGlassBodyTaps          = glassShader.Uniform("BodyTaps")

	glassValuesPool = sync.Pool{New: func() any { return glassShader.NewValues() }}
)

// standardMaterial 与 mygo plugins/glass 的 material 逐字段一致（长度单位为物理像素）。
type standardMaterial struct {
	blur, bezel, refraction, rim, rimWidth, low, high, curve, saturation float32
}

// standardGlassMaterial 的色调、模糊与边缘光强度复刻 mygo plugins/glass 的 paneMaterial(m, s, 0, false, dark)，
// 并补齐悬停与高对比度语义。折射带不照 mygo（bezel 取短边一半、偏移 1.6 倍，胶囊上弯得过猛），
// 改用液态玻璃默认参数的带宽与峰值，不吃调参；曲线两者本就相同。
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

// tone 同着色器的 glassTone。
func (m standardMaterial) tone(c [3]float32) [3]float32 {
	l := 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
	t := m.low + (m.high-m.low)*(1-float32(math.Pow(float64(max(1-l, 0)), float64(m.curve))))
	k := (m.high - m.low) * m.saturation
	for i := range c {
		c[i] = min(max(t+(c[i]-l)*k, 0), 1)
	}
	return c
}

// encodedGray 把颜色折成同亮度的 sRGB 灰度，近似为 2.2 次幂均值（与着色器同式）：
// 它是加权范数，与底色按比例混合时满足三角不等式，保底算出的混入比例不会偏少。
func encodedGray(c [3]float32) float32 {
	l := 0.0
	for i, w := range [3]float64{0.2126, 0.7152, 0.0722} {
		l += w * math.Pow(float64(c[i]), 2.2)
	}
	return float32(math.Pow(l, 1/2.2))
}

// standardFloorNeed 同着色器的 floorNeed：worst 是背后最坏一点经色调映射后的灰度
// （浅色字取最亮处，深色字取最暗处），返回为保住 4.5:1 要向黑（浅色字）或白（深色字）混入的比例。
// 混黑等于按比例压暗，灰度是范数，最亮处恰好压到目标，其余处色相与明暗起伏保留；混向某个中间灰会把背后抹平。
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

// standardFloorRefs 是无 GPU 时估最坏背景用的颜色：读不到背后，只能按最亮、最暗和最饱和的情形保底。
var standardFloorRefs = [][3]float32{{0, 0, 0}, {1, 1, 1}, {1, 1, 0}, {0, 1, 1}, {1, 0, 1}, {1, 0, 0}, {0, 1, 0}, {0, 0, 1}}

func standardInk(dark bool) [2]float32 {
	return inkTarget(glassLookFor(dark, glassMygo).ink)
}

// standardEffectParams 生成无 GPU 时 glass.Effect 的参数：按最坏背景算出的保底灰与选中染灰合成一层染色。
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

// 实底形变着色器不读取背景，避免任何背景抓图与模糊开销。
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
