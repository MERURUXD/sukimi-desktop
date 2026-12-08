package main

import (
	"image"
	"image/color"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

func fullGlass(t *testing.T) {
	setForTest(t, &glassShaderOnCPU, true)
}

func samplePointClips(pts ...image.Point) []ui.Rect {
	seen := make(map[image.Point]struct{}, len(pts))
	out := make([]ui.Rect, 0, len(pts))
	for _, pt := range pts {
		if _, ok := seen[pt]; ok {
			continue
		}
		seen[pt] = struct{}{}
		out = append(out, ui.Rect{X: float32(pt.X), Y: float32(pt.Y), W: 1, H: 1})
	}
	return out
}

func sampleScaledPointClips(scale float32, pts ...image.Point) []ui.Rect {
	if scale <= 0 || scale == 1 {
		return samplePointClips(pts...)
	}
	seen := make(map[image.Point]struct{}, len(pts))
	out := make([]ui.Rect, 0, len(pts))
	for _, pt := range pts {
		px := image.Pt(int(math.Round(float64(float32(pt.X)*scale))), int(math.Round(float64(float32(pt.Y)*scale))))
		if _, ok := seen[px]; ok {
			continue
		}
		seen[px] = struct{}{}
		out = append(out, ui.Rect{X: float32(px.X) / scale, Y: float32(px.Y) / scale, W: 1 / scale, H: 1 / scale})
	}
	return out
}

func sampleGlassClips(t *testing.T, clips ...ui.Rect) {
	t.Helper()
	setForTest(t, &glassTestClips, clips)
}

func sampleGlassPoints(t *testing.T, pts ...image.Point) {
	t.Helper()
	setForTest(t, &glassTestClips, samplePointClips(pts...))
}

// clippedMaterial 给 mygo 自带的 glass.Glass 套上取样裁剪，使对照渲染同样只对取样像素跑 CPU 着色器。
type clippedMaterial struct {
	inner ui.Material
}

func (m clippedMaterial) AttachMaterial(el ui.Element) ui.Material {
	if a, ok := m.inner.(interface{ AttachMaterial(ui.Element) ui.Material }); ok {
		return clippedMaterial{inner: a.AttachMaterial(el)}
	}
	return m
}

func (m clippedMaterial) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if len(glassTestClips) == 0 {
		m.inner.PaintMaterial(p, box, radii)
		return
	}
	bx0, by0, bx1, by1 := box.X-glassPad, box.Y-glassPad, box.X+box.W+glassPad, box.Y+box.H+glassPad
	if len(glassTestClips) == 1 {
		c := glassTestClips[0]
		x0, y0 := max(c.X, bx0), max(c.Y, by0)
		x1, y1 := min(c.X+c.W, bx1), min(c.Y+c.H, by1)
		if x1 <= x0 || y1 <= y0 {
			return
		}
		p.Clip(ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, 0, func() {
			m.inner.PaintMaterial(p, box, radii)
		})
		return
	}
	var path ui.Path
	any := false
	for _, c := range glassTestClips {
		x0, y0 := max(c.X, bx0), max(c.Y, by0)
		x1, y1 := min(c.X+c.W, bx1), min(c.Y+c.H, by1)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		path.MoveTo(x0, y0).LineTo(x1, y0).LineTo(x1, y1).LineTo(x0, y1).Close()
		any = true
	}
	if !any {
		return
	}
	p.ClipPath(&path, func() {
		m.inner.PaintMaterial(p, box, radii)
	})
}

func renderGlass(dark bool, back func(), m ui.Material, box ui.Rect) *image.RGBA {
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(400), style.Height(300)).Style(style.Background(style.Palette.Background)).Children(func() {
			back()
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(min(box.H/2, 24))).Style(style.Width(box.W), style.Height(box.H)).Material(m)
		})
	}, float32(400), float32(300), ui.TesterOptions{Dark: dark})
	return tt.Image()
}

func flatBack(col style.Color) func() {
	return func() {
		ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Background(col)).Style(style.Width(400), style.Height(300))
	}
}

func stripeBack() {
	stripes := []style.Color{style.RGB(230, 60, 60), style.RGB(30, 30, 30), style.RGB(60, 120, 230), style.RGB(250, 250, 250)}
	ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Children(func() {
		for i := range 20 {
			ui.Box().Style(style.Width(20), style.Height(300)).Style(style.Background(stripes[i%len(stripes)]))
		}
	})
}

func pixelAt(img *image.RGBA, x, y int) color.RGBA {
	k := img.Bounds().Dx() / 400
	return img.RGBAAt(x*k, y*k)
}

func grayOf(c color.RGBA) float32 {
	return (float32(c.R)*0.299 + float32(c.G)*0.587 + float32(c.B)*0.114) / 255
}

func TestGlassTintKeepsTextLegible(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	sampleGlassPoints(t, image.Pt(200, 140))
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	light := inkTarget(glassLookFor(false, glassLiquid).ink)[0]
	if g := grayOf(pixelAt(renderGlass(false, flatBack(style.RGB(0, 0, 0)), liquid{}, box), 200, 140)); g < light-0.02 {
		t.Errorf("浅色玻璃压在黑底上只有 %.3f，深色字要底下至少 %.3f", g, light)
	}
	dark := inkTarget(glassLookFor(true, glassLiquid).ink)[0]
	if g := grayOf(pixelAt(renderGlass(true, flatBack(style.RGB(255, 255, 255)), liquid{}, box), 200, 140)); g > dark+0.02 {
		t.Errorf("深色玻璃压在白底上还有 %.3f，浅色字要底下至多 %.3f", g, dark)
	}
}

// 磨砂参数固定，着色器和无 GPU 降级两条路都要保住字的对比度。
func TestFrostKeepsTextLegible(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassFrost)
	sampleGlassPoints(t, image.Pt(200, 140))
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	light := inkTarget(glassLookFor(false, glassFrost).ink)[0]
	dark := inkTarget(glassLookFor(true, glassFrost).ink)[0]
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		if g := grayOf(pixelAt(renderGlass(false, flatBack(style.RGB(0, 0, 0)), liquid{}, box), 200, 140)); g < light {
			t.Errorf("着色器 %v：浅色磨砂压在黑底上只有 %.3f，深色字要底下至少 %.3f", shader, g, light)
		}
		if g := grayOf(pixelAt(renderGlass(true, flatBack(style.RGB(255, 255, 255)), liquid{}, box), 200, 140)); g > dark {
			t.Errorf("着色器 %v：深色磨砂压在白底上还有 %.3f，浅色字要底下至多 %.3f", shader, g, dark)
		}
	}
}

func TestGlassTintFollowsBackdrop(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	sampleGlassPoints(t, image.Pt(220, 140), image.Pt(200, 140))
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	target := inkTarget(glassLookFor(false, glassLiquid).ink)[0]
	busy := renderGlass(false, func() {
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Children(func() {
			for i := range 10 {
				col := style.RGB(20, 20, 20)
				if i%2 == 0 {
					col = style.RGB(236, 236, 236)
				}
				ui.Box().Style(style.Width(40), style.Height(300)).Style(style.Background(col))
			}
		})
	}, liquid{}, box)
	if g := grayOf(pixelAt(busy, 220, 140)); g < target-0.02 {
		t.Errorf("条纹上暗的那条只有 %.3f，深色字要底下至少 %.3f", g, target)
	}
	v := glassDefaults(false)
	base := float32(128) / 255 * v.Bri
	if g := grayOf(pixelAt(renderGlass(false, flatBack(style.RGB(128, 128, 128)), liquid{}, box), 200, 140)); g > base+(1-base)*v.Dense-0.02 {
		t.Errorf("纯灰上的玻璃 %.3f，底色跟背后最花时一样浓", g)
	}
}

func TestGlassOnTint(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	sampleGlassPoints(t, image.Pt(100, 58))
	box := ui.Rect{X: 40, Y: 40, W: 120, H: 36}
	th := ui.LightTheme()
	plain := pixelAt(renderGlass(false, stripeBack, liquid{}, box), 100, 58)
	on := pixelAt(renderGlass(false, stripeBack, liquid{tint: glassOnTint(th)}, box), 100, 58)
	if plain == on {
		t.Errorf("选中前后一样：%v", on)
	}
}

var glassStyleNames = map[glassStyle]string{glassLiquid: "液态玻璃", glassMygo: "标准玻璃", glassFrost: "磨砂", glassSolid: "实底"}

func useGlassStyle(t *testing.T, s glassStyle) {
	setGlassStyle(s)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
}

func colorGap(a, b color.RGBA) int {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return max(d(a.R, b.R), d(a.G, b.G), d(a.B, b.B))
}

// 实底不透出背后；面板同首页卡片，按钮和面板、页面都分得开。
func TestGlassSolidIsOpaqueCard(t *testing.T) {
	useGlassStyle(t, glassSolid)
	box := ui.Rect{X: 40, Y: 40, W: 160, H: 100}
	backs := map[string]func(){"黑底": flatBack(style.RGB(0, 0, 0)), "白底": flatBack(style.RGB(255, 255, 255)), "条纹": stripeBack}
	for _, dark := range []bool{false, true} {
		th := ui.LightTheme()
		if dark {
			th = ui.DarkTheme()
		}
		s := homeCardColor(th)
		want := color.RGBA{s.R, s.G, s.B, 255}
		var button color.RGBA
		for name, back := range backs {
			if got := pixelAt(renderGlass(dark, back, liquid{}, box), 120, 90); got != want {
				t.Errorf("深色 %v，%s：实底面板画成 %v，应是卡片底色 %v", dark, name, got, want)
			}
			b := pixelAt(renderGlass(dark, back, liquid{interactive: true}, box), 120, 90)
			if button != (color.RGBA{}) && b != button {
				t.Errorf("深色 %v，%s：实底按钮透出了背后，%v 与 %v 不同", dark, name, b, button)
			}
			button = b
		}
		page := color.RGBA{th.Background.R, th.Background.G, th.Background.B, 255}
		if colorGap(button, want) < 8 || colorGap(button, page) < 6 {
			t.Errorf("深色 %v：实底按钮 %v 和面板 %v、页面 %v 分不开", dark, button, want, page)
		}
	}
}

// 标准玻璃和磨砂铺在页面底色上中间就要看得出来，各材质选中的按钮也要和没选中的分得开。
func TestGlassStylesStandOut(t *testing.T) {
	heavyTest(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	sampleGlassPoints(t, image.Pt(120, 90))
	box := ui.Rect{X: 40, Y: 40, W: 160, H: 100}
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		for s, name := range glassStyleNames {
			setGlassStyle(s)
			for _, dark := range []bool{false, true} {
				th := lightTheme
				if dark {
					th = darkTheme
				}
				page := th.Background
				back := flatBack(page)
				plain := pixelAt(renderGlass(dark, back, liquid{}, box), 120, 90)
				on := pixelAt(renderGlass(dark, back, liquid{tint: glassOnTint(th)}, box), 120, 90)
				bg := color.RGBA{page.R, page.G, page.B, 255}
				// 液态玻璃靠折射边和细线勾轮廓，中间本就接近页面底色；实底是界面底色，另有测试
				if g := colorGap(plain, bg); (s == glassMygo || s == glassFrost) && g < 8 {
					t.Errorf("着色器 %v，%s，深色 %v：玻璃 %v 和页面底色 %v 只差 %d", shader, name, dark, plain, bg, g)
				}
				if g := colorGap(on, plain); g < 6 {
					t.Errorf("着色器 %v，%s，深色 %v：选中 %v 和没选中 %v 只差 %d", shader, name, dark, on, plain, g)
				}
			}
		}
	}
}

// 设 SUKIMI_UI_ARTIFACTS=目录 go test -run GlassLookVisual 可导出截图。
func TestGlassLookVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	// 着色器在 CPU 上较慢，等待加载时走降级绘制，仅截图帧开启
	shot := func(h *harness, name string) {
		setForTest(t, &glassShaderOnCPU, true)
		defer setForTest(t, &glassShaderOnCPU, false)
		saveShot(t, h, name)
	}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		name := func(s string) string { return "glass-" + mode + "-" + s + ".png" }
		h := newHarness(t, "NONE", nil, "")
		if err := useDemoData(h.fake, demoDataDir); err != nil {
			t.Skip("没有演示素材：", err)
		}
		h.tt.Resize(float32(1280), float32(800))
		h.tt.SetDark(dark)
		h.connect()
		h.until("封面", func() bool { return len(h.a.visible) > 7 && h.a.visible[0].image != nil && h.a.visible[7].image != nil })
		h.tt.Wheel(ui.Point{X: 700, Y: 400}, 0, 260, false, 0)
		h.tt.Advance(time.Second)
		h.until("吸顶", h.a.shelfStuck)
		shot(h, name("library"))
		h.click(zh.LibraryFilter())
		h.tt.Advance(time.Second)
		shot(h, name("filter"))
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(time.Second)
		h.click("葬送的上下文")
		h.until("详情", func() bool { return h.a.detail.m.image != nil })
		h.tt.Advance(2 * time.Second)
		shot(h, name("detail"))
		h.openSettings(zh.SettingsTabLook())
		h.click(zh.SettingsGlassAdjust())
		h.until("玻璃一节", func() bool { return h.tt.HasText(zh.SettingsGlassPreview()) })
		shot(h, name("settings"))
	}
}

func TestGlassTunerSavesPerTheme(t *testing.T) {
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabLook())
	// 下面「隐私」一节也有「模糊」二字，这里看玻璃一节自己的预览
	if h.tt.HasText(zh.SettingsGlassPreview()) {
		t.Fatal("玻璃调参默认就展开了")
	}
	h.click(zh.SettingsGlassAdjust())
	h.until("玻璃一节", func() bool { return h.tt.HasText(zh.SettingsGlassBlur()) })
	scrollInto(h, zh.SettingsGlassBlur())
	r, _ := h.tt.Find(zh.SettingsGlassBlur())
	// 滑块在行最右、宽 220，点击最左端将值设为 0
	h.tt.ClickAt(ui.Point{X: testerW - shelfRight - 219, Y: r.Y + r.H/2})
	h.tt.Frame()
	if glassTuned[0].Blur != 0 {
		t.Fatalf("浅色模糊没调到 0：%v；界面文字 %q", glassTuned[0].Blur, h.tt.Texts())
	}
	if glassTuned[1] != glassDefaults(true) {
		t.Errorf("调浅色时深色也变了：%+v", glassTuned[1])
	}
	reloaded := loadConfig(strings.TrimSuffix(h.a.cfg.path, "config.json"))
	if reloaded.GlassLight == nil || reloaded.GlassLight.Blur != 0 || reloaded.GlassDark != nil {
		t.Errorf("没按主题存：浅色 %+v 深色 %+v", reloaded.GlassLight, reloaded.GlassDark)
	}
	scrollInto(h, zh.SettingsGlassRestoreDefault())
	h.click(zh.SettingsGlassRestoreDefault())
	h.tt.Frame()
	if glassTuned[0] != glassDefaults(false) || h.a.cfg.GlassLight != nil {
		t.Errorf("恢复默认后：%+v，存的 %+v", glassTuned[0], h.a.cfg.GlassLight)
	}
}

func TestGlassStyleSettingSaves(t *testing.T) {
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabLook())
	if !h.tt.HasText(zh.SettingsGlassParams()) {
		t.Fatal("液态玻璃时没有玻璃参数一行")
	}
	scrollInto(h, zh.SettingsGlassStyle())
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsGlassStyle(), zh.SettingsGlassStyleLiquid()), zh.SettingsGlassStyleFrost())
	if glassStyleNow != glassFrost {
		t.Fatalf("选了磨砂，现在的材质是 %v", glassStyleNow)
	}
	if h.tt.HasText(zh.SettingsGlassParams()) {
		t.Error("磨砂不读调参，玻璃参数一行不该显示")
	}
	reloaded := savedConfig(h)
	if reloaded.glassStyle() != glassFrost {
		t.Fatalf("没存下：%q", reloaded.GlassStyle)
	}
	applyGlassConfig(&config{})
	applyGlassConfig(reloaded)
	if glassStyleNow != glassFrost {
		t.Errorf("重新读配置后材质是 %v", glassStyleNow)
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsGlassStyle(), zh.SettingsGlassStyleFrost()), zh.SettingsGlassStyleLiquid())
	if glassStyleNow != glassLiquid || !h.tt.HasText(zh.SettingsGlassParams()) {
		t.Errorf("切回液态玻璃后材质 %v，玻璃参数一行显示 %v", glassStyleNow, h.tt.HasText(zh.SettingsGlassParams()))
	}
}

// 标准玻璃的色调、染色仍照 mygo：在折射带以内、且背后不需要保底的地方，与 glass.Glass 逐点一致。
// 折射带宽与保底是有意的差别，另有测试。
func TestStandardGlassToneMatchesMygo(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassMygo)
	sampleGlassPoints(t, image.Pt(190, 130), image.Pt(190, 240))
	box := ui.Rect{X: 50, Y: 40, W: 280, H: 180}
	points := map[string]image.Point{"中间": {190, 130}, "外面": {190, 240}}
	// 深色模式下白条纹会触发保底，改用暗条纹
	darkStripes := func() {
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Children(func() {
			for i := range 20 {
				ui.Box().Style(style.Width(20), style.Height(300)).Style(style.Background([]style.Color{style.RGB(90, 20, 20), style.RGB(30, 30, 30), style.RGB(20, 40, 90)}[i%3]))
			}
		})
	}
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		for _, dark := range []bool{false, true} {
			if dark && !shader {
				continue // 无 GPU 时读不到背后，深色恒按最坏背景保底，比 mygo 暗
			}
			th, back := lightTheme, stripeBack
			if dark {
				th, back = darkTheme, darkStripes
			}
			for _, on := range []bool{false, true} {
				var tint style.Color
				if on {
					tint = glassOnTint(th)
				}
				want := renderGlass(dark, back, clippedMaterial{inner: glass.Glass{Tint: tint}}, box)
				got := renderGlass(dark, back, liquid{tint: tint}, box)
				for name, pt := range points {
					a, b := pixelAt(want, pt.X, pt.Y), pixelAt(got, pt.X, pt.Y)
					if gap := colorGap(a, b); gap > 2 {
						t.Errorf("着色器=%v 深色=%v 选中=%v %s: glass.Glass=%v, liquid=%v (差=%d)", shader, dark, on, name, a, b, gap)
					}
				}
			}
		}
	}
}

// 标准玻璃和液态玻璃一样保住字的 4.5:1：深色白底、浅色黑底都不越过字色对应的灰度；无 GPU 时按最坏背景保底。
func TestStandardGlassKeepsTextLegible(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassMygo)
	sampleGlassPoints(t, image.Pt(200, 140))
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	yellow := flatBack(style.RGB(255, 230, 0))
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		dark := standardInk(true)[0]
		for name, back := range map[string]func(){"白底": flatBack(style.RGB(255, 255, 255)), "黄底": yellow} {
			c := pixelAt(renderGlass(true, back, liquid{}, box), 200, 140)
			if g := encodedGray([3]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255}); g > dark+0.02 {
				t.Errorf("着色器 %v：深色标准玻璃压在%s上灰度 %.3f，浅色字要底下至多 %.3f", shader, name, g, dark)
			}
		}
		light := standardInk(false)[0]
		c := pixelAt(renderGlass(false, flatBack(style.RGB(0, 0, 0)), liquid{}, box), 200, 140)
		if g := encodedGray([3]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255}); g < light-0.02 {
			t.Errorf("着色器 %v：浅色标准玻璃压在黑底上灰度 %.3f，深色字要底下至少 %.3f", shader, g, light)
		}
	}
	// 背后不碍事时不压底色：深色暗底上与 mygo 一致由 TestStandardGlassToneMatchesMygo 守着
}

func TestStandardGlassHoverHighlight(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassMygo)
	sampleGlassPoints(t, image.Pt(160, 31), image.Pt(160, 80), image.Pt(41, 80), image.Pt(60, 80))
	box := ui.Rect{X: 40, Y: 30, W: 240, H: 100}
	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		renderBtn := func(hover bool, tint style.Color, useMygo bool) *image.RGBA {
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(style.Width(400), style.Height(300)).Style(style.Background(style.RGB(0, 0, 0))).Children(func() {
					b := ui.ButtonBase().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(20)).Style(style.Width(box.W), style.Height(box.H))
					if useMygo {
						b.Material(clippedMaterial{inner: glass.Glass{Interactive: true, Tint: tint}})
					} else {
						b.Material(liquid{interactive: true, tint: tint})
					}
				})
			}, float32(400), float32(300), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			if hover {
				tt.MoveTo(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2})
			} else {
				tt.MoveTo(ui.Point{X: 5, Y: 5})
			}
			tt.Frame()
			return tt.Image()
		}
		idle := renderBtn(false, style.Color{}, false)
		hovered := renderBtn(true, style.Color{}, false)
		mygoHovered := renderBtn(true, style.Color{}, true)
		rimIdle := pixelAt(idle, 160, 31)
		rimHover := pixelAt(hovered, 160, 31)
		if rimHover.R <= rimIdle.R {
			t.Errorf("着色器=%v: 悬停高亮边未变亮，idle=%v hover=%v", shader, rimIdle, rimHover)
		}
		midIdle := pixelAt(idle, 160, 80)
		midHover := pixelAt(hovered, 160, 80)
		if midHover.R <= midIdle.R {
			t.Errorf("着色器=%v: 悬停中心表面未提亮，idle=%v hover=%v", shader, midIdle, midHover)
		}
		// 上沿与中心同 mygo；侧边的边缘光着色器改成只提亮（mygo 混向黑），无 GPU 时仍是 mygo 原样
		for _, pt := range []image.Point{{160, 31}, {160, 80}} {
			a, b := pixelAt(mygoHovered, pt.X, pt.Y), pixelAt(hovered, pt.X, pt.Y)
			if gap := colorGap(a, b); gap > 2 {
				t.Errorf("着色器=%v 悬停点 %v: glass.Glass=%v liquid=%v (差=%d)", shader, pt, a, b, gap)
			}
		}
		if side, mid := pixelAt(hovered, 41, 80), pixelAt(hovered, 60, 80); shader && side.R <= mid.R {
			t.Errorf("侧边边缘光不应压暗：侧边=%v 内侧=%v", side, mid)
		}
	}
}

func TestSolidSurfaceColorAndHighContrast(t *testing.T) {
	useGlassStyle(t, glassSolid)
	for _, dark := range []bool{false, true} {
		th := lightTheme
		if dark {
			th = darkTheme
		}
		for _, interactive := range []bool{false, true} {
			for _, tint := range []style.Color{{}, glassOnTint(th)} {
				want := solidSurfaceColor(th, interactive, tint, 0)
				tt := ui.NewTesterWith(func() {
					ui.Box().Style(style.Width(120), style.Height(80)).Style(style.Background(th.Background)).Children(func() {
						ui.Box().Style(style.Position(style.Absolute), style.Left(20), style.Top(16), style.Radius(16)).Style(style.Width(80), style.Height(48)).
							Material(liquid{interactive: interactive, tint: tint})
					})
				}, float32(120), float32(80), ui.TesterOptions{Dark: dark})
				got := tt.Image().RGBAAt(60, 40)
				wantRGBA := color.RGBA{want.R, want.G, want.B, 255}
				if got != wantRGBA {
					t.Errorf("深色=%v 交互=%v tint=%v: got=%v want=%v", dark, interactive, tint, got, wantRGBA)
				}
			}
		}
	}
	// 高对比度模式下沿轮廓描 1 DIP 边
	th := lightTheme
	hc := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(120), style.Height(80)).Style(style.Background(th.Background)).Children(func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(20), style.Top(16), style.Radius(16)).Style(style.Width(80), style.Height(48)).Material(liquid{})
		})
	}, float32(120), float32(80), ui.TesterOptions{Preferences: ui.Preferences{HighContrast: true}})
	edge := hc.Image().RGBAAt(60, 16)
	mid := hc.Image().RGBAAt(60, 40)
	if colorGap(edge, mid) < 4 {
		t.Errorf("高对比度实底未描出边框：edge=%v mid=%v", edge, mid)
	}
	if solidMorphShader == nil {
		t.Fatal("solidMorphShader 为空")
	}
}

func TestGlassShaderNoLensSeam(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	useGlassStyle(t, glassLiquid)
	sampleGlassClips(t, ui.Rect{X: 80, Y: 106, W: 81, H: 1})
	// 验证 smin 液桥中段与边缘折射连续性（不再在 sdDrop - sdPlatter == Merge 处跳变）
	pl := ui.Rect{X: 110, Y: 40, W: 200, H: 180}
	dr := ui.Rect{X: 70, Y: 100, W: 64, H: 64}
	img := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(400), style.Height(300)).Style(style.Background(style.Palette.Background)).Children(func() {
			stripeBack()
			ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(400), style.Height(300)).Draw(func(p *ui.Painter, _ ui.Rect) {
				paintLiquidGlass(p, ui.Rect{W: 400, H: 300}, glassShape{
					platter: pl, radii: [4]float32{24, 24, 24, 24},
					drop: dr, dropRadius: 32, merge: 48,
					dropTint: glassOnTint(p.Theme()), styleMix: 0.35, alpha: 1,
				}, glassLookFor(p.Theme().Dark, glassLiquid), 0)
			})
		})
	}, float32(400), float32(300), ui.TesterOptions{}).Image()

	// 沿着上液桥边缘附近（y=106）从水滴区 x=80 扫到面板区 x=160，检查相邻像素无剧烈断裂
	maxJump := 0
	prev := pixelAt(img, 80, 106)
	for x := 81; x <= 160; x++ {
		cur := pixelAt(img, x, 106)
		// 跳过条纹背景本身边界导致的渐变，但液桥内单步色差应受控
		if g := colorGap(prev, cur); g > maxJump {
			maxJump = g
		}
		prev = cur
	}
	if maxJump > 90 {
		t.Errorf("液桥折射扫描出现异常接缝跳变：maxJump=%d", maxJump)
	}
}

// 水滴与面板上下相邻时，颈部两侧法线相对、混合后几乎抵消；直接归一化会让折射方向在鞍点翻转成一道接缝。
// 背后铺竖向渐变：折射连续时颈部相邻像素只差一点点，方向翻转处会跳一下（底色较浓，跳变被冲淡，故阈值偏紧）。
func TestGlassNeckNormalNoFlip(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	sampleGlassClips(t, ui.Rect{X: 160, Y: 120, W: 81, H: 51})
	pl := ui.Rect{X: 60, Y: 150, W: 280, H: 120}
	dr := ui.Rect{X: 176, Y: 88, W: 48, H: 48}
	const merge = 40
	sd := func(x, y float32, r ui.Rect, rad float32) float32 {
		qx := max(x-r.X-r.W/2, r.X+r.W/2-x) - (r.W/2 - rad)
		qy := max(y-r.Y-r.H/2, r.Y+r.H/2-y) - (r.H/2 - rad)
		mx, my := max(qx, 0), max(qy, 0)
		return float32(math.Hypot(float64(mx), float64(my))) + min(max(qx, qy), 0) - rad
	}
	inside := func(x, y int) bool {
		px, py := float32(x)+0.5, float32(y)+0.5
		a, b := sd(px, py, pl, 24), sd(px, py, dr, 24)
		h := min(max(0.5+0.5*(b-a)/merge, 0), 1)
		return b+(a-b)*h-merge*h*(1-h) < -3
	}
	paints := map[string]func(p *ui.Painter){
		"液态": func(p *ui.Painter) {
			paintLiquidGlass(p, ui.Rect{W: 400, H: 300}, glassShape{
				platter: pl, radii: [4]float32{24, 24, 24, 24}, drop: dr, dropRadius: 24, merge: merge, styleMix: 1, alpha: 1,
			}, glassLookFor(false, glassLiquid), 0)
		},
		"标准": func(p *ui.Painter) {
			paintStandardGlass(p, ui.Rect{W: 400, H: 300}, standardGlassShape{
				platter: pl, radii: [4]float32{24, 24, 24, 24}, drop: dr, dropRadius: 24, merge: merge, styleMix: 1, alpha: 1, minSide: 48,
			}, 0)
		},
	}
	for name, paint := range paints {
		img := ui.NewTesterWith(func() {
			ui.Box().Style(style.Width(400), style.Height(300)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.FillGradient(r, ui.LinearGradient{From: style.RGB(0, 0, 0), To: style.RGB(255, 255, 255), Angle: 180}, 0)
				paint(p)
			})
		}, float32(400), float32(300), ui.TesterOptions{}).Image()
		worst, at := 0, image.Point{}
		for y := 120; y < 170; y++ {
			for x := 160; x < 240; x++ {
				if !inside(x, y) {
					continue
				}
				for _, n := range []image.Point{{x + 1, y}, {x, y + 1}} {
					if !inside(n.X, n.Y) {
						continue
					}
					if g := colorGap(pixelAt(img, x, y), pixelAt(img, n.X, n.Y)); g > worst {
						worst, at = g, image.Pt(x, y)
					}
				}
			}
		}
		// 修复前液态 18、标准 10，修复后均为 2
		if worst > 6 {
			t.Errorf("%s玻璃液桥颈部 %v 处相邻像素差 %d，折射方向翻转", name, at, worst)
		}
	}
}

// TestGlassSampleClipMatchesFullRender 确认 glassTestClips 只跳过未读像素的着色器解释，
// 取样点像素与整帧渲染逐位一致（含外扩捕获边距、标准玻璃、形变表面、glass.Glass 与非 1x DPI）。
func TestGlassSampleClipMatchesFullRender(t *testing.T) {
	fullGlass(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })

	const w, h = 64, 52
	box := ui.Rect{X: 10, Y: 8, W: 44, H: 32}
	pts := []image.Point{{32, 24}, {14, 24}, {32, 9}, {32, 46}}
	back := func() {
		cols := []style.Color{style.RGB(230, 60, 60), style.RGB(30, 30, 30), style.RGB(60, 120, 230), style.RGB(250, 250, 250)}
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0)).Style(style.Width(w), style.Height(h)).Children(func() {
			for i := range 4 {
				ui.Box().Style(style.Width(16), style.Height(h)).Style(style.Background(cols[i%len(cols)]))
			}
		})
	}
	render := func(scale float32, clips []ui.Rect, build func()) *image.RGBA {
		setForTest(t, &glassTestClips, clips)
		return renderGlassScaled(false, scale, w, h, back, build)
	}
	for _, tc := range []struct {
		name  string
		style glassStyle
		scale float32
		build func()
	}{
		{"liquid", glassLiquid, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(liquid{})
		}},
		{"liquid-1.5x", glassLiquid, 1.5, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(liquid{})
		}},
		{"mygo", glassMygo, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(liquid{})
		}},
		{"frost", glassFrost, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(liquid{})
		}},
		{"morph-liquid", glassLiquid, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y)).Style(style.Width(box.W), style.Height(box.H)).Material(morphSurface{
				Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: 16, StyleMix: 1, Alpha: 1, Role: glassRoleSurface,
			})
		}},
		{"mygo-plugin-glass", glassMygo, 1, func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(16)).Style(style.Width(box.W), style.Height(box.H)).Material(clippedMaterial{inner: glass.Glass{}})
		}},
	} {
		setGlassStyle(tc.style)
		fullImg := render(tc.scale, nil, tc.build)
		clipImg := render(tc.scale, sampleScaledPointClips(tc.scale, pts...), tc.build)
		for _, pt := range pts {
			want := sampleRGBA(fullImg, pt.X, pt.Y, tc.scale)
			got := sampleRGBA(clipImg, pt.X, pt.Y, tc.scale)
			if got != want {
				t.Errorf("%s 点 %v 裁剪前后像素不一致：full=%v clip=%v", tc.name, pt, want, got)
			}
		}
	}
}

func TestGlassUniformsZeroAlloc(t *testing.T) {
	box := ui.Rect{X: 2, Y: 2, W: 8, H: 8}
	shape := ui.Rect{X: glassPad, Y: glassPad, W: box.W, H: box.H}
	radii := [4]float32{4, 4, 4, 4}
	l := glassLookFor(false, glassLiquid)
	tint := glassOnTint(lightTheme)

	var liqAllocs, stdAllocs, solidAllocs float64
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(func(p *ui.Painter, _ ui.Rect) {
			for range 64 {
				paintLiquidGlass(p, box, glassShape{platter: shape, radii: radii, platterTint: tint, alpha: 1}, l, 0.5)
				paintStandardGlass(p, box, standardGlassShape{platter: shape, radii: radii, platterTint: tint, styleMix: 1, alpha: 1, minSide: 8}, 0.5)
				paintSolidMorph(p, box, solidMorphShape{platter: shape, radii: radii, platterColor: lightTheme.Surface, dropColor: lightTheme.Accent, alpha: 1})
			}
			// -race 下 Go 运行时的 sync.Pool.Put 会按 25% 概率故意丢弃对象以探测误用，
			// 会让池复用路径偶发触发一次 NewValues 分配；常规构建下严格断言整路径零分配，
			// -race 下改为直接校验核心 uniform 填充零分配。
			if raceEnabled {
				sh := glassShape{platter: shape, radii: radii, platterTint: tint, alpha: 1}
				res := resolveOptics(glassOpticsParams{}, min(sh.platter.W, sh.platter.H), l, 4, false)
				ink := inkTarget(l.ink)
				tintRGBA := [4]float32{0.2, 0.5, 0.9, 0.2}
				v := glassShader.NewValues()
				liqAllocs = testing.AllocsPerRun(20, func() {
					fillLiquidGlassValues(v, sh, l, res, sh.platter, res.hair, 1, l.Bri, ink, tintRGBA, tintRGBA, 1)
				})
				return
			}
			liqAllocs = testing.AllocsPerRun(20, func() {
				paintLiquidGlass(p, box, glassShape{platter: shape, radii: radii, platterTint: tint, alpha: 1}, l, 0.5)
			})
			stdAllocs = testing.AllocsPerRun(20, func() {
				paintStandardGlass(p, box, standardGlassShape{platter: shape, radii: radii, platterTint: tint, styleMix: 1, alpha: 1, minSide: 8}, 0.5)
			})
			solidAllocs = testing.AllocsPerRun(20, func() {
				paintSolidMorph(p, box, solidMorphShape{platter: shape, radii: radii, platterColor: lightTheme.Surface, dropColor: lightTheme.Accent, alpha: 1})
			})
		})
	}, float32(16), float32(16), ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.Frame()

	if liqAllocs > 0 || stdAllocs > 0 || solidAllocs > 0 {
		t.Errorf("Uniform 填充应为零分配：liquid=%.1f standard=%.1f solid=%.1f", liqAllocs, stdAllocs, solidAllocs)
	}
}

func BenchmarkGlassUniforms(b *testing.B) {
	sh := glassShape{
		platter:    ui.Rect{X: glassPad, Y: glassPad, W: 180, H: 80},
		radii:      [4]float32{20, 20, 20, 20},
		drop:       ui.Rect{X: 12, Y: 24, W: 44, H: 44},
		dropRadius: 22,
		merge:      36,
		alpha:      1,
	}
	l := glassLookFor(false, glassLiquid)
	res := resolveOptics(glassOpticsParams{}, min(sh.platter.W, sh.platter.H), l, 20, false)
	ink := inkTarget(l.ink)
	tint := [4]float32{0.2, 0.5, 0.9, 0.2}
	b.ReportAllocs()
	for b.Loop() {
		v := glassValuesPool.Get().(*shader.Values)
		fillLiquidGlassValues(v, sh, l, res, sh.platter, res.hair, 1.5, l.Bri, ink, tint, tint, 1)
		glassValuesPool.Put(v)
	}
}

func BenchmarkSolidMorph(b *testing.B) {
	setForTest(b, &glassShaderOnCPU, true)
	b.Cleanup(func() { applyGlassConfig(&config{}) })
	setGlassStyle(glassSolid)
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(240), style.Height(160)).Style(style.Background(style.Palette.Background)).Children(func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(10), style.Top(10)).Style(style.Width(220), style.Height(140)).Material(morphSurface{
				Platter: ui.Rect{X: 70, Y: 10, W: 140, H: 120}, PlatterR: 20,
				Drop: ui.Rect{X: 10, Y: 48, W: 44, H: 44}, DropR: 22,
				Merge: 40, StyleMix: 0.4, Alpha: 1, DropInteractive: true,
			})
		})
	}, float32(240), float32(160), ui.TesterOptions{})
	tt.Image()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}
