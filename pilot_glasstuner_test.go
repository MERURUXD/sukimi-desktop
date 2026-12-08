package main

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestPilotGlassTuner(t *testing.T) {
	m := locales.In("zh-CN")
	savedStyle, savedTuned := glassStyleNow, glassTuned
	t.Cleanup(func() {
		setGlassStyle(savedStyle)
		setGlassTuning(false, savedTuned[0])
		setGlassTuning(true, savedTuned[1])
	})
	dir := t.TempDir()
	cfg := loadConfig(dir)
	a := newApp(cfg, &backend.MemoryKeyring{}, func(fn func()) { act(fn)() })
	applyGlassConfig(cfg)
	tt := ui.NewTester(pilotPage(a.glassSettings), 900, 1400)
	tt.SetLocale("zh-CN")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("点击 %q：%v", label, err)
		}
		tt.Frame()
	}

	if tt.HasText(m.SettingsGlassTint()) {
		t.Fatal("未展开时不应列出参数")
	}
	click(m.SettingsGlassAdjust())
	if _, ok := tt.Find(m.SettingsGlassPreview()); !ok || !tt.HasText(m.SettingsGlassCollapse()) {
		t.Fatalf("展开后应有预览与收起按钮：%q", tt.Texts())
	}

	// 浅色默认 Tint=1：从右往左拖，确认拖动中途不因 touch 重建而卡死在第一档。
	info, ok := tt.AccessByRole(ui.RoleSlider, m.SettingsGlassTint())
	if !ok {
		t.Fatal("找不到色调滑条")
	}
	b := info.Bounds
	y := b.Y + b.H/2
	start := glassTuned[0].Tint
	tt.PressButton(ui.Point{X: b.X + b.W*0.95, Y: y}, 0, 1)
	tt.MoveTo(ui.Point{X: b.X + b.W*0.55, Y: y})
	mid := glassTuned[0].Tint
	tt.MoveTo(ui.Point{X: b.X + b.W*0.15, Y: y})
	tt.ReleaseButton(ui.Point{X: b.X + b.W*0.15, Y: y}, 0)
	end := glassTuned[0].Tint
	if !(start > mid && mid > end && end < 0.3) {
		t.Fatalf("拖动色调：起 %.2f 中 %.2f 止 %.2f", start, mid, end)
	}
	if cfg.GlassLight == nil || cfg.GlassLight.Tint != end {
		t.Fatalf("调过的参数应存进配置：%+v", cfg.GlassLight)
	}
	if again := loadConfig(dir); again.GlassLight == nil || again.GlassLight.Tint != end {
		t.Fatalf("配置应已写盘：%+v", again.GlassLight)
	}

	click(m.SettingsGlassRestoreDefault())
	if cfg.GlassLight != nil || glassTuned[0] != glassDefaults(false) || tt.HasText(m.SettingsGlassRestoreDefault()) {
		t.Fatalf("恢复默认：cfg=%+v tuned=%+v", cfg.GlassLight, glassTuned[0])
	}
	pilotReports(t, tt)
}
