package app

import (
	"fmt"
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

func TestRegularGlassSwitch(t *testing.T) {
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabLook())
	choose := func(from, to string) {
		t.Helper()
		scrollInto(h, zh.SettingsGlassStyle())
		pickMenu(h, zh.SettingsPickerAria(zh.SettingsGlassStyle(), from), to)
	}
	if glassStyleNow != glassRegular || !h.tt.HasText(zh.SettingsGlassReflect()) {
		t.Fatal("The default should be the new liquid glass with environment reflections visible")
	}
	h.clickSettingControl(zh.SettingsGlassReflect())
	if glassEnvReflectNow || savedConfig(h).glassReflect() {
		t.Fatal("Environment reflections were not disabled or the setting did not persist")
	}
	for _, tc := range []struct {
		from, to string
		want     glassStyle
	}{
		{zh.SettingsGlassStyleLiquid(), zh.SettingsGlassStyleFrost(), glassFrost},
		{zh.SettingsGlassStyleFrost(), zh.SettingsGlassStyleSolid(), glassSolid},
		{zh.SettingsGlassStyleSolid(), zh.SettingsGlassStyleLiquid(), glassRegular},
	} {
		choose(tc.from, tc.to)
		cfg := savedConfig(h)
		if glassStyleNow != tc.want || cfg.glassStyle() != tc.want || cfg.GlassStyle != glassStyles[tc.want].value || h.tt.HasText(zh.SettingsGlassReflect()) != (tc.want == glassRegular) {
			t.Fatalf("After selecting %s: material %v, saved value %q, environment reflections visible=%v", tc.to, glassStyleNow, cfg.GlassStyle, h.tt.HasText(zh.SettingsGlassReflect()))
		}
		applyGlassConfig(&config{})
		applyGlassConfig(cfg)
		if glassStyleNow != tc.want || glassEnvReflectNow {
			t.Fatalf("After reloading %s, the material or environment reflection state did not match", tc.to)
		}
	}
}

func TestRegularGlassResponse(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	sampleGlassPoints(t, image.Pt(120, 100), image.Pt(212, 120))
	bar := ui.Rect{X: 20, Y: 74, W: 200, H: 52}
	for _, v := range []uint8{0, 255} {
		got := pixelAt(renderGlass(true, flatBack(style.RGB(v, v, v)), liquid{}, bar), 120, 100)
		want := 32
		if v == 255 {
			want = 185
		}
		if d := int(got.R) - want; d < -2 || d > 2 {
			t.Fatalf("Dark background %d, body %v, expected %d", v, got, want)
		}
	}
	panel := ui.Rect{X: 20, Y: 20, W: 200, H: 200}
	back := func() {
		flatBack(style.RGB(38, 38, 38))()
		ui.Box().Style(style.Position(style.Absolute), style.Left(262), style.Top(69), style.Width(130), style.Height(102), style.Background(style.RGB(235, 58, 170)))
	}
	setForTest(t, &glassEnvReflectNow, false)
	off := pixelAt(renderGlass(true, back, liquid{role: glassAmbient}, panel), 212, 120)
	setGlassEnvReflect(true)
	on := pixelAt(renderGlass(true, back, liquid{role: glassAmbient}, panel), 212, 120)
	if d := int(on.R) - int(off.R); d < 3 || d > 15 {
		t.Fatalf("Unexpected ambient light response on the right side of the sidebar: %v -> %v", off, on)
	}
}

func TestRegularGlassTextFollowsBackground(t *testing.T) {
	useGlassStyle(t, glassRegular)
	bg := ui.NewSignal(uint8(32))
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(120), style.Height(56), style.Background(func() style.Color { v := bg.Get(); return style.RGB(v, v, v) })).Children(func() {
			glassText("HHH").Style(style.FontSize(36), style.TextColor(style.RGB(182, 182, 182)))
		})
	}, 120, 56, ui.TesterOptions{Dark: true})
	defer tt.Close()
	ink := func(v uint8) (lo, hi uint8) {
		bg.Set(v)
		tt.Frame()
		return inkRange(tt.Image(), v)
	}
	_, dark := ink(32)
	bright, _ := ink(232)
	_, again := ink(32)
	if dark <= 182 || bright >= 90 || again != dark {
		t.Fatalf("Foreground luminance did not invert in response to the background: light %d, dark %d, light again %d", dark, bright, again)
	}
}

func TestRegularGlassInkFollowsBackdropPolarity(t *testing.T) {
	useGlassStyle(t, glassRegular)
	for _, dark := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			build func()
		}{
			{name: "text", build: func() { glassText("HHH").Style(style.FontSize(36), style.TextColor(style.Palette.Text)) }},
			{name: "bar", build: func() { barGlyph(iconBookmarkOutline, 28, iconAnimOpts{}) }},
			{name: "bookmark", build: func() { pageBookmarkBarButton("ink-bookmark", "书签", iconBookmarkOutline, 28, false, false) }},
		} {
			for _, backdrop := range []struct {
				name string
				bg   uint8
				ink  string
			}{
				{name: "dark", bg: 24, ink: "light"},
				{name: "light", bg: 232, ink: "dark"},
			} {
				t.Run(fmt.Sprintf("%s/%s/%s", tc.name, backdrop.name, map[bool]string{true: "dark-theme", false: "light-theme"}[dark]), func(t *testing.T) {
					bg := ui.NewSignal(backdrop.bg)
					tt := ui.NewTesterWith(func() {
						ui.Box().Style(
							style.Width(120), style.Height(64), style.Align(style.Center), style.Justify(style.Center),
							style.Background(func() style.Color {
								v := bg.Get()
								return style.RGB(v, v, v)
							}),
						).Children(tc.build)
					}, 120, 64, ui.TesterOptions{Dark: dark})
					defer tt.Close()
					check := func(want string) {
						t.Helper()
						tt.Frame()
						_, hi := inkRange(tt.Image(), bg.Peek())
						switch want {
						case "light":
							if hi < 180 {
								t.Fatalf("%s did not turn light on the dark background: brightest pixel %d", tc.name, hi)
							}
						case "dark":
							lo, _ := inkRange(tt.Image(), bg.Peek())
							if lo > 90 {
								t.Fatalf("%s did not turn dark on the light background: darkest pixel %d", tc.name, lo)
							}
						}
					}
					check(backdrop.ink)
					other, otherInk := uint8(232), "dark"
					if backdrop.bg == other {
						other, otherInk = 24, "light"
					}
					bg.Set(other)
					check(otherInk)
					bg.Set(backdrop.bg)
					check(backdrop.ink)
				})
			}
		}
	}
}

func inkRange(img *image.RGBA, bg uint8) (lo, hi uint8) {
	lo, hi = 255, 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i+3] == 0 {
			continue
		}
		if absInt(int(img.Pix[i])-int(bg)) <= 2 {
			continue
		}
		lo, hi = min(lo, img.Pix[i]), max(hi, img.Pix[i])
	}
	return lo, hi
}

func TestRegularGlassButtonRim(t *testing.T) {
	t.Run("dark", func(t *testing.T) { checkRegularButtonRim(t, true, 24) })
	t.Run("light", func(t *testing.T) { checkRegularButtonRim(t, false, 239) })
}

func checkRegularButtonRim(t *testing.T, dark bool, bg uint8) {
	t.Helper()
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	for _, width := range []int{36, 180} {
		x := 20 + width/2
		top, bottom := image.Pt(x, 20), image.Pt(x, 55)
		side, center := image.Pt(20, 38), image.Pt(x, 38)
		sampleGlassPoints(t, top, bottom, side, center)
		im := renderGlass(dark, flatBack(style.RGB(bg, bg, bg)), liquid{}, ui.Rect{X: 20, Y: 20, W: float32(width), H: 36})
		value := func(p image.Point) int { return int(pixelAt(im, p.X, p.Y).R) }
		if !dark && value(center)-int(bg) < 7 {
			t.Errorf("Width %d: light button body %d is too close to background %d", width, value(center), bg)
		}
		// On a uniform background, neither the circular button nor the capsule should form separate bright spots at the ends of the vertical axis.
		for _, p := range []image.Point{top, bottom} {
			if value(p)-value(center) > 6 || value(p)-value(side) > 3 {
				t.Errorf("Width %d, edge %v: luminance %d, side %d, center %d", width, p, value(p), value(side), value(center))
			}
		}
	}
}

func TestRegularGlassSidebarBase(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	sampleGlassPoints(t, image.Pt(120, 120))
	panel := ui.Rect{X: 20, Y: 20, W: 216, H: 260}
	sample := func(role glassRole, bg uint8) int {
		im := renderGlass(true, flatBack(style.RGB(bg, bg, bg)), liquid{role: role}, panel)
		return int(pixelAt(im, 120, 120).R)
	}
	base := sample(glassAmbient, 24)
	if base < 37 || base > 42 {
		t.Errorf("Sidebar luminance %d on dark background should separate it from both the page and the overlay", base)
	}
	if other := sample(glassAuto, 24); other-base < 10 {
		t.Errorf("Sidebar luminance %d is too close to regular panel luminance %d", base, other)
	}
	if sample(glassAmbient, 160) != sample(glassAuto, 160) {
		t.Error("The sidebar should not darken the light backdrop")
	}
}

func TestRegularInkSwitchInThemeScope(t *testing.T) {
	useGlassStyle(t, glassFrost)
	tt := ui.NewTesterWith(func() {
		themeScope(func() {
			ui.Box().Style(style.Width(120), style.Height(44), style.Background(style.RGB(185, 185, 185))).Children(func() {
				glassText("HHH").Style(style.FontSize(26), style.TextColor(style.RGB(245, 245, 245)))
			})
		})
	}, 120, 44, ui.TesterOptions{Dark: true})
	defer tt.Close()
	minInk := func(material glassStyle) uint8 {
		setGlassStyle(material)
		touch()
		tt.Frame()
		im := tt.Image()
		v := uint8(255)
		for i := 0; i < len(im.Pix); i += 4 {
			v = min(v, im.Pix[i])
		}
		return v
	}
	a, b, c := minInk(glassFrost), minInk(glassRegular), minInk(glassFrost)
	if a < 180 || b > 65 || c != a {
		t.Fatalf("Darkest pixel on a light page when toggling Regular: %d -> %d -> %d", a, b, c)
	}
}

func TestRegularGlassRolesAndPanelHandoff(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	// The same short side can belong to a reader control or a two-row menu.
	box := ui.Rect{X: 32, Y: 40, W: 220, H: 92}
	pt := image.Pt(146, 86)
	sampleGlassPoints(t, pt)
	for _, dark := range []bool{true, false} {
		bg := uint8(255)
		if !dark {
			bg = 0
		}
		back := flatBack(style.RGB(bg, bg, bg))
		pixel := func(m ui.Material) int {
			return int(pixelAt(renderGlass(dark, back, m, box), pt.X, pt.Y).R)
		}
		clear, panel := pixel(liquid{role: glassClear}), pixel(liquid{role: glassPanel})
		if dark && (panel > 85 || clear < 170) || !dark && (panel < 175 || clear > 115) {
			t.Errorf("dark=%v same-size control %d and menu %d do not have distinct material levels", dark, clear, panel)
		}
		m := morphSurface{Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: 24, role: glassPanel, StyleMix: 1, Alpha: 1}
		if end := pixel(m); end != panel {
			t.Errorf("dark=%v morph endpoint %d differs from static panel %d", dark, end, panel)
		}
		m.Drop = ui.Rect{X: 80, Y: 25, W: 36, H: 36}
		m.DropR = 18
		if end := pixel(m); end != panel {
			t.Errorf("dark=%v after absorbing the droplet %d differs from static panel %d", dark, end, panel)
		}
	}
}

func TestRegularInkIgnoresThinLine(t *testing.T) {
	useGlassStyle(t, glassRegular)
	y := ui.NewSignal(float32(0))
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(96), style.Height(32), style.Background(style.RGB(185, 185, 185))).Children(func() {
			ui.Box().Style(style.Position(style.Absolute), style.Top(y.Get), style.Width(96), style.Height(2), style.Background(style.RGB(55, 55, 55)))
			glassText("HHH").Style(style.Width(96), style.Height(32), style.FontSize(24), style.TextColor(style.RGB(245, 245, 245)))
		})
	}, 96, 32, ui.TesterOptions{Dark: true})
	defer tt.Close()
	for i := 12; i <= 20; i++ {
		y.Set(float32(i))
		tt.Frame()
		im := tt.Image()
		lo, hi := uint8(255), uint8(0)
		for j := 0; j < len(im.Pix); j += 4 {
			lo, hi = min(lo, im.Pix[j]), max(hi, im.Pix[j])
		}
		if lo > 40 || hi > 200 {
			t.Fatalf("Ink polarity flipped with a thin backdrop line at %d: luminance %d..%d", i, lo, hi)
		}
	}
}

func TestRegularGlassNearWhiteOutline(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	sampleGlassPoints(t, image.Pt(70, 20), image.Pt(70, 38))
	im := renderGlass(false, flatBack(style.RGB(250, 250, 250)), liquid{interactive: true, role: glassClear}, ui.Rect{X: 20, Y: 20, W: 100, H: 36})
	center, rim := int(pixelAt(im, 70, 38).R), int(pixelAt(im, 70, 20).R)
	if center-rim < 12 || rim < 210 {
		t.Errorf("Button on a near-white card: center %d, outline %d", center, rim)
	}
}

func TestSidebarHoverTranslucent(t *testing.T) {
	for theme, nav := range navThemes {
		if a := nav.SurfaceHover.A; a <= 0 || a >= navSelected(theme).A {
			t.Errorf("dark=%v hover fill should be more transparent than selected fill; got %v", theme.Dark, nav.SurfaceHover)
		}
	}
}

func TestRegularGlassMaskedControls(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	sampleGlassPoints(t, image.Pt(24, 16), image.Pt(72, 16))
	for _, bg := range []uint8{55, 210} {
		dark := bg == 55
		render := func(mask bool) [2]int {
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(style.Width(96), style.Height(32), style.Background(style.RGB(bg, bg, bg))).Children(func() {
					el := ui.Box().Style(style.Width(96), style.Height(32))
					if mask {
						el.Effect(morphMaskEffect{Platter: ui.Rect{W: 96, H: 32}, Alpha: 1, Zoom: 1})
					}
					el.DrawOver(func(p *ui.Painter, _ ui.Rect) {
						track := ui.Rect{W: 48, H: 32}
						p.Fill(track, tabsTrackColor(p.Theme()), 16)
						paintRegularTabsLens(p, track, 1, 0) // The lens only exists while lifted.
						liquid{interactive: true, role: glassClear}.PaintMaterial(p, ui.Rect{X: 48, W: 48, H: 32}, [4]float32{16, 16, 16, 16})
					})
				})
			}, 96, 32, ui.TesterOptions{Dark: dark})
			defer tt.Close()
			im := tt.Image()
			scale := im.Bounds().Dx() / 96
			return [2]int{int(im.RGBAAt(24*scale, 16*scale).G), int(im.RGBAAt(72*scale, 16*scale).G)}
		}
		idle, moving := render(false), render(true)
		for i, name := range []string{"分段", "按钮"} {
			// The button frosts what is beneath it; the tab lens is clear and shows the track, which is darker than a light page.
			if d := moving[i] - idle[i]; (i == 1 && moving[i] <= int(bg)) || d < -20 || d > 20 {
				t.Errorf("dark=%v %s background %d, resting %d, masked %d", dark, name, bg, idle[i], moving[i])
			}
		}
	}
}

func TestRegularPadForAlignment(t *testing.T) {
	for _, sigma := range []float32{0, 1.5, 3.0, 5.0, 7.5} {
		padL, padR, padY := regularPadFor(sigma, 0)
		if sigma <= 0 {
			if padL != 20 || padR != 20 || padY != 20 {
				t.Errorf("sigma=%v: expected 20 DIP, got (%v, %v, %v)", sigma, padL, padR, padY)
			}
			continue
		}
		if int(padL)%8 != 0 || int(padY)%8 != 0 || int(padR)%4 != 0 {
			t.Errorf("sigma=%v: padding not aligned to 8/4 DIP: (%v, %v, %v)", sigma, padL, padR, padY)
		}
		r := float32(math.Sqrt(max(0, 90.25-float64(sigma*sigma))))
		if sigma <= 2.5 {
			if padL < r*2.033+1 || padY < r*1.738+1 {
				t.Errorf("sigma=%v: padding too small for wideApprox: (%v, %v) < r=%v", sigma, padL, padY, r)
			}
		} else if padR < r*1.46+2 {
			t.Errorf("sigma=%v: right padding too small for broad: %v < r=%v", sigma, padR, r)
		}
	}
}

func TestRegularEdgeDeltaRecurrence(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	setGlassEnvReflect(true)
	t.Cleanup(func() { applyGlassConfig(&config{}) })

	panel := ui.Rect{X: 16, Y: 16, W: 200, H: 240}
	back := func() {
		flatBack(style.RGB(38, 38, 38))()
		ui.Box().Style(style.Position(style.Absolute), style.Left(248), style.Top(40), style.Width(130), style.Height(180), style.Background(style.RGB(235, 58, 170)))
	}
	// Sample around 24-DIP tile boundaries (y=87,88,89,111,112,113) to check for seams and a smooth right-side glow falloff at every scale.
	pts := []image.Point{{210, 87}, {210, 88}, {210, 89}, {210, 111}, {210, 112}, {210, 113}, {120, 112}}
	for _, scale := range []float32{1.0, 1.25, 1.5, 2.0} {
		setForTest(t, &glassTestClips, sampleScaledPointClips(scale, pts...))
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(style.Width(400), style.Height(300)).Style(style.Background(style.Palette.Background)).Children(func() {
				back()
				ui.Box().Style(style.Position(style.Absolute), style.Left(panel.X), style.Top(panel.Y), style.Radius(20)).Style(style.Width(panel.W), style.Height(panel.H)).Material(liquid{role: glassAmbient})
			})
		}, 400, 300, ui.TesterOptions{Dark: true})
		tt.SetScale(scale)
		tt.Frame()
		im := tt.Image()
		tt.Close()
		sx := float32(im.Bounds().Dx()) / 400
		at := func(pt image.Point) int {
			return int(im.RGBAAt(int(math.Round(float64(float32(pt.X)*sx))), int(math.Round(float64(float32(pt.Y)*sx)))).R)
		}
		edge := at(image.Pt(210, 112))
		mid := at(image.Pt(120, 112))
		if edge <= mid+3 {
			t.Errorf("scale=%.2f insufficient light bleed at the right edge: edge=%d mid=%d", scale, edge, mid)
		}
		for _, y := range []int{87, 88, 89, 111, 113} {
			if d := at(image.Pt(210, y)) - edge; d < -3 || d > 3 {
				t.Errorf("scale=%.2f y=%d abrupt change at the 24 DIP boundary: %d vs %d", scale, y, at(image.Pt(210, y)), edge)
			}
		}
	}
}

func TestRegularDetachedClipped(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	card := ui.Rect{X: 40, Y: 80, W: 200, H: 184}
	button := ui.Rect{X: 40, Y: 24, W: 60, H: 36}
	pts := []image.Point{{55, 42}, {90, 42}, {70, 68}, {140, 164}, {224, 164}}
	for _, scale := range []float32{1.0, 1.25, 1.5, 2.0} {
		setForTest(t, &glassTestClips, sampleScaledPointClips(scale, pts...))
		render := func(m ui.Material) *image.RGBA {
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(style.Width(400), style.Height(300)).Style(style.Background(style.Palette.Background)).Children(func() {
					stripeBack()
					ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Material(m)
				})
			}, 400, 300, ui.TesterOptions{Dark: true})
			tt.SetScale(scale)
			tt.Frame()
			im := tt.Image()
			tt.Close()
			return im
		}
		tint := glassOnTint(darkTheme)
		wantBtn := render(morphSurface{Platter: button, PlatterR: 18, PlatterTint: tint, Alpha: 1})
		wantPanel := render(morphSurface{role: glassPanel, Platter: card, PlatterR: 24, StyleMix: 1, Alpha: 1})
		got := render(morphSurface{
			role: glassPanel, Platter: card, PlatterR: 24,
			Drop: button, DropR: 18, DropTint: tint,
			DropInteractive: true, ExternalTrigger: true, StyleMix: 1, Alpha: 1,
		})
		sx := float32(got.Bounds().Dx()) / 400
		at := func(im *image.RGBA, pt image.Point) [4]uint8 {
			c := im.RGBAAt(int(math.Round(float64(float32(pt.X)*sx))), int(math.Round(float64(float32(pt.Y)*sx))))
			return [4]uint8{c.R, c.G, c.B, c.A}
		}
		for _, pt := range pts {
			if pt.Y < 60 {
				if at(got, pt) != at(wantBtn, pt) {
					t.Errorf("scale=%.2f detached button mismatch at %v: got=%v want=%v", scale, pt, at(got, pt), at(wantBtn, pt))
				}
			} else if pt.Y >= 80 {
				if at(got, pt) != at(wantPanel, pt) {
					t.Errorf("scale=%.2f detached panel mismatch at %v: got=%v want=%v", scale, pt, at(got, pt), at(wantPanel, pt))
				}
			}
		}
	}
}

func TestRegularDetachedBelowPanel(t *testing.T) {
	a := ui.Rect{X: 20, Y: 24, W: 200, H: 184}
	overlap := ui.Rect{X: 100, Y: 198, W: 36, H: 36}
	if regularDetached(a, overlap, 36) {
		t.Error("A trigger overlapping the panel's bottom edge should not be detached (merge=36)")
	}
	if regularDetached(a, overlap, 0) {
		t.Error("A trigger overlapping the panel's bottom edge should not be detached (merge=0)")
	}

	beyond := ui.Rect{X: 100, Y: 244, W: 36, H: 36}
	if !regularDetached(a, beyond, 36) {
		t.Error("A trigger below the panel and beyond the merge distance should be detached")
	}

	touching := ui.Rect{X: 100, Y: 208, W: 36, H: 36}
	if regularDetached(a, touching, 36) {
		t.Error("A trigger flush with the panel's bottom edge should not be detached at merge=36")
	}
	if !regularDetached(a, touching, 0) {
		t.Error("A trigger flush with the panel's bottom edge should be detached at merge=0")
	}
}

func TestRegularGlassZeroAlloc(t *testing.T) {
	useGlassStyle(t, glassRegular)
	box := ui.Rect{X: 2, Y: 2, W: 8, H: 8}
	sample := ui.Rect{W: box.W, H: box.H}
	sh := glassShape{platter: sample, radii: [4]float32{4, 4, 4, 4}, role: glassClear, styleMix: 1, alpha: 1}
	tint := [4]float32{0.2, 0.5, 0.9, 0.2}

	var inkAllocs, glassAllocs, tabsAllocs float64
	tt := ui.NewTesterWith(func() {
		lbl := ui.Text("Sample")
		inkAllocs = testing.AllocsPerRun(20, func() {
			setGlassInk(lbl)
		})
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(func(p *ui.Painter, _ ui.Rect) {
			for range 32 {
				drawRegularGlass(p, box, sh, sample, tint, [4]float32{}, 1)
				paintRegularTabsLens(p, ui.Rect{X: 1, Y: 1, W: 8, H: 4}, 0.5, tabsPart)
			}
			if raceEnabled {
				v := regularShader.NewValues()
				glassAllocs = testing.AllocsPerRun(20, func() {
					fillRegularGlassValues(v, sh, sample, 20, 20, 1, 1, false, 0, 0, 0, 8, 0, tint, [4]float32{}, true)
				})
				tv := regularTabsShader.NewValues()
				tabsAllocs = testing.AllocsPerRun(20, func() {
					tv.Float(uRegularTabsLift, 0.5).Bool(uRegularTabsLight, true).Float(uRegularTabsPart, tabsPart)
				})
				return
			}
			glassAllocs = testing.AllocsPerRun(20, func() {
				drawRegularGlass(p, box, sh, sample, tint, [4]float32{}, 1)
			})
			tabsAllocs = testing.AllocsPerRun(20, func() {
				paintRegularTabsLens(p, ui.Rect{X: 1, Y: 1, W: 8, H: 4}, 0.5, tabsPart)
			})
		})
	}, 16, 16, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.Frame()

	if inkAllocs > 0 || glassAllocs > 0 || tabsAllocs > 0 {
		t.Errorf("Regular rendering should make no allocations: ink=%.1f glass=%.1f tabs=%.1f", inkAllocs, glassAllocs, tabsAllocs)
	}
}

func BenchmarkRegularGlassUniforms(b *testing.B) {
	sh := glassShape{
		platter:    ui.Rect{X: 0, Y: 0, W: 180, H: 80},
		radii:      [4]float32{20, 20, 20, 20},
		drop:       ui.Rect{X: 12, Y: 24, W: 44, H: 44},
		dropRadius: 22,
		merge:      36,
		alpha:      1,
		role:       glassPanel,
		styleMix:   0.5,
	}
	tint := [4]float32{0.2, 0.5, 0.9, 0.2}
	b.ReportAllocs()
	for b.Loop() {
		v := regularValues.Get().(*shader.Values)
		fillRegularGlassValues(v, sh, sh.platter, 16, 16, 0.5, 1, false, 0, 0, 7.5, 80, 0.5, tint, tint, false)
		regularValues.Put(v)
	}
}

func BenchmarkGlassInkEffect(b *testing.B) {
	setForTest(b, &glassStyleNow, glassRegular)
	tt := ui.NewTesterWith(func() {
		lbl := ui.Text("Sample")
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			setGlassInk(lbl)
		}
		b.StopTimer()
	}, 32, 32, ui.TesterOptions{Dark: true})
	tt.Close()
}

func TestRegularGlassHardEdge(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	bar := ui.Rect{X: 20, Y: 78, W: 200, H: 44}
	for _, horizontal := range []bool{false, true} {
		var x, y float32 = 120, 0
		clip := ui.Rect{X: 100, Y: 96, W: 40, H: 8}
		if horizontal {
			x, y = 0, 100
			clip = ui.Rect{X: 116, Y: 90, W: 8, H: 20}
		}
		sampleGlassClips(t, clip)
		back := func() {
			flatBack(style.RGB(0, 0, 0))()
			ui.Box().Style(style.Position(style.Absolute), style.Left(x), style.Top(y), style.Width(280), style.Height(200), style.Background(style.RGB(255, 255, 255)))
		}
		for _, dark := range []bool{false, true} {
			img := renderGlass(dark, back, liquid{role: glassClear}, bar)
			dx, dy := 1, 0
			if horizontal {
				dx, dy = 0, 1
			}
			if int(pixelAt(img, 120, 100).R)-int(pixelAt(img, 120-dx, 100-dy).R) < 80 {
				t.Errorf("horizontal=%v dark=%v the original hard edge disappeared", horizontal, dark)
			}
			// Average along the hard edge, excluding the original light-dark boundary, and inspect only the slope on the diffusion side.
			n := 20
			if horizontal {
				n = 10
			}
			profile := make([]float64, n)
			for i := range profile {
				d := i
				if !dark {
					d = -1 - i
				}
				sum := 0
				for j := -4; j < 4; j++ {
					sum += int(pixelAt(img, 120+d*dx+j*dy, 100+d*dy+j*dx).R)
				}
				profile[i] = float64(sum) / 8
			}
			var jump float64
			for i := 2; i < n; i++ {
				jump = max(jump, math.Abs(profile[i]-2*profile[i-1]+profile[i-2]))
			}
			if jump > 2 || math.Abs(profile[0]-profile[n-1]) < 12 {
				t.Errorf("horizontal=%v dark=%v max slope change %.2f, luminance %v", horizontal, dark, jump, profile)
			}
		}
	}
}
