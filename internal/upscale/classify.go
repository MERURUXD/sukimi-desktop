package upscale

import "image"

// ImageProfile describes a manga page's dimensions and opacity.
type ImageProfile struct {
	Width, Height int
	// Translucent reports non-opaque pixels for image types that implement Opaque; it does not sample pixels.
	Translucent bool
}

// RouteMode records the user's preference for selecting an upscaler.
type RouteMode string

const (
	ModeAuto RouteMode = "auto"
	ModeAI   RouteMode = "ai"
)

// DecisionKind distinguishes the built-in shader from AI inference.
type DecisionKind uint8

const (
	DecisionShader DecisionKind = iota
	DecisionAI
)

// DecisionReason explains the selected route to the UI and tests.
type DecisionReason string

const (
	ReasonInvalid  DecisionReason = "invalid"
	ReasonTooLarge DecisionReason = "too_large"
	ReasonNoEngine DecisionReason = "no_engine"
	ReasonHighRes  DecisionReason = "high_res"
	ReasonAutoAI   DecisionReason = "auto_ai"
	ReasonManualAI DecisionReason = "manual_ai"
)

// RouteRequest provides the inputs for choosing how to upscale one page or stitched spread.
type RouteRequest struct {
	Mode      RouteMode
	Profile   ImageProfile
	TargetH   int // Target render height in physical pixels, or zero if unknown.
	Model     ModelID
	Installed map[EngineID]bool
	// Stitched marks two pages joined horizontally into one spread.
	// It doubles the input size budget and evaluates high-res against each half's width.
	Stitched bool
}

// Decision describes the selected route, model, and reason.
type Decision struct {
	Kind   DecisionKind
	Model  ModelID
	Reason DecisionReason
}

// Analyze extracts dimensions and opacity; model selection does not depend on whether a page is monochrome or color.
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

// Route chooses the shader or model from page size, installed components, and the selected mode.
// The default model is Waifu2x V3 Art 2x (Noise 1) for both monochrome and color pages.
func Route(req RouteRequest) Decision {
	w, h := req.Profile.Width, req.Profile.Height
	if w <= 0 || h <= 0 {
		return Decision{Kind: DecisionShader, Reason: ReasonInvalid}
	}
	maxSide, maxPixels := MaxInputSide, int64(MaxInputPixels)
	if req.Stitched {
		maxSide *= 2
		maxPixels *= 2
	}
	if max(w, h) > maxSide || int64(w)*int64(h) > maxPixels {
		return Decision{Kind: DecisionShader, Reason: ReasonTooLarge}
	}

	model, ok := pickModel(req.Model, req.Installed, ModelWaifu2xV3Art, ModelIJaNaiV3SPAN, ModelAnimeSharpV4)
	if !ok {
		return Decision{Kind: DecisionShader, Reason: ReasonNoEngine}
	}

	if req.Mode == ModeAI {
		return Decision{Kind: DecisionAI, Model: model, Reason: ReasonManualAI}
	}
	effW := w
	if req.Stitched {
		effW = max(1, w/2)
	}
	if isHighRes(effW, h, req.TargetH) {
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
