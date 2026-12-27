package app

import (
	"bytes"
	"fmt"
	"github.com/egoist/mygo/style"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func fullEnhance(t *testing.T) {
	t.Helper()
	setForTest(t, &enhanceShaderOnCPU, true)
}

func TestReaderEnhanceConfigDefaultsAndSave(t *testing.T) {
	var c config
	if got := c.readerEnhance(); got != enhanceOff || c.readerSharpen() {
		t.Fatalf("default enhancement: got (%q, %v), want (%q, false)", got, c.readerSharpen(), enhanceOff)
	}
	c.ReaderEnhance = "unknown"
	if got := c.readerEnhance(); got != enhanceOff {
		t.Fatalf("An unknown value should fall back to %q; got %q", enhanceOff, got)
	}

	dir := t.TempDir()
	a := newApp(loadConfig(dir), nil, func(fn func()) { fn() })
	a.setEnhance(enhanceLanczos)
	if got := loadConfig(dir).readerEnhance(); got != enhanceLanczos {
		t.Fatalf("Could not save lanczos: %q", got)
	}
	a.setSharpen(true)
	reloaded := loadConfig(dir)
	if reloaded.readerEnhance() != enhanceLanczos || !reloaded.readerSharpen() {
		t.Fatalf("Could not save independent sharpening: (%q, %v)", reloaded.readerEnhance(), reloaded.readerSharpen())
	}

	// Read legacy readerEnhance="sharpen" as Lanczos plus sharpening.
	legacy := newApp(&config{path: a.cfg.path, ReaderEnhance: enhanceSharpen}, nil, func(fn func()) { fn() })
	if legacy.cfg.readerEnhance() != enhanceLanczos || !legacy.cfg.readerSharpen() {
		t.Fatalf("Legacy sharpen setting was not mapped for compatibility: (%q, %v)", legacy.cfg.readerEnhance(), legacy.cfg.readerSharpen())
	}
	legacy.setSharpen(false)
	if legacy.cfg.readerEnhance() != enhanceLanczos || legacy.cfg.readerSharpen() {
		t.Fatalf("Could not turn off the legacy sharpen option: (%q, %v)", legacy.cfg.readerEnhance(), legacy.cfg.readerSharpen())
	}

	a.setSharpen(false)
	a.setEnhance(enhanceOff)
	saved := loadConfig(dir)
	if saved.readerEnhance() != enhanceOff || saved.ReaderEnhance != "" || saved.ReaderSharpen {
		t.Fatalf("Switching back to Off did not clear the fields: method=%q raw=%q sharpen=%v", saved.readerEnhance(), saved.ReaderEnhance, saved.ReaderSharpen)
	}
}

func stepEdgeBitmap(w, h int) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := uint8(240)
			if x < w/2 {
				v = 20
			}
			img.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	return ui.NewBitmap(img)
}

func splitColorBitmap(w, h int) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 255, A: 255})
			}
		}
	}
	return ui.NewBitmap(img)
}

func solidBitmap(w, h int, col color.RGBA) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, col)
		}
	}
	return ui.NewBitmap(img)
}

func TestEnhanceShaderLanczosUpscaleDownscaleAndCAS(t *testing.T) {
	fullEnhance(t)
	src := stepEdgeBitmap(16, 16)

	// For 16×16 to 32×32 upscaling, preserve flat colors, avoid black borders from out-of-bounds reads, and sharpen the center boundary relative to bilinear.
	renderMode := func(useShader, withCAS bool, dstW, dstH int) *image.RGBA {
		tt := ui.NewTester(func() {
			if !useShader {
				ui.Image(src).Fit(ui.Contain).Style(style.Width(float32(dstW)), style.Height(float32(dstH)))
				return
			}
			el := ui.Box().Style(style.Width(float32(dstW)), style.Height(float32(dstH))).Draw(func(p *ui.Painter, r ui.Rect) {
				paintEnhancedImage(p, r, src, ui.Rect{}, false, pageTone{})
			})
			if withCAS {
				el.Effect(enhanceCASEffect{sharpness: enhanceCASSharpness})
			}
		}, float32(dstW), float32(dstH))
		return tt.Image()
	}

	biImg := renderMode(false, false, 32, 32)
	lzImg := renderMode(true, false, 32, 32)
	casImg := renderMode(true, true, 32, 32)

	// The edge pixels must not form black borders: alpha stays 255, with brightness near 20 on the left and 240 on the right.
	for _, px := range [][2]int{{0, 0}, {0, 31}, {1, 16}} {
		c := lzImg.RGBAAt(px[0], px[1])
		if c.A != 255 || math.Abs(float64(c.R)-20) > 4 {
			t.Fatalf("unexpected Lanczos pixel at the left edge %v: %v", px, c)
		}
	}
	for _, px := range [][2]int{{31, 0}, {31, 31}, {30, 16}} {
		c := lzImg.RGBAAt(px[0], px[1])
		if c.A != 255 || math.Abs(float64(c.R)-240) > 4 {
			t.Fatalf("unexpected Lanczos pixel at the right edge %v: %v", px, c)
		}
	}

	// At the center transition (x=15..16), Lanczos3 should yield a greater contrast than bilinear, and CAS should be at least as strong as Lanczos.
	biStep := int(biImg.RGBAAt(16, 16).R) - int(biImg.RGBAAt(15, 16).R)
	lzStep := int(lzImg.RGBAAt(16, 16).R) - int(lzImg.RGBAAt(15, 16).R)
	casStep := int(casImg.RGBAAt(16, 16).R) - int(casImg.RGBAAt(15, 16).R)
	if lzStep <= biStep {
		t.Fatalf("Lanczos3 edge contrast (%d) should exceed bilinear edge contrast (%d)", lzStep, biStep)
	}
	if casStep < lzStep {
		t.Fatalf("Edge contrast after CAS sharpening (%d) should not be below Lanczos3 alone (%d)", casStep, lzStep)
	}

	// Downscaling from 16×16 to 10×10 should also sample correctly without black borders.
	downImg := renderMode(true, false, 10, 10)
	if c := downImg.RGBAAt(0, 5); c.A != 255 || math.Abs(float64(c.R)-20) > 4 {
		t.Fatalf("unexpected left edge after downscaling: %v", c)
	}
	if c := downImg.RGBAAt(9, 5); c.A != 255 || math.Abs(float64(c.R)-240) > 4 {
		t.Fatalf("unexpected right edge after downscaling: %v", c)
	}

	// After CAS, the one-pixel border of a solid-color image should retain its original color.
	flat := solidBitmap(12, 12, color.RGBA{R: 180, G: 180, B: 180, A: 255})
	flatCAS := ui.NewTester(func() {
		ui.Box().Style(style.Width(24), style.Height(24)).Draw(func(p *ui.Painter, r ui.Rect) {
			paintEnhancedImage(p, r, flat, ui.Rect{}, false, pageTone{})
		}).Effect(enhanceCASEffect{sharpness: enhanceCASSharpness})
	}, float32(24), float32(24)).Image()
	for _, px := range [][2]int{{0, 0}, {23, 0}, {0, 23}, {23, 23}, {12, 12}} {
		c := flatCAS.RGBAAt(px[0], px[1])
		if c != (color.RGBA{R: 180, G: 180, B: 180, A: 255}) {
			t.Fatalf("CAS shifted pixel %v in a solid-color image: %v", px, c)
		}
	}
}

func TestEnhanceShaderHalfImageClampsSeam(t *testing.T) {
	fullEnhance(t)
	bmp := splitColorBitmap(20, 10) // The left half is solid red and the right half is solid blue.
	p := page{num: 0, image: bmp}
	a := &app{cfg: &config{ReaderEnhance: enhanceLanczos}}
	a.reader = &reader{mode: "ltr", path: []step{{}}, pages: []page{p}}

	tt := ui.NewTester(func() {
		a.halfImage(p, 0, nil).Style(style.Width(20), style.Height(10))
	}, float32(20), float32(10))
	img := tt.Image()
	for x := range 20 {
		c := img.RGBAAt(x, 5)
		if c.B > 0 || c.R < 250 {
			t.Fatalf("Left half of the wide page shows blue bleed from the right half or distortion at x=%d: %v", x, c)
		}
	}
}

func TestEnhanceFallbackDrawsWithoutGPU(t *testing.T) {
	setForTest(t, &enhanceShaderOnCPU, false)

	bmp := solidBitmap(8, 8, color.RGBA{R: 40, G: 180, B: 90, A: 255})
	img := ui.NewTester(func() {
		ui.Box().Style(style.Width(16), style.Height(16)).Draw(func(p *ui.Painter, r ui.Rect) {
			paintEnhancedImage(p, r, bmp, ui.Rect{}, true, pageTone{})
		}).Effect(enhanceCASEffect{sharpness: enhanceCASSharpness})
	}, float32(16), float32(16)).Image()
	if c := img.RGBAAt(8, 8); c != (color.RGBA{R: 40, G: 180, B: 90, A: 255}) {
		t.Fatalf("incorrect drawing color in the fast CPU fallback: %v", c)
	}
}

func TestReaderEnhancePanelAndHoldOCompareOriginal(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })

	// When disabled by default, hide the hold-O hint and do not enter comparison mode on O.
	h.tt.KeyPress(0, ui.KeyO)
	h.tt.Frame()
	if h.a.reader.compareOrig || h.tt.HasText(zh.ReaderComparingOriginal()) {
		t.Fatal("Holding O with enhancement off should not show the original comparison")
	}
	h.tt.KeyUp(0, ui.KeyO)
	h.tt.Frame()

	// Select Crisp scaling in reader settings.
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabPicture())
	picker := zh.SettingsPickerAria(zh.ReaderEnhance(), zh.ReaderEnhanceOff())
	h.until("settings panel", func() bool { return h.tt.HasText(picker) })
	pickMenu(h, picker, zh.ReaderEnhanceLanczos())
	h.until("toggle takes effect", func() bool { return h.a.rc().readerEnhance() == enhanceLanczos })
	if !h.tt.HasText(zh.ReaderEnhanceHint()) {
		t.Fatalf("The panel should show the shortcut hint when enhancement is enabled; visible text: %q", h.tt.Texts())
	}
	panelClick(h, zh.ReaderEnhanceSharpen())
	h.until("independent sharpening option applied", func() bool { return h.a.rc().readerSharpen() && h.a.activeSharpen() })

	// O must not trigger original-image comparison while the popover is open.
	h.tt.KeyPress(0, ui.KeyO)
	h.tt.Frame()
	if h.a.reader.compareOrig {
		t.Fatal("Holding O with the settings overlay open should not show the original comparison")
	}
	h.tt.KeyUp(0, ui.KeyO)

	// After closing settings, holding O shows the original image and releasing it restores the enhanced image.
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.until("panel closed", func() bool { return h.a.reader.pop == popNone })
	h.tt.KeyPress(0, ui.KeyO)
	h.tt.Frame()
	if !h.a.reader.compareOrig || !h.tt.HasText(zh.ReaderComparingOriginal()) {
		t.Fatalf("Holding O did not display the original comparison state: compareOrig=%v texts=%q", h.a.reader.compareOrig, h.tt.Texts())
	}
	if got := h.a.activeEnhance(); got != enhanceOff || h.a.activeSharpen() {
		t.Fatalf("Enhancement and sharpening should be off while O is held; got (%q, %v)", got, h.a.activeSharpen())
	}
	h.tt.KeyUp(0, ui.KeyO)
	h.tt.Frame()
	if h.a.reader.compareOrig || h.tt.HasText(zh.ReaderComparingOriginal()) {
		t.Fatal("The enhanced image did not return after releasing O")
	}
	if got := h.a.activeEnhance(); got != enhanceLanczos || !h.a.activeSharpen() {
		t.Fatalf("Releasing O should restore (%q, true); got (%q, %v)", enhanceLanczos, got, h.a.activeSharpen())
	}
}

func TestReadSettingsEnhanceSaves(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabRead())
	enhance := zh.SettingsPickerAria(zh.SettingsReaderEnhance(), zh.ReaderEnhanceOff())
	scrollInto(h, enhance)
	pickMenu(h, enhance, zh.ReaderEnhanceLanczos())
	scrollInto(h, zh.SettingsReaderSharpen())
	h.clickSettingControl(zh.SettingsReaderSharpen())
	saved := savedConfig(h)
	if saved.readerEnhance() != enhanceLanczos || !saved.readerSharpen() {
		t.Fatalf("Settings did not save image enhancement or sharpening: (%q, %v)", saved.readerEnhance(), saved.readerSharpen())
	}
}

func TestSwipeKeepsAIImageAndRestoresFilters(t *testing.T) {
	fullEnhance(t)
	cfg := &config{ReaderEnhance: enhanceAI, ReaderSharpen: true}
	p := page{image: solidBitmap(4, 4, color.RGBA{G: 255, A: 255}), upscaled: splitColorBitmap(8, 8), aspect: 1}
	r := &reader{cfg: cfg, mode: "ltr", zoom: 1, viewW: 16, viewH: 16, path: []step{{}}, pages: []page{p, p}}
	r.pages[1].num = 1
	a := &app{cfg: cfg, reader: r}
	tt := ui.NewTester(func() { a.pagedView(func() bool { return false }) }, 16, 16)
	edge := func(img *image.RGBA, x int) color.RGBA { return img.RGBAAt(x, 8) }
	still := edge(tt.Image(), 7)
	plain := ui.NewTester(func() {
		ui.Image(p.upscaled).Fit(ui.Contain).Style(style.Width(16), style.Height(16))
	}, 16, 16)
	want := edge(plain.Image(), 7)
	if still == want {
		t.Fatalf("The test image does not distinguish the two sampling modes: %v", still)
	}
	act(func() {
		r.swipe = pageSwipe{down: true, kind: swipePage, drag: -4, last: testerNow(tt)}
	})()
	tt.Frame()
	if got := edge(tt.Image(), 3); got != want {
		t.Errorf("The upscaled image should use standard sampling while following the swipe; got %v, want %v", got, want)
	}
	act(func() { a.releaseSwipe(testerNow(tt), testerNow(tt), true) })()
	tt.Frame()
	tt.Advance(swipeSettle)
	if got := edge(tt.Image(), 7); got != still {
		t.Errorf("Filters were not restored after the overscroll settled; got %v, want %v", got, still)
	}
}

func TestFilterPreviewSamplesAIWithoutSharpen(t *testing.T) {
	fullEnhance(t)
	cfg := &config{ReaderEnhance: enhanceAI, ReaderSharpen: true}
	look := cfg.look(false)
	col := color.RGBA{R: 181, G: 122, B: 63, A: 255}
	p := page{image: splitColorBitmap(4, 4), look: look, upscaled: solidBitmap(8, 8, col), upscaleLook: look}
	r := &reader{cfg: cfg, path: []step{{}}, pages: []page{p}, look: look}
	a := &app{reader: r, cfg: cfg}
	tt := ui.NewTester(func() {
		a.pageImage(p, "test", nil).Style(style.Width(4), style.Height(4))
	}, 4, 4)
	for _, tone := range []pageTone{{60, 0}, {100, 55}, {75, 30}} {
		act(func() { a.previewFilters(tone.bright, tone.warm) })()
		tt.Frame()
		pix := []byte{col.R, col.G, col.B, col.A}
		applyFilters(pix, pageLook{bright: tone.bright, warm: tone.warm})
		got := tt.Image().RGBAAt(2, 2)
		for i, v := range []byte{got.R, got.G, got.B, got.A} {
			if math.Abs(float64(v)-float64(pix[i])) > 1 {
				t.Fatalf("preview %v: got %v, want %v", tone, got, pix)
			}
		}
	}
}

func TestZoomKeepsAIImageAndRestoresFilters(t *testing.T) {
	fullEnhance(t)
	for _, layout := range []string{"single", "double", "half"} {
		t.Run(layout, func(t *testing.T) {
			w := map[string]int{"single": 8, "double": 4, "half": 16}[layout]
			img := image.NewRGBA(image.Rect(0, 0, w, 8))
			for y := range 8 {
				for x := range w {
					img.SetRGBA(x, y, color.RGBA{R: uint8(y%2) * 255, A: 255})
				}
			}
			ai := ui.NewBitmap(img)
			newView := func(plain bool) (*app, *ui.Tester) {
				cfg := &config{ReaderEnhance: enhanceAI, ReaderSharpen: true, ReaderSplit: layout == "half", ReaderOffset: "off"}
				p := page{image: solidBitmap(w/2, 4, color.RGBA{G: 255, A: 255}), upscaled: ai, aspect: float32(w) / 8, orig: float32(w) / 8}
				if plain {
					cfg.ReaderEnhance = enhanceOff
					p.image = ai
				}
				r := &reader{cfg: cfg, mode: "ltr", twoUp: layout == "double", zoom: 1, viewW: 16, viewH: 16, path: []step{{}}, pages: []page{p, p}}
				r.pages[1].num = 1
				a := &app{cfg: cfg, reader: r}
				return a, ui.NewTester(func() { a.pagedView(func() bool { return false }) }, 16, 16)
			}
			a, tt := newView(false)
			ref, plain := newView(true)
			still := tt.Image()
			if bytes.Equal(still.Pix, plain.Image().Pix) {
				t.Fatal("The test image does not distinguish the two sampling modes")
			}
			check := func(step string) {
				t.Helper()
				if !bytes.Equal(tt.Image().Pix, plain.Image().Pix) {
					t.Errorf("%s did not draw the upscaled image using standard sampling", step)
				}
			}
			for _, step := range []string{"放大", "缩回"} {
				act(func() {
					a.toggleZoom(8, 8, testerNow(tt))
					ref.toggleZoom(8, 8, testerNow(plain))
				})()
				tt.Frame()
				plain.Frame()
				check(step)
				tt.Advance(zoomGlideTime)
				plain.Advance(zoomGlideTime)
				if bytes.Equal(tt.Image().Pix, plain.Image().Pix) {
					t.Errorf("Filters were not restored when %s ended", step)
				}
			}
			if !bytes.Equal(tt.Image().Pix, still.Pix) {
				t.Error("Idle image quality did not return after zooming back out")
			}
			for _, view := range []*ui.Tester{tt, plain} {
				view.Pinch(ui.Point{X: 8, Y: 8}, 1.25)
			}
			check("pinch gesture")
			tt.Advance(zoomGlideTime)
			if bytes.Equal(tt.Image().Pix, plain.Image().Pix) {
				t.Error("Filters were not restored when the pinch gesture ended")
			}
			for _, view := range []*ui.Tester{tt, plain} {
				view.SendScroll(ui.Point{X: 8, Y: 8}, ui.ScrollEvent{Mods: zoomMods(), DY: 1})
			}
			check("mouse wheel")
			tt.Advance(zoomGlideTime)
			if !bytes.Equal(tt.Image().Pix, still.Pix) {
				t.Error("Idle image quality did not return after consecutive zooms")
			}
		})
	}
}

func TestReaderSettingsReuseEnhancedPage(t *testing.T) {
	fullEnhance(t)
	cfg := &config{ReaderEnhance: enhanceAI}
	p := page{image: splitColorBitmap(4, 4), upscaled: splitColorBitmap(8, 8)}
	r := &reader{cfg: cfg, pages: []page{p}, path: []step{{}}}
	a := &app{cfg: cfg, reader: r}
	tt := ui.NewTester(func() {
		a.pageImage(p, "test", nil).Style(style.Width(16), style.Height(16))
		ui.Box().Style(style.Width(4), style.Height(4), style.X(live(func() float32 { return float32(a.readerTab) })))
	}, 24, 24)
	before := tt.Image().RGBAAt(7, 8)
	initial := tt.Stats().Layers
	act(func() { r.pop = popSettings })()
	tt.Frame()
	layers := tt.Stats().Layers
	if layers == initial || tt.Image().RGBAAt(7, 8) != before {
		t.Fatal("Opening settings should cache the page without changing its sampling")
	}
	for _, tab := range []int{1, 2, 0} {
		act(func() { a.readerTab = tab })()
		tt.Frame()
		if tt.Stats().Layers != layers {
			t.Fatal("Switching tabs repainted the enhanced layer")
		}
	}
	green := color.RGBA{G: 255, A: 255}
	next := solidBitmap(8, 8, green)
	act(func() { r.pages[0].upscaled = next })()
	tt.Frame()
	if got := tt.Image().RGBAAt(7, 8); got != green {
		t.Fatalf("Stale page after upscale completed: %v", got)
	}
}

// Opening and closing the page menu dims the other page and animates glass above both; neither may resample an enhanced page.
func TestReaderPageMenuReusesEnhancedPages(t *testing.T) {
	for _, sharp := range []bool{false, true} {
		t.Run(fmt.Sprintf("sharpen=%v", sharp), func(t *testing.T) {
			fullEnhance(t)
			cfg := &config{ReaderEnhance: enhanceAI, ReaderSharpen: sharp, ReaderOffset: "off"}
			red, green := color.RGBA{R: 200, A: 255}, color.RGBA{G: 200, A: 255}
			one := page{image: solidBitmap(4, 8, red), upscaled: solidBitmap(8, 16, red), aspect: 0.5}
			two := page{num: 1, image: solidBitmap(4, 8, green), upscaled: solidBitmap(8, 16, green), aspect: 0.5}
			r := &reader{cfg: cfg, mode: "ltr", twoUp: true, zoom: 1, viewW: 32, viewH: 32, path: []step{{}}, pages: []page{one, two}}
			a := &app{cfg: cfg, reader: r}
			if len(r.spread()) != 2 {
				t.Fatalf("The test needs a two-page spread, got %v", r.spread())
			}
			tt := ui.NewTester(func() { a.pagedView(func() bool { return false }) }, 32, 32)
			tt.Frame()
			before, layers := tt.Image(), tt.Stats().Layers
			left, right := before.RGBAAt(8, 16), before.RGBAAt(24, 16)

			act(func() { a.menu = &popMenu{key: pageMenuKey{page: r.key(two), one: true}} })()
			tt.Frame()
			open := tt.Image()
			if got := open.RGBAAt(8, 16); got == left {
				t.Errorf("The other page was not dimmed: %v", got)
			}
			if got := open.RGBAAt(24, 16); got != right {
				t.Errorf("The clicked page changed: got %v, want %v", got, right)
			}
			if got := tt.Stats().Layers; got != layers {
				t.Errorf("Opening the page menu rendered %d page layers again", got-layers)
			}

			act(func() { a.menu = nil })()
			tt.Frame()
			if got := tt.Image().RGBAAt(8, 16); got != left {
				t.Errorf("The dimmed page did not recover: got %v, want %v", got, left)
			}
			if got := tt.Stats().Layers; got != layers {
				t.Errorf("Closing the page menu rendered %d page layers again", got-layers)
			}
			if layers == 0 {
				t.Error("The resting spread should keep its enhanced pages in layers")
			}
		})
	}
}

// Panning redraws the page on every event, so it must draw as cheaply as a zoom does: no filters and no layer until it stops.
func TestPanSkipsFiltersUntilItStops(t *testing.T) {
	setup := func(t *testing.T) (*app, *ui.Tester, func() bool) {
		fullEnhance(t)
		img := image.NewRGBA(image.Rect(0, 0, 8, 8))
		for y := range 8 {
			for x := range 8 {
				img.SetRGBA(x, y, color.RGBA{R: uint8(y%2) * 255, A: 255})
			}
		}
		ai := ui.NewBitmap(img)
		newView := func(mode string) (*app, *ui.Tester) {
			cfg := &config{ReaderEnhance: mode, ReaderSharpen: mode != enhanceOff, ReaderOffset: "off"}
			p := page{image: ai, upscaled: ai, aspect: 1}
			r := &reader{cfg: cfg, mode: "ltr", zoom: 1.2, viewW: 64, viewH: 64, path: []step{{}}, pages: []page{p, p}}
			r.pages[1].num = 1
			a := &app{cfg: cfg, reader: r}
			return a, ui.NewTester(func() { a.pagedView(func() bool { return false }) }, 64, 64)
		}
		a, tt := newView(enhanceAI)
		ref, plain := newView(enhanceOff)
		filtered := func() bool {
			act(func() { ref.reader.panX, ref.reader.panY = a.reader.panX, a.reader.panY })()
			plain.Frame()
			return !bytes.Equal(tt.Image().Pix, plain.Image().Pix)
		}
		if !filtered() {
			t.Fatal("The test image does not distinguish the two sampling modes")
		}
		return a, tt, filtered
	}
	at := ui.Point{X: 32, Y: 32}
	check := func(t *testing.T, step string, got, want bool) {
		t.Helper()
		if got != want {
			t.Errorf("%s: filters on = %v, want %v", step, got, want)
		}
	}
	scroll := func(tt *ui.Tester, phase ui.ScrollPhase, dy float32) {
		tt.SendScroll(at, ui.ScrollEvent{DY: dy, Precise: true, Phase: phase})
	}
	t.Run("trackpad", func(t *testing.T) {
		a, tt, filtered := setup(t)
		scroll(tt, ui.ScrollBegan, 0)
		check(t, "fingers down", filtered(), true)
		layers := tt.Stats().Layers
		for range 5 {
			scroll(tt, ui.ScrollMoved, 0.3)
		}
		if a.reader.panY == 0 {
			t.Fatal("The gesture did not pan")
		}
		check(t, "panning", filtered(), false)
		if n := tt.Stats().Layers - layers; n != 0 {
			t.Errorf("Panning rendered %d layers", n)
		}
		tt.Advance(time.Second)
		check(t, "fingers resting", filtered(), false)
		scroll(tt, ui.ScrollEnded, 0)
		tt.SendScroll(at, ui.ScrollEvent{DY: 0.3, Precise: true, Momentum: true})
		check(t, "momentum", filtered(), false)
		tt.Advance(200 * time.Millisecond)
		check(t, "stopped", filtered(), true)
	})
	t.Run("unphased", func(t *testing.T) {
		_, tt, filtered := setup(t)
		tt.Wheel(at, 0, 0.5, true, 0)
		check(t, "panning", filtered(), false)
		tt.Advance(200 * time.Millisecond)
		check(t, "stopped", filtered(), true)
	})
	t.Run("drag", func(t *testing.T) {
		a, tt, filtered := setup(t)
		tt.Press(at, 0)
		check(t, "pressed", filtered(), true)
		tt.MoveTo(ui.Point{X: 32, Y: 28})
		if a.reader.panY == 0 {
			t.Fatal("The drag did not pan")
		}
		check(t, "dragging", filtered(), false)
		tt.Advance(time.Second)
		check(t, "holding still", filtered(), false)
		tt.Release(ui.Point{X: 32, Y: 28})
		tt.Advance(200 * time.Millisecond)
		check(t, "released", filtered(), true)
	})
}

// The page scales on every frame of the opening. Filtering it then would render its layer again each time.
func TestReaderOpensBeforeFiltering(t *testing.T) {
	heavyTest(t)
	fullEnhance(t)
	h := motionHarness(t)
	h.a.cfg.ReaderEnhance, h.a.cfg.ReaderSharpen = enhanceAI, true
	h.click(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.expanding()
	r := h.a.reader
	h.until("first page", func() bool { return len(r.pages) > 0 && r.pages[0].image != nil })
	green := color.RGBA{G: 255, A: 255}
	act(func() {
		r.pages[0].upscaled, r.pages[0].upscaleLook, r.pages[0].upscaleDone = solidBitmap(200, 300, green), r.look, true
		h.a.motion.start = testerNow(h.tt)
	})()
	h.tt.Frame()
	layers, frames := h.tt.Stats().Layers, 0
	for h.a.motion != nil {
		if got := h.a.displayPageBitmap(r.pages[0], enhanceAI); got != r.pages[0].image {
			t.Fatal("The upscaled page replaced the original while opening")
		}
		h.tt.Advance(40 * time.Millisecond)
		frames++
	}
	if frames < 5 {
		t.Fatalf("The opening took only %d frames", frames)
	}
	// Landing renders the page's layer, and the controls that come up bring theirs.
	if n := int(h.tt.Stats().Layers - layers); n >= frames {
		t.Errorf("Opening rendered %d layers over %d frames", n, frames)
	}
	h.tt.Frame()
	if got := h.a.displayPageBitmap(r.pages[0], enhanceAI); got != r.pages[0].upscaled {
		t.Error("The upscaled page did not show after opening")
	}
	img := h.tt.Image()
	if got := img.RGBAAt(img.Rect.Dx()/2, img.Rect.Dy()/2); got != green {
		t.Errorf("After opening, the page center is %v, want the upscaled page %v", got, green)
	}
}
