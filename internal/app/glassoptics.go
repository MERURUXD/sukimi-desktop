package app

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// glassReflectParams controls the external environment reflection layer for liquid glass.
//
// Shading has two stages. Refraction matches pre-#147 liquid glass pixel for pixel and uses only the user's settings:
// base blur, refraction band width, displacement, dispersion, and tint. Reflection then adds a subtle edge color
// from the difference between blurred samples in two outer rings (near and far) and an inner reference (seen − under).
// It never changes refraction sampling, displacement, blur, or dispersion; disabling it removes only the color spill.
type glassReflectParams struct {
	On             bool
	WindowEdgeFade bool // Fade outside-window samples by the captured texture alpha to avoid clamp streaks along the window edge.

	OutsideDist float32 // Adaptive sample distance in DIP: the near and far rings use 0.6× and 1.3×; the inner reference uses 0.5× before clamping.
	EnvBlur     float32 // Tangential blur scale in DIP. The outer seven-tap Gaussian uses spacing blur/3 and sigma 1.5 times that spacing.
	Band        float32 // Inward reach of the color spill in DIP; cap it at 0.29× the short side, with a 6 DIP floor.
	Falloff     float32 // Spill decay exponent; larger values concentrate the effect near the rim.
	Strength    float32 // Fraction of the sRGB luminance difference added at the rim.
	Chroma      float32 // Chroma gain relative to the luminance gain.
}

// glassEnvReflectNow tracks the sidebar-only setting 「外部环境反射」, enabled by default and persisted as GlassReflect.
var glassEnvReflectNow = true

func setGlassEnvReflect(on bool) {
	if glassEnvReflectNow == on {
		return
	}
	glassEnvReflectNow = on
	glassRev++
}

// glassReflectPreset matches the restrained sidebar reflection of Music on macOS 26 in light and dark mode:
// a predominantly chromatic edge lift of a few levels that fades over about 60 DIP, with no bright light-guide rim.
func glassReflectPreset(dark bool) glassReflectParams {
	p := glassReflectParams{
		On: true, WindowEdgeFade: true,
		OutsideDist: 32, EnvBlur: 28, Band: 60, Falloff: 1.4,
		Strength: 0.085, Chroma: 2.0,
	}
	if !dark {
		// The same color difference is subtler on a light base, so raise the gain; white covers still leave no trace.
		p.Strength = 0.15
	}
	return p
}

// glassReflectLab overrides reflection for all liquid glass in Component Lab's optics view and is cleared on exit.
var glassReflectLab *glassReflectParams

func setGlassReflectLab(p *glassReflectParams) {
	glassReflectLab = p
	glassRev++
}

// activeGlassReflect checks the per-element override, then the Lab override, then the sidebar setting.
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

// resolvedReflect holds short-side-scaled reflection uniforms. A zero value disables reflection (geom[2] is zero).
type resolvedReflect struct {
	captureMargin float32    // Extra backdrop capture margin on each side, in DIP.
	geom          [4]float32 // (outsideDist, insideDist, band, falloff)
	gain          [4]float32 // (strength, chroma, windowEdgeFade, envBlur)
}

const (
	// Cap local optical thickness at 64 DIP so a large sidebar does not sample hundreds of pixels away.
	opticsLocalThickCap = float32(64)
	opticsCaptureCap    = float32(152)
)

// resolveReflect scales reflection uniforms and the capture margin to the component's short side.
// Capsules, popovers, and large sidebars share the scaling; frosted glass does not receive this reflection layer.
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
	// Allow room for the far ring and its tangential taps (up to about ±1.08 blur), subject to the capture cap.
	margin := min(float32(math.Ceil(float64(outsideDist*1.3+blur*1.1+2))), opticsCaptureCap)
	return resolvedReflect{
		captureMargin: margin,
		geom:          [4]float32{outsideDist, insideDist, band, min(max(opt.Falloff, 0.5), 5.0)},
		gain:          [4]float32{min(opt.Strength, 0.5), min(max(opt.Chroma, 0), 4.0), edgeFade, blur},
	}
}

// glassBackdropFootprint estimates GPU capture texture sizes for one glass surface at a given DPI,
// using MyGo internal/scene.BackdropOf's formula: r.grab plus both r.backdrop buffers, at four bytes per BGRA8 pixel.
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
