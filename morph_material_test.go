package main

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// morphSingleCase 跑 TestMorphSurfaceSingleMatchesStatic 的一条「样式×深色」用例：
// 普通面板、按钮四态都要和 morphSurface 逐点一致，
// 任何一点色差超过 2 就失败。拆成多个顶层测试是为了让 testall 的 LPT 分片把原来
// 两分钟级的单条测试摊到不同进程；每条仍然标 heavyTest，快速层跳过的用例集合不变。
func morphSingleCase(t *testing.T, name string, style glassStyle, reduce, dark bool) {
	t.Helper()
	fullGlass(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	setGlassStyle(style)

	box := ui.Rect{X: 50, Y: 40, W: 260, H: 160}
	const rad = float32(24)
	points := map[string]image.Point{
		"中心": {180, 120},
		"透镜": {60, 120},
		"顶边": {180, 41},
		"左边": {51, 120},
		"圆角": {62, 52},
		"外部": {180, 230},
	}

	renderStatic := func(dark, reduce, interactive bool, tint s.Color, hover bool) *image.RGBA {
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.Palette.Background)).Children(func() {
				stripeBack()
				if !interactive {
					// TODO(mygo 1.0): .Left(box.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Top(box.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					navGlass(ui.Box().Style(s.Position(s.Absolute), s.Left(box.X), s.Top(box.Y), s.Radius(rad)).Style(s.Width(box.W), s.Height(box.H)))
					return
				}
				// TODO(mygo 1.0): .Left(box.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Top(box.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				b := ui.ButtonBase().Style(s.Position(s.Absolute), s.Left(box.X), s.Top(box.Y), s.Radius(rad)).Style(s.Width(box.W), s.Height(box.H))
				g := liquid{interactive: true, tint: tint}
				// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Style(s.Background(s.Transparent)).Material(g).Style(s.BorderWidth(1), s.BorderColor(s.Transparent))
			})
		}, float32(400), float32(300), ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: reduce},
		})
		if interactive && hover {
			tt.MoveTo(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2})
		} else {
			tt.MoveTo(ui.Point{X: 5, Y: 5})
		}
		tt.Frame()
		return tt.Image()
	}

	renderMorph := func(dark, reduce bool, m morphSurface) *image.RGBA {
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.Palette.Background)).Children(func() {
				stripeBack()
				// TODO(mygo 1.0): .Left(box.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Top(box.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Position(s.Absolute), s.Left(box.X), s.Top(box.Y)).Style(s.Width(box.W), s.Height(box.H)).Material(m)
			})
		}, float32(400), float32(300), ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: reduce},
		})
		return tt.Image()
	}

	th := lightTheme
	if dark {
		th = darkTheme
	}

	// 1. 普通面板（与 navGlass 对比），光学等级同弹出面板
	wantPanel := renderStatic(dark, reduce, false, s.Color{}, false)
	gotPanel := renderMorph(dark, reduce, morphSurface{
		Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: rad, StyleMix: 1, Alpha: 1,
		Role: glassRoleSurface,
	})
	for ptName, pt := range points {
		a, b := pixelAt(wantPanel, pt.X, pt.Y), pixelAt(gotPanel, pt.X, pt.Y)
		if gap := colorGap(a, b); gap > 2 {
			t.Errorf("%s 深色=%v 普通面板 %s: navGlass=%v morph=%v (差=%d)", name, dark, ptName, a, b, gap)
		}
	}

	// 2. 按钮普通、选中与悬停态（与 glassButton 对比）
	for _, st := range []struct {
		label string
		tint  s.Color
		hover bool
	}{
		{"普通按钮", s.Color{}, false},
		{"选中按钮", glassOnTint(th), false},
		{"悬停按钮", s.Color{}, true},
		{"选中悬停", glassOnTint(th), true},
	} {
		wantBtn := renderStatic(dark, reduce, true, st.tint, st.hover)
		h := float32(0)
		if st.hover {
			h = 1
		}
		gotBtn := renderMorph(dark, reduce, morphSurface{
			Platter: ui.Rect{W: box.W, H: box.H}, PlatterR: rad,
			PlatterInteractive: true, PlatterTint: st.tint,
			Hover: h, StyleMix: 1, Alpha: 1,
		})
		for ptName, pt := range points {
			a, b := pixelAt(wantBtn, pt.X, pt.Y), pixelAt(gotBtn, pt.X, pt.Y)
			if gap := colorGap(a, b); gap > 2 {
				t.Errorf("%s 深色=%v %s %s: glassButton=%v morph=%v (差=%d)", name, dark, st.label, ptName, a, b, gap)
			}
		}
	}

}

func TestMorphSurfaceSingleMatchesStaticLiquidLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "液态玻璃", glassLiquid, false, false)
}

func TestMorphSurfaceSingleMatchesStaticLiquidDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "液态玻璃", glassLiquid, false, true)
}

func TestMorphSurfaceSingleMatchesStaticMygoLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "标准玻璃", glassMygo, false, false)
}

func TestMorphSurfaceSingleMatchesStaticMygoDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "标准玻璃", glassMygo, false, true)
}

func TestMorphSurfaceSingleMatchesStaticFrostLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "磨砂", glassFrost, false, false)
}

func TestMorphSurfaceSingleMatchesStaticFrostDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "磨砂", glassFrost, false, true)
}

func TestMorphSurfaceSingleMatchesStaticSolidLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "实底", glassSolid, false, false)
}

func TestMorphSurfaceSingleMatchesStaticSolidDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "实底", glassSolid, false, true)
}

func TestMorphSurfaceSingleMatchesStaticReduceLight(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "减少透明度", glassLiquid, true, false)
}

func TestMorphSurfaceSingleMatchesStaticReduceDark(t *testing.T) {
	heavyTest(t)
	morphSingleCase(t, "减少透明度", glassLiquid, true, true)
}

// nearOutline 判断像素中心是否在圆角矩形轮廓两侧 within 以内。
func nearOutline(r ui.Rect, radius float32, x, y int, within float64) bool {
	rad := float64(radius)
	qx := math.Abs(float64(x)+0.5-float64(r.X+r.W/2)) - float64(r.W)/2 + rad
	qy := math.Abs(float64(y)+0.5-float64(r.Y+r.H/2)) - float64(r.H)/2 + rad
	d := math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - rad
	return math.Abs(d) <= within
}

func TestMorphSurfaceSolidStartEndExact(t *testing.T) {
	useGlassStyle(t, glassSolid)
	th := lightTheme
	onTint := glassOnTint(th)
	anchor := ui.Rect{X: 40, Y: 40, W: 84, H: 36}
	card := ui.Rect{X: 40, Y: 40, W: 240, H: 180}

	staticBtn := ui.NewTesterWith(func() {
		// TODO(mygo 1.0): .Background(th.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(320), s.Height(260)).Style(s.Background(th.Background)).Children(func() {
			// TODO(mygo 1.0): .Left(anchor.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Top(anchor.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			glassButton(ui.ButtonBase().Style(s.Position(s.Absolute), s.Left(anchor.X), s.Top(anchor.Y), s.Radius(18)).Style(s.Width(anchor.W), s.Height(anchor.H)), th, true)
		})
	}, float32(320), float32(260), ui.TesterOptions{}).Image()

	for _, shader := range []bool{false, true} {
		setForTest(t, &glassShaderOnCPU, shader)
		// 起点：platter 藏于 drop 内且 merge=0、styleMix=0，应与静态按钮 100% 像素一致
		startImg := ui.NewTesterWith(func() {
			// TODO(mygo 1.0): .Background(th.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(320), s.Height(260)).Style(s.Background(th.Background)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(320), s.Height(260)).Material(morphSurface{
					Platter: ui.Rect{X: 60, Y: 48, W: 40, H: 20}, PlatterR: 10,
					Drop: anchor, DropR: 18, Merge: 0, StyleMix: 0, Alpha: 1,
					DropInteractive: true, DropTint: onTint,
				})
			})
		}, float32(320), float32(260), ui.TesterOptions{}).Image()

		for y := 41; y < 75; y++ {
			for x := 41; x < 123; x++ {
				slack := 0
				// macOS 上 mygo 把实底画成连续曲率圆角，形变着色器画圆弧，轮廓上的抗锯齿像素差几级
				if runtime.GOOS == "darwin" && nearOutline(anchor, 18, x, y, 2) {
					slack = 8
				}
				if a, b := staticBtn.RGBAAt(x, y), startImg.RGBAAt(x, y); colorGap(a, b) > slack {
					t.Fatalf("着色器=%v 起点 (%d,%d): 静态按钮=%v morph=%v", shader, x, y, a, b)
				}
			}
		}

		// 终点：styleMix=1，应与静态 navGlass 面板 100% 像素一致
		staticPanel := ui.NewTesterWith(func() {
			// TODO(mygo 1.0): .Background(th.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(320), s.Height(260)).Style(s.Background(th.Background)).Children(func() {
				// TODO(mygo 1.0): .Left(card.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Top(card.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				navGlass(ui.Box().Style(s.Position(s.Absolute), s.Left(card.X), s.Top(card.Y), s.Radius(24)).Style(s.Width(card.W), s.Height(card.H)))
			})
		}, float32(320), float32(260), ui.TesterOptions{}).Image()
		endImg := ui.NewTesterWith(func() {
			// TODO(mygo 1.0): .Background(th.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(320), s.Height(260)).Style(s.Background(th.Background)).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(320), s.Height(260)).Material(morphSurface{
					Platter: card, PlatterR: 24,
					Drop: ui.Rect{X: 70, Y: 60, W: 21, H: 9}, DropR: 4.5,
					Merge: 0, StyleMix: 1, Alpha: 1,
					DropInteractive: true, DropTint: onTint,
				})
			})
		}, float32(320), float32(260), ui.TesterOptions{}).Image()
		for _, pt := range []image.Point{{160, 130}, {50, 60}, {75, 64}} {
			if a, b := staticPanel.RGBAAt(pt.X, pt.Y), endImg.RGBAAt(pt.X, pt.Y); a != b {
				t.Fatalf("着色器=%v 终点 %v: 静态面板=%v morph=%v", shader, pt, a, b)
			}
		}
	}
	setForTest(t, &glassShaderOnCPU, false)
}

func TestMorphSurfaceLiquidBridgeAllStyles(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })

	pl := ui.Rect{X: 150, Y: 70, W: 180, H: 140}
	dr := ui.Rect{X: 82, Y: 118, W: 44, H: 44} // 间距 24 DIP，桥接中点 x=138, y=140 落在两块原始框之外且 smin = 12 - 14 = -2 < 0
	renderScene := func(style glassStyle, reduce, highContrast bool, withBridge bool, overlap bool) *image.RGBA {
		setGlassStyle(style)
		drop := dr
		if overlap {
			drop = ui.Rect{X: 120, Y: 118, W: 60, H: 44} // 故意与面板重叠，检查无双层叠影
		}
		return ui.NewTesterWith(func() {
			c := ui.Current()
			ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.Palette.Background)).Children(func() {
				stripeBack()
				if withBridge {
					ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(400), s.Height(300)).Material(morphSurface{
						Platter: pl, PlatterR: 24,
						Drop: drop, DropR: 22,
						Merge: 56, StyleMix: 0.35, Alpha: 1,
						DropInteractive: true, DropTint: glassOnTint(c.Theme()),
						AnchorMinSide: 44, CardMinSide: 140,
					})
				}
			})
		}, float32(400), float32(300), ui.TesterOptions{
			Preferences: ui.Preferences{ReduceTransparency: reduce, HighContrast: highContrast},
		}).Image()
	}

	for _, mc := range []struct {
		name   string
		style  glassStyle
		reduce bool
	}{
		{"液态玻璃", glassLiquid, false},
		{"标准玻璃", glassMygo, false},
		{"磨砂", glassFrost, false},
		{"实底", glassSolid, false},
		{"减少透明度", glassLiquid, true},
	} {
		bg := renderScene(mc.style, mc.reduce, false, false, false)
		bridged := renderScene(mc.style, mc.reduce, false, true, false)

		// 1. 桥接中点 (138, 140) 处于两块间距正中，必须形成液桥而非透出背景
		bgMid := pixelAt(bg, 138, 140)
		gotMid := pixelAt(bridged, 138, 140)
		if gap := colorGap(bgMid, gotMid); gap < 12 {
			t.Errorf("%s 桥接中点 (138,140) 未形成液桥：背景=%v 渲染=%v (差=%d)", mc.name, bgMid, gotMid, gap)
		}
		// 桥接点上下外侧 (138, 85) 仍应保持背景
		if gap := colorGap(pixelAt(bg, 138, 85), pixelAt(bridged, 138, 85)); gap > 2 {
			t.Errorf("%s 桥外侧 (138,85) 误涂颜色", mc.name)
		}

		// 2. 重叠状态沿水平中心线 y=140 扫描（从水滴 x=135 到面板 x=220），检查无双层叠影硬断层
		over := renderScene(mc.style, mc.reduce, false, true, true)
		if mc.style == glassSolid || mc.reduce {
			// 实底色在水平扫线上应平滑连续渐变（不出现阶跃跳变）
			prev := pixelAt(over, 135, 140)
			for x := 136; x <= 220; x++ {
				cur := pixelAt(over, x, 140)
				if step := colorGap(prev, cur); step > 4 {
					t.Errorf("%s 重叠液桥扫描 x=%d 出现颜色跳变：%v -> %v (step=%d)", mc.name, x, prev, cur, step)
				}
				prev = cur
			}
		} else if mc.style == glassMygo {
			// 标准玻璃过面板左边界 x=150 时，不得从单层跳暗为双层叠玻璃
			beforeEdge := pixelAt(over, 146, 140)
			afterEdge := pixelAt(over, 154, 140)
			// 同在红条或黑条下时，跨过 x=150 只是 tint 渐变，亮度差应很小
			if math.Abs(float64(beforeEdge.R)-float64(afterEdge.R)) > 25 {
				t.Errorf("标准玻璃跨越面板边界 (146->154) 疑似双层叠影：%v -> %v", beforeEdge, afterEdge)
			}
		}
	}

	// 验证实底高对比度融合轮廓 1 DIP 描边（取直边中点避开圆角切角）
	hcSolid := renderScene(glassSolid, false, true, true, false)
	edgePx := pixelAt(hcSolid, 240, 70)
	insidePx := pixelAt(hcSolid, 240, 140)
	if colorGap(edgePx, insidePx) < 4 {
		t.Errorf("高对比度实底融合轮廓未描边：edge=%v inside=%v", edgePx, insidePx)
	}
}

func TestMorphSurfaceCPUFallbackAndHook(t *testing.T) {
	savedHook := morphContourPathFn
	setForTest(t, &glassShaderOnCPU, false)
	t.Cleanup(func() {
		morphContourPathFn = savedHook
		applyGlassConfig(&config{})
	})

	// 默认 init() 应已接入 morphContourPath，非加速路径下直接形成连续 SDF 液桥
	if morphContourPathFn == nil {
		t.Fatal("init() 未接入 morphContourPathFn")
	}
	pl := ui.Rect{X: 140, Y: 70, W: 160, H: 140}
	dr := ui.Rect{X: 80, Y: 118, W: 44, H: 44} // 间距 16 DIP，桥接中点 (132, 140) 处 smin = 8 - 12 = -4 < 0
	for _, style := range []glassStyle{glassLiquid, glassMygo, glassFrost, glassSolid} {
		setGlassStyle(style)
		bg := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(360), s.Height(260)).Children(func() { stripeBack() })
		}, float32(360), float32(260), ui.TesterOptions{}).Image()

		got := ui.NewTesterWith(func() {
			c := ui.Current()
			ui.Box().Style(s.Width(360), s.Height(260)).Children(func() {
				stripeBack()
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(360), s.Height(260)).Material(morphSurface{
					Platter: pl, PlatterR: 20, Drop: dr, DropR: 22, Merge: 48,
					StyleMix: 0.4, Alpha: 0.9, DropInteractive: true, DropTint: glassOnTint(c.Theme()),
				})
			})
		}, float32(360), float32(260), ui.TesterOptions{}).Image()

		if gap := colorGap(bg.RGBAAt(132, 140), got.RGBAAt(132, 140)); gap < 10 {
			t.Errorf("默认 CPU SDF 轮廓 %v 桥接中点未绘制：bg=%v got=%v", style, bg.RGBAAt(132, 140), got.RGBAAt(132, 140))
		}
	}

	// 验证自定义轮廓钩子可替换
	morphContourPathFn = func(pl ui.Rect, plR float32, dr ui.Rect, drR, merge float32) ui.Path {
		var p ui.Path
		morphAppendRoundRect(&p, pl, plR)
		morphAppendRoundRect(&p, dr, drR)
		bridge := ui.Rect{
			X: min(dr.X+dr.W/2, pl.X+pl.W/2),
			Y: dr.Y + 4,
			W: max(pl.X-dr.X, 1),
			H: dr.H - 8,
		}
		morphAppendRoundRect(&p, bridge, 4)
		return p
	}
	drHook := ui.Rect{X: 70, Y: 118, W: 44, H: 44} // 桥接中点 (127, 140)
	for _, style := range []glassStyle{glassLiquid, glassMygo, glassFrost, glassSolid} {
		setGlassStyle(style)
		bg := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(360), s.Height(260)).Children(func() { stripeBack() })
		}, float32(360), float32(260), ui.TesterOptions{}).Image()

		got := ui.NewTesterWith(func() {
			c := ui.Current()
			ui.Box().Style(s.Width(360), s.Height(260)).Children(func() {
				stripeBack()
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(360), s.Height(260)).Material(morphSurface{
					Platter: pl, PlatterR: 20, Drop: drHook, DropR: 22, Merge: 48,
					StyleMix: 0.4, Alpha: 0.9, DropInteractive: true, DropTint: glassOnTint(c.Theme()),
				})
			})
		}, float32(360), float32(260), ui.TesterOptions{}).Image()

		if gap := colorGap(bg.RGBAAt(127, 140), got.RGBAAt(127, 140)); gap < 10 {
			t.Errorf("CPU 回退钩子 %v 桥接中点未绘制：bg=%v got=%v", style, bg.RGBAAt(127, 140), got.RGBAAt(127, 140))
		}
	}

	// nil 钩子时回退双圆角矩形也不 panic 且可正常绘制
	morphContourPathFn = nil
	setGlassStyle(glassSolid)
	noHook := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(360), s.Height(260)).Style(s.Background(s.RGB(240, 240, 240))).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(360), s.Height(260)).Material(morphSurface{
				Platter: pl, PlatterR: 20, Drop: dr, DropR: 22, Merge: 48,
				StyleMix: 0.5, Alpha: 1, DropInteractive: true,
			})
		})
	}, float32(360), float32(260), ui.TesterOptions{}).Image()
	if noHook.RGBAAt(92, 140) == (color.RGBA{240, 240, 240, 255}) || noHook.RGBAAt(200, 140) == (color.RGBA{240, 240, 240, 255}) {
		t.Errorf("nil 钩子 CPU 回退未绘制水滴或面板")
	}
}

func TestMorphMaskEffect(t *testing.T) {
	savedHook := morphContourPathFn
	t.Cleanup(func() {
		morphContourPathFn = savedHook
	})

	bgCol := s.RGB(240, 240, 240)
	fgCol := s.RGB(20, 100, 220)
	bgRGBA := color.RGBA{240, 240, 240, 255}
	fgRGBA := color.RGBA{20, 100, 220, 255}

	renderMasked := func(shader bool, fx morphMaskEffect, dx, dy float32) *image.RGBA {
		setForTest(t, &glassShaderOnCPU, shader)
		return ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(300), s.Height(240)).Style(s.Background(bgCol)).Children(func() {
				// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
				// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Background(fgCol)).Style(s.Width(200), s.Height(160)).
					Style(s.Origin(0.5, 0.5)).Style(s.ScaleX(fx.Zoom), s.ScaleY(fx.Zoom)).Style(s.Translate(dx, dy)).
					Effect(fx)
			})
		}, float32(300), float32(240), ui.TesterOptions{}).Image()
	}

	// 1. 缩放与偏移裁剪 + merge<=0.01 不泄露进独立水滴 + 组 Alpha
	pl := ui.Rect{X: 110, Y: 50, W: 100, H: 80} // center=(160, 90), cardCenter=(100, 80) -> dx=60, dy=10, zoom=0.5
	dr := ui.Rect{X: 40, Y: 60, W: 50, H: 50}   // 独立水滴位于左侧（部分可能落入缩放前内容投影，merge=0 时绝不能显示内容）
	for _, shader := range []bool{false, true} {
		// 1a. merge = 0, alpha = 1
		img1 := renderMasked(shader, morphMaskEffect{
			Platter: pl, PlatterRadius: 12,
			Drop: dr, DropRadius: 25, Merge: 0,
			CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 0.5, Alpha: 1,
		}, 60, 10)
		if got := img1.RGBAAt(160, 90); got != fgRGBA {
			t.Errorf("着色器=%v 面板内点未显示内容：%v != %v", shader, got, fgRGBA)
		}
		if got := img1.RGBAAt(105, 90); got != bgRGBA {
			t.Errorf("着色器=%v 面板外未裁剪：%v != %v", shader, got, bgRGBA)
		}
		if got := img1.RGBAAt(70, 85); got != bgRGBA {
			t.Errorf("着色器=%v merge=0 时独立水滴不应泄露内容：%v != %v", shader, got, bgRGBA)
		}

		// 1b. alpha = 0 应完全透明
		img0 := renderMasked(shader, morphMaskEffect{
			Platter: pl, PlatterRadius: 12,
			CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 0.5, Alpha: 0,
		}, 60, 10)
		if got := img0.RGBAAt(160, 90); got != bgRGBA {
			t.Errorf("着色器=%v alpha=0 仍显示内容：%v", shader, got)
		}
	}

	// 2. 对比 Alpha=0.5 时 GPU 着色器路径与 CPU 原生快速路径（ImageRegion + Tint）
	fxHalf := morphMaskEffect{
		Platter: ui.Rect{X: 40, Y: 30, W: 120, H: 100}, PlatterRadius: 16,
		CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 1, Alpha: 0.5,
	}
	gpuHalf := renderMasked(true, fxHalf, 0, 0)
	cpuHalf := renderMasked(false, fxHalf, 0, 0)
	// TODO(mygo 1.0): .Mix is not in 1.0: see docs/ui/migration.md
	wantHalf := bgCol.Mix(fgCol, 0.5)
	wantHalfRGBA := color.RGBA{wantHalf.R, wantHalf.G, wantHalf.B, 255}
	if gap := colorGap(gpuHalf.RGBAAt(100, 80), wantHalfRGBA); gap > 2 {
		t.Errorf("GPU alpha=0.5 混合误差过大：got=%v want=%v", gpuHalf.RGBAAt(100, 80), wantHalfRGBA)
	}
	if gap := colorGap(cpuHalf.RGBAAt(100, 80), gpuHalf.RGBAAt(100, 80)); gap > 2 {
		t.Errorf("CPU 与 GPU 裁剪 alpha=0.5 不一致：cpu=%v gpu=%v", cpuHalf.RGBAAt(100, 80), gpuHalf.RGBAAt(100, 80))
	}

	// 3. merge > 0.01 时融合桥接区可透出内容（且安装钩子时 CPU 快速路径也能沿融合路径裁剪）
	morphContourPathFn = func(pl ui.Rect, plR float32, dr ui.Rect, drR, merge float32) ui.Path {
		var p ui.Path
		morphAppendRoundRect(&p, pl, plR)
		morphAppendRoundRect(&p, dr, drR)
		morphAppendRoundRect(&p, ui.Rect{X: dr.X + dr.W/2, Y: dr.Y + 2, W: max(pl.X-dr.X, 1), H: dr.H - 4}, 4)
		return p
	}
	fxBridge := morphMaskEffect{
		Platter: ui.Rect{X: 110, Y: 40, W: 80, H: 80}, PlatterRadius: 12,
		Drop: ui.Rect{X: 40, Y: 55, W: 50, H: 50}, DropRadius: 25, Merge: 56,
		CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 1, Alpha: 1,
	}
	for _, shader := range []bool{false, true} {
		img := renderMasked(shader, fxBridge, 50, 0)
		if got := img.RGBAAt(100, 80); got != fgRGBA {
			t.Errorf("着色器=%v merge>0.01 融合桥点 (100,80) 应显示内容：got=%v want=%v", shader, got, fgRGBA)
		}
		if got := img.RGBAAt(100, 20); got != bgRGBA {
			t.Errorf("着色器=%v merge>0.01 融合桥外侧 (100,20) 应被裁剪：got=%v want=%v", shader, got, bgRGBA)
		}
	}
}

// TestMorphShadersD3D11 编译全部四个着色器并在 Direct3D 11 离屏渲染，逐像素对比 CPU 参考图像。
func TestMorphShadersD3D11(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })

	styles := []struct {
		name  string
		style glassStyle
	}{
		{"liquid", glassLiquid},
		{"mygo", glassMygo},
		{"frost", glassFrost},
		{"solid", glassSolid},
	}

	for _, st := range styles {
		setGlassStyle(st.style)
		comp := render.Composition{
			Width: 240, Height: 160, Frames: 1, Scale: 1,
			View: func(_ render.Frame) {
				c := ui.Current()
				ui.Box().Style(s.Width(240), s.Height(160)).Style(s.Background(s.Palette.Background)).Children(func() {
					ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(240), s.Height(160)).Children(func() {
						cols := []s.Color{s.RGB(220, 60, 60), s.RGB(35, 35, 40), s.RGB(60, 130, 230), s.RGB(245, 245, 245)}
						for i := range 12 {
							// TODO(mygo 1.0): .Background(cols[i%len(cols)]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Box().Style(s.Width(20), s.Height(160)).Style(s.Background(cols[i%len(cols)]))
						}
					})
					ui.Box().Style(s.Position(s.Absolute), s.Left(10), s.Top(10)).Style(s.Width(220), s.Height(140)).Material(morphSurface{
						Platter: ui.Rect{X: 70, Y: 10, W: 140, H: 120}, PlatterR: 20,
						Drop: ui.Rect{X: 10, Y: 48, W: 44, H: 44}, DropR: 22,
						Merge: 44, StyleMix: 0.4, Hover: 0.5, Alpha: 1,
						DropInteractive: true, DropTint: glassOnTint(c.Theme()),
						AnchorMinSide: 44, CardMinSide: 120,
					})
					ui.Box().Style(s.Position(s.Absolute), s.Left(80), s.Top(20), s.Background(s.RGBA(20, 110, 210, 0.85))).Style(s.Width(140), s.Height(120)).
						Effect(morphMaskEffect{
							Platter: ui.Rect{X: 20, Y: 15, W: 100, H: 90}, PlatterRadius: 16,
							CardCenter: ui.Point{X: 70, Y: 60}, Zoom: 1, Alpha: 0.9,
						})
				})
			},
		}

		gpuImg, err := render.Still(comp, 0, render.Options{Renderer: render.GPU})
		if err != nil {
			t.Skip("无可用 Direct3D 11 渲染设备：", err)
		}
		cpuImg, err := render.Still(comp, 0, render.Options{Renderer: render.CPU})
		if err != nil {
			t.Fatalf("%s CPU 渲染失败：%v", st.name, err)
		}
		off, worst := 0, 0
		var worstAt image.Point
		for y := range comp.Height {
			for x := range comp.Width {
				g := colorGap(gpuImg.RGBAAt(x, y), cpuImg.RGBAAt(x, y))
				if g > worst {
					worst, worstAt = g, image.Pt(x, y)
				}
				if g > 4 {
					off++
				}
			}
		}
		if worst > 32 || off*100 > comp.Width*comp.Height {
			t.Errorf("%s D3D11 与 CPU 渲染偏差：%d 像素差>4，最大差=%d 于 %v (gpu=%v cpu=%v)",
				st.name, off, worst, worstAt, gpuImg.RGBAAt(worstAt.X, worstAt.Y), cpuImg.RGBAAt(worstAt.X, worstAt.Y))
		}
	}
}

func BenchmarkMorphMaskCPU(b *testing.B) {
	setForTest(b, &glassShaderOnCPU, false)
	fx := morphMaskEffect{
		Platter: ui.Rect{X: 20, Y: 20, W: 160, H: 120}, PlatterRadius: 18,
		CardCenter: ui.Point{X: 100, Y: 80}, Zoom: 0.8, Alpha: 0.85,
	}
	tt := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(240), s.Height(180)).Style(s.Background(s.Palette.Background)).Children(func() {
			// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
			// TODO(mygo 1.0): a transform's origin is an attribute in 1.0 (s.Origin(x, y), fractions of the box, its center when not set)
			ui.Box().Style(s.Position(s.Absolute), s.Left(20), s.Top(10), s.Background(s.RGB(40, 120, 220))).Style(s.Width(200), s.Height(160)).
				Style(s.Origin(0.5, 0.5)).Style(s.ScaleX(fx.Zoom), s.ScaleY(fx.Zoom)).Effect(fx)
		})
	}, float32(240), float32(180), ui.TesterOptions{})
	tt.Image()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

// 替代已清理的 TestMygoDropOnlyOutsidePanel：验证标准玻璃（含 CPU 回退与着色器路径）重叠时不叠第二层玻璃，伸出部分正常绘制。
func TestMorphSurfaceMygoNoDoubleGlassOverlap(t *testing.T) {
	heavyTest(t)
	setGlassStyle(glassMygo)
	t.Cleanup(func() {
		applyGlassConfig(&config{})
	})

	platter := ui.Rect{X: 20, Y: 60, W: 300, H: 200}
	drop := ui.Rect{X: 120, Y: 30, W: 100, H: 60} // 上半截伸出面板，下半截压在面板上
	render := func(shader, withDrop bool, merge float32) *image.RGBA {
		setForTest(t, &glassShaderOnCPU, shader)
		m := morphSurface{
			Platter: platter, PlatterR: 24, StyleMix: 1, Alpha: 1,
			AnchorMinSide: 200, CardMinSide: 200,
		}
		if withDrop {
			m.Drop, m.DropR, m.Merge = drop, 30, merge
		}
		return ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.RGB(239, 239, 239))).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(400), s.Height(300)).Material(m)
			})
		}, float32(400), float32(300), ui.TesterOptions{}).Image()
	}

	for _, shader := range []bool{false, true} {
		plain := render(shader, false, 0)
		both := render(shader, true, 0)
		k := plain.Bounds().Dx() / 400
		at := func(img *image.RGBA, x, y int) color.RGBA { return img.RGBAAt(x*k, y*k) }
		if a, b := at(plain, 170, 75), at(both, 170, 75); colorGap(a, b) > 2 {
			t.Errorf("着色器=%v 重叠处叠了第二层玻璃：只有面板 %v，加上水滴 %v", shader, a, b)
		}
		if a, b := at(plain, 170, 45), at(both, 170, 45); colorGap(a, b) < 4 {
			t.Errorf("着色器=%v 伸出面板的水滴没画出来：%v 与 %v", shader, a, b)
		}
	}
}

func BenchmarkStandardGlassUniforms(b *testing.B) {
	sh := standardGlassShape{
		platter:    ui.Rect{X: glassPad, Y: glassPad, W: 180, H: 80},
		radii:      [4]float32{20, 20, 20, 20},
		drop:       ui.Rect{X: 12, Y: 24, W: 44, H: 44},
		dropRadius: 22,
		merge:      36,
		styleMix:   0.5,
		alpha:      1,
		minSide:    44,
	}
	mat := standardGlassMaterial(sh.minSide, 1, 0.5, false, false)
	tint := [4]float32{0.2, 0.5, 0.9, 0.2}
	b.ReportAllocs()
	for b.Loop() {
		v := standardGlassValuesPool.Get().(*shader.Values)
		v.Vec4(uStdPlatter, sh.platter.X, sh.platter.Y, sh.platter.W, sh.platter.H).
			Vec4(uStdPlatterRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
			Vec4(uStdDrop, sh.drop.X, sh.drop.Y, sh.drop.W, sh.drop.H).
			Float(uStdDropRadius, sh.dropRadius).
			Float(uStdMerge, sh.merge).
			Float(uStdBezel, mat.bezel).
			Float(uStdRefraction, mat.refraction).
			Float(uStdRim, mat.rim).
			Float(uStdRimWidth, mat.rimWidth).
			Float(uStdLow, mat.low).
			Float(uStdHigh, mat.high).
			Float(uStdCurve, mat.curve).
			Float(uStdSaturation, mat.saturation).
			Vec4(uStdPlatterTint, tint[0], tint[1], tint[2], tint[3]).
			Vec4(uStdDropTint, tint[0], tint[1], tint[2], tint[3]).
			Float(uStdStyleMix, sh.styleMix).
			Float(uStdAlpha, sh.alpha)
		standardGlassValuesPool.Put(v)
	}
}

func BenchmarkSolidMorphUniforms(b *testing.B) {
	sh := solidMorphShape{
		platter:    ui.Rect{X: glassPad, Y: glassPad, W: 180, H: 80},
		radii:      [4]float32{20, 20, 20, 20},
		drop:       ui.Rect{X: 12, Y: 24, W: 44, H: 44},
		dropRadius: 22,
		merge:      36,
		styleMix:   0.5,
		alpha:      1,
	}
	col := [4]float32{0.9, 0.9, 0.9, 1}
	b.ReportAllocs()
	for b.Loop() {
		v := solidMorphValuesPool.Get().(*shader.Values)
		v.Vec4(uSolidPlatter, sh.platter.X, sh.platter.Y, sh.platter.W, sh.platter.H).
			Vec4(uSolidPlatterRadii, sh.radii[0], sh.radii[1], sh.radii[2], sh.radii[3]).
			Vec4(uSolidDrop, sh.drop.X, sh.drop.Y, sh.drop.W, sh.drop.H).
			Float(uSolidDropRadius, sh.dropRadius).
			Float(uSolidMerge, sh.merge).
			Vec4(uSolidPlatterColor, col[0], col[1], col[2], col[3]).
			Vec4(uSolidDropColor, col[0], col[1], col[2], col[3]).
			Vec4(uSolidBorderColor, 0, 0, 0, 0).
			Float(uSolidBorderWidth, 0).
			Float(uSolidStyleMix, sh.styleMix).
			Float(uSolidAlpha, sh.alpha)
		solidMorphValuesPool.Put(v)
	}
}

func BenchmarkGlassStandardUniforms(b *testing.B) { BenchmarkStandardGlassUniforms(b) }
func BenchmarkMorphSolidUniforms(b *testing.B)    { BenchmarkSolidMorphUniforms(b) }
