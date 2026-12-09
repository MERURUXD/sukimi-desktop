package main

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// glassOpticsMode 控制液态玻璃光学实验管线的预设模式。
type glassOpticsMode uint8

const (
	glassOpticsOriginal     glassOpticsMode = iota // 原版材质（默认参数，零额外捕获边距）
	glassOpticsInternalOnly                        // 仅内部折射（限制在玻璃几何边界内采样）
	glassOpticsCrossOnly                           // 仅跨边界折射（解除几何边界限制，允许折射穿透轮廓）
	glassOpticsReflectOnly                         // 仅外部环境反射（seen / under 线性差分采样）
	glassOpticsCombined                            // 组合效果（内部折射 + 跨边界采样 + 外部环境反射）
)

// glassOpticsParams 定义可独立调节的液态玻璃光学实验参数。
// Active 为 false 时走原版路径，零额外背景捕获开销，保证正式界面与既有测试行为不变。
type glassOpticsParams struct {
	Active bool
	Mode   glassOpticsMode

	// 三项可独立开关的光学能力
	InternalRefract bool // SDF + Snell 内部折射
	CrossBoundary   bool // 解除折射采样的几何边界限制并扩展背景捕获
	EnvReflect      bool // seen / under 外部环境反射
	MultiDistance   bool // 多距离加权采样（Near / Mid / Far 三环锥形渐进采样，可与单距离 A/B 对照）
	WindowEdgeFade  bool // 视口边界采样柔化，避免贴近窗口边缘出现夹紧条纹

	// 折射与表面曲率参数（统一 Snell 模型）
	ProfilePow      float32 // 表面截面超椭圆指数（4.0 对应原版 squircle；2.0 更圆润，6.0 更贴边）
	IOR             float32 // 折射率（默认 1.5，范围 1.1..2.0）
	RefractDir      float32 // 折射方向极性：-1.0 凸面内弯 ↔ +1.0 外沿拉入
	RimScale        float32 // 折射边宽倍率
	ShiftScale      float32 // 折射位移深度倍率
	DispersionScale float32 // 色散倍率

	// 外部环境反射（seen / under 差分采样 + 封面发光式边缘）参数
	OutsideDist     float32 // 外采基准距离（DIP，按局部光学厚度与短边自适应，不按高度放大）
	InsideDist      float32 // 内采参考基准距离（DIP，自动限制在短边 0.45 内）
	ReflectBand     float32 // 反射带深度上限（DIP，同时受短边半径 0.58 约束）
	ReflectFalloff  float32 // SDF 边缘衰减指数（越大越集中于外沿）
	ReflectStrength float32 // 环境反射合成总强度
	DeltaGain       float32 // 线性色差增益
	MaxDelta        float32 // 软压缩色差上限（防止强反差封面产生杂乱色块与溢出）

	// 双模糊（Dual Blur）、多距离采样与发光边缘参数
	BodyBlur           float32 // 主体的总模糊标准差（DIP）；大于基础模糊时在片元里补足差额，折射带外缘仍只吃基础模糊
	EnvBlur            float32 // 外部环境反射专用宽模糊半径（DIP，把封面高频细节融成柔和彩光）
	MultiSpread        float32 // 多距离三环展开幅度（0..1.4；控制 Near/Far 相对基准外采距离的跨度）
	MultiFarBias       float32 // 近/远环权重倾向（0 偏近环锐利响应 ↔ 1 偏远环广域氛围）
	RimGlowStrength    float32 // 紧贴外沿的导光亮边强度（类似参考图 3/4 的发光边缘）
	RimGlowWidth       float32 // 导光亮边宽度（DIP，默认 2.5–4 DIP）
	InnerBloomStrength float32 // 向玻璃内部晕染的柔光权重
	GlowChroma         float32 // 环境光晕色度增强倍率（让外采呈现发光感而非灰斑）

	// 探索期材质合成覆写（BlurOverride < 0 表示沿用 glassTuning.Blur）
	BlurOverride float32
	DensityScale float32
	SatScale     float32
	HairScale    float32
}

// glassRole 区分正式界面中不同尺寸与场景的液态玻璃光学等级（共用同一 glassShader）：
//   - glassRoleCrisp：小按钮、窗口按钮胶囊、徽章等微型交互控件，保持利落晶透；
//   - glassRoleSurface：弹出菜单、Popover、模态 Sheet、吸顶条、多选底栏、Toast、阅读器浮条，使用拐角平滑 + 主体柔化，不做外部反射；
//   - glassRoleAmbient：主侧栏等大面积常驻玻璃，使用主体柔化 + 轮廓锚定三环外部环境反射（受设置开关控制）。
//
// 折射本身（基础模糊、折射边宽、位移、方向）在三个角色里都只跟用户的玻璃调参走，角色预设不再缩放；
// 预设只管主体柔化、环境反射与亮边。基础模糊一抬高，所有折射采样都读糊掉的背景，折射带就只剩一片雾。
type glassRole uint8

const (
	glassRoleCrisp glassRole = iota
	glassRoleSurface
	glassRoleAmbient
)

// glassEnvReflectNow 控制正式界面大面积玻璃（侧栏）的外部环境反射开关，默认开启，由配置项 GlassReflect 持久化。
var glassEnvReflectNow = true

func setGlassEnvReflect(on bool) {
	if glassEnvReflectNow == on {
		return
	}
	glassEnvReflectNow = on
	glassRev++
}

// glassRoleOptics 返回正式界面各玻璃角色在浅色 / 深色下写死的光学参数。
// 关闭外部环境反射时侧栏只去掉反射（三环外采与它点亮的亮边），折射与主体柔化不变，便于单独对照。
func glassRoleOptics(role glassRole, dark bool, reflectOn bool) glassOpticsParams {
	switch role {
	case glassRoleAmbient:
		p := glassOpticsPreset(glassOpticsCombined, dark)
		if !reflectOn {
			p.EnvReflect = false
			p.MultiDistance = false
			p.EnvBlur = 0
			p.RimGlowStrength = 0.22
			if dark {
				p.RimGlowStrength = 0.12
			}
		}
		return p
	case glassRoleSurface:
		// 平滑拐角 + 主体柔化，不开外部反射。
		p := glassOpticsParams{
			Active:             true,
			Mode:               glassOpticsInternalOnly,
			InternalRefract:    true,
			CrossBoundary:      false,
			EnvReflect:         false,
			MultiDistance:      false,
			WindowEdgeFade:     true,
			ProfilePow:         3.4,
			IOR:                1.50,
			RefractDir:         -1,
			RimScale:           1,
			ShiftScale:         1,
			DispersionScale:    0.90,
			BlurOverride:       -1,
			BodyBlur:           5,
			RimGlowStrength:    0.20,
			RimGlowWidth:       2.2,
			InnerBloomStrength: 0,
			GlowChroma:         1.25,
			DensityScale:       0.92,
			SatScale:           1.0,
			HairScale:          1.0,
		}
		if dark {
			p.BodyBlur = 5.5
			p.RimGlowStrength = 0.12
			p.DensityScale = 0.94
		}
		return p
	default:
		return glassOpticsParams{}
	}
}

// blendSurfaceOptics 让 popMorph 从清透小按钮（mix=0）向轻量双模糊浮层（mix=1）形变时平滑过渡，避免接缝跳变。
func blendSurfaceOptics(role glassRole, dark bool, reflectOn bool, mixT float32) glassOpticsParams {
	dst := glassRoleOptics(role, dark, reflectOn)
	if !dst.Active {
		return dst
	}
	t := min(max(mixT, 0), 1)
	if t >= 0.999 {
		return dst
	}
	if t <= 0.001 {
		return glassOpticsParams{}
	}
	base := glassTuned[b2i(dark)]
	out := dst
	if dst.BlurOverride >= 0 {
		out.BlurOverride = lerp(base.Blur, dst.BlurOverride, t)
	}
	out.BodyBlur = lerp(base.Blur, dst.BodyBlur, t)
	out.ProfilePow = lerp(4.0, dst.ProfilePow, t)
	out.IOR = lerp(1.5, dst.IOR, t)
	out.RefractDir = lerp(-1.0, dst.RefractDir, t)
	out.RimGlowStrength = dst.RimGlowStrength * t
	out.ReflectStrength = dst.ReflectStrength * t
	out.DensityScale = lerp(1.0, dst.DensityScale, t)
	out.RimScale = lerp(1.0, dst.RimScale, t)
	out.ShiftScale = lerp(1.0, dst.ShiftScale, t)
	out.DispersionScale = lerp(1.0, dst.DispersionScale, t)
	return out
}

// glassOpticsPreset 返回各实验模式在浅色 / 深色主题下各自独立校准的默认参数。
// Combined 即侧栏所用：三环外反射参数是实机手调的；主体模糊在基础模糊 2 DIP 上重新量过，
// 比原手调值轻约三成，换来折射带清晰、主体采样不透残影且 GPU 开销可控（取样点数见 bodyGaussTaps）。
func glassOpticsPreset(mode glassOpticsMode, dark bool) glassOpticsParams {
	// 浅色：主体 6.5 DIP，环境模糊 24，三环 16/32/54，轻盈薄雾感
	p := glassOpticsParams{
		Active:             mode != glassOpticsOriginal,
		Mode:               mode,
		WindowEdgeFade:     true,
		ProfilePow:         3.4,
		IOR:                1.50,
		RefractDir:         -1,
		RimScale:           1,
		ShiftScale:         1,
		DispersionScale:    0.90,
		OutsideDist:        32,
		InsideDist:         16,
		ReflectBand:        62,
		ReflectFalloff:     3.0,
		ReflectStrength:    1.00,
		DeltaGain:          1.15,
		MaxDelta:           0.34,
		BodyBlur:           6.5,
		EnvBlur:            24.0,
		MultiSpread:        0.90,
		MultiFarBias:       0.45,
		RimGlowStrength:    0.84,
		RimGlowWidth:       2.4,
		InnerBloomStrength: 0.52,
		GlowChroma:         1.55,
		BlurOverride:       -1,
		DensityScale:       0.86,
		SatScale:           1.00,
		HairScale:          1.00,
	}
	if dark {
		// 深色：主体 7 DIP，环境模糊 25.5，三环 16/32/54，极克制烟熏微光
		p.OutsideDist = 32
		p.InsideDist = 16
		p.ReflectBand = 42
		p.ReflectFalloff = 3.5
		p.ReflectStrength = 0.42
		p.DeltaGain = 1.20
		p.MaxDelta = 0.38
		p.BodyBlur = 7
		p.EnvBlur = 25.5
		p.MultiSpread = 0.90
		p.MultiFarBias = 0.42
		p.RimGlowStrength = 0.12
		p.RimGlowWidth = 2.2
		p.InnerBloomStrength = 0.12
		p.GlowChroma = 1.38
		p.DensityScale = 0.90
	}
	switch mode {
	case glassOpticsOriginal:
		p.Active = false
		p.InternalRefract = true
		p.CrossBoundary = false
		p.EnvReflect = false
		p.MultiDistance = false
		p.BlurOverride = -1
		p.BodyBlur = 0
		p.EnvBlur = 0
		p.RimGlowStrength = 0
		p.DensityScale = 1.0
	case glassOpticsInternalOnly:
		// 双模糊奶油主体 + 轻度自导光边缘，无拐角折痕。
		p.InternalRefract = true
		p.CrossBoundary = false
		p.EnvReflect = false
		p.MultiDistance = false
		p.RefractDir = -1.0
		p.EnvBlur = 0
		p.RimGlowStrength = 0.36
		if dark {
			p.RimGlowStrength = 0.18
		}
	case glassOpticsCrossOnly:
		// 解除几何边界限制并温和向玻璃外沿拉入外部背景，配双模糊平滑拐角。
		p.InternalRefract = true
		p.CrossBoundary = true
		p.EnvReflect = false
		p.MultiDistance = false
		p.RefractDir = 0.75
		p.ProfilePow = 3.2
		p.EnvBlur = 0
		p.RimGlowStrength = 0.30
		if dark {
			p.RimGlowStrength = 0.18
		}
	case glassOpticsReflectOnly:
		// 仅外部环境反射（宽模糊 + 三环多距离）。
		p.InternalRefract = false
		p.CrossBoundary = false
		p.EnvReflect = true
		p.MultiDistance = true
	case glassOpticsCombined:
		// 侧栏组合：主体柔化 + 拐角平滑 + 轮廓锚定三环外部环境反射。
		p.InternalRefract = true
		p.CrossBoundary = true
		p.EnvReflect = true
		p.MultiDistance = true
	}
	return p
}

// glassOpticsNow 是全局激活的光学实验覆写；默认 Active=false，不影响正式应用路径。
var glassOpticsNow glassOpticsParams

func setGlassOptics(p glassOpticsParams) {
	glassOpticsNow = p
	glassRev++
}

func activeGlassOptics(override *glassOpticsParams, role glassRole, dark bool, styleMix float32, hasDrop bool) glassOpticsParams {
	if override != nil {
		return *override
	}
	if glassOpticsNow.Active {
		return glassOpticsNow
	}
	if role == glassRoleCrisp {
		return glassOpticsParams{}
	}
	if hasDrop {
		return blendSurfaceOptics(role, dark, glassEnvReflectNow, styleMix)
	}
	return glassRoleOptics(role, dark, glassEnvReflectNow)
}

// resolvedOptics 是按当前组件短边尺寸与局部光学厚度解析后的最终着色器参数（DIP）。
type resolvedOptics struct {
	captureMargin float32 // 向四周外扩的背景捕获边距（DIP）；0 表示原版紧贴绘制框
	rim           float32
	shift         float32
	dispersion    float32
	blur          float32
	thin, dense   float32
	sat           float32
	hair          float32

	flags       [4]float32 // (internalOn, crossOn, reflectOn, refractDir)
	refract     [4]float32 // (profilePow, ior, bodyExtraBlur, envBlur)
	bodyTaps    float32    // 主体高斯模糊的采样点数，见 bodyGaussTaps
	reflectGeom [4]float32 // (outsideDist, insideDist, bandDepth, falloffPow)
	reflectGain [4]float32 // (strength, deltaGain, maxDelta, windowEdgeFade)
	dualGlow    [4]float32 // (rimGlowStrength, rimGlowWidth, innerBloomStrength, glowChroma)
	multiSample [4]float32 // (multiOn, spread, farBias, insideFar)
}

const (
	// 大面积玻璃按局部光学厚度上限（64 DIP）自适应，避免像侧栏一样被高度拉成数百像素的超远采样。
	opticsLocalThickCap = float32(64)
	opticsCaptureCap    = float32(152)
)

// resolveOptics 把光学参数按具体组件尺寸解析为着色器 uniform 与背景捕获外扩边距。
// 无论小型胶囊（32 DIP）、中型浮层还是大面积侧栏（220×700 DIP），都走同一套尺寸自适应公式。
func resolveOptics(opt glassOpticsParams, shortSide float32, l glassLook, baseRim float32, frost bool) resolvedOptics {
	baseShift := l.Edge * baseRim
	out := resolvedOptics{
		rim:        baseRim,
		shift:      baseShift,
		dispersion: l.Dispersion,
		blur:       l.Blur,
		thin:       l.Thin,
		dense:      l.Dense,
		sat:        l.Sat,
		hair:       l.Hair,
		// 原版路径：internalOn=1, crossOn=1(不额外跑 clampInside，保持原版逐像素指令), reflectOn=0, dir=-1
		flags:   [4]float32{1, 1, 0, -1},
		refract: [4]float32{4.0, 1.5, 0, 0},
	}
	if !opt.Active || frost {
		return out
	}

	if opt.BlurOverride >= 0 {
		out.blur = min(max(opt.BlurOverride, 0), 24)
	}
	densScale := min(max(opt.DensityScale, 0.2), 1.5)
	out.thin = min(max(l.Thin*densScale, 0), 0.92)
	out.dense = min(max(l.Dense*densScale, 0), 0.95)
	out.sat = min(max(l.Sat*min(max(opt.SatScale, 0.5), 1.8), 0.5), 2.8)
	out.hair = min(max(l.Hair*min(max(opt.HairScale, 0), 2.5), 0), 1)

	rimScale := min(max(opt.RimScale, 0), 2.5)
	shiftScale := min(max(opt.ShiftScale, 0), 3.0)
	dispScale := min(max(opt.DispersionScale, 0), 3.0)

	// 小组件在关闭透镜最小门槛保护时仍受短边一半限制，避免内折超出几何中心过多
	maxRim := shortSide * 0.48
	if baseRim > 0 {
		out.rim = min(baseRim*rimScale, maxRim)
	} else if opt.InternalRefract && shortSide >= 18 {
		out.rim = min(shortSide/lensRimShare*rimScale, maxRim)
	}
	out.shift = l.Edge * out.rim * shiftScale
	out.dispersion = min(max(l.Dispersion*dispScale, 0), 0.6)

	var internalOn, crossOn, reflectOn float32
	if opt.InternalRefract {
		internalOn = 1
	} else {
		out.rim = 0
		out.shift = 0
		out.dispersion = 0
	}
	if opt.CrossBoundary {
		crossOn = 1
	}
	if opt.EnvReflect {
		reflectOn = 1
	}
	dir := min(max(opt.RefractDir, -1), 1)
	if dir == 0 {
		dir = -1
	}
	out.flags = [4]float32{internalOn, crossOn, reflectOn, dir}

	prof := min(max(opt.ProfilePow, 1.5), 8.0)
	ior := min(max(opt.IOR, 1.05), 2.4)

	// 双模糊计算：基于高斯方差可加性 σ_total² = σ_base² + σ_extra²，
	// 用 MyGo 硬件 Blur 作为基础层（折射边），在片元内对主体与外部环境发光各自叠加平滑二次柔化。
	bodyExtra := float32(0)
	if opt.BodyBlur > out.blur+0.25 {
		bodyExtra = float32(math.Sqrt(float64(opt.BodyBlur*opt.BodyBlur - out.blur*out.blur)))
		bodyExtra = min(bodyExtra, 24)
		out.bodyTaps = bodyGaussTaps(bodyExtra, out.blur)
	}
	// 按短边局部光学厚度自适应采样距离、环境模糊半径与反射带深度。
	localThick := min(max(shortSide*0.5, 8), opticsLocalThickCap)
	sizeScale := min(max(localThick/48.0, 0.35), 1.0)
	envBlur := float32(0)
	if opt.EnvReflect && opt.EnvBlur > 0.25 {
		envBlur = min(max(opt.EnvBlur*max(sizeScale, 0.55), 0), 28)
	}
	out.refract = [4]float32{prof, ior, bodyExtra, envBlur}

	outsideDist := min(max(opt.OutsideDist*sizeScale, 6), 120)
	insideDist := min(max(opt.InsideDist*sizeScale, 4), max(shortSide*0.42, 4))
	bandDepth := min(max(opt.ReflectBand*sizeScale, 6), max(shortSide*0.5*0.58, 6))
	falloff := min(max(opt.ReflectFalloff, 0.8), 5.0)
	out.reflectGeom = [4]float32{outsideDist, insideDist, bandDepth, falloff}

	var edgeFade float32
	if opt.WindowEdgeFade {
		edgeFade = 1
	}
	out.reflectGain = [4]float32{
		min(max(opt.ReflectStrength, 0), 2.0),
		min(max(opt.DeltaGain, 0), 4.0),
		min(max(opt.MaxDelta, 0.05), 2.0),
		edgeFade,
	}
	out.dualGlow = [4]float32{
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
	out.multiSample = [4]float32{multiOn, spread, farBias, insideFar}

	// 计算实际需要外扩的 GPU 背景捕获边距：覆盖外拉的跨边界折射、单/多距离最远采样环及主体模糊盘外沿。
	// MyGo 硬件 BackdropOf 自身已按约 2.8*blur 外扩，落在这份余量里的采样不必再外扩捕获框。
	// 向内弯（dir < 0）的折射只读几何内部，跨边界与否都不需要外扩。
	var need float32
	freeBlurReach := out.blur * 2.5
	if opt.InternalRefract && opt.CrossBoundary && dir > 0 && out.shift > 0 {
		need = max(need, out.shift*(1+out.dispersion)+2)
	}
	if opt.EnvReflect && (out.reflectGain[0] > 0.001 || out.dualGlow[0] > 0.001) && outsideDist > 0 {
		maxOut := outsideDist + envBlur
		if opt.MultiDistance {
			farDist := outsideDist * (1.0 + 0.75*spread)
			farBlur := envBlur * 1.45
			maxOut = farDist + farBlur
		}
		need = max(need, maxOut+2)
	}
	if bodyExtra > 0 {
		// 主体模糊盘半径 2.2 sigma（sampleBgGauss），有折射带时从带的两成深处才开始采（着色器 bodyMix 的起点）。
		var bodyStart float32
		if out.rim > 0 {
			bodyStart = 0.2 * max(out.rim, 10)
		}
		if bodyReach := bodyExtra*2.2 + 1 - bodyStart; bodyReach > freeBlurReach {
			need = max(need, bodyReach-freeBlurReach)
		}
	}
	if need > 0 {
		out.captureMargin = min(float32(math.Ceil(float64(need))), opticsCaptureCap)
	}
	return out
}

// bodyGaussTaps 是着色器 sampleBgGauss 在基础模糊 base 之上补 sigma 所需的螺旋点数：
// 半径 2.2 sigma 的圆盘上点距 ≈ 2.2 sigma·sqrt(π/n)，取到不超过基础模糊的 2 倍，即 n ≈ 3.8 (sigma/base)²。
// 点距再大，网格、文字会按原周期透出残影。上限 64：基础模糊调得很低时容许一点残影，不再加点。
func bodyGaussTaps(sigma, base float32) float32 {
	ratio := sigma / max(base, 0.5)
	return min(max(float32(math.Ceil(float64(3.8*ratio*ratio))), 12), 64)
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
