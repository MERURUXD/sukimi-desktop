package main

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// glassReflectParams 是液态玻璃外部环境反射层的参数。
//
// 玻璃着色分两段：折射段与 #147 之前的液态玻璃逐像素一致，只跟用户的玻璃调参走（基础模糊、折射边宽、
// 位移、色散、底色）；反射段在折射段算完底色之后叠加，用轮廓外 Near/Mid/Far 三环与轮廓内的宽模糊差分
// （seen − under）给边缘加环境光晕和导光亮边。反射段不改折射的采样位置、位移、模糊和色散，
// 所以关掉它玻璃就回到原样，打开它也只多出光晕。
type glassReflectParams struct {
	On             bool
	MultiDistance  bool // 三环外采；关掉为单距离外采，仅供 Lab 对照
	WindowEdgeFade bool // 外采落到窗口外时按捕获纹理的透明度减弱，避免贴窗边出现夹紧条纹

	OutsideDist float32 // 外采基准距离（DIP，按短边自适应，不随高度放大）
	InsideDist  float32 // 内采参考距离（DIP，限制在短边 0.42 内）
	Band        float32 // 光晕向内的深度上限（DIP，同时受短边 0.29 约束）
	Falloff     float32 // 光晕随深度的衰减指数（越大越集中在外沿）
	Strength    float32 // 光晕总强度
	DeltaGain   float32 // 线性色差增益
	MaxDelta    float32 // 色差软限幅，防止强反差封面产生杂乱色块
	EnvBlur     float32 // 外采宽模糊（DIP），把封面细节融成柔和彩光

	MultiSpread  float32 // 三环跨度（0.1..1.4）
	MultiFarBias float32 // 0 偏近环、1 偏远环

	RimGlowStrength    float32 // 紧贴外沿的导光亮边强度
	RimGlowWidth       float32 // 导光亮边宽（DIP）
	InnerBloomStrength float32 // 向内晕染的光晕权重
	GlowChroma         float32 // 光晕色度增益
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

// glassReflectPreset 是侧栏在浅色 / 深色下实机手调的反射参数。
func glassReflectPreset(dark bool) glassReflectParams {
	if dark {
		// 深色：环境模糊 25.5，三环 16/32/54，克制的烟熏微光
		return glassReflectParams{
			On: true, MultiDistance: true, WindowEdgeFade: true,
			OutsideDist: 32, InsideDist: 16, Band: 42, Falloff: 3.5,
			Strength: 0.42, DeltaGain: 1.20, MaxDelta: 0.38, EnvBlur: 25.5,
			MultiSpread: 0.90, MultiFarBias: 0.42,
			RimGlowStrength: 0.12, RimGlowWidth: 2.2, InnerBloomStrength: 0.12, GlowChroma: 1.38,
		}
	}
	// 浅色：环境模糊 24，三环 16/32/54，轻盈薄雾感
	return glassReflectParams{
		On: true, MultiDistance: true, WindowEdgeFade: true,
		OutsideDist: 32, InsideDist: 16, Band: 62, Falloff: 3.0,
		Strength: 1.00, DeltaGain: 1.15, MaxDelta: 0.34, EnvBlur: 24,
		MultiSpread: 0.90, MultiFarBias: 0.45,
		RimGlowStrength: 0.84, RimGlowWidth: 2.4, InnerBloomStrength: 0.52, GlowChroma: 1.55,
	}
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
	gain          [4]float32 // (strength, deltaGain, maxDelta, windowEdgeFade)
	glow          [4]float32 // (rimGlowStrength, rimGlowWidth, innerBloomStrength, glowChroma)
	multi         [4]float32 // (multiOn, spread, farBias, insideFar)
	blur          float32    // 外采宽模糊（DIP）
}

const (
	// 大面积玻璃按局部光学厚度上限（64 DIP）自适应，避免侧栏被高度拉成数百像素的超远采样。
	opticsLocalThickCap = float32(64)
	opticsCaptureCap    = float32(152)
)

// resolveReflect 把反射参数按组件短边解析为着色器 uniform 与背景捕获外扩边距。
// 小型胶囊、中型浮层与大面积侧栏走同一套尺寸自适应公式；磨砂玻璃不叠加反射。
func resolveReflect(opt glassReflectParams, shortSide float32, frost bool) resolvedReflect {
	if !opt.On || frost {
		return resolvedReflect{}
	}
	localThick := min(max(shortSide*0.5, 8), opticsLocalThickCap)
	sizeScale := min(max(localThick/48.0, 0.35), 1.0)

	var out resolvedReflect
	if opt.EnvBlur > 0.25 {
		out.blur = min(opt.EnvBlur*max(sizeScale, 0.55), 28)
	}
	outsideDist := min(max(opt.OutsideDist*sizeScale, 6), 120)
	insideDist := min(max(opt.InsideDist*sizeScale, 4), max(shortSide*0.42, 4))
	band := min(max(opt.Band*sizeScale, 6), max(shortSide*0.5*0.58, 6))
	out.geom = [4]float32{outsideDist, insideDist, band, min(max(opt.Falloff, 0.8), 5.0)}

	var edgeFade float32
	if opt.WindowEdgeFade {
		edgeFade = 1
	}
	out.gain = [4]float32{
		min(max(opt.Strength, 0), 2.0),
		min(max(opt.DeltaGain, 0), 4.0),
		min(max(opt.MaxDelta, 0.05), 2.0),
		edgeFade,
	}
	out.glow = [4]float32{
		min(max(opt.RimGlowStrength, 0), 2.0),
		min(max(opt.RimGlowWidth, 0.8), 14.0),
		min(max(opt.InnerBloomStrength, 0), 1.5),
		min(max(opt.GlowChroma, 0.5), 2.5),
	}
	var multiOn float32
	if opt.MultiDistance {
		multiOn = 1
	}
	spread := min(max(opt.MultiSpread, 0.1), 1.4)
	farBias := min(max(opt.MultiFarBias, 0.0), 1.0)
	insideFar := min(max(insideDist*(1.0+0.75*spread), insideDist), max(shortSide*0.44, 4))
	out.multi = [4]float32{multiOn, spread, farBias, insideFar}

	// 外扩捕获框覆盖最远的外采环及其模糊盘；没有可叠加的光晕时不外扩。
	if out.gain[0] > 0.001 || out.glow[0] > 0.001 {
		maxOut := outsideDist + out.blur
		if opt.MultiDistance {
			maxOut = outsideDist*(1.0+0.75*spread) + out.blur*1.45
		}
		out.captureMargin = min(float32(math.Ceil(float64(maxOut+2))), opticsCaptureCap)
	}
	return out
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
