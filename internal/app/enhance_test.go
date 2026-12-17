package app

import (
	"bytes"
	"github.com/egoist/mygo/style"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func fullEnhance(t *testing.T) {
	t.Helper()
	setForTest(t, &enhanceShaderOnCPU, true)
}

func TestReaderEnhanceConfigDefaultsAndSave(t *testing.T) {
	var c config
	if got := c.readerEnhance(); got != enhanceOff || c.readerSharpen() {
		t.Fatalf("默认增强档位 = (%q, %v)，期望 (%q, false)", got, c.readerSharpen(), enhanceOff)
	}
	c.ReaderEnhance = "unknown"
	if got := c.readerEnhance(); got != enhanceOff {
		t.Fatalf("未知值应回退到 %q，实际 %q", enhanceOff, got)
	}

	dir := t.TempDir()
	a := newApp(loadConfig(dir), nil, func(fn func()) { fn() })
	a.setEnhance(enhanceLanczos)
	if got := loadConfig(dir).readerEnhance(); got != enhanceLanczos {
		t.Fatalf("保存 lanczos 失败：%q", got)
	}
	a.setSharpen(true)
	reloaded := loadConfig(dir)
	if reloaded.readerEnhance() != enhanceLanczos || !reloaded.readerSharpen() {
		t.Fatalf("保存独立锐化失败：(%q, %v)", reloaded.readerEnhance(), reloaded.readerSharpen())
	}

	// 旧配置里的 readerEnhance="sharpen" 应平滑兼容为 lanczos + sharpen
	legacy := newApp(&config{path: a.cfg.path, ReaderEnhance: enhanceSharpen}, nil, func(fn func()) { fn() })
	if legacy.cfg.readerEnhance() != enhanceLanczos || !legacy.cfg.readerSharpen() {
		t.Fatalf("旧配置 sharpen 未兼容映射：(%q, %v)", legacy.cfg.readerEnhance(), legacy.cfg.readerSharpen())
	}
	legacy.setSharpen(false)
	if legacy.cfg.readerEnhance() != enhanceLanczos || legacy.cfg.readerSharpen() {
		t.Fatalf("关闭旧 sharpen 开关失败：(%q, %v)", legacy.cfg.readerEnhance(), legacy.cfg.readerSharpen())
	}

	a.setSharpen(false)
	a.setEnhance(enhanceOff)
	saved := loadConfig(dir)
	if saved.readerEnhance() != enhanceOff || saved.ReaderEnhance != "" || saved.ReaderSharpen {
		t.Fatalf("切回关闭未清空字段：method=%q raw=%q sharpen=%v", saved.readerEnhance(), saved.ReaderEnhance, saved.ReaderSharpen)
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

	// 放大（16x16 -> 32x32）：验证纯色区保真、边缘无越界黑边且中间边界锐于双线性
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

	// 边缘像素不能是黑边（alpha=255，左侧亮度接近20，右侧接近240）
	for _, px := range [][2]int{{0, 0}, {0, 31}, {1, 16}} {
		c := lzImg.RGBAAt(px[0], px[1])
		if c.A != 255 || math.Abs(float64(c.R)-20) > 4 {
			t.Fatalf("Lanczos 左侧边缘 %v 像素异常：%v", px, c)
		}
	}
	for _, px := range [][2]int{{31, 0}, {31, 31}, {30, 16}} {
		c := lzImg.RGBAAt(px[0], px[1])
		if c.A != 255 || math.Abs(float64(c.R)-240) > 4 {
			t.Fatalf("Lanczos 右侧边缘 %v 像素异常：%v", px, c)
		}
	}

	// 中心跳变处（x=15..16）Lanczos3 跳变差值应大于 Bilinear，CAS 不低于 Lanczos
	biStep := int(biImg.RGBAAt(16, 16).R) - int(biImg.RGBAAt(15, 16).R)
	lzStep := int(lzImg.RGBAAt(16, 16).R) - int(lzImg.RGBAAt(15, 16).R)
	casStep := int(casImg.RGBAAt(16, 16).R) - int(casImg.RGBAAt(15, 16).R)
	if lzStep <= biStep {
		t.Fatalf("Lanczos3 边缘对比度(%d)应大于双线性(%d)", lzStep, biStep)
	}
	if casStep < lzStep {
		t.Fatalf("CAS 锐化后边缘对比度(%d)不应低于纯 Lanczos3(%d)", casStep, lzStep)
	}

	// 缩小（16x16 -> 10x10）也应正常采样且四边无黑框
	downImg := renderMode(true, false, 10, 10)
	if c := downImg.RGBAAt(0, 5); c.A != 255 || math.Abs(float64(c.R)-20) > 4 {
		t.Fatalf("缩小左缘异常：%v", c)
	}
	if c := downImg.RGBAAt(9, 5); c.A != 255 || math.Abs(float64(c.R)-240) > 4 {
		t.Fatalf("缩小右缘异常：%v", c)
	}

	// 纯色图经 CAS 后四边 1px 应保持原色无黑边
	flat := solidBitmap(12, 12, color.RGBA{R: 180, G: 180, B: 180, A: 255})
	flatCAS := ui.NewTester(func() {
		ui.Box().Style(style.Width(24), style.Height(24)).Draw(func(p *ui.Painter, r ui.Rect) {
			paintEnhancedImage(p, r, flat, ui.Rect{}, false, pageTone{})
		}).Effect(enhanceCASEffect{sharpness: enhanceCASSharpness})
	}, float32(24), float32(24)).Image()
	for _, px := range [][2]int{{0, 0}, {23, 0}, {0, 23}, {23, 23}, {12, 12}} {
		c := flatCAS.RGBAAt(px[0], px[1])
		if c != (color.RGBA{R: 180, G: 180, B: 180, A: 255}) {
			t.Fatalf("纯色经 CAS 后像素 %v 发生偏移：%v", px, c)
		}
	}
}

func TestEnhanceShaderHalfImageClampsSeam(t *testing.T) {
	fullEnhance(t)
	bmp := splitColorBitmap(20, 10) // 左半纯红，右半纯蓝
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
			t.Fatalf("宽页左半在 x=%d 处混入右半蓝色或失真：%v", x, c)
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
		t.Fatalf("CPU 快速降级路径绘制颜色不对：%v", c)
	}
}

func TestReaderEnhancePanelAndHoldOCompareOriginal(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("第一页载入", func() bool { return h.a.reader.pages[0].image != nil })

	// 默认关闭时不显示按住 O 提示，按住 O 也不触发对比态
	h.tt.KeyPress(0, ui.KeyO)
	h.tt.Frame()
	if h.a.reader.compareOrig || h.tt.HasText(zh.ReaderComparingOriginal()) {
		t.Fatal("关闭画面增强时按住 O 不应触发对比原图")
	}
	h.tt.KeyUp(0, ui.KeyO)
	h.tt.Frame()

	// 在阅读器设置面板切换为「清晰缩放」
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabPicture())
	picker := zh.SettingsPickerAria(zh.ReaderEnhance(), zh.ReaderEnhanceOff())
	h.until("设置面板", func() bool { return h.tt.HasText(picker) })
	pickMenu(h, picker, zh.ReaderEnhanceLanczos())
	h.until("切换生效", func() bool { return h.a.cfg.readerEnhance() == enhanceLanczos })
	if !h.tt.HasText(zh.ReaderEnhanceHint()) {
		t.Fatalf("开启增强后面板应显示按键提示；界面文字 %q", h.tt.Texts())
	}
	panelClick(h, zh.ReaderEnhanceSharpen())
	h.until("独立锐化开关生效", func() bool { return h.a.cfg.readerSharpen() && h.a.activeSharpen() })

	// 弹层开着时按 O 不触发对比原图
	h.tt.KeyPress(0, ui.KeyO)
	h.tt.Frame()
	if h.a.reader.compareOrig {
		t.Fatal("设置弹层打开时按住 O 不应触发对比原图")
	}
	h.tt.KeyUp(0, ui.KeyO)

	// 关掉设置面板后按住 O 切到原图、松开恢复
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.until("面板关闭", func() bool { return h.a.reader.pop == popNone })
	h.tt.KeyPress(0, ui.KeyO)
	h.tt.Frame()
	if !h.a.reader.compareOrig || !h.tt.HasText(zh.ReaderComparingOriginal()) {
		t.Fatalf("按住 O 未显示原图对比状态：compareOrig=%v texts=%q", h.a.reader.compareOrig, h.tt.Texts())
	}
	if got := h.a.activeEnhance(); got != enhanceOff || h.a.activeSharpen() {
		t.Fatalf("按住 O 期间应关闭增强与锐化，实际 (%q, %v)", got, h.a.activeSharpen())
	}
	h.tt.KeyUp(0, ui.KeyO)
	h.tt.Frame()
	if h.a.reader.compareOrig || h.tt.HasText(zh.ReaderComparingOriginal()) {
		t.Fatal("松开 O 后未恢复增强画面")
	}
	if got := h.a.activeEnhance(); got != enhanceLanczos || !h.a.activeSharpen() {
		t.Fatalf("松开 O 后应恢复 (%q, true)，实际 (%q, %v)", enhanceLanczos, got, h.a.activeSharpen())
	}
}

func TestReadSettingsEnhanceSaves(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabRead())
	enhance := zh.SettingsPickerAria(zh.SettingsReaderEnhance(), zh.ReaderEnhanceOff())
	scrollInto(h, enhance)
	pickMenu(h, enhance, zh.ReaderEnhanceLanczos())
	scrollInto(h, zh.SettingsReaderSharpen())
	h.clickSettingControl(zh.SettingsReaderSharpen())
	saved := savedConfig(h)
	if saved.readerEnhance() != enhanceLanczos || !saved.readerSharpen() {
		t.Fatalf("设置页未保存画面增强或锐化：(%q, %v)", saved.readerEnhance(), saved.readerSharpen())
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
		t.Fatalf("测试图无法区分两种采样方式 %v", still)
	}
	act(func() {
		r.swipe = pageSwipe{down: true, kind: swipePage, drag: -4, last: testerNow(tt)}
	})()
	tt.Frame()
	if got := edge(tt.Image(), 3); got != want {
		t.Errorf("跟手时应普通采样超分图，得到 %v，期望 %v", got, want)
	}
	act(func() { a.releaseSwipe(testerNow(tt), testerNow(tt), true) })()
	tt.Frame()
	tt.Advance(swipeSettle)
	if got := edge(tt.Image(), 7); got != still {
		t.Errorf("回弹结束未恢复滤镜，得到 %v，期望 %v", got, still)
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
				t.Fatalf("预览 %v 得到 %v，期望 %v", tone, got, pix)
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
				t.Fatal("测试图无法区分两种采样方式")
			}
			check := func(step string) {
				t.Helper()
				if !bytes.Equal(tt.Image().Pix, plain.Image().Pix) {
					t.Errorf("%s 未用普通采样绘制超分图", step)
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
					t.Errorf("%s结束未恢复滤镜", step)
				}
			}
			if !bytes.Equal(tt.Image().Pix, still.Pix) {
				t.Error("缩回后未恢复静止画质")
			}
			for _, view := range []*ui.Tester{tt, plain} {
				view.Pinch(ui.Point{X: 8, Y: 8}, 1.25)
			}
			check("捏合")
			tt.Advance(zoomGlideTime)
			if bytes.Equal(tt.Image().Pix, plain.Image().Pix) {
				t.Error("捏合结束未恢复滤镜")
			}
			for _, view := range []*ui.Tester{tt, plain} {
				view.SendScroll(ui.Point{X: 8, Y: 8}, ui.ScrollEvent{Mods: zoomMods(), DY: 1})
			}
			check("滚轮")
			tt.Advance(zoomGlideTime)
			if !bytes.Equal(tt.Image().Pix, still.Pix) {
				t.Error("连续缩放后未恢复静止画质")
			}
		})
	}
}
