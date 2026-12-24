package app

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func syntheticCoverZoomBitmap(w, h int) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8(48 + (x*140)/max(1, w))
			g := uint8(72 + (y*120)/max(1, h))
			b := uint8(136 + ((x+y)*70)/max(1, w+h))
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return ui.NewBitmap(img)
}

func newCoverZoomTester(t *testing.T, dark bool, prefs ui.Preferences, notice string, pageBg *style.Color) (*ui.Tester, *detail, *ui.Theme) {
	t.Helper()
	if prefs.TextScale == 0 {
		prefs.TextScale = 1
	}
	th := lightTheme
	if dark {
		th = darkTheme
	}
	bmp := syntheticCoverZoomBitmap(300, 400)
	a := &app{cfg: &config{}, nsfwRevealed: true}
	var coverNotice actionMessage
	if notice != "" {
		coverNotice = func(locales.Messages) string { return notice }
	}
	d := &detail{
		m:           &manga{id: 1, title: "虚构作品 1", image: bmp},
		title:       "虚构作品 1",
		zoom:        true,
		full:        bmp,
		coverNotice: coverNotice,
	}
	bgAttr := style.Background(style.Palette.Background)
	if pageBg != nil {
		bgAttr = style.Background(*pageBg)
	}
	const winW, winH = 960, 720
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(th)
		boxSize := ui.NewSignal(ui.Size{Width: winW, Height: winH})
		ui.Box().Style(
			style.Width(winW), style.Height(winH),
			bgAttr,
		).Children(func() {
			a.coverZoom(d, boxSize)
		})
	}, winW, winH, ui.TesterOptions{Dark: dark, Preferences: prefs})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	return tt, d, th
}

func coverZoomButtonLabels() []string {
	return []string{
		zh.DetailSaveImage(),
		zh.DetailCopyImage(),
		zh.DetailCloseEsc(),
	}
}

func findCoverZoomButtons(t *testing.T, tt *ui.Tester) map[string]ui.Rect {
	t.Helper()
	out := make(map[string]ui.Rect, 3)
	for _, label := range coverZoomButtonLabels() {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("could not find coverZoom button %q", label)
		}
		out[label] = r
	}
	return out
}

func rgbaToStyleColor(c color.RGBA) style.Color {
	return style.RGB(c.R, c.G, c.B)
}

// buttonPeakContrast samples the button's interior background (inset corners) and finds the
// highest WCAG contrast ratio achieved by any interior foreground pixel against that background.
func buttonPeakContrast(img *image.RGBA) (bg color.RGBA, peak color.RGBA, ratio float64) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	// Sample safe interior background points away from rounded corners and centered text/icon.
	insetX := max(2, w/6)
	insetY := max(2, h/6)
	samples := []image.Point{
		{insetX, insetY},
		{w - 1 - insetX, insetY},
		{insetX, h - 1 - insetY},
		{w - 1 - insetX, h - 1 - insetY},
	}
	var sumR, sumG, sumB int
	for _, pt := range samples {
		c := img.RGBAAt(pt.X, pt.Y)
		sumR += int(c.R)
		sumG += int(c.G)
		sumB += int(c.B)
	}
	bg = color.RGBA{
		R: uint8(sumR / len(samples)),
		G: uint8(sumG / len(samples)),
		B: uint8(sumB / len(samples)),
		A: 255,
	}
	bgStyle := rgbaToStyleColor(bg)
	// Scan interior (excluding 2px perimeter where borders/anti-aliased rims sit) for foreground strokes.
	margin := 2
	for y := margin; y < h-margin; y++ {
		for x := margin; x < w-margin; x++ {
			c := img.RGBAAt(x, y)
			if c.A < 200 {
				continue
			}
			r := contrastRatio(rgbaToStyleColor(c), bgStyle)
			if r > ratio {
				ratio = r
				peak = c
			}
		}
	}
	return bg, peak, ratio
}

func TestCoverZoomRegularGlassButtonsUseLightInkOnDarkScrim(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	darkPage := style.RGB(24, 24, 24)
	cases := []struct {
		name           string
		dark           bool
		pageBg         *style.Color
		mustInvertLite bool
	}{
		{name: "light-theme/dark-backdrop", dark: false, pageBg: &darkPage, mustInvertLite: true},
		{name: "light-theme/light-backdrop", dark: false},
		{name: "dark-theme/dark-backdrop", dark: true, mustInvertLite: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tt, _, _ := newCoverZoomTester(t, tc.dark, ui.Preferences{}, "", tc.pageBg)
			rects := findCoverZoomButtons(t, tt)
			clips := make([]ui.Rect, 0, len(rects))
			for _, r := range rects {
				clips = append(clips, padClip(r, 2))
			}
			sampleGlassClips(t, clips...)
			frame := tt.Image()
			for _, label := range coverZoomButtonLabels() {
				r := rects[label]
				crop := cropImageDIP(frame, 960, r.X, r.Y, r.W, r.H)
				bg, peak, ratio := buttonPeakContrast(crop)
				if ratio < 4.5 {
					t.Errorf("%s (%s): foreground contrast %.2f < 4.5 (bg=%v, peak=%v)", tc.name, label, ratio, bg, peak)
				}
				bgLuma := 0.2126*float64(bg.R) + 0.7152*float64(bg.G) + 0.0722*float64(bg.B)
				peakLuma := 0.2126*float64(peak.R) + 0.7152*float64(peak.G) + 0.0722*float64(peak.B)
				if tc.mustInvertLite && peakLuma < 180 {
					t.Errorf("%s (%s): expected bright inverted ink over dark scrim, got bg=%v (luma=%.1f), peak=%v (luma=%.1f)", tc.name, label, bg, bgLuma, peak, peakLuma)
				}
			}
		})
	}
}

func TestCoverZoomButtonsAcrossMaterialsAndAccessibility(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	modes := []struct {
		name      string
		material  glassStyle
		prefs     ui.Preferences
		wantSolid bool
		wantHC    bool
	}{
		{name: "regular", material: glassRegular},
		{name: "frost", material: glassFrost},
		{name: "solid", material: glassSolid},
		{name: "reduce-transparency", material: glassRegular, prefs: ui.Preferences{ReduceTransparency: true}, wantSolid: true},
		{name: "high-contrast", material: glassRegular, prefs: ui.Preferences{HighContrast: true}, wantHC: true},
		{name: "high-contrast-reduce-transparency", material: glassRegular, prefs: ui.Preferences{HighContrast: true, ReduceTransparency: true}, wantSolid: true, wantHC: true},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			useGlassStyle(t, mode.material)
			for _, dark := range []bool{false, true} {
				themeName := map[bool]string{false: "light-theme", true: "dark-theme"}[dark]
				t.Run(themeName, func(t *testing.T) {
					tt, _, _ := newCoverZoomTester(t, dark, mode.prefs, "", nil)
					rects := findCoverZoomButtons(t, tt)
					clips := make([]ui.Rect, 0, len(rects))
					for _, r := range rects {
						clips = append(clips, padClip(r, 2))
					}
					sampleGlassClips(t, clips...)
					frame := tt.Image()

					// The scrim is dark in both themes, and so are the controls on it.
					wantSolidFill := solidSurfaceColor(darkTheme, true, style.Transparent, 0)
					wantSolidRGBA := color.RGBA{R: wantSolidFill.R, G: wantSolidFill.G, B: wantSolidFill.B, A: 255}

					for _, label := range coverZoomButtonLabels() {
						r := rects[label]
						crop := cropImageDIP(frame, 960, r.X, r.Y, r.W, r.H)
						bg, peak, ratio := buttonPeakContrast(crop)
						if ratio < 4.5 {
							t.Errorf("%s/%s (%s): contrast %.2f < 4.5 (bg=%v, peak=%v)", mode.name, themeName, label, ratio, bg, peak)
						}
						if mode.wantSolid {
							if gap := colorGap(bg, wantSolidRGBA); gap > 4 {
								t.Errorf("%s/%s (%s): solid fallback surface %v differs from solidSurfaceColor %v (gap=%d)", mode.name, themeName, label, bg, wantSolidRGBA, gap)
							}
						}
						if mode.wantHC && mode.wantSolid {
							// High-contrast solid buttons must draw the 1px theme border along the top/bottom straight edge.
							midX := crop.Bounds().Dx() / 2
							edge := crop.RGBAAt(midX, 0)
							if colorGap(edge, bg) < 6 {
								t.Errorf("%s/%s (%s): expected high-contrast border distinct from fill (edge=%v, bg=%v)", mode.name, themeName, label, edge, bg)
							}
						}
					}
				})
			}
		})
	}
}

func TestCoverZoomNoticeAndInteractions(t *testing.T) {
	useGlassStyle(t, glassRegular)
	const noticeText = "已复制虚构封面"
	tt, d, _ := newCoverZoomTester(t, false, ui.Preferences{ReduceMotion: true, ReduceTransparency: true}, noticeText, nil)

	// 1. coverNotice must stay bright white over the 72% dark scrim in light theme.
	nr, ok := tt.Find(noticeText)
	if !ok {
		t.Fatalf("could not find coverNotice %q", noticeText)
	}
	noticeCrop := cropDIP(tt, 960, nr.X, nr.Y, nr.W, nr.H)
	var maxLuma float64
	for i := 0; i < len(noticeCrop.Pix); i += 4 {
		if noticeCrop.Pix[i+3] < 200 {
			continue
		}
		luma := 0.2126*float64(noticeCrop.Pix[i]) + 0.7152*float64(noticeCrop.Pix[i+1]) + 0.0722*float64(noticeCrop.Pix[i+2])
		if luma > maxLuma {
			maxLuma = luma
		}
	}
	if maxLuma < 200 {
		t.Errorf("coverNotice in light theme is not bright white on dark scrim: max luma %.1f", maxLuma)
	}

	// 2. Close button must keep its full barBtn x barBtn hit area.
	rects := findCoverZoomButtons(t, tt)
	closeRect := rects[zh.DetailCloseEsc()]
	if math.Abs(float64(closeRect.W-barBtn)) > 0.5 || math.Abs(float64(closeRect.H-barBtn)) > 0.5 {
		t.Errorf("close button hit area = %.1fx%.1f, want %.1fx%.1f", closeRect.W, closeRect.H, float64(barBtn), float64(barBtn))
	}

	// 3. Hovering a regular-glass coverZoom button should change its rendered surface via liquidTouch.
	saveRect := rects[zh.DetailSaveImage()]
	restCrop := cropDIP(tt, 960, saveRect.X, saveRect.Y, saveRect.W, saveRect.H)
	restBg, _, _ := buttonPeakContrast(restCrop)
	tt.MoveTo(ui.Point{X: saveRect.X + saveRect.W/2, Y: saveRect.Y + saveRect.H/2})
	tt.Frame()
	hovCrop := cropDIP(tt, 960, saveRect.X, saveRect.Y, saveRect.W, saveRect.H)
	hovBg, _, _ := buttonPeakContrast(hovCrop)
	if colorGap(restBg, hovBg) < 2 {
		t.Errorf("hovering coverZoom button did not produce liquidTouch feedback (rest=%v, hover=%v)", restBg, hovBg)
	}

	// 4. Clicking the close button must close coverZoom.
	tt.ClickAt(ui.Point{X: closeRect.X + closeRect.W/2, Y: closeRect.Y + closeRect.H/2})
	tt.Frame()
	if d.zoom {
		t.Error("clicking coverZoom close button did not close the dialog")
	}
}
