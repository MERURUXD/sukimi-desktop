package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// OnChange sees the user's new value. Rebuilding the control through touch inside the callback does not lose the change.
func TestPilotOnChangeSeesUserValue(t *testing.T) {
	tab, vol := 0, 25.0
	var tabs []int
	var vols []float64
	tt := ui.NewTester(pilotPage(func() {
		ui.Dynamic(func() {
			epoch.Get()
			ui.Column().Style(style.Gap(10)).Children(func() {
				capsuleTabs(&tab, "列表", "网格", "瀑布").OnChange(act(func() { tabs = append(tabs, tab) }))
				slider(&vol, 0, 100, ui.SliderOptions{Step: 5}).Label("缩放滑条").Style(style.Width(200)).
					OnChange(act(func() { vols = append(vols, vol) }))
			})
		})
	}), 480, 240)
	tt.SetLocale("zh-CN")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	if err := tt.Click("网格"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tab != 1 || !slices.Equal(tabs, []int{1}) {
		t.Fatalf("Click segment: tab=%d OnChange observed %v", tab, tabs)
	}

	from, _ := tt.Find("网格")
	to, _ := tt.Find("瀑布")
	tt.Drag(ui.Point{X: from.X + from.W/2, Y: from.Y + from.H/2}, ui.Point{X: to.X + to.W/2, Y: to.Y + to.H/2})
	tt.Frame()
	if tab != 2 || !slices.Equal(tabs, []int{1, 2}) {
		t.Fatalf("Drag segment: tab=%d OnChange observed %v", tab, tabs)
	}

	info, ok := tt.AccessByRole(ui.RoleSlider, "缩放滑条")
	if !ok {
		t.Fatal("Could not find the slider")
	}
	tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W*0.75, Y: info.Bounds.Y + info.Bounds.H/2})
	tt.Frame()
	if vol < 60 || len(vols) == 0 || vols[len(vols)-1] != vol {
		t.Fatalf("Click slider: vol=%v OnChange observed %v", vol, vols)
	}
	pilotReports(t, tt)
}

// The entire icon page rebuilds after a change. One selection logs once; later rebuilds do not log it again.
func TestPilotLabIconsLogsEachChangeOnce(t *testing.T) {
	m := locales.In("zh-CN")
	saved := glassStyleNow
	t.Cleanup(func() {
		setGlassStyle(saved)
		setKitPrefsOverride(kitPrefsOverride{})
	})
	lab := newLabState(func(fn func()) { act(fn)() })
	t.Cleanup(func() { lab.host.stop() })
	lab.page = labIcons
	tt := ui.NewTester(lab.view, 1280, 1400)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("Click %q: %v", label, err)
		}
		tt.Frame()
	}

	click(m.LabIconsVarLineDuo())
	click("2.25")
	from, _ := tt.Find("24")
	to, _ := tt.Find("32")
	tt.Drag(ui.Point{X: from.X + from.W/2, Y: from.Y + from.H/2}, ui.Point{X: to.X + to.W/2, Y: to.Y + to.H/2})
	tt.Frame()
	click(m.LabIconsGridGuide())
	click(m.LabIconsPlayAll())
	want := []string{"Variant → " + m.LabIconsVarLineDuo(), "Stroke → 2.25", "Size → 32 DIP", "Icons → " + m.LabIconsPlayAll()}
	if lab.iconVariant != 1 || lab.iconStrokeIdx != 2 || lab.iconSizeIdx != 3 || !slices.Equal(lab.events, want) {
		t.Fatalf("Unexpected levels or events: v/s/z=%d/%d/%d events=%q", lab.iconVariant, lab.iconStrokeIdx, lab.iconSizeIdx, lab.events)
	}
	pilotReports(t, tt)
}
