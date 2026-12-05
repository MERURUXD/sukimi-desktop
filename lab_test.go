package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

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

	// 9. 无障碍与溢出压力（浅色 + 高对比度 + 减少透明 + 溢出长文案）
	lab.dark = false
	lab.page = labControls
	lab.a11yHighContrast = true
	lab.a11yReduceTransparency = true
	lab.textModeIdx = int(labTextOverflow)
	save("09-a11y-highcontrast-overflow")
}
