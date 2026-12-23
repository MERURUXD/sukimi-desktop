package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// shiftHarness opens Library with motion enabled and simulates the real window reporting a theme change asynchronously on the next frame.
func shiftHarness(t *testing.T) (h *harness, sources *[]mygo.ThemeSource, arrive func()) {
	return shiftHarnessOf(t, 3)
}

func shiftHarnessOf(t *testing.T, mangas int) (h *harness, sources *[]mygo.ThemeSource, arrive func()) {
	h = newHarness(t, "NONE", nil, "")
	h.fake.Mangas = mangas
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	got := []mygo.ThemeSource{}
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, s) }
	return h, &got, func() { h.tt.SetDark(got[len(got)-1] == mygo.ThemeDark) }
}

func sameColor(got color.RGBA, want style.Color) bool {
	near := func(a, b uint8) bool { d := int(a) - int(b); return d >= -1 && d <= 1 }
	return near(got.R, want.R) && near(got.G, want.G) && near(got.B, want.B)
}

func TestThemeToggleSavesAndFlipsLabel(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	var got []string
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, string(s)) }
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	saved := func() string { return loadConfig(filepath.Dir(h.a.cfg.path)).Appearance }

	// When following the system, the override lasts only for this run.
	h.click(zh.ThemeSwitchDark())
	if !h.a.followsSystem() || saved() != "" || len(got) != 1 || got[0] != "dark" {
		t.Fatalf("After clicking with system theme selected: setting %q, saved %q, toggle call %q", h.a.cfg.Appearance, saved(), got)
	}
	if h.a.shift != nil {
		t.Error("Reduced motion should disable the transition")
	}
	h.tt.SetDark(true)
	if _, ok := h.tt.AccessNamed(zh.ThemeSwitchLight()); !ok {
		t.Errorf("Dark mode button should say Switch to light mode; visible text: %q", h.tt.Texts())
	}
	h.openSettings(zh.SettingsTabLook())
	h.click(zh.ThemeSwitchLight())
	if !h.a.followsSystem() || saved() != "" || got[len(got)-1] != "light" {
		t.Errorf("After clicking again: setting %q, saved %q, toggle call %q", h.a.cfg.Appearance, saved(), got)
	}
	h.tt.SetDark(false)

	pickMenu(h, zh.SettingsPickerAria(zh.SettingsAppearance(), zh.SettingsAppearanceSystem()), zh.SettingsAppearanceDark())
	if h.a.cfg.Appearance != "dark" || h.a.themeOverride != "" || got[len(got)-1] != "dark" {
		t.Fatalf("After choosing Dark in Settings: setting %q, temporary override %q, call %q", h.a.cfg.Appearance, h.a.themeOverride, got)
	}
	h.tt.SetDark(true)
	h.click(zh.ThemeSwitchLight())
	if saved() != "light" || got[len(got)-1] != "light" {
		t.Errorf("Clicking the button with an explicit theme should save the choice: saved %q, call %q", saved(), got)
	}
	h.tt.SetDark(false)

	act(func() { h.a.themeOverride = "dark" })()
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsAppearance(), zh.SettingsAppearanceLight()), zh.SettingsAppearanceSystem())
	if got[len(got)-1] != "system" || h.a.themeOverride != "" {
		t.Errorf("Switching back to System: call %q, temporary override %q", got, h.a.themeOverride)
	}
}

func TestThemeShiftRevealsFromTheButton(t *testing.T) {
	heavyTest(t)
	h, sources, arrive := shiftHarness(t)
	btn, ok := h.tt.AccessNamed(zh.ThemeSwitchDark())
	if !ok {
		t.Fatal("Theme toggle button is missing from the sidebar")
	}
	h.click(zh.ThemeSwitchDark())
	h.tt.Frame() // Capture the old view during the click frame and switch appearance on the next frame.
	s := h.a.shift
	if s == nil || !s.shot || s.stage != shiftReveal {
		t.Fatalf("Click should capture the old frame for the reveal: %+v", s)
	}
	if len(*sources) != 1 || (*sources)[0] != mygo.ThemeDark {
		t.Fatalf("Theme toggle call: %q", *sources)
	}
	if cx, cy := btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2; s.origin != (ui.Point{X: cx, Y: cy}) {
		t.Errorf("Reveal center %v, button center (%v, %v)", s.origin, cx, cy)
	}
	near, far := image.Pt(300, 690), image.Pt(990, 690)
	dist := func(p image.Point) float64 {
		return math.Hypot(float64(p.X)-float64(s.origin.X), float64(p.Y)-float64(s.origin.Y))
	}
	light, dark := lightTheme.Background, darkTheme.Background
	at := func(p image.Point) color.RGBA { return h.tt.Image().RGBAAt(p.X, p.Y) }

	arrive()
	if !sameColor(at(near), light) || !sameColor(at(far), light) {
		t.Fatalf("Entire screen should initially show the old frame: near %v, far %v", at(near), at(far))
	}
	reach := math.Hypot(1000-float64(s.origin.X), 700-float64(s.origin.Y))
	var radius float64
	for elapsed := time.Duration(0); radius < dist(near)+12; elapsed += 16 * time.Millisecond {
		if elapsed > shiftDuration {
			t.Fatal("Reveal circle never reached the near test point")
		}
		h.tt.Advance(16 * time.Millisecond)
		radius = reach * float64(shiftEase(float32(elapsed+16*time.Millisecond)/float32(shiftDuration)))
	}
	if radius > dist(far)-12 {
		t.Fatalf("Could not separate the two sample points: radius %.0f", radius)
	}
	if !sameColor(at(near), dark) || !sameColor(at(far), light) {
		t.Errorf("Radius %.0f: inside the circle should be dark (%v), outside should still be light (%v)", radius, at(near), at(far))
	}
	h.tt.Advance(shiftDuration)
	if h.a.shift != nil {
		t.Error("Transition should be removed when complete")
	}
	if !sameColor(at(near), dark) || !sameColor(at(far), dark) {
		t.Errorf("Entire screen should be dark after the reveal: near %v, far %v", at(near), at(far))
	}
}

// The theme change rebuilds the library. Its covers must show where they were at once, not slide there
// from where the new list first laid them out.
func TestThemeShiftKeepsScrolledCovers(t *testing.T) {
	h, _, arrive := shiftHarnessOf(t, 40)
	h.tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 600)
	h.tt.Advance(time.Second)
	covers := func() map[int]ui.Rect {
		out := map[int]ui.Rect{}
		for id, el := range h.a.coverMoves.tiles {
			if r := el.Bounds(); r.H > 0 && r.Y+r.H > 0 && r.Y < 700 {
				out[id] = r
			}
		}
		return out
	}
	want := covers()
	if first, _ := h.a.shelfList.Visible(); first == 0 || len(want) == 0 {
		t.Fatalf("Library should be scrolled past its header: first row %d, %d covers", first, len(want))
	}
	h.click(zh.ThemeSwitchDark())
	h.tt.Frame()
	arrive()
	for frame := range 12 {
		got := covers()
		for id, w := range want {
			if g, ok := got[id]; !ok || max(g.X-w.X, w.X-g.X, g.Y-w.Y, w.Y-g.Y) > 0.5 {
				t.Fatalf("Frame %d after the theme change: cover %d at %v, was at %v", frame, id, g, w)
			}
		}
		h.tt.Advance(16 * time.Millisecond)
	}
}

// skip excludes the button itself because pressing changes it. On entering Settings, also check that the button stays in its moon state without replaying the morph.
func TestThemeShiftStartsSeamless(t *testing.T) {
	heavyTest(t)
	h, _, _ := shiftHarness(t)
	h.until("cover", h.coversLanded) // The comparison is pixel-exact, so a loading shimmer would count as a difference.
	h.tt.Advance(coverFadeIn)        // Even the last level of a fade matters; wait for it to finish.
	btn, _ := h.tt.AccessNamed(zh.ThemeSwitchDark())
	h.tt.MoveTo(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	h.tt.Advance(300 * time.Millisecond) // Wait until hover settles but before the tooltip appears.
	before := h.tt.Image()
	h.click(zh.ThemeSwitchDark())
	h.tt.Frame()
	if s := h.a.shift; s == nil || s.stage != shiftReveal {
		t.Fatalf("Frame was not captured: %+v", s)
	}
	after := h.tt.Image()
	skip := image.Rect(int(btn.Bounds.X)-4, int(btn.Bounds.Y)-4, int(btn.Bounds.X+btn.Bounds.W)+4, int(btn.Bounds.Y+btn.Bounds.H)+4)
	diff, where := 0, image.Rectangle{}
	for y := range before.Rect.Dy() {
		for x := range before.Rect.Dx() {
			if !image.Pt(x, y).In(skip) && before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				diff++
				where = where.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if diff > 0 {
		t.Errorf("Old frame overlay differs from the pre-click frame by %d pixels within %v", diff, where)
	}

	h.tt.SetDark(true)
	h.tt.Advance(time.Second)
	h.tt.MoveTo(ui.Point{X: 400, Y: 300})
	h.tt.Advance(time.Second)
	moon := h.tt.Image().SubImage(skip).(*image.RGBA)
	h.click(zh.NavSettings())
	h.until("Settings page", func() bool { return h.a.section == sectionSettings && h.tt.HasText(zh.NavSettingsTabs()) })
	there, ok := h.tt.AccessNamed(zh.ThemeSwitchLight())
	if !ok || there.Bounds != btn.Bounds {
		t.Fatalf("Settings button should stay in the same position: %v, previously %v", there.Bounds, btn.Bounds)
	}
	fresh := h.tt.Image().SubImage(skip).(*image.RGBA)
	for y := skip.Min.Y; y < skip.Max.Y; y++ {
		for x := skip.Min.X; x < skip.Max.X; x++ {
			if moon.RGBAAt(x, y) != fresh.RGBAAt(x, y) {
				t.Fatalf("Settings button did not show the completed moon icon when first appearing: (%d, %d) %v, want %v", x, y, fresh.RGBAAt(x, y), moon.RGBAAt(x, y))
			}
		}
	}
}

func TestThemeShiftGivesUpWhenNothingChanges(t *testing.T) {
	heavyTest(t)
	h, _, _ := shiftHarness(t)
	h.openSettings(zh.SettingsTabLook())
	h.settle() // Let the page switch land before reading the dropdown's bounds.
	btn, ok := h.tt.AccessNamed(zh.SettingsPickerAria(zh.SettingsAppearance(), zh.SettingsAppearanceSystem()))
	if !ok {
		t.Fatal("Appearance dropdown disappeared")
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsAppearance(), zh.SettingsAppearanceSystem()), zh.SettingsAppearanceLight())
	if h.a.shift == nil {
		t.Fatal("Changing the theme should start a transition")
	}
	if cx, cy := btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2; h.a.shift.origin != (ui.Point{X: cx, Y: cy}) {
		t.Errorf("Transition center %v should be the center of the dropdown button (%v, %v)", h.a.shift.origin, cx, cy)
	}
	h.tt.Advance(shiftWait + 50*time.Millisecond)
	if h.a.shift != nil {
		t.Error("The transition should be dismissed when the theme does not change")
	}
}

// Set SUKIMI_UI_ARTIFACTS to an output directory to export intermediate frames.
func TestThemeShiftArtifacts(t *testing.T) {
	dir := os.Getenv("SUKIMI_UI_ARTIFACTS")
	if dir == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h, _, arrive := shiftHarness(t)
	h.tt.SetScale(2)
	save := func(name string, img image.Image) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	corner := func() image.Image {
		src := h.tt.Image().SubImage(image.Rect(0, 0, 480, 200))
		out := image.NewRGBA(image.Rect(0, 0, 960, 400))
		for y := range 400 {
			for x := range 960 {
				out.Set(x, y, src.At(x/2, y/2))
			}
		}
		return out
	}
	strip := func(name string, frames []image.Image) {
		out := image.NewRGBA(image.Rect(0, 0, 960*len(frames), 400))
		for i, f := range frames {
			draw.Draw(out, image.Rect(960*i, 0, 960*(i+1), 400), f, image.Point{}, draw.Src)
		}
		save(name, out)
	}
	for _, tc := range []struct{ mode, label string }{
		{"深色", zh.ThemeSwitchDark()},
		{"浅色", zh.ThemeSwitchLight()},
	} {
		mode, label := tc.mode, tc.label
		btn, ok := h.tt.AccessNamed(label)
		if !ok {
			t.Fatalf("Missing %s", label)
		}
		cx, cy := btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2
		h.tt.MoveTo(ui.Point{X: 600, Y: 400})
		h.tt.Advance(400 * time.Millisecond)
		frames := []image.Image{corner()}
		h.tt.MoveTo(ui.Point{X: cx, Y: cy})
		h.tt.Advance(90 * time.Millisecond)
		frames = append(frames, corner())
		h.tt.Advance(300 * time.Millisecond)
		frames = append(frames, corner())
		strip("theme-toggle-hover-to-"+mode, frames)

		h.click(label)
		arrive()
		frames = frames[:0]
		for i, step := range []time.Duration{60, 70, 80, 90, 260} {
			h.tt.Advance(step * time.Millisecond)
			frames = append(frames, corner())
			if i == 1 || i == 3 {
				save("theme-shift-to-"+mode+"-"+string(rune('a'+i)), h.tt.Image())
			}
		}
		strip("theme-toggle-morph-to-"+mode, frames)
		h.tt.Advance(time.Second)
		save("theme-after-"+mode, h.tt.Image())
	}
}

func TestThemeShiftShaderCompilesAndZeroAllocUniforms(t *testing.T) {
	if shiftShaderErr != nil || shiftShader == nil {
		t.Fatalf("shiftShader failed to compile: err=%v shader=%v", shiftShaderErr, shiftShader)
	}
	v := shiftShader.NewValues()
	allocs := testing.AllocsPerRun(50, func() {
		v.Vec2(uShiftOrigin, 42, 680).
			Float(uShiftRadius, 320).
			Float(uShiftFeather, 0.25)
	})
	if allocs > 0 {
		t.Errorf("updating theme shift uniforms should allocate 0, got %.1f", allocs)
	}
}

func TestThemeShiftShaderRevealAndAntiAlias(t *testing.T) {
	setForTest(t, &shiftShaderOnCPU, true)
	oldCol := color.RGBA{R: 245, G: 245, B: 245, A: 255}
	newCol := style.RGB(20, 22, 28)
	origin := ui.Point{X: 40, Y: 60}
	const w, h = 200, 120

	for _, scale := range []float32{1, 1.5, 2} {
		t.Run(fmt.Sprintf("scale_%.1fx", scale), func(t *testing.T) {
			pw := int(math.Round(float64(w * scale)))
			ph := int(math.Round(float64(h * scale)))
			bmp := solidBitmap(pw, ph, oldCol)
			vals := shiftShader.NewValues()
			var k float32
			var repaint func()

			tt := ui.NewTesterWith(func() {
				ui.Box().Style(style.Width(w), style.Height(h), style.Background(newCol)).Children(func() {
					box := ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
					repaint = box.Repaint
					box.Draw(func(p *ui.Painter, r ui.Rect) {
						if k <= 0 {
							p.ImageRegion(bmp, ui.Rect{}, r, ui.ImageOptions{})
							return
						}
						dx, dy := max(origin.X-r.X, r.X+r.W-origin.X), max(origin.Y-r.Y, r.Y+r.H-origin.Y)
						far := float32(math.Hypot(float64(dx), float64(dy)))
						vals.Vec2(uShiftOrigin, origin.X-r.X, origin.Y-r.Y).
							Float(uShiftRadius, far*k).
							Float(uShiftFeather, float32(0.5)/max(p.Scale(), 1))
						shiftShader.Draw(p, r, shader.Options{Values: vals, Images: [4]*ui.Bitmap{bmp}})
					})
				})
			}, w, h, ui.TesterOptions{})
			t.Cleanup(tt.Close)
			tt.SetScale(scale)

			pxAt := func(img *image.RGBA, dipX, dipY float32) color.RGBA {
				x := min(max(int(dipX*scale), 0), img.Bounds().Dx()-1)
				y := min(max(int(dipY*scale), 0), img.Bounds().Dy()-1)
				return img.RGBAAt(x, y)
			}

			// First frame (k == 0): entire surface shows old theme.
			k = 0
			repaint()
			tt.Frame()
			img0 := tt.Image()
			if got := pxAt(img0, origin.X, origin.Y); !sameColor(got, style.RGB(oldCol.R, oldCol.G, oldCol.B)) {
				t.Fatalf("k=0 at origin: got %v, want %v", got, oldCol)
			}
			if got := pxAt(img0, 180, 100); !sameColor(got, style.RGB(oldCol.R, oldCol.G, oldCol.B)) {
				t.Fatalf("k=0 at far corner: got %v, want %v", got, oldCol)
			}

			// Mid frame: inside circle is new theme, outside is old theme, rim has smooth AA blend.
			dx, dy := max(origin.X, w-origin.X), max(origin.Y, h-origin.Y)
			far := float32(math.Hypot(float64(dx), float64(dy)))
			k = 0.45
			radius := far * k
			repaint()
			tt.Frame()
			imgMid := tt.Image()
			if got := pxAt(imgMid, origin.X, origin.Y); !sameColor(got, newCol) {
				t.Errorf("mid inside circle at origin: got %v, want %v", got, newCol)
			}
			if got := pxAt(imgMid, 190, 110); !sameColor(got, style.RGB(oldCol.R, oldCol.G, oldCol.B)) {
				t.Errorf("mid outside circle at far corner: got %v, want %v", got, oldCol)
			}

			// Scan horizontally from origin across the circle edge to verify smooth anti-aliased transition.
			yPx := int(origin.Y * scale)
			edgePx := int(math.Round(float64((origin.X + radius) * scale)))
			foundBlend := false
			for x := max(edgePx-2, 0); x <= min(edgePx+2, imgMid.Bounds().Dx()-1); x++ {
				c := imgMid.RGBAAt(x, yPx)
				if c.R > newCol.R+5 && c.R < oldCol.R-5 {
					foundBlend = true
				}
			}
			if !foundBlend {
				t.Errorf("mid rim near x=%d (radius=%.1f): expected anti-aliased blended pixel between %v and %v", edgePx, radius, newCol, oldCol)
			}

			// Final frame (k == 1): full new theme visible everywhere.
			k = 1
			repaint()
			tt.Frame()
			imgEnd := tt.Image()
			if got := pxAt(imgEnd, 195, 115); !sameColor(got, newCol) {
				t.Errorf("end at far corner: got %v, want %v", got, newCol)
			}
		})
	}
}

func TestThemeShiftReduceMotionImmediateWithShader(t *testing.T) {
	setForTest(t, &shiftShaderOnCPU, true)
	h := newHarness(t, "NONE", nil, "")
	var got []mygo.ThemeSource
	h.a.setAppearance = func(s mygo.ThemeSource) { got = append(got, s) }
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})

	h.click(zh.ThemeSwitchDark())
	if h.a.shift != nil {
		t.Fatalf("ReduceMotion=true should skip themeShift animation, got %+v", h.a.shift)
	}
	if len(got) != 1 || got[0] != mygo.ThemeDark {
		t.Fatalf("ReduceMotion=true should apply dark theme immediately, got %v", got)
	}
}

func TestThemeShiftShaderEndToEnd(t *testing.T) {
	heavyTest(t)
	setForTest(t, &shiftShaderOnCPU, true)
	h, _, arrive := shiftHarness(t)
	h.click(zh.ThemeSwitchDark())
	h.tt.Frame()
	s := h.a.shift
	if s == nil || !s.shot || s.stage != shiftReveal {
		t.Fatalf("Click should capture the old frame for the reveal: %+v", s)
	}
	near, far := image.Pt(300, 690), image.Pt(990, 690)
	dist := func(p image.Point) float64 {
		return math.Hypot(float64(p.X)-float64(s.origin.X), float64(p.Y)-float64(s.origin.Y))
	}
	light, dark := lightTheme.Background, darkTheme.Background
	at := func(p image.Point) color.RGBA { return h.tt.Image().RGBAAt(p.X, p.Y) }

	arrive()
	if !sameColor(at(near), light) || !sameColor(at(far), light) {
		t.Fatalf("Initial frame should show full old theme: near %v, far %v", at(near), at(far))
	}
	reach := math.Hypot(1000-float64(s.origin.X), 700-float64(s.origin.Y))
	var radius float64
	for elapsed := time.Duration(0); radius < dist(near)+12; elapsed += 16 * time.Millisecond {
		if elapsed > shiftDuration {
			t.Fatal("Reveal circle never reached near point")
		}
		h.tt.Advance(16 * time.Millisecond)
		radius = reach * float64(shiftEase(float32(elapsed+16*time.Millisecond)/float32(shiftDuration)))
	}
	if !sameColor(at(near), dark) || !sameColor(at(far), light) {
		t.Errorf("Mid reveal (radius %.0f): inside should be dark (%v), outside should be light (%v)", radius, at(near), at(far))
	}
	if s.vals == nil {
		t.Error("Shader path should initialize and reuse s.vals")
	}
	h.tt.Advance(shiftDuration)
	if h.a.shift != nil {
		t.Error("Transition should clear a.shift and release snapshot when complete")
	}
	if !sameColor(at(near), dark) || !sameColor(at(far), dark) {
		t.Errorf("Final frame should show full dark theme: near %v, far %v", at(near), at(far))
	}
}

func TestThemeShiftResizeCancelsAnimation(t *testing.T) {
	heavyTest(t)
	setForTest(t, &shiftShaderOnCPU, true)
	h, _, arrive := shiftHarness(t)
	h.click(zh.ThemeSwitchDark())
	h.tt.Frame()
	if h.a.shift == nil || h.a.shift.stage != shiftReveal {
		t.Fatalf("Expected active reveal stage, got %+v", h.a.shift)
	}
	arrive()
	h.tt.Advance(64 * time.Millisecond)
	if h.a.shift == nil {
		t.Fatal("Transition ended too early before resize")
	}
	h.tt.Resize(1100, 740)
	h.tt.Frame()
	if h.a.shift != nil {
		t.Errorf("Resizing mid-transition should cancel animation and release snapshot, got %+v", h.a.shift)
	}
}

func TestThemeShiftFallbackWhenShaderUnavailable(t *testing.T) {
	heavyTest(t)
	setForTest(t, &shiftShaderOnCPU, true)
	setForTest(t, &shiftShader, nil)
	h, _, arrive := shiftHarness(t)
	h.click(zh.ThemeSwitchDark())
	h.tt.Frame()
	s := h.a.shift
	if s == nil || s.stage != shiftReveal {
		t.Fatalf("Expected reveal stage, got %+v", s)
	}
	arrive()
	near, far := image.Pt(300, 690), image.Pt(990, 690)
	dist := func(p image.Point) float64 {
		return math.Hypot(float64(p.X)-float64(s.origin.X), float64(p.Y)-float64(s.origin.Y))
	}
	reach := math.Hypot(1000-float64(s.origin.X), 700-float64(s.origin.Y))
	var radius float64
	for elapsed := time.Duration(0); radius < dist(near)+12; elapsed += 16 * time.Millisecond {
		h.tt.Advance(16 * time.Millisecond)
		radius = reach * float64(shiftEase(float32(elapsed+16*time.Millisecond)/float32(shiftDuration)))
	}
	img := h.tt.Image()
	if !sameColor(img.RGBAAt(near.X, near.Y), darkTheme.Background) || !sameColor(img.RGBAAt(far.X, far.Y), lightTheme.Background) {
		t.Errorf("ClipPath fallback failed when shiftShader==nil: near=%v far=%v", img.RGBAAt(near.X, near.Y), img.RGBAAt(far.X, far.Y))
	}
	h.tt.Advance(shiftDuration)
	if h.a.shift != nil {
		t.Error("Fallback transition did not clear a.shift on completion")
	}
}

// runThemeShift34Frames drives a 34-frame (60Hz) theme shift at 1280x800 with the given scale and shader toggle,
// returning average bytes allocated per frame and total elapsed duration across the 34 reveal frames.
func runThemeShift34Frames(tb testing.TB, scale float32, useShader bool) (bytesPerFrame float64, total time.Duration) {
	tb.Helper()
	setForTest(tb, &shiftShaderOnCPU, useShader)
	const w, h = 1280, 800
	pw := int(math.Round(float64(w * scale)))
	ph := int(math.Round(float64(h * scale)))
	snap := ui.NewCanvas(pw, ph)
	bmp := solidBitmap(pw, ph, color.RGBA{R: 245, G: 245, B: 245, A: 255})

	a := &app{screen: screenMain}
	var initSnap bool
	s := &themeShift{
		screenShot: screenShot{snap: snap, size: ui.Point{X: w, Y: h}, shot: true},
		stage:      shiftReveal,
		origin:     ui.Point{X: 36, Y: h - 36},
		k:          0.01,
	}
	a.shift = s

	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(w), style.Height(h), style.Background(darkTheme.Background)).Draw(func(p *ui.Painter, r ui.Rect) {
			if !initSnap {
				initSnap = true
				snap.Draw(p, func(cp *ui.Painter) {
					cp.ImageRegion(bmp, ui.Rect{}, ui.Rect{W: float32(pw), H: float32(ph)}, ui.ImageOptions{})
				})
			}
		}).Children(func() {
			a.shiftCover()
		})
	}, w, h, ui.TesterOptions{})
	tb.Cleanup(tt.Close)
	tt.SetScale(scale)

	// Warm up snapshot canvas and initial scene state.
	tt.Frame()

	const frames = 34
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	start := time.Now()
	for i := 1; i <= frames; i++ {
		s.k = shiftEase(float32(i) / float32(frames))
		if s.repaint != nil {
			s.repaint()
		}
		tt.Frame()
	}
	total = time.Since(start)
	runtime.ReadMemStats(&m1)
	bytesPerFrame = float64(m1.TotalAlloc-m0.TotalAlloc) / float64(frames)
	return bytesPerFrame, total
}

func TestThemeShift1280x800x2FrameAllocs(t *testing.T) {
	heavyTest(t)
	clipBytes, clipDur := runThemeShift34Frames(t, 2, false)
	shaderBytes, shaderDur := runThemeShift34Frames(t, 2, true)
	t.Logf("1280x800@2x 34 frames: ClipPath=%.1f KiB/f (%.2f ms/f), KageShader=%.1f KiB/f (%.2f ms/f)",
		clipBytes/1024, float64(clipDur.Microseconds())/34000.0,
		shaderBytes/1024, float64(shaderDur.Microseconds())/34000.0)
	if shaderBytes > clipBytes*0.05 {
		t.Errorf("Expected Kage shader per-frame allocs (%.1f KiB/f) to be <5%% of ClipPath (%.1f KiB/f)", shaderBytes/1024, clipBytes/1024)
	}
}

func BenchmarkThemeShiftFrames(b *testing.B) {
	for _, scale := range []float32{1, 1.5, 2} {
		for _, mode := range []struct {
			name      string
			useShader bool
		}{
			{"ClipPath", false},
			{"KageShader", true},
		} {
			b.Run(fmt.Sprintf("%s_1280x800@%.1fx", mode.name, scale), func(b *testing.B) {
				setForTest(b, &shiftShaderOnCPU, mode.useShader)
				const w, h = 1280, 800
				pw := int(math.Round(float64(w * scale)))
				ph := int(math.Round(float64(h * scale)))
				snap := ui.NewCanvas(pw, ph)
				bmp := solidBitmap(pw, ph, color.RGBA{R: 245, G: 245, B: 245, A: 255})

				a := &app{screen: screenMain}
				var initSnap bool
				s := &themeShift{
					screenShot: screenShot{snap: snap, size: ui.Point{X: w, Y: h}, shot: true},
					stage:      shiftReveal,
					origin:     ui.Point{X: 36, Y: h - 36},
					k:          0.01,
				}
				a.shift = s

				tt := ui.NewTesterWith(func() {
					ui.Box().Style(style.Width(w), style.Height(h), style.Background(darkTheme.Background)).Draw(func(p *ui.Painter, r ui.Rect) {
						if !initSnap {
							initSnap = true
							snap.Draw(p, func(cp *ui.Painter) {
								cp.ImageRegion(bmp, ui.Rect{}, ui.Rect{W: float32(pw), H: float32(ph)}, ui.ImageOptions{})
							})
						}
					}).Children(func() {
						a.shiftCover()
					})
				}, w, h, ui.TesterOptions{})
				b.Cleanup(tt.Close)
				tt.SetScale(scale)
				tt.Frame()

				const frames = 34
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; b.Loop(); i++ {
					s.k = shiftEase(float32((i%frames)+1) / float32(frames))
					if s.repaint != nil {
						s.repaint()
					}
					tt.Frame()
				}
			})
		}
	}
}
