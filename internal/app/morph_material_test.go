package app

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// morphSingleCase runs one style/theme combination of TestMorphSurfaceSingleMatchesStatic.
// The panel and four button states must match morphSurface at each sample.
// Any color distance above 2 fails. Separate top-level tests let testall's LPT sharding distribute the formerly two-minute test across processes.
// Each remains a heavyTest, so the fast tier skips exactly the same cases.
func morphSingleCase(t *testing.T, name string, style glassStyle, reduce, dark bool) {
	t.Helper()
	fullGlass(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	setGlassStyle(style)

	box := ui.Rect{X: 50, Y: 40, W: 260, H: 160}
	const rad = float32(24)
	points := map[string]image.Point{
		"中心": {180, 120},
		"透镜": {60, 120},
		"顶边": {180, 41},
		"左边": {51, 120},
		"圆角": {62, 52},
		"外部": {180, 230},
	}
	sampleGlassPoints(t, image.Pt(180, 120), image.Pt(60, 120), image.Pt(180, 41), image.Pt(51, 120), image.Pt(62, 52), image.Pt(180, 230))

	renderStatic := func(dark, reduce, interactive bool, tint s.Color, hover bool) *image.RGBA {
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.Palette.Background)).Children(func() {
				stripeBack()
				if !interactive {
					panelGlass(ui.Box().Style(s.Position(s.Absolute), s.Left(box.X), s.Top(box.Y), s.Radius(rad)).Style(s.Width(box.W), s.Height(box.H)))
					return
				}
				b := ui.ButtonBase().Style(s.Position(s.Absolute), s.Left(box.X), s.Top(box.Y), s.Radius(rad)).Style(s.Width(box.W), s.Height(box.H))
				g := liquid{interactive: true, tint: tint, role: glassClear}
				b.Style(s.Background(s.Transparent)).Material(g).Style(s.BorderWidth(1), s.BorderColor(s.Transparent))
			})
		}, float32(400), float32(300), ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: reduce},
		})
		if interactive && hover {
			tt.MoveTo(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2})
		} else {
			tt.MoveTo(ui.Point{X: 5, Y: 5})
		}
		tt.Frame()
		return tt.Image()
	}

	renderMorph := func(dark, reduce bool, m morphSurface) *image.RGBA {
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.Palette.Background)).Children(func() {
				stripeBack()
				ui.Box().Style(s.Position(s.Absolute), s.Left(box.X), s.Top(box.Y)).Style(s.Width(box.W), s.Height(box.H)).Material(m)
			})
		}, float32(400), float32(300), ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: reduce},
		})
		return tt.Image()
	}

	th := lightTheme
	if dark {
		th = darkTheme
	}

	// Plain panel compared with panelGlass.
	wantPanel := renderStatic(dark, reduce, false, s.Color{}, false)
	gotPanel := renderMorph(dark, reduce, morphSurface{
		role:    glassPanel,
		Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: rad, StyleMix: 1, Alpha: 1,
	})
	for ptName, pt := range points {
		a, b := pixelAt(wantPanel, pt.X, pt.Y), pixelAt(gotPanel, pt.X, pt.Y)
		if gap := colorGap(a, b); gap > 2 {
			t.Errorf("%s dark=%v regular panel %s: panelGlass=%v morph=%v (difference=%d)", name, dark, ptName, a, b, gap)
		}
	}

	// Normal, selected, and hovered buttons compared with glassButton.
	for _, st := range []struct {
		label string
		tint  s.Color
		hover bool
	}{
		{"普通按钮", s.Color{}, false},
		{"选中按钮", glassOnTint(th), false},
		{"悬停按钮", s.Color{}, true},
		{"选中悬停", glassOnTint(th), true},
	} {
		wantBtn := renderStatic(dark, reduce, true, st.tint, st.hover)
		h := float32(0)
		if st.hover {
			h = 1
		}
		gotBtn := renderMorph(dark, reduce, morphSurface{
			role:    glassClear,
			Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: rad,
			PlatterInteractive: true, PlatterTint: st.tint,
			Hover: h, StyleMix: 1, Alpha: 1,
		})
		for ptName, pt := range points {
			a, b := pixelAt(wantBtn, pt.X, pt.Y), pixelAt(gotBtn, pt.X, pt.Y)
			if gap := colorGap(a, b); gap > 2 {
				t.Errorf("%s dark=%v %s %s: glassButton=%v morph=%v (difference=%d)", name, dark, st.label, ptName, a, b, gap)
			}
		}
	}

}

func TestMorphSurfaceSingleMatchesStaticLiquidLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "液态玻璃", glassLiquid, false, false)
}

func TestMorphSurfaceSingleMatchesStaticLiquidDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "液态玻璃", glassLiquid, false, true)
}

func TestMorphSurfaceSingleMatchesStaticMygoLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "标准玻璃", glassMygo, false, false)
}

func TestMorphSurfaceSingleMatchesStaticMygoDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "标准玻璃", glassMygo, false, true)
}

func TestMorphSurfaceSingleMatchesStaticFrostLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "磨砂", glassFrost, false, false)
}

func TestMorphSurfaceSingleMatchesStaticFrostDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "磨砂", glassFrost, false, true)
}

func TestMorphSurfaceSingleMatchesStaticSolidLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "实底", glassSolid, false, false)
}

func TestMorphSurfaceSingleMatchesStaticSolidDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "实底", glassSolid, false, true)
}

func TestMorphSurfaceSingleMatchesStaticReduceLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "减少透明度", glassLiquid, true, false)
}

func TestMorphSurfaceSingleMatchesStaticReduceDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "减少透明度", glassLiquid, true, true)
}

// nearOutline reports whether the pixel center lies within the given distance on either side of the rounded rectangle.
func nearOutline(r ui.Rect, radius float32, x, y int, within float64) bool {
	rad := float64(radius)
	qx := math.Abs(float64(x)+0.5-float64(r.X+r.W/2)) - float64(r.W)/2 + rad
	qy := math.Abs(float64(y)+0.5-float64(r.Y+r.H/2)) - float64(r.H)/2 + rad
	d := math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - rad
	return math.Abs(d) <= within
}

func TestMorphSurfaceSolidStartEndExact(t *testing.T) {
	useGlassStyle(t, glassSolid)
	th := lightTheme
	onTint := glassOnTint(th)
	anchor := ui.Rect{X: 40, Y: 40, W: 84, H: 36}
	card := ui.Rect{X: 40, Y: 40, W: 240, H: 180}

	staticBtn := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(320), s.Height(260)).Style(s.Background(th.Background)).Children(func() {
			glassButton(ui.ButtonBase().Style(s.Position(s.Absolute), s.Left(anchor.X), s.Top(anchor.Y), s.Radius(18)).Style(s.Width(anchor.W), s.Height(anchor.H)), th, true)
		})
	}, float32(320), float32(260), ui.TesterOptions{}).Image()

	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		// At the start, platter is inside drop with merge=0 and styleMix=0, matching the static button pixel for pixel.
		startImg := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(320), s.Height(260)).Style(s.Background(th.Background)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(320), s.Height(260)).Material(morphSurface{
					Platter: ui.Rect{X: 60, Y: 48, W: 40, H: 20}, PlatterR: 10,
					Drop: anchor, DropR: 18, Merge: 0, StyleMix: 0, Alpha: 1,
					DropInteractive: true, DropTint: onTint,
				})
			})
		}, float32(320), float32(260), ui.TesterOptions{}).Image()

		for y := 41; y < 75; y++ {
			for x := 41; x < 123; x++ {
				slack := 0
				// On macOS, MyGO uses continuous curvature for solid corners while the morph shader uses circular arcs, so outline antialiasing differs by a few levels.
				if runtime.GOOS == "darwin" && nearOutline(anchor, 18, x, y, 2) {
					slack = 8
				}
				if a, b := staticBtn.RGBAAt(x, y), startImg.RGBAAt(x, y); colorGap(a, b) > slack {
					t.Fatalf("Shader=%v start (%d,%d): static button=%v morph=%v", shader, x, y, a, b)
				}
			}
		}

		// At the end, styleMix=1 must match static panelGlass pixel for pixel.
		staticPanel := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(320), s.Height(260)).Style(s.Background(th.Background)).Children(func() {
				panelGlass(ui.Box().Style(s.Position(s.Absolute), s.Left(card.X), s.Top(card.Y), s.Radius(24)).Style(s.Width(card.W), s.Height(card.H)))
			})
		}, float32(320), float32(260), ui.TesterOptions{}).Image()
		endImg := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(320), s.Height(260)).Style(s.Background(th.Background)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(320), s.Height(260)).Material(morphSurface{
					Platter: card, PlatterR: 24,
					Drop: ui.Rect{X: 70, Y: 60, W: 21, H: 9}, DropR: 4.5,
					Merge: 0, StyleMix: 1, Alpha: 1,
					DropInteractive: true, DropTint: onTint,
				})
			})
		}, float32(320), float32(260), ui.TesterOptions{}).Image()
		for _, pt := range []image.Point{{160, 130}, {50, 60}, {75, 64}} {
			if a, b := staticPanel.RGBAAt(pt.X, pt.Y), endImg.RGBAAt(pt.X, pt.Y); a != b {
				t.Fatalf("Shader=%v end %v: static panel=%v morph=%v", shader, pt, a, b)
			}
		}
	}
	setForTest(t, &glassShaderOnCPU, false)
}

func TestMorphSurfaceLiquidBridgeAllStyles(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	sampleGlassClips(t,
		ui.Rect{X: 135, Y: 140, W: 86, H: 1},
		ui.Rect{X: 138, Y: 85, W: 1, H: 1},
		ui.Rect{X: 240, Y: 70, W: 1, H: 1},
		ui.Rect{X: 240, Y: 140, W: 1, H: 1},
	)

	pl := ui.Rect{X: 150, Y: 70, W: 180, H: 140}
	dr := ui.Rect{X: 82, Y: 118, W: 44, H: 44} // With 24 DIP separation, midpoint (138, 140) is outside both original rectangles and has smin=12-14=-2.
	renderScene := func(style glassStyle, reduce, highContrast bool, withBridge bool, overlap bool) *image.RGBA {
		setGlassStyle(style)
		drop := dr
		if overlap {
			drop = ui.Rect{X: 120, Y: 118, W: 60, H: 44} // Overlap the shapes deliberately to detect double compositing.
		}
		return ui.NewTesterWith(func() {
			c := ui.Current()
			ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.Palette.Background)).Children(func() {
				stripeBack()
				if withBridge {
					ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(400), s.Height(300)).Material(morphSurface{
						Platter: pl, PlatterR: 24,
						Drop: drop, DropR: 22,
						Merge: 56, StyleMix: 0.35, Alpha: 1,
						DropInteractive: true, DropTint: glassOnTint(c.Theme()),
						AnchorMinSide: 44, CardMinSide: 140,
					})
				}
			})
		}, float32(400), float32(300), ui.TesterOptions{
			Preferences: ui.Preferences{ReduceTransparency: reduce, HighContrast: highContrast},
		}).Image()
	}

	for _, mc := range []struct {
		name   string
		style  glassStyle
		reduce bool
	}{
		{"液态玻璃", glassLiquid, false},
		{"Regular", glassRegular, false},
		{"标准玻璃", glassMygo, false},
		{"磨砂", glassFrost, false},
		{"实底", glassSolid, false},
		{"减少透明度", glassLiquid, true},
	} {
		bg := renderScene(mc.style, mc.reduce, false, false, false)
		bridged := renderScene(mc.style, mc.reduce, false, true, false)

		// Midpoint (138, 140) is centered in the gap and must be occupied by the bridge, not the backdrop.
		bgMid := pixelAt(bg, 138, 140)
		gotMid := pixelAt(bridged, 138, 140)
		if gap := colorGap(bgMid, gotMid); gap < 12 {
			t.Errorf("%s did not form a liquid bridge at (138,140): background=%v rendered=%v (difference=%d)", mc.name, bgMid, gotMid, gap)
		}
		// The outside sample at (138, 85) must still show the backdrop.
		if gap := colorGap(pixelAt(bg, 138, 85), pixelAt(bridged, 138, 85)); gap > 2 {
			t.Errorf("%s unexpectedly painted outside the bridge at (138,85)", mc.name)
		}

		// In the overlap, scan y=140 from drop x=135 to panel x=220 for a hard double-layer seam.
		over := renderScene(mc.style, mc.reduce, false, true, true)
		if mc.style == glassSolid || mc.reduce {
			// Solid fills must transition continuously along the scanline rather than in a step.
			prev := pixelAt(over, 135, 140)
			for x := 136; x <= 220; x++ {
				cur := pixelAt(over, x, 140)
				if step := colorGap(prev, cur); step > 4 {
					t.Errorf("%s overlap scan shows an abrupt color change in the liquid bridge at x=%d: %v -> %v (step=%d)", mc.name, x, prev, cur, step)
				}
				prev = cur
			}
		} else if mc.style == glassMygo {
			// Crossing the panel's left edge at x=150 must not darken standard glass into two layers.
			beforeEdge := pixelAt(over, 146, 140)
			afterEdge := pixelAt(over, 154, 140)
			// Within the same red or black stripe, crossing x=150 changes only tint; the luminance jump should be small.
			if math.Abs(float64(beforeEdge.R)-float64(afterEdge.R)) > 25 {
				t.Errorf("Possible double-layer ghosting at the regular glass panel boundary (146->154): %v -> %v", beforeEdge, afterEdge)
			}
		}
	}

	// Check the fused outline's 1 DIP high-contrast solid stroke at a straight-edge midpoint, clear of the corners.
	hcSolid := renderScene(glassSolid, false, true, true, false)
	edgePx := pixelAt(hcSolid, 240, 70)
	insidePx := pixelAt(hcSolid, 240, 140)
	if colorGap(edgePx, insidePx) < 4 {
		t.Errorf("The merged high-contrast solid contour has no stroke: edge=%v inside=%v", edgePx, insidePx)
	}
}

func TestMorphSurfaceCPUFallbackAndHook(t *testing.T) {
	savedHook := morphContourPathFn
	setForTest(t, &glassShaderOnCPU, false)
	t.Cleanup(func() {
		morphContourPathFn = savedHook
		applyGlassConfig(&config{})
	})

	// The default init should have installed morphContourPath, giving the unaccelerated path a continuous SDF bridge.
	if morphContourPathFn == nil {
		t.Fatal("init() did not connect morphContourPathFn")
	}
	pl := ui.Rect{X: 140, Y: 70, W: 160, H: 140}
	dr := ui.Rect{X: 80, Y: 118, W: 44, H: 44} // With 16 DIP separation, bridge midpoint (132, 140) has smin=8-12=-4.
	for _, style := range []glassStyle{glassLiquid, glassMygo, glassFrost, glassSolid} {
		setGlassStyle(style)
		bg := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(360), s.Height(260)).Children(func() { stripeBack() })
		}, float32(360), float32(260), ui.TesterOptions{}).Image()

		got := ui.NewTesterWith(func() {
			c := ui.Current()
			ui.Box().Style(s.Width(360), s.Height(260)).Children(func() {
				stripeBack()
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(360), s.Height(260)).Material(morphSurface{
					Platter: pl, PlatterR: 20, Drop: dr, DropR: 22, Merge: 48,
					StyleMix: 0.4, Alpha: 0.9, DropInteractive: true, DropTint: glassOnTint(c.Theme()),
				})
			})
		}, float32(360), float32(260), ui.TesterOptions{}).Image()

		if gap := colorGap(bg.RGBAAt(132, 140), got.RGBAAt(132, 140)); gap < 10 {
			t.Errorf("Default CPU SDF contour %v left the bridge midpoint unpainted: bg=%v got=%v", style, bg.RGBAAt(132, 140), got.RGBAAt(132, 140))
		}
	}

	// Check that the contour hook can be replaced.
	morphContourPathFn = func(pl ui.Rect, plR float32, dr ui.Rect, drR, merge float32) ui.Path {
		var p ui.Path
		morphAppendRoundRect(&p, pl, plR)
		morphAppendRoundRect(&p, dr, drR)
		bridge := ui.Rect{
			X: min(dr.X+dr.W/2, pl.X+pl.W/2),
			Y: dr.Y + 4,
			W: max(pl.X-dr.X, 1),
			H: dr.H - 8,
		}
		morphAppendRoundRect(&p, bridge, 4)
		return p
	}
	drHook := ui.Rect{X: 70, Y: 118, W: 44, H: 44} // Bridge midpoint at (127, 140).
	for _, style := range []glassStyle{glassLiquid, glassMygo, glassFrost, glassSolid} {
		setGlassStyle(style)
		bg := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(360), s.Height(260)).Children(func() { stripeBack() })
		}, float32(360), float32(260), ui.TesterOptions{}).Image()

		got := ui.NewTesterWith(func() {
			c := ui.Current()
			ui.Box().Style(s.Width(360), s.Height(260)).Children(func() {
				stripeBack()
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(360), s.Height(260)).Material(morphSurface{
					Platter: pl, PlatterR: 20, Drop: drHook, DropR: 22, Merge: 48,
					StyleMix: 0.4, Alpha: 0.9, DropInteractive: true, DropTint: glassOnTint(c.Theme()),
				})
			})
		}, float32(360), float32(260), ui.TesterOptions{}).Image()

		if gap := colorGap(bg.RGBAAt(127, 140), got.RGBAAt(127, 140)); gap < 10 {
			t.Errorf("CPU fallback hook %v left the bridge midpoint unpainted: bg=%v got=%v", style, bg.RGBAAt(127, 140), got.RGBAAt(127, 140))
		}
	}

	// With no hook, the two-rounded-rectangle fallback still paints without panicking.
	morphContourPathFn = nil
	setGlassStyle(glassSolid)
	noHook := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(360), s.Height(260)).Style(s.Background(s.RGB(240, 240, 240))).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(360), s.Height(260)).Material(morphSurface{
				Platter: pl, PlatterR: 20, Drop: dr, DropR: 22, Merge: 48,
				StyleMix: 0.5, Alpha: 1, DropInteractive: true,
			})
		})
	}, float32(360), float32(260), ui.TesterOptions{}).Image()
	if noHook.RGBAAt(92, 140) == (color.RGBA{240, 240, 240, 255}) || noHook.RGBAAt(200, 140) == (color.RGBA{240, 240, 240, 255}) {
		t.Errorf("CPU fallback with a nil hook did not render the droplet or panel")
	}
}

func TestMorphMaskEffect(t *testing.T) {
	savedHook := morphContourPathFn
	t.Cleanup(func() {
		morphContourPathFn = savedHook
	})

	bgCol := s.RGB(240, 240, 240)
	fgCol := s.RGB(20, 100, 220)
	bgRGBA := color.RGBA{240, 240, 240, 255}
	fgRGBA := color.RGBA{20, 100, 220, 255}

	renderMasked := func(shader bool, fx morphMaskEffect, dx, dy float32) *image.RGBA {
		setForTest(t, &glassShaderOnCPU, shader)
		return ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(300), s.Height(240)).Style(s.Background(bgCol)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Background(fgCol)).Style(s.Width(200), s.Height(160)).
					Style(s.Origin(0.5, 0.5)).Style(s.ScaleX(fx.Zoom), s.ScaleY(fx.Zoom)).Style(s.Translate(dx, dy)).
					Effect(fx)
			})
		}, float32(300), float32(240), ui.TesterOptions{}).Image()
	}

	// Check scaled and offset clipping, group alpha, and no content leakage to the separate drop at merge<=0.01.
	pl := ui.Rect{X: 110, Y: 50, W: 100, H: 80} // center=(160, 90), cardCenter=(100, 80) -> dx=60, dy=10, zoom=0.5
	dr := ui.Rect{X: 40, Y: 60, W: 50, H: 50}   // The left drop may overlap the unscaled projection of the content, but must not show it when merge=0.
	for _, shader := range []bool{false, true} {
		// 1a. merge = 0, alpha = 1
		img1 := renderMasked(shader, morphMaskEffect{
			Platter: pl, PlatterRadius: 12,
			Drop: dr, DropRadius: 25, Merge: 0,
			CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 0.5, Alpha: 1,
		}, 60, 10)
		if got := img1.RGBAAt(160, 90); got != fgRGBA {
			t.Errorf("Shader=%v content not visible inside the panel: %v != %v", shader, got, fgRGBA)
		}
		if got := img1.RGBAAt(105, 90); got != bgRGBA {
			t.Errorf("Shader=%v content not clipped outside the panel: %v != %v", shader, got, bgRGBA)
		}
		if got := img1.RGBAAt(70, 85); got != bgRGBA {
			t.Errorf("Shader=%v a separate droplet at merge=0 should not expose content: %v != %v", shader, got, bgRGBA)
		}

		// Alpha=0 must be fully transparent.
		img0 := renderMasked(shader, morphMaskEffect{
			Platter: pl, PlatterRadius: 12,
			CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 0.5, Alpha: 0,
		}, 60, 10)
		if got := img0.RGBAAt(160, 90); got != bgRGBA {
			t.Errorf("Shader=%v content still visible at alpha=0: %v", shader, got)
		}
	}

	// 2. Compare the CPU-evaluated shader with the native CPU fast path (ImageRegion + Tint) at Alpha=0.5.
	fxHalf := morphMaskEffect{
		Platter: ui.Rect{X: 40, Y: 30, W: 120, H: 100}, PlatterRadius: 16,
		CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 1, Alpha: 0.5,
	}
	gpuHalf := renderMasked(true, fxHalf, 0, 0)
	cpuHalf := renderMasked(false, fxHalf, 0, 0)
	wantHalf := bgCol.Mix(fgCol, 0.5)
	wantHalfRGBA := color.RGBA{wantHalf.R, wantHalf.G, wantHalf.B, 255}
	if gap := colorGap(gpuHalf.RGBAAt(100, 80), wantHalfRGBA); gap > 2 {
		t.Errorf("GPU blend error too large at alpha=0.5: got=%v want=%v", gpuHalf.RGBAAt(100, 80), wantHalfRGBA)
	}
	if gap := colorGap(cpuHalf.RGBAAt(100, 80), gpuHalf.RGBAAt(100, 80)); gap > 2 {
		t.Errorf("CPU and GPU clip differently at alpha=0.5: cpu=%v gpu=%v", cpuHalf.RGBAAt(100, 80), gpuHalf.RGBAAt(100, 80))
	}

	// When merge>0.01, content can show through the bridge, and the CPU fast path clips to the fused contour when the hook is installed.
	morphContourPathFn = func(pl ui.Rect, plR float32, dr ui.Rect, drR, merge float32) ui.Path {
		var p ui.Path
		morphAppendRoundRect(&p, pl, plR)
		morphAppendRoundRect(&p, dr, drR)
		morphAppendRoundRect(&p, ui.Rect{X: dr.X + dr.W/2, Y: dr.Y + 2, W: max(pl.X-dr.X, 1), H: dr.H - 4}, 4)
		return p
	}
	fxBridge := morphMaskEffect{
		Platter: ui.Rect{X: 110, Y: 40, W: 80, H: 80}, PlatterRadius: 12,
		Drop: ui.Rect{X: 40, Y: 55, W: 50, H: 50}, DropRadius: 25, Merge: 56,
		CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 1, Alpha: 1,
	}
	for _, shader := range []bool{false, true} {
		img := renderMasked(shader, fxBridge, 50, 0)
		if got := img.RGBAAt(100, 80); got != fgRGBA {
			t.Errorf("Shader=%v merge>0.01 should show content in the bridge at (100,80): got=%v want=%v", shader, got, fgRGBA)
		}
		if got := img.RGBAAt(100, 20); got != bgRGBA {
			t.Errorf("Shader=%v merge>0.01 should clip outside the bridge at (100,20): got=%v want=%v", shader, got, bgRGBA)
		}
	}
}

// TestMorphShadersD3D11 compiles all four shaders, renders offscreen on the GPU, and compares with CPU reference pixels.
// Keep them in one test to initialize the GPU device and pipelines once instead of repeatedly starting Metal or D3D11 across processes.
func TestMorphShadersD3D11(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })

	styles := []struct {
		name  string
		style glassStyle
	}{
		{"liquid", glassLiquid},
		{"mygo", glassMygo},
		{"frost", glassFrost},
		{"solid", glassSolid},
	}

	for _, st := range styles {
		setGlassStyle(st.style)
		comp := render.Composition{
			Width: 240, Height: 160, Frames: 1, Scale: 1,
			View: func(_ render.Frame) {
				c := ui.Current()
				ui.Box().Style(s.Width(240), s.Height(160)).Style(s.Background(s.Palette.Background)).Children(func() {
					ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(240), s.Height(160)).Children(func() {
						cols := []s.Color{s.RGB(220, 60, 60), s.RGB(35, 35, 40), s.RGB(60, 130, 230), s.RGB(245, 245, 245)}
						for i := range 12 {
							ui.Box().Style(s.Width(20), s.Height(160)).Style(s.Background(cols[i%len(cols)]))
						}
					})
					ui.Box().Style(s.Position(s.Absolute), s.Left(10), s.Top(10)).Style(s.Width(220), s.Height(140)).Material(morphSurface{
						Platter: ui.Rect{X: 70, Y: 10, W: 140, H: 120}, PlatterR: 20,
						Drop: ui.Rect{X: 10, Y: 48, W: 44, H: 44}, DropR: 22,
						Merge: 44, StyleMix: 0.4, Hover: 0.5, Alpha: 1,
						DropInteractive: true, DropTint: glassOnTint(c.Theme()),
						AnchorMinSide: 44, CardMinSide: 120,
					})
					ui.Box().Style(s.Position(s.Absolute), s.Left(80), s.Top(20), s.Background(s.RGBA(20, 110, 210, 0.85))).Style(s.Width(140), s.Height(120)).
						Effect(morphMaskEffect{
							Platter: ui.Rect{X: 20, Y: 15, W: 100, H: 90}, PlatterRadius: 16,
							CardCenter: ui.Point{X: 70, Y: 60}, Zoom: 1, Alpha: 0.9,
						})
				})
			},
		}

		gpuImg, err := render.Still(comp, 0, render.Options{Renderer: render.GPU})
		if err != nil {
			t.Skip("No Direct3D 11 rendering device available:", err)
		}
		cpuImg, err := render.Still(comp, 0, render.Options{Renderer: render.CPU})
		if err != nil {
			t.Fatalf("%s CPU rendering failed: %v", st.name, err)
		}
		off, worst := 0, 0
		var worstAt image.Point
		for y := range comp.Height {
			for x := range comp.Width {
				g := colorGap(gpuImg.RGBAAt(x, y), cpuImg.RGBAAt(x, y))
				if g > worst {
					worst, worstAt = g, image.Pt(x, y)
				}
				if g > 4 {
					off++
				}
			}
		}
		if worst > 32 || off*100 > comp.Width*comp.Height {
			t.Errorf("%s D3D11 vs CPU rendering: %d pixels differ by more than 4; max difference=%d at %v (gpu=%v cpu=%v)",
				st.name, off, worst, worstAt, gpuImg.RGBAAt(worstAt.X, worstAt.Y), cpuImg.RGBAAt(worstAt.X, worstAt.Y))
		}
	}
}

func BenchmarkMorphMaskCPU(b *testing.B) {
	setForTest(b, &glassShaderOnCPU, false)
	fx := morphMaskEffect{
		Platter: ui.Rect{X: 20, Y: 20, W: 160, H: 120}, PlatterRadius: 18,
		CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 0.8, Alpha: 0.85,
	}
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(240), s.Height(180)).Style(s.Background(s.Palette.Background)).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(20), s.Top(10), s.Background(s.RGB(40, 120, 220))).Style(s.Width(200), s.Height(160)).
				Style(s.Origin(0.5, 0.5)).Style(s.ScaleX(fx.Zoom), s.ScaleY(fx.Zoom)).Effect(fx)
		})
	}, float32(240), float32(180), ui.TesterOptions{})
	tt.Image()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

// Replaces TestMygoDropOnlyOutsidePanel: standard-glass overlap must not add a second layer, while protruding areas still paint in shader and CPU fallback paths.
func TestMorphSurfaceMygoNoDoubleGlassOverlap(t *testing.T) {
	heavyTest(t)
	setGlassStyle(glassMygo)
	t.Cleanup(func() {
		applyGlassConfig(&config{})
	})
	sampleGlassPoints(t, image.Pt(170, 75), image.Pt(170, 45))

	platter := ui.Rect{X: 20, Y: 60, W: 300, H: 200}
	drop := ui.Rect{X: 120, Y: 30, W: 100, H: 60} // The top protrudes from the panel; the bottom overlaps it.
	render := func(shader, withDrop bool, merge float32) *image.RGBA {
		setForTest(t, &glassShaderOnCPU, shader)
		m := morphSurface{
			Platter: platter, PlatterR: 24, StyleMix: 1, Alpha: 1,
			AnchorMinSide: 200, CardMinSide: 200,
		}
		if withDrop {
			m.Drop, m.DropR, m.Merge = drop, 30, merge
		}
		return ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.RGB(239, 239, 239))).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(400), s.Height(300)).Material(m)
			})
		}, float32(400), float32(300), ui.TesterOptions{}).Image()
	}

	for _, shader := range []bool{false, true} {
		plain := render(shader, false, 0)
		both := render(shader, true, 0)
		k := plain.Bounds().Dx() / 400
		at := func(img *image.RGBA, x, y int) color.RGBA { return img.RGBAAt(x*k, y*k) }
		if a, b := at(plain, 170, 75), at(both, 170, 75); colorGap(a, b) > 2 {
			t.Errorf("Shader=%v a second glass layer was drawn at the overlap: panel alone %v, with droplet %v", shader, a, b)
		}
		if a, b := at(plain, 170, 45), at(both, 170, 45); colorGap(a, b) < 4 {
			t.Errorf("Shader=%v droplet extending beyond the panel was not rendered: %v vs %v", shader, a, b)
		}
	}
}

func BenchmarkStandardGlassUniforms(b *testing.B) {
	sh := standardGlassShape{
		platter:    ui.Rect{X: glassPad, Y: glassPad, W: 180, H: 80},
		radii:      [4]float32{20, 20, 20, 20},
		drop:       ui.Rect{X: 12, Y: 24, W: 44, H: 44},
		dropRadius: 22,
		merge:      36,
		styleMix:   0.5,
		alpha:      1,
		minSide:    44,
	}
	mat := standardGlassMaterial(sh.minSide, 1, 0.5, false, false)
	tint := [4]float32{0.2, 0.5, 0.9, 0.2}
	b.ReportAllocs()
	for b.Loop() {
		v := standardGlassValuesPool.Get().(*shader.Values)
		v.Vec4(uStdPlatter, sh.platter.X, sh.platter.Y, sh.platter.W, sh.platter.H).
			Vec4(uStdPlatterRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
			Vec4(uStdDrop, sh.drop.X, sh.drop.Y, sh.drop.W, sh.drop.H).
			Float(uStdDropRadius, sh.dropRadius).
			Float(uStdMerge, sh.merge).
			Float(uStdBezel, mat.bezel).
			Float(uStdRefraction, mat.refraction).
			Float(uStdRim, mat.rim).
			Float(uStdRimWidth, mat.rimWidth).
			Float(uStdLow, mat.low).
			Float(uStdHigh, mat.high).
			Float(uStdCurve, mat.curve).
			Float(uStdSaturation, mat.saturation).
			Vec4(uStdPlatterTint, tint[0], tint[1], tint[2], tint[3]).
			Vec4(uStdDropTint, tint[0], tint[1], tint[2], tint[3]).
			Float(uStdStyleMix, sh.styleMix).
			Float(uStdAlpha, sh.alpha)
		standardGlassValuesPool.Put(v)
	}
}

func BenchmarkSolidMorphUniforms(b *testing.B) {
	sh := solidMorphShape{
		platter:    ui.Rect{X: glassPad, Y: glassPad, W: 180, H: 80},
		radii:      [4]float32{20, 20, 20, 20},
		drop:       ui.Rect{X: 12, Y: 24, W: 44, H: 44},
		dropRadius: 22,
		merge:      36,
		styleMix:   0.5,
		alpha:      1,
	}
	col := [4]float32{0.9, 0.9, 0.9, 1}
	b.ReportAllocs()
	for b.Loop() {
		v := solidMorphValuesPool.Get().(*shader.Values)
		v.Vec4(uSolidPlatter, sh.platter.X, sh.platter.Y, sh.platter.W, sh.platter.H).
			Vec4(uSolidPlatterRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
			Vec4(uSolidDrop, sh.drop.X, sh.drop.Y, sh.drop.W, sh.drop.H).
			Float(uSolidDropRadius, sh.dropRadius).
			Float(uSolidMerge, sh.merge).
			Vec4(uSolidPlatterColor, col[0], col[1], col[2], col[3]).
			Vec4(uSolidDropColor, col[0], col[1], col[2], col[3]).
			Vec4(uSolidBorderColor, 0, 0, 0, 0).
			Float(uSolidBorderWidth, 0).
			Float(uSolidStyleMix, sh.styleMix).
			Float(uSolidAlpha, sh.alpha)
		solidMorphValuesPool.Put(v)
	}
}

func BenchmarkGlassStandardUniforms(b *testing.B) { BenchmarkStandardGlassUniforms(b) }
func BenchmarkMorphSolidUniforms(b *testing.B)    { BenchmarkSolidMorphUniforms(b) }

func TestRegularMorphSingle(t *testing.T) {
	heavyTest(t)
	for _, dark := range []bool{false, true} {
		morphSingleCase(t, "Regular", glassRegular, false, dark)
	}
}

func TestRegularMorphHandoff(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	card := ui.Rect{X: 40, Y: 80, W: 200, H: 184}
	button := ui.Rect{X: 40, Y: 24, W: 60, H: 36}
	pts := []image.Point{{55, 42}, {70, 25}, {90, 42}, {224, 164}, {235, 168}}
	sampleGlassPoints(t, pts...)
	back := func() {
		stripeBack()
		ui.Box().Style(s.Position(s.Absolute), s.Left(248), s.Top(90), s.Width(120), s.Height(160), s.Background(s.RGB(232, 32, 176)))
	}
	for _, dark := range []bool{false, true} {
		render := func(m morphSurface) *image.RGBA {
			return renderGlass(dark, back, m, ui.Rect{W: 400, H: 300})
		}
		th := lightTheme
		if dark {
			th = darkTheme
		}
		tint := glassOnTint(th)
		btn := render(morphSurface{Platter: button, PlatterR: 18, PlatterTint: tint, Alpha: 1})
		panel := render(morphSurface{Platter: card, PlatterR: 24, Alpha: 1, role: glassPanel, StyleMix: 1})
		m := morphSurface{role: glassPanel, Platter: card, PlatterR: 24, Drop: button, DropR: 18, DropTint: tint, DropInteractive: true, ExternalTrigger: true, StyleMix: 1, Alpha: 1}
		separate := render(m)
		m.Platter.Y = button.Y + button.H - 0.2
		touching := render(m)
		m.Platter = card
		m.Merge = 56
		m.StyleMix = 0.5
		bridge := render(m)
		m.Merge = 0
		m.StyleMix = 1
		m.Drop = ui.Rect{X: 80, Y: 110, W: 15, H: 9}
		m.DropR = 4.5
		m.ExternalTrigger = false
		inside := render(m)
		for _, pt := range pts {
			want := panel
			if pt.Y < 80 {
				want = btn
				if gap := colorGap(pixelAt(touching, pt.X, pt.Y), pixelAt(btn, pt.X, pt.Y)); gap > 2 {
					t.Errorf("dark=%v button during edge rebound %v differs from the static button by %d", dark, pt, gap)
				}
				if gap := colorGap(pixelAt(bridge, pt.X, pt.Y), pixelAt(btn, pt.X, pt.Y)); gap > 2 {
					t.Errorf("dark=%v button end of the liquid bridge %v differs from the static button by %d", dark, pt, gap)
				}
			}
			got := pixelAt(separate, pt.X, pt.Y)
			if gap := colorGap(got, pixelAt(want, pt.X, pt.Y)); gap > 2 {
				t.Errorf("dark=%v after separation %v differs from the static button by %d", dark, pt, gap)
			}
			if pt.Y >= 80 && colorGap(pixelAt(inside, pt.X, pt.Y), pixelAt(panel, pt.X, pt.Y)) > 2 {
				t.Errorf("dark=%v ambient color after absorbing the droplet does not match at %v", dark, pt)
			}
		}
	}
}
