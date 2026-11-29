package upscale

import (
	"image"
	"maps"
)

// 图像内容判定阈值：沿长边最多采样 200 点，统计色度差超过 15 的不透明像素占比。
const (
	analyzeSampleMax = 200
	chromaThreshold  = 15
	colorRatioMin    = 0.02
)

// ImageProfile 记录单页漫画的尺寸与色彩特征。
type ImageProfile struct {
	Width, Height int
	ColorRatio    float64
	IsColor       bool
	// Translucent 表示整图有不全不透明的像素（逐像素判定，不是抽样）。
	Translucent bool
}

// RouteMode 表示用户选定的超分调度意图。
type RouteMode string

const (
	ModeAuto  RouteMode = "auto"
	ModeBW    RouteMode = "ai_bw"
	ModeColor RouteMode = "ai_color"
)

// DecisionKind 标识单页最终应走内置着色器还是 AI 模型。
type DecisionKind uint8

const (
	DecisionShader DecisionKind = iota
	DecisionAI
)

// DecisionReason 说明路由得出该决定的原因，便于界面展示与测试断言。
type DecisionReason string

const (
	ReasonInvalid     DecisionReason = "invalid"
	ReasonTooLarge    DecisionReason = "too_large"
	ReasonNoEngine    DecisionReason = "no_engine"
	ReasonTranslucent DecisionReason = "translucent"
	ReasonHighRes     DecisionReason = "high_res"
	ReasonAutoBW      DecisionReason = "auto_bw"
	ReasonAutoColor   DecisionReason = "auto_color"
	ReasonManualBW    DecisionReason = "manual_bw"
	ReasonManualColor DecisionReason = "manual_color"
)

// RouteRequest 描述单页内容路由所需的上下文信息。
type RouteRequest struct {
	Mode          RouteMode
	Profile       ImageProfile
	TargetH       int // 目标渲染物理像素高度；0 表示未知
	OverrideBW    ModelID
	OverrideColor ModelID
	Installed     map[EngineID]bool
}

// Decision 是内容路由器的输出结果。
type Decision struct {
	Kind   DecisionKind
	Model  ModelID
	Reason DecisionReason
}

// Analyze 对 img 做均匀抽样并统计是否为彩色页，不在整图上做像素拷贝。
func Analyze(img image.Image) ImageProfile {
	if img == nil {
		return ImageProfile{}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return ImageProfile{}
	}
	step := max(1, (max(w, h)+analyzeSampleMax-1)/analyzeSampleMax)
	var opaque, colorful int
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, a := img.At(x, y).RGBA()
			a8 := a >> 8
			if a8 < 128 {
				continue
			}
			opaque++
			r8, g8, b8 := r>>8, g>>8, bl>>8
			if a8 < 255 {
				r8 = min(255, r8*255/a8)
				g8 = min(255, g8*255/a8)
				b8 = min(255, b8*255/a8)
			}
			hi := max(r8, max(g8, b8))
			lo := min(r8, min(g8, b8))
			if hi-lo > chromaThreshold {
				colorful++
			}
		}
	}
	var ratio float64
	if opaque > 0 {
		ratio = float64(colorful) / float64(opaque)
	}
	return ImageProfile{
		Width:       w,
		Height:      h,
		ColorRatio:  ratio,
		IsColor:     opaque > 0 && ratio >= colorRatioMin,
		Translucent: isTranslucent(img),
	}
}

// Route 依据页面尺寸、色彩特征、已安装引擎及用户意图决定执行路径与模型。
func Route(req RouteRequest) Decision {
	w, h := req.Profile.Width, req.Profile.Height
	if w <= 0 || h <= 0 {
		return Decision{Kind: DecisionShader, Reason: ReasonInvalid}
	}
	if max(w, h) > MaxInputSide || int64(w)*int64(h) > MaxInputPixels {
		return Decision{Kind: DecisionShader, Reason: ReasonTooLarge}
	}

	installed := req.Installed
	if req.Profile.Translucent && installed[EngineWaifu2x] {
		// 见 dropOpaqueAlpha：真透明的页无法去掉透明通道，不交给 waifu2x
		installed = maps.Clone(installed)
		delete(installed, EngineWaifu2x)
	}
	bwModel, hasBW := pickModel(req.OverrideBW, ModelWaifu2xCunet, ModelRealCUGANConservative, installed)
	colorModel, hasColor := pickModel(req.OverrideColor, ModelRealCUGANConservative, ModelWaifu2xCunet, installed)
	if !hasBW && !hasColor {
		if req.Profile.Translucent && req.Installed[EngineWaifu2x] {
			return Decision{Kind: DecisionShader, Reason: ReasonTranslucent}
		}
		return Decision{Kind: DecisionShader, Reason: ReasonNoEngine}
	}

	switch req.Mode {
	case ModeBW:
		return Decision{Kind: DecisionAI, Model: bwModel, Reason: ReasonManualBW}
	case ModeColor:
		return Decision{Kind: DecisionAI, Model: colorModel, Reason: ReasonManualColor}
	}

	if isHighRes(w, h, req.TargetH) {
		return Decision{Kind: DecisionShader, Reason: ReasonHighRes}
	}
	if req.Profile.IsColor {
		return Decision{Kind: DecisionAI, Model: colorModel, Reason: ReasonAutoColor}
	}
	return Decision{Kind: DecisionAI, Model: bwModel, Reason: ReasonAutoBW}
}

func isHighRes(w, h, targetH int) bool {
	short := min(w, h)
	if short >= 1400 {
		return true
	}
	if targetH > 0 && short >= 1000 && float64(targetH)/float64(h) <= 1.25 {
		return true
	}
	return false
}

func isTranslucent(img image.Image) bool {
	o, ok := img.(interface{ Opaque() bool })
	return ok && !o.Opaque()
}

func pickModel(override, primary, fallback ModelID, installed map[EngineID]bool) (ModelID, bool) {
	if override != "" {
		if m, ok := LookupModel(override); ok && installed[m.Engine] {
			return m.ID, true
		}
	}
	if m, ok := LookupModel(primary); ok && installed[m.Engine] {
		return m.ID, true
	}
	if m, ok := LookupModel(fallback); ok && installed[m.Engine] {
		return m.ID, true
	}
	return "", false
}
