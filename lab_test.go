package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestComponentLabAllPagesAndInteractions(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, 960, 620)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	// 遍历全部 7 个类别，确认均能稳定渲染无 panic
	for _, entry := range labNavEntries {
		title := entry.title(zh)
		if err := tt.Click(title); err != nil {
			t.Fatalf("侧栏点击类别 %q 失败：%v", title, err)
		}
		tt.Frame()
		if lab.page != entry.id {
			t.Fatalf("点击 %q 后预期切到 %q，实际 %q", title, entry.id, lab.page)
		}
	}

	// 验证材质与背景切换
	lab.materialIdx = 2
	lab.backdropIdx = 2
	tt.Frame()
	if glassStyleNow != glassFrost {
		t.Fatalf("材质索引 2 应同步 glassStyleNow=glassFrost，实际 %v", glassStyleNow)
	}

	// 验证调试检查器弹窗（popMorph）与无障碍开关
	lab.page = labControls
	tt.Frame()
	if err := tt.Click("调试"); err != nil {
		t.Fatalf("顶栏点击「调试」按钮失败：%v", err)
	}
	tt.Frame()
	if !lab.inspectorOpen {
		t.Fatal("点击调试按钮后 inspectorOpen 应为 true")
	}
	lab.a11yHighContrast = true
	lab.a11yReduceTransparency = true
	lab.textModeIdx = int(labTextOverflow)
	tt.Frame()
	if !kitPrefsPreview.Active || !kitPrefsPreview.HighContrast || !kitPrefsPreview.ReduceTransparency {
		t.Fatal("无障碍预览覆写未生效")
	}

	// 验证浮层页的 Sheet 与 Dialog 打开和关闭
	lab.inspectorOpen = false
	lab.a11yReduceTransparency = false
	lab.a11yHighContrast = false
	lab.textModeIdx = 0
	lab.page = labOverlays
	tt.Frame()
	if err := tt.Click("打开分类 Sheet"); err != nil {
		t.Fatalf("点击「打开分类 Sheet」失败：%v", err)
	}
	tt.Frame()
	if !lab.sheetOpen {
		t.Fatal("点击后 sheetOpen 应为 true")
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("点击 Sheet 内「完成」失败：%v", err)
	}
	tt.Frame()
	if lab.sheetOpen {
		t.Fatal("点击完成后 sheetOpen 应关闭")
	}

	if err := tt.Click("打开确认 Dialog"); err != nil {
		t.Fatalf("点击「打开确认 Dialog」失败：%v", err)
	}
	tt.Frame()
	if !lab.dialogOpen {
		t.Fatal("点击后 dialogOpen 应为 true")
	}
	if err := tt.Click("确定"); err != nil {
		t.Fatalf("点击 Dialog 内「确定」失败：%v", err)
	}
	tt.Frame()
	if lab.dialogOpen {
		t.Fatal("点击确定后 dialogOpen 应关闭")
	}

	// 验证重置按钮恢复所有参数
	lab.forceDisabled = true
	lab.forceCompact = true
	tt.Frame()
	if err := tt.Click("重置"); err != nil {
		t.Fatalf("点击侧栏底部「重置」失败：%v", err)
	}
	tt.Frame()
	if lab.forceDisabled || lab.forceCompact || lab.materialIdx != 0 || lab.backdropIdx != 0 {
		t.Fatal("点击重置后状态未恢复默认")
	}
}

func TestComponentLabEnglishLocale(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, 960, 620)
	tt.SetLocale("en")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	// 英文环境下侧栏导航、顶栏调试器与重置按钮均应走英文消息目录
	if err := tt.Click("Controls"); err != nil {
		t.Fatalf("英文环境下未找到 Controls 侧栏项：%v", err)
	}
	tt.Frame()
	if lab.page != labControls {
		t.Fatalf("点击 Controls 后预期切到 %q，实际 %q", labControls, lab.page)
	}
	if err := tt.Click("Inspector"); err != nil {
		t.Fatalf("英文环境下未找到 Inspector 按钮：%v", err)
	}
	tt.Frame()
	if !lab.inspectorOpen {
		t.Fatal("英文环境下点击 Inspector 后应展开调试面板")
	}
	if err := tt.Click("Reset all"); err != nil {
		t.Fatalf("英文环境下未找到 Reset all 按钮：%v", err)
	}
}

// TestComponentLabCharts 走一遍「数据与图表」：各样例都画得出来，卡片宽度分档切得动，
// 这一周、本月更新的卡片按在封面上也不会去开详情（Lab 没连服务端）。
func TestComponentLabCharts(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, 1280, 2400)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	if err := tt.Click(zh.LabNavCharts()); err != nil {
		t.Fatalf("侧栏点击「数据与图表」失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if lab.page != labCharts {
		t.Fatalf("预期切到 %q，实际 %q", labCharts, lab.page)
	}
	for _, s := range []string{
		zh.LabChartsRating(), "8.4",
		homeModuleTitle(zh, "stats"), zh.HomeStatsBasis(),
		homeModuleTitle(zh, "week"), homeModuleTitle(zh, "month"),
	} {
		if !tt.HasText(s) {
			t.Fatalf("图表页缺少 %q", s)
		}
	}
	if _, ok := tt.Find(zh.TrackingYou()); !ok {
		t.Fatalf("有自己的分时分布下应标出 %q", zh.TrackingYou())
	}
	// 评分：「更多」要挂在详情页上的信息面板，Lab 里整块不接指针，按下去不开面板
	if !tt.HasText(zh.LabChartsRatingInertHint()) {
		t.Fatal("评分分布下应说明这块不接指针")
	}
	more, ok := tt.Find(zh.TrackingBangumiDetails())
	if !ok {
		more, ok = tt.Find(zh.TrackingMore())
	}
	if !ok {
		t.Fatalf("找不到评分分布的 %q", zh.TrackingMore())
	}
	tt.ClickAt(more.X+more.W/2, more.Y+more.H/2)
	tt.Frame()
	if lab.host.trackSheet != nil {
		t.Fatal("Lab 里按评分分布的「更多」不应打开追踪面板")
	}

	// 评分：没有自己的分时不标「你」，没有站点评分时分数写成破折号
	if err := tt.Click(zh.LabChartsRatingPublic()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(zh.TrackingYou()); ok {
		t.Fatal("未评分时不应在分布下标出「你」")
	}
	if err := tt.Click(zh.LabChartsRatingNone()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("—"); !ok || tt.HasText("8.4") {
		t.Fatal("暂无评分时应显示「—」而不是分数")
	}

	// 阅读统计：宽屏满一年才放「读得最多」；只记了几天时卡片照样画出来
	ch := lab.chartData
	sum := lab.host.homeStatsSum(ch.statsYear)
	if !sum.Any || sum.Streak < 12 || sum.YearDone == 0 || len(sum.Top) == 0 {
		t.Fatalf("一整年示例数据不够：streak=%d year=%d top=%d", sum.Streak, sum.YearDone, len(sum.Top))
	}
	if err := tt.Click(zh.LabChartsWide()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(zh.HomeStatsTop()) {
		t.Fatalf("宽屏的阅读统计应带 %q", zh.HomeStatsTop())
	}
	if err := tt.Click(zh.LabChartsFresh()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !lab.host.homeStatsSum(ch.statsFresh).Any || !tt.HasText(zh.HomeStatsBasis()) {
		t.Fatal("刚开始记录的阅读统计应照样画出卡片")
	}

	// 这一周：按在卡片中间不开详情；切到空样例显示空状态
	r, ok := tt.Find(homeModuleTitle(zh, "week"))
	if !ok {
		t.Fatal("找不到这一周卡片")
	}
	tt.ClickAt(r.X+120, r.Y+180)
	tt.Frame()
	if lab.host.detail != nil {
		t.Fatal("Lab 里的这一周卡片不应打开详情")
	}
	if err := tt.Click(zh.LabChartsEmpty()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(zh.HomeWeekEmptyTitle()) {
		t.Fatalf("空样例应显示 %q", zh.HomeWeekEmptyTitle())
	}

	// 本月更新：整宽与加载中都能画
	if err := tt.Click(zh.LabChartsLoading()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ch.monthIdx != 2 {
		t.Fatalf("点了加载中后 monthIdx 应为 2，实际 %d", ch.monthIdx)
	}
	if lab.host.detail != nil {
		t.Fatal("Lab 里不应打开详情")
	}
}

func TestComponentLabChartsEnglish(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, 1280, 2400)
	tt.SetLocale("en")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	en := locales.In("en")
	if err := tt.Click(en.LabNavCharts()); err != nil {
		t.Fatalf("英文环境下未找到 %q：%v", en.LabNavCharts(), err)
	}
	tt.Frame()
	tt.Frame()
	// 卡片标题行的说明走业务的 a.messages()，要跟着预览语言换成英文
	for _, s := range []string{en.LabChartsRating(), en.HomeModuleStats(), en.HomeStatsBasis(), en.TrackingYou()} {
		if !tt.HasText(s) {
			t.Fatalf("英文环境下图表页缺少 %q", s)
		}
	}
}

// TestComponentLabShots 导出 Component Lab 代表性视觉截图，供设计自查与视觉回归。
// 设置 SUKIMI_LAB_SHOTS=<目录> 时运行。
func TestComponentLabShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_LAB_SHOTS")
	if dir == "" {
		t.Skip("只在设置 SUKIMI_LAB_SHOTS 时导出组件展示截图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	savedStyle := glassStyleNow
	savedGlassCPU := glassShaderOnCPU
	savedFlowCPU := flowShaderOnCPU
	defer func() {
		glassShaderOnCPU = savedGlassCPU
		flowShaderOnCPU = savedFlowCPU
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, 1280, 820)
	tt.SetPreferences(ui.Preferences{ReduceMotion: false, TextScale: 1})

	save := func(name string) {
		t.Helper()
		// 先用快速路径推进动画至稳态，最后仅在截屏那一帧开启完整玻璃着色器精确渲染
		// （CoverFlow 背景走 paintFlowCPU 同公式编译路径，避免全屏百万像素解释器耗时）。
		glassShaderOnCPU = false
		flowShaderOnCPU = false
		for range 3 {
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
		}
		glassShaderOnCPU = true
		tt.Frame()
		img := tt.Image()
		glassShaderOnCPU = false
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 设计基础（浅色画布 + 液态玻璃）
	lab.darkInit, lab.dark = true, false
	lab.page = labFoundations
	lab.materialIdx = 0
	lab.backdropIdx = 0
	save("01-foundations-light")

	// 2. 基础控件（浅色画布）
	lab.page = labControls
	save("02-controls-light")

	// 3. 基础控件（深色 + CoverFlow 流光背景，展示液态玻璃折射与对比度保底）
	lab.dark = true
	lab.backdropIdx = int(labBgFlow)
	save("03-controls-dark-flow")

	// 4. 卡片与列表（深色 + 封面网格背景）
	lab.page = labCards
	lab.backdropIdx = int(labBgCanvas)
	save("04-cards-dark")

	// 5. 导航与工具栏（浅色 + 彩条背景）
	lab.dark = false
	lab.page = labNavigation
	lab.backdropIdx = int(labBgStripes)
	save("05-navigation-stripes")

	// 6. 浮层：Modal Sheet（深色 + 流光背景）
	lab.dark = true
	lab.page = labOverlays
	lab.backdropIdx = int(labBgFlow)
	lab.sheetOpen = true
	save("06-overlays-sheet-dark")
	lab.sheetOpen = false

	// 7. 状态与加载（浅色 + Toast + Shimmer 骨架屏）
	lab.dark = false
	lab.page = labFeedback
	lab.backdropIdx = int(labBgCanvas)
	lab.host.say("已将 3 部作品加入稍后再看")
	save("07-feedback-light")
	lab.host.toastsReset = true

	// 8. 动效与过渡（深色：弹簧轨道 + SDF 水滴液桥沙盒 + 滑块镜片折射沙盒）
	lab.dark = true
	lab.page = labMotion
	lab.backdropIdx = int(labBgCanvas)
	lab.morphScrub = 0.45
	lab.lensScrub = 0.42
	save("08-motion-dark")

	// 组合场景（浅色、深色画布；页面较长，临时拉高窗口）
	lab.page = labCompose
	tt.SetSize(1280, 1500)
	lab.dark = false
	save("10-compose-light")
	lab.dark = true
	save("11-compose-dark")
	tt.SetSize(1280, 820)
	lab.morphScrub, lab.lensScrub = 0, 0

	// 数据与图表（浅色、深色画布；页面较长，临时拉高窗口）
	lab.page = labCharts
	tt.SetSize(1280, 2000)
	lab.dark = false
	save("12-charts-light")
	// 深色这张换成整宽，宽度分档两种都留一张
	ch := lab.charts()
	ch.statsIdx, ch.weekIdx, ch.monthIdx = 1, 1, 1
	lab.dark = true
	save("13-charts-dark")
	tt.SetSize(1280, 820)

	// 9. 无障碍与溢出压力（浅色 + 高对比度 + 减少透明 + 溢出长文案）
	lab.dark = false
	lab.page = labControls
	lab.a11yHighContrast = true
	lab.a11yReduceTransparency = true
	lab.textModeIdx = int(labTextOverflow)
	save("09-a11y-highcontrast-overflow")
}
