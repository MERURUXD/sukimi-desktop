package main

import (
	_ "embed"
	"sync"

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
	regularShader  = shader.MustCompile(regularSource + glassFieldSource)
	regularValues  = sync.Pool{New: func() any { return regularShader.NewValues() }}
	glassInkShader = shader.MustCompile(glassInkSource)
)

// 仅对玻璃上的中性文字和图标启用，避免让整块面板或正文参与二次合成。
func glassText[V ui.StringValue](value V) ui.Element {
	label := ui.Text(value)
	applyGlassInk(label)
	return label
}

func applyGlassInk(label ui.Element) {
	setGlassInk(label, false)
}

func readerGlassText[V ui.StringValue](value V) ui.Element {
	label := ui.Text(value)
	setGlassInk(label, true)
	return label
}

func setGlassInk(label ui.Element, autoPolarity bool) {
	if glassStyleNow != glassRegular {
		return
	}
	prefs := kitPrefs()
	if prefs.HighContrast || prefs.ReduceTransparency {
		return
	}
	lightInk := float32(b2i(ui.Untrack(ui.Current().Theme).Dark))
	label.Effect(glassInkShader.Effect(shader.Options{Uniforms: map[string]any{"LightInk": lightInk, "AutoPolarity": autoPolarity}}))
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

func paintRegularGlass(p *ui.Painter, area ui.Rect, sh glassShape, sample ui.Rect, plTint, drTint [4]float32, alpha float32) {
	if sh.externalGlass && regularDetached(sh.platter, sh.drop, sh.merge) {
		// 两端分开后各自预模糊，按钮恢复独立采样并保留选中和悬停色。
		r := sh.dropRadius
		button := glassShape{platter: sh.drop, radii: [4]float32{r, r, r, r}}
		panel := glassShape{platter: sh.platter, radii: sh.radii, role: sh.role, styleMix: sh.styleMix}
		drawRegularGlass(p, area, panel, panel.platter, plTint, [4]float32{}, alpha)
		drawRegularGlass(p, area, button, button.platter, drTint, [4]float32{}, alpha)
		return
	}
	drawRegularGlass(p, area, sh, sample, plTint, drTint, alpha)
}

func drawRegularGlass(p *ui.Painter, area ui.Rect, sh glassShape, sample ui.Rect, plTint, drTint [4]float32, alpha float32) {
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
	sigma := max(regularBlur(size), 7.5*panel)
	var dropSize, localBlur float32
	if sh.externalGlass {
		// 两端共用一张背景时不能把外置按钮一起预模糊，仅在面板一端局部扩散。
		dropSize = min(sh.drop.W, sh.drop.H)
		mix = 0
		localBlur, sigma = sigma, 0
	}
	// 反射随面板短边渐入，不能等水滴移除才开始采样。
	ambient := min(sh.platter.W, sh.platter.H) > 112 && sh.role != glassClear && (sh.role != glassAmbient || glassEnvReflectNow)
	pad := float32(24) + sh.merge/4
	draw := ui.Rect{X: area.X + sample.X - pad, Y: area.Y + sample.Y - pad, W: sample.W + 2*pad, H: sample.H + 2*pad}
	if ambient {
		draw.W += 84
	}
	v := regularValues.Get().(*shader.Values)
	v.Vec4(regularPlatter, sh.platter.X-sample.X+pad, sh.platter.Y-sample.Y+pad, sh.platter.W, sh.platter.H).
		Vec4(regularRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
		Vec4(regularDrop, sh.drop.X-sample.X+pad, sh.drop.Y-sample.Y+pad, sh.drop.W, sh.drop.H).
		Float(regularDropRadius, sh.dropRadius).Float(regularMerge, sh.merge).
		Vec4(regularPlatterTint, plTint[0], plTint[1], plTint[2], plTint[3]).
		Vec4(regularDropTint, drTint[0], drTint[1], drTint[2], drTint[3]).
		Vec4(regularState, mix, alpha, float32(b2i(sh.role == glassAmbient)), float32(b2i(ambient))).
		Float(regularLensZoom, sh.lensZoom).Float(regularPanel, panel).Vec2(regularBridge, dropSize, localBlur).Float(regularSigma, sigma).Float(regularSize, size).Bool(regularLight, !p.Theme().Dark)
	opts := shader.Options{Values: v, BackdropBlur: sigma}
	if len(glassTestClips) > 0 {
		drawGlassShaderClipped(p, regularShader, draw, opts, area)
	} else {
		p.Clip(area, 0, func() { regularShader.Draw(p, draw, opts) })
	}
	regularValues.Put(v)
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
