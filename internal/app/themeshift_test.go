package app

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// shiftHarness opens Library with motion enabled and simulates the real window reporting a theme change asynchronously on the next frame.
func shiftHarness(t *testing.T) (h *harness, sources *[]mygo.ThemeSource, arrive func()) {
	h = newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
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
