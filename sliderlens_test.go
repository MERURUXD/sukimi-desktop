package main

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func renderSliderLensScene(dark bool, style glassStyle, lift float32, box ui.Rect) *image.RGBA {
	saved := glassStyleNow
	setGlassStyle(style)
	defer setGlassStyle(saved)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Size(400, 300).Background(ui.RGB(20, 20, 20)).Children(func() {
			// 高对比度黑白竖条纹，便于检验边缘色散（R!=B）与放大位移。
			ui.Row(c).Absolute().Left(0).Top(0).Size(400, 300).Children(func() {
				for i := range 20 {
					col := ui.RGB(18, 18, 18)
					if i%2 == 1 {
						col = ui.RGB(245, 245, 245)
					}
					ui.Box(c).Size(20, 300).Background(col)
				}
			})
			ui.Box(c).Absolute().Left(0).Top(0).Size(400, 300).DrawOver(func(p *ui.Painter, _ ui.Rect) {
				paintSliderLens(p, sliderLensParams{
					box:        box,
					lift:       lift,
					zoom:       0.10,
					rimRatio:   0.40,
					rimMax:     16,
					shiftRatio: 0.90,
					dispersion: 0.22,
				})
			})
		})
	}, 400, 300, ui.TesterOptions{Dark: dark})
	return tt.Image()
}

func maxChromaInRect(img *image.RGBA, x0, y0, x1, y1 int) int {
	k := img.Bounds().Dx() / 400
	best := 0
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			c := img.RGBAAt(x*k, y*k)
			hi := max(int(c.R), max(int(c.G), int(c.B)))
			lo := min(int(c.R), min(int(c.G), int(c.B)))
			if d := hi - lo; d > best {
				best = d
			}
		}
	}
	return best
}

func TestSliderLensLiquidRefractsAndDisperses(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	// 胶囊跨越 120..260（覆盖多条黑白边界），边缘折射带落在 120..136 与 244..260。
	box := ui.Rect{X: 120, Y: 120, W: 140, H: 44}
	liquidImg := renderSliderLensScene(true, glassLiquid, 1, box)
	// 液态玻璃在黑白高对比度条纹上应因色散产生明显的通道分离（R/B 差值）。
	if ch := maxChromaInRect(liquidImg, 121, 122, 259, 162); ch < 12 {
		t.Fatalf("液态玻璃滑块镜片在黑白边界上未产生色散折射，最大色差仅 %d", ch)
	}

	// 磨砂模式应为干净放大镜片（黑白底上无色散分离）。
	frostImg := renderSliderLensScene(true, glassFrost, 1, box)
	if ch := maxChromaInRect(frostImg, 121, 122, 259, 162); ch > 2 {
		t.Fatalf("磨砂模式简单放大镜片不应有色散，实测最大色差 %d", ch)
	}

	// MyGo 标准玻璃模式应折射但无色散。
	mygoImg := renderSliderLensScene(true, glassMygo, 1, box)
	if ch := maxChromaInRect(mygoImg, 121, 122, 259, 162); ch > 2 {
		t.Fatalf("MyGo 标准玻璃滑块镜片不应有色散，实测最大色差 %d", ch)
	}

	// 液态玻璃模式调参把色散归零后，滑块镜片的色散也应随之消失。
	savedTuned := glassTuned[1]
	t.Cleanup(func() { setGlassTuning(true, savedTuned) })
	zeroDisp := savedTuned
	zeroDisp.Dispersion = 0
	setGlassTuning(true, zeroDisp)
	zeroDispImg := renderSliderLensScene(true, glassLiquid, 1, box)
	if ch := maxChromaInRect(zeroDispImg, 121, 122, 259, 162); ch > 2 {
		t.Fatalf("液态玻璃色散调为 0 后，滑块镜片仍出现色差 %d", ch)
	}
	setGlassTuning(true, savedTuned)

	// 磨砂模式确实对下方条纹做了放大：离中心偏左的条纹边（x=160）会被拉向远离中心的位置。
	plainImg := renderSliderLensScene(true, glassSolid, 1, box)
	diffs := 0
	for x := 150; x <= 230; x++ {
		a := pixelAt(frostImg, x, 142)
		b := pixelAt(plainImg, x, 142)
		if math.Abs(float64(int(a.R)-int(b.R))) > 30 {
			diffs++
		}
	}
	if diffs < 4 {
		t.Fatalf("磨砂模式放大镜片未对下方内容产生放大位移（显著差异像素仅 %d）", diffs)
	}
}

func TestSliderLensModeFollowsStyleAndReduceTransparency(t *testing.T) {
	saved := glassStyleNow
	t.Cleanup(func() { setGlassStyle(saved) })

	check := func(style glassStyle, reduce bool, want sliderLensKind) {
		setGlassStyle(style)
		var got sliderLensKind
		tt := ui.NewTesterWith(func(c *ui.Context) {
			ui.Box(c).Size(100, 100).Draw(func(p *ui.Painter, _ ui.Rect) {
				got = sliderLensMode(p)
			})
		}, 100, 100, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceTransparency: reduce},
		})
		tt.Frame()
		if got != want {
			t.Errorf("style=%d reduce=%v: got %d, want %d", style, reduce, got, want)
		}
	}

	check(glassLiquid, false, sliderLensLiquid)
	check(glassMygo, false, sliderLensStandard)
	check(glassFrost, false, sliderLensMagnify)
	check(glassSolid, false, sliderLensSolid)
	check(glassLiquid, true, sliderLensSolid)
	check(glassFrost, true, sliderLensSolid)
}

func TestCapsuleTabsSlidesAndSelects(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Padding(20).Children(func() {
			capsuleTabs(c.Key("tabs"), &sel, "首页", "书库", "历史").Label("导航")
		})
	}, 600, 120, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame() // 拿到首帧后的 LayoutBounds

	r, ok := tt.Find("历史")
	if !ok {
		t.Fatal("找不到「历史」选项卡")
	}
	before := tt.Image()
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	if sel != 2 {
		t.Fatalf("点击后应选中索引 2，实际 %d", sel)
	}
	// 推进一帧动画（滑动中途），画面应随滑块移动变化，且推进足够长时间后落定。
	tt.Advance(60 * time.Millisecond)
	mid := tt.Image()
	tt.Advance(450 * time.Millisecond)
	settled := tt.Image()
	if imageEqual(before, mid) {
		t.Fatal("切换选项卡后滑动中途画面未变化")
	}
	if imageEqual(mid, settled) {
		t.Fatal("滑动中途与落定后画面完全相同，未观察到滑块落定过程")
	}
}

func TestCapsuleTabsReduceMotionSnapsImmediately(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	tt := newTester(func(c *ui.Context) {
		ui.Column(c).Padding(20).Children(func() {
			capsuleTabs(c.Key("tabs"), &sel, "首页", "书库", "历史").Label("导航")
		})
	})
	tt.Frame()
	tt.Frame()

	r, ok := tt.Find("历史")
	if !ok {
		t.Fatal("找不到「历史」选项卡")
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Advance(40 * time.Millisecond)
	afterClick := tt.Image()
	tt.Advance(400 * time.Millisecond)
	later := tt.Image()
	if !imageEqual(afterClick, later) {
		t.Fatal("ReduceMotion 下切换选项卡不应继续滑动动画")
	}
}

func TestSliderUpdatesValueAndSupportsRTL(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	val := 20.0
	tt := newTester(func(c *ui.Context) {
		ui.Row(c).Padding(20).Direction(ui.RightToLeft).Children(func() {
			slider(c.Key("s"), &val, 0, 100).Step(5).Width(200).Label("进度")
		})
	})
	tt.Frame()
	el, ok := tt.AccessByRole(ui.RoleSlider, "进度")
	if !ok {
		t.Fatal("缺少 RoleSlider")
	}
	// RTL 下左侧代表更大的值，点击靠近左端应增大 val。
	tt.ClickAt(el.Bounds.X+20, el.Bounds.Y+el.Bounds.H/2)
	tt.Frame()
	if val <= 50 {
		t.Fatalf("RTL 滑条点击左端后值应大于 50，实际 %.1f", val)
	}
}

func TestCapsuleTabsDragSelectsTarget(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	changes := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Padding(20).Children(func() {
			if capsuleTabs(c.Key("tabs"), &sel, "首页", "书库", "历史").Label("导航").Changed() {
				changes++
			}
		})
	}, 600, 120, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r0, ok0 := tt.Find("首页")
	r2, ok2 := tt.Find("历史")
	if !ok0 || !ok2 {
		t.Fatal("找不到选项卡")
	}
	x0, y := r0.X+r0.W/2, r0.Y+r0.H/2
	x2 := r2.X + r2.W/2
	tt.Press(x0, y)
	tt.Frame()
	for i := 1; i <= 6; i++ {
		f := float32(i) / 6
		tt.Move(x0+(x2-x0)*f, y)
		tt.Advance(16 * time.Millisecond)
	}
	if sel != 0 {
		t.Fatalf("拖动尚未松手不应提前改选中项，实际 %d", sel)
	}
	tt.Release(x2, y)
	tt.Frame()
	if sel != 2 {
		t.Fatalf("拖到「历史」松手后应选中 2，实际 %d", sel)
	}
	if changes != 1 {
		t.Fatalf("拖动切换应触发 1 次 Changed，实际 %d 次", changes)
	}
}

func TestToggleDragTurnsOnAndCancelsOnDragBack(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	on := false
	changes := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Padding(20).Children(func() {
			was := on
			if toggle(c.Key("sw"), &on).Label("开关").Changed() && on != was {
				changes++
			}
		})
	}, 300, 100, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r, ok := tt.Find("开关")
	if !ok {
		t.Fatal("找不到开关")
	}
	x0, y := r.X+r.H/2, r.Y+r.H/2
	// 向右拖出开关右缘后松手：应打开并触发 Changed。
	tt.Press(x0, y)
	tt.Frame()
	for i := 1; i <= 5; i++ {
		tt.Move(x0+float32(i)*8, y)
		tt.Advance(16 * time.Millisecond)
	}
	tt.Release(x0+40, y)
	tt.Frame()
	if !on {
		t.Fatal("向右拖出开关并松手后应打开")
	}
	if changes != 1 {
		t.Fatalf("拖动打开应触发 1 次 Changed，实际 %d 次", changes)
	}

	// 从开启态向左拖过半程又拖回右端并在开关内松手：应保持开启且不再触发变更。
	x1 := r.X + r.W - r.H/2
	tt.Press(x1, y)
	tt.Frame()
	tt.Move(x0, y)
	tt.Advance(16 * time.Millisecond)
	tt.Move(x1, y)
	tt.Advance(16 * time.Millisecond)
	tt.Release(x1, y)
	tt.Frame()
	if !on {
		t.Fatal("拖走又拖回原端松手后不应翻转为关闭")
	}
	if changes != 1 {
		t.Fatalf("拖回原端取消不应再次触发变更，实际 %d 次", changes)
	}
}

func TestRubberbandBoundedAndTrackStretches(t *testing.T) {
	const limit = float32(7)
	for _, over := range []float32{1, 10, 100, 10000} {
		v := rubberband(over, limit)
		if v <= 0 || v >= limit {
			t.Fatalf("rubberband(%v, %v) = %v，应严格落在 (0, %v)", over, limit, v, limit)
		}
		nv := rubberband(-over, limit)
		if nv != -v {
			t.Fatalf("rubberband 正负不对称：%v vs %v", v, nv)
		}
	}
	base := ui.Rect{X: 20, Y: 20, W: 200, H: 34}
	sr := stretchRect(base, 6, limit, 2)
	if sr.X+sr.W <= base.X+base.W+5 {
		t.Fatalf("向右拉伸后右缘未外伸：原 %v，现 %v", base.X+base.W, sr.X+sr.W)
	}
	if sr.H >= base.H {
		t.Fatalf("拉伸时高度未纵向微压扁：原 %v，现 %v", base.H, sr.H)
	}
	sl := stretchRect(base, -6, limit, 2)
	if sl.X >= base.X-5 {
		t.Fatalf("向左拉伸后左缘未外伸：原 %v，现 %v", base.X, sl.X)
	}
}

func TestCapsuleTabsOverDragStaysBoundedAndStretchesTrack(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	bg := ui.RGB(20, 20, 20)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		c.SetTheme(darkTheme)
		ui.Column(c).Size(600, 120).Padding(20).AlignItems(ui.Start).Background(bg).Children(func() {
			capsuleTabs(c.Key("tabs"), &sel, "全部", "连载中", "已完结").Label("连载状态")
		})
	}, 600, 120, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r0, ok0 := tt.Find("全部")
	trackAcc, okT := tt.AccessByRole(ui.RoleRadioGroup, "连载状态")
	if !ok0 || !okT {
		t.Fatal("找不到选项卡或滑槽")
	}
	trackRight := trackAcc.Bounds.X + trackAcc.Bounds.W
	x0, y := r0.X+r0.W/2, r0.Y+r0.H/2

	// 向右狠拖 350 DIP（远超控件右缘）
	tt.Press(x0, y)
	tt.Frame()
	tt.Move(trackRight+350, y)
	tt.Advance(160 * time.Millisecond)

	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 600
	isBg := func(x, y float32) bool {
		c := img.RGBAAt(int(x*sx), int(y*sx))
		return c.R == bg.R && c.G == bg.G && c.B == bg.B
	}
	// 轨道右侧应略微外伸（trackRight+3 处不再是纯背景色）。
	if isBg(trackRight+3, y) {
		t.Fatalf("拖到右缘时底部滑槽未向右弹性拉伸（x=%.1f 仍是背景色）", trackRight+3)
	}
	// 滑块与镜片应严格受限在滑槽边缘附近，绝不能飞到 trackRight+30 以外。
	for x := trackRight + 30; x < 580; x += 4 {
		if !isBg(x, y) {
			t.Fatalf("过度向右拖动时滑块飞出了限制范围：x=%.1f 处出现非背景像素", x)
		}
	}
	tt.Release(trackRight+350, y)
	tt.Frame()
	if sel != 2 {
		t.Fatalf("拉过右缘松手应落在最后一项 2，实际 %d", sel)
	}
}

func TestInFlowLeftClipDoesNotClipEdgeStretch(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	bg := ui.RGB(20, 20, 20)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		c.SetTheme(darkTheme)
		ui.Row(c).Size(600, 100).Padding(20, 20, 20, 28).Gap(stickyGap).AlignItems(ui.Center).Background(bg).Children(func() {
			leftRow := ui.Row(c.Key("left")).MinWidth(0).Shrink(1).AlignItems(ui.Center).Children(func() {
				capsuleTabs(c.Key("tabs"), &sel, "全部", "默认", "稍后再看").Label("分类")
			})
			spacer := ui.Box(c).Grow(1)
			applyInFlowLeftClip(leftRow, spacer)
			ui.Box(c).Size(120, ctrlH)
		})
	}, 600, 100, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	trackAcc, okT := tt.AccessByRole(ui.RoleRadioGroup, "分类")
	r0, ok0 := tt.Find("全部")
	if !okT || !ok0 {
		t.Fatal("找不到分类选项卡")
	}
	y := r0.Y + r0.H/2
	sx := float32(tt.Image().Bounds().Dx()) / 600
	isBg := func(img *image.RGBA, x, y float32) bool {
		c := img.RGBAAt(int(x*sx), int(y*sx))
		return c.R == bg.R && c.G == bg.G && c.B == bg.B
	}

	// 向左狠拖：左缘外侧 3 DIP 处应能看到外伸出来的滑槽/镜片，不被左裁切截断。
	tt.Press(r0.X+r0.W/2, y)
	tt.Frame()
	tt.Move(0, y)
	tt.Advance(160 * time.Millisecond)
	if isBg(tt.Image(), trackAcc.Bounds.X-3, y) {
		t.Fatal("书库分类栏向左拉到边缘时滑块/滑槽被左裁切截断")
	}
	tt.Release(0, y)
	tt.Advance(400 * time.Millisecond)

	// 向右狠拖：右缘外侧 3 DIP 处应能看到外伸出来的滑槽/镜片，不被右裁切截断。
	tt.Press(r0.X+r0.W/2, y)
	tt.Frame()
	tt.Move(trackAcc.Bounds.X+trackAcc.Bounds.W+200, y)
	tt.Advance(160 * time.Millisecond)
	if isBg(tt.Image(), trackAcc.Bounds.X+trackAcc.Bounds.W+3, y) {
		t.Fatal("书库分类栏向右拉到边缘时滑块/滑槽被右裁切截断")
	}
	tt.Release(trackAcc.Bounds.X+trackAcc.Bounds.W+200, y)
}

func imageEqual(a, b *image.RGBA) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			return false
		}
	}
	return true
}

// 避免未用 color 包的静态检查，留作未来像素断言扩展。
var _ color.RGBA
