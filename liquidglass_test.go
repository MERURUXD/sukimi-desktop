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

// fullGlass 让这个测试在 CPU 上也跑 glassShader（平时没有 GPU 时换成便宜的画法）。
func fullGlass(t *testing.T) {
	saved := glassShaderOnCPU
	glassShaderOnCPU = true
	t.Cleanup(func() { glassShaderOnCPU = saved })
}

// renderGlass 在 400×300 的底上画一块玻璃，底由 back 画。
func renderGlass(dark bool, back func(c *ui.Context), m ui.Material, box ui.Rect) *image.RGBA {
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Size(400, 300).Background(c.Theme().Background).Children(func() {
			back(c)
			ui.Box(c).Absolute().Left(box.X).Top(box.Y).Size(box.W, box.H).Radius(min(box.H/2, 24)).Material(m)
		})
	}, 400, 300)
	tt.SetDark(dark)
	tt.Frame()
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

// 底色有下限：背后再黑，浅色主题的玻璃也得亮到深色字有 4.5:1；背后再白，深色主题的玻璃也得暗到浅色字有 4.5:1。
func TestGlassTintKeepsTextLegible(t *testing.T) {
	fullGlass(t)
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	light := inkTarget(glassLookFor(false).ink)[0]
	if g := grayOf(pixelAt(renderGlass(false, flatBack(ui.RGB(0, 0, 0)), liquid{}, box), 200, 140)); g < light-0.02 {
		t.Errorf("浅色玻璃压在黑底上只有 %.3f，深色字要底下至少 %.3f", g, light)
	}
	dark := inkTarget(glassLookFor(true).ink)[0]
	if g := grayOf(pixelAt(renderGlass(true, flatBack(ui.RGB(255, 255, 255)), liquid{}, box), 200, 140)); g > dark+0.02 {
		t.Errorf("深色玻璃压在白底上还有 %.3f，浅色字要底下至多 %.3f", g, dark)
	}
}

// 背后花的时候底色按最暗处算下限：黑白条纹上，暗的那条也得亮到深色字有 4.5:1，
// 而同样平均亮度的纯灰上只需要薄薄一层。
func TestGlassTintFollowsBackdrop(t *testing.T) {
	fullGlass(t)
	box := ui.Rect{X: 50, Y: 40, W: 300, H: 200}
	target := inkTarget(glassLookFor(false).ink)[0]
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
	// 纯灰上没有起伏，底色到不了背后最花时那一档
	v := glassDefaults(false)
	base := float32(128) / 255 * v.Bri
	if g := grayOf(pixelAt(renderGlass(false, flatBack(ui.RGB(128, 128, 128)), liquid{}, box), 200, 140)); g > base+(1-base)*v.Dense-0.02 {
		t.Errorf("纯灰上的玻璃 %.3f，底色跟背后最花时一样浓", g)
	}
}

// 选中的按钮染一层灰，跟没选中的不一样。
func TestGlassOnTint(t *testing.T) {
	fullGlass(t)
	box := ui.Rect{X: 40, Y: 40, W: 120, H: 36}
	th := ui.LightTheme()
	plain := pixelAt(renderGlass(false, stripeBack, liquid{}, box), 100, 58)
	on := pixelAt(renderGlass(false, stripeBack, liquid{tint: glassOnTint(th)}, box), 100, 58)
	if plain == on {
		t.Errorf("选中前后一样：%v", on)
	}
}

// 玻璃截图：SUKIMI_UI_ARTIFACTS=目录 go test -run GlassLookVisual
// 用演示素材的封面（虚构作品），玻璃底下有颜色，饱和度、底色和折射的差别才看得出来。
func TestGlassLookVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("只在导出界面截图时运行")
	}
	// 着色器在 CPU 上几秒一帧，等加载时用便宜的画法，只在截图那几帧打开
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

// 设置 › 外观里拖玻璃的滑块：马上用上、按现在的主题存进配置，另一个主题不动；恢复默认清掉存的。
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
	r, _ := h.tt.Find("模糊")
	// 滑块在这一行最右边、宽 220，按在最左端是 0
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
