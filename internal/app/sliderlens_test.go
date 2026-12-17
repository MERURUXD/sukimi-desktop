package app

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

func renderSliderLensScene(dark bool, style glassStyle, lift float32, box ui.Rect) *image.RGBA {
	saved := glassStyleNow
	setGlassStyle(style)
	defer setGlassStyle(saved)

	tt := ui.NewTesterWith(func() {
		ui.Box().Style(s.Width(400), s.Height(300)).Style(s.Background(s.RGB(20, 20, 20))).Children(func() {
			// 高对比度黑白竖条纹，便于检验边缘色散（R!=B）与放大位移。
			ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(400), s.Height(300)).Children(func() {
				for i := range 20 {
					col := s.RGB(18, 18, 18)
					if i%2 == 1 {
						col = s.RGB(245, 245, 245)
					}
					ui.Box().Style(s.Width(20), s.Height(300)).Style(s.Background(col))
				}
			})
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0)).Style(s.Width(400), s.Height(300)).DrawOver(func(p *ui.Painter, _ ui.Rect) {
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
	}, float32(400), float32(300), ui.TesterOptions{Dark: dark})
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
		t.Fatalf("liquid glass slider lens did not disperse light at the black/white boundary; maximum color difference was only %d", ch)
	}

	// 磨砂模式应为干净放大镜片（黑白底上无色散分离）。
	frostImg := renderSliderLensScene(true, glassFrost, 1, box)
	if ch := maxChromaInRect(frostImg, 121, 122, 259, 162); ch > 2 {
		t.Fatalf("frosted mode's simple magnifying lens should not disperse light; measured maximum color difference %d", ch)
	}

	// MyGo 标准玻璃模式应折射但无色散。
	mygoImg := renderSliderLensScene(true, glassMygo, 1, box)
	if ch := maxChromaInRect(mygoImg, 121, 122, 259, 162); ch > 2 {
		t.Fatalf("standard MyGo glass slider lens should not disperse light; measured maximum color difference %d", ch)
	}

	regular := renderSliderLensScene(true, glassRegular, 1, box)
	if ch := maxChromaInRect(regular, 121, 122, 259, 162); ch > 2 {
		t.Fatalf("new liquid glass lens should not disperse light; maximum color difference %d", ch)
	}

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
		t.Fatalf("frosted mode's magnifying lens did not shift the content beneath it; only %d pixels differed substantially", diffs)
	}
}

func TestSliderLensModeFollowsStyleAndReduceTransparency(t *testing.T) {
	saved := glassStyleNow
	t.Cleanup(func() { setGlassStyle(saved) })

	var highContrast bool
	check := func(style glassStyle, reduce bool, want sliderLensKind) {
		setGlassStyle(style)
		var got sliderLensKind
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(100), s.Height(100)).Draw(func(p *ui.Painter, _ ui.Rect) {
				got = sliderLensMode(p)
			})
		}, float32(100), float32(100), ui.TesterOptions{
			Preferences: ui.Preferences{ReduceTransparency: reduce, HighContrast: highContrast},
		})
		defer tt.Close()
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
	check(glassRegular, false, sliderLensSolid) // 无 GPU
	fullGlass(t)
	check(glassRegular, false, sliderLensRegular)
	check(glassRegular, true, sliderLensSolid)
	highContrast = true
	check(glassRegular, false, sliderLensSolid)
}

func TestCapsuleTabsSlidesAndSelects(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			capsuleTabs(&sel, "首页", "书库", "历史").Label("导航")
		})
	}, float32(600), float32(120), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame() // 拿到首帧后的 LayoutBounds

	r, ok := tt.Find("历史")
	if !ok {
		t.Fatal("could not find the History tab")
	}
	before := tt.Image()
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	if sel != 2 {
		t.Fatalf("click should select index 2; got %d", sel)
	}
	// 推进一帧动画（滑动中途），画面应随滑块移动变化，且推进足够长时间后落定。
	tt.Advance(60 * time.Millisecond)
	mid := tt.Image()
	tt.Advance(450 * time.Millisecond)
	settled := tt.Image()
	if imageEqual(before, mid) {
		t.Fatal("render did not change partway through the tab slide")
	}
	if imageEqual(mid, settled) {
		t.Fatal("render mid-slide matched the settled render exactly; no settling motion was visible")
	}
}

func TestCapsuleTabsReduceMotionSnapsImmediately(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	tt := newTester(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			capsuleTabs(&sel, "首页", "书库", "历史").Label("导航")
		})
	})
	tt.Frame()
	tt.Frame()

	r, ok := tt.Find("历史")
	if !ok {
		t.Fatal("could not find the History tab")
	}
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(40 * time.Millisecond)
	afterClick := tt.Image()
	tt.Advance(400 * time.Millisecond)
	later := tt.Image()
	if !imageEqual(afterClick, later) {
		t.Fatal("switching tabs with ReduceMotion should not continue the slide animation")
	}
}

func TestSliderUpdatesValueAndSupportsRTL(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	val := 20.0
	tt := newTester(func() {
		ui.Row().Style(s.Padding(20)).Direction(ui.RightToLeft).Children(func() {
			slider(&val, 0, 100).Step(5).Style(s.Width(200)).Label("进度")
		})
	})
	tt.Frame()
	el, ok := tt.AccessByRole(ui.RoleSlider, "进度")
	if !ok {
		t.Fatal("RoleSlider is missing")
	}
	// RTL 下左侧代表更大的值，点击靠近左端应增大 val。
	tt.ClickAt(ui.Point{X: el.Bounds.X + 20, Y: el.Bounds.Y + el.Bounds.H/2})
	tt.Frame()
	if val <= 50 {
		t.Fatalf("clicking the left end of an RTL slider should give a value above 50; got %.1f", val)
	}
}

func TestCapsuleTabsDragSelectsTarget(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	changes := 0
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			// 1.0 起用户改分段走 OnChange，视图只建一次，不再轮询 Changed()。
			capsuleTabs(&sel, "首页", "书库", "历史").Label("导航").OnChange(func() { changes++ })
		})
	}, float32(600), float32(120), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r0, ok0 := tt.Find("首页")
	r2, ok2 := tt.Find("历史")
	if !ok0 || !ok2 {
		t.Fatal("could not find the tab")
	}
	x0, y := r0.X+r0.W/2, r0.Y+r0.H/2
	x2 := r2.X + r2.W/2
	tt.Press(ui.Point{X: x0, Y: y}, 0)
	tt.Frame()
	for i := 1; i <= 6; i++ {
		f := float32(i) / 6
		tt.MoveTo(ui.Point{X: x0 + (x2-x0)*f, Y: y})
		tt.Advance(16 * time.Millisecond)
	}
	if sel != 0 {
		t.Fatalf("selection should not change before releasing the drag; got %d", sel)
	}
	tt.Release(ui.Point{X: x2, Y: y})
	tt.Frame()
	if sel != 2 {
		t.Fatalf("dragging to History and releasing should select 2; got %d", sel)
	}
	if changes != 1 {
		t.Fatalf("dragging to another tab should fire Changed once; got %d calls", changes)
	}
}

func TestToggleDragTurnsOnAndCancelsOnDragBack(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	on := false
	changes := 0
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			// 1.0 起开关的用户改动只进 set，不再轮询 Changed()。
			toggle(func() bool { return on }, func(v bool) {
				if v != on {
					changes++
				}
				on = v
			}).Label("开关")
		})
	}, float32(300), float32(100), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r, ok := tt.Find("开关")
	if !ok {
		t.Fatal("could not find the toggle")
	}
	x0, y := r.X+r.H/2, r.Y+r.H/2
	// 向右拖出开关右缘后松手：应打开并触发 Changed。
	tt.Press(ui.Point{X: x0, Y: y}, 0)
	tt.Frame()
	for i := 1; i <= 5; i++ {
		tt.MoveTo(ui.Point{X: x0 + float32(i)*8, Y: y})
		tt.Advance(16 * time.Millisecond)
	}
	tt.Release(ui.Point{X: x0 + 40, Y: y})
	tt.Frame()
	if !on {
		t.Fatal("dragging right beyond the toggle and releasing should turn it on")
	}
	if changes != 1 {
		t.Fatalf("dragging the toggle on should fire Changed once; got %d calls", changes)
	}

	// 从开启态向左拖过半程又拖回右端并在开关内松手：应保持开启且不再触发变更。
	x1 := r.X + r.W - r.H/2
	tt.Press(ui.Point{X: x1, Y: y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: x0, Y: y})
	tt.Advance(16 * time.Millisecond)
	tt.MoveTo(ui.Point{X: x1, Y: y})
	tt.Advance(16 * time.Millisecond)
	tt.Release(ui.Point{X: x1, Y: y})
	tt.Frame()
	if !on {
		t.Fatal("dragging away, returning to the original end and releasing should not turn it off")
	}
	if changes != 1 {
		t.Fatalf("canceling by dragging back should not fire Changed again; got %d calls", changes)
	}
}

func TestRubberbandBoundedAndTrackStretches(t *testing.T) {
	const limit = float32(7)
	for _, over := range []float32{1, 10, 100, 10000} {
		v := rubberband(over, limit)
		if v <= 0 || v >= limit {
			t.Fatalf("rubberband(%v, %v) = %v; want strictly between 0 and %v", over, limit, v, limit)
		}
		nv := rubberband(-over, limit)
		if nv != -v {
			t.Fatalf("rubberband is not symmetric for positive and negative inputs: %v vs %v", v, nv)
		}
	}
	base := ui.Rect{X: 20, Y: 20, W: 200, H: 34}
	sr := stretchRect(base, 6, limit, 2)
	if sr.X+sr.W <= base.X+base.W+5 {
		t.Fatalf("right edge did not extend on a rightward stretch: before %v, after %v", base.X+base.W, sr.X+sr.W)
	}
	if sr.H >= base.H {
		t.Fatalf("height did not shrink slightly while stretching: before %v, after %v", base.H, sr.H)
	}
	sl := stretchRect(base, -6, limit, 2)
	if sl.X >= base.X-5 {
		t.Fatalf("left edge did not extend on a leftward stretch: before %v, after %v", base.X, sl.X)
	}
}

func TestCapsuleTabsOverDragStaysBoundedAndStretchesTrack(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	bg := s.RGB(20, 20, 20)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(darkTheme)
		ui.Column().Style(s.Width(600), s.Height(120)).Style(s.Padding(20), s.Align(s.Start), s.Background(bg)).Children(func() {
			capsuleTabs(&sel, "全部", "连载中", "已完结").Label("连载状态")
		})
	}, float32(600), float32(120), ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r0, ok0 := tt.Find("全部")
	trackAcc, okT := tt.AccessByRole(ui.RoleRadioGroup, "连载状态")
	if !ok0 || !okT {
		t.Fatal("could not find the tab or slider track")
	}
	trackRight := trackAcc.Bounds.X + trackAcc.Bounds.W
	x0, y := r0.X+r0.W/2, r0.Y+r0.H/2

	// 向右狠拖 350 DIP（远超控件右缘）
	tt.Press(ui.Point{X: x0, Y: y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: trackRight + 350, Y: y})
	tt.Advance(160 * time.Millisecond)

	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 600
	isBg := func(x, y float32) bool {
		c := img.RGBAAt(int(x*sx), int(y*sx))
		return c.R == bg.R && c.G == bg.G && c.B == bg.B
	}
	// 轨道右侧应略微外伸（trackRight+3 处不再是纯背景色）。
	if isBg(trackRight+3, y) {
		t.Fatalf("track did not stretch elastically to the right at the edge (x=%.1f is still background)", trackRight+3)
	}
	// 滑块与镜片应严格受限在滑槽边缘附近，绝不能飞到 trackRight+30 以外。
	for x := trackRight + 30; x < 580; x += 4 {
		if !isBg(x, y) {
			t.Fatalf("overdragging right let the thumb escape its bounds: non-background pixels at x=%.1f", x)
		}
	}
	tt.Release(ui.Point{X: trackRight + 350, Y: y})
	tt.Frame()
	if sel != 2 {
		t.Fatalf("releasing beyond the right edge should select the last item, 2; got %d", sel)
	}
}

func TestInFlowLeftClipDoesNotClipEdgeStretch(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	bg := s.RGB(20, 20, 20)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(darkTheme)
		ui.Row().Style(s.Width(600), s.Height(100)).Style(s.Padding(20, 20, 20, 28), s.Gap(stickyGap), s.Align(s.Center), s.Background(bg)).Children(func() {
			leftRow := ui.Row().Key("left").Style(s.MinWidth(0), s.Shrink(1), s.Align(s.Center)).Children(func() {
				capsuleTabs(&sel, "全部", "默认", "稍后再看").Label("分类")
			})
			spacer := ui.Box().Style(s.Grow(1))
			applyInFlowLeftClip(leftRow, spacer)
			ui.Box().Style(s.Width(120), s.Height(ctrlH))
		})
	}, float32(600), float32(100), ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	trackAcc, okT := tt.AccessByRole(ui.RoleRadioGroup, "分类")
	r0, ok0 := tt.Find("全部")
	if !okT || !ok0 {
		t.Fatal("could not find the category tab")
	}
	y := r0.Y + r0.H/2
	sx := float32(tt.Image().Bounds().Dx()) / 600
	isBg := func(img *image.RGBA, x, y float32) bool {
		c := img.RGBAAt(int(x*sx), int(y*sx))
		return c.R == bg.R && c.G == bg.G && c.B == bg.B
	}

	// 向左狠拖：左缘外侧 3 DIP 处应能看到外伸出来的滑槽/镜片，不被左裁切截断。
	tt.Press(ui.Point{X: r0.X + r0.W/2, Y: y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 0, Y: y})
	tt.Advance(160 * time.Millisecond)
	if isBg(tt.Image(), trackAcc.Bounds.X-3, y) {
		t.Fatal("left clip cut off the thumb or track when the library category bar stretched left")
	}
	tt.Release(ui.Point{X: 0, Y: y})
	tt.Advance(400 * time.Millisecond)

	// 向右狠拖：右缘外侧 3 DIP 处应能看到外伸出来的滑槽/镜片，不被右裁切截断。
	tt.Press(ui.Point{X: r0.X + r0.W/2, Y: y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: trackAcc.Bounds.X + trackAcc.Bounds.W + 200, Y: y})
	tt.Advance(160 * time.Millisecond)
	if isBg(tt.Image(), trackAcc.Bounds.X+trackAcc.Bounds.W+3, y) {
		t.Fatal("right clip cut off the thumb or track when the library category bar stretched right")
	}
	tt.Release(ui.Point{X: trackAcc.Bounds.X + trackAcc.Bounds.W + 200, Y: y})
}

func TestCategoryScrollDoesNotClipLiftedLensOrEdgeStretch(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 3
	bg := s.RGB(20, 20, 20)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(darkTheme)
		ui.Row().Style(s.Width(700), s.Height(120)).Style(s.Padding(30, 20, 30, 28), s.Gap(stickyGap), s.Align(s.Center), s.Background(bg)).Children(func() {
			leftRow := ui.Row().Key("left").Style(s.MinWidth(0), s.Shrink(1), s.Align(s.Center)).Children(func() {
				ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MinWidth(0), s.Shrink(1), s.Padding(tabsLensRoom), s.Margin(-tabsLensRoom)).Key("category-scroll").Scrollbars(false).
					Children(func() {
						capsuleTabs(&sel, "全部 45", "默认 15", "在追 15", "完结 15").Label("分类").Style(s.NoShrink(true))
					})
			})
			spacer := ui.Box().Style(s.Grow(1))
			applyInFlowLeftClip(leftRow, spacer)
			ui.Box().Style(s.Width(120), s.Height(ctrlH))
		})
	}, float32(700), float32(120), ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	trackAcc, okT := tt.AccessByRole(ui.RoleRadioGroup, "分类")
	rLast, okL := tt.Find("完结 15")
	rFirst, okF := tt.Find("全部 45")
	if !okT || !okL || !okF {
		t.Fatal("could not find the category tab")
	}
	y := rLast.Y + rLast.H/2
	sx := float32(tt.Image().Bounds().Dx()) / 700
	isBg := func(img *image.RGBA, x, y float32) bool {
		c := img.RGBAAt(int(x*sx), int(y*sx))
		return c.R == bg.R && c.G == bg.G && c.B == bg.B
	}

	// 向右拖过末项边缘：trackRight+6 处（超过旧 focusRoom=4）仍应完整绘出外伸镜片，不被横向滚动容器裁切。
	tt.Press(ui.Point{X: rLast.X + rLast.W/2, Y: y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: trackAcc.Bounds.X + trackAcc.Bounds.W + 200, Y: y})
	tt.Advance(160 * time.Millisecond)
	if isBg(tt.Image(), trackAcc.Bounds.X+trackAcc.Bounds.W+6, y) {
		t.Fatal("horizontal category scrolling clipped the lens and stretch beyond the right edge of the last tab")
	}
	tt.Release(ui.Point{X: trackAcc.Bounds.X + trackAcc.Bounds.W + 200, Y: y})
	tt.Advance(600 * time.Millisecond)

	// 选中首项并向左拖过首项边缘：trackLeft-6 处同样不应被裁切。
	tt.ClickAt(ui.Point{X: rFirst.X + rFirst.W/2, Y: y})
	tt.Advance(600 * time.Millisecond)
	tt.Press(ui.Point{X: rFirst.X + rFirst.W/2, Y: y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 0, Y: y})
	tt.Advance(160 * time.Millisecond)
	if isBg(tt.Image(), trackAcc.Bounds.X-6, y) {
		t.Fatal("horizontal category scrolling clipped the lens and stretch beyond the left edge of the first tab")
	}
	tt.Release(ui.Point{X: 0, Y: y})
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

func TestCapsuleTabsSizeSystem(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	selSM, selMD, selLG := 0, 0, 0
	tt := newTester(func() {
		ui.Column().Style(s.Padding(16), s.Gap(12), s.Align(s.Start)).Children(func() {
			capsuleTabsWith(&selSM, capsuleTabsOpts{Size: sizeSM}, "全部", "未读", "离线").Label("小号分段")
			capsuleTabs(&selMD, "全部", "未读", "离线").Label("中号分段")
			capsuleTabsWith(&selLG, capsuleTabsOpts{Size: sizeLG}, "全部", "未读", "离线").Label("大号分段")
		})
	})
	tt.Frame()
	tt.Frame()

	sm, okSM := tt.AccessByRole(ui.RoleRadioGroup, "小号分段")
	md, okMD := tt.AccessByRole(ui.RoleRadioGroup, "中号分段")
	lg, okLG := tt.AccessByRole(ui.RoleRadioGroup, "大号分段")
	if !okSM || !okMD || !okLG {
		t.Fatalf("missing segmented-control accessibility nodes: sm=%v md=%v lg=%v", okSM, okMD, okLG)
	}
	if math.Abs(float64(sm.Bounds.H-32)) > 0.5 || math.Abs(float64(md.Bounds.H-36)) > 0.5 || math.Abs(float64(lg.Bounds.H-44)) > 0.5 {
		t.Fatalf("unexpected heights: SM=%.1f MD=%.1f LG=%.1f; want 32/36/44", sm.Bounds.H, md.Bounds.H, lg.Bounds.H)
	}
	if !(sm.Bounds.W < md.Bounds.W && md.Bounds.W < lg.Bounds.W) {
		t.Fatalf("widths should increase across sizes for the same label: SM=%.1f MD=%.1f LG=%.1f", sm.Bounds.W, md.Bounds.W, lg.Bounds.W)
	}

	// 点击各档的最后一项，均可正常切换。
	tt.ClickAt(ui.Point{X: sm.Bounds.X + sm.Bounds.W - 16, Y: sm.Bounds.Y + sm.Bounds.H/2})
	tt.ClickAt(ui.Point{X: md.Bounds.X + md.Bounds.W - 16, Y: md.Bounds.Y + md.Bounds.H/2})
	tt.ClickAt(ui.Point{X: lg.Bounds.X + lg.Bounds.W - 16, Y: lg.Bounds.Y + lg.Bounds.H/2})
	if selSM != 2 || selMD != 2 || selLG != 2 {
		t.Fatalf("unexpected selection after clicks at each size: sm=%d md=%d lg=%d", selSM, selMD, selLG)
	}
}

func TestCapsuleTabsPressHoldBudsUnderPointer(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	changes := 0
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			// 1.0 起用户改分段走 OnChange，视图只建一次，不再轮询 Changed()。
			capsuleTabs(&sel, "首页", "书库", "历史").Label("导航").OnChange(func() { changes++ })
		})
	}, float32(600), float32(120), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r1, ok1 := tt.Find("书库")
	r2, ok2 := tt.Find("历史")
	if !ok1 || !ok2 {
		t.Fatal("could not find the tab")
	}
	y := r2.Y + r2.H/2
	idleImg := tt.Image()

	// 按住未选中项「历史」超过 100ms 阈值：应在指针落点萌发镜片，尚未松手前不改选中值。
	tt.Press(ui.Point{X: r2.X + r2.W/2, Y: y}, 0)
	tt.Advance(30 * time.Millisecond)
	earlyImg := tt.Image()
	tt.Advance(140 * time.Millisecond)
	budImg := tt.Image()
	if sel != 0 {
		t.Fatalf("holding the pointer down should not select a tab before release; got %d", sel)
	}
	if imageEqual(idleImg, budImg) || imageEqual(earlyImg, budImg) {
		t.Fatal("no glass lens appeared under the pointer after holding an unselected segment past the long-press threshold")
	}

	// 从萌发态拖到中间项「书库」后松手：应选中索引 1 并触发 1 次 Changed。
	tt.MoveTo(ui.Point{X: r1.X + r1.W/2, Y: y})
	tt.Advance(80 * time.Millisecond)
	tt.Release(ui.Point{X: r1.X + r1.W/2, Y: y})
	tt.Frame()
	if sel != 1 {
		t.Fatalf("dragging from the newly formed lens to Library and releasing should select 1; got %d", sel)
	}
	if changes != 1 {
		t.Fatalf("want one Changed call; got %d calls", changes)
	}
}

func TestCapsuleTabsLandingGlowFadesSmoothly(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			capsuleTabs(&sel, "首页", "书库", "历史").Label("导航")
		})
	}, float32(600), float32(120), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r2, ok := tt.Find("历史")
	if !ok {
		t.Fatal("could not find the History tab")
	}
	tt.ClickAt(ui.Point{X: r2.X + r2.W/2, Y: r2.Y + r2.H/2})
	// 飞抵目标附近（落定柔光已亮起但仍在渐隐阶段）。
	tt.Advance(240 * time.Millisecond)
	landing := tt.Image()
	// 推进足够久后，柔光与弹簧完全收敛并停止重绘。
	tt.Advance(650 * time.Millisecond)
	settled := tt.Image()
	tt.Advance(200 * time.Millisecond)
	later := tt.Image()
	if imageEqual(landing, settled) {
		t.Fatal("thumb did not show a soft settling transition")
	}
	if !imageEqual(settled, later) {
		t.Fatal("render did not settle after the landing glow and spring ended")
	}
}

func TestCapsuleTabsKeyboardArrowsJumpImmediately(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Padding(20)).Children(func() {
			capsuleTabs(&sel, "首页", "书库", "历史").Label("导航")
		})
	}, float32(600), float32(120), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if sel != 1 {
		t.Fatalf("Right arrow should select 1; got %d", sel)
	}
	afterKey := tt.Image()
	tt.Advance(450 * time.Millisecond)
	later := tt.Image()
	if !imageEqual(afterKey, later) {
		t.Fatal("arrow-key selection should snap immediately, without a delayed slide")
	}
}

func TestCapsuleTabsMidFlightInterruptAndResize(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	pad := float32(20)
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Padding(pad)).Children(func() {
			capsuleTabs(&sel, "首页", "书库", "历史").Label("导航")
		})
	}, float32(600), float32(120), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r0, ok0 := tt.Find("首页")
	r2, ok2 := tt.Find("历史")
	if !ok0 || !ok2 {
		t.Fatal("could not find the tab")
	}
	// 先点「历史」，滑行中途（80ms）打断点回「首页」，应平滑折返并最终落定于 0。
	tt.ClickAt(ui.Point{X: r2.X + r2.W/2, Y: r2.Y + r2.H/2})
	tt.Advance(80 * time.Millisecond)
	tt.ClickAt(ui.Point{X: r0.X + r0.W/2, Y: r0.Y + r0.H/2})
	if sel != 0 {
		t.Fatalf("interrupting the slide and clicking Home should select 0; got %d", sel)
	}
	tt.Advance(900 * time.Millisecond)
	settled := tt.Image()
	tt.Advance(150 * time.Millisecond)
	if !imageEqual(settled, tt.Image()) {
		t.Fatal("the interrupted slide did not settle after reversing direction")
	}

	// 静息态下改变外边距模拟窗口缩放，不应导致异常状态或越界。
	pad = 36
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	if sel != 0 {
		t.Fatalf("resizing should not change the selected item; got %d", sel)
	}
}

func TestSliderLensPointerLightRespondsToPosition(t *testing.T) {
	heavyTest(t)
	fullGlass(t)
	saved := glassStyleNow
	setGlassStyle(glassLiquid)
	defer setGlassStyle(saved)

	box := ui.Rect{X: 110, Y: 100, W: 180, H: 40}
	renderWithLight := func(lx float32) *image.RGBA {
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(400), s.Height(240)).Style(s.Background(s.RGB(48, 48, 52))).DrawOver(func(p *ui.Painter, _ ui.Rect) {
				paintSliderLens(p, sliderLensParams{
					box:           box,
					lift:          1,
					zoom:          0.10,
					rimRatio:      0.36,
					rimMax:        14,
					shiftRatio:    0.88,
					dispersion:    0.16,
					lightPos:      ui.Point{X: lx, Y: box.Y + box.H/2},
					lightRadius:   48,
					lightStrength: 0.65,
					lightShiftX:   (lx - (box.X + box.W/2)) / (box.W / 2),
				})
			})
		}, float32(400), float32(240), ui.TesterOptions{Dark: true})
		return tt.Image()
	}

	leftLit := renderWithLight(box.X + 24)
	rightLit := renderWithLight(box.X + box.W - 24)

	avgLuma := func(img *image.RGBA, x0, x1 int) float64 {
		sum, n := 0.0, 0
		for y := 104; y <= 136; y += 2 {
			for x := x0; x <= x1; x += 2 {
				c := pixelAt(img, x, y)
				sum += 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
				n++
			}
		}
		return sum / float64(max(n, 1))
	}

	if lL, lR := avgLuma(leftLit, 116, 156), avgLuma(leftLit, 244, 284); lL <= lR+6 {
		t.Fatalf("with the light at the left edge, the lens's left half should be noticeably brighter: left=%.1f right=%.1f", lL, lR)
	}
	if rL, rR := avgLuma(rightLit, 116, 156), avgLuma(rightLit, 244, 284); rR <= rL+6 {
		t.Fatalf("with the light at the right edge, the lens's right half should be noticeably brighter: left=%.1f right=%.1f", rL, rR)
	}
}

func TestCapsuleTabsSpatialTextSplitAtLensEdge(t *testing.T) {
	useGlassStyle(t, glassSolid)
	sel := 0
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(lightTheme)
		ui.Column().Style(s.Width(600), s.Height(120)).Style(s.Padding(20), s.Align(s.Start), s.Background(lightTheme.Background)).Children(func() {
			capsuleTabsWith(&sel, capsuleTabsOpts{Size: sizeLG}, "一二三四", "五六七八", "九十十一").Label("切色")
		})
	}, float32(600), float32(120), ui.TesterOptions{Dark: false, Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r0, ok0 := tt.Find("一二三四")
	r1, ok1 := tt.Find("五六七八")
	if !ok0 || !ok1 {
		t.Fatal("could not find the tab")
	}
	y := r1.Y + r1.H/2
	// 从首项中心拖到使滑块右缘切过第二项文字中线（五六在内、七八在外）。
	tt.Press(ui.Point{X: r0.X + r0.W/2, Y: y}, 0)
	tt.Frame()
	dragX := r1.X - 18
	tt.MoveTo(ui.Point{X: dragX, Y: y})
	tt.Advance(220 * time.Millisecond)

	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 600
	minLuma := func(x0, x1 float32) float64 {
		best := 255.0
		for yy := r1.Y + 4; yy <= r1.Y+r1.H-4; yy += 1 {
			for xx := x0; xx <= x1; xx += 1 {
				c := img.RGBAAt(int(xx*sx), int(yy*sx))
				l := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
				if l < best {
					best = l
				}
			}
		}
		return best
	}
	// 浅色主题下：透镜内文字（左半「五六」）为主字色 Ink，透镜外（右半「七八」）为次级字色 InkSecondary。
	leftInk := minLuma(r1.X+2, r1.X+r1.W*0.35)
	rightInk := minLuma(r1.X+r1.W*0.65, r1.X+r1.W-2)
	if leftInk >= rightInk-20 {
		t.Fatalf("text half covered by the lens should change color at its boundary (the left half should be visibly darker in light mode): left=%.1f right=%.1f", leftInk, rightInk)
	}
	tt.Release(ui.Point{X: dragX, Y: y})
}

func TestCapsuleTabsDragReleaseConsistentAcrossUnequalWidths(t *testing.T) {
	useGlassStyle(t, glassLiquid)
	sel := 0
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Padding(20), s.Align(s.Start)).Children(func() {
			capsuleTabs(&sel, "短", "非常宽的中间分段标题示例文案", "末").Label("不等宽")
		})
	}, float32(700), float32(120), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r0, ok0 := tt.Find("短")
	r1, ok1 := tt.Find("非常宽的中间分段标题示例文案")
	if !ok0 || !ok1 {
		t.Fatal("could not find the tab")
	}
	y := r1.Y + r1.H/2
	// 从极窄首段快速拖到极宽中间段的右半区，在宽度弹簧尚未展开完成前松手：应命中中间段 1，不能误判到末段 2。
	tt.Press(ui.Point{X: r0.X + r0.W/2, Y: y}, 0)
	tt.Frame()
	targetX := r1.X + r1.W*0.85
	tt.MoveTo(ui.Point{X: targetX, Y: y})
	tt.Advance(16 * time.Millisecond)
	tt.Release(ui.Point{X: targetX, Y: y})
	tt.Frame()
	if sel != 1 {
		t.Fatalf("releasing over the right half of the wide middle segment should select 1; got %d", sel)
	}
}

// 避免未用 color 包的静态检查，留作未来像素断言扩展。
var _ color.RGBA

func TestSplitTrailingCount(t *testing.T) {
	cases := []struct{ in, name, count string }{
		{"全部 45", "全部", "45"},
		{"Reading 1,284", "Reading", "1,284"},
		{"漫画连载（周更） 312", "漫画连载（周更）", "312"},
		{"图源", "图源", ""},
		{"Read later", "Read later", ""},
		{"第 2 话", "第 2 话", ""},
		{"45", "45", ""},
		{"全部 ,", "全部 ,", ""},
	}
	for _, c := range cases {
		if name, count := splitTrailingCount(c.in); name != c.name || count != c.count {
			t.Errorf("splitTrailingCount(%q) = %q, %q; want %q, %q", c.in, name, count, c.name, c.count)
		}
	}
}

// 带数量的分段：读屏和查找仍是完整标签，选中段里数量画得比名称浅。
func TestCapsuleTabsTrailingCountIsSecondary(t *testing.T) {
	useGlassStyle(t, glassSolid)
	sel := 0
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		c.SetTheme(lightTheme)
		ui.Column().Style(s.Width(400), s.Height(80)).Style(s.Padding(20), s.Align(s.Start), s.Background(lightTheme.Background)).Children(func() {
			capsuleTabsWith(&sel, capsuleTabsOpts{TrailingCount: true}, "全部 45", "默认 15").Label("分类")
		})
	}, float32(400), float32(80), ui.TesterOptions{Dark: false, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	tt.Frame()
	tt.Frame()

	r, ok := tt.Find("全部 45")
	if !ok {
		t.Fatal("the complete All 45 label should still be discoverable")
	}
	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / 400
	minLuma := func(x0, x1 float32) float64 {
		best := 255.0
		for yy := r.Y + 2; yy <= r.Y+r.H-2; yy++ {
			for xx := x0; xx <= x1; xx++ {
				c := img.RGBAAt(int(xx*sx), int(yy*sx))
				if l := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B); l < best {
					best = l
				}
			}
		}
		return best
	}
	name := minLuma(r.X, r.X+r.W*0.5)
	count := minLuma(r.X+r.W*0.72, r.X+r.W)
	if count-name < 30 {
		t.Fatalf("selected count should be lighter than the name: darkest name=%.1f darkest count=%.1f", name, count)
	}
}

func TestRegularCapsuleTabsLens(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	// 在两段文字外侧取样，避免受字体栅格化影响。
	sampleGlassPoints(t, image.Pt(40, 18), image.Pt(240, 18))
	sel := 0
	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Width(400), s.Background(s.RGB(239, 239, 239))).Children(func() {
			capsuleTabsWith(&sel, capsuleTabsOpts{Fill: true}, "A", "B")
		})
	}, 400, 64, ui.TesterOptions{})
	defer tt.Close()
	tt.Advance(time.Second)
	check := func(x int) {
		t.Helper()
		im := tt.Image()
		on, off := pixelAt(im, x, 18).R, pixelAt(im, 280-x, 18).R
		if on < 240 || on >= 254 || off >= 235 {
			t.Fatalf("selected index %d has unexpected Regular lens and track brightness: %d / %d", x, on, off)
		}
	}
	check(40)
	tt.PressButton(ui.Point{X: 100, Y: 18}, 0, 1)
	tt.Advance(200 * time.Millisecond)
	check(40)
	tt.MoveTo(ui.Point{X: 300, Y: 18})
	tt.Advance(200 * time.Millisecond)
	check(240)
	tt.ReleaseButton(ui.Point{X: 300, Y: 18}, 0)
	tt.Advance(time.Second)
	check(240)
	tt.SetFocused(false)
	tt.Frame()
	check(240)
	tt.SetFocused(true)
	tt.Frame()
	check(240)
	if sel != 1 {
		t.Fatalf("unexpected selected item after dragging: %d", sel)
	}
}

// 只检查底轨色无法区分镜片画在文字上方还是下方。以同一段文字的横向跨度验证按下与松开。
func TestRegularCapsuleTabsMagnifiesInk(t *testing.T) {
	fullGlass(t)
	useGlassStyle(t, glassRegular)
	for _, dark := range []bool{true, false} {
		sel := 0
		tt := ui.NewTesterWith(func() {
			ui.Column().Style(s.Width(180), s.Height(48), s.Background(s.Palette.Background)).Children(func() {
				capsuleTabsWith(&sel, capsuleTabsOpts{Fill: true}, "HHHH", "B")
			})
		}, 180, 48, ui.TesterOptions{Dark: dark})
		defer tt.Close()
		tt.Advance(time.Second)
		width := func() int {
			im := tt.Image()
			scale := im.Bounds().Dx() / 180
			lo, hi := 80*scale, 0
			for y := 8 * scale; y < 28*scale; y++ {
				for x := 12 * scale; x < 80*scale; x++ {
					v := im.RGBAAt(x, y).G
					if (dark && v > 160) || (!dark && v < 130) {
						lo, hi = min(lo, x), max(hi, x)
					}
				}
			}
			return hi - lo + 1
		}
		pos := ui.Point{X: 45, Y: 18}
		idle := width()
		tt.PressButton(pos, 0, 1)
		tt.Advance(200 * time.Millisecond)
		held := width()
		tt.ReleaseButton(pos, 0)
		tt.Advance(time.Second)
		released := width()
		if idle <= 0 || held < idle+2 || released != idle {
			t.Errorf("dark=%v: segment text width %d → %d → %d; pressing should magnify it and releasing should restore it", dark, idle, held, released)
		}
	}
}

func TestRegularTabsRim(t *testing.T) {
	// 在无字的均匀轨道上扫过整个轮廓，包含容易出现固定反光的斜向圆弧。
	for _, bg := range []uint8{36, 228} {
		for _, lift := range []float32{0, 0.5, 1} {
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(s.Width(108), s.Height(40), s.Background(s.RGB(bg, bg, bg))).DrawOver(func(p *ui.Painter, _ ui.Rect) {
					paintRegularTabsLens(p, ui.Rect{X: 4, Y: 4, W: 100, H: 32}, lift)
				})
			}, 108, 40, ui.TesterOptions{Dark: bg == 36})
			im := tt.Image()
			tt.Close()
			center := int(im.RGBAAt(im.Bounds().Dx()/2, im.Bounds().Dy()/2).G)
			peak := 0
			for i := 1; i < len(im.Pix); i += 4 {
				peak = max(peak, int(im.Pix[i]))
			}
			if center <= int(bg) || peak > center+2 {
				t.Errorf("track brightness %d, lift %.1f, lens-center brightness %d, peak %d", bg, lift, center, peak)
			}
		}
	}
}

func BenchmarkRegularTabsUniforms(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		v := regularTabsValuesPool.Get().(*shader.Values)
		v.Float(uRegularTabsLift, 0.6).Bool(uRegularTabsLight, true)
		regularTabsValuesPool.Put(v)
	}
}
