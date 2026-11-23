package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 设 SUKIMI_MORPH_ARTIFACTS 可导出中间帧截图。
func TestFilterPanelGrowsFromButton(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	// 封面有悬停效果，截图比对前将指针移至顶部空白处
	idle := func() { h.tt.Move(600, 40); h.tt.Advance(time.Second) }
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
		t.Fatal("找不到筛选按钮")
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
		t.Fatalf("找不到筛选面板；界面文字 %q", h.tt.Texts())
	}
	// 采样离按钮最远的左下角，校验面板从按钮长出而非直接铺满
	x, y := int(panel.X+30), int(panel.Y+panel.H-30)
	if !near(frames["open-16ms"], frames["closed"]) {
		t.Errorf("刚点开那帧按钮就变了样：%v → %v", frames["closed"].RGBAAt(bx, by), frames["open-16ms"].RGBAAt(bx, by))
	}
	if frames["open-48ms"].RGBAAt(x, y) != frames["closed"].RGBAAt(x, y) {
		t.Error("刚点开面板就盖到了离按钮最远的角，没有从按钮里长出来")
	}
	if frames["opened"].RGBAAt(x, y) == frames["closed"].RGBAAt(x, y) {
		t.Error("面板长好后没盖住左下角")
	}

	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Fatalf("长好的面板里点不到条件：草稿 %+v", h.a.filterDraft)
	}
	idle()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.a.filterOpen {
		t.Fatal("Esc 没关面板")
	}
	steps("close", 1, 3, 6, 9, 12, 15, 18, 22, 25, 28, 31)
	h.tt.Advance(time.Second)
	shot("closed-again")
	if h.tt.HasText(zh.LibraryFilterReadingProgress()) {
		t.Error("面板缩回按钮后还在")
	}
	if frames["closed-again"].RGBAAt(x, y) != frames["closed"].RGBAAt(x, y) {
		t.Error("面板缩回按钮后书库没恢复原样")
	}
	if !near(frames["closed-again"], frames["closed"]) {
		t.Error("面板缩回后按钮没恢复原样")
	}

	h.click(zh.LibraryFilter())
	h.tt.Advance(time.Second)
	idle()
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(160 * time.Millisecond)
	h.click(zh.LibraryFilter())
	if !h.a.filterOpen {
		t.Fatal("关到一半点按钮没重新打开")
	}
	h.tt.Advance(time.Second)
	shot("reopened")
	if frames["reopened"].RGBAAt(x, y) == frames["closed"].RGBAAt(x, y) {
		t.Error("关到一半重新打开后面板没长好")
	}
	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Errorf("重新打开的面板里点不到条件：草稿 %+v", h.a.filterDraft)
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
func shaderStep(tt *ui.Tester, d time.Duration) *image.RGBA {
	const tick = 16 * time.Millisecond
	if d > tick && d < 500*time.Millisecond {
		tt.Advance(d - tick)
		d = tick
	} else if d >= 500*time.Millisecond {
		tt.Advance(d)
		d = 0
	}
	glassShaderOnCPU = true
	glassRev++
	if d > 0 {
		tt.Advance(d)
	} else {
		tt.Frame()
	}
	img := tt.Image()
	glassShaderOnCPU = false
	glassRev++
	return img
}

func TestPopMorphAllStylesFullCyclePixels(t *testing.T) {
	heavyTest(t)
	saved := glassShaderOnCPU
	t.Cleanup(func() {
		glassShaderOnCPU = saved
		applyGlassConfig(&config{})
	})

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
		setGlassStyle(mc.style)
		open := false
		var motion popMotion
		var clicked int
		tt := ui.NewTesterWith(func(c *ui.Context) {
			th := c.Theme()
			ui.Box(c).Size(320, 260).Background(th.Background).Children(func() {
				stripeBack(c)
				b := glassButton(ui.ButtonBase(c.Key("trigger")).Label("打开面板").
					Absolute().Top(16).Right(16).Size(36, 36).Radius(18).Center(), th, false).
					Children(func() { ui.Icon(c, iconFilter).Size(15, 15) })
				if b.Clicked() {
					open = !open
				}
				popMorph(c, b, &open, &motion, popSource{
					glass: true,
					glyph: func() { ui.Icon(c, iconFilter).Size(15, 15) },
				}, 20, func(p ui.Element) {
					p.AttachTo(b, ui.AnchorTopEnd, ui.AnchorTopEnd).Width(200).Height(180).Label("样式弹层")
				}, func() {
					ui.Column(c).Padding(16).Gap(10).Children(func() {
						ui.Text(c, mc.name).FontSize(fontTitle).Bold()
						if softButton(c.Key("action"), "确认操作").Clicked() {
							clicked++
						}
					})
				})
			})
		}, 320, 260, ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 1, ReduceTransparency: mc.reduce},
		})
		tt.Move(10, 10)
		closedImg := shaderStep(tt, 0)

		tt.Click("打开面板")
		earlyImg := shaderStep(tt, 32*time.Millisecond)
		// 面板左下角 (116, 180) 离右上角按钮最远，32ms 时尚未到达
		if got, want := earlyImg.RGBAAt(116, 180), closedImg.RGBAAt(116, 180); got != want {
			t.Errorf("%s 32ms 时左下角就已被覆盖：%v != %v", mc.name, got, want)
		}

		// 112ms 时面板应已向中段展开
		midImg := shaderStep(tt, 80*time.Millisecond)
		if motion.lastFrame.Merge <= 0 && !motion.lastFrame.Settled {
			if midImg.RGBAAt(220, 80) == closedImg.RGBAAt(220, 80) {
				t.Errorf("%s 112ms 面板未向中段展开", mc.name)
			}
		}

		settledImg := shaderStep(tt, time.Second)
		if motion.phase != popOpen || !motion.lastFrame.Settled {
			t.Fatalf("%s 1s 后未停稳开启：phase=%v", mc.name, motion.phase)
		}
		panelRect, ok := tt.Find("样式弹层")
		if !ok {
			t.Fatalf("%s 停稳后找不到弹层", mc.name)
		}
		sx, sy := int(panelRect.X+12), int(panelRect.Y+panelRect.H-16)
		if settledImg.RGBAAt(sx, sy) == closedImg.RGBAAt(sx, sy) {
			t.Errorf("%s 停稳后左下角未显示面板", mc.name)
		}
		// 对照静态 navGlass 面板像素
		glassShaderOnCPU = true
		staticImg := ui.NewTesterWith(func(c *ui.Context) {
			ui.Box(c).Size(320, 260).Background(c.Theme().Background).Children(func() {
				stripeBack(c)
				navGlass(ui.Box(c).Absolute().Left(panelRect.X).Top(panelRect.Y).Size(panelRect.W, panelRect.H).Radius(20))
			})
		}, 320, 260, ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 1, ReduceTransparency: mc.reduce},
		}).Image()
		glassShaderOnCPU = false
		if gap := colorGap(settledImg.RGBAAt(sx, sy), staticImg.RGBAAt(sx, sy)); gap > 3 {
			t.Errorf("%s 停稳面板像素与静态 navGlass 偏差过大：morph=%v static=%v (gap=%d)",
				mc.name, settledImg.RGBAAt(sx, sy), staticImg.RGBAAt(sx, sy), gap)
		}

		tt.Click("确认操作")
		if clicked != 1 {
			t.Errorf("%s 停稳后内容交互失败：clicked=%d", mc.name, clicked)
		}

		tt.Key(0, ui.KeyEscape)
		closingImg := shaderStep(tt, 144*time.Millisecond)
		if motion.closed() {
			t.Errorf("%s 关闭 144ms 时过早直接消失", mc.name)
		}
		if got, want := closingImg.RGBAAt(sx, sy), closedImg.RGBAAt(sx, sy); got != want {
			t.Errorf("%s 关闭中段左下角未缩回释放背景：%v != %v", mc.name, got, want)
		}

		restoredImg := shaderStep(tt, time.Second)
		if !motion.closed() {
			t.Fatalf("%s 关闭 1s 后未回到 closed 状态：phase=%v", mc.name, motion.phase)
		}
		if gap := colorGap(restoredImg.RGBAAt(286, 34), closedImg.RGBAAt(286, 34)); gap > 2 {
			t.Errorf("%s 关闭后触发按钮像素未复原：%v vs %v", mc.name, restoredImg.RGBAAt(286, 34), closedImg.RGBAAt(286, 34))
		}
	}
}

func TestPopMorphHotSwitchStyleMidFlight(t *testing.T) {
	heavyTest(t)
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	h := shelfHarness(t)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	setGlassStyle(glassLiquid)

	h.click(zh.LibraryFilter())
	h.tt.Advance(48 * time.Millisecond)
	setGlassStyle(glassMygo)
	h.tt.Advance(32 * time.Millisecond)
	setGlassStyle(glassSolid)
	h.tt.Advance(32 * time.Millisecond)
	setGlassStyle(glassFrost)
	h.tt.Advance(time.Second)

	if !h.a.filterOpen || h.a.filterMotion.phase != popOpen {
		t.Fatalf("中途热切换材质后面板未稳态打开：open=%v phase=%v", h.a.filterOpen, h.a.filterMotion.phase)
	}
	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Fatalf("热切换后筛选交互失败：%v", h.a.filterDraft)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(48 * time.Millisecond)
	setGlassStyle(glassLiquid)
	h.tt.Advance(time.Second)
	if h.a.filterOpen || !h.a.filterMotion.closed() {
		t.Fatalf("关闭中途热切材质后未顺利关闭：open=%v phase=%v", h.a.filterOpen, h.a.filterMotion.phase)
	}
}

func TestPopMorphRapidInterruptions(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Move(600, 40)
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
				t.Fatalf("第 %d 次 Esc 打断未进入关闭", round+1)
			}
		} else {
			h.click(zh.LibraryFilter())
			h.tt.Advance(32 * time.Millisecond)
			if !h.a.filterOpen {
				t.Fatalf("第 %d 次点击重开未进入打开", round+1)
			}
		}
	}
	h.click(zh.LibraryFilter())
	h.tt.Advance(time.Second)
	if !h.a.filterOpen || h.a.filterMotion.phase != popOpen {
		t.Fatalf("连续打断后重开未停稳：open=%v phase=%v", h.a.filterOpen, h.a.filterMotion.phase)
	}
	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Fatalf("连续打断重开后点不到条件：draft=%+v", h.a.filterDraft)
	}
	h.tt.Move(600, 40)
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if !h.a.filterMotion.closed() || h.tt.HasText(zh.LibraryFilterReadingProgress()) {
		t.Fatalf("连续打断后关闭未收净：closed=%v", h.a.filterMotion.closed())
	}
	panelArea := h.tt.Image().RGBAAt(800, 260)
	if panelArea != closedImg.RGBAAt(800, 260) {
		t.Errorf("关闭后书库背景未复原：%v vs %v", panelArea, closedImg.RGBAAt(800, 260))
	}
}

func TestPopMorphReaderExternalTriggerPinch(t *testing.T) {
	heavyTest(t)
	saved := glassShaderOnCPU
	setGlassStyle(glassMygo)
	t.Cleanup(func() {
		glassShaderOnCPU = saved
		applyGlassConfig(&config{})
	})
	h := readerHarness(t, "strip", 2, "第 1 话 · 已读")
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.tt.Move(600, 300)
	h.tt.Advance(time.Second)

	btn, ok := h.tt.Find(zh.ReaderChapters())
	if !ok {
		t.Fatal("找不到阅读器换话按钮")
	}
	closedImg := shaderStep(h.tt, 0)
	// 顶栏与换话菜单之间的 8px 留白间隙点
	gapX, gapY := int(btn.X+btn.W/2), int(btn.Y+btn.H+8)
	btnX, btnY := int(btn.X+btn.W/2), int(btn.Y+btn.H/2)

	h.click(zh.ReaderChapters())
	bridgeImg := shaderStep(h.tt, 48*time.Millisecond)
	r := h.a.reader
	if r.chMotion.closed() {
		t.Fatal("点击换话后未进入形变状态")
	}
	if !r.chMotion.lastFrame.ExternalTrigger {
		t.Fatal("阅读器换话菜单应识别为 ExternalTrigger")
	}
	if r.chMotion.lastFrame.Merge <= 0.5 {
		t.Fatalf("外部触发器 48ms 应处于液桥阶段，实际 Merge=%v", r.chMotion.lastFrame.Merge)
	}
	// 平底上玻璃内部与背景几乎同色，只有边缘看得出；沿按钮下方竖向扫一段，找到玻璃边即算液桥已伸过间隙。
	maxGap := 0
	for y := int(btn.Y + btn.H + 2); y <= int(btn.Y+btn.H+24); y++ {
		maxGap = max(maxGap, colorGap(bridgeImg.RGBAAt(gapX, y), closedImg.RGBAAt(gapX, y)))
	}
	if maxGap < 4 {
		t.Errorf("外部触发器桥接期按钮下方未出现液桥：最大色差 %d", maxGap)
	}

	// 推进至掐断完成并停稳
	settledImg := shaderStep(h.tt, time.Second)
	if r.chMotion.lastFrame.Drop != (ui.Rect{}) || r.chMotion.lastFrame.Merge != 0 {
		t.Fatalf("外部裸触发器停稳后仍残留水滴或合并半径：drop=%v merge=%v",
			r.chMotion.lastFrame.Drop, r.chMotion.lastFrame.Merge)
	}
	if gap := colorGap(settledImg.RGBAAt(gapX, gapY), closedImg.RGBAAt(gapX, gapY)); gap > 3 {
		t.Errorf("掐断后顶栏下方间隙未恢复背景（疑似残影）：closed=%v settled=%v",
			closedImg.RGBAAt(gapX, gapY), settledImg.RGBAAt(gapX, gapY))
	}
	// 停稳后工具条原按钮没有被玻璃水滴盖住，图标依然清晰可见
	if settledImg.RGBAAt(btnX, btnY).R > 90 {
		t.Errorf("外部裸触发器停稳后原按钮仍被覆雾/残影遮挡：%v", settledImg.RGBAAt(btnX, btnY))
	}
	if !h.tt.HasText("第 2 话 · 已读") {
		t.Fatal("换话菜单未打开")
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if !r.chMotion.closed() || r.pop != popNone {
		t.Fatalf("Esc 后阅读器菜单未关闭：pop=%v closed=%v", r.pop, r.chMotion.closed())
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
	h.tt = newTester(func(c *ui.Context) {
		ui.Box(c).Size(1000, 720).Background(c.Theme().Background).Children(func() {
			ui.Row(c).Absolute().Top(24).Right(24).Children(func() {
				h.a.sourceFilterButton(c, p)
			})
		})
	})
	h.tt.Frame()

	h.click(zh.BrowseFilter())
	h.tt.Advance(48 * time.Millisecond)
	beforeH := p.filterMotion.lastFrame.CardRect.H
	if beforeH <= 0 || beforeH > 220 {
		t.Fatalf("加载中面板高度异常：cardH=%v", beforeH)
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
	h.tt.Frame()
	atResizeH := p.filterMotion.lastFrame.CardRect.H
	if atResizeH > beforeH+25 {
		t.Fatalf("加载完成后跟踪高度未平滑过渡（首帧即跳变）：before=%v at=%v", beforeH, atResizeH)
	}

	prevH := atResizeH
	for range 8 {
		h.tt.Advance(16 * time.Millisecond)
		curH := p.filterMotion.lastFrame.CardRect.H
		if curH < prevH-0.5 {
			t.Fatalf("动态变高过程出现回退：prev=%v cur=%v", prevH, curH)
		}
		prevH = curH
	}
	h.tt.Advance(time.Second)
	if p.filterMotion.phase != popOpen || p.filterMotion.lastFrame.CardRect.H <= beforeH+100 {
		t.Fatalf("动态变高后未停稳在完整高度：phase=%v before=%v final=%v",
			p.filterMotion.phase, beforeH, p.filterMotion.lastFrame.CardRect.H)
	}
	if !h.tt.HasText(zh.BrowseFilterShowResults()) {
		t.Fatal("动态变高停稳后未显示完整底部按钮")
	}
}

func TestPopMorphReduceMotion(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1, ReduceMotion: true})
	h.tt.Move(600, 40)
	h.tt.Advance(time.Second)
	closedImg := h.tt.Image()

	h.click(zh.LibraryFilter())
	panel, ok := h.tt.Find(zh.LibraryFilterLibrary())
	if !ok {
		t.Fatal("ReduceMotion 打开后找不到筛选面板")
	}
	x, y := int(panel.X+30), int(panel.Y+panel.H-30)

	h.tt.Advance(64 * time.Millisecond)
	midImg := h.tt.Image()
	f := h.a.filterMotion.lastFrame
	if !f.ReduceMotion || f.ContentZoom != 1 || f.Merge != 0 {
		t.Fatalf("ReduceMotion 不应触发缩放或液桥：%#v", f)
	}
	if midImg.RGBAAt(x, y) == closedImg.RGBAAt(x, y) {
		t.Error("ReduceMotion 64ms 时左下角应已开始原位淡入")
	}

	h.tt.Advance(200 * time.Millisecond)
	if h.a.filterMotion.phase != popOpen {
		t.Fatalf("ReduceMotion 264ms 后未停稳开启：phase=%v", h.a.filterMotion.phase)
	}
	h.click(zh.LibraryFilterCaughtUp())
	if h.a.filterDraft.read != 3 {
		t.Fatalf("ReduceMotion 面板里点不到条件：%v", h.a.filterDraft)
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(64 * time.Millisecond)
	if h.a.filterMotion.closed() {
		t.Fatal("ReduceMotion 关闭 64ms 时过早结束")
	}
	h.tt.Advance(200 * time.Millisecond)
	if !h.a.filterMotion.closed() || h.tt.HasText(zh.LibraryFilterReadingProgress()) {
		t.Fatalf("ReduceMotion 关闭后未完全收起：closed=%v", h.a.filterMotion.closed())
	}
}

func TestPopMorphCountDotContinuity(t *testing.T) {
	heavyTest(t)
	h := shelfHarness(t)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.a.shelf.filter.read = 1
	h.tt.Move(600, 40)
	h.tt.Advance(time.Second)

	btn, ok := h.tt.Find(zh.LibraryFilterActiveCount(1))
	if !ok {
		t.Fatal("找不到带选中角标的筛选按钮")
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
		t.Fatal("点开前按钮右上角未画出 countDot 角标")
	}

	h.click(zh.LibraryFilterActiveCount(1))
	h.tt.Advance(16 * time.Millisecond)
	earlyImg := h.tt.Image()
	if !h.tt.HasText("1") || !hasDarkDot(earlyImg) {
		t.Error("带 countDot 按钮点开首帧角标闪现消失")
	}

	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	h.tt.Advance(time.Second)
	if !h.a.filterMotion.closed() || !hasDarkDot(h.tt.Image()) {
		t.Error("关闭收起后 countDot 角标未恢复显示")
	}
}

func TestPopMorphVisualArtifacts(t *testing.T) {
	dir := os.Getenv("SUKIMI_MORPH_ARTIFACTS")
	if dir == "" {
		t.Skip("只在设置 SUKIMI_MORPH_ARTIFACTS 时导出形变关键帧截图")
	}
	heavyTest(t)
	saved := glassShaderOnCPU
	t.Cleanup(func() {
		glassShaderOnCPU = saved
		applyGlassConfig(&config{})
	})
	shotAt := func(h *harness, d time.Duration, name string) {
		saveMorphPNG(t, dir, name, shaderStep(h.tt, d))
	}

	// 1. 四种材质 × 浅/深色（开中帧 + 停稳帧）
	for _, s := range []glassStyle{glassLiquid, glassMygo, glassFrost, glassSolid} {
		name := map[glassStyle]string{
			glassLiquid: "liquid",
			glassMygo:   "mygo",
			glassFrost:  "frost",
			glassSolid:  "solid",
		}[s]
		for _, dark := range []bool{false, true} {
			mode := "light"
			if dark {
				mode = "dark"
			}
			h := shelfHarness(t)
			setGlassStyle(s)
			h.tt.SetPreferences(ui.Preferences{TextScale: 1})
			h.tt.SetDark(dark)
			h.tt.Move(600, 40)
			h.tt.Advance(time.Second)
			h.click(zh.LibraryFilter())
			shotAt(h, 80*time.Millisecond, fmt.Sprintf("style-%s-%s-mid.png", name, mode))
			shotAt(h, time.Second, fmt.Sprintf("style-%s-%s-settled.png", name, mode))
		}
	}

	// 2. 宽胶囊 sort + 带角标 filter + 打断反转 + 开合全程内容 SDF 遮罩裁剪关键帧
	h := shelfHarness(t)
	setGlassStyle(glassLiquid)
	h.tt.SetPreferences(ui.Preferences{TextScale: 1})
	h.a.shelf.filter.read = 1
	h.tt.Move(600, 40)
	h.tt.Advance(time.Second)

	h.click(zh.LibrarySort())
	shotAt(h, 16*time.Millisecond, "wide-sort-first.png")
	shotAt(h, 64*time.Millisecond, "wide-sort-mid.png")
	shotAt(h, time.Second, "wide-sort-settled.png")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)

	shotAt(h, 0, "badge-filter-closed.png")
	h.click(zh.LibraryFilterActiveCount(1))
	img16 := shaderStep(h.tt, 16*time.Millisecond)
	saveMorphPNG(t, dir, "badge-filter-16ms.png", img16)
	saveMorphPNG(t, dir, "open-016ms.png", img16)
	img64 := shaderStep(h.tt, 48*time.Millisecond)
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
	h.click(zh.LibraryFilterActiveCount(1))
	shotAt(h, 48*time.Millisecond, "interrupt-reopen-48ms.png")
	shotAt(h, time.Second, "interrupt-settled.png")

	// 3. 阅读器外部触发器 settings 关键帧
	hr := readerHarness(t, "strip", 2, "第 1 话 · 已读")
	hr.tt.SetPreferences(ui.Preferences{TextScale: 1})
	hr.tt.Move(600, 300)
	hr.tt.Advance(time.Second)
	hr.click(zh.ReaderSettings())
	shotAt(hr, 48*time.Millisecond, "reader-settings-bridge.png")
	shotAt(hr, 128*time.Millisecond, "reader-settings-pinched.png")
	shotAt(hr, time.Second, "reader-settings-settled.png")
}
