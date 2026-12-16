package app

import (
	_ "embed"
	"math"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// 用途与材质偏好独立。未指定用途的旧调用保持按尺寸计算。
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

// 仅对玻璃上的中性文字和图标启用，避免让整块面板或正文参与二次合成。
func glassText[V ui.StringValue](value V) ui.Element {
	label := ui.Text(value)
	applyGlassInk(label)
	return label
}

func applyGlassInk(label ui.Element) {
	setGlassInk(label)
}

// glassGlyph 把动画绘制留在子元素，墨色效果挂在外层：Element.Effect 只随子元素重绘更新内容，
// 直接包住会自行 Draw 的动画元素会把第一帧缓存住。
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

// 透明控件保留原图细节，短边超过 64 DIP 后逐步增加主体扩散。
func regularBlur(size float32) float32 {
	return min(5, max(0, (size-64)*(.075+.014*max(0, 1-(size-64)/20))))
}

// 平滑并集失效后，贴边回弹落在半个 DIP 的边缘带内也视作已分离。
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
		// 两端分开后各自预模糊，按钮恢复独立采样并保留选中和悬停色。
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
	// 对齐到 4 DIP（sigma>0 时左侧/顶侧对齐到 8 DIP），使 1×/1.25×/1.5×/2× 缩放下的整数像素与 BackdropOf 下采样相位一致。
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
		// 两个轮廓已经由弹簧插值。再乘一次进度会让扩散滞后，水滴消失时也会跳变。
		size = max(min(sh.drop.W, sh.drop.H), size)
	}
	if size <= 0 {
		return
	}
	// 形变从按钮的清透背景起步。功能面板按进度扩散，短菜单也能遮住下层文字。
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
		// 两端共用一张背景时不能把外置按钮一起预模糊，仅在面板一端局部扩散。
		dropSize = min(sh.drop.W, sh.drop.H)
		mix = 0
		localBlur, sigma = sigma, 0
	}
	// 反射随面板短边渐入，不能等水滴移除才开始采样。
	ambient := min(sh.platter.W, sh.platter.H) > 112 && sh.role != glassClear && (sh.role != glassAmbient || glassEnvReflectNow)
	mergePad := sh.merge / 4
	padL, padR, padY := regularPadFor(sigma, mergePad)
	padT, padB := padY, padY
	if ambient {
		// edgeDelta 沿上下固定 24 DIP 步长采样、右侧最远读 right+54，保持上下边距一致。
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
