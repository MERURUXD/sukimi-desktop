package app

import (
	"io"
	"log"
	"runtime"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/touchbar"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetcenter"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// macUI 为真时按 macOS 的习惯：系统红绿灯代替自绘窗口按钮，菜单栏代替托盘，⌘ 代替 Ctrl。
// 测试里默认关掉（见 platform_test.go），两套各自可测。
var macUI = runtime.GOOS == "darwin"

// openWidgets 打开桌面小组件的快照目录与系统的小组件中心；只有 macOS 有小组件。
func openWidgets(dataDir string) (*widgetsnap.Store, func(kind string)) {
	if !macUI || dataDir == "" {
		return nil, nil
	}
	store := widgetsnap.Open(dataDir)
	center, err := widgetcenter.NewCenter()
	if err != nil {
		log.Printf("系统的小组件中心用不了，小组件不会自动刷新：%v", err)
		return store, nil
	}
	return store, func(kind string) {
		if err := center.Reload(kind); err != nil {
			log.Printf("请小组件重取失败：%v", err)
		}
	}
}

// openTouchBar 打开应用的 Touch Bar 控制台；不是 macOS 或这台 Mac 没有 Touch Bar 时返回 nil，阅读设置里也不出现这一项。
func openTouchBar(win *mygo.Window) touchBarHost {
	if !macUI {
		return nil
	}
	bar, err := touchbar.NewBar()
	if err != nil {
		log.Printf("Touch Bar 控制台用不了：%v", err)
		return nil
	}
	if !bar.Present() {
		return nil
	}
	return func(onIntent func(touchbar.Intent)) (func(touchbar.State), io.Closer) {
		sub := bar.Attach(win, func(in touchbar.Intent) {
			if in.Kind == touchbar.BrowsePreview {
				// 拖动仅更新预览信号，不让整套章节列表随手指反复重排。
				win.Update(func() { onIntent(in) })
			} else {
				win.Update(act(func() { onIntent(in) }))
			}
		})
		return bar.Show, sub
	}
}

// trafficLights 是关闭按钮左上角的位置：按钮中心落在顶层浮条的中线上，到左边同样远。
var trafficLights = mygo.Point{X: edge + barH/2 - 7, Y: edge + barH/2 - 7}

// chromeWindow 藏掉标题栏。窗口按钮在 macOS 上用系统的，其他系统由 windowButtons 自绘。
func chromeWindow(o mygo.WindowOptions) mygo.WindowOptions {
	o.TitleBarStyle = mygo.TitleBarHidden
	if macUI {
		o.TrafficLightPosition = &trafficLights
	} else {
		o.HideWindowButtons = true
	}
	return o
}

// pastLights 是左上角控件的左边距：有红绿灯时让到它右边，否则用 or。全屏时红绿灯收起。
func pastLights(or float32) float32 {
	if right := ui.Current().TitleBar().Get().Left; right > 0 {
		return right + edge
	}
	return or
}

// forOS 在两种说法里按系统取一种。
func forOS(mac, other string) string {
	if macUI {
		return mac
	}
	return other
}

// swipeQuiet 是触控板滑动安静多久算抬手的兜底：macOS 抬手必补事件，手指按在板上不动时又不来事件，所以放长；
// 别的系统抬手不补事件，只能靠它。
func swipeQuiet() time.Duration {
	if macUI {
		return time.Second
	}
	return 200 * time.Millisecond
}

func zoomKeyName() string { return forOS("⌘", "Ctrl") }

// zoomMods 是配合滚轮缩放的修饰键。
func zoomMods() ui.Modifiers {
	if macUI {
		return ui.Super | ui.Ctrl
	}
	return ui.Ctrl
}

// moveMods 配合左右方向键移动首页卡片；macOS 的 Ctrl+←→ 是系统切换空间。
func moveMods() ui.Modifiers {
	if macUI {
		return ui.Super
	}
	return ui.Ctrl
}

// macMenu 替掉 mygo 的默认应用菜单：多一项「设置…」，去掉只对网页有用的重新载入、开发者工具和缩放。
func macMenu(tag string, settings func()) *mygo.Menu {
	m := locales.In(tag)
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			mygo.Separator(),
			{Label: m.AppMenuSettings(), Accelerator: "Cmd+,", Click: func(*mygo.MenuItem, *mygo.Window) { settings() }},
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleFileMenu},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu, Submenu: []*mygo.MenuItem{{Role: mygo.RoleToggleFullScreen}}},
		{Role: mygo.RoleWindowMenu},
	})
}

// openSettingsCommand 应「设置…」菜单项：阅读器里打开阅读设置面板，还没进主界面时不动。
func (a *app) openSettingsCommand() {
	switch a.screen {
	case screenReader:
		// 面板开着时顶栏一直在
		if r := a.reader; r != nil {
			r.pop = popSettings
		}
	case screenMain:
		a.goTo(sectionSettings)
	}
}
