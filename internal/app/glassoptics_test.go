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

	// Reflection geometry uses the short edge (local optical thickness), so tall sidebars do not sample excessively far away.
	r1 := resolveReflect(opt, 220, false)
	if r1.geom[0] > 120 || r1.geom[0] < 24 {
		t.Fatalf("sidebar exterior sampling distance is out of range: %.1f DIP", r1.geom[0])
	}

	// On a 24 DIP switch, the inside sample must not reach across the opposite edge.
	sm := resolveReflect(opt, 24, false)
	if sm.geom[1] > 24*0.42+0.01 {
		t.Fatalf("small component interior sampling distance %.1f exceeds 0.42 times its short edge (%.1f)", sm.geom[1], 24*0.42)
	}
	if sm.geom[0] >= r1.geom[0] {
		t.Fatalf("small component exterior sampling distance %.1f should be less than the sidebar's %.1f", sm.geom[0], r1.geom[0])
	}

	// With reflection disabled, capture bounds do not expand.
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

		// When seen equals under on a uniform background, reflection leaves the refracted color alone.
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

	// Scene A: bright saturated red beside mid-gray should tint the right edge red.
	brightOutside := func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(style.RGB(90, 90, 95))).Style(style.Width(400), style.Height(300))
		ui.Box().Style(style.Position(style.Absolute), style.Left(192), style.Top(20), style.Background(style.RGB(250, 45, 45))).Style(style.Width(160), style.Height(200))
	}
	baseA := pixelAt(renderGlass(false, brightOutside, liquid{reflect: &baseOpt}, box), 174, 110)
	reflA := pixelAt(renderGlass(false, brightOutside, liquid{reflect: &reflOpt}, box), 174, 110)
	if int(reflA.R)-int(baseA.R) < 12 {
		t.Errorf("bright red surroundings did not tint the glass's right edge: base=%v reflect=%v", baseA, reflA)
	}

	// Scene B: saturated green next to dark gray should tint the right edge without creating a glow.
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

	// Use a rounded corner narrower than the reflection band, with bright red above and blue to the right, to check for a 45-degree seam.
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

	// Compare nearby pixels across the diagonal about 22 DIP inward, beyond the 18 DIP roundover.
	// The diagonal from (200, 50) is (200-k, 50+k). At k=22 it crosses (178, 72).
	// Sample (177, 71) and (179, 73), one step away in each normal direction.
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

	// Static liquid and one morphSurface share an optics model; pixels must match to avoid a jump.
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
			// Put a sidebar at X=8 beside a glass capsule to exercise window bounds, multiple surfaces, and DPI.
			img := renderGlassScaled(dark, scale, 360, 240, func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(140), style.Top(12), style.Background(style.RGB(220, 72, 92))).Style(style.Width(200), style.Height(216))
			}, func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(8), style.Top(12), style.Radius(18)).Style(style.Width(120), style.Height(216)).Material(liquid{reflect: &opt})
				ui.Box().Style(style.Position(style.Absolute), style.Left(140), style.Top(16), style.Radius(20)).Style(style.Width(180), style.Height(40)).Material(liquid{reflect: &opt})
			})
			// Check for opaque compositing at the window edge and between surfaces, without a black fringe or transparent holes.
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

	// Open the Liquid Glass Optics page and check that the global experiment settings activate.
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

	// Check each of the four sidebar comparison scenes.
	for sc := 0; sc <= 3; sc++ {
		act(func() { lab.optics.sceneIdx = sc })()
		tt.Frame()
	}

	// Light and dark settings are independent: changing light must not affect dark and must persist after switching back.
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

	// Exercise scaling, theme changes, and opening a popover then interrupting it by closing.
	act(func() { lab.dark = true })()
	tt.Resize(float32(1120), float32(740))
	tt.Frame()
	act(func() { lab.optics.medPopOpen = true })()
	tt.Frame()
	act(func() { lab.optics.medPopOpen = false })()
	tt.Frame()

	// Leaving the experiment must clear global overrides before painting other pages.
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

	// Defaults enable environment reflection; off disables it. applyGlassConfig synchronizes the global state.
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
