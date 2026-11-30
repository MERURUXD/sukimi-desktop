package upscale

import (
	"image"
	"image/color"
	"testing"
)

func uniformImage(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestAnalyzeGrayscaleAndColor(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, 800, 1200))
	for y := range 1200 {
		for x := range 800 {
			gray.SetGray(x, y, color.Gray{Y: uint8((x + y) % 255)})
		}
	}
	gp := Analyze(gray)
	if gp.IsColor || gp.Width != 800 || gp.Height != 1200 {
		t.Fatalf("黑白灰阶图误判：%+v", gp)
	}

	// 低饱和扫描纸底色（色差 <= 10）应仍视为黑白页
	tintedPaper := uniformImage(400, 600, color.RGBA{R: 245, G: 242, B: 237, A: 255})
	tp := Analyze(tintedPaper)
	if tp.IsColor {
		t.Fatalf("轻微偏黄纸色不应判为彩页：%+v", tp)
	}

	// 大面积透明背景加 10% 彩色内容，剔除透明像素后应判为彩色页
	rgba := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for y := range 20 {
		for x := range 200 {
			rgba.SetRGBA(x, y, color.RGBA{R: 220, G: 40, B: 40, A: 255})
		}
	}
	cp := Analyze(rgba)
	if !cp.IsColor {
		t.Fatalf("彩色前景图应判为彩页：%+v", cp)
	}
}

func TestRouteAutoAndOverrides(t *testing.T) {
	both := map[EngineID]bool{EngineWaifu2x: true, EngineRealCUGAN: true}
	onlyWaifu := map[EngineID]bool{EngineWaifu2x: true}
	none := map[EngineID]bool{}

	// 1. 未安装引擎 -> 退回着色器
	d := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 800, Height: 1200, IsColor: false},
		Installed: none,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonNoEngine {
		t.Fatalf("未安装引擎路由异常：%+v", d)
	}

	// 2. 超安全上限 -> 退回着色器
	d = Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1600, Height: 3000, IsColor: true},
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonTooLarge {
		t.Fatalf("超大条漫应跳过 AI：%+v", d)
	}

	// 3. 高清图（>=1400px 或接近目标屏幕尺寸）-> 跳过 AI 走清晰缩放
	d = Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1456, Height: 2048, IsColor: false},
		TargetH:   1440,
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonHighRes {
		t.Fatalf("高清页应跳过 AI：%+v", d)
	}

	d = Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 1050, Height: 1400, IsColor: false},
		TargetH:   1440,
		Installed: both,
	})
	if d.Kind != DecisionShader || d.Reason != ReasonHighRes {
		t.Fatalf("接近目标高度的中高分图应跳过 AI：%+v", d)
	}

	// 4. 低清黑白自动走 Waifu2x，低清彩漫自动走 Real-CUGAN
	dBW := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042, IsColor: false},
		TargetH:   1440,
		Installed: both,
	})
	if dBW.Kind != DecisionAI || dBW.Model != ModelWaifu2xCunet || dBW.Reason != ReasonAutoBW {
		t.Fatalf("低清黑白自动路由不对：%+v", dBW)
	}

	dCol := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042, IsColor: true},
		TargetH:   1440,
		Installed: both,
	})
	if dCol.Kind != DecisionAI || dCol.Model != ModelRealCUGANConservative || dCol.Reason != ReasonAutoColor {
		t.Fatalf("低清彩漫自动路由不对：%+v", dCol)
	}
	if spec, ok := LookupModel(ModelRealCUGANConservative); !ok || spec.Noise != -1 {
		t.Fatalf("Real-CUGAN conservative 噪声参数应为 -1：%+v", spec)
	}
	if spec, ok := LookupModel(ModelRealCUGANPro); !ok || spec.Noise != -1 {
		t.Fatalf("Real-CUGAN pro conservative 噪声参数应为 -1：%+v", spec)
	}

	// 5. 只装了 Waifu2x 时，彩漫自动回退到 Waifu2x
	dFallback := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 728, Height: 1042, IsColor: true},
		TargetH:   1440,
		Installed: onlyWaifu,
	})
	if dFallback.Kind != DecisionAI || dFallback.Model != ModelWaifu2xCunet {
		t.Fatalf("单引擎回退失败：%+v", dFallback)
	}

	// 6. 自定义模型覆盖与手动强选
	dManual := Route(RouteRequest{
		Mode:          ModeColor,
		Profile:       ImageProfile{Width: 1500, Height: 2000, IsColor: false},
		OverrideColor: ModelRealCUGANDenoise2x,
		Installed:     both,
	})
	if dManual.Kind != DecisionAI || dManual.Model != ModelRealCUGANDenoise2x || dManual.Reason != ReasonManualColor {
		t.Fatalf("手动覆盖路由失败：%+v", dManual)
	}
}

func TestRouteKeepsTranslucentPagesOffWaifu2x(t *testing.T) {
	page := image.NewNRGBA(image.Rect(0, 0, 400, 600))
	for i := range page.Pix {
		page.Pix[i] = 255
	}
	if Analyze(page).Translucent {
		t.Fatal("全不透明的 NRGBA 不应判为透明页")
	}
	page.Pix[len(page.Pix)-1] = 0 // 抽样碰不到的最后一个像素
	prof := Analyze(page)
	if !prof.Translucent {
		t.Fatalf("有透明像素应判为透明页：%+v", prof)
	}

	both := map[EngineID]bool{EngineWaifu2x: true, EngineRealCUGAN: true}
	d := Route(RouteRequest{Mode: ModeBW, Profile: prof, OverrideBW: ModelWaifu2xCunet, Installed: both})
	if d.Kind != DecisionAI || d.Model != ModelRealCUGANConservative {
		t.Fatalf("透明页应改走 Real-CUGAN：%+v", d)
	}
	d = Route(RouteRequest{Mode: ModeAuto, Profile: prof, Installed: map[EngineID]bool{EngineWaifu2x: true}})
	if d.Kind != DecisionShader || d.Reason != ReasonTranslucent {
		t.Fatalf("只装了 Waifu2x 时透明页应回退着色器：%+v", d)
	}

	// 新版 Waifu2x V3 原生支持透明通道，不应被透明页绕开。
	dV3 := Route(RouteRequest{Mode: ModeAuto, Profile: prof, Installed: map[EngineID]bool{EngineWaifu2xV3: true}})
	if dV3.Kind != DecisionAI || dV3.Model != ModelWaifu2xV3Art {
		t.Fatalf("Waifu2x V3 应正常处理透明页：%+v", dV3)
	}
}

func TestRoutePrefersWaifu2xV3ForBW(t *testing.T) {
	all := map[EngineID]bool{EngineWaifu2xV3: true, EngineWaifu2x: true, EngineRealCUGAN: true}

	// 三个引擎都装时，黑白优先 V3，彩色保持 Real-CUGAN。
	dBW := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 800, Height: 1200, IsColor: false},
		TargetH:   1440,
		Installed: all,
	})
	if dBW.Kind != DecisionAI || dBW.Model != ModelWaifu2xV3Art || dBW.Reason != ReasonAutoBW {
		t.Fatalf("黑白页应优先路由到 Waifu2x V3：%+v", dBW)
	}

	dCol := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 800, Height: 1200, IsColor: true},
		TargetH:   1440,
		Installed: all,
	})
	if dCol.Kind != DecisionAI || dCol.Model != ModelRealCUGANConservative || dCol.Reason != ReasonAutoColor {
		t.Fatalf("彩色页应保持路由到 Real-CUGAN：%+v", dCol)
	}

	// 只装 V3 时，彩色页也自动回退到 V3。
	onlyV3 := map[EngineID]bool{EngineWaifu2xV3: true}
	dFallback := Route(RouteRequest{
		Mode:      ModeAuto,
		Profile:   ImageProfile{Width: 800, Height: 1200, IsColor: true},
		TargetH:   1440,
		Installed: onlyV3,
	})
	if dFallback.Kind != DecisionAI || dFallback.Model != ModelWaifu2xV3Art {
		t.Fatalf("仅安装 Waifu2x V3 时彩页应回退到 V3：%+v", dFallback)
	}
}
