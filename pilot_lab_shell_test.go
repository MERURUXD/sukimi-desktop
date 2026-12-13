package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func TestPilotLabShell(t *testing.T) {
	m := locales.In("zh-CN")
	saved := glassStyleNow
	t.Cleanup(func() {
		setGlassStyle(saved)
		setKitPrefsOverride(kitPrefsOverride{})
		setGlassReflectLab(nil)
	})
	lab := newLabState(func(fn func()) { act(fn)() })
	t.Cleanup(func() { lab.host.stop() })
	// 舞台先不放展示页，日志与重建只来自外壳
	lab.page = ""
	var c *ui.Context
	tt := ui.NewTester(func() { c = ui.Current(); lab.view() }, 1100, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.Frame()
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("点击 %q：%v\n%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	last := func() string {
		if len(lab.events) == 0 {
			return ""
		}
		return lab.events[len(lab.events)-1]
	}
	telemetry := func() string {
		for _, s := range tt.Texts() {
			if (strings.HasPrefix(s, "Light · ") || strings.HasPrefix(s, "Dark · ")) && strings.Contains(s, " · #") {
				return s
			}
		}
		return ""
	}
	if lab.frameCount == 0 || !strings.Contains(telemetry(), fmt.Sprintf("#%d ", lab.frameCount)) {
		t.Fatalf("首次构建后遥测应记下：count=%d %q", lab.frameCount, telemetry())
	}

	click(m.LabMatFrost())
	if lab.materialIdx != int(glassFrost) || glassStyleNow != glassFrost || last() != "Material → "+m.LabMatFrost() {
		t.Fatalf("材质：idx=%d glass=%v events=%q", lab.materialIdx, glassStyleNow, lab.events)
	}

	click(m.LabInspector())
	tt.Frame()
	if !lab.inspectorOpen {
		t.Fatal("点检查器按钮后应展开")
	}
	click(m.LabTextOverflow())
	if lab.textModeIdx != int(labTextOverflow) || last() != "Text → "+m.LabTextOverflow() {
		t.Fatalf("文本压力：idx=%d events=%q", lab.textModeIdx, lab.events)
	}
	click(labZoomLabels[2])
	if lab.zoomIdx != 2 || ui.Untrack(c.Zoom) < 1.29 {
		t.Fatalf("缩放：idx=%d zoom=%v", lab.zoomIdx, ui.Untrack(c.Zoom))
	}
	n := len(lab.events)
	click(m.LabA11yHighContrast())
	if !lab.a11yHighContrast || !kitPrefsPreview.HighContrast || ui.Untrack(c.Theme) != appTheme(lab.dark, true) {
		t.Fatalf("高对比度预览：field=%v preview=%+v", lab.a11yHighContrast, kitPrefsPreview)
	}
	if got := lab.events[n:]; !slices.Equal(got, []string{m.LabA11yHighContrast() + " → ON"}) {
		t.Fatalf("开关只应记一条，且不重记文本与缩放：%q", got)
	}

	click(m.LabInspectorResetAll())
	if lab.materialIdx != 0 || lab.zoomIdx != 0 || lab.a11yHighContrast || glassStyleNow != glassRegular || kitPrefsPreview.Active {
		t.Fatalf("重置未还原：idx=%d zoom=%d hc=%v glass=%v preview=%+v", lab.materialIdx, lab.zoomIdx, lab.a11yHighContrast, glassStyleNow, kitPrefsPreview)
	}
	if len(lab.events) != 0 || !tt.HasText(m.LabReady()) {
		t.Fatalf("重置后日志应清空：%q", lab.events)
	}

	dark := lab.dark
	click(m.ThemeSwitchDark())
	if lab.dark == dark || ui.Untrack(c.Theme).Dark != lab.dark {
		t.Fatalf("主题按钮：dark=%v theme=%v", lab.dark, ui.Untrack(c.Theme).Dark)
	}

	builds := lab.frameCount
	click(labNavEntries[1].title(m))
	if lab.page != labNavEntries[1].id || !slices.Contains(lab.events, "→ "+labNavEntries[1].title(m)) {
		t.Fatalf("侧栏切页：page=%q events=%q", lab.page, lab.events)
	}
	tt.Frame()
	if lab.frameCount != builds+1 || !strings.Contains(telemetry(), fmt.Sprintf("#%d ", builds+1)) {
		t.Fatalf("换页重建后遥测应多记一次：count=%d %q", lab.frameCount, telemetry())
	}

	pilotReports(t, tt)
}
