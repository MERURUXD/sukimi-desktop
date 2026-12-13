package main

import (
	"image"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRegularGlassSwitch(t *testing.T) {
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.openSettings(zh.SettingsTabLook())
	choose := func(from, to string) {
		t.Helper()
		scrollInto(h, zh.SettingsGlassStyle())
		pickMenu(h, zh.SettingsPickerAria(zh.SettingsGlassStyle(), from), to)
	}
	if glassStyleNow != glassRegular || !h.tt.HasText(zh.SettingsGlassReflect()) {
		t.Fatal("默认应为新版液态玻璃并显示环境反射")
	}
	h.clickSettingControl(zh.SettingsGlassReflect())
	if glassEnvReflectNow || savedConfig(h).glassReflect() {
		t.Fatal("环境反射未关闭或未保存")
	}
	for _, tc := range []struct {
		from, to string
		want     glassStyle
	}{
		{zh.SettingsGlassStyleLiquid(), zh.SettingsGlassStyleFrost(), glassFrost},
		{zh.SettingsGlassStyleFrost(), zh.SettingsGlassStyleSolid(), glassSolid},
		{zh.SettingsGlassStyleSolid(), zh.SettingsGlassStyleLiquid(), glassRegular},
	} {
		choose(tc.from, tc.to)
		cfg := savedConfig(h)
		if glassStyleNow != tc.want || cfg.glassStyle() != tc.want || cfg.GlassStyle != glassStyles[tc.want].value || h.tt.HasText(zh.SettingsGlassReflect()) != (tc.want == glassRegular) {
			t.Fatalf("选择 %s 后材质 %v，保存值 %q，环境反射可见 %v", tc.to, glassStyleNow, cfg.GlassStyle, h.tt.HasText(zh.SettingsGlassReflect()))
		}
		applyGlassConfig(&config{})
		applyGlassConfig(cfg)
		if glassStyleNow != tc.want || glassEnvReflectNow {
			t.Fatalf("重载 %s 后材质或环境反射不符", tc.to)
		}
	}
}

func TestRegularGlassResponse(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	sampleGlassPoints(t, image.Pt(120, 100), image.Pt(212, 120))
	bar := ui.Rect{X: 20, Y: 74, W: 200, H: 52}
	for _, v := range []uint8{0, 255} {
		got := pixelAt(renderGlass(true, flatBack(style.RGB(v, v, v)), liquid{}, bar), 120, 100)
		want := 32
		if v == 255 {
			want = 185
		}
		if d := int(got.R) - want; d < -2 || d > 2 {
			t.Fatalf("深色背景 %d，主体 %v，期望 %d", v, got, want)
		}
	}
	panel := ui.Rect{X: 20, Y: 20, W: 200, H: 200}
	back := func() {
		flatBack(style.RGB(38, 38, 38))()
		ui.Box().Style(style.Position(style.Absolute), style.Left(262), style.Top(69), style.Width(130), style.Height(102), style.Background(style.RGB(235, 58, 170)))
	}
	setForTest(t, &glassEnvReflectNow, false)
	off := pixelAt(renderGlass(true, back, liquid{role: glassAmbient}, panel), 212, 120)
	setGlassEnvReflect(true)
	on := pixelAt(renderGlass(true, back, liquid{role: glassAmbient}, panel), 212, 120)
	if d := int(on.R) - int(off.R); d < 3 || d > 15 {
		t.Fatalf("侧栏右侧环境光响应 %v → %v", off, on)
	}
}

func TestRegularGlassTextFollowsBackground(t *testing.T) {
	useGlassStyle(t, glassRegular)
	bg := ui.NewSignal(uint8(32))
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(120), style.Height(56), style.Background(func() style.Color { v := bg.Get(); return style.RGB(v, v, v) })).Children(func() {
			glassText("HHH").Style(style.FontSize(36), style.TextColor(style.RGB(182, 182, 182)))
		})
	}, 120, 56, ui.TesterOptions{Dark: true})
	defer tt.Close()
	peak := func(v uint8) uint8 {
		bg.Set(v)
		tt.Frame()
		im := tt.Image()
		var result uint8
		for i := 0; i < len(im.Pix); i += 4 {
			result = max(result, im.Pix[i])
		}
		return result
	}
	dark, bright, again := peak(32), peak(128), peak(32)
	if dark <= 182 || bright <= dark || again != dark {
		t.Fatalf("前景亮度未随背景可逆变化：%d %d %d", dark, bright, again)
	}
}

func TestRegularGlassButtonRim(t *testing.T) {
	t.Run("dark", func(t *testing.T) { checkRegularButtonRim(t, true, 24) })
	t.Run("light", func(t *testing.T) { checkRegularButtonRim(t, false, 239) })
}

func checkRegularButtonRim(t *testing.T, dark bool, bg uint8) {
	t.Helper()
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	for _, width := range []int{36, 180} {
		x := 20 + width/2
		top, bottom := image.Pt(x, 20), image.Pt(x, 55)
		side, center := image.Pt(20, 38), image.Pt(x, 38)
		sampleGlassPoints(t, top, bottom, side, center)
		im := renderGlass(dark, flatBack(style.RGB(bg, bg, bg)), liquid{}, ui.Rect{X: 20, Y: 20, W: float32(width), H: 36})
		value := func(p image.Point) int { return int(pixelAt(im, p.X, p.Y).R) }
		if !dark && value(center)-int(bg) < 7 {
			t.Errorf("宽 %d，浅色按钮主体 %d 与背景 %d 太接近", width, value(center), bg)
		}
		// 均匀底色下，圆钮和胶囊都不应在纵轴两端形成独立亮斑。
		for _, p := range []image.Point{top, bottom} {
			if value(p)-value(center) > 6 || value(p)-value(side) > 3 {
				t.Errorf("宽 %d，边缘 %v 亮度 %d，侧面 %d，中心 %d", width, p, value(p), value(side), value(center))
			}
		}
	}
}

func TestRegularGlassSidebarBase(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	sampleGlassPoints(t, image.Pt(120, 120))
	panel := ui.Rect{X: 20, Y: 20, W: 216, H: 260}
	sample := func(role glassRole, bg uint8) int {
		im := renderGlass(true, flatBack(style.RGB(bg, bg, bg)), liquid{role: role}, panel)
		return int(pixelAt(im, 120, 120).R)
	}
	base := sample(glassAmbient, 24)
	if base < 37 || base > 42 {
		t.Errorf("暗底侧栏亮度 %d，应与页面和浮层分别拉开层次", base)
	}
	if other := sample(glassAuto, 24); other-base < 10 {
		t.Errorf("侧栏 %d 与普通面板 %d 过于接近", base, other)
	}
	if sample(glassAmbient, 160) != sample(glassAuto, 160) {
		t.Error("亮背景下侧栏不应额外压暗")
	}
}

func TestRegularInkSwitchInThemeScope(t *testing.T) {
	useGlassStyle(t, glassFrost)
	tt := ui.NewTesterWith(func() {
		themeScope(func() {
			ui.Box().Style(style.Width(120), style.Height(44), style.Background(style.RGB(185, 185, 185))).Children(func() {
				readerGlassText("HHH").Style(style.FontSize(26), style.TextColor(style.RGB(245, 245, 245)))
			})
		})
	}, 120, 44, ui.TesterOptions{Dark: true})
	defer tt.Close()
	minInk := func(material glassStyle) uint8 {
		setGlassStyle(material)
		touch()
		tt.Frame()
		im := tt.Image()
		v := uint8(255)
		for i := 0; i < len(im.Pix); i += 4 {
			v = min(v, im.Pix[i])
		}
		return v
	}
	a, b, c := minInk(glassFrost), minInk(glassRegular), minInk(glassFrost)
	if a < 180 || b > 65 || c != a {
		t.Fatalf("亮页上切换 Regular 前后最暗像素 %d → %d → %d", a, b, c)
	}
}

func TestRegularGlassRolesAndPanelHandoff(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	// 相同的短边既可能是阅读器控件，也可能是两行菜单。
	box := ui.Rect{X: 32, Y: 40, W: 220, H: 92}
	pt := image.Pt(146, 86)
	sampleGlassPoints(t, pt)
	for _, dark := range []bool{true, false} {
		bg := uint8(255)
		if !dark {
			bg = 0
		}
		back := flatBack(style.RGB(bg, bg, bg))
		pixel := func(m ui.Material) int {
			return int(pixelAt(renderGlass(dark, back, m, box), pt.X, pt.Y).R)
		}
		clear, panel := pixel(liquid{role: glassClear}), pixel(liquid{role: glassPanel})
		if dark && (panel > 85 || clear < 170) || !dark && (panel < 175 || clear > 115) {
			t.Errorf("深色=%v 同尺寸控件 %d 和菜单 %d 未正确分层", dark, clear, panel)
		}
		m := morphSurface{Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: 24, role: glassPanel, StyleMix: 1, Alpha: 1}
		if end := pixel(m); end != panel {
			t.Errorf("深色=%v 形变终点 %d 静态 %d", dark, end, panel)
		}
		m.Drop = ui.Rect{X: 80, Y: 25, W: 36, H: 36}
		m.DropR = 18
		if end := pixel(m); end != panel {
			t.Errorf("深色=%v 吸收水滴后 %d 静态 %d", dark, end, panel)
		}
	}
}

func TestRegularInkIgnoresThinLine(t *testing.T) {
	useGlassStyle(t, glassRegular)
	y := ui.NewSignal(float32(0))
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(96), style.Height(32), style.Background(style.RGB(185, 185, 185))).Children(func() {
			ui.Box().Style(style.Position(style.Absolute), style.Top(y.Get), style.Width(96), style.Height(2), style.Background(style.RGB(55, 55, 55)))
			readerGlassText("HHH").Style(style.Width(96), style.Height(32), style.FontSize(24), style.TextColor(style.RGB(245, 245, 245)))
		})
	}, 96, 32, ui.TesterOptions{Dark: true})
	defer tt.Close()
	for i := 12; i <= 20; i++ {
		y.Set(float32(i))
		tt.Frame()
		im := tt.Image()
		lo, hi := uint8(255), uint8(0)
		for j := 0; j < len(im.Pix); j += 4 {
			lo, hi = min(lo, im.Pix[j]), max(hi, im.Pix[j])
		}
		if lo > 40 || hi > 200 {
			t.Fatalf("背景细线位于 %d 时文字发生反色，亮度 %d..%d", i, lo, hi)
		}
	}
}

func TestRegularGlassNearWhiteOutline(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	sampleGlassPoints(t, image.Pt(70, 20), image.Pt(70, 38))
	im := renderGlass(false, flatBack(style.RGB(250, 250, 250)), liquid{interactive: true, role: glassClear}, ui.Rect{X: 20, Y: 20, W: 100, H: 36})
	center, rim := int(pixelAt(im, 70, 38).R), int(pixelAt(im, 70, 20).R)
	if center-rim < 12 || rim < 210 {
		t.Errorf("近白卡片上按钮中心 %d，轮廓 %d", center, rim)
	}
}

func TestSidebarHoverTranslucent(t *testing.T) {
	for theme, nav := range navThemes {
		if a := nav.SurfaceHover.A; a <= 0 || a >= navSelected(theme).A {
			t.Errorf("深色=%v，悬停底色应比选中底色更透明，得到 %v", theme.Dark, nav.SurfaceHover)
		}
	}
}

func TestRegularGlassMaskedControls(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	sampleGlassPoints(t, image.Pt(24, 16), image.Pt(72, 16))
	for _, bg := range []uint8{55, 210} {
		dark := bg == 55
		render := func(mask bool) [2]int {
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(style.Width(96), style.Height(32), style.Background(style.RGB(bg, bg, bg))).Children(func() {
					el := ui.Box().Style(style.Width(96), style.Height(32))
					if mask {
						el.Effect(morphMaskEffect{Platter: ui.Rect{W: 96, H: 32}, Alpha: 1, Zoom: 1})
					}
					el.DrawOver(func(p *ui.Painter, _ ui.Rect) {
						track := ui.Rect{W: 48, H: 32}
						p.Fill(track, tabsTrackColor(p.Theme()), 16)
						paintRegularTabsLens(p, track, 0)
						liquid{interactive: true, role: glassClear}.PaintMaterial(p, ui.Rect{X: 48, W: 48, H: 32}, [4]float32{16, 16, 16, 16})
					})
				})
			}, 96, 32, ui.TesterOptions{Dark: dark})
			defer tt.Close()
			im := tt.Image()
			scale := im.Bounds().Dx() / 96
			return [2]int{int(im.RGBAAt(24*scale, 16*scale).G), int(im.RGBAAt(72*scale, 16*scale).G)}
		}
		idle, moving := render(false), render(true)
		for i, name := range []string{"分段", "按钮"} {
			if d := moving[i] - idle[i]; moving[i] <= int(bg) || d < -20 || d > 20 {
				t.Errorf("深色=%v，%s 底色 %d，静止 %d，遮罩内 %d", dark, name, bg, idle[i], moving[i])
			}
		}
	}
}
