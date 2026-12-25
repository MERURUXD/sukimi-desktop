package upscale

import (
	"crypto/sha256"
	"testing"
)

func TestRouteStitchedBudgetAndHighRes(t *testing.T) {
	installed := map[EngineID]bool{EngineDirectML: true, EngineWaifu: true}

	// Two 1199x1700 halves joined -> 2398x1700 (4.076M px).
	// Unstitched would exceed MaxInputPixels (4M) and look like short=1700 >= 1400.
	// With Stitched=true, budget doubles and short side is evaluated on half width (1199 < 1400).
	plain := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 2398, Height: 1700},
		TargetH:   2400,
		Installed: installed,
	})
	if plain.Kind != DecisionShader || plain.Reason != ReasonTooLarge {
		t.Fatalf("unstitched 2398x1700 decision = %+v, want shader/too_large", plain)
	}

	stitched := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 2398, Height: 1700},
		TargetH:   2400,
		Installed: installed,
		Stitched:  true,
	})
	if stitched.Kind != DecisionAI || stitched.Reason != ReasonAutoAI {
		t.Fatalf("stitched 2398x1700 decision = %+v, want AI/auto_ai", stitched)
	}

	// Two already high-res 1500x2100 halves joined -> 3000x2100 (6.3M px): half width 1500 >= 1400 -> high_res.
	highRes := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 3000, Height: 2100},
		TargetH:   2400,
		Installed: installed,
		Stitched:  true,
	})
	if highRes.Kind != DecisionShader || highRes.Reason != ReasonHighRes {
		t.Fatalf("stitched high-res 3000x2100 decision = %+v, want shader/high_res", highRes)
	}

	// Still enforces 2x cap (e.g., 5200x2000 > 5000 side and > 8M pixels).
	huge := Route(RouteRequest{
		Mode:      ModeAI,
		Profile:   ImageProfile{Width: 5200, Height: 2000},
		Installed: installed,
		Stitched:  true,
	})
	if huge.Kind != DecisionShader || huge.Reason != ReasonTooLarge {
		t.Fatalf("stitched 5200x2000 decision = %+v, want shader/too_large", huge)
	}
}

func TestStitchedCacheKeyIsolation(t *testing.T) {
	h1 := sha256.Sum256([]byte("page-1"))
	h2 := sha256.Sum256([]byte("page-2"))
	inst := map[EngineID]bool{EngineDirectML: true, EngineWaifu: true}

	kRTL := StitchedCacheKeyForModel(10, 4, 5, true, ModelWaifu2xV3Art, h1, h2, inst)
	kLTR := StitchedCacheKeyForModel(10, 4, 5, false, ModelWaifu2xV3Art, h1, h2, inst)
	kSingle := CacheKeyForModel(10, 4, ModelWaifu2xV3Art, h1, inst)
	kSwap := StitchedCacheKeyForModel(10, 4, 5, true, ModelWaifu2xV3Art, h2, h1, inst)

	if kRTL == kLTR {
		t.Errorf("RTL and LTR stitched cache keys must differ: %s", kRTL)
	}
	if kRTL == kSingle {
		t.Errorf("stitched and single-page cache keys must differ: %s", kRTL)
	}
	if kRTL == kSwap {
		t.Errorf("different page content hashes must produce different stitched cache keys: %s", kRTL)
	}
}
