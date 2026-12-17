package app

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 设 SUKIMI_MORPH_ARTIFACTS 可导出中间帧截图。
func TestFilterPanelGrowsFromButton(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.motionOn()
	// 封面有悬停效果，截图比对前将指针移至顶部空白处
	idle := func() { h.tt.MoveTo(ui.Point{X: 600, Y: 40}); h.tt.Advance(time.Second) }
	idle()
	dir := os.Getenv("SUKIMI_MORPH_ARTIFACTS")
	frames := map[string]*image.RGBA{}
	shot := func(name string) {
		t.Helper()
		img := h.tt.Image()
		frames[name] = img
		if dir == "" {
			return
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%02d-%s.png", len(frames), name)))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	// 玻璃着色器在 CPU 上逐像素解释执行耗时较高，平时只截取断言所需帧
	needed := map[string]bool{"open-16ms": true, "open-48ms": true}
	steps := func(name string, at ...int) {
		t.Helper()
		done := 0
		for _, n := range at {
			h.tt.Advance(time.Duration(n-done) * 16 * time.Millisecond)
			done = n
			if s := fmt.Sprintf("%s-%dms", name, n*16); dir != "" || needed[s] {
				shot(s)
			}
		}
	}
	shot("closed")
	// 采样按钮内图标旁像素，校验开合首尾不跳变
	btn, ok := h.tt.Find(zh.LibraryFilter())
	if !ok {
		t.Fatal("Could not find the filter button")
	}
	bx, by := int(btn.X+btn.W/2-btn.W*0.35), int(btn.Y+btn.H/2)
	near := func(a, b *image.RGBA) bool {
		p, q := a.RGBAAt(bx, by), b.RGBAAt(bx, by)
		d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
		return d(p.R, q.R) <= 12 && d(p.G, q.G) <= 12 && d(p.B, q.B) <= 12
	}
	h.click(zh.LibraryFilter())
	steps("open", 1, 2, 3, 4, 6, 8, 10, 13, 16, 20, 25)
	h.tt.Advance(time.Second)
	shot("opened")

	panel, ok := h.tt.Find(zh.LibraryFilterLibrary())
	if !ok {
		t.Fatalf("Could not find the filter panel; visible text: %q", h.tt.Texts())
	}
	// 采样离按钮最远的左下角，校验面板从按钮长出而非直接铺满
	x, y := int(panel.X+30), int(panel.Y+panel.H-30)
	if !near(frames["open-16ms"], frames["closed"]) {
		t.Errorf("The button changed appearance on the first frame after opening: %v to %v", frames["closed"].RGBAAt(bx, by), frames["open-16ms"].RGBAAt(bx, by))
	}
	if frames["open-48ms"].RGBAAt(x, y) != frames["closed"].RGBAAt(x, y) {
		t.Error("The panel covered the farthest corner from the button immediately instead of growing out of the button")
	}
	if frames["opened"].RGBAAt(x, y) == frames["closed"].RGBAAt(x, y) {
		t.Error("The fully expanded panel did not cover its bottom-left corner")
	}

	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Fatalf("Could not select a filter in the fully expanded panel: draft %+v", h.a.filterDraft)
	}
	idle()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.filterOpen {
		t.Fatal("Esc did not close the panel")
	}
	steps("close", 1, 3, 6, 9, 12, 15, 18, 22, 25, 28, 31)
	h.tt.Advance(time.Second)
	shot("closed-again")
	if h.tt.HasText(zh.LibraryFilterReadingProgress()) {
		t.Error("The panel remained after shrinking back into the button")
	}
	if frames["closed-again"].RGBAAt(x, y) != frames["closed"].RGBAAt(x, y) {
		t.Error("The library did not return to its original appearance after the panel shrank back into the button")
	}
	if !near(frames["closed-again"], frames["closed"]) {
		t.Error("The button did not return to its original appearance after the panel collapsed")
	}

	h.click(zh.LibraryFilter())
	h.tt.Advance(time.Second)
	idle()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(160 * time.Millisecond)
	clickSpot(h, zh.LibraryFilter())
	if !h.a.filterOpen {
		t.Fatal("Clicking the button halfway through closing did not reopen the panel")
	}
	h.tt.Advance(time.Second)
	shot("reopened")
	if frames["reopened"].RGBAAt(x, y) == frames["closed"].RGBAAt(x, y) {
		t.Error("The panel did not expand fully after reopening halfway through closing")
	}
	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Errorf("Could not select a filter in the reopened panel: draft %+v", h.a.filterDraft)
	}
}

func saveMorphPNG(t *testing.T, dir, name string, img *image.RGBA) {
	t.Helper()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// shaderStep 在中间过渡帧保持快速路径推进，仅在目标时刻渲染单帧 CPU 着色器，避免 Tester.settle 冻结时钟连跑 20 帧着色器。
func shaderStep(t *testing.T, tt *ui.Tester, d time.Duration) *image.RGBA {
	return shaderStepClipped(t, tt, d)
}

// shaderStepClipped 同 shaderStep，但可指定只对取样区域跑玻璃 CPU 着色器（传空时整帧渲染）。
func shaderStepClipped(t *testing.T, tt *ui.Tester, d time.Duration, clips ...ui.Rect) *image.RGBA {
	const tick = 16 * time.Millisecond
	if d > tick && d < 500*time.Millisecond {
		tt.Advance(d - tick)
		d = tick
	} else if d >= 500*time.Millisecond {
		tt.Advance(d)
		d = 0
	}
	setForTest(t, &glassShaderOnCPU, true)
	setForTest(t, &glassTestClips, clips)
	glassRev++
	touch()
	if d > 0 {
		tt.Advance(d)
	} else {
		tt.Frame()
	}
	img := tt.Image()
	setForTest(t, &glassTestClips, nil)
	setForTest(t, &glassShaderOnCPU, false)
	glassRev++
	return img
}

func TestPopMorphAllStylesFullCyclePixels(t *testing.T) {
	heavyTest(t)
	t.Cleanup(func() {
		applyGlassConfig(&config{})
	})

	for _, mc := range []struct {
		name   string
		style  glassStyle
		reduce bool
	}{
		{"液态玻璃", glassRegular, false},
		{"旧液态对照", glassLiquid, false},
		{"标准玻璃", glassMygo, false},
		{"磨砂", glassFrost, false},
		{"实底", glassSolid, false},
		{"减少透明度", glassRegular, true},
	} {
		// 每次独立建窗使用自己的信号，防止上一个组件实验室随 touch 再次同步全局材质。
		epoch = ui.NewSignal(0)
		setGlassStyle(mc.style)
		open := false
		var motion popMotion
		var clicked int
		tt := ui.NewTesterWith(func() {
			c := ui.Current()
			th := c.Theme()
			// 和 app.view 一样：glassRev 变了换一份主题让整窗重画
			ui.Watch(live(func() int { return glassRev }), func(int, int) {
				same := *ui.Untrack(c.Theme)
				c.SetTheme(&same)
			})
			ui.Box().Style(mygostyle.Width(320), mygostyle.Height(260)).Style(mygostyle.Background(mygostyle.Palette.Background)).Children(func() {
				stripeBack()
				b := glassButton(ui.ButtonBase().Key("trigger").Label("打开面板").
					Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(16), mygostyle.Right(16), mygostyle.Radius(18), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Style(mygostyle.Width(36), mygostyle.Height(36)), th, false).
					Children(func() { ui.Icon(iconFilter).Style(mygostyle.Width(15), mygostyle.Height(15)) })
				// 1.0 的弹出层跟着 epoch 重建，点击后要 touch 才看得到 open。
				b.OnClick(act(func() { open = !open }))
				popMorph(b, &open, &motion, popSource{
					glass: true,
					glyph: func() { ui.Icon(iconFilter).Style(mygostyle.Width(15), mygostyle.Height(15)) },
				}, 20, func() ui.Placement { return morphPlacement(b, mygostyle.AnchorTopEnd) }, func(p ui.Element) {
					p.Style(mygostyle.Width(200), mygostyle.Height(180)).Label("样式弹层")
				}, func() {
					ui.Column().Style(mygostyle.Padding(16), mygostyle.Gap(10)).Children(func() {
						ui.Text(mc.name).Style(mygostyle.FontSize(fontTitle), mygostyle.FontWeight(mygostyle.Bold))
						softButton("确认操作").OnClick(func() {
							clicked++
						})
					})
				})
			})
		}, float32(320), float32(260), ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 1, ReduceTransparency: mc.reduce},
		})
		defer tt.Close()
		tt.MoveTo(ui.Point{X: 10, Y: 10})
		closedImg := shaderStepClipped(t, tt, 0, samplePointClips(image.Pt(286, 34))...)

		tt.Click("打开面板")
		earlyImg := shaderStepClipped(t, tt, 32*time.Millisecond, samplePointClips(image.Pt(116, 180))...)
		// 面板左下角 (116, 180) 离右上角按钮最远，32ms 时尚未到达
		if got, want := earlyImg.RGBAAt(116, 180), closedImg.RGBAAt(116, 180); got != want {
			t.Errorf("%s: the bottom-left corner was already covered at 32 ms: %v != %v", mc.name, got, want)
		}

		// 112ms 时面板应已向中段展开
		midImg := shaderStepClipped(t, tt, 80*time.Millisecond, samplePointClips(image.Pt(220, 80))...)
		if motion.lastFrame.Merge <= 0 && !motion.lastFrame.Settled {
			if midImg.RGBAAt(220, 80) == closedImg.RGBAAt(220, 80) {
				t.Errorf("%s: the panel did not reach the intermediate expansion stage at 112 ms", mc.name)
			}
		}

		tt.Advance(time.Second)
		if motion.phase != popOpen || !motion.lastFrame.Settled {
			t.Fatalf("%s: the opening transition had not settled after 1 s: phase=%v", mc.name, motion.phase)
		}
		panelRect, ok := tt.Find("样式弹层")
		if !ok {
			t.Fatalf("%s: could not find the overlay after it settled", mc.name)
		}
		sx, sy := int(panelRect.X+12), int(panelRect.Y+panelRect.H-16)
		settledImg := shaderStepClipped(t, tt, 0, samplePointClips(image.Pt(sx, sy))...)
		if settledImg.RGBAAt(sx, sy) == closedImg.RGBAAt(sx, sy) {
			t.Errorf("%s: the panel was not visible at the bottom-left corner after settling", mc.name)
		}
		// 对照静态 panelGlass 面板像素
		setForTest(t, &glassShaderOnCPU, true)
		setForTest(t, &glassTestClips, samplePointClips(image.Pt(sx, sy)))
		reference := ui.NewTesterWith(func() {
			ui.Box().Style(mygostyle.Width(320), mygostyle.Height(260)).Style(mygostyle.Background(mygostyle.Palette.Background)).Children(func() {
				stripeBack()
				panelGlass(ui.Box().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(panelRect.X), mygostyle.Top(panelRect.Y), mygostyle.Radius(20)).Style(mygostyle.Width(panelRect.W), mygostyle.Height(panelRect.H)))
			})
		}, float32(320), float32(260), ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 1, ReduceTransparency: mc.reduce},
		})
		staticImg := reference.Image()
		reference.Close()
		setForTest(t, &glassTestClips, nil)
		setForTest(t, &glassShaderOnCPU, false)
		if glassStyleNow != mc.style {
			t.Fatalf("Expected material %v, changed by another view to %v", mc.style, glassStyleNow)
		}
		if gap := colorGap(settledImg.RGBAAt(sx, sy), staticImg.RGBAAt(sx, sy)); gap > 3 {
			t.Errorf("%s: settled panel pixels differ too much from static panelGlass: morph=%v static=%v (gap=%d)",
				mc.name, settledImg.RGBAAt(sx, sy), staticImg.RGBAAt(sx, sy), gap)
		}

		tt.Click("确认操作")
		if clicked != 1 {
			t.Errorf("%s: panel content was not interactive after settling: clicked=%d", mc.name, clicked)
		}

		tt.Key(0, ui.KeyEscape)
		closingImg := shaderStepClipped(t, tt, 144*time.Millisecond, samplePointClips(image.Pt(sx, sy))...)
		if motion.closed() {
			t.Errorf("%s: the panel disappeared too early, 144 ms into closing", mc.name)
		}
		if got, want := closingImg.RGBAAt(sx, sy), closedImg.RGBAAt(sx, sy); got != want {
			t.Errorf("%s: during closing, the bottom-left corner did not retract to reveal the background: %v != %v", mc.name, got, want)
		}

		restoredImg := shaderStepClipped(t, tt, time.Second, samplePointClips(image.Pt(286, 34))...)
		if !motion.closed() {
			t.Fatalf("%s: the panel did not return to the closed state 1 s after closing: phase=%v", mc.name, motion.phase)
		}
		if gap := colorGap(restoredImg.RGBAAt(286, 34), closedImg.RGBAAt(286, 34)); gap > 2 {
			t.Errorf("%s: trigger button pixels were not restored after closing: %v vs %v", mc.name, restoredImg.RGBAAt(286, 34), closedImg.RGBAAt(286, 34))
		}
	}
}

func TestPopMorphHotSwitchStyleMidFlight(t *testing.T) {
	heavyTest(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	h := shelfHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	setGlassStyle(glassRegular)

	h.click(zh.LibraryFilter())
	h.tt.Advance(48 * time.Millisecond)
	setGlassStyle(glassFrost)
	h.tt.Advance(32 * time.Millisecond)
	setGlassStyle(glassSolid)
	h.tt.Advance(32 * time.Millisecond)
	setGlassStyle(glassFrost)
	h.tt.Advance(time.Second)

	if !h.a.filterOpen || h.a.filterMotion.phase != popOpen {
		t.Fatalf("The panel did not settle open after switching materials mid-transition: open=%v phase=%v", h.a.filterOpen, h.a.filterMotion.phase)
	}
	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Fatalf("Filter interaction failed after switching materials: %v", h.a.filterDraft)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(48 * time.Millisecond)
	setGlassStyle(glassRegular)
	h.tt.Advance(time.Second)
	if h.a.filterOpen || !h.a.filterMotion.closed() {
		t.Fatalf("The panel did not close after switching materials mid-close: open=%v phase=%v", h.a.filterOpen, h.a.filterMotion.phase)
	}
}

func TestPopMorphRapidInterruptions(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	closedImg := h.tt.Image()

	h.click(zh.LibraryFilter())
	h.tt.Advance(48 * time.Millisecond)
	for round := range 5 {
		if round%2 == 0 {
			h.tt.Key(0, ui.KeyEscape)
			h.tt.Frame()
			h.tt.Advance(32 * time.Millisecond)
			if h.a.filterOpen {
				t.Fatalf("Esc interruption %d did not start closing", round+1)
			}
		} else {
			clickSpot(h, zh.LibraryFilter())
			h.tt.Advance(32 * time.Millisecond)
			if !h.a.filterOpen {
				t.Fatalf("Reopen click %d did not start opening", round+1)
			}
		}
	}
	clickSpot(h, zh.LibraryFilter())
	h.tt.Advance(time.Second)
	if !h.a.filterOpen || h.a.filterMotion.phase != popOpen {
		t.Fatalf("The reopened panel did not settle after repeated interruptions: open=%v phase=%v", h.a.filterOpen, h.a.filterMotion.phase)
	}
	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Fatalf("Could not select a filter after reopening following repeated interruptions: draft=%+v", h.a.filterDraft)
	}
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if !h.a.filterMotion.closed() || h.tt.HasText(zh.LibraryFilterReadingProgress()) {
		t.Fatalf("The panel did not close completely after repeated interruptions: closed=%v", h.a.filterMotion.closed())
	}
	panelArea := h.tt.Image().RGBAAt(800, 260)
	if panelArea != closedImg.RGBAAt(800, 260) {
		t.Errorf("The library background was not restored after closing: %v vs %v", panelArea, closedImg.RGBAAt(800, 260))
	}
}

// hasDarkIcon 看按钮中央一小块里有没有图标的深色笔画；线性图标的正中不一定落在笔画上。
func hasDarkIcon(img *image.RGBA, btn ui.Rect) bool {
	for dy := -5; dy <= 5; dy++ {
		for dx := -5; dx <= 5; dx++ {
			p := img.RGBAAt(int(btn.X+btn.W/2)+dx, int(btn.Y+btn.H/2)+dy)
			if p.R < 100 && p.G < 100 && p.B < 100 {
				return true
			}
		}
	}
	return false
}

func TestPopMorphReaderToolbarSlide(t *testing.T) {
	heavyTest(t)
	setGlassStyle(glassMygo)
	t.Cleanup(func() {
		applyGlassConfig(&config{})
	})
	h := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.SetDark(false)
	h.tt.MoveTo(ui.Point{X: 600, Y: 300})
	h.tt.Advance(time.Second)

	chBtn, ok := h.tt.Find(zh.ReaderChapters())
	if !ok {
		t.Fatal("Could not find the reader's chapter switch button")
	}
	setBtn, ok := h.tt.Find(zh.ReaderSettings())
	if !ok {
		t.Fatal("Could not find the Reader settings button")
	}
	gapX, gapY := int(chBtn.X+chBtn.W/2), int(chBtn.Y+chBtn.H+6)
	aboveX, aboveY := int(setBtn.X+setBtn.W/2), int(setBtn.Y-10)
	if aboveY < 0 {
		t.Fatalf("The test point above the settings button is out of bounds: btn=%v", setBtn)
	}
	setBtnSample := image.Pt(int(setBtn.X+6), int(setBtn.Y+setBtn.H/2))
	closedImg := shaderStepClipped(t, h.tt, 0, samplePointClips(image.Pt(gapX, gapY), image.Pt(aboveX, aboveY), setBtnSample)...)

	// 1. 换话菜单：贴栏滑入，顶栏下方间隙无液桥，按钮始终清晰
	h.click(zh.ReaderChapters())
	midCh := shaderStepClipped(t, h.tt, 48*time.Millisecond, samplePointClips(image.Pt(gapX, gapY))...)
	r := h.a.reader
	if r.chMotion.closed() || r.chMotion.lastFrame.Settled {
		t.Fatalf("The chapter menu should still be sliding in at 48 ms: phase=%v settled=%v", r.chMotion.phase, r.chMotion.lastFrame.Settled)
	}
	if r.chMotion.lastFrame.Drop != (ui.Rect{}) || r.chMotion.lastFrame.Merge != 0 {
		t.Fatalf("Sliding in the chapter menu should not show a droplet or liquid bridge: drop=%v merge=%v", r.chMotion.lastFrame.Drop, r.chMotion.lastFrame.Merge)
	}
	if r.chMotion.lastFrame.ContentZoom <= 0.95 || r.chMotion.lastFrame.ContentZoom >= 1.0 || r.chMotion.lastFrame.ContentDY >= 0 {
		t.Fatalf("Unexpected slide-in transform for the chapter menu at 48 ms: zoom=%v dy=%v", r.chMotion.lastFrame.ContentZoom, r.chMotion.lastFrame.ContentDY)
	}
	if gap := colorGap(midCh.RGBAAt(gapX, gapY), closedImg.RGBAAt(gapX, gapY)); gap > 3 {
		t.Errorf("The gap below the top bar should remain clear of liquid bridges: closed=%v mid=%v", closedImg.RGBAAt(gapX, gapY), midCh.RGBAAt(gapX, gapY))
	}

	settledCh := shaderStepClipped(t, h.tt, 400*time.Millisecond, chBtn)
	if !r.chMotion.lastFrame.Settled || !h.tt.HasText("第 2 话 · "+zh.ReaderStatusRead()) {
		t.Fatalf("The chapter menu did not settle open: settled=%v", r.chMotion.lastFrame.Settled)
	}
	if !hasDarkIcon(settledCh, chBtn) {
		t.Error("The chapter switch icon was obscured")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(400 * time.Millisecond)
	if !r.chMotion.closed() || r.pop != popNone {
		t.Fatalf("The chapter menu did not close after Esc: pop=%v closed=%v", r.pop, r.chMotion.closed())
	}

	// 2. 阅读设置：浅色下展开中按钮不发黑，点击设置按钮收起利落且顶栏无玻璃飞出
	h.click(zh.ReaderSettings())
	h.tt.Advance(400 * time.Millisecond)
	if r.pop != popSettings || r.setMotion.phase != popOpen {
		t.Fatalf("Reader settings did not settle open: pop=%v phase=%v", r.pop, r.setMotion.phase)
	}

	h.click(zh.ReaderSettings())
	if r.pop != popNone {
		t.Fatal("Clicking the settings button did not start collapsing the panel")
	}
	closeMid := shaderStepClipped(t, h.tt, 48*time.Millisecond, ui.Rect{X: float32(aboveX), Y: float32(aboveY), W: 1, H: 1}, setBtn)
	if r.setMotion.closed() {
		t.Fatal("The settings panel should still be collapsing at 48 ms")
	}
	if gap := colorGap(closeMid.RGBAAt(aboveX, aboveY), closedImg.RGBAAt(aboveX, aboveY)); gap > 2 {
		t.Errorf("Unexpected drawing above the top bar while collapsing: closed=%v closing48=%v", closedImg.RGBAAt(aboveX, aboveY), closeMid.RGBAAt(aboveX, aboveY))
	}
	if !hasDarkIcon(closeMid, setBtn) {
		t.Error("The settings button icon was hard to distinguish while the panel collapsed")
	}

	h.tt.MoveTo(ui.Point{X: 600, Y: 300})
	restoredImg := shaderStepClipped(t, h.tt, 400*time.Millisecond, samplePointClips(setBtnSample)...)
	if !r.setMotion.closed() {
		t.Fatalf("The settings panel was not fully closed after 448 ms: phase=%v", r.setMotion.phase)
	}
	if gap := colorGap(restoredImg.RGBAAt(int(setBtn.X+6), int(setBtn.Y+setBtn.H/2)), closedImg.RGBAAt(int(setBtn.X+6), int(setBtn.Y+setBtn.H/2))); gap > 2 {
		t.Errorf("The settings button did not return to its original appearance after collapsing: closed=%v restored=%v",
			closedImg.RGBAAt(int(setBtn.X+6), int(setBtn.Y+setBtn.H/2)), restoredImg.RGBAAt(int(setBtn.X+6), int(setBtn.Y+setBtn.H/2)))
	}
}

func TestPopMorphSourceFilterDynamicResize(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	p := &sourcePage{
		src: source{id: "1", name: "动态图源"},
		filters: sourceFilterState{
			loaded:  false,
			loading: true,
		},
	}
	h.a.browse = &browse{open: p}
	h.tt = newTester(func() {
		ui.Box().Style(mygostyle.Width(1000), mygostyle.Height(720)).Style(mygostyle.Background(mygostyle.Palette.Background)).Children(func() {
			ui.Row().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(24), mygostyle.Right(24)).Children(func() {
				h.a.sourceFilterButton(p)
			})
		})
	})
	h.tt.Frame()

	h.click(zh.BrowseFilter())
	h.tt.Advance(48 * time.Millisecond)
	beforeH := p.filterMotion.lastFrame.CardRect.H
	if beforeH <= 0 || beforeH > 220 {
		t.Fatalf("Unexpected panel height while loading: cardH=%v", beforeH)
	}

	// 模拟展开途中异步筛选模型返回，面板布局高度瞬间从 160 跳升到 ~480
	p.filters.loading = false
	p.filters.loaded = true
	p.filters.model = []sourceFilter{
		{kind: sourceFilterText, name: "关键字"},
		{kind: sourceFilterCheckBox, name: "完结"},
		{kind: sourceFilterCheckBox, name: "彩色"},
		{kind: sourceFilterCheckBox, name: "全彩"},
		{kind: sourceFilterCheckBox, name: "短篇"},
		{kind: sourceFilterCheckBox, name: "连载"},
		{kind: sourceFilterSelect, name: "地区", options: []string{"全部", "日本", "韩国", "国产"}},
		{kind: sourceFilterSort, name: "排序", options: []string{"人气", "最新", "评分"}},
	}
	// 1.0 起字段变更要 touch，筛选面板才会从载入态换成完整高度。
	touch()
	h.tt.Frame()
	atResizeH := p.filterMotion.lastFrame.CardRect.H
	if atResizeH > beforeH+25 {
		t.Fatalf("Tracker height jumped on the first frame instead of transitioning smoothly after loading: before=%v at=%v", beforeH, atResizeH)
	}

	prevH := atResizeH
	for range 8 {
		h.tt.Advance(16 * time.Millisecond)
		curH := p.filterMotion.lastFrame.CardRect.H
		if curH < prevH-0.5 {
			t.Fatalf("Height decreased during the growth transition: prev=%v cur=%v", prevH, curH)
		}
		prevH = curH
	}
	h.tt.Advance(time.Second)
	if p.filterMotion.phase != popOpen || p.filterMotion.lastFrame.CardRect.H <= beforeH+100 {
		t.Fatalf("The panel did not settle at full height after growing: phase=%v before=%v final=%v",
			p.filterMotion.phase, beforeH, p.filterMotion.lastFrame.CardRect.H)
	}
	if !h.tt.HasText(zh.BrowseFilterShowResults()) {
		t.Fatal("The full bottom button was not visible after the panel settled at its larger height")
	}
}

func TestPopMorphReduceMotion(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	closedImg := h.tt.Image()

	h.click(zh.LibraryFilter())
	panel, ok := h.tt.Find(zh.LibraryFilterLibrary())
	if !ok {
		t.Fatal("Could not find the filter panel with Reduce Motion enabled")
	}
	x, y := int(panel.X+30), int(panel.Y+panel.H-30)

	h.tt.Advance(64 * time.Millisecond)
	midImg := h.tt.Image()
	f := h.a.filterMotion.lastFrame
	if !f.ReduceMotion || f.ContentZoom != 1 || f.Merge != 0 {
		t.Fatalf("Reduce Motion should not trigger scaling or a liquid bridge: %#v", f)
	}
	if midImg.RGBAAt(x, y) == closedImg.RGBAAt(x, y) {
		t.Error("The bottom-left corner should already be fading in place at 64 ms with Reduce Motion enabled")
	}

	h.tt.Advance(200 * time.Millisecond)
	if h.a.filterMotion.phase != popOpen {
		t.Fatalf("The panel did not settle open after 264 ms with Reduce Motion enabled: phase=%v", h.a.filterMotion.phase)
	}
	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Fatalf("Could not select a filter with Reduce Motion enabled: %v", h.a.filterDraft)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(64 * time.Millisecond)
	if h.a.filterMotion.closed() {
		t.Fatal("The close transition ended too early, at 64 ms with Reduce Motion enabled")
	}
	h.tt.Advance(200 * time.Millisecond)
	if !h.a.filterMotion.closed() || h.tt.HasText(zh.LibraryFilterReadingProgress()) {
		t.Fatalf("The panel did not fully collapse after closing with Reduce Motion enabled: closed=%v", h.a.filterMotion.closed())
	}
}

func TestPopMorphCountDotContinuity(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	act(func() { h.a.shelf.filter.read = 1 })()
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)

	btn, ok := h.tt.Find(zh.LibraryFilterActiveCount(1))
	if !ok {
		t.Fatal("Could not find the filter button with a selection badge")
	}
	// countDot 位于按钮右上角 (-3, -3)，浅色模式下底色为深色 t.Text
	dotX, dotY := int(btn.X+btn.W-3), int(btn.Y+3)
	hasDarkDot := func(img *image.RGBA) bool {
		for dy := -3; dy <= 3; dy++ {
			for dx := -3; dx <= 3; dx++ {
				p := img.RGBAAt(dotX+dx, dotY+dy)
				if p.R < 90 && p.G < 90 && p.B < 90 {
					return true
				}
			}
		}
		return false
	}
	if !hasDarkDot(h.tt.Image()) {
		t.Fatal("The countDot badge was not drawn at the button's upper right before opening")
	}

	h.click(zh.LibraryFilterActiveCount(1))
	h.tt.Advance(16 * time.Millisecond)
	earlyImg := h.tt.Image()
	if !h.tt.HasText("1") || !hasDarkDot(earlyImg) {
		t.Error("The countDot badge flickered out on the first frame after opening")
	}

	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(time.Second)
	if !h.a.filterMotion.closed() || !hasDarkDot(h.tt.Image()) {
		t.Error("The countDot badge did not return after closing")
	}
}

func TestPopMorphVisualArtifacts(t *testing.T) {
	dir := os.Getenv("SUKIMI_MORPH_ARTIFACTS")
	if dir == "" {
		t.Skip("Set SUKIMI_MORPH_ARTIFACTS to export morph keyframe screenshots")
	}
	heavyTest(t)
	t.Cleanup(func() {
		applyGlassConfig(&config{})
	})
	shotAt := func(h *harness, d time.Duration, name string) {
		saveMorphPNG(t, dir, name, shaderStep(t, h.tt, d))
	}

	// 1. 五种材质 × 浅/深色（开中帧 + 停稳帧，含发行默认 regular 与旧液态对照 liquid）
	for _, s := range []glassStyle{glassRegular, glassLiquid, glassMygo, glassFrost, glassSolid} {
		name := map[glassStyle]string{
			glassRegular: "regular",
			glassLiquid:  "liquid",
			glassMygo:    "mygo",
			glassFrost:   "frost",
			glassSolid:   "solid",
		}[s]
		for _, dark := range []bool{false, true} {
			mode := "light"
			if dark {
				mode = "dark"
			}
			h := shelfHarness(t)
			setGlassStyle(s)
			setPrefs(h.tt, ui.Preferences{TextScale: 1})
			h.tt.SetDark(dark)
			h.tt.MoveTo(ui.Point{X: 600, Y: 40})
			h.tt.Advance(time.Second)
			h.click(zh.LibraryFilter())
			shotAt(h, 80*time.Millisecond, fmt.Sprintf("style-%s-%s-mid.png", name, mode))
			shotAt(h, time.Second, fmt.Sprintf("style-%s-%s-settled.png", name, mode))
		}
	}

	// 2. 宽胶囊 sort + 带角标 filter + 打断反转 + 开合全程内容 SDF 遮罩裁剪关键帧
	h := shelfHarness(t)
	setGlassStyle(glassRegular)
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.a.shelf.filter.read = 1
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)

	h.click(zh.LibrarySort())
	shotAt(h, 16*time.Millisecond, "wide-sort-first.png")
	shotAt(h, 64*time.Millisecond, "wide-sort-mid.png")
	shotAt(h, time.Second, "wide-sort-settled.png")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)

	shotAt(h, 0, "badge-filter-closed.png")
	h.click(zh.LibraryFilterActiveCount(1))
	img16 := shaderStep(t, h.tt, 16*time.Millisecond)
	saveMorphPNG(t, dir, "badge-filter-16ms.png", img16)
	saveMorphPNG(t, dir, "open-016ms.png", img16)
	img64 := shaderStep(t, h.tt, 48*time.Millisecond)
	saveMorphPNG(t, dir, "badge-filter-64ms.png", img64)
	saveMorphPNG(t, dir, "open-064ms.png", img64)
	saveMorphPNG(t, dir, "interrupt-open-64ms.png", img64)
	shotAt(h, 64*time.Millisecond, "badge-filter-128ms.png")
	shotAt(h, 224*time.Millisecond, "open-352ms.png")
	shotAt(h, time.Second, "open-settled.png")

	h.tt.Key(0, ui.KeyEscape)
	shotAt(h, 32*time.Millisecond, "close-032ms.png")
	shotAt(h, 64*time.Millisecond, "close-096ms.png")
	shotAt(h, 128*time.Millisecond, "close-224ms.png")
	h.tt.Advance(time.Second)

	h.click(zh.LibraryFilterActiveCount(1))
	h.tt.Advance(64 * time.Millisecond)
	h.tt.Key(0, ui.KeyEscape)
	shotAt(h, 48*time.Millisecond, "interrupt-closing-48ms.png")
	clickSpot(h, zh.LibraryFilterActiveCount(1))
	shotAt(h, 48*time.Millisecond, "interrupt-reopen-48ms.png")
	shotAt(h, time.Second, "interrupt-settled.png")

	// 3. 阅读器外部触发器 settings 关键帧
	hr := readerHarness(t, "strip", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setGlassStyle(glassRegular)
	setPrefs(hr.tt, ui.Preferences{TextScale: 1})
	hr.tt.MoveTo(ui.Point{X: 600, Y: 300})
	hr.tt.Advance(time.Second)
	hr.click(zh.ReaderSettings())
	shotAt(hr, 48*time.Millisecond, "reader-settings-bridge.png")
	shotAt(hr, 128*time.Millisecond, "reader-settings-pinched.png")
	shotAt(hr, time.Second, "reader-settings-settled.png")
}

func TestPopMorphLightButtonsNotDarkDuringOpen(t *testing.T) {
	heavyTest(t)
	t.Cleanup(func() {
		applyGlassConfig(&config{})
	})
	for _, mc := range []struct {
		name  string
		style glassStyle
	}{
		{"液态玻璃", glassLiquid},
		{"标准玻璃", glassMygo},
		{"磨砂", glassFrost},
	} {
		setGlassStyle(mc.style)
		open := false
		var motion popMotion
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(mygostyle.Width(380), mygostyle.Height(320)).Style(mygostyle.Background(mygostyle.Palette.Background)).Children(func() {
				b := ui.ButtonBase().Key("trigger").Label("打开").
					Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(12), mygostyle.Right(12), mygostyle.Radius(18), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center)).Style(mygostyle.Width(36), mygostyle.Height(36)).
					Children(func() { ui.Icon(iconSettings2).Style(mygostyle.Width(20), mygostyle.Height(20)) })
				// 1.0 的弹出层跟着 epoch 重建，点击后要 touch 才看得到 open。
				b.OnClick(act(func() { open = !open }))
				popMorph(b, &open, &motion, popSource{
					glass: false,
					glyph: func() { ui.Icon(iconSettings2).Style(mygostyle.Width(20), mygostyle.Height(20)) },
				}, sheetR, func() ui.Placement {
					return ui.Placement{Side: ui.SideTop, Align: mygostyle.End, Offset: 8}
				}, func(p ui.Element) {
					p.Style(mygostyle.Width(320), mygostyle.Height(220)).Label("面板")
				}, func() {
					ui.Column().Style(mygostyle.Padding(18), mygostyle.Gap(10)).Children(func() {
						softButton("测试按钮")
					})
				})
			})
		}, float32(380), float32(320), ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 1},
		})
		tt.SetDark(false)
		tt.MoveTo(ui.Point{X: 10, Y: 10})
		tt.Frame()
		// 先走一遍无着色器快路径量出停稳后的面板与按钮坐标，只对取样点及其背景邻域跑 CPU 着色器。
		tt.Click("打开")
		tt.Advance(time.Second)
		panelRect, ok := tt.Find("面板")
		if !ok {
			t.Fatalf("%s: could not find the panel after it settled", mc.name)
		}
		btn, ok := tt.Find("测试按钮")
		if !ok {
			t.Fatalf("%s: could not find the test button after the panel settled", mc.name)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)

		// 取按钮左端纯玻璃区并按中段形变矩阵映射过去，避开居中文字
		sx, sy := btn.X+6, btn.Y+btn.H/2
		pcx, pcy := panelRect.X+panelRect.W*0.5, panelRect.Y+panelRect.H*0.5

		tt.Click("打开")
		tt.Advance(144 * time.Millisecond)
		if motion.lastFrame.Settled {
			t.Fatalf("%s: the panel should not have settled by 144 ms", mc.name)
		}
		midFrame := motion.lastFrame
		mx := int(math.Round(float64(pcx + (sx-pcx)*midFrame.ContentZoom + midFrame.ContentDX)))
		my := int(math.Round(float64(pcy + (sy-pcy)*midFrame.ContentZoom + midFrame.ContentDY)))
		// 中段帧里按钮画在 morphMaskEffect 离屏层本地坐标中，面板画在窗口坐标中：同时留出两处小裁剪区
		localBtnClip := ui.Rect{X: sx - panelRect.X - 2, Y: sy - panelRect.Y - 2, W: 5, H: 5}
		midWinClip := ui.Rect{X: float32(mx) - 1, Y: float32(my) - 1, W: 3, H: 3}
		midImg := shaderStepClipped(t, tt, 0, localBtnClip, midWinClip)

		// 停稳帧里按钮直接读取下方 navGlass 面板作背景，裁剪框需覆盖按钮取样点周围的模糊与捕获邻域
		settledClip := ui.Rect{X: sx - 28, Y: sy - 28, W: 56, H: 56}
		settledImg := shaderStepClipped(t, tt, time.Second, settledClip)
		midPx := midImg.RGBAAt(mx, my)
		setPx := settledImg.RGBAAt(int(sx), int(sy))
		if midPx.R < 200 || midPx.G < 200 || midPx.B < 200 {
			t.Errorf("%s: the button was too dark while expanding in light mode (missing offscreen backdrop): mid=%v settled=%v", mc.name, midPx, setPx)
		}
		if gap := colorGap(midPx, setPx); gap > 25 {
			t.Errorf("%s: button brightness differed too much between expansion and the settled state in light mode: mid=%v settled=%v (gap=%d)", mc.name, midPx, setPx, gap)
		}
	}
}

func TestPopMorphNestedSubmenuClosesWithParent(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.SetDark(false)
	h.tt.MoveTo(ui.Point{X: 600, Y: 300})
	h.tt.Advance(time.Second)
	closedImg := h.tt.Image()

	act(func() { h.a.readerTab = 1 })()
	h.click(zh.ReaderSettings())
	h.tt.Advance(time.Second)
	r := h.a.reader
	if r.pop != popSettings || r.setMotion.phase != popOpen {
		t.Fatalf("Reader settings did not settle open: pop=%v phase=%v", r.pop, r.setMotion.phase)
	}

	pickAria := zh.SettingsPickerAria(zh.ReaderEnhance(), zh.ReaderEnhanceOff())
	pickRect, ok := h.tt.Find(pickAria)
	if !ok {
		t.Fatalf("Could not find the Image enhancement button; visible text: %q", h.tt.Texts())
	}
	h.click(pickAria)
	h.tt.Advance(time.Second)
	if h.a.menus["reader-enhance"] == nil || !h.a.menus["reader-enhance"].open {
		t.Fatalf("The Image enhancement submenu did not open: %#v", h.a.menus["reader-enhance"])
	}
	if !h.tt.HasText(zh.ReaderEnhanceLanczos()) {
		t.Fatal("The Image enhancement submenu options were not visible")
	}

	// 直接点设置按钮关闭外层面板：子菜单应随父面板内容一同淡出并卸载，不得悬空残留
	h.click(zh.ReaderSettings())
	h.tt.Frame()
	if r.pop != popNone {
		t.Fatal("Clicking the settings button did not close the settings panel")
	}
	if m := h.a.menus["reader-enhance"]; m != nil && m.open {
		t.Fatal("The submenu stayed open after the parent panel started collapsing")
	}

	h.tt.Advance(48 * time.Millisecond)
	if r.setMotion.closed() {
		t.Fatal("The outer settings panel should still be collapsing at 48 ms")
	}

	h.tt.Advance(140 * time.Millisecond)
	if r.setMotion.closed() {
		t.Fatal("The final portion of the outer settings panel transition had not finished at 188 ms")
	}
	if h.a.menus["reader-enhance"] != nil {
		t.Fatalf("The submenu remained in a.menus after the parent panel content faded out: %#v", h.a.menus["reader-enhance"])
	}
	if h.tt.HasText(zh.ReaderEnhanceLanczos()) {
		t.Fatal("The submenu options were still visible at 188 ms")
	}
	px, py := int(pickRect.X+6), int(pickRect.Y+pickRect.H/2)
	if got, want := h.tt.Image().RGBAAt(px, py), closedImg.RGBAAt(px, py); got != want {
		t.Errorf("Submenu button pixels remained in their original position after the parent panel content collapsed: got=%v want=%v", got, want)
	}

	h.tt.Advance(220 * time.Millisecond)
	if !r.setMotion.closed() {
		t.Fatalf("The settings panel was not fully closed after 408 ms: phase=%v", r.setMotion.phase)
	}

	// 中途打断父面板关闭并重开：之前随父面板退场的子菜单不应自己复活或孤立播动画
	h.click(zh.ReaderSettings())
	h.tt.Advance(time.Second)
	h.click(pickAria)
	h.tt.Advance(time.Second)
	h.click(zh.ReaderSettings())
	h.tt.Advance(32 * time.Millisecond)
	h.click(zh.ReaderSettings())
	h.tt.Advance(time.Second)
	if r.pop != popSettings || r.setMotion.phase != popOpen {
		t.Fatalf("The parent panel did not settle after interrupting the close and reopening: pop=%v phase=%v", r.pop, r.setMotion.phase)
	}
	if h.a.menus["reader-enhance"] != nil {
		t.Fatalf("The submenu should stay closed after interrupting the close and reopening the parent: %#v", h.a.menus["reader-enhance"])
	}
}

func TestPopMorphNestedSubmenuMidFlightParentClose(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	setPrefs(h.tt, ui.Preferences{TextScale: 1})
	h.tt.SetDark(false)
	h.tt.MoveTo(ui.Point{X: 600, Y: 300})
	h.tt.Advance(time.Second)

	act(func() { h.a.readerTab = 1 })()
	h.click(zh.ReaderSettings())
	h.tt.Advance(400 * time.Millisecond)
	r := h.a.reader
	if r.pop != popSettings || r.setMotion.phase != popOpen {
		t.Fatalf("Reader settings did not settle open: pop=%v phase=%v", r.pop, r.setMotion.phase)
	}

	pickAria := zh.SettingsPickerAria(zh.ReaderEnhance(), zh.ReaderEnhanceOff())
	h.click(pickAria)
	h.tt.Advance(time.Second)
	menuRect, ok := h.tt.Find(zh.ReaderEnhance())
	if !ok {
		t.Fatalf("Could not find the Image enhancement submenu; visible text: %q", h.tt.Texts())
	}
	fullImg := h.tt.Image()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if h.a.menus["reader-enhance"] != nil {
		t.Fatalf("The submenu was not cleaned up after closing: %#v", h.a.menus["reader-enhance"])
	}

	beforeOpenImg := h.tt.Image()
	h.click(pickAria)
	h.tt.Advance(32 * time.Millisecond)
	m := h.a.menus["reader-enhance"]
	if m == nil || !m.open || m.motion.lastFrame.Settled {
		t.Fatalf("The submenu should still be expanding at 32 ms: %#v", m)
	}
	beforeCloseImg := h.tt.Image()
	// 取子菜单左下角（展开 32ms 时水滴尚未到达该处），确保父面板开始收起时子菜单不会瞬间跳成完整尺寸
	farX, farY := int(menuRect.X+12), int(menuRect.Y+menuRect.H-10)
	if beforeCloseImg.RGBAAt(farX, farY) != beforeOpenImg.RGBAAt(farX, farY) {
		t.Fatalf("The submenu already covered the sample point at 32 ms, so intermediate and full sizes cannot be distinguished")
	}

	h.click(zh.ReaderSettings())
	h.tt.Frame()
	if r.pop != popNone {
		t.Fatal("Clicking the settings button did not trigger closing")
	}
	// 父面板这一帧已开始收起，采样点的底色会微动；只要离「没展开」比离「完整尺寸」近，就没跳变
	firstCloseImg := h.tt.Image()
	got, before, full := firstCloseImg.RGBAAt(farX, farY), beforeOpenImg.RGBAAt(farX, farY), fullImg.RGBAAt(farX, farY)
	if rgbaDist(got, before) >= rgbaDist(got, full) {
		t.Errorf("Closing the parent during submenu expansion made the submenu jump to full size: got=%v not expanded=%v full=%v", got, before, full)
	}

	h.tt.Advance(450 * time.Millisecond)
	if !r.setMotion.closed() || h.a.menus["reader-enhance"] != nil {
		t.Fatalf("State was not fully cleaned up after closing: closed=%v menu=%#v", r.setMotion.closed(), h.a.menus["reader-enhance"])
	}
}

// 收起末尾按钮替身离按钮不到半像素时，文字要和按钮本身落在同一行，交还按钮时不再下跳一像素。
func TestPopMorphGlyphHandsBackOnButtonPixels(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.motionOn()
	h.tt.MoveTo(ui.Point{X: 600, Y: 40})
	h.tt.Advance(time.Second)
	btn, ok := h.tt.Find(zh.LibrarySort())
	if !ok {
		t.Fatal("Could not find the sort button")
	}
	// 按钮文字区（去掉右侧箭头）里与底色差得多的像素按行加权求重心
	textY := func(img *image.RGBA) float64 {
		x0, y0, x1, y1 := int(btn.X)+4, int(btn.Y), int(btn.X+btn.W)-24, int(btn.Y+btn.H)
		bg := img.RGBAAt(x0+1, y0+2)
		d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
		var sum, w float64
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				p := img.RGBAAt(x, y)
				if v := d(p.R, bg.R) + d(p.G, bg.G) + d(p.B, bg.B); v > 60 {
					sum += float64(v * y)
					w += float64(v)
				}
			}
		}
		if w == 0 {
			return -1
		}
		return sum / w
	}
	rest := textY(h.tt.Image())

	h.click(zh.LibrarySort())
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	near := 0
	for range 90 {
		h.tt.Advance(16 * time.Millisecond)
		m := h.a.menus["sort"]
		if m == nil || m.motion.closed() {
			break
		}
		f := m.motion.lastFrame
		ac := ui.Point{X: f.AnchorRect.X + f.AnchorRect.W/2, Y: f.AnchorRect.Y + f.AnchorRect.H/2}
		if f.GlyphScaleY < 0.999 || f.GlyphOpacity < 0.9 ||
			math.Abs(float64(f.GlyphCenter.X-ac.X)) >= 0.5 || math.Abs(float64(f.GlyphCenter.Y-ac.Y)) >= 0.5 {
			continue
		}
		near++
		if got := textY(h.tt.Image()); math.Abs(got-rest) > 0.25 {
			t.Errorf("When the animated copy is at (%.2f, %.2f) from the button center, the text centroid is on row %.2f, while the button itself is on row %.2f",
				f.GlyphCenter.X-ac.X, f.GlyphCenter.Y-ac.Y, got, rest)
		}
	}
	if near == 0 {
		t.Fatal("No frame near the end of the close showed the animated copy close to the button, so the test missed the state before handoff")
	}
	h.tt.Advance(time.Second)
	if got := textY(h.tt.Image()); math.Abs(got-rest) > 0.25 {
		t.Errorf("Button text centroid: %.2f after collapse, %.2f before opening", got, rest)
	}
}

// 面板停稳后内容变高（点进标签二级）：帧循环已睡着，玻璃要跟着布局盖住新的底边，收起也从新尺寸起步。
func TestPopMorphSettledPanelGrows(t *testing.T) {
	heavyTest(t)
	for _, motion := range []bool{false, true} {
		t.Run(fmt.Sprintf("motion=%v", motion), func(t *testing.T) {
			h := shelfHarness(t)
			if motion {
				h.motionOn()
			}
			for i, m := range h.a.mangas {
				for j := range 80 {
					if j%(i+1) == 0 {
						m.genre = append(m.genre, fmt.Sprintf("虚构标签%02d", j))
					}
				}
			}
			h.a.indexTags()
			touch()
			h.tt.MoveTo(ui.Point{X: 600, Y: 40})
			h.tt.Advance(time.Second)
			closed := h.tt.Image()

			h.click(zh.LibraryFilter())
			h.tt.Advance(time.Second)
			folded, _ := h.tt.Find(zh.LibraryFilterLibrary())
			h.click(zh.FilterOpenRow(zh.LibraryTags(), zh.BrowseFilterAny()))
			h.tt.Advance(time.Second)
			grown, _ := h.tt.Find(zh.LibraryFilterLibrary())
			if grown.H < folded.H+40 {
				t.Fatalf("The panel did not grow after entering tags: %v to %v", folded.H, grown.H)
			}
			x, y := int(grown.X+20), int(grown.Y+grown.H-6)
			p, q := h.tt.Image().RGBAAt(x, y), closed.RGBAAt(x, y)
			d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
			if d(p.R, q.R)+d(p.G, q.G)+d(p.B, q.B) < 12 {
				t.Errorf("The panel's new bottom edge did not show glass: %v, backdrop %v", p, q)
			}

			// 二级里 Esc 先退回一级，再按一次才收起
			h.tt.Key(0, ui.KeyEscape)
			h.tt.Advance(time.Second)
			grown, _ = h.tt.Find(zh.LibraryFilterLibrary())
			h.tt.Key(0, ui.KeyEscape)
			h.tt.Advance(16 * time.Millisecond)
			if card := h.a.filterMotion.lastFrame.CardRect; math.Abs(float64(card.H-grown.H)) > 1 {
				t.Errorf("The close transition did not start from the current size: %v, panel %v", card.H, grown.H)
			}
		})
	}
}

func rgbaDist(a, b color.RGBA) int {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return d(a.R, b.R) + d(a.G, b.G) + d(a.B, b.B)
}
