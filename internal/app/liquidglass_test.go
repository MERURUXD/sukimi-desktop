package app

import (
	"image"
	"image/color"
	"math"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

func fullGlass(t *testing.T) {
	setForTest(t, &glassShaderOnCPU, true)
}

func samplePointClips(pts ...image.Point) []ui.Rect {
	seen := make(map[image.Point]struct{}, len(pts))
	out := make([]ui.Rect, 0, len(pts))
	for _, pt := range pts {
		if _, ok := seen[pt]; ok {
			continue
		}
		seen[pt] = struct{}{}
		out = append(out, ui.Rect{X: float32(pt.X), Y: float32(pt.Y), W: 1, H: 1})
	}
	return out
}

func sampleScaledPointClips(scale float32, pts ...image.Point) []ui.Rect {
	if scale <= 0 || scale == 1 {
		return samplePointClips(pts...)
	}
	seen := make(map[image.Point]struct{}, len(pts))
	out := make([]ui.Rect, 0, len(pts))
	for _, pt := range pts {
		px := image.Pt(int(math.Round(float64(float32(pt.X)*scale))), int(math.Round(float64(float32(pt.Y)*scale))))
		if _, ok := seen[px]; ok {
			continue
		}
		seen[px] = struct{}{}
		out = append(out, ui.Rect{X: float32(px.X) / scale, Y: float32(px.Y) / scale, W: 1 / scale, H: 1 / scale})
	}
	return out
}

func sampleGlassClips(t *testing.T, clips ...ui.Rect) {
	t.Helper()
	setForTest(t, &glassTestClips, clips)
}

func sampleGlassPoints(t *testing.T, pts ...image.Point) {
	t.Helper()
	setForTest(t, &glassTestClips, samplePointClips(pts...))
}

// clippedMaterial adds a sampling clip to MyGO's glass.Glass so the comparison also runs the CPU shader only for sampled pixels.
type clippedMaterial struct {
	inner ui.Material
}

func (m clippedMaterial) AttachMaterial(el ui.Element) ui.Material {
	if a, ok := m.inner.(interface{ AttachMaterial(ui.Element) ui.Material }); ok {
		return clippedMaterial{inner: a.AttachMaterial(el)}
	}
	return m
}

func (m clippedMaterial) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if len(glassTestClips) == 0 {
		m.inner.PaintMaterial(p, box, radii)
		return
	}
	bx0, by0, bx1, by1 := box.X-glassPad, box.Y-glassPad, box.X+box.W+glassPad, box.Y+box.H+glassPad
	if len(glassTestClips) == 1 {
		c := glassTestClips[0]
		x0, y0 := max(c.X, bx0), max(c.Y, by0)
		x1, y1 := min(c.X+c.W, bx1), min(c.Y+c.H, by1)
		if x1 <= x0 || y1 <= y0 {
			return
		}
		p.Clip(ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, 0, func() {
			m.inner.PaintMaterial(p, box, radii)
		})
		return
	}
	var path ui.Path
	any := false
	for _, c := range glassTestClips {
		x0, y0 := max(c.X, bx0), max(c.Y, by0)
		x1, y1 := min(c.X+c.W, bx1), min(c.Y+c.H, by1)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		path.MoveTo(x0, y0).LineTo(x1, y0).LineTo(x1, y1).LineTo(x0, y1).Close()
		any = true
	}
	if !any {
		return
	}
	p.ClipPath(&path, func() {
		m.inner.PaintMaterial(p, box, radii)
	})
}

func renderGlass(dark bool, back func(), m ui.Material, box ui.Rect) *image.RGBA {
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(400), style.Height(300)).Style(style.Background(style.Palette.Background)).Children(func() {
			back()
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(min(box.H/2, 24))).Style(style.Width(box.W), style.Height(box.H)).Material(m)
		})
	}, float32(400), float32(300), ui.TesterOptions{Dark: dark})
	return tt.Image()
}

func flatBack(col style.Color) func() {
	return func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(col)).Style(style.Width(400), style.Height(300))
	}
}

func stripeBack() {
	stripes := []style.Color{style.RGB(230, 60, 60), style.RGB(30, 30, 30), style.RGB(60, 120, 230), style.RGB(250, 250, 250)}
	ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Children(func() {
		for i := range 20 {
			ui.Box().Style(style.Width(20), style.Height(300)).Style(style.Background(stripes[i%len(stripes)]))
		}
	})
}

func pixelAt(img *image.RGBA, x, y int) color.RGBA {
	k := img.Bounds().Dx() / 400
	return img.RGBAAt(x*k, y*k)
}

func grayOf(c color.RGBA) float32 {
	return (float32(c.R)*0.299 + float32(c.G)*0.587 + float32(c.B)*0.114) / 255
}

func TestGlassTintKeepsTextLegible(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassLiquid)
	fullGlass(t)
	sampleGlassPoints(t, image.Pt(200, 140))
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	light := inkTarget(glassLookFor(false, glassLiquid).ink)[0]
	if g := grayOf(pixelAt(renderGlass(false, flatBack(style.RGB(0, 0, 0)), liquid{}, box), 200, 140)); g < light-0.02 {
		t.Errorf("Light glass on black has luminance %.3f; dark text needs at least %.3f", g, light)
	}
	dark := inkTarget(glassLookFor(true, glassLiquid).ink)[0]
	if g := grayOf(pixelAt(renderGlass(true, flatBack(style.RGB(255, 255, 255)), liquid{}, box), 200, 140)); g > dark+0.02 {
		t.Errorf("Dark glass on white has luminance %.3f; light text needs at most %.3f", g, dark)
	}
}

// Frosted glass uses fixed settings; both shader and GPU-free fallback paths must preserve text contrast.
func TestFrostKeepsTextLegible(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassFrost)
	sampleGlassPoints(t, image.Pt(200, 140))
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	light := inkTarget(glassLookFor(false, glassFrost).ink)[0]
	dark := inkTarget(glassLookFor(true, glassFrost).ink)[0]
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		if g := grayOf(pixelAt(renderGlass(false, flatBack(style.RGB(0, 0, 0)), liquid{}, box), 200, 140)); g < light {
			t.Errorf("Shader %v: light frosted glass on black has luminance %.3f; dark text needs at least %.3f", shader, g, light)
		}
		if g := grayOf(pixelAt(renderGlass(true, flatBack(style.RGB(255, 255, 255)), liquid{}, box), 200, 140)); g > dark {
			t.Errorf("Shader %v: dark frosted glass on white has luminance %.3f; light text needs at most %.3f", shader, g, dark)
		}
	}
}

func TestGlassTintFollowsBackdrop(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassLiquid)
	fullGlass(t)
	sampleGlassPoints(t, image.Pt(220, 140), image.Pt(200, 140))
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	target := inkTarget(glassLookFor(false, glassLiquid).ink)[0]
	busy := renderGlass(false, func() {
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Children(func() {
			for i := range 10 {
				col := style.RGB(20, 20, 20)
				if i%2 == 0 {
					col = style.RGB(236, 236, 236)
				}
				ui.Box().Style(style.Width(40), style.Height(300)).Style(style.Background(col))
			}
		})
	}, liquid{}, box)
	if g := grayOf(pixelAt(busy, 220, 140)); g < target-0.02 {
		t.Errorf("Dark stripe has luminance %.3f; dark text needs at least %.3f", g, target)
	}
	v := glassDefaults(false)
	base := float32(128) / 255 * v.Bri
	if g := grayOf(pixelAt(renderGlass(false, flatBack(style.RGB(128, 128, 128)), liquid{}, box), 200, 140)); g > base+(1-base)*v.Dense-0.02 {
		t.Errorf("Glass over solid gray has luminance %.3f, with the same strong tint as over the busiest backdrop", g)
	}
}

func TestGlassOnTint(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	sampleGlassPoints(t, image.Pt(100, 58))
	box := ui.Rect{X: 40, Y: 40, W: 120, H: 36}
	th := ui.LightTheme()
	plain := pixelAt(renderGlass(false, stripeBack, liquid{}, box), 100, 58)
	on := pixelAt(renderGlass(false, stripeBack, liquid{tint: glassOnTint(th)}, box), 100, 58)
	if plain == on {
		t.Errorf("Selected and unselected colors are identical: %v", on)
	}
}

var glassStyleNames = map[glassStyle]string{glassRegular: "液态玻璃", glassLiquid: "旧液态玻璃", glassMygo: "标准玻璃", glassFrost: "磨砂", glassSolid: "实底"}

func useGlassStyle(t *testing.T, s glassStyle) {
	setGlassStyle(s)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
}

func colorGap(a, b color.RGBA) int {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return max(d(a.R, b.R), d(a.G, b.G), d(a.B, b.B))
}

// Solid fill does not show the backdrop. The panel matches Home cards, and buttons must stand out from both panel and page.
func TestGlassSolidIsOpaqueCard(t *testing.T) {
	useGlassStyle(t, glassSolid)
	box := ui.Rect{X: 40, Y: 40, W: 160, H: 100}
	backs := map[string]func(){"黑底": flatBack(style.RGB(0, 0, 0)), "白底": flatBack(style.RGB(255, 255, 255)), "条纹": stripeBack}
	for _, dark := range []bool{false, true} {
		th := ui.LightTheme()
		if dark {
			th = ui.DarkTheme()
		}
		s := homeCardColor(th)
		want := color.RGBA{s.R, s.G, s.B, 255}
		var button color.RGBA
		for name, back := range backs {
			if got := pixelAt(renderGlass(dark, back, liquid{}, box), 120, 90); got != want {
				t.Errorf("dark=%v, %s: solid panel rendered as %v, want card background %v", dark, name, got, want)
			}
			b := pixelAt(renderGlass(dark, back, liquid{interactive: true}, box), 120, 90)
			if button != (color.RGBA{}) && b != button {
				t.Errorf("dark=%v, %s: backdrop shows through the solid button; %v differs from %v", dark, name, b, button)
			}
			button = b
		}
		page := color.RGBA{th.Background.R, th.Background.G, th.Background.B, 255}
		if colorGap(button, want) < 8 || colorGap(button, page) < 6 {
			t.Errorf("dark=%v: solid button %v is not distinguishable from panel %v and page %v", dark, button, want, page)
		}
	}
}

// Standard and frosted glass must be visible against the page fill; selected buttons of each material must stand apart from unselected ones.
func TestGlassStylesStandOut(t *testing.T) {
	heavyTest(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	sampleGlassPoints(t, image.Pt(120, 90))
	box := ui.Rect{X: 40, Y: 40, W: 160, H: 100}
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		for s, name := range glassStyleNames {
			setGlassStyle(s)
			for _, dark := range []bool{false, true} {
				th := lightTheme
				if dark {
					th = darkTheme
				}
				page := th.Background
				back := flatBack(page)
				plain := pixelAt(renderGlass(dark, back, liquid{}, box), 120, 90)
				on := pixelAt(renderGlass(dark, back, liquid{tint: glassOnTint(th)}, box), 120, 90)
				bg := color.RGBA{page.R, page.G, page.B, 255}
				// Liquid glass outlines itself with refraction and a fine edge, so its center can approach the page color. Solid fill uses the UI background and is tested separately.
				if g := colorGap(plain, bg); (s == glassMygo || s == glassFrost) && g < 8 {
					t.Errorf("shader=%v, %s, dark=%v: glass %v differs from page background %v by only %d", shader, name, dark, plain, bg, g)
				}
				if g := colorGap(on, plain); g < 6 {
					t.Errorf("shader=%v, %s, dark=%v: selected %v differs from unselected %v by only %d", shader, name, dark, on, plain, g)
				}
			}
		}
	}
}

// Set SUKIMI_UI_ARTIFACTS to a directory and run go test ./internal/app -run GlassLookVisual to export captures.
func TestGlassLookVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	// The CPU shader is slow, so load on the fallback painter and enable it only for the capture frame.
	shot := func(h *harness, name string) {
		setForTest(t, &glassShaderOnCPU, true)
		defer setForTest(t, &glassShaderOnCPU, false)
		saveShot(t, h, name)
	}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		name := func(s string) string { return "glass-" + mode + "-" + s + ".png" }
		h := newHarness(t, "NONE", nil, "")
		if err := useDemoData(h.fake, demoDataDir); err != nil {
			t.Skip("Demo assets are unavailable:", err)
		}
		h.tt.Resize(float32(1280), float32(800))
		h.tt.SetDark(dark)
		h.connect()
		h.until("cover", func() bool { return len(h.a.visible) > 7 && h.a.visible[0].image != nil && h.a.visible[7].image != nil })
		h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 260, false, 0)
		h.tt.Advance(time.Second)
		h.until("sticky header", h.a.shelfStuck)
		shot(h, name("library"))
		h.click(zh.LibraryFilter())
		h.tt.Advance(time.Second)
		shot(h, name("filter"))
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(time.Second)
		h.click("葬送的上下文")
		h.until("manga details", func() bool { return h.a.detail.m.image != nil })
		h.tt.Advance(2 * time.Second)
		shot(h, name("detail"))
		h.openSettings(zh.SettingsTabLook())
		scrollInto(h, zh.SettingsGlassStyle())
		shot(h, name("settings"))
	}
}

// Standard glass follows MyGO's tone and tint. Within the refraction band where no contrast correction is needed, pixels match glass.Glass.
// Refraction width and contrast protection intentionally differ and are tested separately.
func TestStandardGlassToneMatchesMygo(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassMygo)
	sampleGlassPoints(t, image.Pt(190, 130), image.Pt(190, 240))
	box := ui.Rect{X: 50, Y: 40, W: 280, H: 180}
	points := map[string]image.Point{"中间": {190, 130}, "外面": {190, 240}}
	// Use dark stripes because white stripes would trigger contrast protection in dark mode.
	darkStripes := func() {
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Children(func() {
			for i := range 20 {
				ui.Box().Style(style.Width(20), style.Height(300)).Style(style.Background([]style.Color{style.RGB(90, 20, 20), style.RGB(30, 30, 30), style.RGB(20, 40, 90)}[i%3]))
			}
		})
	}
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		for _, dark := range []bool{false, true} {
			if dark && !shader {
				continue // Without GPU access, the fallback cannot read the background, so dark mode protects against the worst case and is darker than MyGO.
			}
			th, back := lightTheme, stripeBack
			if dark {
				th, back = darkTheme, darkStripes
			}
			for _, on := range []bool{false, true} {
				var tint style.Color
				if on {
					tint = glassOnTint(th)
				}
				want := renderGlass(dark, back, clippedMaterial{inner: glass.Glass{Tint: tint}}, box)
				got := renderGlass(dark, back, liquid{tint: tint}, box)
				for name, pt := range points {
					a, b := pixelAt(want, pt.X, pt.Y), pixelAt(got, pt.X, pt.Y)
					if gap := colorGap(a, b); gap > 2 {
						t.Errorf("shader=%v dark=%v selected=%v %s: glass.Glass=%v, liquid=%v (diff=%d)", shader, dark, on, name, a, b, gap)
					}
				}
			}
		}
	}
}

// Both standard and liquid glass protect text at 4.5:1: do not cross the text color's gray limit on white in dark mode or on black in light mode. The fallback assumes the worst backdrop.
func TestStandardGlassKeepsTextLegible(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassMygo)
	sampleGlassPoints(t, image.Pt(200, 140))
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	yellow := flatBack(style.RGB(255, 230, 0))
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		dark := standardInk(true)[0]
		for name, back := range map[string]func(){"白底": flatBack(style.RGB(255, 255, 255)), "黄底": yellow} {
			c := pixelAt(renderGlass(true, back, liquid{}, box), 200, 140)
			if g := encodedGray([3]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255}); g > dark+0.02 {
				t.Errorf("Shader %v: dark standard glass on %s has luminance %.3f; light text needs at most %.3f", shader, name, g, dark)
			}
		}
		light := standardInk(false)[0]
		c := pixelAt(renderGlass(false, flatBack(style.RGB(0, 0, 0)), liquid{}, box), 200, 140)
		if g := encodedGray([3]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255}); g < light-0.02 {
			t.Errorf("Shader %v: light standard glass on black has luminance %.3f; dark text needs at least %.3f", shader, g, light)
		}
	}
	// Leave the backdrop alone when it does not threaten contrast. TestStandardGlassToneMatchesMygo covers parity on a dark background in dark mode.
}

func TestStandardGlassHoverHighlight(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassMygo)
	sampleGlassPoints(t, image.Pt(160, 31), image.Pt(160, 80), image.Pt(41, 80), image.Pt(60, 80))
	box := ui.Rect{X: 40, Y: 30, W: 240, H: 100}
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		renderBtn := func(hover bool, tint style.Color, useMygo bool) *image.RGBA {
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(style.Width(400), style.Height(300)).Style(style.Background(style.RGB(0, 0, 0))).Children(func() {
					b := ui.ButtonBase().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(20)).Style(style.Width(box.W), style.Height(box.H))
					if useMygo {
						b.Material(clippedMaterial{inner: glass.Glass{Interactive: true, Tint: tint}})
					} else {
						b.Material(liquid{interactive: true, tint: tint})
					}
				})
			}, float32(400), float32(300), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			if hover {
				tt.MoveTo(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2})
			} else {
				tt.MoveTo(ui.Point{X: 5, Y: 5})
			}
			tt.Frame()
			return tt.Image()
		}
		idle := renderBtn(false, style.Color{}, false)
		hovered := renderBtn(true, style.Color{}, false)
		mygoHovered := renderBtn(true, style.Color{}, true)
		rimIdle := pixelAt(idle, 160, 31)
		rimHover := pixelAt(hovered, 160, 31)
		if rimHover.R <= rimIdle.R {
			t.Errorf("shader=%v: rim did not brighten on hover, idle=%v hover=%v", shader, rimIdle, rimHover)
		}
		midIdle := pixelAt(idle, 160, 80)
		midHover := pixelAt(hovered, 160, 80)
		if midHover.R <= midIdle.R {
			t.Errorf("shader=%v: center surface did not brighten on hover, idle=%v hover=%v", shader, midIdle, midHover)
		}
		// Top and center match MyGO. The side-edge shader only brightens instead of mixing toward black; the GPU-free fallback still behaves like MyGO.
		for _, pt := range []image.Point{{160, 31}, {160, 80}} {
			a, b := pixelAt(mygoHovered, pt.X, pt.Y), pixelAt(hovered, pt.X, pt.Y)
			if gap := colorGap(a, b); gap > 2 {
				t.Errorf("shader=%v hover point %v: glass.Glass=%v liquid=%v (diff=%d)", shader, pt, a, b, gap)
			}
		}
		if side, mid := pixelAt(hovered, 41, 80), pixelAt(hovered, 60, 80); shader && side.R <= mid.R {
			t.Errorf("Rim lighting should not darken the sides: edge=%v interior=%v", side, mid)
		}
	}
}

func TestSolidSurfaceColorAndHighContrast(t *testing.T) {
	useGlassStyle(t, glassSolid)
	for _, dark := range []bool{false, true} {
		th := lightTheme
		if dark {
			th = darkTheme
		}
		for _, interactive := range []bool{false, true} {
			for _, tint := range []style.Color{{}, glassOnTint(th)} {
				want := solidSurfaceColor(th, interactive, tint, 0)
				tt := ui.NewTesterWith(func() {
					ui.Box().Style(style.Width(120), style.Height(80)).Style(style.Background(th.Background)).Children(func() {
						ui.Box().Style(style.Position(style.Absolute), style.Left(20), style.Top(16), style.Radius(16)).Style(style.Width(80), style.Height(48)).
							Material(liquid{interactive: interactive, tint: tint})
					})
				}, float32(120), float32(80), ui.TesterOptions{Dark: dark})
				got := tt.Image().RGBAAt(60, 40)
				wantRGBA := color.RGBA{want.R, want.G, want.B, 255}
				if got != wantRGBA {
					t.Errorf("dark=%v interaction=%v tint=%v: got=%v want=%v", dark, interactive, tint, got, wantRGBA)
				}
			}
		}
	}
	// High-contrast mode traces the outline with a 1 DIP stroke.
	th := lightTheme
	hc := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(120), style.Height(80)).Style(style.Background(th.Background)).Children(func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(20), style.Top(16), style.Radius(16)).Style(style.Width(80), style.Height(48)).Material(liquid{})
		})
	}, float32(120), float32(80), ui.TesterOptions{Preferences: ui.Preferences{HighContrast: true}})
	edge := hc.Image().RGBAAt(60, 16)
	mid := hc.Image().RGBAAt(60, 40)
	if colorGap(edge, mid) < 4 {
		t.Errorf("High-contrast solid surface did not draw a border: edge=%v mid=%v", edge, mid)
	}
	if solidMorphShader == nil {
		t.Fatal("solidMorphShader is nil")
	}
}

func TestGlassShaderNoLensSeam(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassClips(t, ui.Rect{X: 80, Y: 106, W: 81, H: 1})
	// Check continuity through the middle and edge of the smin bridge, formerly discontinuous at sdDrop - sdPlatter == Merge.
	pl := ui.Rect{X: 110, Y: 40, W: 200, H: 180}
	dr := ui.Rect{X: 70, Y: 100, W: 64, H: 64}
	img := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(400), style.Height(300)).Style(style.Background(style.Palette.Background)).Children(func() {
			stripeBack()
			ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Draw(func(p *ui.Painter, _ ui.Rect) {
				paintLiquidGlass(p, ui.Rect{W: 400, H: 300}, glassShape{
					platter: pl, radii: [4]float32{24, 24, 24, 24},
					drop: dr, dropRadius: 32, merge: 48,
					dropTint: glassOnTint(p.Theme()), styleMix: 0.35, alpha: 1,
				}, glassLookFor(p.Theme().Dark, glassLiquid), 0)
			})
		})
	}, float32(400), float32(300), ui.TesterOptions{}).Image()

	// Scan x=80..160 near the bridge's top edge at y=106 and check for sharp jumps between neighboring pixels.
	maxJump := 0
	prev := pixelAt(img, 80, 106)
	for x := 81; x <= 160; x++ {
		cur := pixelAt(img, x, 106)
		// Allow transitions from the striped backdrop, but constrain the one-pixel color difference inside the bridge.
		if g := colorGap(prev, cur); g > maxJump {
			maxJump = g
		}
		prev = cur
	}
	if maxJump > 90 {
		t.Errorf("Scanning refraction across the liquid bridge found a discontinuity at the seam: maxJump=%d", maxJump)
	}
}

// With droplet and panel vertically adjacent, opposing normals nearly cancel at the neck. Direct normalization can flip refraction at the saddle and leave a seam.
// A vertical gradient makes a continuous neck differ only slightly between neighbors. An inversion jumps even through the heavy tint, hence the tight threshold.
func TestGlassNeckNormalNoFlip(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassRegular)
	fullGlass(t)
	sampleGlassClips(t, ui.Rect{X: 160, Y: 120, W: 81, H: 51})
	pl := ui.Rect{X: 60, Y: 150, W: 280, H: 120}
	dr := ui.Rect{X: 176, Y: 88, W: 48, H: 48}
	const merge = 40
	sd := func(x, y float32, r ui.Rect, rad float32) float32 {
		qx := max(x-r.X-r.W/2, r.X+r.W/2-x) - (r.W/2 - rad)
		qy := max(y-r.Y-r.H/2, r.Y+r.H/2-y) - (r.H/2 - rad)
		mx, my := max(qx, 0), max(qy, 0)
		return float32(math.Hypot(float64(mx), float64(my))) + min(max(qx, qy), 0) - rad
	}
	inside := func(x, y int) bool {
		px, py := float32(x)+0.5, float32(y)+0.5
		a, b := sd(px, py, pl, 24), sd(px, py, dr, 24)
		h := min(max(0.5+0.5*(b-a)/merge, 0), 1)
		return b+(a-b)*h-merge*h*(1-h) < -3
	}
	paints := map[string]func(p *ui.Painter){
		"液态": func(p *ui.Painter) {
			paintLiquidGlass(p, ui.Rect{W: 400, H: 300}, glassShape{
				platter: pl, radii: [4]float32{24, 24, 24, 24}, drop: dr, dropRadius: 24, merge: merge, styleMix: 1, alpha: 1,
			}, glassLookFor(false, glassRegular), 0)
		},
		"标准": func(p *ui.Painter) {
			paintStandardGlass(p, ui.Rect{W: 400, H: 300}, standardGlassShape{
				platter: pl, radii: [4]float32{24, 24, 24, 24}, drop: dr, dropRadius: 24, merge: merge, styleMix: 1, alpha: 1, minSide: 48,
			}, 0)
		},
	}
	for name, paint := range paints {
		img := ui.NewTesterWith(func() {
			ui.Box().Style(style.Width(400), style.Height(300)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.FillGradient(r, ui.LinearGradient{From: style.RGB(0, 0, 0), To: style.RGB(255, 255, 255), Angle: 180}, 0)
				paint(p)
			})
		}, float32(400), float32(300), ui.TesterOptions{}).Image()
		worst, at := 0, image.Point{}
		for y := 120; y < 170; y++ {
			for x := 160; x < 240; x++ {
				if !inside(x, y) {
					continue
				}
				for _, n := range []image.Point{{x + 1, y}, {x, y + 1}} {
					if !inside(n.X, n.Y) {
						continue
					}
					if g := colorGap(pixelAt(img, x, y), pixelAt(img, n.X, n.Y)); g > worst {
						worst, at = g, image.Pt(x, y)
					}
				}
			}
		}
		if worst > 6 {
			t.Errorf("%s glass at bridge neck %v has an adjacent pixel difference of %d, indicating reversed refraction direction", name, at, worst)
		}
	}
}

// TestGlassSampleClipMatchesFullRender checks that glassTestClips skips shader interpretation only for pixels the test does not read.
// Samples must match a full render bit for bit, including expanded capture margins, standard glass, morph surfaces, glass.Glass, and non-1x DPI.
func TestGlassSampleClipMatchesFullRender(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })

	const w, h = 64, 52
	box := ui.Rect{X: 10, Y: 8, W: 44, H: 32}
	pts := []image.Point{{32, 24}, {14, 24}, {32, 9}, {32, 46}}
	back := func() {
		cols := []style.Color{style.RGB(230, 60, 60), style.RGB(30, 30, 30), style.RGB(60, 120, 230), style.RGB(250, 250, 250)}
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(w), style.Height(h)).Children(func() {
			for i := range 4 {
				ui.Box().Style(style.Width(16), style.Height(h)).Style(style.Background(cols[i%len(cols)]))
			}
		})
	}
	render := func(scale float32, clips []ui.Rect, build func()) *image.RGBA {
		setForTest(t, &glassTestClips, clips)
		return renderGlassScaled(false, scale, w, h, back, build)
	}
	for _, tc := range []struct {
		name  string
		style glassStyle
		scale float32
		build func()
	}{
		{"liquid", glassLiquid, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(liquid{})
		}},
		{"liquid-1.5x", glassLiquid, 1.5, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(liquid{})
		}},
		{"mygo", glassMygo, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(liquid{})
		}},
		{"frost", glassFrost, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(liquid{})
		}},
		{"morph-liquid", glassLiquid, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y)).Style(style.Width(box.W), style.Height(box.H)).Material(morphSurface{
				Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: 16, StyleMix: 1, Alpha: 1,
			})
		}},
		{"mygo-plugin-glass", glassMygo, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(clippedMaterial{inner: glass.Glass{}})
		}},
	} {
		setGlassStyle(tc.style)
		fullImg := render(tc.scale, nil, tc.build)
		clipImg := render(tc.scale, sampleScaledPointClips(tc.scale, pts...), tc.build)
		for _, pt := range pts {
			want := sampleRGBA(fullImg, pt.X, pt.Y, tc.scale)
			got := sampleRGBA(clipImg, pt.X, pt.Y, tc.scale)
			if got != want {
				t.Errorf("%s point %v: clipped and full render pixels differ: full=%v clip=%v", tc.name, pt, want, got)
			}
		}
	}
}

func TestGlassUniformsZeroAlloc(t *testing.T) {
	box := ui.Rect{X: 2, Y: 2, W: 8, H: 8}
	shape := ui.Rect{X: glassPad, Y: glassPad, W: box.W, H: box.H}
	radii := [4]float32{4, 4, 4, 4}
	l := glassLookFor(false, glassLiquid)
	tint := glassOnTint(lightTheme)

	var liqAllocs, stdAllocs, solidAllocs float64
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(func(p *ui.Painter, _ ui.Rect) {
			for range 64 {
				paintLiquidGlass(p, box, glassShape{platter: shape, radii: radii, platterTint: tint, alpha: 1}, l, 0.5)
				paintStandardGlass(p, box, standardGlassShape{platter: shape, radii: radii, platterTint: tint, styleMix: 1, alpha: 1, minSide: 8}, 0.5)
				paintSolidMorph(p, box, solidMorphShape{platter: shape, radii: radii, platterColor: lightTheme.Surface, dropColor: lightTheme.Accent, alpha: 1})
			}
			// With -race, sync.Pool.Put intentionally drops objects with 25 percent probability to detect misuse.
			// Pool reuse may allocate NewValues once. A regular build must still allocate nothing along the full path.
			// Under -race, assert zero allocations on the core uniform-writing path directly instead.
			if raceEnabled {
				sh := glassShape{platter: shape, radii: radii, platterTint: tint, alpha: 1}
				ink := inkTarget(l.ink)
				tintRGBA := [4]float32{0.2, 0.5, 0.9, 0.2}
				v := glassShader.NewValues()
				liqAllocs = testing.AllocsPerRun(20, func() {
					fillLiquidGlassValues(v, sh, l, sh.platter, 4, l.Hair, 1, l.Bri, ink, tintRGBA, tintRGBA, 1, resolvedReflect{})
				})
				return
			}
			liqAllocs = testing.AllocsPerRun(20, func() {
				paintLiquidGlass(p, box, glassShape{platter: shape, radii: radii, platterTint: tint, alpha: 1}, l, 0.5)
			})
			stdAllocs = testing.AllocsPerRun(20, func() {
				paintStandardGlass(p, box, standardGlassShape{platter: shape, radii: radii, platterTint: tint, styleMix: 1, alpha: 1, minSide: 8}, 0.5)
			})
			solidAllocs = testing.AllocsPerRun(20, func() {
				paintSolidMorph(p, box, solidMorphShape{platter: shape, radii: radii, platterColor: lightTheme.Surface, dropColor: lightTheme.Accent, alpha: 1})
			})
		})
	}, float32(16), float32(16), ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.Frame()

	if liqAllocs > 0 || stdAllocs > 0 || solidAllocs > 0 {
		t.Errorf("Filling uniforms should allocate nothing: liquid=%.1f standard=%.1f solid=%.1f", liqAllocs, stdAllocs, solidAllocs)
	}
}

func BenchmarkGlassUniforms(b *testing.B) {
	sh := glassShape{
		platter:    ui.Rect{X: glassPad, Y: glassPad, W: 180, H: 80},
		radii:      [4]float32{20, 20, 20, 20},
		drop:       ui.Rect{X: 12, Y: 24, W: 44, H: 44},
		dropRadius: 22,
		merge:      36,
		alpha:      1,
	}
	l := glassLookFor(false, glassLiquid)
	ref := resolveReflect(glassReflectPreset(false), min(sh.platter.W, sh.platter.H), false)
	ink := inkTarget(l.ink)
	tint := [4]float32{0.2, 0.5, 0.9, 0.2}
	b.ReportAllocs()
	for b.Loop() {
		v := glassValuesPool.Get().(*shader.Values)
		fillLiquidGlassValues(v, sh, l, sh.platter, 20, l.Hair, 1.5, l.Bri, ink, tint, tint, 1, ref)
		glassValuesPool.Put(v)
	}
}

func BenchmarkSolidMorph(b *testing.B) {
	setForTest(b, &glassShaderOnCPU, true)
	b.Cleanup(func() { applyGlassConfig(&config{}) })
	setGlassStyle(glassSolid)
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(240), style.Height(160)).Style(style.Background(style.Palette.Background)).Children(func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(10), style.Top(10)).Style(style.Width(220), style.Height(140)).Material(morphSurface{
				Platter: ui.Rect{X: 70, Y: 10, W: 140, H: 120}, PlatterR: 20,
				Drop: ui.Rect{X: 10, Y: 48, W: 44, H: 44}, DropR: 22,
				Merge: 40, StyleMix: 0.4, Alpha: 1, DropInteractive: true,
			})
		})
	}, float32(240), float32(160), ui.TesterOptions{})
	tt.Image()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}
