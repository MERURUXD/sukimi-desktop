package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestComponentLabAllPagesAndInteractions(t *testing.T) {
	heavyTest(t)
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	epoch = ui.NewSignal(0)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(960), float32(620))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	// 遍历全部 7 个类别，确认均能稳定渲染无 panic
	for _, entry := range labNavEntries {
		title := entry.title(zh)
		// 窗口矮时末尾几项在侧栏滚动区外
		if r, ok := tt.Find(title); ok && r.Y+r.H > 500 {
			tt.Scroll(ui.Point{X: r.X + 10, Y: 300}, 0, 400)
		}
		if err := tt.Click(title); err != nil {
			t.Fatalf("侧栏点击类别 %q 失败：%v", title, err)
		}
		tt.Frame()
		if lab.page != entry.id {
			t.Fatalf("点击 %q 后预期切到 %q，实际 %q", title, entry.id, lab.page)
		}
	}

	// 验证材质与背景切换
	act(func() {
		lab.materialIdx = int(glassFrost)
		lab.backdropIdx = 2
	})()
	tt.Frame()
	if glassStyleNow != glassFrost {
		t.Fatalf("磨砂选项应同步 glassStyleNow=glassFrost，实际 %v", glassStyleNow)
	}

	// 验证调试检查器弹窗（popMorph）与无障碍开关
	act(func() { lab.page = labControls })()
	tt.Frame()
	if err := tt.Click(zh.LabInspector()); err != nil {
		t.Fatalf("顶栏点击「调试」按钮失败：%v", err)
	}
	tt.Frame()
	if !lab.inspectorOpen {
		t.Fatal("点击调试按钮后 inspectorOpen 应为 true")
	}
	act(func() {
		lab.a11yHighContrast = true
		lab.a11yReduceTransparency = true
		lab.textModeIdx = int(labTextOverflow)
	})()
	tt.Frame()
	if !kitPrefsPreview.Active || !kitPrefsPreview.HighContrast || !kitPrefsPreview.ReduceTransparency {
		t.Fatal("无障碍预览覆写未生效")
	}

	// 验证浮层页的 Sheet 与 Dialog 打开和关闭
	act(func() {
		lab.inspectorOpen = false
		lab.a11yReduceTransparency = false
		lab.a11yHighContrast = false
		lab.textModeIdx = 0
		lab.page = labOverlays
	})()
	tt.Frame()
	if err := tt.Click(zh.LabOvOpenSheet()); err != nil {
		t.Fatalf("点击「打开分类 Sheet」失败：%v", err)
	}
	tt.Frame()
	if !lab.sheetOpen {
		t.Fatal("点击后 sheetOpen 应为 true")
	}
	if err := tt.Click(zh.CommonDone()); err != nil {
		t.Fatalf("点击 Sheet 内「完成」失败：%v", err)
	}
	tt.Frame()
	if lab.sheetOpen {
		t.Fatal("点击完成后 sheetOpen 应关闭")
	}

	if err := tt.Click(zh.LabOvOpenDialog()); err != nil {
		t.Fatalf("点击「打开确认 Dialog」失败：%v", err)
	}
	tt.Frame()
	if !lab.dialogOpen {
		t.Fatal("点击后 dialogOpen 应为 true")
	}
	if err := tt.Click(zh.LabOvConfirm()); err != nil {
		t.Fatalf("点击 Dialog 内「确定」失败：%v", err)
	}
	tt.Frame()
	if lab.dialogOpen {
		t.Fatal("点击确定后 dialogOpen 应关闭")
	}

	// 验证重置按钮恢复所有参数
	act(func() {
		lab.forceDisabled = true
		lab.forceCompact = true
	})()
	tt.Frame()
	if err := tt.Click(zh.LabReset()); err != nil {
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
	tt := ui.NewTester(lab.view, float32(960), float32(620))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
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
	tt := ui.NewTester(lab.view, float32(1280), float32(2400))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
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
	tt.ClickAt(ui.Point{X: more.X + more.W/2, Y: more.Y + more.H/2})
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
	tt.ClickAt(ui.Point{X: r.X + 120, Y: r.Y + 180})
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
	tt := ui.NewTester(lab.view, float32(1280), float32(2400))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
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

// TestComponentLabHome 走一遍「首页小组件」：五张卡片都画得出来，按封面不开详情，
// 继续阅读的样式、空状态和下载的暂停都切得动。
func TestComponentLabHome(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(2700))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	if err := tt.Click(zh.LabNavHome()); err != nil {
		t.Fatalf("侧栏点击「首页小组件」失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if lab.page != labHome {
		t.Fatalf("预期切到 %q，实际 %q", labHome, lab.page)
	}
	for _, id := range []string{"continue", "stale", "later", "random", "downloads"} {
		if !tt.HasText(homeModuleTitle(zh, id)) {
			t.Fatalf("首页小组件页缺少 %q 卡片", homeModuleTitle(zh, id))
		}
	}
	h := lab.homeData
	if len(h.page.reads) == 0 {
		t.Fatal("示例最近阅读应排出继续阅读的作品")
	}
	if !tt.HasText(zh.LabChartsInertHint()) {
		t.Fatal("继续阅读下应说明卡片不接指针")
	}

	// 按在继续阅读的封面（半宽时在卡片右侧）和文字上都不开详情；
	// 不接指针的话按到封面会去连服务端
	first := h.page.reads[0]
	r, ok := tt.Find(first.title)
	if !ok {
		t.Fatalf("找不到继续阅读的作品 %q", first.title)
	}
	hint, _ := tt.Find(zh.LabChartsInertHint())
	cardW := home.HalfW(hint.W)
	for _, fx := range []float32{0.1, 0.5, 0.7, 0.8, 0.9} {
		for _, dy := range []float32{0, 40, 100} {
			tt.ClickAt(ui.Point{X: hint.X + cardW*fx, Y: r.Y + dy})
			tt.Frame()
			if lab.host.detail != nil || lab.homeData.contState != 0 {
				t.Fatalf("Lab 里按继续阅读卡片 (%.0f%%, +%.0f) 不应有反应", fx*100, dy)
			}
		}
	}
	// 随便看看、稍后再看的封面也一样
	for _, id := range []string{"random", "later", "stale"} {
		r, ok := tt.Find(homeModuleTitle(zh, id))
		if !ok {
			t.Fatalf("找不到 %q 卡片", id)
		}
		// 卡片标题行下面一排就是封面
		for _, pt := range [][2]float32{{30, 180}, {30, 220}, {120, 200}, {220, 200}} {
			tt.ClickAt(ui.Point{X: r.X + pt[0], Y: r.Y + pt[1]})
			tt.Frame()
			if lab.host.detail != nil {
				t.Fatalf("Lab 里按 %q 的封面不应打开详情", id)
			}
		}
	}

	// 换一部只换继续阅读里的作品
	cur := h.page.cur
	if err := tt.Click(zh.LabHomeNextWork()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(h.page.reads) > 1 && h.page.cur == cur {
		t.Fatal("点「换一部」后继续阅读应换一部作品")
	}
	// 换一批只加批次号
	batch := h.page.batch
	if err := tt.Click(zh.HomeRandomNewBatchShort()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if h.page.batch != batch+1 {
		t.Fatalf("点「换一批」后批次号应加一，实际 %d → %d", batch, h.page.batch)
	}

	// 票根样式写进首页布局
	if err := tt.Click(zh.LabHomeStyleTicket()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := lab.host.cfg.Home.Style["continue"]; got != contStyles[1].id {
		t.Fatalf("选票根后继续阅读样式应为 %q，实际 %q", contStyles[1].id, got)
	}

	// 继续阅读的空状态
	if err := tt.Click(zh.LabHomeNotStarted()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(zh.HomeStartTitle()) {
		t.Fatalf("还没开始时应显示 %q", zh.HomeStartTitle())
	}
	if err := tt.Click(zh.LabHomeCaughtUp()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(zh.HomeCaughtUpTitle()) {
		t.Fatalf("都读完了时应显示 %q", zh.HomeCaughtUpTitle())
	}

	// 下载暂停：卡片里出现「已暂停」（加上切换按钮共两处）
	count := func(s string) int {
		n := 0
		for _, x := range tt.Texts() {
			if x == s {
				n++
			}
		}
		return n
	}
	before := count(zh.HomeDownloadPaused())
	if err := tt.Click(zh.LabHomePaused()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.host.downloads.running {
		t.Fatal("选已暂停后下载队列应停下")
	}
	if count(zh.HomeDownloadPaused()) <= before {
		t.Fatalf("暂停后下载卡片应标出 %q", zh.HomeDownloadPaused())
	}
	if lab.host.detail != nil {
		t.Fatal("Lab 里不应打开详情")
	}
}

// TestComponentLabTracking 走一遍「追踪与 Bangumi」：追踪栏四种状态、四种面板都画得出来，
// 按「更多」不开面板，「未登录」只影响这一栏。
func TestComponentLabTracking(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(1600))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	if err := tt.Click(zh.LabNavTracking()); err != nil {
		t.Fatalf("侧栏点击「追踪与 Bangumi」失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if lab.page != labTracking {
		t.Fatalf("预期切到 %q，实际 %q", labTracking, lab.page)
	}
	for _, s := range []string{zh.LabTrackAside(), zh.LabTrackSheets(), zh.LabTrackInertHint(), "8.4"} {
		if !tt.HasText(s) {
			t.Fatalf("追踪页缺少 %q", s)
		}
	}
	td := lab.trackData

	// 追踪栏不接指针：按「更多」不开面板
	more, ok := tt.Find(zh.TrackingMore())
	if !ok {
		t.Fatalf("找不到追踪栏的 %q", zh.TrackingMore())
	}
	tt.ClickAt(ui.Point{X: more.X + more.W/2, Y: more.Y + more.H/2})
	tt.Frame()
	if lab.host.trackSheet != nil {
		t.Fatal("Lab 里按追踪栏的「更多」不应打开追踪面板")
	}

	for i, tab := range []string{zh.LabTrackGuess(), zh.LabTrackNotFound(), zh.LabTrackSignedOut(), zh.LabTrackBound()} {
		if err := tt.Click(tab); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if want := (i + 1) % 4; td.asideIdx != want {
			t.Fatalf("点 %q 后 asideIdx 应为 %d，实际 %d", tab, want, td.asideIdx)
		}
		if tab == zh.LabTrackGuess() && !tt.HasText(td.works[1].title) && !tt.HasText("Hoshikuzu Shokudō") {
			t.Fatal("可能是的状态应写出猜到的条目")
		}
		// 「未登录」只在画追踪栏时换掉追踪网站列表，画完要换回来
		for _, tk := range lab.host.trackingData().trackers {
			if tk.ID != labAniListID && !tk.LoggedIn {
				t.Fatalf("点 %q 后全局追踪网站 %s 不应变成未登录", tab, tk.Name)
			}
		}
	}

	for i, tab := range []string{zh.LabTrackSheetEdit(), zh.LabTrackSheetSearch(), zh.LabTrackSheetBgm(), zh.LabTrackSheetAll()} {
		if err := tt.Click(tab); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if want := (i + 1) % 4; td.sheetIdx != want {
			t.Fatalf("点 %q 后 sheetIdx 应为 %d，实际 %d", tab, want, td.sheetIdx)
		}
		if lab.host.trackSheet != nil {
			t.Fatal("Lab 里画面板不应打开宿主的追踪面板")
		}
		if tab == zh.LabTrackSheetSearch() && !tt.HasText("Sōsō no Context: Gaiden") {
			t.Fatal("搜索关联面板应列出搜索结果")
		}
		if tab == zh.LabTrackSheetBgm() && !tt.HasText("Sōsō no Context") {
			t.Fatal("Bangumi 条目面板应写出条目原名")
		}
	}
	if lab.host.detail != nil {
		t.Fatal("Lab 里不应打开详情")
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
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(820))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: false, TextScale: 1})

	save := func(name string) {
		t.Helper()
		// 先用快速路径推进动画至稳态，最后仅在截屏那一帧开启完整玻璃着色器精确渲染
		// （CoverFlow 背景走 paintFlowCPU 同公式编译路径，避免全屏百万像素解释器耗时）。
		setForTest(t, &glassShaderOnCPU, false)
		setForTest(t, &flowShaderOnCPU, false)
		for range 3 {
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
		}
		setForTest(t, &glassShaderOnCPU, true)
		tt.Frame()
		img := tt.Image()
		setForTest(t, &glassShaderOnCPU, false)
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
	tt.Resize(float32(1280), float32(4600))
	lab.dark = false
	save("10-compose-light")
	lab.dark = true
	save("11-compose-dark")
	tt.Resize(float32(1280), float32(820))
	lab.morphScrub, lab.lensScrub = 0, 0

	// 数据与图表（浅色、深色画布；页面较长，临时拉高窗口）
	lab.page = labCharts
	tt.Resize(float32(1280), float32(2000))
	lab.dark = false
	save("12-charts-light")
	// 深色这张换成整宽，宽度分档两种都留一张
	ch := lab.charts()
	ch.statsIdx, ch.weekIdx, ch.monthIdx = 1, 1, 1
	lab.dark = true
	save("13-charts-dark")
	tt.Resize(float32(1280), float32(820))

	// 首页小组件（浅色半宽为主、深色整宽并换成票根样式）
	lab.page = labHome
	tt.Resize(float32(1280), float32(2700))
	lab.dark = false
	save("14-home-light")
	hc := lab.homeCards()
	hc.contStyle, hc.contWidth, hc.staleIdx, hc.laterIdx, hc.randomIdx, hc.dlIdx = 1, 1, 1, 1, 1, 1
	lab.dark = true
	save("15-home-dark")
	tt.Resize(float32(1280), float32(820))

	// 追踪与 Bangumi（浅色已关联 + 编辑记录，深色可能是 + Bangumi 条目）
	lab.page = labTracking
	tt.Resize(float32(1280), float32(1400))
	lab.dark = false
	tk := lab.tracks()
	tk.sheetIdx = 1
	save("16-tracking-light")
	tk.asideIdx, tk.sheetIdx = 1, 3
	lab.dark = true
	save("17-tracking-dark")
	tt.Resize(float32(1280), float32(820))

	// 1b. 图标系统（浅色 + 深色画布，展示 Kubai Line 四变体、字重线宽与全量图标墙）
	lab.page = labIcons
	lab.dark = false
	lab.backdropIdx = int(labBgCanvas)
	save("18-icons-light")
	lab.dark = true
	lab.iconVariant = 1 // 线性双色
	save("19-icons-dark-duo")
	lab.iconVariant = 0

	// 9. 无障碍与溢出压力（浅色 + 高对比度 + 减少透明 + 溢出长文案）
	lab.dark = false
	lab.page = labControls
	lab.a11yHighContrast = true
	lab.a11yReduceTransparency = true
	lab.textModeIdx = int(labTextOverflow)
	save("09-a11y-highcontrast-overflow")
}

func TestComponentLabInspectorReachableNarrowEnglish150(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	lab.textModeIdx = 3
	tt := ui.NewTester(lab.view, float32(900), float32(720))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1.5})
	en := locales.In("en")
	for _, w := range []int{740, 820, 900} {
		lab.inspectorOpen = false
		tt.Resize(float32(w), float32(720))
		tt.Frame()
		r, ok := tt.Find(en.LabInspector())
		if !ok {
			t.Fatalf("宽 %d DIP 下找不到 Inspector 按钮", w)
		}
		if r.X+r.W > float32(w)-capsRoom()-12+1 {
			t.Fatalf("宽 %d DIP 下 Inspector 按钮右边界 %.1f 挤进窗口按钮区（上限 %.1f）", w, r.X+r.W, float32(w)-capsRoom()-12)
		}
		if err := tt.Click(en.LabInspector()); err != nil {
			t.Fatalf("宽 %d DIP 下点击 Inspector 失败：%v", w, err)
		}
		tt.Frame()
		if !lab.inspectorOpen {
			t.Fatalf("宽 %d DIP 下点击 Inspector 后未打开浮层", w)
		}
	}
}

func TestComponentLabIcons(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(1400))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	if err := tt.Click(zh.LabNavIcons()); err != nil {
		t.Fatalf("侧栏点击「图标」失败：%v", err)
	}
	tt.Frame()
	if lab.page != labIcons {
		t.Fatalf("预期切到 %q，实际 %q", labIcons, lab.page)
	}
	for _, s := range []string{zh.LabIconsControls(), zh.LabIconsSpotlight(), zh.LabIconsContexts(), zh.LabIconsGroupNav()} {
		if !tt.HasText(s) {
			t.Fatalf("图标页缺少 %q", s)
		}
	}

	// 切换变体、线宽、点击图标选中与全员播放
	if err := tt.Click(zh.LabIconsVarLineDuo()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.iconVariant != 1 {
		t.Fatalf("切到线性双色后 iconVariant 应为 1，实际 %d", lab.iconVariant)
	}
	if err := tt.Click(zh.LabIconsPlayAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.iconPlaySeq == 0 {
		t.Fatal("点击全部播放后 iconPlaySeq 应递增")
	}
	if err := tt.Click(zh.LabIconsGridGuide()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !lab.iconGridGuide {
		t.Fatal("点击 24 网格参考线后 iconGridGuide 应为 true")
	}
	if err := tt.Click(zh.LabIconNameSettings() + " settings"); err != nil {
		t.Fatalf("点击设置图标瓷砖失败：%v", err)
	}
	tt.Frame()
	if lab.iconSelected != "settings" {
		t.Fatalf("点击设置后 iconSelected 应为 settings，实际 %q", lab.iconSelected)
	}
}

func TestLabIconLabelsLocalized(t *testing.T) {
	en := locales.In("en")
	hasHan := func(s string) bool {
		for _, r := range s {
			if unicode.Is(unicode.Han, r) {
				return true
			}
		}
		return false
	}

	seen := map[string]bool{}
	for _, name := range lineicon.Names() {
		seen[name] = true
		zhLabel := labIconLabel(zh, name)
		enLabel := labIconLabel(en, name)
		if zhLabel == "" || zhLabel == name {
			t.Errorf("图标 %q 缺少中文消息目录项，得到 %q", name, zhLabel)
		}
		if enLabel == "" || enLabel == name {
			t.Errorf("图标 %q 缺少英文消息目录项，得到 %q", name, enLabel)
		}
		if hasHan(enLabel) {
			t.Errorf("图标 %q 英文名称不应包含中文：%q", name, enLabel)
		}
	}
	for _, grp := range appIconGroups {
		for _, name := range grp.icons {
			if !seen[name] {
				t.Errorf("分组 %q 引用了未注册图标 %q", grp.id, name)
			}
		}
	}
}

func TestComponentLabIconsEnglishLocale(t *testing.T) {
	heavyTest(t)
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(1400))
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	en := locales.In("en")
	if err := tt.Click(en.LabNavIcons()); err != nil {
		t.Fatalf("英文环境下点击 Icons 失败：%v", err)
	}
	tt.Frame()
	if lab.page != labIcons {
		t.Fatalf("预期切到 %q，实际 %q", labIcons, lab.page)
	}
	// Spotlight 与瓷砖都应显示英文名，而不是中文名
	if !tt.HasText(en.LabIconNameHome()) || !tt.HasText(en.LabIconNameSettings()) {
		t.Fatal("英文环境下图标页应显示英文图标名")
	}
	if tt.HasText(zh.LabIconNameHome()) || tt.HasText(zh.LabIconNameSettings()) {
		t.Fatal("英文环境下图标页不应残留中文图标名")
	}
	// 瓷砖无障碍标签也应随语言切换，并保留技术标识 ic.Name
	if err := tt.Click(en.LabIconNameSettings() + " settings"); err != nil {
		t.Fatalf("英文环境下点击 Settings 瓷砖失败：%v", err)
	}
	tt.Frame()
	if lab.iconSelected != "settings" {
		t.Fatalf("点击后 iconSelected 应为 settings，实际 %q", lab.iconSelected)
	}
}

func TestComponentLabIconsShots(t *testing.T) {
	dir := os.Getenv("SUKIMI_LAB_ICON_SHOTS")
	if dir == "" {
		t.Skip("只在设置 SUKIMI_LAB_ICON_SHOTS 时导出图标页截图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	savedStyle := glassStyleNow
	defer func() {
		setGlassStyle(savedStyle)
		setKitPrefsOverride(kitPrefsOverride{})
	}()

	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(1280))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})

	save := func(name string) {
		tt.Frame()
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	lab.page = labIcons
	lab.darkInit, lab.dark = true, false
	lab.iconSelected = "home"
	lab.iconGridGuide = true
	save("icons-light-outline")

	lab.dark = true
	lab.iconVariant = 1
	lab.iconSelected = "book-open"
	save("icons-dark-duo")
}

// 组合场景里的章节样例没连服务端：右键不出菜单、点了不进阅读器，不会走到要连服务端的操作上。
func TestComponentLabChapterSamplesInert(t *testing.T) {
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	epoch = ui.NewSignal(0)
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(4600))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { lab.page = labCompose })()
	tt.Frame()
	const row = "公式书 · 角色设定集"
	if _, ok := tt.Find(row); !ok {
		t.Fatalf("组合场景里没有单来源样例：%q", tt.Texts())
	}
	if err := tt.RightClick(row); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.host.menu != nil {
		t.Fatalf("样例行弹出了菜单：%+v", lab.host.menu.items)
	}
	if err := tt.Click(row); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lab.host.reader != nil || lab.host.screen == screenReader {
		t.Fatal("点样例行进了阅读器")
	}

	// 阅读路径的样例：候选由规划器按冲突区算出，点候选、纠错菜单里的项都只记日志
	for _, text := range []string{zh.ReaderRouteSwitched("青空漫画"), zh.ReaderRouteReturned("竹林书屋"), zh.ReaderRouteAskConflict()} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("阅读路径样例里没有 %q", text)
		}
	}
	cand := "第27話（上）告别 · 青空漫画 · 雨夜汉化 · " + zh.ReaderStatusAtPage(9)
	if err := tt.Click(cand); err != nil {
		t.Fatalf("候选里没有 %q：%v", cand, err)
	}
	if err := tt.Click(zh.ReaderRouteMenu()); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		tt.Frame()
	}
	if err := tt.Click(zh.ReaderRouteSkip()); err != nil {
		t.Fatalf("纠错菜单没打开：%v", err)
	}
	tt.Frame()
	if lab.host.reader != nil || lab.host.screen == screenReader {
		t.Fatal("点阅读路径样例进了阅读器")
	}
}

// 作品来源与关联的样例不在宿主的书库和详情里：读、切换、关联都不动作，⋯ 只弹出菜单给人看。
func TestComponentLabWorkLinkSamplesInert(t *testing.T) {
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	epoch = ui.NewSignal(0)
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(9000))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { lab.page = labCompose })()
	tt.Frame()
	for _, text := range []string{zh.WorkSourcesCount(3), zh.WorkMaybeSame(), zh.WorkBestMatches(), zh.WorkVariantTitle(),
		zh.WorkLinked(), zh.WorkSearchFailedSources(1, "月見書房"), zh.LibrarySameTitleVariant(), zh.LibrarySameTitleLink()} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("作品来源样例里没有 %q", text)
		}
	}
	for _, label := range []string{zh.WorkReadThisSource(), zh.WorkSwitch(), zh.WorkLinkNamed("雨夜郵差 · 竹林书屋"),
		zh.WorkLinkNamed("雨夜邮差 外传 · 竹林书屋"), zh.LibrarySameTitleLink()} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("点 %q：%v", label, err)
		}
		tt.Frame()
	}
	// 页面上别的样例也有「重试」，点和失败图源同一行的那个。
	line, _ := tt.Find(zh.WorkSearchFailedSources(1, "月見書房"))
	retried := false
	for _, el := range tt.AccessAll() {
		b := el.Bounds
		if el.Name == zh.CommonRetry() && b.H > 0 && b.Y < line.Y+line.H && line.Y < b.Y+b.H {
			tt.ClickAt(b.Center())
			tt.Frame()
			retried = true
		}
	}
	if !retried {
		t.Fatal("失败图源那一行没有重试按钮")
	}
	ld := lab.workLinks
	if lab.host.reader != nil || lab.host.screen == screenReader || ld.search.work.linking != 0 || ld.single.work.linking != 0 ||
		ld.multi.work.writing || ld.same.phase != libraryAddConfirm {
		t.Fatal("点样例里的按钮动了宿主")
	}
	for _, h := range ld.search.work.link.hits {
		if h.src.name == "月見書房" && h.state != searchFail {
			t.Fatal("点样例里的重试发起了搜索")
		}
	}
}

// 「页面部件」页：各部件按示例数据画出来，切换钮只改 Lab 自己的状态，点部件本身不动示例应用。
func TestComponentLabScreenParts(t *testing.T) {
	heavyTest(t)
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	epoch = ui.NewSignal(0)
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(9000))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { lab.page = labScreens })()
	tt.Frame()
	sd := lab.screenData
	if sd == nil || sd.host == lab.host {
		t.Fatal("页面部件应建在自己的示例应用里")
	}
	t.Cleanup(func() { sd.host.stop() })
	for _, text := range []string{
		zh.LabScreenHero(), "葬送的上下文", "山野 灯",
		zh.LabScreenUpdates(), "第 52 话 海图", zh.UpdatesDownloading(45), zh.UpdatesDownloadFailed(),
		zh.LabScreenDownloads(), zh.DownloadsGroupQueue(), zh.DownloadsGroupFailed(), zh.DownloadsGroupFinished(),
		zh.LabScreenBrowse(), "MangaHarbor", zh.BrowseLocalSource(), zh.BrowseRatingMixed(), zh.BrowseActionUpdate(), zh.BrowseActionInstall(),
		zh.LabScreenReaderBars(), "8 / 18", zh.ReaderPreviousChapter(), zh.ReaderNextChapter(),
		zh.LabScreenReaderPanels(), zh.ReaderSettings(), zh.ReaderCurrentReading(),
		zh.LabScreensInertHint(),
	} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("页面部件里没有 %q", text)
		}
	}
	want := sd.host.cfg.PinnedSources[0]
	// 部件不接指针：点了不读写、不换阅读器
	for _, label := range []string{zh.ReaderPreviousChapter(), zh.ReaderNextChapter(), zh.BrowseActionInstall(), zh.BrowseActionUpdate(), zh.DownloadsGroupQueue()} {
		if r, ok := tt.Find(label); ok {
			tt.ClickAt(r.Center())
			tt.Frame()
		}
	}
	if sd.host.downloads.command != nil || sd.host.reader != sd.readers[0] || sd.readers[0].index != 7 ||
		len(sd.host.cfg.PinnedSources) != 1 || sd.host.cfg.PinnedSources[0] != want || lab.host.reader != nil {
		t.Fatal("点部件动了示例应用")
	}

	// 切换钮：下载暂停、阅读器换成长话（进度改成滑条）、头部收成两栏、阅读设置换栏
	for _, label := range []string{zh.LabScreenPaused(), zh.LabScreenReaderLong(), zh.LabScreenHeroStacked(), zh.ReaderTabPicture()} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("点 %q：%v", label, err)
		}
		tt.Frame()
	}
	if sd.dl.running || sd.readerIdx != 1 || sd.host.reader != sd.readers[1] || sd.heroStack != 1 || sd.host.readerTab != 1 {
		t.Fatalf("切换钮没换上：running=%v reader=%d stack=%d tab=%d", sd.dl.running, sd.readerIdx, sd.heroStack, sd.host.readerTab)
	}
	if _, ok := tt.Find("64 / 120"); !ok {
		t.Fatal("长话的页数没显示")
	}
	if _, ok := tt.Find(zh.ReaderJumpPage()); !ok {
		t.Fatal("长话的进度应是滑条")
	}

	// 简介全文：打开 Lab 自己的面板
	if err := tt.Click(zh.LabScreenHeroDesc()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !sd.hero.sheet {
		t.Fatal("简介全文没打开")
	}
	if err := tt.Click(zh.DetailCloseDescription()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sd.hero.sheet {
		t.Fatal("简介面板关不上")
	}
}

// 作品来源的两种确认：选新首选、解散。确认按钮不写服务端，取消回到来源列表。
func TestComponentLabWorkUnlinkPanel(t *testing.T) {
	t.Setenv("SUKIMI_DEMO_DATA", t.TempDir())
	epoch = ui.NewSignal(0)
	lab := newLabState(func(fn func()) { fn() })
	t.Cleanup(func() { lab.host.stop() })
	tt := ui.NewTester(lab.view, float32(1280), float32(9000))
	t.Cleanup(tt.Close)
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	act(func() { lab.page = labCompose })()
	tt.Frame()
	w := lab.workLinks.unlink.work
	for _, text := range []string{zh.WorkUnlinkNamed("青空漫画"), zh.WorkUnlinkPrimaryHint(), zh.WorkUnlinkKeeps("青空漫画")} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("解除首选来源的确认里没有 %q", text)
		}
	}
	if err := tt.Click(zh.WorkUnlinkSource()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if w.writing || len(w.work.MangaIDs) != 3 {
		t.Fatal("点解除写了服务端")
	}
	// 来源列表样例里也有「解散作品分组」，点和「解除首选来源」同一排的那个胶囊
	var tab ui.Rect
	for _, el := range tt.AccessAll() {
		if el.Name == zh.LabWorkUnlinkPrimary() {
			tab = el.Bounds
		}
	}
	for _, el := range tt.AccessAll() {
		if el.Name == zh.WorkDissolve() && el.Bounds.Y == tab.Y {
			tt.ClickAt(el.Bounds.Center())
			tt.Frame()
		}
	}
	if w.mode != workSheetDissolve {
		t.Fatalf("切到解散后应是解散确认，实际 %v", w.mode)
	}
	if _, ok := tt.Find(zh.WorkDissolveHint()); !ok {
		t.Fatal("解散确认没有说明")
	}
	// 胶囊和确认按钮同名，点面板里说明下面的那个
	hint, _ := tt.Find(zh.WorkDissolveHint())
	clicked := false
	for _, el := range tt.AccessAll() {
		if el.Name == zh.WorkDissolve() && el.Bounds.Y > hint.Y {
			tt.ClickAt(el.Bounds.Center())
			tt.Frame()
			clicked = true
		}
	}
	if !clicked || w.writing {
		t.Fatal("解散确认按钮没点到，或写了服务端")
	}
	if err := tt.Click(zh.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if w.mode != workSheetSources {
		t.Fatalf("取消后应回到来源列表，实际 %v", w.mode)
	}
}
