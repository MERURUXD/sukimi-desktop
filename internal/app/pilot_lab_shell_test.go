package app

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
	// Leave the stage empty so only the shell produces logs and rebuilds.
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
			t.Fatalf("could not click %q: %v\n%q", label, err, tt.Texts())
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
		t.Fatalf("telemetry should record the initial build: count=%d %q", lab.frameCount, telemetry())
	}

	click(m.LabMatFrost())
	if lab.materialIdx != int(glassFrost) || glassStyleNow != glassFrost || last() != "Material → "+m.LabMatFrost() {
		t.Fatalf("unexpected material state: idx=%d glass=%v events=%q", lab.materialIdx, glassStyleNow, lab.events)
	}

	click(m.LabInspector())
	tt.Frame()
	if !lab.inspectorOpen {
		t.Fatal("clicking the inspector button should expand it")
	}
	click(m.LabTextOverflow())
	if lab.textModeIdx != int(labTextOverflow) || last() != "Text → "+m.LabTextOverflow() {
		t.Fatalf("unexpected text stress state: idx=%d events=%q", lab.textModeIdx, lab.events)
	}
	click(labZoomLabels[2])
	if lab.zoomIdx != 2 || ui.Untrack(c.Zoom) < 1.29 {
		t.Fatalf("unexpected zoom state: idx=%d zoom=%v", lab.zoomIdx, ui.Untrack(c.Zoom))
	}
	n := len(lab.events)
	click(m.LabA11yHighContrast())
	if !lab.a11yHighContrast || !kitPrefsPreview.HighContrast || ui.Untrack(c.Theme) != appTheme(lab.dark, true) {
		t.Fatalf("unexpected high-contrast preview: field=%v preview=%+v", lab.a11yHighContrast, kitPrefsPreview)
	}
	if got := lab.events[n:]; !slices.Equal(got, []string{m.LabA11yHighContrast() + " → ON"}) {
		t.Fatalf("toggle should record one event without repeating text and zoom events: %q", got)
	}

	click(m.LabInspectorResetAll())
	if lab.materialIdx != 0 || lab.zoomIdx != 0 || lab.a11yHighContrast || glassStyleNow != glassRegular || kitPrefsPreview.Active {
		t.Fatalf("reset did not restore defaults: idx=%d zoom=%d hc=%v glass=%v preview=%+v", lab.materialIdx, lab.zoomIdx, lab.a11yHighContrast, glassStyleNow, kitPrefsPreview)
	}
	if len(lab.events) != 0 || !tt.HasText(m.LabReady()) {
		t.Fatalf("reset should clear the log: %q", lab.events)
	}

	dark := lab.dark
	click(m.ThemeSwitchDark())
	if lab.dark == dark || ui.Untrack(c.Theme).Dark != lab.dark {
		t.Fatalf("unexpected theme button state: dark=%v theme=%v", lab.dark, ui.Untrack(c.Theme).Dark)
	}

	builds := lab.frameCount
	click(labNavEntries[1].title(m))
	if lab.page != labNavEntries[1].id || !slices.Contains(lab.events, "→ "+labNavEntries[1].title(m)) {
		t.Fatalf("unexpected sidebar navigation state: page=%q events=%q", lab.page, lab.events)
	}
	tt.Frame()
	if lab.frameCount != builds+1 || !strings.Contains(telemetry(), fmt.Sprintf("#%d ", builds+1)) {
		t.Fatalf("rebuilding after switching pages should add one telemetry record: count=%d %q", lab.frameCount, telemetry())
	}

	pilotReports(t, tt)
}
