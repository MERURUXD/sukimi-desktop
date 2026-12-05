package upscale

import "image"

// ImageProfile 记录单页漫画的尺寸与透明通道特征。
type ImageProfile struct {
	Width, Height int
	// Translucent 表示整图有不全不透明的像素（逐像素判定，不是抽样）。
	Translucent bool
}

// RouteMode 表示用户选定的超分调度意图。
type RouteMode string

const (
	ModeAuto RouteMode = "auto"
	ModeAI   RouteMode = "ai"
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
	ReasonInvalid  DecisionReason = "invalid"
	ReasonTooLarge DecisionReason = "too_large"
	ReasonNoEngine DecisionReason = "no_engine"
	ReasonHighRes  DecisionReason = "high_res"
	ReasonAutoAI   DecisionReason = "auto_ai"
	ReasonManualAI DecisionReason = "manual_ai"
)

// RouteRequest 描述单页超分路由所需的上下文信息。
type RouteRequest struct {
	Mode      RouteMode
	Profile   ImageProfile
	TargetH   int // 目标渲染物理像素高度；0 表示未知
	Model     ModelID
	Installed map[EngineID]bool
}

// Decision 是超分路由器的输出结果。
type Decision struct {
	Kind   DecisionKind
	Model  ModelID
	Reason DecisionReason
}

// Analyze 提取单页尺寸与透明通道信息，不再按黑白/彩色区分模型。
func Analyze(img image.Image) ImageProfile {
	if img == nil {
		return ImageProfile{}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return ImageProfile{}
	}
	return ImageProfile{
		Width:       w,
		Height:      h,
		Translucent: isTranslucent(img),
	}
}

// Route 依据页面尺寸、已安装组件及用户选定档位决定执行路径与模型。
// 不区分黑白与彩色页，默认统一使用 Waifu2x V3 Art 2x（Noise 1）。
func Route(req RouteRequest) Decision {
	w, h := req.Profile.Width, req.Profile.Height
	if w <= 0 || h <= 0 {
		return Decision{Kind: DecisionShader, Reason: ReasonInvalid}
	}
	if max(w, h) > MaxInputSide || int64(w)*int64(h) > MaxInputPixels {
		return Decision{Kind: DecisionShader, Reason: ReasonTooLarge}
	}

	model, ok := pickModel(req.Model, req.Installed, ModelWaifu2xV3Art, ModelIJaNaiV3SPAN, ModelAnimeSharpV4)
	if !ok {
		return Decision{Kind: DecisionShader, Reason: ReasonNoEngine}
	}

	if req.Mode == ModeAI {
		return Decision{Kind: DecisionAI, Model: model, Reason: ReasonManualAI}
	}
	if isHighRes(w, h, req.TargetH) {
		return Decision{Kind: DecisionShader, Reason: ReasonHighRes}
	}
	return Decision{Kind: DecisionAI, Model: model, Reason: ReasonAutoAI}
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

func pickModel(override ModelID, installed map[EngineID]bool, order ...ModelID) (ModelID, bool) {
	if override != "" && ModelAvailable(override, installed) {
		return override, true
	}
	for _, id := range order {
		if ModelAvailable(id, installed) {
			return id, true
		}
	}
	return "", false
}
