package app

import (
	"image/color"
	"math"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Settings column has no maximum width and fills the window: controls align to the content's right edge.
// Row names, group headings, and page title align at left, with controls staying within content at narrow widths. See design/settings.md.
func TestSettingsColumnWidthAndAlignment(t *testing.T) {
	h := libraryUIHarness(t)
	openSettingsTab(h, "read")
	h.until("reader settings", func() bool { return h.tt.HasText(zh.SettingsPreload()) })
	for _, w := range []int{1800, 860} {
		h.tt.Resize(float32(w), float32(1000))
		h.tt.Frame()
		name, ok := h.tt.Find(zh.SettingsPreload())
		if !ok {
			t.Fatalf("Preload Pages setting is missing; visible text: %q", h.tt.Texts())
		}
		head, _ := h.tt.Find(zh.CommonSectionGroup(zh.SettingsImposition()))
		for what, x := range map[string]float32{"行名": name.X, "组标题": head.X} {
			if d := x - pageLeft; d < -1 || d > 1 {
				t.Errorf("Width %d: %s left edge x=%v does not align with the heading (%v)", w, what, x, float32(pageLeft))
			}
		}
		r, ok := h.tt.Find(zh.ReaderIncreasePreload())
		if !ok {
			t.Fatalf("Preload Pages stepper is missing; visible text: %q", h.tt.Texts())
		}
		right := r.X + r.W
		limit := float32(w - shelfRight)
		if right > limit+1 {
			t.Errorf("Width %d: control right edge x=%v extends beyond the content area (%v)", w, right, limit)
		}
		if w > 1200 && right < limit-settingsRowPadX-1 {
			t.Errorf("Width %d: control right edge x=%v does not reach the right edge of the content area (%v)", w, right, limit)
		}
	}
}

// An enabled switch must have a distinct thumb in dark mode: MyGO fixes it to white, and the dark-theme accent is nearly white.
func TestToggleKnobContrastsInDark(t *testing.T) {
	on := true
	tt := newTester(func() {
		c := ui.Current()
		c.SetTheme(darkTheme)
		ui.Column().Style(s.Padding(20)).Children(func() {
			toggle(func() bool { return on }, func(v bool) { on = v }).Label("开关")
		})
	})
	tt.Frame()
	r, ok := tt.Find("开关")
	if !ok {
		t.Fatal("Switch is missing")
	}
	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 1000
	at := func(x, y float32) int {
		cr, cg, cb, _ := img.At(int(x*sx), int(y*sx)).RGBA()
		return int(cr>>8+cg>>8+cb>>8) / 3
	}
	knob := at(r.X+r.W-r.H/2, r.Y+r.H/2)
	track := at(r.X+r.H/2, r.Y+r.H/2)
	if d := track - knob; d < 128 {
		t.Fatalf("Enabled switch knob is too close in brightness to its background: background %d, knob %d", track, knob)
	}
}

// Quality validation errors on download conversion rules must render below the control row
// so narrow windows (860x720) do not push the delete button past the clipped section edge.
func TestSettingsDownloadConversionQualityErrorLayout(t *testing.T) {
	const winW, winH = 860, 720
	q85 := 0.85

	cases := []struct {
		name   string
		locale string
		dark   bool
	}{
		{"en-light", "en", false},
		{"en-dark", "en", true},
		{"zh-light", "zh-Hans", false},
		{"zh-dark", "zh-Hans", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.tt.Resize(float32(winW), float32(winH))
			h.connect()
			h.until("library", func() bool { return len(h.a.mangas) > 0 })
			h.tt.SetLocale(tc.locale)
			h.tt.SetDark(tc.dark)

			m := locales.In(tc.locale)
			openSettingsTab(h, "downloads")
			h.until("download settings loaded", func() bool {
				ds := h.a.downloadSettings
				return ds != nil && !ds.loading && ds.global != nil && ds.personal != nil
			})

			// Seed synthetic conversion rules: one lossy (WebP) and one lossless (PNG).
			rules := []backend.DownloadConversion{
				{MIMEType: "image/png", Target: "image/webp", Quality: &q85},
				{MIMEType: "image/jpeg", Target: "image/png"},
			}
			finishTestDownloadSettingsSave(h, h.a.downloadSettings, h.a.saveGlobalDownloadSettings(backend.GlobalDownloadSettingsPatch{Conversions: &rules}))
			h.tt.Frame()

			delLabel := m.SettingsConversionDelete("PNG")
			delJPEGLabel := m.SettingsConversionDelete("JPEG")
			scrollInto(h, delLabel)
			h.until("conversion rows visible", func() bool {
				_, ok1 := h.tt.Find(delLabel)
				_, ok2 := h.tt.Find(delJPEGLabel)
				return ok1 && ok2
			})

			// Ensure PNG target row has no quality input.
			if _, ok := h.tt.Find(m.SettingsConversionQuality("JPEG")); ok {
				t.Fatalf("lossless PNG target row should not render a quality input")
			}

			delBefore, ok := h.tt.Find(delLabel)
			if !ok {
				t.Fatalf("delete button %q missing before error", delLabel)
			}
			delJPEGBefore, _ := h.tt.Find(delJPEGLabel)
			rowGapBefore := delJPEGBefore.Y - delBefore.Y

			// Trigger quality validation error via draft input + Save button.
			d := h.a.settingTexts["dlconv-image/png-q"]
			if d == nil {
				t.Fatalf("expected quality draft for dlconv-image/png-q")
			}
			act(func() { d.text = "999" })()
			h.tt.Frame()
			h.until("save button visible", func() bool {
				_, ok := h.tt.Find(m.SettingsActionSave())
				return ok
			})
			h.click(m.SettingsActionSave())
			errMsg := m.SettingsConversionQualityError()
			h.until("validation error visible", func() bool {
				return h.tt.HasText(errMsg)
			})
			h.tt.Frame()

			delRect, ok := h.tt.Find(delLabel)
			if !ok {
				t.Fatalf("delete button %q missing after error", delLabel)
			}
			saveRect, ok := h.tt.Find(m.SettingsActionSave())
			if !ok {
				t.Fatalf("save button %q missing after error", m.SettingsActionSave())
			}
			errRect, ok := h.tt.Find(errMsg)
			if !ok {
				t.Fatalf("error text %q missing", errMsg)
			}

			limit := float32(winW - shelfRight)
			if right := delRect.X + delRect.W; right > limit+1 {
				t.Errorf("%s: delete button right edge x=%.1f extends beyond content limit %.1f (rect=%+v, errRect=%+v)",
					tc.name, right, limit, delRect, errRect)
			}
			if right := errRect.X + errRect.W; right > limit+1 {
				t.Errorf("%s: error text right edge x=%.1f extends beyond content limit %.1f (errRect=%+v)",
					tc.name, right, limit, errRect)
			}
			if errRect.Y < delRect.Y+delRect.H-1 {
				t.Errorf("%s: error text (Y=%.1f) should sit below control row (del bottom=%.1f)",
					tc.name, errRect.Y, delRect.Y+delRect.H)
			}
			if rectsOverlap(errRect, delRect) || rectsOverlap(errRect, saveRect) {
				t.Errorf("%s: error text %+v overlaps action buttons (del=%+v, save=%+v)",
					tc.name, errRect, delRect, saveRect)
			}

			// Editing the draft clears the validation error automatically.
			act(func() { d.text = "80" })()
			h.until("error cleared after edit", func() bool {
				return !h.tt.HasText(errMsg) && d.err == nil
			})

			// Re-trigger error and verify clicking Undo clears it and restores compact row height.
			act(func() { d.text = "999" })()
			h.tt.Frame()
			h.click(m.SettingsActionSave())
			h.until("validation error re-triggered", func() bool {
				return h.tt.HasText(errMsg)
			})
			h.click(m.SettingsActionUndo())
			h.until("error cleared after undo", func() bool {
				return !h.tt.HasText(errMsg)
			})
			h.tt.Frame()
			delAfter, _ := h.tt.Find(delLabel)
			delJPEGAfter, _ := h.tt.Find(delJPEGLabel)
			rowGapAfter := delJPEGAfter.Y - delAfter.Y
			if diff := rowGapAfter - rowGapBefore; diff < -1 || diff > 1 {
				t.Errorf("%s: row height did not restore after clearing error (before gap=%.1f, after gap=%.1f)",
					tc.name, rowGapBefore, rowGapAfter)
			}
		})
	}
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// licensesPage must render inside a settingsTile so its card padding uses tk.Surface
// and high-contrast themes draw a 1px tk.Border around the section group.
func TestSettingsLicensesPageTileAndHighContrastBorder(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})

	const (
		winW    = 760
		winH    = 480
		pagePad = 24
	)

	themes := []struct {
		name string
		dark bool
		hc   bool
	}{
		{"ThemeLight", false, false},
		{"ThemeDark", true, false},
		{"ThemeHighContrastLight", false, true},
		{"ThemeHighContrastDark", true, true},
	}

	styleColorRGBA := func(c s.Color) color.RGBA {
		return color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
	}
	blendOver := func(fg, bg s.Color) color.RGBA {
		a := float64(fg.A) / 255.0
		r := float64(fg.R)*a + float64(bg.R)*(1-a)
		g := float64(fg.G)*a + float64(bg.G)*(1-a)
		b := float64(fg.B)*a + float64(bg.B)*(1-a)
		return color.RGBA{
			R: uint8(math.Round(r)),
			G: uint8(math.Round(g)),
			B: uint8(math.Round(b)),
			A: 255,
		}
	}
	maxChanDelta := func(a, b color.RGBA) int {
		dr := int(a.R) - int(b.R)
		if dr < 0 {
			dr = -dr
		}
		dg := int(a.G) - int(b.G)
		if dg < 0 {
			dg = -dg
		}
		db := int(a.B) - int(b.B)
		if db < 0 {
			db = -db
		}
		return max(dr, max(dg, db))
	}

	firstPara := licenseParagraphs()[0]

	for _, tc := range themes {
		t.Run(tc.name, func(t *testing.T) {
			setKitPrefsOverride(kitPrefsOverride{Active: tc.hc, HighContrast: tc.hc})
			th := appTheme(tc.dark, tc.hc)
			tk := kitTokensFor(th, tc.hc)
			a := &app{}
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(th)
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(pagePad)).Children(func() {
					settingsColumn(func() {
						a.licensesPage()
					})
				})
			}, winW, winH)
			tt.Frame()

			firstR, ok := tt.Find(firstPara)
			if !ok {
				t.Fatalf("%s: first license paragraph not found", tc.name)
			}
			if d := firstR.X - pagePad; d < -2 || d > 2 {
				t.Errorf("%s: first paragraph left edge x=%.1f does not align with page heading (%d)", tc.name, firstR.X, pagePad)
			}

			img := tt.Image()
			sx := float32(img.Bounds().Dx()) / winW
			sy := float32(img.Bounds().Dy()) / winH
			pxAt := func(x, y float32) color.RGBA {
				return img.RGBAAt(int(math.Round(float64(x*sx))), int(math.Round(float64(y*sy))))
			}

			canvasRGBA := styleColorRGBA(tk.Canvas)
			surfaceRGBA := styleColorRGBA(tk.Surface)

			// Verify canvas outside the section group matches tk.Canvas.
			gotCanvas := pxAt(winW/2, 8)
			if d := maxChanDelta(gotCanvas, canvasRGBA); d > 3 {
				t.Errorf("%s: canvas pixel %v does not match tk.Canvas %v (delta=%d)", tc.name, gotCanvas, canvasRGBA, d)
			}

			// Sample inside the 16px top padding of the licenses card above the first text line.
			groupY := float32(pagePad + settingsGroupGap)
			gotPad := pxAt(winW/2, groupY+8)
			if d := maxChanDelta(gotPad, surfaceRGBA); d > 3 {
				t.Errorf("%s: card padding pixel %v does not match tk.Surface %v (tk.Canvas=%v, delta=%d)",
					tc.name, gotPad, surfaceRGBA, canvasRGBA, d)
			}

			// Check the 1px top border along the straight horizontal edge at x = winW/2.
			borderOnSurface := blendOver(tk.Border, tk.Surface)
			borderOnCanvas := blendOver(tk.Border, tk.Canvas)
			var edgePixels []color.RGBA
			hasBorder := false
			for dy := -1; dy <= 2; dy++ {
				p := pxAt(winW/2, groupY+float32(dy))
				edgePixels = append(edgePixels, p)
				nearBorder := maxChanDelta(p, borderOnSurface) <= 10 || maxChanDelta(p, borderOnCanvas) <= 10
				notBg := maxChanDelta(p, canvasRGBA) > 15 && maxChanDelta(p, surfaceRGBA) > 15
				if nearBorder && notBg {
					hasBorder = true
				}
			}
			if tc.hc && !hasBorder {
				t.Errorf("%s: expected 1px tk.Border (%v on surface / %v on canvas) at section top edge, got pixels %v",
					tc.name, borderOnSurface, borderOnCanvas, edgePixels)
			}
			if !tc.hc && hasBorder {
				t.Errorf("%s: unexpected border at section top edge in normal mode, got pixels %v", tc.name, edgePixels)
			}
		})
	}
}

// Dependent automatic backup rows (time and retention) must indent by settingsIndent
// under backup interval in both disabled (Interval == 0) and enabled (Interval > 0) states,
// while the independent backup directory row stays aligned at the section root.
func TestSettingsAutoBackupDependentIndent(t *testing.T) {
	cases := []struct {
		name     string
		interval int
		locale   string
		width    int
	}{
		{"disabled-zh-wide", 0, "zh-Hans", 1200},
		{"enabled-zh-wide", 1, "zh-Hans", 1200},
		{"disabled-en-narrow", 0, "en", 860},
		{"enabled-en-narrow", 1, "en", 860},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, s := serverSettingsHarness(t)
			s.mu.Lock()
			s.values["backupInterval"] = tc.interval
			s.mu.Unlock()
			h.tt.Resize(float32(tc.width), 2000)
			h.tt.SetLocale(tc.locale)

			m := locales.In(tc.locale)
			openSettingsTab(h, "backup")
			h.until("auto backup settings loaded", func() bool {
				return h.a.backupView != nil && h.a.backupView.loaded && h.tt.HasText(m.SettingsBackupInterval())
			})
			h.tt.Frame()

			findLabel := func(label string) ui.Rect {
				t.Helper()
				r, ok := h.tt.Find(label)
				if !ok {
					t.Fatalf("%s: label %q missing; visible text: %q", tc.name, label, h.tt.Texts())
				}
				return r
			}

			intervalRect := findLabel(m.SettingsBackupInterval())
			timeRect := findLabel(m.SettingsBackupTime())
			ttlRect := findLabel(m.SettingsBackupRetention())
			pathRect := findLabel(m.SettingsBackupDirectory())

			for label, rect := range map[string]ui.Rect{
				"bk-time": timeRect,
				"bk-ttl":  ttlRect,
			} {
				got := rect.X - intervalRect.X
				if d := got - settingsIndent; d < -1 || d > 1 {
					t.Errorf("%s: %s left offset from bk-interval = %.1f, want %.1f (±1px) (interval.X=%.1f, row.X=%.1f)",
						tc.name, label, got, float32(settingsIndent), intervalRect.X, rect.X)
				}
			}

			if got := pathRect.X - intervalRect.X; got < -1 || got > 1 {
				t.Errorf("%s: bk-path left offset from bk-interval = %.1f, want 0 (±1px) (interval.X=%.1f, path.X=%.1f)",
					tc.name, got, intervalRect.X, pathRect.X)
			}

			limit := float32(tc.width - shelfRight)
			for name, r := range map[string]ui.Rect{
				"bk-interval": intervalRect,
				"bk-time":     timeRect,
				"bk-ttl":      ttlRect,
				"bk-path":     pathRect,
			} {
				if right := r.X + r.W; right > limit+1 {
					t.Errorf("%s: %s label right edge x=%.1f extends beyond content limit %.1f (rect=%+v)",
						tc.name, name, right, limit, r)
				}
			}
			if timeInput, ok := h.tt.Find("03:00"); ok {
				if right := timeInput.X + timeInput.W; right > limit+1 {
					t.Errorf("%s: bk-time input right edge x=%.1f extends beyond content limit %.1f (rect=%+v)",
						tc.name, right, limit, timeInput)
				}
			}
		})
	}
}
