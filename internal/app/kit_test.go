package app

import (
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Pixel contrast checks use the same 256 sRGB channel values across every frame.
var linearChannel = func() (values [256]float64) {
	for v := range values {
		f := float64(v) / 255
		if f <= 0.03928 {
			values[v] = f / 12.92
		} else {
			values[v] = math.Pow((f+0.055)/1.055, 2.4)
		}
	}
	return values
}()

func relLuminance(c s.Color) float64 {
	// The conversions round each product, so no compiler fuses a multiply-add here but not in luminance.
	return float64(0.2126*linearChannel[c.R]) + float64(0.7152*linearChannel[c.G]) + float64(0.0722*linearChannel[c.B])
}

func contrastRatio(a, b s.Color) float64 {
	la, lb := relLuminance(a), relLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestPixelContrastMatchesDirectCalculation(t *testing.T) {
	for i := range 256 {
		v := uint8(i)
		bg := s.RGB(v, 255-v, v^0x55)
		for _, c := range []s.Color{s.RGB(v, 0, 0), s.RGB(0, v, 0), s.RGB(0, 0, v), bg} {
			if got, want := relLuminance(c), luminance(c); got != want {
				t.Fatalf("luminance of %v: got %v, want %v", c, got, want)
			}
			if got, want := contrastRatio(c, bg), contrast(c, bg); got != want {
				t.Fatalf("contrast of %v on %v: got %v, want %v", c, bg, got, want)
			}
		}
	}
}

func TestKitTokenContrast(t *testing.T) {
	for _, tc := range []struct {
		name string
		th   *ui.Theme
		hc   bool
	}{
		{"light", lightTheme, false},
		{"light-hc", lightTheme, true},
		{"dark", darkTheme, false},
		{"dark-hc", darkTheme, true},
	} {
		tk := kitTokensFor(tc.th, tc.hc)
		if r := contrastRatio(tk.Ink, tk.Canvas); r < 7.0 {
			t.Errorf("%s: Ink vs Canvas contrast %.2f < 7.0", tc.name, r)
		}
		if r := contrastRatio(tk.Ink, tk.Surface); r < 7.0 {
			t.Errorf("%s: Ink vs Surface contrast %.2f < 7.0", tc.name, r)
		}
		if r := contrastRatio(tk.InkSecondary, tk.Surface); r < 4.5 {
			t.Errorf("%s: InkSecondary vs Surface contrast %.2f < 4.5", tc.name, r)
		}
		if r := contrastRatio(tk.InkMuted, tk.Surface); r < 4.5 {
			t.Errorf("%s: InkMuted vs Surface contrast %.2f < 4.5", tc.name, r)
		}
		if tc.hc {
			want := 10.0
			if tc.th.Dark {
				want = 10.9
			}
			if r := contrastRatio(tk.InkMuted, tk.Surface); r < want {
				t.Errorf("%s: high-contrast InkMuted vs Surface %.2f < %.1f", tc.name, r, want)
			}
		}
		if r := contrastRatio(tk.InkOnAccent, tk.Accent); r < 7.0 {
			t.Errorf("%s: InkOnAccent vs Accent contrast %.2f < 7.0", tc.name, r)
		}
		if r := contrastRatio(tk.Danger, tk.Canvas); r < 4.5 {
			t.Errorf("%s: Danger vs Canvas contrast %.2f < 4.5", tc.name, r)
		}
		if r := contrastRatio(tk.Danger, tk.Surface); r < 4.5 {
			t.Errorf("%s: Danger vs Surface contrast %.2f < 4.5", tc.name, r)
		}
	}
}

func TestKitButtonVariantsAndStates(t *testing.T) {
	clicks := 0
	loadingClicks := 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(lightTheme)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(10)).Children(func() {
			kitButton("主操作", kitButtonOpts{Variant: btnPrimary, Size: sizeMD, Icon: iconPlay}).OnClick(func() {
				clicks++
			})
			kitButton("次操作", kitButtonOpts{Variant: btnSecondary, Size: sizeSM}).OnClick(func() {
				clicks++
			})
			kitButton("玻璃操作", kitButtonOpts{Variant: btnGlass, Size: sizeMD, On: true}).OnClick(func() {
				clicks++
			})
			kitButton("危险操作", kitButtonOpts{Variant: btnDanger, Size: sizeSM}).OnClick(func() {
				clicks++
			})
			kitButton("加载中", kitButtonOpts{Variant: btnPrimary, Loading: true}).OnClick(func() {
				loadingClicks++
			})
			kitIconButton("图标按钮", iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM}).OnClick(func() {
				clicks++
			})
		})
	}, float32(480), float32(360))

	for _, label := range []string{"主操作", "次操作", "玻璃操作", "危险操作", "图标按钮"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("Clicking button %q failed: %v", label, err)
		}
	}
	if clicks != 5 {
		t.Fatalf("Expected 5 button clicks, got %d", clicks)
	}
	_ = tt.Click("加载中")
	if loadingClicks != 0 {
		t.Fatalf("Loading button should not trigger click handlers, got %d calls", loadingClicks)
	}
}

func TestKitCheckAndRadioRows(t *testing.T) {
	checked := false
	choice := "a"
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(darkTheme)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(6)).Children(func() {
			kitCheckRow("chk", "自动检查更新", "启动后静默检查", func() bool { return checked }, func() bool { return false }, nil, nil).OnClick(func() {
				checked = !checked
			})
			ui.RadioGroup(func() {
				kitRadioRow("rad-a", &choice, "a", "选项 A", "", false)
				kitRadioRow("rad-b", &choice, "b", "选项 B", "附带说明", false)
			}).Style(s.Gap(2))
		})
	}, float32(420), float32(260))

	if err := tt.Click("自动检查更新"); err != nil {
		t.Fatalf("Clicking kitCheckRow failed: %v", err)
	}
	if !checked {
		t.Fatal("kitCheckRow should become checked when clicked")
	}
	tt.Advance(250 * time.Millisecond)

	if err := tt.Click("选项 B"); err != nil {
		t.Fatalf("Clicking option B in kitRadioRow failed: %v", err)
	}
	if choice != "b" {
		t.Fatalf("Expected selected value b, got %q", choice)
	}
	tt.Advance(250 * time.Millisecond)
}

func TestKitTextInputAndClear(t *testing.T) {
	for _, tc := range []struct {
		locale string
		clear  string
	}{
		{"zh-Hans", "清除"},
		{"en", "Clear"},
	} {
		val := "初始内容"
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(lightTheme)
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
				kitTextInput(&val, kitInputOpts{
					Label:     "Search",
					Icon:      iconSearch,
					Clearable: true,
					Width:     260,
				})
			})
		}, float32(360), float32(100))
		tt.SetLocale(tc.locale)
		tt.Frame()

		if err := tt.Click(tc.clear); err != nil {
			t.Fatalf("locale %s: a nonempty Clearable input should show the %q button: %v", tc.locale, tc.clear, err)
		}
		if val != "" {
			t.Fatalf("locale %s: input should be empty after clicking Clear, got %q", tc.locale, val)
		}
	}
}

func TestKitProgressAndSkeletonShimmer(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(darkTheme)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
			kitProgressBar(0.65, 6)
			kitProgressBar(-1, 6)
			kitSkeleton(180, 20, 8)
		})
	}, float32(320), float32(140))
	tt.Advance(300 * time.Millisecond)

	setKitPrefsOverride(kitPrefsOverride{Active: true, ReduceMotion: true, HighContrast: true})
	tt.Frame()
	if tt.Image().Bounds().Empty() {
		t.Fatal("Expected the frame to render successfully")
	}
}

// colorDelta returns the max per-channel difference between two RGB colors.
func colorDelta(a, b color.RGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return max(abs(int(a.R)-int(b.R)), max(abs(int(a.G)-int(b.G)), abs(int(a.B)-int(b.B))))
}

// pixelLuma returns approximate perceived brightness in [0, 255].
func pixelLuma(c color.RGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

// minLumaInRect returns the darkest pixel luma inside r (for measuring ink on light surfaces).
func minLumaInRect(tt *ui.Tester, r ui.Rect) float64 {
	img := tt.Image()
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(float64(r.X))))
	maxX := min(b.Max.X-1, int(math.Ceil(float64(r.X+r.W))))
	minY := max(b.Min.Y, int(math.Floor(float64(r.Y))))
	maxY := min(b.Max.Y-1, int(math.Ceil(float64(r.Y+r.H))))
	best := 255.0
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			if l := pixelLuma(img.RGBAAt(x, y)); l < best {
				best = l
			}
		}
	}
	return best
}

// topEdgeContrast checks whether the top center edge of r has a distinct border pixel compared to the interior 4px below.
func topEdgeContrast(tt *ui.Tester, r ui.Rect) int {
	img := tt.Image()
	b := img.Bounds()
	cx := int(math.Round(float64(r.X + r.W/2)))
	innerY := min(b.Max.Y-1, int(math.Round(float64(r.Y)))+5)
	inner := img.RGBAAt(cx, innerY)
	best := 0
	for dy := 0; dy <= 2; dy++ {
		y := min(b.Max.Y-1, max(b.Min.Y, int(math.Round(float64(r.Y)))+dy))
		if d := colorDelta(img.RGBAAt(cx, y), inner); d > best {
			best = d
		}
	}
	return best
}

func TestHighContrastSettingsAndControls(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})

	// 1. glassInnerBorder elevates from Hairline to Border in high contrast.
	for _, dark := range []bool{false, true} {
		th := appTheme(dark, false)
		normal := kitTokensFor(th, false)
		hc := kitTokensFor(appTheme(dark, true), true)
		if glassInnerBorder(normal) != normal.Hairline {
			t.Fatalf("dark=%v: expected glassInnerBorder to return Hairline in normal mode", dark)
		}
		if glassInnerBorder(hc) != hc.Border {
			t.Fatalf("dark=%v: expected glassInnerBorder to return Border in high-contrast mode", dark)
		}
	}

	// 2. Settings section note, settingHint, settingsNote use tk.InkMuted in HC mode,
	//    and outer section group draws an unclipped rounded border in HC mode (none in normal mode).
	measureSettings := func(hc bool) (secNoteLuma, hintLuma, noteLuma float64, cornerDelta int) {
		setKitPrefsOverride(kitPrefsOverride{Active: hc, HighContrast: hc})
		var groupEl ui.Element
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(appTheme(false, hc))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(24)).Children(func() {
				settingsColumn(func() {
					groupEl = settingsLiveSection("常规", func() string { return "组说明文字" }, nil, func() {
						settingRow("设置项", "行内提示说明", nil)
						settingsLink("lnk", "链接项", "链接说明", "当前值", func() {})
						settingsNote("空态说明文字")
					})
				})
			})
		}, float32(480), float32(420))
		tt.Frame()
		_ = groupEl

		for _, item := range []struct {
			text string
			out  *float64
		}{
			{"组说明文字", &secNoteLuma},
			{"行内提示说明", &hintLuma},
			{"空态说明文字", &noteLuma},
		} {
			r, ok := tt.Find(item.text)
			if !ok {
				t.Fatalf("hc=%v: could not find %q", hc, item.text)
			}
			*item.out = minLumaInRect(tt, r)
		}

		// Sample along the 45-degree arc of the top-left 20 DIP rounded corner of the settings group.
		// The first row starts right below the section heading/note.
		rowR, ok := tt.Find("设置项")
		if !ok {
			t.Fatalf("hc=%v: could not find settings row", hc)
		}
		// Group left edge is at x=24 (padding 24, settingsColumn margin -16, row padX 16 => text x=24, group x=8).
		groupX := float32(8)
		groupY := rowR.Y - settingsRowPadY
		// Point on the 20 DIP top-left rounded corner arc: (groupX + R*(1 - cos45), groupY + R*(1 - sin45)) ~= (+5.86, +5.86).
		img := tt.Image()
		bg := img.RGBAAt(int(groupX)+24, int(groupY)+10)
		for dy := 4; dy <= 7; dy++ {
			for dx := 4; dx <= 7; dx++ {
				if d := colorDelta(img.RGBAAt(int(groupX)+dx, int(groupY)+dy), bg); d > cornerDelta {
					cornerDelta = d
				}
			}
		}
		return
	}

	normSec, normHint, normNote, normCorner := measureSettings(false)
	hcSec, hcHint, hcNote, hcCorner := measureSettings(true)
	if hcSec >= normSec-10 {
		t.Errorf("settingsLiveSection note should be darker in HC light mode: norm=%.1f hc=%.1f", normSec, hcSec)
	}
	if hcHint >= normHint-10 {
		t.Errorf("settingHint should be darker in HC light mode: norm=%.1f hc=%.1f", normHint, hcHint)
	}
	if hcNote >= normNote-10 {
		t.Errorf("settingsNote should be darker in HC light mode: norm=%.1f hc=%.1f", normNote, hcNote)
	}
	if normCorner > 15 {
		t.Errorf("normal mode settings group corner should not have a border, got delta=%d", normCorner)
	}
	if hcCorner < 40 {
		t.Errorf("high-contrast settings group corner should have a visible unclipped border, got delta=%d", hcCorner)
	}

	// 3. Shared controls: kitIconButton (ghost on & hover), filterChip, tagChip (border & off text), formInput (idle & error).
	type controlMetrics struct {
		ghostOnEdge   int
		ghostIdleEdge int
		ghostHovEdge  int
		filterEdge    int
		tagEdge       int
		tagOffLuma    float64
		inputIdleEdge int
		inputErrEdge  int
		inputHeight   float32
	}
	measureControls := func(hc bool) controlMetrics {
		setKitPrefsOverride(kitPrefsOverride{Active: hc, HighContrast: hc})
		a := &app{}
		textVal := ui.NewSignal("")
		var inpEl ui.Element
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(appTheme(false, hc))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(20), s.Gap(12)).Children(func() {
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					kitIconButton("幽灵选中", iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM, On: true})
					kitIconButton("幽灵未选", iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM, On: false})
					filterChip("筛选标签", chipIs(false), chipOpts{})
					tagChip("tag-off", "隐藏标签", "隐藏标签", true, false)
				})
				a.formInput("服务器地址", "", func() ui.Element {
					inpEl = ui.TextInput(textVal).Key("srv")
					return inpEl
				})
			})
		}, float32(520), float32(260))
		tt.Frame()

		var m controlMetrics
		if r, ok := tt.Find("幽灵选中"); ok {
			m.ghostOnEdge = topEdgeContrast(tt, r)
		} else {
			t.Fatalf("hc=%v: missing 幽灵选中", hc)
		}
		idleR, ok := tt.Find("幽灵未选")
		if !ok {
			t.Fatalf("hc=%v: missing 幽灵未选", hc)
		}
		m.ghostIdleEdge = topEdgeContrast(tt, idleR)
		tt.MoveTo(ui.Point{X: idleR.X + idleR.W/2, Y: idleR.Y + idleR.H/2})
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		m.ghostHovEdge = topEdgeContrast(tt, idleR)
		tt.MoveTo(ui.Point{X: 1, Y: 1})
		tt.Advance(200 * time.Millisecond)
		tt.Frame()

		if r, ok := tt.Find("筛选标签"); ok {
			m.filterEdge = topEdgeContrast(tt, r)
		} else {
			t.Fatalf("hc=%v: missing 筛选标签", hc)
		}
		if r, ok := tt.Find("隐藏标签"); ok {
			m.tagEdge = topEdgeContrast(tt, r)
			m.tagOffLuma = minLumaInRect(tt, r)
		} else {
			t.Fatalf("hc=%v: missing 隐藏标签", hc)
		}

		inpR := inpEl.Bounds()
		if inpR.W <= 0 || inpR.H <= 0 {
			t.Fatalf("hc=%v: invalid formInput bounds %+v", hc, inpR)
		}
		m.inputHeight = inpR.H
		m.inputIdleEdge = topEdgeContrast(tt, inpR)

		// Trigger error state and verify red border applies.
		a.authProblem = locales.Messages.AuthAddressRequired
		a.authEdited = false
		touch()
		tt.Frame()
		m.inputErrEdge = topEdgeContrast(tt, inpR)
		return m
	}

	norm := measureControls(false)
	hc := measureControls(true)

	if norm.ghostOnEdge > 15 || norm.ghostHovEdge > 15 {
		t.Errorf("normal mode ghost icon button should have no border: on=%d hov=%d", norm.ghostOnEdge, norm.ghostHovEdge)
	}
	if hc.ghostOnEdge < 40 {
		t.Errorf("HC ghost selected icon button should have a visible border, got delta=%d", hc.ghostOnEdge)
	}
	if hc.ghostIdleEdge > 15 {
		t.Errorf("HC ghost unselected idle icon button should not have a border, got delta=%d", hc.ghostIdleEdge)
	}
	if hc.ghostHovEdge < 40 {
		t.Errorf("HC ghost unselected hovered icon button should show a border, got delta=%d", hc.ghostHovEdge)
	}
	if norm.filterEdge > 15 || hc.filterEdge < 40 {
		t.Errorf("filterChip border mismatch: norm=%d hc=%d", norm.filterEdge, hc.filterEdge)
	}
	if norm.tagEdge > 15 || hc.tagEdge < 40 {
		t.Errorf("tagChip border mismatch: norm=%d hc=%d", norm.tagEdge, hc.tagEdge)
	}
	if hc.tagOffLuma >= norm.tagOffLuma-10 {
		t.Errorf("tagChip off text should be darker in HC light mode: norm=%.1f hc=%.1f", norm.tagOffLuma, hc.tagOffLuma)
	}
	if math.Abs(float64(hc.inputHeight-48)) > 0.5 || math.Abs(float64(norm.inputHeight-48)) > 0.5 {
		t.Errorf("formInput height must stay 48 DIP: norm=%.1f hc=%.1f", norm.inputHeight, hc.inputHeight)
	}
	if norm.inputIdleEdge > 15 {
		t.Errorf("normal mode idle formInput should have transparent border, got delta=%d", norm.inputIdleEdge)
	}
	if hc.inputIdleEdge < 40 {
		t.Errorf("HC mode idle formInput should have visible tk.Border, got delta=%d", hc.inputIdleEdge)
	}
	if hc.inputErrEdge < 40 || norm.inputErrEdge < 40 {
		t.Errorf("formInput error state should show error border: norm=%d hc=%d", norm.inputErrEdge, hc.inputErrEdge)
	}
}

// maxLumaInRect returns the brightest pixel luma inside r (for measuring ink on dark surfaces).
func maxLumaInRect(tt *ui.Tester, r ui.Rect) float64 {
	img := tt.Image()
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(float64(r.X))))
	maxX := min(b.Max.X-1, int(math.Ceil(float64(r.X+r.W))))
	minY := max(b.Min.Y, int(math.Floor(float64(r.Y))))
	maxY := min(b.Max.Y-1, int(math.Ceil(float64(r.Y+r.H))))
	best := 0.0
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			if l := pixelLuma(img.RGBAAt(x, y)); l > best {
				best = l
			}
		}
	}
	return best
}

// peakInkColorInRect returns the peak text ink RGBA pixel inside r (darkest in light mode, brightest in dark mode).
func peakInkColorInRect(tt *ui.Tester, r ui.Rect, dark bool) color.RGBA {
	img := tt.Image()
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(float64(r.X))))
	maxX := min(b.Max.X-1, int(math.Ceil(float64(r.X+r.W))))
	minY := max(b.Min.Y, int(math.Floor(float64(r.Y))))
	maxY := min(b.Max.Y-1, int(math.Ceil(float64(r.Y+r.H))))
	bestLuma := 256.0
	if dark {
		bestLuma = -1.0
	}
	var best color.RGBA
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			px := img.RGBAAt(x, y)
			l := pixelLuma(px)
			if (dark && l > bestLuma) || (!dark && l < bestLuma) {
				bestLuma = l
				best = px
			}
		}
	}
	return best
}

func TestSettingsHighContrastMutedTextMatchesSettingRow(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})

	// Allow a small per-channel antialiasing tolerance across font sizes / subpixel positions
	// (Palette.TextMuted vs tk.InkMuted differs by ~50 RGB levels in both light and dark modes).
	const maxAAChannelDelta = 4

	for _, dark := range []bool{false, true} {
		// High-contrast mode: mutedTextColor(tk) must resolve to tk.InkMuted, and settingsConfirmRow hint
		// and canvas-level muted text (e.g. About version) must render with the same ink as settingRow hint
		// and a same-font-size tk.InkMuted reference, while meeting contrast targets.
		setKitPrefsOverride(kitPrefsOverride{Active: true, HighContrast: true})
		th := appTheme(dark, true)
		tk := kitTokensFor(th, true)
		if got := mutedTextColor(tk); got != tk.InkMuted {
			t.Errorf("dark=%v: mutedTextColor(tk) = %v, want tk.InkMuted (%v)", dark, got, tk.InkMuted)
		}
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(th)
			cur := kitTokens()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(20), s.Gap(8)).Children(func() {
				ui.Text("REF_CANVAS_BODY_HC").Style(s.FontSize(fontBody), s.TextColor(tk.InkMuted), s.FontFeatures("tnum"), s.SingleLine(true))
				ui.Text("ABOUT_VER_HC").Style(s.FontSize(fontBody), mutedTextStyle(cur), s.FontFeatures("tnum"), s.SingleLine(true))
				settingsColumn(func() {
					settingsSection("常规", "", func() {
						settingRow("标准设置项", "ROW_HINT_HC", nil)
						settingsTile().Children(func() {
							settingsConfirmRow(settingsConfirmOpts{
								Title:        "确认移除",
								Hint:         "CONFIRM_HINT_HC",
								CancelLabel:  "取消",
								ConfirmLabel: "移除",
							})
						})
					})
				})
			})
		}, float32(560), float32(380))
		tt.Frame()

		peakFor := func(label string) color.RGBA {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("dark=%v: could not find %q", dark, label)
			}
			return peakInkColorInRect(tt, r, dark)
		}

		rowInk := peakFor("ROW_HINT_HC")
		confirmInk := peakFor("CONFIRM_HINT_HC")
		canvasRefInk := peakFor("REF_CANVAS_BODY_HC")
		canvasInk := peakFor("ABOUT_VER_HC")

		if d := colorDelta(confirmInk, rowInk); d > maxAAChannelDelta {
			t.Errorf("dark=%v: settingsConfirmRow hint peak RGB %+v != settingRow hint %+v (delta=%d > %d)", dark, confirmInk, rowInk, d, maxAAChannelDelta)
		}
		if d := colorDelta(canvasInk, canvasRefInk); d > maxAAChannelDelta {
			t.Errorf("dark=%v: canvas muted text peak RGB %+v != same-size tk.InkMuted ref %+v (delta=%d > %d)", dark, canvasInk, canvasRefInk, d, maxAAChannelDelta)
		}
		if d := colorDelta(canvasInk, rowInk); d > maxAAChannelDelta {
			t.Errorf("dark=%v: canvas muted text peak RGB %+v != settingRow hint %+v (delta=%d > %d)", dark, canvasInk, rowInk, d, maxAAChannelDelta)
		}

		wantSurface := 10.0
		if dark {
			wantSurface = 10.9
		}
		if r := contrastRatio(tk.InkMuted, tk.Surface); r < wantSurface {
			t.Errorf("dark=%v: tk.InkMuted vs Surface contrast %.2f < %.1f", dark, r, wantSurface)
		}
		if r := contrastRatio(tk.InkMuted, tk.Canvas); r < 4.5 {
			t.Errorf("dark=%v: tk.InkMuted vs Canvas contrast %.2f < 4.5", dark, r)
		}

		// Normal mode: settingsConfirmRow hint must keep Palette.TextMuted (matching settingRow hint).
		setKitPrefsOverride(kitPrefsOverride{})
		normTh := appTheme(dark, false)
		normTk := kitTokensFor(normTh, false)
		if got := mutedTextColor(normTk); got != s.Palette.TextMuted {
			t.Errorf("dark=%v: normal-mode mutedTextColor(tk) = %v, want Palette.TextMuted (%v)", dark, got, s.Palette.TextMuted)
		}
		normTT := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(normTh)
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(20), s.Gap(8)).Children(func() {
				settingsColumn(func() {
					settingsSection("常规", "", func() {
						settingRow("标准设置项", "ROW_HINT_NORM", nil)
						settingsTile().Children(func() {
							settingsConfirmRow(settingsConfirmOpts{
								Title:        "确认移除",
								Hint:         "CONFIRM_HINT_NORM",
								CancelLabel:  "取消",
								ConfirmLabel: "移除",
							})
						})
					})
				})
			})
		}, float32(560), float32(300))
		normTT.Frame()

		normRowRect, ok := normTT.Find("ROW_HINT_NORM")
		if !ok {
			t.Fatalf("dark=%v: could not find ROW_HINT_NORM", dark)
		}
		normConfirmRect, ok := normTT.Find("CONFIRM_HINT_NORM")
		if !ok {
			t.Fatalf("dark=%v: could not find CONFIRM_HINT_NORM", dark)
		}
		normRowInk := peakInkColorInRect(normTT, normRowRect, dark)
		normConfirmInk := peakInkColorInRect(normTT, normConfirmRect, dark)
		if d := colorDelta(normConfirmInk, normRowInk); d > maxAAChannelDelta {
			t.Errorf("dark=%v: normal-mode settingsConfirmRow hint peak RGB %+v != settingRow hint %+v (delta=%d > %d)", dark, normConfirmInk, normRowInk, d, maxAAChannelDelta)
		}
	}
}

func TestNormalModeMutedTextUnchangedAndEmptySectionNoBorder(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})

	// 1. In normal mode (both light and dark), settingsLiveSection note, settingHint, settingsNote,
	//    and tagChip(off) must retain style.Palette.TextMuted (#71717a light / #a1a1aa dark)
	//    rather than switching to tk.InkMuted (#5c5c66 light / #b0b0ba dark).
	for _, dark := range []bool{false, true} {
		setKitPrefsOverride(kitPrefsOverride{})
		th := appTheme(dark, false)
		tk := kitTokensFor(th, false)
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(th)
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(20), s.Gap(8)).Children(func() {
				// Reference texts on canvas / surface / tag chip backgrounds.
				ui.Text("REF_CANVAS_MUTED").Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted))
				ui.Text("REF_CANVAS_INKMUTED").Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
				ui.Column().Style(s.Background(tk.Surface), s.Padding(4)).Children(func() {
					ui.Text("REF_SURF_SMALL_MUTED").Style(s.FontSize(fontSmall), s.TextColor(s.Palette.TextMuted))
					ui.Text("REF_SURF_SMALL_INKMUTED").Style(s.FontSize(fontSmall), s.TextColor(tk.InkMuted))
					ui.Text("REF_SURF_BODY_MUTED").Style(s.FontSize(fontBody), s.TextColor(s.Palette.TextMuted))
					ui.Text("REF_SURF_BODY_INKMUTED").Style(s.FontSize(fontBody), s.TextColor(tk.InkMuted))
				})
				settingsColumn(func() {
					settingsLiveSection("常规", func() string { return "SEC_NOTE_SAMPLE" }, nil, func() {
						settingRow("设置项", "ROW_HINT_SAMPLE", nil)
						settingsNote("EMPTY_NOTE_SAMPLE")
					})
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					tagChip("tag-off-check", "TAG_OFF_SAMPLE", "TAG_OFF_BTN", true, false)
					bg := s.RGBA(128, 128, 128, pickAlpha(th.Dark, 0.14, 0.09))
					ui.Box().Style(s.Height(30), s.Padding(0, 12), s.Radius(15), s.Align(s.Center), s.Background(bg)).Children(func() {
						ui.Text("REF_TAG_MUTED").Style(s.FontSize(fontBody), s.SingleLine(true), s.TextColor(s.Palette.TextMuted))
					})
					ui.Box().Style(s.Height(30), s.Padding(0, 12), s.Radius(15), s.Align(s.Center), s.Background(bg)).Children(func() {
						ui.Text("REF_TAG_INKMUTED").Style(s.FontSize(fontBody), s.SingleLine(true), s.TextColor(tk.InkMuted))
					})
				})
			})
		}, float32(520), float32(520))
		tt.Frame()

		measureInk := func(label string) float64 {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("dark=%v: could not find %q", dark, label)
			}
			if dark {
				return maxLumaInRect(tt, r)
			}
			return minLumaInRect(tt, r)
		}

		assertMatchesMuted := func(name, actual, refMuted, refInkMuted string) {
			got := measureInk(actual)
			want := measureInk(refMuted)
			other := measureInk(refInkMuted)
			if math.Abs(got-want) > 2.0 {
				t.Errorf("dark=%v %s: normal-mode ink luma=%.1f should match Palette.TextMuted (%.1f), not tk.InkMuted (%.1f)", dark, name, got, want, other)
			}
			if math.Abs(got-want) >= math.Abs(got-other) {
				t.Errorf("dark=%v %s: normal-mode ink luma=%.1f is closer to tk.InkMuted (%.1f) than Palette.TextMuted (%.1f)", dark, name, got, other, want)
			}
		}

		assertMatchesMuted("settingsLiveSection note", "SEC_NOTE_SAMPLE", "REF_CANVAS_MUTED", "REF_CANVAS_INKMUTED")
		assertMatchesMuted("settingHint", "ROW_HINT_SAMPLE", "REF_SURF_SMALL_MUTED", "REF_SURF_SMALL_INKMUTED")
		assertMatchesMuted("settingsNote", "EMPTY_NOTE_SAMPLE", "REF_SURF_BODY_MUTED", "REF_SURF_BODY_INKMUTED")
		assertMatchesMuted("tagChip off", "TAG_OFF_SAMPLE", "REF_TAG_MUTED", "REF_TAG_INKMUTED")
	}

	// 2. Empty settingsLiveSection (e.g. non-admin backup autoBackup section) must not draw a 2 DIP bordered box in high contrast.
	setKitPrefsOverride(kitPrefsOverride{Active: true, HighContrast: true})
	var emptySec ui.Element
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(appTheme(false, true))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(24)).Children(func() {
			settingsColumn(func() {
				emptySec = settingsLiveSection("自动备份", func() string { return "仅管理员可修改全局设置" }, nil, func() {})
			})
		})
	}, float32(480), float32(220))
	tt.Frame()

	noteR, ok := tt.Find("仅管理员可修改全局设置")
	if !ok {
		t.Fatal("could not find empty section note")
	}
	secR := emptySec.Bounds()
	// Check the band below the section note (where an empty 2 DIP bordered group would appear).
	img := tt.Image()
	canvas := img.RGBAAt(4, 4)
	startY := int(math.Ceil(float64(noteR.Y+noteR.H))) + 2
	endY := min(img.Bounds().Max.Y-1, int(math.Ceil(float64(secR.Y+secR.H)))+10)
	for y := startY; y <= endY; y++ {
		for x := 24; x < 456; x += 4 {
			if d := colorDelta(img.RGBAAt(x, y), canvas); d > 5 {
				t.Fatalf("empty high-contrast settings section drew unexpected pixel at (%d,%d): delta=%d (possible 2 DIP empty border box)", x, y, d)
			}
		}
	}
}

func TestKitPrefsPreviewHighContrast(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})

	// Verify main window theme watcher & themeScope react to kitPrefsPreview.HighContrast.
	var themeNow *ui.Theme
	var tokenHC bool
	tt := ui.NewTester(func() {
		c := ui.Current()
		type palette struct {
			highContrast bool
			glass        int
		}
		ui.Watch(live(func() palette {
			_ = c.Preferences()
			return palette{kitPrefs().HighContrast, glassRev}
		}), func(p, _ palette) {
			light, dark := *appTheme(false, p.highContrast), *appTheme(true, p.highContrast)
			c.SetThemes(&light, &dark)
		})
		themeScope(func() {
			themeNow = ui.Untrack(c.Theme)
			tokenHC = kitTokens().HighContrast
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
		})
	}, float32(320), float32(200))
	tt.Frame()

	if tokenHC || themeNow.Border != appTheme(false, false).Border {
		t.Fatalf("expected normal theme initially: tokenHC=%v border=%v", tokenHC, themeNow.Border)
	}

	// Enabling kitPrefsPreview.HighContrast updates both window theme and kitTokens().HighContrast.
	setKitPrefsOverride(kitPrefsOverride{Active: true, HighContrast: true})
	tt.Frame()
	if !tokenHC {
		t.Fatal("expected kitTokens().HighContrast to become true under kitPrefsPreview")
	}
	if themeNow.Border != appTheme(false, true).Border {
		t.Fatalf("expected main window theme to switch to high-contrast palette: got=%v want=%v", themeNow.Border, appTheme(false, true).Border)
	}

	// Clearing the override restores normal theme and tokens.
	setKitPrefsOverride(kitPrefsOverride{})
	tt.Frame()
	if tokenHC || themeNow.Border != appTheme(false, false).Border {
		t.Fatalf("expected normal theme after clearing override: tokenHC=%v border=%v", tokenHC, themeNow.Border)
	}

	// OS preference changes still work as well.
	setPrefs(tt, ui.Preferences{HighContrast: true, TextScale: 1})
	if !tokenHC || themeNow.Border != appTheme(false, true).Border {
		t.Fatalf("expected OS HighContrast preference to update theme and tokens: tokenHC=%v", tokenHC)
	}

	// Verify menuBarView theme reacts to kitPrefsPreview.HighContrast.
	setKitPrefsOverride(kitPrefsOverride{})
	a := &app{}
	var mbTheme *ui.Theme
	mbTT := ui.NewTester(func() {
		a.menuBarView(func() {})
		ui.Watch(func() *ui.Theme { return ui.Current().Theme() }, func(th, _ *ui.Theme) {
			mbTheme = th
		})
	}, float32(340), float32(320))
	mbTT.Frame()
	if mbTheme == nil || mbTheme.Border != appTheme(false, false).Border {
		t.Fatalf("expected normal menubar theme initially, got %+v", mbTheme)
	}
	setKitPrefsOverride(kitPrefsOverride{Active: true, HighContrast: true})
	mbTT.Frame()
	if mbTheme.Border != appTheme(false, true).Border {
		t.Fatalf("expected menubar theme to update under kitPrefsPreview.HighContrast: got=%v want=%v", mbTheme.Border, appTheme(false, true).Border)
	}
	setKitPrefsOverride(kitPrefsOverride{})
	mbTT.Frame()
}

func TestHighContrastShelvesAndEditor(t *testing.T) {
	heavyTest(t)
	defer setKitPrefsOverride(kitPrefsOverride{})

	w := manageShelves(t)
	w.tt.Resize(1100, 1400)
	w.settle()

	type metrics struct {
		plainSubLuma    float64
		deleteHintLuma  float64
		iconIdleEdge    int
		iconHoverEdge   int
		editorIconEdge  int
		starterEdge     int
		starterSubLuma  float64
		wordValueEdge   int
		wordFieldIdle   int
		wordFieldHover  int
		footerNoteLuma  float64
		previewMoreEdge int
	}

	measure := func(hc bool) metrics {
		setKitPrefsOverride(kitPrefsOverride{Active: hc, HighContrast: hc})
		touch()
		w.settle()

		var m metrics
		// 1. shelfPlainRow subtitle ("周更" count note).
		noteText := zh.SettingsCategoryCount(0)
		if r, ok := w.tt.Find(noteText); ok {
			m.plainSubLuma = minLumaInRect(w.tt, r)
		} else {
			t.Fatalf("hc=%v: missing shelfPlainRow subtitle %q", hc, noteText)
		}

		// 2. shelfDeleteRow hint.
		w.click(zh.SettingsDeleteCategory("周更"))
		w.settle()
		if r, ok := w.tt.Find(zh.ShelfDeleteHint()); ok {
			m.deleteHintLuma = minLumaInRect(w.tt, r)
		} else {
			t.Fatalf("hc=%v: missing shelfDeleteRow hint %q", hc, zh.ShelfDeleteHint())
		}
		w.click(zh.CommonCancel())
		w.settle()

		// 3. shelfIconPicker idle vs hover on an unselected icon.
		w.click(zh.ShelfEdit("周更"))
		w.settle()
		gemLabel := zh.ShelfIconName("gem")
		gemR, ok := w.tt.Find(gemLabel)
		if !ok {
			t.Fatalf("hc=%v: missing icon picker button %q", hc, gemLabel)
		}
		m.iconIdleEdge = topEdgeContrast(w.tt, gemR)
		w.tt.MoveTo(ui.Point{X: gemR.X + gemR.W/2, Y: gemR.Y + gemR.H/2})
		w.tt.Advance(200 * time.Millisecond)
		w.tt.Frame()
		m.iconHoverEdge = topEdgeContrast(w.tt, gemR)
		w.tt.MoveTo(ui.Point{X: 1, Y: 1})
		w.tt.Advance(200 * time.Millisecond)
		w.tt.Frame()
		w.click(zh.CommonCancel())
		w.settle()

		// 4. Open new smart shelf editor: shelfEditorName icon button, shelfStarterRow button + subtitle.
		act(w.a.openNewSmartShelf)()
		w.settle()
		if r, ok := w.tt.Find(zh.ShelfIconChange()); ok {
			m.editorIconEdge = topEdgeContrast(w.tt, r)
		} else {
			t.Fatalf("hc=%v: missing shelf-icon button %q", hc, zh.ShelfIconChange())
		}
		starters := w.a.shelfStarters()
		if len(starters) == 0 {
			t.Fatalf("hc=%v: expected at least one starter", hc)
		}
		st := starters[0]
		stName := zh.ShelfRuleStarter(st.kind)
		if r, ok := w.tt.Find(stName); ok {
			// Find the outer starter button by accessibility name.
			if node, ok := w.tt.AccessNamed(stName); ok {
				m.starterEdge = topEdgeContrast(w.tt, node.Bounds)
			} else {
				m.starterEdge = topEdgeContrast(w.tt, r)
			}
		} else {
			t.Fatalf("hc=%v: missing starter %q", hc, stName)
		}
		var parts []string
		for _, r := range st.rules {
			parts = append(parts, w.a.shelfRuleText(zh, newShelfRuleRow(0, r)))
		}
		starterSub := strings.Join(parts, " · ")
		if r, ok := w.tt.Find(starterSub); ok {
			m.starterSubLuma = minLumaInRect(w.tt, r)
		} else {
			t.Fatalf("hc=%v: missing starter subtitle %q", hc, starterSub)
		}

		// 5. Pick starter to reveal rule words, add an unfinished rule for footer muted note,
		//    and populate synthetic preview covers so shelf-preview-more renders.
		w.click(stName)
		w.settle()
		act(func() {
			e := w.a.shelfEditor
			// Add an unfinished category rule (has shelfWordField + shelfWordValue, and triggers ShelfRulesUnfinished() in footer).
			e.addRule(defaultShelfRule(shelves.FieldCategory))
			covers := make([]*manga, shelfPreviewRow+4)
			for i := range covers {
				covers[i] = &manga{id: 9000 + i, title: "Sample"}
			}
			e.preview.stop()
			e.preview.key = w.a.shelfPreviewKey(e)
			e.preview.known = true
			e.preview.count = len(covers)
			e.preview.covers = covers
			e.preview.open = true
		})()
		w.tt.Resize(960, 1400) // Too narrow for the pane, so the covers stop after one row.
		w.settle()

		// shelfWordValue ("选择" unfinished value word).
		if node, ok := w.tt.AccessNamed(zh.SettingsPickerAria(zh.ShelfRulePart("value"), zh.ShelfRuleChoose())); ok {
			m.wordValueEdge = topEdgeContrast(w.tt, node.Bounds)
		} else {
			t.Fatalf("hc=%v: missing shelfWordValue button", hc)
		}

		// shelfWordField ("分类" field word): idle vs hover.
		fieldNode, ok := w.tt.AccessNamed(zh.SettingsPickerAria(zh.ShelfRulePart("field"), zh.ShelfRuleField(shelves.FieldCategory)))
		if !ok {
			t.Fatalf("hc=%v: missing shelfWordField button", hc)
		}
		m.wordFieldIdle = topEdgeContrast(w.tt, fieldNode.Bounds)
		w.tt.MoveTo(ui.Point{X: fieldNode.Bounds.X + fieldNode.Bounds.W/2, Y: fieldNode.Bounds.Y + fieldNode.Bounds.H/2})
		w.tt.Advance(200 * time.Millisecond)
		w.tt.Frame()
		m.wordFieldHover = topEdgeContrast(w.tt, fieldNode.Bounds)
		w.tt.MoveTo(ui.Point{X: 1, Y: 1})
		w.tt.Advance(200 * time.Millisecond)
		w.tt.Frame()

		// shelfEditorFooter muted note.
		if r, ok := w.tt.Find(zh.ShelfRulesUnfinished()); ok {
			m.footerNoteLuma = minLumaInRect(w.tt, r)
		} else {
			t.Fatalf("hc=%v: missing footer note %q", hc, zh.ShelfRulesUnfinished())
		}

		// shelf-preview-more button.
		_, moreCount := w.a.shelfEditor.preview.shown()
		if node, ok := w.tt.AccessNamed(zh.ShelfPreviewMoreAria(moreCount)); ok {
			m.previewMoreEdge = topEdgeContrast(w.tt, node.Bounds)
		} else {
			t.Fatalf("hc=%v: missing shelf-preview-more button (more=%d)", hc, moreCount)
		}

		// Close editor cleanly for next pass.
		act(func() { w.a.shelfEditor = nil })()
		w.tt.Resize(1100, 1400)
		w.settle()
		return m
	}

	norm := measure(false)
	hc := measure(true)

	// 4 muted text call sites: darker in light HC mode.
	if hc.plainSubLuma >= norm.plainSubLuma-10 {
		t.Errorf("shelfPlainRow subtitle should be darker in HC light mode: norm=%.1f hc=%.1f", norm.plainSubLuma, hc.plainSubLuma)
	}
	if hc.deleteHintLuma >= norm.deleteHintLuma-10 {
		t.Errorf("shelfDeleteRow hint should be darker in HC light mode: norm=%.1f hc=%.1f", norm.deleteHintLuma, hc.deleteHintLuma)
	}
	if hc.starterSubLuma >= norm.starterSubLuma-10 {
		t.Errorf("shelfStarterRow subtitle should be darker in HC light mode: norm=%.1f hc=%.1f", norm.starterSubLuma, hc.starterSubLuma)
	}
	if hc.footerNoteLuma >= norm.footerNoteLuma-10 {
		t.Errorf("shelfEditorFooter note should be darker in HC light mode: norm=%.1f hc=%.1f", norm.footerNoteLuma, hc.footerNoteLuma)
	}

	// 5 custom ButtonBase controls: no border in normal mode, visible 1px border in HC mode.
	if norm.iconHoverEdge > 15 || hc.iconIdleEdge > 15 || hc.iconHoverEdge < 40 {
		t.Errorf("shelfIconPicker border mismatch: normHover=%d hcIdle=%d hcHover=%d", norm.iconHoverEdge, hc.iconIdleEdge, hc.iconHoverEdge)
	}
	if norm.editorIconEdge > 15 || hc.editorIconEdge < 40 {
		t.Errorf("shelfEditorName icon button border mismatch: norm=%d hc=%d", norm.editorIconEdge, hc.editorIconEdge)
	}
	if norm.starterEdge > 15 || hc.starterEdge < 40 {
		t.Errorf("shelfStarterRow button border mismatch: norm=%d hc=%d", norm.starterEdge, hc.starterEdge)
	}
	if norm.wordValueEdge > 15 || hc.wordValueEdge < 40 {
		t.Errorf("shelfWordValue button border mismatch: norm=%d hc=%d", norm.wordValueEdge, hc.wordValueEdge)
	}
	if norm.wordFieldHover > 15 || hc.wordFieldIdle > 15 || hc.wordFieldHover < 40 {
		t.Errorf("shelfWordField border mismatch: normHover=%d hcIdle=%d hcHover=%d", norm.wordFieldHover, hc.wordFieldIdle, hc.wordFieldHover)
	}
	if norm.previewMoreEdge > 15 || hc.previewMoreEdge < 40 {
		t.Errorf("shelf-preview-more button border mismatch: norm=%d hc=%d", norm.previewMoreEdge, hc.previewMoreEdge)
	}
}

// edgeContrast samples along one side of r (side: "top", "bottom", "left", "right")
// and returns the max RGB channel delta compared against an interior pixel 5 DIP inward.
func edgeContrast(tt *ui.Tester, r ui.Rect, side string) int {
	img := tt.Image()
	b := img.Bounds()
	clampX := func(x int) int { return min(b.Max.X-1, max(b.Min.X, x)) }
	clampY := func(y int) int { return min(b.Max.Y-1, max(b.Min.Y, y)) }
	cx := clampX(int(math.Round(float64(r.X + r.W/2))))
	cy := clampY(int(math.Round(float64(r.Y + r.H/2))))
	best := 0
	switch side {
	case "top":
		y0 := int(math.Round(float64(r.Y)))
		inner := img.RGBAAt(cx, clampY(y0+5))
		for dy := 0; dy <= 2; dy++ {
			if d := colorDelta(img.RGBAAt(cx, clampY(y0+dy)), inner); d > best {
				best = d
			}
		}
	case "bottom":
		y1 := int(math.Round(float64(r.Y+r.H))) - 1
		inner := img.RGBAAt(cx, clampY(y1-5))
		for dy := 0; dy <= 2; dy++ {
			if d := colorDelta(img.RGBAAt(cx, clampY(y1-dy)), inner); d > best {
				best = d
			}
		}
	case "left":
		x0 := int(math.Round(float64(r.X)))
		inner := img.RGBAAt(clampX(x0+5), cy)
		for dx := 0; dx <= 2; dx++ {
			if d := colorDelta(img.RGBAAt(clampX(x0+dx), cy), inner); d > best {
				best = d
			}
		}
	case "right":
		x1 := int(math.Round(float64(r.X+r.W))) - 1
		inner := img.RGBAAt(clampX(x1-5), cy)
		for dx := 0; dx <= 2; dx++ {
			if d := colorDelta(img.RGBAAt(clampX(x1-dx), cy), inner); d > best {
				best = d
			}
		}
	}
	return best
}

func TestHighContrastHomeAndStatsSolidCards(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})

	type cardResult struct {
		kitTop       int
		frameTop     int
		bareTop      int
		contLoadTop  int
		contCardTop  int
		contCardBot  int
		contEmpty    int
		rsCardTop    int
		worksTop     int
		worksLeft    int
		worksRight   int
		worksRowSeam int
		worksFootBot int
	}

	measure := func(dark, hc bool) cardResult {
		setKitPrefsOverride(kitPrefsOverride{Active: hc, HighContrast: hc, ReduceMotion: true})
		var (
			kitEl      ui.Element
			frameEl    ui.Element
			bareEl     ui.Element
			contLoadEl ui.Element
			contCardEl ui.Element
			contEmpEl  ui.Element
			rsCardEl   ui.Element
			worksTopEl ui.Element
			worksRow1  ui.Element
			worksRow2  ui.Element
			worksBotEl ui.Element
		)

		a := &app{now: time.Date(2026, 6, 10, 12, 0, 0, 0, time.Local), cfg: &config{}}
		m1 := &manga{id: 1, title: "星海旅人", hue: 210, sat: 0.65}
		m2 := &manga{id: 2, title: "风之书页", hue: 30, sat: 0.60}
		a.strays = map[int]*manga{1: m1, 2: m2}
		p := &homePage{
			loaded: true,
			reads: []homeRead{{
				Reading: home.Reading{Manga: 1}, title: m1.title, at: a.now.Add(-time.Hour).Unix(),
			}},
		}
		pLoad := &homePage{loaded: false}
		pEmpty := &homePage{loaded: true}

		sp := &readStatsPage{
			works: &statsWorksPage{},
		}
		it1 := rsWorkItem{rank: 1, w: statsWork{key: 1, m: m1, chapters: 5}}
		it2 := rsWorkItem{rank: 2, w: statsWork{key: 2, m: m2, chapters: 3}}
		cells := rsWorkCells{wide: func() float32 { return 520 }, barW: func() float32 { return 80 }}

		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(appTheme(dark, hc))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(16), s.Gap(12)).Children(func() {
				// 1. kitCard reference
				kitEl = kitCard(kitCardOpts{Kind: cardSurface, Padding: 12, Radius: chromeR}, func() {
					ui.Box().Style(s.Width(180), s.Height(36))
				})
				// 2. homeCardFrame (non-bare and bare)
				ui.Row().Style(s.Gap(12)).Children(func() {
					frameEl = ui.Column().Style(s.Width(180), s.Height(64), s.Radius(chromeR))
					homeCardFrame(frameEl, homeModule{id: "test", bare: false}, ui.Untrack(c.Theme))
					frameEl.Children(func() { ui.Box().Style(s.Grow(1)) })

					bareEl = ui.Column().Style(s.Width(180), s.Height(64), s.Radius(chromeR))
					homeCardFrame(bareEl, homeModule{id: "bare", bare: true}, ui.Untrack(c.Theme))
					bareEl.Children(func() { ui.Box().Style(s.Grow(1)) })
				})
				// 3. continueBlock loading state
				contLoadEl = ui.Column().Style(s.Width(240), s.Height(64))
				contLoadEl.Children(func() {
					b, _ := a.continueBlock(pLoad, 240)
					b.body()
				})
				// 4. contCard (with contAura)
				contCardEl = ui.Column().Style(s.Width(520), s.Height(180))
				contCardEl.Children(func() {
					a.contCard(p, 520)
				})
				// 5. contEmpty
				contEmpEl = ui.Column().Style(s.Width(520), s.Height(140))
				contEmpEl.Children(func() {
					a.contEmpty(pEmpty, 520)
				})
				// 6. rsCard
				rsCardEl = rsCard("test-rs-card")
				rsCardEl.Style(s.Width(240), s.Height(64)).Children(func() {
					ui.Box().Style(s.Grow(1))
				})
				// 7. rsWorks virtualized slices: tools + cols + 2 rows + foot
				ui.Column().Style(s.Width(520)).Children(func() {
					worksTopEl = ui.Column().Children(func() { a.rsWorksTools(sp, false) })
					a.rsWorksCols(it1, cells)
					worksRow1 = ui.Column().Children(func() { a.rsWorkRowView(sp, it1, cells) })
					worksRow2 = ui.Column().Children(func() { a.rsWorkRowView(sp, it2, cells) })
					worksBotEl = ui.Column().Children(func() { a.rsWorksFoot(sp) })
				})
			})
		}, float32(600), float32(1100))
		defer tt.Close()
		tt.Frame()

		// Account for a.pagePad(0, shelfRight, 0, 0) left/right margins (and bottom 40 on rsWorksFoot).
		leftPad := a.pageLeft()
		trimWorks := func(r ui.Rect, botPad float32) ui.Rect {
			r.X += leftPad
			r.W -= leftPad + shelfRight
			r.H -= botPad
			return r
		}
		worksTopBounds := trimWorks(worksTopEl.Bounds(), 0)
		row1Bounds := trimWorks(worksRow1.Bounds(), 0)
		row2Bounds := trimWorks(worksRow2.Bounds(), 0)
		worksBotBounds := trimWorks(worksBotEl.Bounds(), 40)

		// Check seam between row 1 and row 2 at horizontal center: should be solid surface (no horizontal border).
		img := tt.Image()
		seamX := int(math.Round(float64(row1Bounds.X + row1Bounds.W/2)))
		seamY := int(math.Round(float64(row2Bounds.Y)))
		rowInterior := img.RGBAAt(seamX, seamY+6)
		seamDelta := 0
		for dy := -1; dy <= 1; dy++ {
			if d := colorDelta(img.RGBAAt(seamX, seamY+dy), rowInterior); d > seamDelta {
				seamDelta = d
			}
		}

		return cardResult{
			kitTop:       topEdgeContrast(tt, kitEl.Bounds()),
			frameTop:     topEdgeContrast(tt, frameEl.Bounds()),
			bareTop:      topEdgeContrast(tt, bareEl.Bounds()),
			contLoadTop:  topEdgeContrast(tt, contLoadEl.Bounds()),
			contCardTop:  topEdgeContrast(tt, contCardEl.Bounds()),
			contCardBot:  edgeContrast(tt, contCardEl.Bounds(), "bottom"),
			contEmpty:    topEdgeContrast(tt, contEmpEl.Bounds()),
			rsCardTop:    topEdgeContrast(tt, rsCardEl.Bounds()),
			worksTop:     edgeContrast(tt, worksTopBounds, "top"),
			worksLeft:    edgeContrast(tt, row1Bounds, "left"),
			worksRight:   edgeContrast(tt, row1Bounds, "right"),
			worksRowSeam: seamDelta,
			worksFootBot: edgeContrast(tt, worksBotBounds, "bottom"),
		}
	}

	for _, dark := range []bool{false, true} {
		norm := measure(dark, false)
		hc := measure(dark, true)

		if hc.kitTop < 40 {
			t.Fatalf("dark=%v: kitCard HC baseline expected >=40, got %d", dark, hc.kitTop)
		}

		checks := []struct {
			name string
			norm int
			hc   int
		}{
			{"homeCardFrame", norm.frameTop, hc.frameTop},
			{"continueBlock(loading)", norm.contLoadTop, hc.contLoadTop},
			{"contCard(top)", norm.contCardTop, hc.contCardTop},
			{"contCard(bottom)", norm.contCardBot, hc.contCardBot},
			{"contEmpty", norm.contEmpty, hc.contEmpty},
			{"rsCard", norm.rsCardTop, hc.rsCardTop},
			{"rsWorksTools(top)", norm.worksTop, hc.worksTop},
			{"rsWorkRowView(left)", norm.worksLeft, hc.worksLeft},
			{"rsWorkRowView(right)", norm.worksRight, hc.worksRight},
			{"rsWorksFoot(bottom)", norm.worksFootBot, hc.worksFootBot},
		}
		for _, ck := range checks {
			if ck.norm > 15 {
				t.Errorf("dark=%v %s: normal mode should be borderless, got edge delta=%d", dark, ck.name, ck.norm)
			}
			if ck.hc < 40 {
				t.Errorf("dark=%v %s: high-contrast mode should draw 1-DIP border (kitCard=%d), got edge delta=%d", dark, ck.name, hc.kitTop, ck.hc)
			}
		}
		if hc.bareTop > 15 {
			t.Errorf("dark=%v homeCardFrame(bare): should not add solid surface/border, got delta=%d", dark, hc.bareTop)
		}
		if hc.worksRowSeam > 15 {
			t.Errorf("dark=%v rsWorkRowView seam between rows: expected no horizontal border, got delta=%d", dark, hc.worksRowSeam)
		}
	}
}
