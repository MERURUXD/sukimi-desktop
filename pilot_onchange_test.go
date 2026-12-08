package main

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 控件的 OnChange 读到用户刚选的值，其中的 touch 重建了控件也不丢这次改动。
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
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	tt.Frame()

	if err := tt.Click("网格"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tab != 1 || !slices.Equal(tabs, []int{1}) {
		t.Fatalf("点分段：tab=%d OnChange 读到 %v", tab, tabs)
	}

	from, _ := tt.Find("网格")
	to, _ := tt.Find("瀑布")
	tt.Drag(ui.Point{X: from.X + from.W/2, Y: from.Y + from.H/2}, ui.Point{X: to.X + to.W/2, Y: to.Y + to.H/2})
	tt.Frame()
	if tab != 2 || !slices.Equal(tabs, []int{1, 2}) {
		t.Fatalf("拖分段：tab=%d OnChange 读到 %v", tab, tabs)
	}

	info, ok := tt.AccessByRole(ui.RoleSlider, "缩放滑条")
	if !ok {
		t.Fatal("找不到滑条")
	}
	tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W*0.75, Y: info.Bounds.Y + info.Bounds.H/2})
	tt.Frame()
	if vol < 60 || len(vols) == 0 || vols[len(vols)-1] != vol {
		t.Fatalf("点滑条：vol=%v OnChange 读到 %v", vol, vols)
	}
	pilotReports(t, tt)
}
