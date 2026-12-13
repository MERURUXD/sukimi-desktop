package upscale

import (
	"image"
	"testing"
)

func TestAnalyzeDimensionsAndTranslucent(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, 800, 1200))
	gp := Analyze(gray)
	if gp.Width != 800 || gp.Height != 1200 || gp.Translucent {
		t.Fatalf("不透明图分析异常：%+v", gp)
	}

	page := image.NewNRGBA(image.Rect(0, 0, 400, 600))
	for i := range page.Pix {
		page.Pix[i] = 255
	}
	if Analyze(page).Translucent {
		t.Fatal("全不透明的 NRGBA 不应判为透明页")
	}
	page.Pix[len(page.Pix)-1] = 0
	if !Analyze(page).Translucent {
		t.Fatal("含透明像素应判为透明页")
	}
}

func TestRouteAutoAndModelTiers(t *testing.T) {
	baseOnly := map[EngineID]bool{EngineDirectML: true, EngineSpan: true, EngineWaifu: true}
	both := map[EngineID]bool{EngineDirectML: true, EngineSpan: true, EngineWaifu: true, EngineAnimeSharpV4: true}
	addonOnly := map[EngineID]bool{EngineAnimeSharpV4: true}
	none := map[EngineID]bool{}

	// 1. 未安装基础引擎（或仅装了扩展模型未装运行时）-> 退回着色器
	for _, inst := range []map[EngineID]bool{none, addonOnly} {
		d := Route(RouteRequest{
			Mode:      ModeAuto,
			Profile:   ImageProfile{Width: 800, Height: 1200},
			Installed: inst,
		})
		if d.Kind != DecisionShader || d.Reason != ReasonNoEngine {
			t.Fatalf("缺少 DirectML 运行时路由异常（inst=%v）：%+v", inst, d)
		}
	}

	// 2. 超安全上限 -> 退回着色器
	d := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1600, Height: 3000},
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonTooLarge {
		t.Fatalf("超大条漫应跳过 AI：%+v", d)
	}

	// 3. 高清图（>=1400px 或接近目标屏幕尺寸）-> 跳过 AI 走清晰缩放
	d = Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1456, Height: 2048},
		TargetH:   1440,
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonHighRes {
		t.Fatalf("高清页应跳过 AI：%+v", d)
	}
	d = Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1050, Height: 1400},
		TargetH:   1440,
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonHighRes {
		t.Fatalf("接近目标高度的中高分图应跳过 AI：%+v", d)
	}

	// 4. 默认统一使用 Waifu2x V3 Art 2x（不分黑白/彩色，透明页也原生支持）
	dDef := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042, Translucent: true},
		TargetH:   1440,
		Installed: baseOnly,
	})
	if dDef.Kind != DecisionAI || dDef.Model != ModelWaifu2xV3Art || dDef.Reason != ReasonAutoAI {
		t.Fatalf("默认低清页自动路由异常：%+v", dDef)
	}

	// 5. 选轻量档（IllustrationJaNai V3detail SPAN 2x）
	dLight := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042},
		TargetH:   1440,
		Model:     ModelIJaNaiV3SPAN,
		Installed: baseOnly,
	})
	if dLight.Kind != DecisionAI || dLight.Model != ModelIJaNaiV3SPAN || dLight.Reason != ReasonAutoAI {
		t.Fatalf("轻量档路由异常：%+v", dLight)
	}

	// 6. 选极高画质档但尚未下载扩展包时，平滑回退到默认均衡档
	dFallback := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042},
		TargetH:   1440,
		Model:     ModelAnimeSharpV4,
		Installed: baseOnly,
	})
	if dFallback.Kind != DecisionAI || dFallback.Model != ModelWaifu2xV3Art {
		t.Fatalf("未装极高画质包时应回退 Waifu2x V3：%+v", dFallback)
	}

	// 7. 装齐后可选极高画质档，且 ModeAI 对高分图也强制执行
	dUltra := Route(RouteRequest{
		Mode:      ModeAI,
		Profile:   ImageProfile{Width: 1500, Height: 2000},
		Model:     ModelAnimeSharpV4,
		Installed: both,
	})
	if dUltra.Kind != DecisionAI || dUltra.Model != ModelAnimeSharpV4 || dUltra.Reason != ReasonManualAI {
		t.Fatalf("手动 AI 极高画质路由异常：%+v", dUltra)
	}

	// 检验三档预设数量与可用性辅助函数
	if got := len(Models()); got != 3 {
		t.Fatalf("预设模型应为 3 档，实际 %d", got)
	}
	if HasInstalled(addonOnly) {
		t.Fatal("仅装扩展模型而无基础 DirectML 运行时时 HasInstalled 应为 false")
	}
	if !HasInstalled(baseOnly) {
		t.Fatal("装好基础 DirectML 引擎后 HasInstalled 应为 true")
	}
}
