package main

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// glassReflectParams 是液态玻璃外部环境反射层的参数。
//
// 玻璃着色分两段：折射段与 #147 之前的液态玻璃逐像素一致，只跟用户的玻璃调参走（基础模糊、折射边宽、
// 位移、色散、底色）；反射段在折射段算完底色之后叠加，用轮廓外近 / 远两环与轮廓内的宽模糊差分
// （seen − under）把旁边内容的颜色淡淡地染进边缘。反射段不改折射的采样位置、位移、模糊和色散，
// 所以关掉它玻璃就回到原样，打开它也只多出这层溢光。
type glassReflectParams struct {
	On             bool
	WindowEdgeFade bool // 外采落到窗口外时按捕获纹理的透明度减弱，避免贴窗边出现夹紧条纹

	OutsideDist float32 // 外采基准距离（DIP，按短边自适应）；近环、远环取它的 0.6 / 1.3 倍，内采参考取 0.5 倍
	EnvBlur     float32 // 外采沿边缘切向的模糊（DIP，约 1.5 倍为 σ 的 7 点高斯），把封面融成成片的颜色
	Band        float32 // 溢光向内的深度（DIP，同时受短边 0.29 约束）
	Falloff     float32 // 溢光随深度的衰减指数（越大越集中在外沿）
	Strength    float32 // 外沿处加上的 sRGB 色差比例（亮度分量）
	Chroma      float32 // 色相分量相对亮度分量的倍数
}

// glassEnvReflectNow 是设置页「外部环境反射」的当前值，默认开，由配置项 GlassReflect 持久化。只作用于侧栏。
var glassEnvReflectNow = true

func setGlassEnvReflect(on bool) {
	if glassEnvReflectNow == on {
		return
	}
	glassEnvReflectNow = on
	glassRev++
}

// glassReflectPreset 是侧栏在浅色 / 深色下的反射参数，对照 macOS 26 音乐侧栏的克制观感取值：
// 外沿只比底色亮几级、以色相为主，约 60 DIP 内缓慢淡出，不画导光亮边。
func glassReflectPreset(dark bool) glassReflectParams {
	p := glassReflectParams{
		On: true, WindowEdgeFade: true,
		OutsideDist: 32, EnvBlur: 28, Band: 60, Falloff: 1.4,
		Strength: 0.085, Chroma: 2.0,
	}
	if !dark {
		// 浅底上同样的色差看起来更淡，强度加大；白色封面在浅色下不留痕迹。
		p.Strength = 0.15
	}
	return p
}

// glassReflectLab 是 Component Lab 光学页的全局覆写，非 nil 时所有液态玻璃按它叠加反射；离开该页即清空。
var glassReflectLab *glassReflectParams

func setGlassReflectLab(p *glassReflectParams) {
	glassReflectLab = p
	glassRev++
}

// activeGlassReflect 依次取逐元素覆写、Lab 全局覆写；都没有时只有侧栏在设置开着时叠加反射。
func activeGlassReflect(override *glassReflectParams, ambient, dark bool) glassReflectParams {
	if override != nil {
		return *override
	}
	if glassReflectLab != nil {
		return *glassReflectLab
	}
	if ambient && glassEnvReflectNow {
		return glassReflectPreset(dark)
	}
	return glassReflectParams{}
}

// resolvedReflect 是按组件短边解析后的反射层 uniform；零值即不叠加反射（geom[2] 为 0）。
type resolvedReflect struct {
	captureMargin float32    // 向四周外扩的背景捕获边距（DIP）
	geom          [4]float32 // (outsideDist, insideDist, band, falloff)
	gain          [4]float32 // (strength, chroma, windowEdgeFade, envBlur)
}

const (
	// 大面积玻璃按局部光学厚度上限（64 DIP）自适应，避免侧栏被高度拉成数百像素的超远采样。
	opticsLocalThickCap = float32(64)
	opticsCaptureCap    = float32(152)
)

// resolveReflect 把反射参数按组件短边解析为着色器 uniform 与背景捕获外扩边距。
// 小型胶囊、中型浮层与大面积侧栏走同一套尺寸自适应公式；磨砂玻璃不叠加反射。
func resolveReflect(opt glassReflectParams, shortSide float32, frost bool) resolvedReflect {
	if !opt.On || frost || opt.Strength <= 0.0001 {
		return resolvedReflect{}
	}
	localThick := min(max(shortSide*0.5, 8), opticsLocalThickCap)
	sizeScale := min(max(localThick/48.0, 0.35), 1.0)

	var blur float32
	if opt.EnvBlur > 0.25 {
		blur = min(opt.EnvBlur*max(sizeScale, 0.55), 32)
	}
	outsideDist := min(max(opt.OutsideDist*sizeScale, 6), 120)
	insideDist := min(max(outsideDist*0.5, 4), max(shortSide*0.42, 4))
	band := min(max(opt.Band*sizeScale, 6), max(shortSide*0.29, 6))
	var edgeFade float32
	if opt.WindowEdgeFade {
		edgeFade = 1
	}
	// 外扩捕获框覆盖远环及其切向采样行（±1.08 blur）。
	margin := min(float32(math.Ceil(float64(outsideDist*1.3+blur*1.1+2))), opticsCaptureCap)
	return resolvedReflect{
		captureMargin: margin,
		geom:          [4]float32{outsideDist, insideDist, band, min(max(opt.Falloff, 0.5), 5.0)},
		gain:          [4]float32{min(opt.Strength, 0.5), min(max(opt.Chroma, 0), 4.0), edgeFade, blur},
	}
}

// glassBackdropFootprint 按 MyGo internal/scene.BackdropOf 同公式估算单块玻璃在给定 DPI 下的
// GPU 背景捕获纹理尺寸（r.grab + 双缓冲 r.backdrop[0..1]，BGRA8 4 字节/像素）。
type glassBackdropFootprint struct {
	GrabW, GrabH         int
	BackdropW, BackdropH int
	Down                 int
	TotalBytes           int64
}

func estimateGlassBackdropFootprint(box ui.Rect, blurDIP, scale, captureMargin float32, frameW, frameH int) glassBackdropFootprint {
	if scale <= 0 {
		scale = 1
	}
	pad := float32(glassPad) + max(captureMargin, 0)
	rx := (box.X - pad) * scale
	ry := (box.Y - pad) * scale
	rw := (box.W + 2*pad) * scale
	rh := (box.H + 2*pad) * scale
	blur := max(blurDIP, 0) * scale
	down := 1
	for down < 8 && blur/float32(2*down) >= 2 {
		down *= 2
	}
	sigma := float32(0)
	if blur > 0 {
		sigma = float32(math.Sqrt(math.Max(float64(blur*blur)-float64(down*down)/12, 0))) / float32(down)
	}
	radius := int(math.Ceil(float64(3 * sigma)))
	reach := float32(radius*down + down)
	x0 := max(int(math.Floor(float64(rx-reach))), 0)
	y0 := max(int(math.Floor(float64(ry-reach))), 0)
	x1 := min(int(math.Ceil(float64(rx+rw+reach))), frameW)
	y1 := min(int(math.Ceil(float64(ry+rh+reach))), frameH)
	gw, gh := max(x1-x0, 0), max(y1-y0, 0)
	bw, bh := (gw+down-1)/down, (gh+down-1)/down
	bytes := int64(gw)*int64(gh)*4 + 2*int64(bw)*int64(bh)*4
	return glassBackdropFootprint{
		GrabW: gw, GrabH: gh,
		BackdropW: bw, BackdropH: bh,
		Down:       down,
		TotalBytes: bytes,
	}
}
