package app

import (
	_ "embed"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

//go:embed testdata/topblur_24tap.kage
var topBlur24TapSource string

func TestTopBlurSwitch(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.openSettings(zh.SettingsTabLook())
	for _, want := range []bool{true, false} {
		scrollInto(h, zh.SettingsTopBlur())
		h.clickSettingControl(zh.SettingsTopBlur())
		if h.a.cfg.TopBlur != want || savedConfig(h).TopBlur != want {
			t.Fatalf("after switching: shown %v, saved %v, want %v", h.a.cfg.TopBlur, savedConfig(h).TopBlur, want)
		}
	}
}

// The blur softens the page under the top edge, but not the bar floating there, whose glass must be painted after it.
func TestTopBlurStaysUnderIsland(t *testing.T) {
	heavyTest(t)
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 9
	h.tt.Resize(900, 420)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Advance(time.Second)
	h.tt.Wheel(ui.Point{X: 600, Y: 300}, 0, 300, false, 0)
	h.tt.Advance(time.Second)
	h.until("sticky header", h.a.shelfStuck)
	// Without its covers the page is too plain to tell whether it was blurred.
	h.until("covers", h.coversLoaded)
	h.tt.Advance(time.Second)
	setForTest(t, &glassShaderOnCPU, true)
	shot := func(on bool) image.Image {
		h.a.cfg.TopBlur = on
		touch()
		h.tt.Frame()
		return h.tt.Image()
	}
	top, ok := h.tt.Find(zh.CommonBackToTop())
	if !ok {
		t.Fatal("no floating bar")
	}
	icon := image.Rect(int(top.X)+8, int(top.Y)+8, int(top.X+top.W)-8, int(top.Y+top.H)-8)
	page := image.Rect(int(top.X+top.W)+20, 0, 740, 40)
	below := image.Rect(sideRoom, topBlurH, 900, 420)
	off, on := shot(false), shot(true)
	if a, b := steepest(off, page), steepest(on, page); a < 20 || b > a/2 {
		t.Errorf("steepest step in the page under the top edge: %d without the blur, %d with it; want it at least halved", a, b)
	}
	if a, b := steepest(off, icon), steepest(on, icon); b < a*3/4 {
		t.Errorf("steepest step in the floating bar's icon: %d without the blur, %d with it; the bar must stay sharp", a, b)
	}
	if n := differing(off, on, below); n > 0 {
		t.Errorf("%d pixels changed below the blur", n)
	}
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true, ReduceTransparency: true})
	if n := differing(shot(false), shot(true), off.Bounds()); n > 0 {
		t.Errorf("with reduced transparency the blur changed %d pixels, want none", n)
	}
	h.a.shelfScrollTop()
	h.tt.Advance(time.Second)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	if n := differing(shot(false), shot(true), off.Bounds()); n > 0 {
		t.Errorf("at the top of the page the blur changed %d pixels, want none", n)
	}
}

// TestTopBlurShaderParity compares the 12-tap precomputed topblur.kage against the previous 24-tap reference shader
// on the exact same scrolled library frame, verifying bounded pixel error and reporting where differences peak.
func TestTopBlurShaderParity(t *testing.T) {
	heavyTest(t)
	oldShader := shader.MustCompile(topBlur24TapSource)
	oldValues := oldShader.NewValues().
		Float(oldShader.Uniform("Reach"), topBlurH).
		Float(oldShader.Uniform("Wide"), topBlurWide)

	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 9
	h.tt.Resize(900, 420)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	h.tt.Advance(time.Second)
	h.tt.Wheel(ui.Point{X: 600, Y: 300}, 0, 300, false, 0)
	h.tt.Advance(time.Second)
	h.until("sticky header", h.a.shelfStuck)
	h.until("covers", h.coversLoaded)
	h.tt.Advance(time.Second)
	setForTest(t, &glassShaderOnCPU, true)

	newShader, newValues := topBlurShader, topBlurValues
	render := func(s *shader.Shader, v *shader.Values) image.Image {
		topBlurShader, topBlurValues = s, v
		t.Cleanup(func() {
			topBlurShader, topBlurValues = newShader, newValues
		})
		// Toggle TopBlur off and back on so list-scrim-blur remounts and records the selected shader.
		h.a.cfg.TopBlur = false
		touch()
		h.tt.Frame()
		h.a.cfg.TopBlur = true
		touch()
		h.tt.Frame()
		return h.tt.Image()
	}

	strip := image.Rect(sideRoom, 0, 900, topBlurH)
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		h.tt.SetDark(tc.dark)
		h.tt.Frame()
		got := render(newShader, newValues)
		want := render(oldShader, oldValues)

		var (
			maxDiff    int
			maxX, maxY int
			sumDiff    int64
			channels   int64
			rowMax     = make([]int, strip.Dy())
			rowSum     = make([]int64, strip.Dy())
		)
		for y := strip.Min.Y; y < strip.Max.Y; y++ {
			ry := y - strip.Min.Y
			for x := strip.Min.X; x < strip.Max.X; x++ {
				r1, g1, b1, _ := got.At(x, y).RGBA()
				r2, g2, b2, _ := want.At(x, y).RGBA()
				for _, d := range [3]int{
					absDiff8(r1, r2),
					absDiff8(g1, g2),
					absDiff8(b1, b2),
				} {
					sumDiff += int64(d)
					channels++
					rowSum[ry] += int64(d)
					if d > rowMax[ry] {
						rowMax[ry] = d
					}
					if d > maxDiff {
						maxDiff = d
						maxX, maxY = x, y
					}
				}
			}
		}
		meanDiff := float64(sumDiff) / float64(channels)
		bandMean := func(y0, y1 int) (mean float64, peak int) {
			var s int64
			for y := y0; y < y1 && y < len(rowSum); y++ {
				s += rowSum[y]
				if rowMax[y] > peak {
					peak = rowMax[y]
				}
			}
			return float64(s) / float64((y1-y0)*strip.Dx()*3), peak
		}
		topMean, topPeak := bandMean(0, 24)
		midMean, midPeak := bandMean(24, 48)
		botMean, botPeak := bandMean(48, strip.Dy())
		t.Logf("%s: maxDiff=%d/255 at (%d,%d), meanDiff=%.3f/255 | y[0..24): mean=%.3f max=%d | y[24..48): mean=%.3f max=%d | y[48..%d): mean=%.3f max=%d",
			tc.name, maxDiff, maxX, maxY, meanDiff, topMean, topPeak, midMean, midPeak, strip.Dy(), botMean, botPeak)

		if maxDiff == 0 {
			t.Errorf("%s: 12-tap and 24-tap outputs were bit-identical; shader swap did not take effect", tc.name)
		}
		if maxDiff > 6 {
			t.Errorf("%s: max per-channel diff = %d/255 at (%d,%d), want <= 6", tc.name, maxDiff, maxX, maxY)
		}
		if meanDiff > 0.5 {
			t.Errorf("%s: mean per-channel diff = %.3f/255, want <= 0.5", tc.name, meanDiff)
		}
	}
}

func absDiff8(a, b uint32) int {
	a8, b8 := int(a>>8), int(b>>8)
	if a8 > b8 {
		return a8 - b8
	}
	return b8 - a8
}

// steepest returns the largest difference in green between horizontal neighbors in r.
func steepest(m image.Image, r image.Rectangle) int {
	most := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X + 1; x < r.Max.X; x++ {
			_, a, _, _ := m.At(x-1, y).RGBA()
			_, b, _, _ := m.At(x, y).RGBA()
			most = max(most, int(max(a, b)-min(a, b))>>8)
		}
	}
	return most
}

func differing(a, b image.Image, r image.Rectangle) (n int) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				n++
			}
		}
	}
	return n
}

// SUKIMI_TOPBLUR_SHOTS names a directory to save the library's top edge into, scrolled under the floating bar, with the blur off and on.
func TestTopBlurShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_TOPBLUR_SHOTS")
	if dir == "" {
		t.Skip("set SUKIMI_TOPBLUR_SHOTS to export the top edge screenshots")
	}
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 60
	if err := useDemoData(h.fake, os.Getenv("SUKIMI_DEMO_DATA")); err != nil {
		t.Log("using generated covers:", err)
	}
	h.tt.SetScale(2)
	h.tt.Resize(1180, 640)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) > 0 })
	pump := func(n int) {
		for range n {
			h.drain("pump", func() bool { return true })
			h.tt.Advance(100 * time.Millisecond)
			time.Sleep(20 * time.Millisecond)
		}
	}
	pump(20)
	h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 262, false, 0)
	pump(20)
	h.tt.MoveTo(ui.Point{X: 40, Y: 630})
	h.until("sticky header", h.a.shelfStuck)
	for _, dark := range []bool{false, true} {
		h.tt.SetDark(dark)
		for _, on := range []bool{false, true} {
			h.a.cfg.TopBlur = on
			touch()
			setForTest(t, &glassShaderOnCPU, true)
			pump(6)
			name := map[bool]string{false: "light", true: "dark"}[dark] + map[bool]string{false: "-off", true: "-on"}[on]
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, h.tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
			setForTest(t, &glassShaderOnCPU, false)
		}
	}
}
