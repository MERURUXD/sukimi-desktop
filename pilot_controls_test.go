package main

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPilotControls(t *testing.T) {
	query := ""
	cleared := 0
	submitted := 0
	pick := "a"
	checked := false
	tab := 0
	vol := 25.0

	tt := ui.NewTester(pilotPage(func() {
		ui.Column().Style(style.Gap(10)).Children(func() {
			_, in := kitTextInput(&query, kitInputOpts{
				Search:      true,
				Label:       "搜索框",
				Placeholder: "输入关键词",
				OnClear:     func() { cleared++ },
			})
			in.OnSubmit(act(func() { submitted++ }))

			kitRadioRow("r-a", &pick, "a", "选项甲", "", false)
			kitRadioRow("r-b", &pick, "b", "选项乙", "带说明", false)

			checkRow("c-1", "勾选行", "说明", live(func() bool { return checked }), nil, func() {
				checked = !checked
			}, nil)

			capsuleTabs(&tab, "列表", "网格", "瀑布")
			slider(&vol, 0, 100, ui.SliderOptions{Step: 5}).Label("缩放滑条").Style(style.Width(200))

			kitCard(kitCardOpts{Kind: cardSurface}, func() {
				ui.Row().Style(style.Gap(8)).Children(func() {
					kitBadge("12", toneAccent)
					kitStatusDot("在线", toneSuccess)
					kitKeycap("⌘K")
				})
				kitProgressBar(0.4, 6)
				kitProgressBar(-1, 6)
				kitSkeleton(80, 14, 4)
				kitListRow("条目名称", "副标题", nil, nil)
				kitBanner("提示标题", "提示正文", toneWarning, nil)
			})
		})
	}), 720, 760)
	tt.SetLocale("zh-CN")
	tt.Frame()

	// kitTextInput：输入、提交、清除
	if err := tt.Click("搜索框"); err != nil {
		t.Fatalf("点击搜索框: %v", err)
	}
	typeKeys(tt, "hello")
	tt.Frame()
	if query != "hello" {
		t.Fatalf("输入后 query=%q", query)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if submitted != 1 {
		t.Fatalf("提交次数=%d", submitted)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if query != "" || cleared != 1 {
		t.Fatalf("Esc 清空后 query=%q cleared=%d", query, cleared)
	}

	// kitRadioRow：切换单选
	if err := tt.Click("选项乙"); err != nil {
		t.Fatalf("点击单选: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if pick != "b" {
		t.Fatalf("单选后 pick=%q", pick)
	}

	// checkRow：勾选切换
	if err := tt.Click("勾选行"); err != nil {
		t.Fatalf("点击勾选行: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if !checked {
		t.Fatal("勾选行点击后未选中")
	}

	// capsuleTabs：点击切换与宽度估算
	if w := capsuleTabsWidth(sizeMD, []string{"列表", "网格", "瀑布"}); w <= 0 {
		t.Fatalf("capsuleTabsWidth=%v", w)
	}
	if err := tt.Click("网格"); err != nil {
		t.Fatalf("点击分段: %v", err)
	}
	tt.Advance(350 * time.Millisecond)
	if tab != 1 {
		t.Fatalf("分段点击后 tab=%d", tab)
	}

	// slider：键盘方向键步进
	info, ok := tt.AccessByRole(ui.RoleSlider, "缩放滑条")
	if !ok {
		t.Fatal("找不到滑条")
	}
	tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W*0.75, Y: info.Bounds.Y + info.Bounds.H/2})
	tt.Advance(200 * time.Millisecond)
	if vol < 60 {
		t.Fatalf("点击滑条后 vol=%v", vol)
	}

	pilotReports(t, tt)
}

func TestPilotCoverAndNSFW(t *testing.T) {
	a := newApp(&config{}, &backend.MemoryKeyring{}, func(fn func()) { act(fn)() })
	a.reduceMotion = true
	a.coverJobs = make(chan coverJob, 4)
	m := &manga{id: 42, title: "测试漫画", path: "/cover/42"}

	tt := ui.NewTester(pilotPage(func() {
		box := ui.Box().Style(style.Width(120), style.Height(160), style.Overflow(style.Clip), style.Radius(coverR))
		box.Children(func() {
			a.coverArtLive(box, m, nil, m.title)
		})
	}), 240, 240)
	tt.Frame()
	if _, ok := tt.Find("测试漫画"); ok {
		t.Fatal("封面未到前不应有图片元素")
	}

	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 80, B: 60, A: 255})
		}
	}
	m.image = ui.NewBitmap(img)
	touch()
	tt.Frame()
	if _, ok := tt.Find("测试漫画"); !ok {
		t.Fatal("封面到达后应渲染图片")
	}
	pilotReports(t, tt)
}

// choiceTabs 按排版量到的宽度选样式：放不下时换成能折行的胶囊组，加宽后换回分段。
func TestChoiceTabsFollowsMeasuredWidth(t *testing.T) {
	labels := []string{"Reading", "Completed", "On hold", "Dropped", "Plan to read", "Rereading"}
	sel := 0
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(appTheme(false, false))
		ui.Column().Style(style.Width(style.Fill), style.Padding(20)).Children(func() {
			choiceTabs("status", &sel, labels...)
		})
	}, 300, 400)
	tt.Frame()
	tt.Frame()
	wrapped := func() bool {
		t.Helper()
		first, ok1 := tt.Find(labels[0])
		last, ok2 := tt.Find(labels[len(labels)-1])
		if !ok1 || !ok2 {
			t.Fatalf("找不到选项；界面文字 %q", tt.Texts())
		}
		return last.Y > first.Y+1
	}
	if !wrapped() {
		t.Fatal("放不下时没有换成能折行的胶囊组")
	}
	tt.Resize(1200, 400)
	tt.Frame()
	tt.Frame()
	if wrapped() {
		t.Fatal("放得下时没有换回分段")
	}
	pilotReports(t, tt)
}
