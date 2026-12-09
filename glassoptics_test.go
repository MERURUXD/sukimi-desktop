package main

import (
	"image"
	"image/color"
	"math"
	"testing"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderGlassScaled(dark bool, scale float32, w, h int, back func(), build func()) *image.RGBA {
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(float32(w)), style.Height(float32(h))).Style(style.Background(style.Palette.Background)).Children(func() {
			back()
			build()
		})
	}, float32(w), float32(h), ui.TesterOptions{Dark: dark})
	if scale > 0 && scale != 1 {
		tt.SetScale(scale)
	}
	return tt.Image()
}

func sampleRGBA(img *image.RGBA, x, y int, scale float32) color.RGBA {
	px := min(max(int(math.Round(float64(float32(x)*scale))), 0), img.Bounds().Dx()-1)
	py := min(max(int(math.Round(float64(float32(y)*scale))), 0), img.Bounds().Dy()-1)
	return img.RGBAAt(px, py)
}

func TestGlassOpticsSizeAdaptiveNotHeightScaled(t *testing.T) {
	opt := glassReflectPreset(false)

	// 反射几何只看短边（局部光学厚度），侧栏再高也不会被拉成超远采样。
	r1 := resolveReflect(opt, 220, false)
	if r1.geom[0] > 120 || r1.geom[0] < 24 {
		t.Fatalf("侧栏外采距离超出合理区间：%.1f DIP", r1.geom[0])
	}

	// 小型开关（短边 24 DIP）：内采距离不得穿透对侧边界。
	sm := resolveReflect(opt, 24, false)
	if sm.geom[1] > 24*0.42+0.01 {
		t.Fatalf("小型组件内采距离 %.1f 超过短边 0.42 (%.1f)", sm.geom[1], 24*0.42)
	}
	if sm.geom[0] >= r1.geom[0] {
		t.Fatalf("小型组件外采距离 %.1f 应小于侧栏 %.1f", sm.geom[0], r1.geom[0])
	}

	// 不开反射不外扩捕获框，没有额外开销。
	if off := resolveReflect(glassReflectParams{}, 220, false); off != (resolvedReflect{}) {
		t.Fatalf("反射关闭时解析结果应为零值，实际 %+v", off)
	}
}

func TestGlassOpticsUniformBackgroundZeroDelta(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassPoints(t, image.Pt(64, 110), image.Pt(216, 110), image.Pt(140, 44), image.Pt(140, 176))

	box := ui.Rect{X: 60, Y: 40, W: 160, H: 140}
	noReflect := glassReflectParams{}
	withReflect := glassReflectPreset(false)
	withReflect.Strength = 1.0
	withReflect.DeltaGain = 2.0

	bg := flatBack(style.RGB(140, 150, 160))
	imgA := renderGlass(false, bg, liquid{reflect: &noReflect}, box)
	imgB := renderGlass(false, bg, liquid{reflect: &withReflect}, box)

	// 均匀背景下 seen == under，反射层原样放过折射底色。
	for _, pt := range [][2]int{{64, 110}, {216, 110}, {140, 44}, {140, 176}} {
		a, b := pixelAt(imgA, pt[0], pt[1]), pixelAt(imgB, pt[0], pt[1])
		if gap := colorGap(a, b); gap > 0 {
			t.Errorf("均匀背景点 (%d,%d) 反射前后色差过大：%v vs %v (gap=%d)", pt[0], pt[1], a, b, gap)
		}
	}
}

func TestGlassOpticsSeenUnderSignedReflection(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassPoints(t, image.Pt(174, 110), image.Pt(178, 110))

	box := ui.Rect{X: 40, Y: 40, W: 140, H: 140}
	baseOpt := glassReflectParams{}

	reflOpt := glassReflectPreset(false)
	reflOpt.OutsideDist = 36
	reflOpt.InsideDist = 18
	reflOpt.Band = 36
	reflOpt.Strength = 0.85
	reflOpt.DeltaGain = 1.8
	reflOpt.EnvBlur = 10

	// 场景 A：玻璃下是中灰，右侧外部是高饱和亮红 -> 右沿应增亮并明显偏红（正差分）。
	brightOutside := func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(style.RGB(90, 90, 95))).Style(style.Width(400), style.Height(300))
		ui.Box().Style(style.Position(style.Absolute), style.Left(192), style.Top(20), style.Background(style.RGB(250, 45, 45))).Style(style.Width(160), style.Height(200))
	}
	baseA := pixelAt(renderGlass(false, brightOutside, liquid{reflect: &baseOpt}, box), 174, 110)
	reflA := pixelAt(renderGlass(false, brightOutside, liquid{reflect: &reflOpt}, box), 174, 110)
	if int(reflA.R)-int(baseA.R) < 12 {
		t.Errorf("亮红外部环境未在玻璃右沿产生正色差增亮/染红：base=%v reflect=%v", baseA, reflA)
	}

	// 场景 B：深色玻璃下是暗灰，右侧外部是高饱和发光绿块 -> 右沿应产生明亮发光边与绿光晕染。
	darkGlowOutside := func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(style.RGB(26, 28, 34))).Style(style.Width(400), style.Height(300))
		ui.Box().Style(style.Position(style.Absolute), style.Left(192), style.Top(20), style.Background(style.RGB(56, 245, 132))).Style(style.Width(160), style.Height(200))
	}
	baseDark := glassReflectParams{}
	reflDark := glassReflectPreset(true)
	reflDark.OutsideDist = 34
	reflDark.InsideDist = 16
	reflDark.Band = 32
	reflDark.EnvBlur = 12
	baseB := pixelAt(renderGlass(true, darkGlowOutside, liquid{reflect: &baseDark}, box), 178, 110)
	reflB := pixelAt(renderGlass(true, darkGlowOutside, liquid{reflect: &reflDark}, box), 178, 110)
	if int(reflB.G)-int(baseB.G) < 24 {
		t.Errorf("深色玻璃未在亮绿外部环境下产生发光导光边：base=%v reflect=%v", baseB, reflB)
	}
}

func TestGlassOpticsCornerSmoothNoDiagonalSeam(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassPoints(t, image.Pt(177, 71), image.Pt(179, 73))

	// 复现圆角半径(18 DIP)小于反射带宽(38 DIP)的场景：顶部亮红、右侧亮蓝，检查 45° 对角线两侧无硬跳变折痕。
	box := ui.Rect{X: 40, Y: 50, W: 160, H: 160}
	scene := func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(style.RGB(28, 30, 36))).Style(style.Width(400), style.Height(300))
		ui.Box().Style(style.Position(style.Absolute), style.Left(40), style.Top(0), style.Background(style.RGB(250, 72, 92))).Style(style.Width(160), style.Height(42))
		ui.Box().Style(style.Position(style.Absolute), style.Left(208), style.Top(50), style.Background(style.RGB(52, 138, 250))).Style(style.Width(140), style.Height(160))
	}
	opt := glassReflectPreset(true)
	opt.Band = 40
	opt.OutsideDist = 36
	opt.EnvBlur = 14
	img := renderGlass(true, scene, liquid{reflect: &opt}, box)

	// 右上角内侧深度 t ≈ 22 DIP（已超过圆角半径 18 DIP）处，跨 45° 对角线采样相邻 2 像素，不应出现硬折痕突变。
	// 右上角顶点在 (200, 50)，对角线为 (200-k, 50+k)；取 k=22 -> (178, 72)，两侧邻点 (177, 71) 与 (179, 73) 垂直于对角线：
	// 垂直对角线方向是 (+1, +1) 与 (-1, -1)，切向是 (-1, +1)，因此跨对角线两侧为 (177, 73) 与 (179, 71)。
	a := pixelAt(img, 177, 71)
	b := pixelAt(img, 179, 73)
	if gap := colorGap(a, b); gap > 14 {
		t.Errorf("圆角 45° 对角线两侧仍存在明显折痕突变：(177,71)=%v vs (179,73)=%v (gap=%d)", a, b, gap)
	}
}

func TestGlassOpticsMultiDistanceBridgesGapAndKeepsInnerBloom(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassPoints(t, image.Pt(164, 110), image.Pt(174, 110))

	// 玻璃右沿在 X=180，右侧留 14 DIP 暗缝后从 X=194 起放亮红封面。
	// 检查深入玻璃内侧 t=18 DIP（X=162）处：单距离(OutsideDist=28) 从 X=162 外偏 28 只到 X=190（落回暗缝！），
	// 而轮廓锚定的多距离三环从 X=180 起采样 Near/Mid/Far，仍能稳定感知外部红光且均匀背景零漂移。
	box := ui.Rect{X: 40, Y: 40, W: 140, H: 140}
	scene := func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(style.RGB(24, 26, 32))).Style(style.Width(400), style.Height(300))
		ui.Box().Style(style.Position(style.Absolute), style.Left(194), style.Top(20), style.Background(style.RGB(252, 68, 76))).Style(style.Width(160), style.Height(200))
	}

	single := glassReflectPreset(true)
	single.MultiDistance = false
	single.OutsideDist = 28
	single.Band = 32
	single.Falloff = 2.4
	single.InnerBloomStrength = 0.45
	single.EnvBlur = 8

	multi := single
	multi.MultiDistance = true
	multi.MultiSpread = 0.95
	multi.MultiFarBias = 0.50

	pxSingle := pixelAt(renderGlass(true, scene, liquid{reflect: &single}, box), 164, 110)
	pxMulti := pixelAt(renderGlass(true, scene, liquid{reflect: &multi}, box), 164, 110)
	if int(pxMulti.R) <= int(pxSingle.R)+6 {
		t.Errorf("深入玻璃内侧 16 DIP 处，多距离轮廓锚定采样应跨过 14 DIP 暗缝保持更强红光晕染：single=%v multi=%v", pxSingle, pxMulti)
	}

	// 均匀背景下多距离采样差分仍必须为零。
	bg := flatBack(style.RGB(32, 34, 40))
	noRefl := glassReflectParams{}
	uA := pixelAt(renderGlass(true, bg, liquid{reflect: &noRefl}, box), 174, 110)
	uB := pixelAt(renderGlass(true, bg, liquid{reflect: &multi}, box), 174, 110)
	if gap := colorGap(uA, uB); gap > 0 {
		t.Errorf("均匀背景下多距离三环采样出现非零漂移：base=%v multi=%v (gap=%d)", uA, uB, gap)
	}
}

func TestGlassOpticsStaticAndMorphParity(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassPoints(t, image.Pt(58, 100), image.Pt(130, 100), image.Pt(202, 100), image.Pt(130, 48))

	opt := glassReflectPreset(false)
	box := ui.Rect{X: 50, Y: 40, W: 160, H: 120}

	staticImg := renderGlass(false, stripeBack, liquid{reflect: &opt}, box)
	morphImg := renderGlassScaled(false, 1, 400, 300, stripeBack, func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y)).Style(style.Width(box.W), style.Height(box.H)).Material(morphSurface{
			Platter:  ui.Rect{X: 0, Y: 0, W: box.W, H: box.H},
			PlatterR: 24,
			Alpha:    1,
			Reflect:  &opt,
		})
	})

	// 静止态 liquid 与单块 morphSurface 共用同一套光学模型，像素应完全一致，避免切换跳变。
	for _, pt := range [][2]int{{58, 100}, {130, 100}, {202, 100}, {130, 48}} {
		a, b := pixelAt(staticImg, pt[0], pt[1]), pixelAt(morphImg, pt[0], pt[1])
		if gap := colorGap(a, b); gap > 1 {
			t.Errorf("静止态与形变态在 (%d,%d) 不一致：static=%v morph=%v (gap=%d)", pt[0], pt[1], a, b, gap)
		}
	}
}

func TestGlassOpticsMultiDPIWindowEdgeAndMultiGlass(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)

	for _, dark := range []bool{false, true} {
		opt := glassReflectPreset(dark)
		for _, scale := range []float32{1.0, 1.5} {
			sampleGlassClips(t, sampleScaledPointClips(scale, image.Pt(12, 120), image.Pt(122, 120), image.Pt(150, 36))...)
			// 贴近窗口左缘（X=8）的侧栏 + 相邻第二个玻璃胶囊，验证窗口边界、多玻璃共存与 DPI 一致性。
			img := renderGlassScaled(dark, scale, 360, 240, func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(140), style.Top(12), style.Background(style.RGB(220, 72, 92))).Style(style.Width(200), style.Height(216))
			}, func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(8), style.Top(12), style.Radius(18)).Style(style.Width(120), style.Height(216)).Material(liquid{reflect: &opt})
				ui.Box().Style(style.Position(style.Absolute), style.Left(140), style.Top(16), style.Radius(20)).Style(style.Width(180), style.Height(40)).Material(liquid{reflect: &opt})
			})
			// 验证贴窗边缘和相邻玻璃交界处均为有效不透明混合结果，无异常黑边或透明破洞。
			for _, pt := range [][2]int{{12, 120}, {122, 120}, {150, 36}} {
				px := sampleRGBA(img, pt[0], pt[1], scale)
				if px.A != 255 {
					t.Errorf("dark=%v scale=%.1f 点(%d,%d) Alpha=%d 期望 255", dark, scale, pt[0], pt[1], px.A)
				}
			}
		}
	}
}

func TestComponentLabOpticsPageInteractions(t *testing.T) {
	heavyTest(t)
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	epoch = ui.NewSignal(0)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setGlassReflectLab(nil)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(820))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	// 切换到「液态玻璃光学」页面，验证全局实验态自动激活
	if err := tt.Click("液态玻璃光学"); err != nil {
		t.Fatalf("点击液态玻璃光学导航失败：%v", err)
	}
	tt.Frame()
	if lab.page != labOptics {
		t.Fatalf("预期切到 %q，实际 %q", labOptics, lab.page)
	}
	if glassReflectLab == nil {
		t.Fatal("进入光学实验页后应接管全局反射覆写")
	}

	// 依次验证 4 个侧栏对照场景
	for sc := 0; sc <= 3; sc++ {
		act(func() { lab.optics.sceneIdx = sc })()
		tt.Frame()
	}

	// 验证浅色 / 深色参数槽相互独立：修改浅色参数后切深色，深色保留自己的独立值，切回浅色仍保留微调值。
	act(func() { lab.dark = false })()
	tt.Frame()
	act(func() {
		lab.optics.current(false).Strength = 0.22
		lab.optics.customized[0] = true
	})()
	tt.Frame()
	darkOrigStrength := lab.optics.current(true).Strength
	act(func() { lab.dark = true })()
	tt.Frame()
	if glassReflectLab.Strength != darkOrigStrength {
		t.Fatalf("切深色后应使用深色独立参数 %.2f，实际 %.2f", darkOrigStrength, glassReflectLab.Strength)
	}
	act(func() { lab.dark = false })()
	tt.Frame()
	if glassReflectLab.Strength != 0.22 {
		t.Fatalf("切回浅色后应保留浅色微调值 0.22，实际 %.2f", glassReflectLab.Strength)
	}

	// 验证缩放、深浅主题切换、Popover 打开与中断关闭
	act(func() { lab.dark = true })()
	tt.Resize(float32(1120), float32(740))
	tt.Frame()
	act(func() { lab.optics.medPopOpen = true })()
	tt.Frame()
	act(func() { lab.optics.medPopOpen = false })()
	tt.Frame()

	// 离开光学实验页时应清掉全局覆写，不污染其他页面
	if err := tt.Click("设计基础"); err != nil {
		t.Fatalf("切回设计基础失败：%v", err)
	}
	tt.Frame()
	if glassReflectLab != nil {
		t.Fatal("离开光学实验页后全局反射覆写应清空")
	}
}

func TestGlassReflectConfig(t *testing.T) {
	savedReflect := glassEnvReflectNow
	t.Cleanup(func() { setGlassEnvReflect(savedReflect) })

	// 默认配置开启外部环境反射，"off" 关闭；applyGlassConfig 同步全局状态。
	cfg := &config{}
	if !cfg.glassReflect() {
		t.Fatal("默认配置应开启外部环境反射")
	}
	applyGlassConfig(cfg)
	if !glassEnvReflectNow {
		t.Fatal("applyGlassConfig 默认应开启 glassEnvReflectNow")
	}
	cfg.GlassReflect = "off"
	if cfg.glassReflect() {
		t.Fatal("GlassReflect=off 应关闭外部环境反射")
	}
	applyGlassConfig(cfg)
	if glassEnvReflectNow {
		t.Fatal("applyGlassConfig 应同步关闭 glassEnvReflectNow")
	}
}

func TestComponentLabOpticsPageEnglishLocale(t *testing.T) {
	heavyTest(t)
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	epoch = ui.NewSignal(0)
	savedStyle := glassStyleNow
	t.Cleanup(func() {
		setGlassReflectLab(nil)
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	})

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	act(func() {
		lab.page = labOptics
		lab.optics.showTuner = true
		lab.optics.medPopOpen = true
	})()

	tt := ui.NewTester(func() {
		lab.syncEnvironment()
		ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			lab.opticsPage()
		})
	}, float32(1280), float32(2600))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})

	checkNoHan := func(scene int) {
		act(func() { lab.optics.sceneIdx = scene })()
		tt.Frame()
		for _, s := range tt.Texts() {
			for _, r := range s {
				if unicode.Is(unicode.Han, r) {
					t.Errorf("英文环境下 opticsPage(scene=%d) 仍含未本地化中文文案 %q", scene, s)
					break
				}
			}
		}
	}

	checkNoHan(0)
	for _, want := range []string{
		"Next Cover",
		"3-Ring Multi-Distance",
		"Outside dist (DIP)",
		"Env halo blur (DIP)",
		"Refracting Lens Slider",
		"Switch A",
		"Floating Glass Menu",
		"Medium Glass Popover",
		"Luminous Rim Pill",
	} {
		if !tt.HasText(want) {
			t.Errorf("英文环境下 opticsPage 缺少预期译文 %q", want)
		}
	}

	checkNoHan(2)
	if !tt.HasText("Detail Backdrop Extension") {
		t.Errorf("英文环境下场景 3 缺少预期标题 Detail Backdrop Extension")
	}
}
