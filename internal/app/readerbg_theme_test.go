package app

import (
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
		{"light-app-auto-bg", lightTheme, "auto", false, "endview-light-app-auto-bg.png"},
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

	t.Run("stripEdgeView", func(t *testing.T) {
		a, at := makeStripEdgeTestApp(t, "black", false)
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(darkTheme)
			bg := func() s.Color {
				epoch.Get()
				return readerBackground(c.Theme(), a.rc().readerBg())
			}
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				a.stripEdgeView(at, s.Width(s.Fill))
			})
		}, float32(960), float32(320))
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
		for _, label := range []string{zh.ReaderCrossContinue("第 2 话"), zh.ReaderBackToDetail()} {
			rect, ok := tt.Find(label)
			if !ok {
				t.Fatalf("missing %q after switch; texts=%q", label, tt.Texts())
			}
			btnBg := sampleButtonBg(img, rect)
			cr, fg := maxContrastInRect(img, rect, btnBg)
			if cr < 4.5 {
				t.Errorf("after switch to white, %q contrast %.2f < 4.5 (fg=%v on btnBg=%v)", label, cr, fg, btnBg)
			}
		}
	})

	t.Run("pageBody", func(t *testing.T) {
		a := makePageBodyTestApp(t, "black", true)
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(darkTheme)
			bg := func() s.Color {
				epoch.Get()
				return readerBackground(c.Theme(), a.rc().readerBg())
			}
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg)).Children(func() {
				a.pageBody(0)
			})
		}, float32(960), float32(480))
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
		rect, ok := tt.Find(zh.ReaderRetry())
		if !ok {
			t.Fatalf("missing %q after switch; texts=%q", zh.ReaderRetry(), tt.Texts())
		}
		btnBg := sampleButtonBg(img, rect)
		cr, fg := maxContrastInRect(img, rect, btnBg)
		if cr < 4.5 {
			t.Errorf("after switch to white, %q contrast %.2f < 4.5 (fg=%v on btnBg=%v)", zh.ReaderRetry(), cr, fg, btnBg)
		}
		if lum := luminance(btnBg); lum <= 0.5 {
			t.Errorf("after switch to white, %q button surface luminance %.2f <= 0.5 (expected light surface, got %v)", zh.ReaderRetry(), lum, btnBg)
		}
	})
}

func makeStripEdgeTestApp(t *testing.T, bg string, failed bool) (*app, pageKey) {
	t.Helper()
	d := &detail{
		m:      labManga(9502, "虚构条漫"),
		status: backend.StatusOngoing,
		chapters: []chapter{
			{id: 1, name: "第 1 话", read: true},
			{id: 2, name: "第 2 话", read: false},
		},
	}
	ch1 := step{d: d, id: 1}
	ch2 := step{d: d, id: 2}
	cfg := &config{ReaderBg: bg, ReaderAutoNext: "off"}
	r := &reader{
		d:        d,
		mode:     "strip",
		cfg:      cfg,
		path:     []step{ch1},
		pages:    []page{{step: 0, num: 0, total: 1}},
		ended:    map[step]bool{ch1: true},
		fetching: map[step]int{},
	}
	if failed {
		r.miss = missed{to: ch2, how: joinAppendGo, err: errors.New("network timeout")}
	}
	posted := make(chan func(), 8)
	a := &app{
		cfg:          cfg,
		section:      "library",
		screen:       screenReader,
		reader:       r,
		reduceMotion: true,
		sessionCtx:   t.Context(),
		post:         func(fn func()) { posted <- fn },
	}
	t.Cleanup(func() {
		for a.inflight.Load() > 0 {
			(<-posted)()
		}
	})
	return a, r.key(r.pages[0])
}

func makePageBodyTestApp(t *testing.T, bg string, withErr bool) *app {
	t.Helper()
	d := &detail{
		m:      labManga(9503, "虚构单页"),
		status: backend.StatusCompleted,
		chapters: []chapter{
			{id: 1, name: "第 1 话"},
		},
	}
	ch1 := step{d: d, id: 1}
	cfg := &config{ReaderBg: bg}
	p := page{step: 0, num: 0, total: 2}
	if withErr {
		p.err = func(m locales.Messages) string { return "network timeout" }
	}
	r := &reader{
		d:     d,
		mode:  "ltr",
		cfg:   cfg,
		path:  []step{ch1},
		pages: []page{p, {step: 0, num: 1, total: 2}},
	}
	posted := make(chan func(), 8)
	a := &app{
		conn:         coverFetchStub{},
		cfg:          cfg,
		section:      "library",
		screen:       screenReader,
		reader:       r,
		reduceMotion: true,
		sessionCtx:   t.Context(),
		post:         func(fn func()) { posted <- fn },
	}
	t.Cleanup(func() {
		for a.inflight.Load() > 0 {
			(<-posted)()
		}
	})
	return a
}

func TestReaderStripEdgeThemeScope(t *testing.T) {
	cases := []struct {
		name     string
		appTheme *ui.Theme
		bg       string
	}{
		{"dark-app-white-bg", darkTheme, "white"},
		{"light-app-black-bg", lightTheme, "black"},
		{"light-app-gray-bg", lightTheme, "gray"},
		{"light-app-auto-bg", lightTheme, "auto"},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/edgeHeld", func(t *testing.T) {
			a, at := makeStripEdgeTestApp(t, tc.bg, false)
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.appTheme)
				bg := func() s.Color {
					epoch.Get()
					return readerBackground(c.Theme(), a.rc().readerBg())
				}
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					a.stripEdgeView(at, s.Width(s.Fill))
				})
			}, float32(960), float32(320))
			tt.SetLocale("zh-Hans")
			tt.Frame()

			maybeSaveReaderBgShot(t, tt, "strip-held-"+tc.name+".png")

			img := tt.Image()
			wantBg := readerBackground(tc.appTheme, tc.bg)
			if got := img.RGBAAt(8, 8); !sameColor(got, wantBg) {
				t.Errorf("background color = %v, want %v", got, wantBg)
			}

			continueLabel := zh.ReaderCrossContinue("第 2 话")
			backLabel := zh.ReaderBackToDetail()
			for _, label := range []string{continueLabel, backLabel} {
				rect, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing button %q; texts=%q", label, tt.Texts())
				}
				btnBg := sampleButtonBg(img, rect)
				cr, fg := maxContrastInRect(img, rect, btnBg)
				if cr < 4.5 {
					t.Errorf("%s: text contrast %.2f < 4.5 (fg=%v on btnBg=%v)", label, cr, fg, btnBg)
				}
			}
			// Primary button surface should also stand out clearly from the canvas background.
			if rect, ok := tt.Find(continueLabel); ok {
				btnBg := sampleButtonBg(img, rect)
				if cr := contrastRatio(btnBg, wantBg); cr < 4.5 {
					t.Errorf("%s: primary button surface contrast %.2f < 4.5 (btnBg=%v on canvas=%v)", continueLabel, cr, btnBg, wantBg)
				}
			}

			// Verify Continue button triggers stripGo -> fetchChapter.
			if err := tt.Click(continueLabel); err != nil {
				t.Fatalf("click %q: %v", continueLabel, err)
			}
			next := step{d: a.reader.d, id: 2}
			if _, ok := a.reader.fetching[next]; !ok {
				t.Errorf("clicking %q did not start fetch for next chapter", continueLabel)
			}
		})

		t.Run(tc.name+"/edgeHeld-back", func(t *testing.T) {
			a, at := makeStripEdgeTestApp(t, tc.bg, false)
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.appTheme)
				bg := func() s.Color {
					epoch.Get()
					return readerBackground(c.Theme(), a.rc().readerBg())
				}
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Show(live(func() bool { return a.reader != nil }), func() {
						a.stripEdgeView(at, s.Width(s.Fill))
					})
				})
			}, float32(960), float32(320))
			tt.SetLocale("zh-Hans")
			tt.Frame()

			if err := tt.Click(zh.ReaderBackToDetail()); err != nil {
				t.Fatalf("click %q: %v", zh.ReaderBackToDetail(), err)
			}
			if a.reader != nil {
				t.Errorf("clicking %q did not close reader", zh.ReaderBackToDetail())
			}
		})

		t.Run(tc.name+"/edgeFailed", func(t *testing.T) {
			a, at := makeStripEdgeTestApp(t, tc.bg, true)
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.appTheme)
				bg := func() s.Color {
					epoch.Get()
					return readerBackground(c.Theme(), a.rc().readerBg())
				}
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					a.stripEdgeView(at, s.Width(s.Fill))
				})
			}, float32(960), float32(320))
			tt.SetLocale("zh-Hans")
			tt.Frame()

			maybeSaveReaderBgShot(t, tt, "strip-failed-"+tc.name+".png")

			img := tt.Image()
			wantBg := readerBackground(tc.appTheme, tc.bg)
			if got := img.RGBAAt(8, 8); !sameColor(got, wantBg) {
				t.Errorf("background color = %v, want %v", got, wantBg)
			}

			retryLabel := zh.CommonRetry()
			exitLabel := zh.ReaderCrossExit()
			for _, label := range []string{retryLabel, exitLabel} {
				rect, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing button %q; texts=%q", label, tt.Texts())
				}
				btnBg := sampleButtonBg(img, rect)
				cr, fg := maxContrastInRect(img, rect, btnBg)
				if cr < 4.5 {
					t.Errorf("%s: text contrast %.2f < 4.5 (fg=%v on btnBg=%v)", label, cr, fg, btnBg)
				}
			}

			// Verify error icon immediately left of the failure heading has >= 3:1 contrast against canvas.
			failText := zh.ReaderCrossFailed("第 2 话")
			failRect, ok := tt.Find(failText)
			if !ok {
				t.Fatalf("missing failure text %q; texts=%q", failText, tt.Texts())
			}
			iconRect := ui.Rect{
				X: failRect.X - 24,
				Y: failRect.Y - 2,
				W: 22,
				H: failRect.H + 4,
			}
			iconCR, iconCol := maxContrastInRect(img, iconRect, wantBg)
			if iconCR < 3.0 {
				t.Errorf("edgeFailed error icon contrast %.2f < 3.0 (fg=%v on canvas=%v)", iconCR, iconCol, wantBg)
			}

			// Verify Retry callback clears miss and schedules chapter fetch.
			if err := tt.Click(retryLabel); err != nil {
				t.Fatalf("click %q: %v", retryLabel, err)
			}
			next := step{d: a.reader.d, id: 2}
			if a.reader.miss.to != (step{}) {
				t.Errorf("clicking %q did not clear r.miss", retryLabel)
			}
			if _, ok := a.reader.fetching[next]; !ok {
				t.Errorf("clicking %q did not start retry fetch", retryLabel)
			}
		})
	}
}

// checkSpinnerContrast renders at 2x and checks the spinner inside r, given in DIPs, against the canvas.
// At 1x the strokes are about one pixel wide, and their size follows the platform's default font size, so
// antialiasing can leave no pixel in the full color. The limits also reject the opposite polarity's color.
func checkSpinnerContrast(t *testing.T, tt *ui.Tester, appTheme *ui.Theme, bg string, r ui.Rect) {
	t.Helper()
	const scale = 2
	tt.SetScale(scale)
	tt.Frame()
	canvas := readerBackground(appTheme, bg)
	minCR := 3.0
	if readerDark(appTheme, bg) {
		minCR = 5
	}
	px := ui.Rect{X: r.X * scale, Y: r.Y * scale, W: r.W * scale, H: r.H * scale}
	if cr, fg := maxContrastInRect(tt.Image(), px, canvas); cr < minCR {
		t.Errorf("loading spinner contrast %.2f < %.1f (fg=%v on canvas=%v)", cr, minCR, fg, canvas)
	}
}

func TestReaderPageBodyThemeScope(t *testing.T) {
	cases := []struct {
		name     string
		appTheme *ui.Theme
		bg       string
	}{
		{"dark-app-white-bg", darkTheme, "white"},
		{"light-app-black-bg", lightTheme, "black"},
		{"light-app-gray-bg", lightTheme, "gray"},
		{"light-app-auto-bg", lightTheme, "auto"},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/error", func(t *testing.T) {
			a := makePageBodyTestApp(t, tc.bg, true)
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.appTheme)
				bg := func() s.Color {
					epoch.Get()
					return readerBackground(c.Theme(), a.rc().readerBg())
				}
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg)).Children(func() {
					a.pageBody(0)
				})
			}, float32(960), float32(480))
			tt.SetLocale("zh-Hans")
			tt.Frame()

			maybeSaveReaderBgShot(t, tt, "pagebody-error-"+tc.name+".png")

			img := tt.Image()
			wantBg := readerBackground(tc.appTheme, tc.bg)
			if got := img.RGBAAt(8, 8); !sameColor(got, wantBg) {
				t.Errorf("background color = %v, want %v", got, wantBg)
			}

			retryLabel := zh.ReaderRetry()
			rect, ok := tt.Find(retryLabel)
			if !ok {
				t.Fatalf("missing button %q; texts=%q", retryLabel, tt.Texts())
			}
			btnBg := sampleButtonBg(img, rect)
			cr, fg := maxContrastInRect(img, rect, btnBg)
			if cr < 4.5 {
				t.Errorf("%s: text contrast %.2f < 4.5 (fg=%v on btnBg=%v)", retryLabel, cr, fg, btnBg)
			}
			wantDark := readerDark(tc.appTheme, tc.bg)
			if lum := luminance(btnBg); wantDark && lum >= 0.35 {
				t.Errorf("%s: dark canvas button surface luminance %.2f >= 0.35 (got %v)", retryLabel, lum, btnBg)
			} else if !wantDark && lum <= 0.5 {
				t.Errorf("%s: light canvas button surface luminance %.2f <= 0.5 (got %v)", retryLabel, lum, btnBg)
			}

			// Verify Retry callback clears the page error.
			if err := tt.Click(retryLabel); err != nil {
				t.Fatalf("click %q: %v", retryLabel, err)
			}
			if a.reader.pages[0].err != nil {
				t.Errorf("clicking %q did not clear page error", retryLabel)
			}
		})

		t.Run(tc.name+"/loading", func(t *testing.T) {
			a := makePageBodyTestApp(t, tc.bg, false)
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.appTheme)
				bg := func() s.Color {
					epoch.Get()
					return readerBackground(c.Theme(), a.rc().readerBg())
				}
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg)).Children(func() {
					a.pageBody(0)
				})
			}, float32(320), float32(240))
			tt.SetLocale("zh-Hans")
			setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
			checkSpinnerContrast(t, tt, tc.appTheme, tc.bg, ui.Rect{X: 120, Y: 80, W: 80, H: 80})
		})

		t.Run(tc.name+"/initial-loading", func(t *testing.T) {
			a := makePageBodyTestApp(t, tc.bg, false)
			a.reader.pages = nil
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(tc.appTheme)
				a.readerView()
			}, float32(480), float32(320))
			tt.SetLocale("zh-Hans")
			setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
			checkSpinnerContrast(t, tt, tc.appTheme, tc.bg, ui.Rect{X: 200, Y: 120, W: 80, H: 80})
			// Sibling navGlass Back button must remain present and functional.
			if _, ok := tt.Find(zh.ReaderBack()); !ok {
				t.Fatalf("missing sibling navGlass back button %q", zh.ReaderBack())
			}
		})
	}
}
