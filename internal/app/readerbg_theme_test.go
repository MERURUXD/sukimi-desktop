package app

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/progress"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// maybeSaveReaderBgShot writes an offscreen PNG when SUKIMI_READER_BG_SHOT_DIR is set (used for PR Before/After evidence).
func maybeSaveReaderBgShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SUKIMI_READER_BG_SHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	var img *image.RGBA = tt.Image()
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("create shot %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode shot %s: %v", name, err)
	}
}

// maxContrastInRect scans pixels inside r (inset by 2 px) and returns the highest WCAG contrast ratio against ref,
// along with the winning pixel color. This catches text or glyphs that blend into their background.
func maxContrastInRect(img *image.RGBA, r ui.Rect, ref s.Color) (float64, s.Color) {
	b := img.Bounds()
	x0 := max(int(r.X)+2, b.Min.X)
	y0 := max(int(r.Y)+2, b.Min.Y)
	x1 := min(int(r.X+r.W)-2, b.Max.X)
	y1 := min(int(r.Y+r.H)-2, b.Max.Y)
	best := 0.0
	var bestCol s.Color
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px := img.RGBAAt(x, y)
			col := s.Color{R: px.R, G: px.G, B: px.B, A: px.A}
			if cr := contrastRatio(col, ref); cr > best {
				best = cr
				bestCol = col
			}
		}
	}
	return best, bestCol
}

// sampleButtonBg samples an interior corner pixel of a button rect to measure the actual rendered button surface.
func sampleButtonBg(img *image.RGBA, r ui.Rect) s.Color {
	x := min(max(int(r.X)+6, img.Bounds().Min.X), img.Bounds().Max.X-1)
	y := min(max(int(r.Y)+4, img.Bounds().Min.Y), img.Bounds().Max.Y-1)
	px := img.RGBAAt(x, y)
	return s.Color{R: px.R, G: px.G, B: px.B, A: px.A}
}

func makeEndViewTestApp(bg string) (*app, *readerEnd) {
	d := &detail{
		m:      labManga(9501, "虚构作品"),
		status: backend.StatusCompleted,
		chapters: []chapter{
			{id: 1, name: "第 1 话", read: false},
			{id: 2, name: "第 2 话", read: true},
			{id: 3, name: "第 3 话", read: true},
		},
	}
	last := step{d: d, id: 3}
	end := &readerEnd{last: last, spent: 12 * time.Minute, timed: true}
	cfg := &config{ReaderBg: bg}
	r := &reader{
		d:    d,
		mode: "ltr",
		cfg:  cfg,
		end:  end,
		unsaved: unsavedProgress{
			writes: []progress.Write{{Chapter: 3, Read: true}},
			err:    errors.New("network timeout"),
		},
	}
	a := &app{
		cfg:          cfg,
		section:      "library",
		screen:       screenReader,
		reader:       r,
		reduceMotion: true,
	}
	return a, end
}

func makePageErrorTestApp(t *testing.T, bg string) *app {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d := &detail{
		m: labManga(9502, "虚构作品"),
		chapters: []chapter{
			{id: 1, name: "第 1 话"},
		},
	}
	cfg := &config{ReaderBg: bg}
	r := &reader{
		d:    d,
		mode: "ltr",
		cfg:  cfg,
		path: []step{{d: d, id: 1}},
		pages: []page{
			{
				step: 0,
				num:  0,
				err:  func(m locales.Messages) string { return "connection reset by peer" },
			},
		},
	}
	return &app{
		sessionCtx: ctx,
		cfg:        cfg,
		section:    "library",
		screen:     screenReader,
		reader:     r,
	}
}

func TestReaderThemeMapping(t *testing.T) {
	cases := []struct {
		name string
		app  *ui.Theme
		bg   string
		hc   bool
		want *ui.Theme
	}{
		{"dark-white", darkTheme, "white", false, lightTheme},
		{"dark-white-hc", darkTheme, "white", true, lightThemeHC},
		{"light-black", lightTheme, "black", false, darkTheme},
		{"light-black-hc", lightTheme, "black", true, darkThemeHC},
		{"light-gray", lightTheme, "gray", false, darkTheme},
		{"light-auto", lightTheme, "auto", false, lightTheme},
		{"dark-auto", darkTheme, "auto", false, darkTheme},
		{"dark-auto-hc", darkTheme, "auto", true, darkThemeHC},
	}
	for _, tc := range cases {
		if got := readerTheme(tc.app, tc.bg, tc.hc); got != tc.want {
			t.Errorf("%s: readerTheme = %p (dark=%v), want %p (dark=%v)", tc.name, got, got.Dark, tc.want, tc.want.Dark)
		}
	}
}

func TestReaderEndViewThemeScope(t *testing.T) {
	cases := []struct {
		name     string
		appTheme *ui.Theme
		bg       string
		wantDark bool
		shotName string
	}{
		{"dark-app-white-bg", darkTheme, "white", false, "endview-dark-app-white-bg.png"},
		{"light-app-black-bg", lightTheme, "black", true, "endview-light-app-black-bg.png"},
		{"light-app-gray-bg", lightTheme, "gray", true, "endview-light-app-gray-bg.png"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, end := makeEndViewTestApp(tc.bg)
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.appTheme)
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					a.endView(end)
				})
			}, float32(960), float32(640))
			tt.SetLocale("zh-Hans")
			tt.Frame()

			maybeSaveReaderBgShot(t, tt, tc.shotName)

			img := tt.Image()
			wantBg := readerBackground(tc.appTheme, tc.bg)
			if got := img.RGBAAt(8, 8); !sameColor(got, wantBg) {
				t.Errorf("background color = %v, want %v (ui.Themed must keep Transparent background)", got, wantBg)
			}

			// Check all 4 interactive controls + inline error text for contrast >= 4.5:1.
			controls := []struct {
				label      string
				useBtnBg   bool
				checkLabel bool
			}{
				{zh.ReaderEndRead("第 1 话"), true, false},
				{zh.CommonRetry(), false, false},
				{zh.ReaderBackToDetail(), true, false},
				{zh.DetailBackTo(zh.NavLibrary()), true, false},
			}
			for _, ctrl := range controls {
				rect, ok := tt.Find(ctrl.label)
				if !ok {
					t.Fatalf("missing control %q; texts=%q", ctrl.label, tt.Texts())
				}
				ref := wantBg
				if ctrl.useBtnBg {
					ref = sampleButtonBg(img, rect)
				}
				cr, fg := maxContrastInRect(img, rect, ref)
				if cr < 4.5 {
					t.Errorf("%s: contrast %.2f < 4.5 (fg=%v on ref=%v)", ctrl.label, cr, fg, ref)
				}
			}

			// Check inline error text contrast against reader background.
			errMsg := zh.ReaderProgressSaveFailed("network timeout")
			if rect, ok := tt.Find(errMsg); !ok {
				t.Fatalf("missing error message %q; texts=%q", errMsg, tt.Texts())
			} else if cr, fg := maxContrastInRect(img, rect, wantBg); cr < 4.5 {
				t.Errorf("error text %q: contrast %.2f < 4.5 (fg=%v on bg=%v)", errMsg, cr, fg, wantBg)
			}

			// Verify clickability of buttons.
			if err := tt.Click(zh.DetailBackTo(zh.NavLibrary())); err != nil {
				t.Errorf("clicking %q failed: %v", zh.DetailBackTo(zh.NavLibrary()), err)
			}
			if a.reader != nil {
				t.Errorf("clicking back-to-origin did not close reader: screen=%v reader=%v", a.screen, a.reader)
			}
		})
	}
}

func TestReaderPageBodyThemeScope(t *testing.T) {
	cases := []struct {
		name     string
		appTheme *ui.Theme
		bg       string
		shotName string
	}{
		{"dark-app-white-bg", darkTheme, "white", "pagebody-dark-app-white-bg.png"},
		{"light-app-black-bg", lightTheme, "black", "pagebody-light-app-black-bg.png"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := makePageErrorTestApp(t, tc.bg)
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.appTheme)
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(func() s.Color {
					epoch.Get()
					return readerBackground(c.Theme(), a.rc().readerBg())
				})).Children(func() {
					a.pageBody(0)
				})
			}, float32(960), float32(640))
			tt.SetLocale("zh-Hans")
			tt.Frame()

			maybeSaveReaderBgShot(t, tt, tc.shotName)

			img := tt.Image()
			wantBg := readerBackground(tc.appTheme, tc.bg)
			if got := img.RGBAAt(8, 8); !sameColor(got, wantBg) {
				t.Errorf("background color = %v, want %v", got, wantBg)
			}

			retryLabel := zh.ReaderRetry()
			rect, ok := tt.Find(retryLabel)
			if !ok {
				t.Fatalf("missing retry button %q; texts=%q", retryLabel, tt.Texts())
			}
			btnBg := sampleButtonBg(img, rect)
			cr, fg := maxContrastInRect(img, rect, btnBg)
			if cr < 4.5 {
				t.Errorf("%s: contrast %.2f < 4.5 (fg=%v on btnBg=%v)", retryLabel, cr, fg, btnBg)
			}
			// Also verify the foreground ink polarity matches the reading background (not the inverted app theme).
			if tc.bg == "white" && relLuminance(fg) > 0.25 {
				t.Errorf("%s on white bg should use dark ink, got fg=%v (lum=%.3f)", retryLabel, fg, relLuminance(fg))
			}
			if tc.bg == "black" && relLuminance(fg) < 0.5 {
				t.Errorf("%s on black bg should use light ink, got fg=%v (lum=%.3f)", retryLabel, fg, relLuminance(fg))
			}

			// Keep loadPage from spawning a network goroutine without a backend while still verifying retryPage clears the error.
			a.reader.pages[0].loading = true
			if err := tt.Click(retryLabel); err != nil {
				t.Errorf("clicking %q failed: %v", retryLabel, err)
			}
			if a.reader.pages[0].err != nil {
				t.Errorf("clicking retry did not clear page error")
			}
		})
	}
}

func TestReaderBgDynamicThemeSwitch(t *testing.T) {
	t.Run("endView", func(t *testing.T) {
		a, end := makeEndViewTestApp("black")
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(darkTheme)
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				a.endView(end)
			})
		}, float32(960), float32(640))
		tt.SetLocale("zh-Hans")
		tt.Frame()

		// Switch readerBg from black to white while mounted.
		a.rc().ReaderBg = "white"
		touch()
		tt.Frame()

		img := tt.Image()
		wantBg := readerBackground(darkTheme, "white")
		if got := img.RGBAAt(8, 8); !sameColor(got, wantBg) {
			t.Fatalf("after switch to white, bg = %v, want %v", got, wantBg)
		}
		for _, label := range []string{zh.ReaderEndRead("第 1 话"), zh.CommonRetry(), zh.DetailBackTo(zh.NavLibrary())} {
			rect, ok := tt.Find(label)
			if !ok {
				t.Fatalf("missing %q after switch", label)
			}
			ref := wantBg
			if label != zh.CommonRetry() {
				ref = sampleButtonBg(img, rect)
			}
			cr, fg := maxContrastInRect(img, rect, ref)
			if cr < 4.5 {
				t.Errorf("after switch to white, %q contrast %.2f < 4.5 (fg=%v on ref=%v)", label, cr, fg, ref)
			}
		}
	})

	t.Run("pageBody", func(t *testing.T) {
		a := makePageErrorTestApp(t, "black")
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(darkTheme)
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(func() s.Color {
				epoch.Get()
				return readerBackground(c.Theme(), a.rc().readerBg())
			})).Children(func() {
				a.pageBody(0)
			})
		}, float32(960), float32(640))
		tt.SetLocale("zh-Hans")
		tt.Frame()

		a.rc().ReaderBg = "white"
		touch()
		tt.Frame()

		img := tt.Image()
		wantBg := readerBackground(darkTheme, "white")
		if got := img.RGBAAt(8, 8); !sameColor(got, wantBg) {
			t.Fatalf("after switch to white, bg = %v, want %v", got, wantBg)
		}
		rect, ok := tt.Find(zh.ReaderRetry())
		if !ok {
			t.Fatalf("missing %q after switch", zh.ReaderRetry())
		}
		btnBg := sampleButtonBg(img, rect)
		cr, fg := maxContrastInRect(img, rect, btnBg)
		if cr < 4.5 {
			t.Errorf("after switch to white, %q contrast %.2f < 4.5 (fg=%v on btnBg=%v)", zh.ReaderRetry(), cr, fg, btnBg)
		}
		if relLuminance(fg) > 0.25 {
			t.Errorf("after switch to white, %q should use dark ink, got fg=%v", zh.ReaderRetry(), fg)
		}
	})
}
