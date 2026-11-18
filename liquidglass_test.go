package main

import (
	"image"
	"image/color"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func fullGlass(t *testing.T) {
	saved := glassShaderOnCPU
	glassShaderOnCPU = true
	t.Cleanup(func() { glassShaderOnCPU = saved })
}

func renderGlass(dark bool, back func(c *ui.Context), m ui.Material, box ui.Rect) *image.RGBA {
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Size(400, 300).Background(c.Theme().Background).Children(func() {
			back(c)
			ui.Box(c).Absolute().Left(box.X).Top(box.Y).Size(box.W, box.H).Radius(min(box.H/2, 24)).Material(m)
		})
	}, 400, 300, ui.TesterOptions{Dark: dark})
	return tt.Image()
}

func flatBack(col ui.Color) func(c *ui.Context) {
	return func(c *ui.Context) { ui.Box(c).Absolute().Left(0).Top(0).Size(400, 300).Background(col) }
}

func stripeBack(c *ui.Context) {
	stripes := []ui.Color{ui.RGB(230, 60, 60), ui.RGB(30, 30, 30), ui.RGB(60, 120, 230), ui.RGB(250, 250, 250)}
	ui.Row(c).Absolute().Left(0).Top(0).Size(400, 300).Children(func() {
		for i := range 20 {
			ui.Box(c).Size(20, 300).Background(stripes[i%len(stripes)])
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
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	light := inkTarget(glassLookFor(false, glassLiquid).ink)[0]
	if g := grayOf(pixelAt(renderGlass(false, flatBack(ui.RGB(0, 0, 0)), liquid{}, box), 200, 140)); g < light-0.02 {
		t.Errorf("浅色玻璃压在黑底上只有 %.3f，深色字要底下至少 %.3f", g, light)
	}
	dark := inkTarget(glassLookFor(true, glassLiquid).ink)[0]
	if g := grayOf(pixelAt(renderGlass(true, flatBack(ui.RGB(255, 255, 255)), liquid{}, box), 200, 140)); g > dark+0.02 {
		t.Errorf("深色玻璃压在白底上还有 %.3f，浅色字要底下至多 %.3f", g, dark)
	}
}

// 磨砂参数固定，着色器和无 GPU 降级两条路都要保住字的对比度。
func TestFrostKeepsTextLegible(t *testing.T) {
	heavyTest(t)
	useGlassStyle(t, glassFrost)
	saved := glassShaderOnCPU
	t.Cleanup(func() { glassShaderOnCPU = saved })
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	light := inkTarget(glassLookFor(false, glassFrost).ink)[0]
	dark := inkTarget(glassLookFor(true, glassFrost).ink)[0]
	for _, shader := range []bool{false, true} {
		glassShaderOnCPU = shader
		if g := grayOf(pixelAt(renderGlass(false, flatBack(ui.RGB(0, 0, 0)), liquid{}, box), 200, 140)); g < light {
			t.Errorf("着色器 %v：浅色磨砂压在黑底上只有 %.3f，深色字要底下至少 %.3f", shader, g, light)
		}
		if g := grayOf(pixelAt(renderGlass(true, flatBack(ui.RGB(255, 255, 255)), liquid{}, box), 200, 140)); g > dark {
			t.Errorf("着色器 %v：深色磨砂压在白底上还有 %.3f，浅色字要底下至多 %.3f", shader, g, dark)
		}
	}
}

func TestGlassTintFollowsBackdrop(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	target := inkTarget(glassLookFor(false, glassLiquid).ink)[0]
	busy := renderGlass(false, func(c *ui.Context) {
		ui.Row(c).Absolute().Left(0).Top(0).Size(400, 300).Children(func() {
			for i := range 10 {
				col := ui.RGB(20, 20, 20)
				if i%2 == 0 {
					col = ui.RGB(236, 236, 236)
				}
				ui.Box(c).Size(40, 300).Background(col)
			}
		})
	}, liquid{}, box)
	if g := grayOf(pixelAt(busy, 220, 140)); g < target-0.02 {
		t.Errorf("条纹上暗的那条只有 %.3f，深色字要底下至少 %.3f", g, target)
	}
	v := glassDefaults(false)
	base := float32(128) / 255 * v.Bri
	if g := grayOf(pixelAt(renderGlass(false, flatBack(ui.RGB(128, 128, 128)), liquid{}, box), 200, 140)); g > base+(1-base)*v.Dense-0.02 {
		t.Errorf("纯灰上的玻璃 %.3f，底色跟背后最花时一样浓", g)
	}
}

func TestGlassOnTint(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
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
	backs := map[string]func(c *ui.Context){"黑底": flatBack(ui.RGB(0, 0, 0)), "白底": flatBack(ui.RGB(255, 255, 255)), "条纹": stripeBack}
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
	saved := glassShaderOnCPU
	t.Cleanup(func() { glassShaderOnCPU = saved; applyGlassConfig(&config{}) })
	box := ui.Rect{X: 40, Y: 40, W: 160, H: 100}
	for _, shader := range []bool{false, true} {
		glassShaderOnCPU = shader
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
		glassShaderOnCPU = true
		defer func() { glassShaderOnCPU = false }()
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
		h.tt.SetSize(1280, 800)
		h.tt.SetDark(dark)
		h.connect()
		h.until("封面", func() bool { return len(h.a.visible) > 7 && h.a.visible[0].image != nil && h.a.visible[7].image != nil })
		h.tt.Wheel(700, 400, 0, 260)
		h.tt.Advance(time.Second)
		h.until("吸顶", h.a.shelfStuck)
		shot(h, name("library"))
		h.click("筛选")
		h.tt.Advance(time.Second)
		shot(h, name("filter"))
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(time.Second)
		h.click("葬送的上下文")
		h.until("详情", func() bool { return h.a.detail.m.image != nil })
		h.tt.Advance(2 * time.Second)
		shot(h, name("detail"))
		h.openSettings("外观")
		h.click("调整")
		h.until("玻璃一节", func() bool { return h.tt.HasText("玻璃预览") })
		shot(h, name("settings"))
	}
}

func TestGlassTunerSavesPerTheme(t *testing.T) {
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings("外观")
	// 下面「隐私」一节也有「模糊」二字，这里看玻璃一节自己的预览
	if h.tt.HasText("玻璃预览") {
		t.Fatal("玻璃调参默认就展开了")
	}
	h.click("调整")
	h.until("玻璃一节", func() bool { return h.tt.HasText("模糊") })
	scrollInto(h, "模糊")
	r, _ := h.tt.Find("模糊")
	// 滑块在行最右、宽 220，点击最左端将值设为 0
	h.tt.ClickAt(pageLeft+settingsW-219, r.Y+r.H/2)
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
	h.click("恢复默认")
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
	h.openSettings("外观")
	if !h.tt.HasText("玻璃参数") {
		t.Fatal("液态玻璃时没有玻璃参数一行")
	}
	scrollInto(h, "材质")
	pickMenu(h, "材质：液态玻璃", "磨砂")
	if glassStyleNow != glassFrost {
		t.Fatalf("选了磨砂，现在的材质是 %v", glassStyleNow)
	}
	if h.tt.HasText("玻璃参数") {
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
	pickMenu(h, "材质：磨砂", "液态玻璃")
	if glassStyleNow != glassLiquid || !h.tt.HasText("玻璃参数") {
		t.Errorf("切回液态玻璃后材质 %v，玻璃参数一行显示 %v", glassStyleNow, h.tt.HasText("玻璃参数"))
	}
}
