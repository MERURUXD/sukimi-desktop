package main

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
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

// 仅对玻璃上的中性文字启用，避免让整块面板或正文参与二次合成。
func glassText[V ui.StringValue](value V) ui.Element {
	label := ui.Text(value)
	applyGlassInk(label)
	return label
}

func applyGlassInk(label ui.Element) {
	if glassStyleNow != glassRegular {
		return
	}
	prefs := kitPrefs()
	if prefs.HighContrast || prefs.ReduceTransparency {
		return
	}
	lightInk := float32(b2i(ui.Untrack(ui.Current().Theme).Dark))
	label.Effect(glassInkShader.Effect(shader.Options{Uniforms: map[string]any{"LightInk": lightInk}}))
}

// 透明控件保留原图细节，短边超过 64 DIP 后逐步增加主体扩散。
func regularBlur(size float32) float32 {
	return min(5, max(0, (size-64)*(.075+.014*max(0, 1-(size-64)/20))))
}

func paintRegularGlass(p *ui.Painter, area ui.Rect, sh glassShape, sample ui.Rect, plTint, drTint [4]float32, alpha float32) {
	size := min(sh.platter.W, sh.platter.H)
	mix := clamp01(sh.styleMix)
	hasDrop := sh.drop.W > 0 && sh.drop.H > 0
	if hasDrop {
		size = lerp(min(sh.drop.W, sh.drop.H), size, mix)
	}
	if size <= 0 {
		return
	}
	sigma := regularBlur(size)
	// 右侧色带只扩展背景读取，写入始终限于原形状。融合期间不引入第二条反射边。
	ambient := size > 112 && !hasDrop && (!sh.ambient || glassEnvReflectNow)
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
		Vec4(regularState, mix, alpha, float32(b2i(sh.ambient)), float32(b2i(ambient))).
		Float(regularSigma, sigma).Float(regularSize, size).Bool(regularLight, !p.Theme().Dark)
	opts := shader.Options{Values: v, BackdropBlur: sigma}
	if len(glassTestClips) > 0 {
		drawGlassShaderClipped(p, regularShader, draw, opts, area)
	} else {
		p.Clip(area, 0, func() { regularShader.Draw(p, draw, opts) })
	}
	regularValues.Put(v)
}

var (
	regularPlatter     = regularShader.Uniform("Platter")
	regularRadii       = regularShader.Uniform("PlatterRadii")
	regularDrop        = regularShader.Uniform("Drop")
	regularDropRadius  = regularShader.Uniform("DropRadius")
	regularMerge       = regularShader.Uniform("Merge")
	regularState       = regularShader.Uniform("State")
	regularPlatterTint = regularShader.Uniform("PlatterTint")
	regularDropTint    = regularShader.Uniform("DropTint")
	regularSigma       = regularShader.Uniform("Sigma")
	regularSize        = regularShader.Uniform("Size")
	regularLight       = regularShader.Uniform("Light")
)
