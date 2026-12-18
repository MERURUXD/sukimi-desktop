package upscale

import (
	"image"
	"testing"
)

func TestAnalyzeDimensionsAndTranslucent(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, 800, 1200))
	gp := Analyze(gray)
	if gp.Width != 800 || gp.Height != 1200 || gp.Translucent {
		t.Fatalf("Unexpected analysis of an opaque image: %+v", gp)
	}

	page := image.NewNRGBA(image.Rect(0, 0, 400, 600))
	for i := range page.Pix {
		page.Pix[i] = 255
	}
	if Analyze(page).Translucent {
		t.Fatal("A fully opaque NRGBA image should not be classified as a transparent page")
	}
	page.Pix[len(page.Pix)-1] = 0
	if !Analyze(page).Translucent {
		t.Fatal("A page with transparent pixels should be classified as transparent")
	}
}

func TestRouteAutoAndModelTiers(t *testing.T) {
	baseOnly := map[EngineID]bool{EngineDirectML: true, EngineSpan: true, EngineWaifu: true}
	both := map[EngineID]bool{EngineDirectML: true, EngineSpan: true, EngineWaifu: true, EngineAnimeSharpV4: true}
	addonOnly := map[EngineID]bool{EngineAnimeSharpV4: true}
	none := map[EngineID]bool{}

	// 1. Without the base runtime, including when only an extension model is installed, fall back to the shader.
	for _, inst := range []map[EngineID]bool{none, addonOnly} {
		d := Route(RouteRequest{
			Mode:      ModeAuto,
			Profile:   ImageProfile{Width: 800, Height: 1200},
			Installed: inst,
		})
		if d.Kind != DecisionShader || d.Reason != ReasonNoEngine {
			t.Fatalf("Unexpected route without the DirectML runtime (inst=%v): %+v", inst, d)
		}
	}

	// 2. Fall back to the shader above the safety limit.
	d := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1600, Height: 3000},
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonTooLarge {
		t.Fatalf("Very large strip pages should skip AI upscaling: %+v", d)
	}

	// 3. A high-resolution page (at least 1400 px or close to the target display size) skips AI and uses sharp scaling.
	d = Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1456, Height: 2048},
		TargetH:   1440,
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonHighRes {
		t.Fatalf("High-resolution pages should skip AI upscaling: %+v", d)
	}
	d = Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1050, Height: 1400},
		TargetH:   1440,
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonHighRes {
		t.Fatalf("Medium- or high-resolution images close to the target height should skip AI upscaling: %+v", d)
	}

	// 4. Waifu2x V3 Art 2x is the default for monochrome and color and supports transparency directly.
	dDef := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042, Translucent: true},
		TargetH:   1440,
		Installed: baseOnly,
	})
	if dDef.Kind != DecisionAI || dDef.Model != ModelWaifu2xV3Art || dDef.Reason != ReasonAutoAI {
		t.Fatalf("Unexpected default automatic route for low-resolution pages: %+v", dDef)
	}

	// 5. Select the lightweight IllustrationJaNai V3detail SPAN 2x preset.
	dLight := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042},
		TargetH:   1440,
		Model:     ModelIJaNaiV3SPAN,
		Installed: baseOnly,
	})
	if dLight.Kind != DecisionAI || dLight.Model != ModelIJaNaiV3SPAN || dLight.Reason != ReasonAutoAI {
		t.Fatalf("Unexpected route for the lightweight tier: %+v", dLight)
	}

	// 6. An unavailable maximum-quality extension falls back to the default balanced preset.
	dFallback := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042},
		TargetH:   1440,
		Model:     ModelAnimeSharpV4,
		Installed: baseOnly,
	})
	if dFallback.Kind != DecisionAI || dFallback.Model != ModelWaifu2xV3Art {
		t.Fatalf("Should fall back to Waifu2x V3 without the highest-quality package: %+v", dFallback)
	}

	// 7. Installing the extension exposes maximum quality. ModeAI also forces inference on high-resolution pages.
	dUltra := Route(RouteRequest{
		Mode:      ModeAI,
		Profile:   ImageProfile{Width: 1500, Height: 2000},
		Model:     ModelAnimeSharpV4,
		Installed: both,
	})
	if dUltra.Kind != DecisionAI || dUltra.Model != ModelAnimeSharpV4 || dUltra.Reason != ReasonManualAI {
		t.Fatalf("Unexpected route for manually selected highest-quality AI upscaling: %+v", dUltra)
	}

	// Verify the three presets and their availability helpers.
	if got := len(Models()); got != 3 {
		t.Fatalf("Expected 3 preset model tiers, got %d", got)
	}
	if HasInstalled(addonOnly) {
		t.Fatal("HasInstalled should be false with an add-on model but no base DirectML runtime")
	}
	if !HasInstalled(baseOnly) {
		t.Fatal("HasInstalled should be true after installing the base DirectML engine")
	}
}
