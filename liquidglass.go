package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// liquid 是全应用的玻璃：导航层的浮层（navGlass）和胶囊按钮（glassButton）都用它。
// 画法跟 mygo 的 glass.Glass 一样（同一个着色器 glass.Effect，模糊、透镜、色调、亮边），
// 只是材质的数值由 glassMaterial 自己定：glass.Glass 只开放清晰度和染色，调不了饱和度、模糊这些
// （11-09 参考 lumno 和 FlClash 重调）。按下时胀大、悬停时亮边，跟 glass 的可交互玻璃一样。
// 变形时自画的粘连玻璃（googlass.go）也读 glassMaterial，两边画得一样，切换那一下才不跳。
// 写法照 mygo plugins/glass（MIT，许可证见第三方清单里 mygo 那段）。
type liquid struct {
	tint        ui.Color // 选中时染的灰，按透明度混进去
	clarity     float32  // 0 是控件的磨砂，0.5 是侧栏、弹出面板这种大块，底下的颜色透得更多
	interactive bool
	grow, hover float32 // 按下胀大、悬停的程度，0 到 1
}

type liquidPressKey struct{}
type liquidHoverKey struct{}

// BuildMaterial 跟着元素的按下、悬停走，150 / 120 毫秒，跟 glass 一样。
func (g liquid) BuildMaterial(e ui.Element) ui.Material {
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
		// 按下时左右胀 1.1、上下胀 0.45 DIP，跟 glass 量的 macOS 一样
		dx, dy := 1.1*g.grow, 0.45*g.grow
		box = ui.Rect{X: box.X - dx, Y: box.Y - dy, W: box.W + 2*dx, H: box.H + 2*dy}
		for i := range radii {
			if radii[i] > 0 {
				radii[i] += dy
			}
		}
	}
	if p.Preferences().ReduceTransparency {
		// 系统要求减少透明：换成不透明的面，跟 glass 一样
		c := p.Theme().Surface
		if g.tint.A > 0 {
			c = c.Mix(g.tint, float32(g.tint.A)/255*0.88)
		}
		p.FillRadii(box, radii, c)
		return
	}
	m := glassMaterial(min(box.W, box.H), g.clarity, p.Theme().Dark)
	m = m.lifted(g.hover, p.Preferences().HighContrast)
	var tint, wide [4]float32
	if g.tint.A > 0 {
		tint, wide = p.EffectColor(g.tint)
		a := 0.88 * (1 + 0.1*g.hover)
		tint[3], wide[3] = min(tint[3]*a, 1), min(wide[3]*a, 1)
	}
	s := p.Scale()
	// 参数的排法见 glass 的 material.params：长度按设备像素，亮边宽本来就是像素
	p.Effect(glass.Effect, box, radii, m.blur*s, [5][4]float32{
		{m.bezel * s, 1.6 * m.bezel * s, m.rim, m.rimWidth},
		tint,
		{m.low, m.high, m.curve, m.saturation},
		{0, 1}, // 光从上下来
		wide,
	})
}

// String 给检查器看。
func (g liquid) String() string {
	s := "liquid"
	if g.tint.A > 0 {
		s += fmt.Sprintf(" tint(#%02x%02x%02x%02x)", g.tint.R, g.tint.G, g.tint.B, g.tint.A)
	}
	if g.clarity > 0 {
		s += fmt.Sprintf(" clarity(%g)", g.clarity)
	}
	if g.interactive {
		s += " interactive"
	}
	return s
}

// glassTone 是材质的一项在清晰度 0（控件的磨砂）、0.5、1 时的值。
type glassTone struct{ frost, mid, clear float32 }

func (v glassTone) at(k float32) float32 {
	if k <= 0.5 {
		return v.frost + (v.mid-v.frost)*k*2
	}
	return v.mid + (v.clear-v.mid)*(k-0.5)*2
}

// glassParams 是一块玻璃的材质，长度按 DIP（亮边宽按像素）：模糊、透镜宽、亮边多亮多宽，
// 黑和白映射到的亮度、中间的曲线、饱和度（颜色离它的亮度拉开几倍）。
type glassParams struct {
	blur, bezel, rim, rimWidth   float32
	low, high, curve, saturation float32
}

// lifted 是悬停（hover 0 到 1）和高对比度时的材质：亮边更亮，整块微微提亮，跟 glass 一样。
func (m glassParams) lifted(hover float32, highContrast bool) glassParams {
	if hover > 0 {
		m.rim = min(m.rim+0.18*hover, 1)
		m.low = min(m.low+0.02*hover, 1)
		m.high = min(m.high+0.02*hover, 1)
	}
	if highContrast {
		m.rim = min(m.rim+0.15, 1)
		m.rimWidth = max(m.rimWidth, 1.5)
	}
	return m
}

// glassLook 是材质的一整套数值。
type glassLook struct {
	blur                  glassTone // 最多模糊多少 DIP
	blurPerSide, blurMin  float32   // 小块按短边的比例模糊，至少 blurMin
	lightLow, lightGain   glassTone // 浅色：黑映射到的亮度（白到 1）；颜色留下几成
	darkLow, darkHigh     glassTone // 深色：黑和白映射到的亮度
	darkGain              glassTone
	rim, bezel            glassTone
	rimWidth              float32
	lightCurve, darkCurve float32
}

// mygoLook 是 mygo glass 原来的数值（照它量的 macOS 27），留着对照。浅色时颜色只留下 0.46，
// 封面上的玻璃发白发灰。
var mygoLook = glassLook{
	blur: glassTone{10, 5, 2}, blurPerSide: 0.035, blurMin: 1,
	lightLow: glassTone{0.541, 0.35, 0.2}, lightGain: glassTone{0.459, 0.65, 0.8},
	darkLow: glassTone{0.15, 0.15, 0.1}, darkHigh: glassTone{0.51, 0.6, 0.85}, darkGain: glassTone{0.792, 0.99, 1.65},
	rim: glassTone{0.35, 0.5, 0.5}, bezel: glassTone{36, 48, 48}, rimWidth: 1,
	lightCurve: 1.2, darkCurve: 2,
}

// tunedLook 参考 lumno（新标签页的液态玻璃）和 FlClash（prism_ui 的 Liquid Glass）：
//   - 颜色不减反而略增：两家都把底下的饱和度拉高（1.6～2.1 倍），玻璃从底下取色，不发白；
//   - 小按钮模糊 2.5 DIP 起（FlClash 的按钮），面板、菜单要放字，模糊到 9～10（两家都是 10～12）；
//   - 浅色的黑抬得少一点，面板更通透；亮边照 FlClash 淡一点、宽一点（0.28、1.2）。
var tunedLook = glassLook{
	blur: glassTone{10, 9, 3}, blurPerSide: 0.07, blurMin: 2.5,
	lightLow: glassTone{0.5, 0.38, 0.2}, lightGain: glassTone{1, 1.1, 1.2},
	darkLow: glassTone{0.15, 0.15, 0.1}, darkHigh: glassTone{0.51, 0.6, 0.85}, darkGain: glassTone{1, 1.1, 1.2},
	rim: glassTone{0.3, 0.4, 0.4}, bezel: glassTone{36, 48, 48}, rimWidth: 1.2,
	lightCurve: 1.2, darkCurve: 2,
}

// look 是现在用的那套。
var look = tunedLook

// glassMaterial 是短边 side DIP、清晰度 k 的一块玻璃的材质。一百以内是控件，按 frost；
// 两百以上是大块，按清晰度 k；中间平滑过渡，变形时水滴长成面板，材质也跟着连续地变。
func glassMaterial(side, k float32, dark bool) glassParams {
	l := look
	f := min(max((side-100)/100, 0), 1)
	f = f * f * (3 - 2*f) // smoothstep
	k = min(max(k, 0), 1)
	at := func(v glassTone) float32 { return v.frost + (v.at(k)-v.frost)*f }
	m := glassParams{
		bezel:    min(at(l.bezel), side/2),
		rim:      at(l.rim),
		rimWidth: l.rimWidth,
		blur:     min(max(side*l.blurPerSide, l.blurMin), at(l.blur)),
	}
	// 着色器里颜色离亮度拉开 (high-low)×饱和度 倍，gain 是想要的这个倍数
	if dark {
		m.low, m.high, m.curve = at(l.darkLow), at(l.darkHigh), l.darkCurve
		m.saturation = at(l.darkGain) / (m.high - m.low)
	} else {
		m.low, m.high, m.curve = at(l.lightLow), 1, l.lightCurve
		m.saturation = at(l.lightGain) / (m.high - m.low)
	}
	return m
}
