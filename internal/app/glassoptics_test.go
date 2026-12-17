package app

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
		t.Fatalf("sidebar exterior sampling distance is out of range: %.1f DIP", r1.geom[0])
	}

	// 小型开关（短边 24 DIP）：内采距离不得穿透对侧边界。
	sm := resolveReflect(opt, 24, false)
	if sm.geom[1] > 24*0.42+0.01 {
		t.Fatalf("small component interior sampling distance %.1f exceeds 0.42 times its short edge (%.1f)", sm.geom[1], 24*0.42)
	}
	if sm.geom[0] >= r1.geom[0] {
		t.Fatalf("small component exterior sampling distance %.1f should be less than the sidebar's %.1f", sm.geom[0], r1.geom[0])
	}

	// 不开反射不外扩捕获框，没有额外开销。
	if off := resolveReflect(glassReflectParams{}, 220, false); off != (resolvedReflect{}) {
		t.Fatalf("disabled reflection should resolve to zero values; got %+v", off)
	}
}

func TestGlassOpticsUniformBackgroundZeroDelta(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassPoints(t, image.Pt(64, 110), image.Pt(216, 110), image.Pt(140, 44), image.Pt(140, 176))

	box := ui.Rect{X: 60, Y: 40, W: 160, H: 140}
	noReflect := glassReflectParams{}
	for _, dark := range []bool{false, true} {
		withReflect := glassReflectPreset(dark)
		withReflect.Strength = 0.5
		withReflect.Chroma = 3

		bg := flatBack(style.RGB(140, 150, 160))
		if dark {
			bg = flatBack(style.RGB(32, 34, 40))
		}
		imgA := renderGlass(dark, bg, liquid{reflect: &noReflect}, box)
		imgB := renderGlass(dark, bg, liquid{reflect: &withReflect}, box)

		// 均匀背景下 seen == under，反射层原样放过折射底色。
		for _, pt := range [][2]int{{64, 110}, {216, 110}, {140, 44}, {140, 176}} {
			a, b := pixelAt(imgA, pt[0], pt[1]), pixelAt(imgB, pt[0], pt[1])
			if gap := colorGap(a, b); gap > 0 {
				t.Errorf("dark=%v: uniform background at (%d,%d) changed with reflection: %v vs %v (gap=%d)", dark, pt[0], pt[1], a, b, gap)
			}
		}
	}
}

func TestGlassOpticsSeenUnderSignedReflection(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassPoints(t, image.Pt(174, 110), image.Pt(176, 110))

	box := ui.Rect{X: 40, Y: 40, W: 140, H: 140}
	baseOpt := glassReflectParams{}

	reflOpt := glassReflectPreset(false)
	reflOpt.Band = 36
	reflOpt.Strength = 0.3
	reflOpt.EnvBlur = 10

	// 场景 A：玻璃下是中灰，右侧外部是高饱和亮红 -> 右沿应明显偏红。
	brightOutside := func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(style.RGB(90, 90, 95))).Style(style.Width(400), style.Height(300))
		ui.Box().Style(style.Position(style.Absolute), style.Left(192), style.Top(20), style.Background(style.RGB(250, 45, 45))).Style(style.Width(160), style.Height(200))
	}
	baseA := pixelAt(renderGlass(false, brightOutside, liquid{reflect: &baseOpt}, box), 174, 110)
	reflA := pixelAt(renderGlass(false, brightOutside, liquid{reflect: &reflOpt}, box), 174, 110)
	if int(reflA.R)-int(baseA.R) < 12 {
		t.Errorf("bright red surroundings did not tint the glass's right edge: base=%v reflect=%v", baseA, reflA)
	}

	// 场景 B：深色预设，暗灰底旁是高饱和亮绿块 -> 右沿看得出偏绿，但只亮几级，不成发光边。
	darkGlowOutside := func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(style.RGB(26, 28, 34))).Style(style.Width(400), style.Height(300))
		ui.Box().Style(style.Position(style.Absolute), style.Left(192), style.Top(20), style.Background(style.RGB(56, 245, 132))).Style(style.Width(160), style.Height(200))
	}
	reflDark := glassReflectPreset(true)
	baseB := pixelAt(renderGlass(true, darkGlowOutside, liquid{reflect: &baseOpt}, box), 176, 110)
	reflB := pixelAt(renderGlass(true, darkGlowOutside, liquid{reflect: &reflDark}, box), 176, 110)
	dg := int(reflB.G) - int(baseB.G)
	dr := int(reflB.R) - int(baseB.R)
	if dg < 4 || dg > 24 || dr > dg/2 {
		t.Errorf("bright green surroundings should only lightly tint the dark preset (G rises 4–24 levels, clearly more than R): base=%v reflect=%v", baseB, reflB)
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
		t.Errorf("visible seam across the rounded corner's 45° diagonal: (177,71)=%v vs (179,73)=%v (gap=%d)", a, b, gap)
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
			t.Errorf("static and morphing glass differ at (%d,%d): static=%v morph=%v (gap=%d)", pt[0], pt[1], a, b, gap)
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
					t.Errorf("dark=%v scale=%.1f: alpha at (%d,%d) is %d; want 255", dark, scale, pt[0], pt[1], px.A)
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
	if err := tt.Click(zh.LabNavOptics()); err != nil {
		t.Fatalf("could not open Liquid Glass Optics from navigation: %v", err)
	}
	tt.Frame()
	if lab.page != labOptics {
		t.Fatalf("wanted the page to change to %q; got %q", labOptics, lab.page)
	}
	if glassReflectLab == nil {
		t.Fatal("opening the optics lab should take over the global reflection override")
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
		t.Fatalf("dark mode should use its own setting %.2f; got %.2f", darkOrigStrength, glassReflectLab.Strength)
	}
	act(func() { lab.dark = false })()
	tt.Frame()
	if glassReflectLab.Strength != 0.22 {
		t.Fatalf("returning to light mode should preserve its adjusted value 0.22; got %.2f", glassReflectLab.Strength)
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
	if err := tt.Click(zh.LabNavFoundations()); err != nil {
		t.Fatalf("could not return to Design Foundations: %v", err)
	}
	tt.Frame()
	if glassReflectLab != nil {
		t.Fatal("leaving the optics lab should clear the global reflection override")
	}
}

func TestGlassReflectConfig(t *testing.T) {
	savedReflect := glassEnvReflectNow
	t.Cleanup(func() { setGlassEnvReflect(savedReflect) })

	// 默认配置开启外部环境反射，"off" 关闭；applyGlassConfig 同步全局状态。
	cfg := &config{}
	if !cfg.glassReflect() {
		t.Fatal("default configuration should enable reflections of the surroundings")
	}
	applyGlassConfig(cfg)
	if !glassEnvReflectNow {
		t.Fatal("applyGlassConfig should enable glassEnvReflectNow by default")
	}
	cfg.GlassReflect = "off"
	if cfg.glassReflect() {
		t.Fatal("GlassReflect=off should disable reflections of the surroundings")
	}
	applyGlassConfig(cfg)
	if glassEnvReflectNow {
		t.Fatal("applyGlassConfig should also disable glassEnvReflectNow")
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
					t.Errorf("opticsPage(scene=%d) still contains untranslated Chinese text %q in English", scene, s)
					break
				}
			}
		}
	}

	checkNoHan(0)
	for _, want := range []string{
		"Next Cover",
		"Outside dist (DIP)",
		"Env blur (DIP)",
		"Refracting Lens Slider",
		"Switch A",
		"Floating Glass Menu",
		"Medium Glass Popover",
		"Luminous Rim Pill",
	} {
		if !tt.HasText(want) {
			t.Errorf("opticsPage is missing the expected English text %q", want)
		}
	}

	checkNoHan(2)
	if !tt.HasText("Detail Backdrop Extension") {
		t.Errorf("scene 3 is missing the English title Detail Backdrop Extension")
	}
}
